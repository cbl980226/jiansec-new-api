// Package astrlinkguard runs the image's CPU privacy model over the AstrLink
// worker's framed stdio protocol. Positions are bytes in the original text.
package astrlinkguard

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
)

const maxFrameBytes = 64 << 20

type Span struct {
	TextID int     `json:"text_id"`
	Label  string  `json:"label"`
	Start  int     `json:"start"`
	End    int     `json:"end"`
	Score  float64 `json:"score"`
}

type textInput struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
}

type worker struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	out     io.ReadCloser
	home    string
	ready   bool
	request uint64
}

// One session fits the packaged worker, which processes one frame at a time.
// Acquiring the session is covered by the same deadline as inference.
var session = make(chan struct{}, 1)

// Only an idle worker belongs to the cache. In-flight requests own theirs
// until the entire framed exchange has finished.
var cache struct {
	sync.Mutex
	idle     *worker
	keepWarm bool
}

// SetKeepWarm releases the loaded model when the global detector is disabled.
// Requests already using an older policy snapshot can finish without keeping
// their worker resident after the change.
func SetKeepWarm(enabled bool) {
	cache.Lock()
	cache.keepWarm = enabled
	var idle *worker
	if !enabled {
		idle, cache.idle = cache.idle, nil
	}
	cache.Unlock()
	if idle != nil {
		idle.stop()
	}
}

func Detect(ctx context.Context, texts []string) ([]Span, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	select {
	case session <- struct{}{}:
		defer func() { <-session }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	home := os.Getenv("ASTRLINK_GUARD_HOME")
	if home == "" {
		home = "/opt/astrlink-guard"
	}
	cache.Lock()
	w := cache.idle
	cache.idle = nil
	cache.Unlock()
	if w != nil && w.home != home {
		w.stop()
		w = nil
	}
	if w == nil {
		var err error
		w, err = startWorker(home)
		if err != nil {
			return nil, err
		}
	}
	// Killing an in-flight worker unblocks both pipe directions and discards
	// its unfinished response before another request can acquire the session.
	stopCancel := context.AfterFunc(ctx, func() { _ = w.cmd.Process.Kill() })
	spans, err := w.detect(texts)
	stopped := stopCancel()
	if !stopped || ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil && !errors.Is(err, errTokenLimit) {
		w.stop()
		return nil, err
	}
	cache.Lock()
	keepWarm := cache.keepWarm
	if keepWarm {
		cache.idle = w
	}
	cache.Unlock()
	if !keepWarm {
		w.stop()
	}
	return spans, err
}

func startWorker(home string) (*worker, error) {
	cmd := exec.Command(filepath.Join(home, "astrlink-privacy-worker"), "--model-dir", filepath.Join(home, "int8"))
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return nil, err
	}
	return &worker{cmd: cmd, in: in, out: out, home: home}, nil
}

func (w *worker) stop() {
	_ = w.in.Close()
	_ = w.cmd.Process.Kill()
	_ = w.cmd.Wait()
}

var errProtocol = errors.New("invalid AstrLink Guard worker response")
var errTokenLimit = errors.New("AstrLink Guard input exceeds the model token limit")

func (w *worker) detect(texts []string) ([]Span, error) {
	if !w.ready {
		var hello struct {
			Version int  `json:"version"`
			Ready   bool `json:"ready"`
		}
		if err := w.readFrame(&hello); err != nil {
			return nil, err
		}
		if hello.Version != 1 || !hello.Ready {
			return nil, errProtocol
		}
		w.ready = true
	}
	inputs := make([]textInput, len(texts))
	for i, text := range texts {
		inputs[i] = textInput{ID: i, Text: text}
	}
	w.request++
	data, err := common.Marshal(struct {
		Version int         `json:"version"`
		ID      uint64      `json:"id"`
		Texts   []textInput `json:"texts"`
	}{1, w.request, inputs})
	if err != nil {
		return nil, err
	}
	if len(data) > maxFrameBytes {
		return nil, errTokenLimit
	}
	if err := binary.Write(w.in, binary.BigEndian, uint32(len(data))); err != nil {
		return nil, err
	}
	if _, err := w.in.Write(data); err != nil {
		return nil, err
	}
	var reply struct {
		Version int    `json:"version"`
		ID      uint64 `json:"id"`
		Spans   []Span `json:"spans"`
		Error   *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := w.readFrame(&reply); err != nil {
		return nil, err
	}
	if reply.Version != 1 || reply.ID != w.request || reply.Spans == nil {
		return nil, errProtocol
	}
	if reply.Error != nil {
		if reply.Error.Code == "token_limit_exceeded" {
			return nil, errTokenLimit
		}
		return nil, errors.New("AstrLink Guard detection failed")
	}
	matches := reply.Spans[:0]
	for _, span := range reply.Spans {
		if span.TextID < 0 || span.TextID >= len(texts) || span.Score < 0 || span.Score > 1 {
			return nil, errProtocol
		}
		text := texts[span.TextID]
		if span.Start < 0 || span.End <= span.Start || span.End > len(text) ||
			!utf8.RuneStart(text[span.Start]) || span.End < len(text) && !utf8.RuneStart(text[span.End]) {
			return nil, errProtocol
		}
		if types.AstrLinkGuardAuditCategory(span.Label) == "" {
			return nil, errProtocol
		}
		if span.Score >= 0.8 {
			matches = append(matches, span)
		}
	}
	return matches, nil
}

func (w *worker) readFrame(target any) error {
	var length uint32
	if err := binary.Read(w.out, binary.BigEndian, &length); err != nil {
		return err
	}
	if length == 0 || length > maxFrameBytes {
		return errProtocol
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(w.out, payload); err != nil {
		return err
	}
	if err := common.Unmarshal(payload, target); err != nil {
		return errProtocol
	}
	return nil
}
