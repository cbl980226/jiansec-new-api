// Package conversation retains bounded copies at the client boundary.
package conversation

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

const maxJSONResponse = 8 << 20
const maxPendingRecords = 256

var pendingRecords atomic.Int64
var queueNoticePending atomic.Bool

// PendingWrites reports outstanding persistence jobs, including their failure notices.
// Request shutdown and integration fixtures can wait without waiting for unrelated pool workers.
func PendingWrites() int64 { return pendingRecords.Load() }

// Capture belongs to one client request. It never retains a Gin context or credentials.
type Capture struct {
	record   model.ConversationRecord
	audit    *types.ConversationAudit
	purpose  string
	in, out  direction
	finished bool
}

func New(c *gin.Context, protocol string) *Capture {
	now := time.Now().Unix()
	r := &Capture{record: model.ConversationRecord{
		RequestID: c.GetString(common.RequestIdKey), UserID: c.GetInt("id"), Username: c.GetString("username"),
		TokenID: c.GetInt("token_id"), TokenName: c.GetString("token_name"), CreatedAt: now, Protocol: protocol,
		Model: common.GetContextKeyString(c, constant.ContextKeyOriginalModel),
	}}
	if r.record.RequestID == "" {
		r.record.RequestID = common.NewRequestId()
	}
	r.record.Tool = clientTool(c)
	r.purpose = requestPurpose(c.GetHeader("X-Request-Purpose"))
	if r.purpose == "" && c.GetHeader("X-DeepSeek-Harness-Compact") == "1" {
		r.purpose = "compact"
	}
	for _, header := range []string{"X-Session-Id", "Session-Id", "Session_Id", "X-Conversation-Id", "X-Thread-Id", "X-Codex-Conversation-Id", "X-Claude-Code-Session-Id", "X-Magpie-Session", "X-Opencode-Session", "X-DeepSeek-Harness-Session-Id"} {
		if id := sessionID(c.GetHeader(header)); id != "" {
			r.record.SessionID = id
			break
		}
	}
	return r
}
func clientTool(c *gin.Context) string {
	for _, key := range []string{"X-Client-Name", "X-App-Name", "Originator"} {
		if name := c.GetHeader(key); name != "" {
			value, _ := clip(name, 255)
			return value
		}
	}
	ua := strings.ToLower(c.Request.UserAgent())
	for token := range strings.FieldsSeq(ua) {
		product, _, _ := strings.Cut(token, "/")
		if product == "deepseek-harness" {
			return "DeepSeek Harness"
		}
	}
	for _, tool := range []string{"codex", "claude", "cursor", "cline", "roo", "aider", "continue", "open-webui"} {
		if strings.Contains(ua, tool) {
			return tool
		}
	}
	return ""
}

// Only values in the gateway's request-purpose contract are retained.
func requestPurpose(value string) string {
	switch purpose := strings.ToLower(strings.TrimSpace(value)); purpose {
	case "chat", "title", "compact":
		return purpose
	default:
		return ""
	}
}

func sessionID(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	if len(value) > 255 {
		return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(value)))
	}
	return value
}
func (r *Capture) ReadInput(reader io.Reader) {
	var body map[string]any
	if err := common.DecodeJsonBody(reader, &body); err != nil {
		r.record.CaptureError = "parse"
		return
	}
	r.input(body)
}
func (r *Capture) InputBytes(body []byte) {
	var parsed map[string]any
	if err := common.Unmarshal(body, &parsed); err != nil {
		r.record.CaptureError = "parse"
		return
	}
	r.input(parsed)
}
func (r *Capture) Fail(stage string) {
	if r.record.CaptureError == "" {
		r.record.CaptureError = stage
	}
}

// SetAudit attaches the completed policy evidence for this request.
func (r *Capture) SetAudit(audit *types.ConversationAudit) {
	r.audit = audit
}

// Finish queues only the bounded record; database or notification failure cannot change the reply.
func (r *Capture) Finish(status int, stream bool) {
	if r == nil || r.finished {
		return
	}
	r.finished = true
	r.record.StatusCode = status
	r.record.Stream = stream
	if status >= 400 {
		r.record.ResponseStatus = "error"
	}
	if r.record.ResponseStatus == "" {
		r.record.ResponseStatus = "complete"
		if stream {
			r.record.ResponseStatus = "interrupted"
		}
	}
	r.record.Truncated = r.in.truncated || r.out.truncated
	var inputRanges map[string]types.ConversationPartRanges
	if r.audit != nil {
		inputRanges = r.audit.InputRanges
		r.audit.InputRanges = nil
	}
	content := types.ConversationContent{Purpose: r.purpose, Input: r.in.content(inputRanges), Output: r.out.content(nil), Audit: r.audit}
	record := r.record
	if pendingRecords.Add(1) > maxPendingRecords {
		pendingRecords.Add(-1)
		if queueNoticePending.CompareAndSwap(false, true) {
			gopool.Go(func() {
				defer queueNoticePending.Store(false)
				service.NotifyConversationRetentionFailure(record.RequestID, "queue")
			})
		}
		return
	}
	gopool.Go(func() {
		defer pendingRecords.Add(-1)
		defer func() {
			if recover() != nil {
				service.NotifyConversationRetentionFailure(record.RequestID, "storage")
			}
		}()
		if record.CaptureError != "" {
			service.NotifyConversationRetentionFailure(record.RequestID, record.CaptureError)
		}
		if err := model.CreateConversationRecord(&record, content); err != nil {
			service.NotifyConversationRetentionFailure(record.RequestID, "storage")
		}
	})
}

type responseWriter struct {
	gin.ResponseWriter
	capture   *Capture
	mu        sync.Mutex
	body      []byte
	cut       bool
	stream    eventStream
	streaming bool
}

func (w *responseWriter) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	w.observe(data[:n])
	return n, err
}
func (w *responseWriter) WriteString(text string) (int, error) {
	n, err := w.ResponseWriter.WriteString(text)
	w.observe([]byte(text[:n]))
	return n, err
}
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *responseWriter) observe(data []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if strings.HasPrefix(strings.ToLower(w.Header().Get("Content-Type")), "text/event-stream") {
		w.streaming = true
		w.stream.write(w.capture, data)
		return
	}
	if len(w.body)+len(data) > maxJSONResponse {
		w.cut = true
		w.capture.Fail("parse")
	}
	w.body = append(w.body, data[:min(len(data), maxJSONResponse-len(w.body))]...)
}
func (w *responseWriter) finish() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.streaming {
		w.stream.finish(w.capture)
	} else if len(w.body) > 0 && !w.cut {
		var body map[string]any
		if err := common.Unmarshal(w.body, &body); err != nil {
			w.capture.Fail("parse")
		} else {
			w.capture.output(body, false)
		}
	}
	w.body = nil
	w.capture.Finish(w.Status(), w.streaming)
}

// AuditEvidence retains just the policy evidence on routes without a transcript.
func AuditEvidence(c *gin.Context) {
	c.Next()
	audit := requestplugin.ConversationAudit(c)
	if !audit.HasFindings() {
		return
	}
	r := New(c, audit.Protocol)
	r.audit = audit
	// A status code is visible here, but the response body was never observed.
	r.record.ResponseStatus = "unknown"
	stream := strings.HasPrefix(strings.ToLower(c.Writer.Header().Get("Content-Type")), "text/event-stream")
	r.Finish(c.Writer.Status(), stream)
}

// Middleware observes supported text endpoints after authentication and before ingress.
func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		protocol := ""
		switch {
		case path == "/v1/chat/completions" || path == "/v1/completions" || path == "/pg/chat/completions":
			protocol = "openai"
		case path == "/v1/messages":
			protocol = "claude"
		case path == "/v1/responses" || strings.HasPrefix(path, "/v1/responses/"):
			protocol = "openai_responses"
		case strings.HasSuffix(path, ":generateContent") || strings.HasSuffix(path, ":streamGenerateContent"):
			protocol = "gemini"
		default:
			AuditEvidence(c)
			return
		}
		if c.GetHeader("Upgrade") != "" {
			c.Next()
			return
		}
		r := New(c, protocol)
		if c.Request.Method != http.MethodGet && c.Request.Body != nil {
			storage, err := common.GetBodyStorage(c)
			if err != nil {
				r.Fail("capture")
			} else {
				reader, readErr := storage.NewReader()
				if readErr != nil {
					r.Fail("capture")
				} else {
					r.ReadInput(reader)
					_ = reader.Close()
				}
				c.Request.Body = io.NopCloser(storage)
			}
		}
		if protocol == "openai" || protocol == "openai_responses" || protocol == "claude" {
			// Only retained original message fields can receive highlight metadata.
			// The capture already limits the number of parts and their total text.
			lengths := make(map[string]int)
			for _, part := range r.in.parts {
				if strings.HasPrefix(part.key, "/") && part.Text != "" && (part.Kind == "text" || part.Kind == "context") {
					lengths[part.key] = jsplugin.UTF16Len(part.Text)
				}
			}
			common.SetContextKey(c, constant.ContextKeyConversationInputLengths, lengths)
		}
		writer := &responseWriter{ResponseWriter: c.Writer, capture: r}
		c.Writer = writer
		c.Next()
		r.audit = requestplugin.ConversationAudit(c)
		_, tracked := common.GetContextKey(c, constant.ContextKeyConversationAudit)
		if tracked && r.audit != nil && len(r.audit.Attempts) == 0 && (path == "/v1/chat/completions" || path == "/pg/chat/completions") {
			// A Chat call tracked from ingress with no attempts stopped locally.
			// A profile can first see a hit in the reply after an untracked send.
			r.audit.Attempts = append(r.audit.Attempts, types.ConversationAuditAttempt{Outcome: "not_sent"})
		}
		if r.record.Model == "" {
			r.record.Model = common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
		}
		writer.finish()
	}
}
