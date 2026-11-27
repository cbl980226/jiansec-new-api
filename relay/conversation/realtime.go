package conversation

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Realtime keeps client text until the response that consumes it begins.
// Both socket readers call it, while only the bounded copies live here.
type Realtime struct {
	mu             sync.Mutex
	template       *Capture
	pending        *Capture
	responses      map[string]*Capture
	latestID       string
	sequence       int
	transcriptions int
	closed         bool
	audioSeen      bool
}

func NewRealtime(c *gin.Context) *Realtime {
	template := New(c, "openai_realtime")
	return &Realtime{template: template, pending: &Capture{record: template.record, purpose: template.purpose}, responses: make(map[string]*Capture)}
}
func (s *Realtime) ClientEvent(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if gjson.GetBytes(data, "type").Str == "input_audio_buffer.append" {
		if !s.audioSeen {
			s.pending.in.text("user", "media", "audio-pending", mediaText(map[string]any{"type": "audio"}), "", "", 1, false)
			s.audioSeen = true
		}
		return
	}
	if len(data) > maxJSONResponse {
		s.pending.Fail("parse")
		return
	}
	var event map[string]any
	if err := common.Unmarshal(data, &event); err != nil {
		s.pending.Fail("parse")
		return
	}
	switch str(event["type"]) {
	case "session.update":
		s.pending.input(object(event["session"]))
	case "conversation.item.create":
		s.pending.in.message(event["item"], "", false, false)
	case "response.create":
		s.pending.input(object(event["response"]))
	case "input_audio_buffer.append":
		if !s.audioSeen {
			s.pending.in.text("user", "media", "audio-pending", mediaText(map[string]any{"type": "audio"}), "", "", 1, false)
			s.audioSeen = true
		}
	}
}
func (s *Realtime) begin(id string) *Capture {
	if current := s.responses[id]; current != nil {
		return current
	}
	current := s.pending
	current.record.CreatedAt = time.Now().Unix()
	current.record.RequestID = fmt.Sprintf("%s-rt-%d", s.template.record.RequestID, s.sequence)
	s.sequence++
	s.responses[id], s.latestID = current, id
	s.pending = &Capture{record: s.template.record, purpose: s.template.purpose}
	s.audioSeen = false
	return current
}

// Audit associates a client event with the next turn and a reply with its server response ID.
func (s *Realtime) Audit(responseID string, evidence *types.ConversationAudit) {
	if evidence == nil || (!evidence.HasFindings() && !evidence.InspectionFailed) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	target := s.pending
	if responseID != "" {
		target = s.begin(responseID)
	}
	if target.audit == nil {
		target.audit = evidence
		return
	}
	audit := target.audit
	audit.InspectionFailed = audit.InspectionFailed || evidence.InspectionFailed
	if audit.HitsBySource == nil && len(evidence.HitsBySource) > 0 {
		audit.HitsBySource = make(types.ConversationHitCounts)
	}
	for source, incomingCategories := range evidence.HitsBySource {
		categories := audit.HitsBySource[source]
		if categories == nil {
			audit.HitsBySource[source] = incomingCategories
			continue
		}
		for category, incoming := range incomingCategories {
			prior := categories[category]
			if prior == nil {
				categories[category] = incoming
				continue
			}
			prior.Count += incoming.Count
			for name, n := range incoming.Rules {
				prior.Rules[name] += n
			}
		}
	}
	const maxFindings = 64
	for _, category := range evidence.MatchedCategories {
		if !slices.Contains(audit.MatchedCategories, category) {
			audit.MatchedCategories = append(audit.MatchedCategories, category)
		}
	}
	n := min(max(0, maxFindings-len(audit.Findings)), len(evidence.Findings))
	audit.Findings = append(audit.Findings, evidence.Findings[:n]...)
	audit.OmittedFindings += evidence.OmittedFindings + len(evidence.Findings) - n
}
func (s *Realtime) ServerEvent(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	kindHint := gjson.GetBytes(data, "type").Str
	if kindHint == "response.audio.delta" || kindHint == "response.output_audio.delta" {
		return
	}
	if len(data) > maxEventBytes {
		if current := s.responses[s.latestID]; current != nil {
			current.Fail("parse")
		} else {
			s.pending.Fail("parse")
		}
		return
	}
	var event map[string]any
	if err := common.Unmarshal(data, &event); err != nil {
		if current := s.responses[s.latestID]; current != nil {
			current.Fail("parse")
		} else {
			s.pending.Fail("parse")
		}
		return
	}
	kind := str(event["type"])
	if kind == "session.created" || kind == "session.updated" {
		if s.template.record.SessionID == "" {
			id := str(object(event["session"])["id"])
			if id != "" {
				s.template.record.SessionID = sessionID(id)
				s.pending.record.SessionID = s.template.record.SessionID
			}
		}
		return
	}

	if kind == "input_audio_buffer.committed" {
		itemID := str(event["item_id"])
		if itemID == "" {
			s.pending.Fail("parse")
			return
		}
		linked := false
		for i := range s.pending.in.parts {
			part := &s.pending.in.parts[i]
			if part.key == "audio-pending" {
				part.key = "audio:" + itemID
				part.CallID, _ = clip(itemID, 255)
				linked = true
				break
			}
		}
		if !linked {
			s.pending.in.text("user", "media", "audio:"+itemID, mediaText(map[string]any{"type": "audio"}), "", itemID, 1, false)
		}
		s.audioSeen = false
		return
	}
	if kind == "conversation.item.input_audio_transcription.completed" {
		// Transcription can follow response.done or a later response.created.
		// Keep the provider's item identity instead of assigning it by arrival time.
		transcription := &Capture{record: s.template.record, purpose: s.template.purpose}
		transcription.record.RequestID = fmt.Sprintf("%s-transcript-%d", s.template.record.RequestID, s.transcriptions)
		s.transcriptions++
		transcription.record.CreatedAt = time.Now().Unix()
		transcription.record.Protocol = "openai_realtime_transcription"
		transcription.record.ResponseStatus = "complete"
		itemID := str(event["item_id"])
		if itemID == "" {
			transcription.Fail("parse")
		}
		transcription.in.text("user", "text", "", str(event["transcript"]), "", itemID, 0, false)
		transcription.Finish(200, true)
		return
	}
	id := str(event["response_id"])
	if id == "" {
		id = str(object(event["response"])["id"])
	}
	if id == "" {
		id = s.latestID
	}
	current := s.responses[id]
	if current == nil {
		if kind != "response.created" && kind != "response.done" && kind != "error" {
			return
		}
		current = s.begin(id)
	}
	current.Event(data)
	if kind == "response.done" {
		current.Finish(200, true)
		delete(s.responses, id)
		if id == s.latestID {
			s.latestID = ""
			if len(s.responses) == 1 {
				for remaining := range s.responses {
					s.latestID = remaining
				}
			}
		}
	}
}
func (s *Realtime) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	for _, current := range s.responses {
		current.Finish(200, true)
	}
	clear(s.responses)
	if len(s.pending.in.parts) > 0 || s.pending.record.CaptureError != "" || s.pending.audit != nil {
		s.pending.record.CreatedAt = time.Now().Unix()
		s.pending.record.RequestID = fmt.Sprintf("%s-rt-%d", s.template.record.RequestID, s.sequence)
		s.pending.Finish(200, true)
	}
}
