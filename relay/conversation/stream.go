package conversation

import (
	"bytes"
	"fmt"

	"github.com/QuantumNous/new-api/common"
)

const maxEventBytes = 1 << 20

// Event observes one complete JSON event after it was written to the client.
func (r *Capture) Event(data []byte) {
	if len(data) > maxEventBytes {
		r.Fail("parse")
		return
	}
	var event map[string]any
	if err := common.Unmarshal(data, &event); err != nil {
		r.Fail("parse")
		return
	}
	kind := str(event["type"])
	index := func(key string) int { v, _ := event[key].(float64); return int(v) }
	switch kind {
	case "response.output_text.delta", "response.text.delta", "response.audio_transcript.delta", "response.output_audio_transcript.delta":
		r.out.text("assistant", "text", fmt.Sprintf("responses:%d:%d", index("output_index"), index("content_index")), str(event["delta"]), "", "", 0, true)
	case "response.output_text.done", "response.text.done", "response.audio_transcript.done", "response.output_audio_transcript.done":
		text := str(event["text"])
		if text == "" {
			text = str(event["transcript"])
		}
		r.out.text("assistant", "text", fmt.Sprintf("responses:%d:%d", index("output_index"), index("content_index")), text, "", "", 0, false)
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		r.out.text("assistant", "tool_call", fmt.Sprintf("responses:%d:tool", index("output_index")), str(event["delta"]), str(event["name"]), str(event["call_id"]), 1, true)
	case "response.function_call_arguments.done", "response.custom_tool_call_input.done":
		arguments := str(event["arguments"])
		if kind == "response.custom_tool_call_input.done" {
			arguments = str(event["input"])
		}
		r.out.text("assistant", "tool_call", fmt.Sprintf("responses:%d:tool", index("output_index")), arguments, str(event["name"]), str(event["call_id"]), 1, false)
	case "response.output_item.added", "response.output_item.done":
		r.out.message(event["item"], fmt.Sprintf("responses:%d", index("output_index")), true, false)
	case "response.content_part.added", "response.content_part.done":
		part := object(event["part"])
		r.out.text("assistant", "text", fmt.Sprintf("responses:%d:%d", index("output_index"), index("content_index")), str(part["text"]), "", "", 0, false)
	case "response.reasoning_summary_text.delta":
		r.out.text("assistant", "reasoning", fmt.Sprintf("responses:%d:reasoning:%d", index("output_index"), index("summary_index")), str(event["delta"]), "", "", 1, true)
	case "response.reasoning_summary_text.done":
		r.out.text("assistant", "reasoning", fmt.Sprintf("responses:%d:reasoning:%d", index("output_index"), index("summary_index")), str(event["text"]), "", "", 1, false)
	case "response.completed", "response.done", "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
		response := object(event["response"])
		r.output(response, false)
		r.record.ResponseStatus = "complete"
		if kind == "response.failed" || str(response["status"]) == "failed" {
			r.record.ResponseStatus = "error"
		}
		if kind == "response.cancelled" || kind == "response.canceled" || kind == "response.incomplete" || str(response["status"]) == "incomplete" || str(response["status"]) == "cancelled" {
			r.record.ResponseStatus = "interrupted"
		}
	case "content_block_start":
		block := object(event["content_block"])
		key := fmt.Sprintf("claude:%d", index("index"))
		switch str(block["type"]) {
		case "tool_use":
			r.out.text("assistant", "tool_call", key, jsonText(block["input"]), str(block["name"]), str(block["id"]), 1, false)
		case "thinking":
			r.out.text("assistant", "reasoning", key, str(block["thinking"]), "", "", 1, false)
		default:
			r.out.text("assistant", "text", key, str(block["text"]), "", "", 0, false)
		}
	case "content_block_delta":
		delta := object(event["delta"])
		key := fmt.Sprintf("claude:%d", index("index"))
		switch str(delta["type"]) {
		case "input_json_delta":
			for i := range r.out.parts {
				if r.out.parts[i].key == key && r.out.parts[i].Text == "{}" {
					r.out.parts[i].Text = ""
				}
			}
			r.out.text("assistant", "tool_call", key, str(delta["partial_json"]), "", "", 1, true)
		case "thinking_delta":
			r.out.text("assistant", "reasoning", key, str(delta["thinking"]), "", "", 1, true)
		default:
			r.out.text("assistant", "text", key, str(delta["text"]), "", "", 0, true)
		}
	case "message_start":
		r.output(object(event["message"]), false)
	case "message_stop":
		r.record.ResponseStatus = "complete"
	case "error":
		r.record.ResponseStatus = "error"
	default:
		r.output(event, true)
	}
}

type eventStream struct {
	line, payload []byte
	skip          bool
}

func (s *eventStream) write(r *Capture, data []byte) {
	for len(data) > 0 {
		end := bytes.IndexByte(data, '\n')
		if end < 0 {
			if !s.skip {
				if len(s.line)+len(data) > maxEventBytes {
					s.skip = true
					s.line = nil
					s.payload = nil
					r.Fail("parse")
				} else {
					s.line = append(s.line, data...)
				}
			}
			return
		}
		if !s.skip {
			if len(s.line)+end > maxEventBytes {
				s.skip = true
				s.line = nil
				s.payload = nil
				r.Fail("parse")
			} else {
				s.line = append(s.line, data[:end]...)
			}
		}
		blank := end == 0 && len(s.line) == 0 || end == 1 && data[0] == '\r' && len(s.line) == 0 || len(s.line) == 1 && s.line[0] == '\r'
		if !s.skip {
			s.consumeLine(r)
		} else if blank {
			s.skip = false
		}
		s.line = s.line[:0]
		data = data[end+1:]
	}
}
func (s *eventStream) consumeLine(r *Capture) {
	line := bytes.TrimSuffix(s.line, []byte("\r"))
	if len(line) == 0 {
		s.dispatch(r)
		return
	}
	if !bytes.HasPrefix(line, []byte("data:")) {
		return
	}
	value := bytes.TrimPrefix(line[5:], []byte(" "))
	if len(s.payload)+len(value)+1 > maxEventBytes {
		s.skip = true
		s.payload = nil
		r.Fail("parse")
		return
	}
	if len(s.payload) > 0 {
		s.payload = append(s.payload, '\n')
	}
	s.payload = append(s.payload, value...)
}
func (s *eventStream) dispatch(r *Capture) {
	if len(s.payload) == 0 {
		return
	}
	if bytes.Equal(bytes.TrimSpace(s.payload), []byte("[DONE]")) {
		r.record.ResponseStatus = "complete"
	} else {
		r.Event(s.payload)
	}
	s.payload = s.payload[:0]
}
func (s *eventStream) finish(r *Capture) {
	if s.skip {
		return
	}
	if len(s.line) > 0 {
		s.consumeLine(r)
	}
	s.dispatch(r)
}
