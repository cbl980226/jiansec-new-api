package conversation

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
)

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func array(v any) []any           { a, _ := v.([]any); return a }
func str(v any) string            { s, _ := v.(string); return s }
func jsonText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := common.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}
func (d *direction) text(role, kind, key, text, name, callID string, priority int, appendText bool) {
	if text == "" && name == "" && callID == "" {
		return
	}
	d.put(key, types.ConversationPart{Role: role, Kind: kind, Text: text, Name: name, CallID: callID}, priority, appendText, kind == "tool_call")
}
func (d *direction) message(v any, key string, output bool, appendText bool) {
	m := object(v)
	role := str(m["role"])
	messageType := str(m["type"])
	if role == "tool" || role == "function" || omittedConversationPartType(messageType) {
		return
	}
	if key == "" {
		key = fmt.Sprintf("input:%d", d.next)
		d.next++
	}
	if role == "" {
		if output {
			role = "assistant"
		} else {
			role = "user"
		}
	}
	if role == "model" {
		role = "assistant"
	}
	priority, kind := 3, "text"
	if output {
		priority = 0
	}
	if role == "system" || role == "developer" {
		priority, kind = 2, "context"
	}
	name, callID := str(m["name"]), str(m["tool_call_id"])
	if callID == "" {
		callID = str(m["call_id"])
	}
	switch messageType {
	case "function_call", "custom_tool_call", "tool_use":
		args := m["arguments"]
		if args == nil {
			args = m["input"]
		}
		if args == nil {
			args = ""
		}
		if callID == "" {
			callID = str(m["id"])
		}
		d.text("assistant", "tool_call", key+":tool", jsonText(args), name, callID, 1, appendText)
		return
	}
	if role == "user" && !output && userMessageHasContent(m) {
		d.newUserMessage()
		priority = 0
	}
	content := m["content"]
	if content == nil {
		content = m["parts"]
	}
	// Retained input text uses its original field path. Other parts keep their
	// accumulation keys, including transcripts derived from media.
	sourceContent := strings.HasPrefix(key, "/") && m["content"] != nil
	if s, ok := content.(string); ok {
		contentKey := key + ":0"
		if sourceContent {
			contentKey = key + "/content"
		}
		d.text(role, kind, contentKey, s, name, callID, priority, appendText)
	}
	for i, item := range array(content) {
		part := object(item)
		partType := str(part["type"])
		if omittedConversationPartType(partType) {
			continue
		}
		partKey := fmt.Sprintf("%s:%d", key, i)
		switch partType {
		case "tool_use", "function_call", "custom_tool_call":
			d.message(part, partKey, output, appendText)
		case "image", "image_url", "input_image", "input_audio", "audio", "output_audio", "file", "input_file", "document", "video":
			d.text(role, "media", partKey+":media", mediaText(part), "", "", priority, false)
			d.text(role, "text", partKey, str(part["transcript"]), "", "", priority, appendText)
		default:
			if part["inlineData"] != nil || part["inline_data"] != nil || part["fileData"] != nil || part["file_data"] != nil {
				d.text(role, "media", partKey+":media", mediaText(part), "", "", priority, false)
				d.text(role, "text", partKey, str(part["transcript"]), "", "", priority, appendText)
			} else if f := object(part["functionCall"]); f != nil {
				toolKey := partKey + ":function_call"
				if id := str(f["id"]); id != "" {
					toolKey = key + ":function_call:" + id
				} else if appendText {
					toolKey = fmt.Sprintf("%s:function_call:%d", key, d.next)
					d.next++
				}
				d.text("assistant", "tool_call", toolKey, jsonText(f["args"]), str(f["name"]), str(f["id"]), 1, false)
			} else if object(part["functionResponse"]) == nil && part["thought"] != true {
				text := str(part["text"])
				if text == "" {
					text = str(part["refusal"])
				} else if sourceContent {
					partKey = fmt.Sprintf("%s/content/%d/text", key, i)
				}
				d.text(role, kind, partKey, text, name, callID, priority, appendText)
			}
		}
	}
	for i, item := range array(m["tool_calls"]) {
		t := object(item)
		if index, ok := t["index"].(float64); ok {
			i = int(index)
		}
		f := object(t["function"])
		d.text("assistant", "tool_call", fmt.Sprintf("%s:tool:%d", key, i), str(f["arguments"]), str(f["name"]), str(t["id"]), 1, appendText)
	}
	if f := object(m["function_call"]); f != nil {
		d.text("assistant", "tool_call", key+":tool:0", str(f["arguments"]), str(f["name"]), "", 1, appendText)
	}
}
func mediaText(part map[string]any) string {
	metadata := map[string]any{"type": str(part["type"]), "metadata_missing": true}
	if metadata["type"] == "" {
		metadata["type"] = "attachment"
	}
	for _, source := range []map[string]any{part, object(part["source"]), object(part["file"]), object(part["image_url"]), object(part["inlineData"]), object(part["inline_data"]), object(part["fileData"]), object(part["file_data"]), object(part["input_audio"])} {
		for _, key := range []string{"filename", "file_id", "mime_type", "mimeType", "media_type", "format", "size", "width", "height", "detail"} {
			if value, ok := source[key]; ok {
				switch scalar := value.(type) {
				case string:
					value, _ = clip(scalar, 512)
				case float64, bool:
				default:
					continue
				}
				metadata[key] = value
				metadata["metadata_missing"] = false
			}
		}
		for _, key := range []string{"url", "file_url", "file_uri", "fileUri", "image_url"} {
			url := str(source[key])
			if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
				metadata["url"], _ = clip(url, 2048)
				metadata["metadata_missing"] = false
			}
			if strings.HasPrefix(url, "data:") {
				mime, _, _ := strings.Cut(strings.TrimPrefix(url, "data:"), ";")
				metadata["mime_type"], _ = clip(mime, 128)
				metadata["metadata_missing"] = false
			}
		}
	}

	for _, alias := range []string{"mimeType", "media_type"} {
		if metadata["mime_type"] == nil && metadata[alias] != nil {
			metadata["mime_type"] = metadata[alias]
		}
	}
	missing := make([]string, 0, 4)
	for _, field := range []string{"filename", "mime_type", "size", "url"} {
		if metadata[field] == nil || metadata[field] == "" {
			missing = append(missing, field)
		}
	}
	metadata["missing"] = missing
	metadata["metadata_missing"] = len(missing) > 0
	return jsonText(metadata)
}
func (r *Capture) input(body map[string]any) {
	if value := str(body["model"]); value != "" {
		r.record.Model, _ = clip(value, 255)
	}
	metadata := object(body["metadata"])
	if r.purpose == "" {
		r.purpose = requestPurpose(str(metadata["request_purpose"]))
	}
	if r.record.SessionID == "" {
		var userIDMetadata map[string]any
		_ = common.UnmarshalJsonStr(str(metadata["user_id"]), &userIDMetadata)
		for _, v := range []any{metadata["session_id"], metadata["conversation_id"], metadata["thread_id"], userIDMetadata["session_id"]} {
			if id := sessionID(str(v)); id != "" {
				r.record.SessionID = id
				break
			}
		}
	}
	// Responses accepts either a conversation ID or an object with an ID.
	// Realtime uses this field for modes such as "auto" and "none".
	if r.record.SessionID == "" && r.record.Protocol != "openai_realtime" {
		value := body["conversation"]
		if id := object(value)["id"]; id != nil && r.record.Protocol == "openai_responses" {
			value = id
		}
		r.record.SessionID = sessionID(str(value))
	}
	for _, key := range []string{"instructions", "system"} {
		if s, ok := body[key].(string); ok {
			r.in.text("system", "context", "", s, "", "", 2, false)
		} else if body[key] != nil {
			r.in.message(map[string]any{"role": "system", "content": body[key]}, "", false, false)
		}
	}
	if v := body["systemInstruction"]; v != nil {
		r.in.message(map[string]any{"role": "system", "parts": object(v)["parts"]}, "", false, false)
	}
	if v := body["system_instruction"]; v != nil {
		r.in.message(map[string]any{"role": "system", "parts": object(v)["parts"]}, "", false, false)
	}
	for _, key := range []string{"messages", "input", "contents"} {
		responsesInput := key == "input" && r.record.Protocol == "openai_responses"
		if s, ok := body[key].(string); ok {
			sourcePath := ""
			if responsesInput {
				sourcePath = "/input"
			}
			r.in.newUserMessage()
			r.in.text("user", "text", sourcePath, s, "", "", 0, false)
		}
		for i, m := range array(body[key]) {
			messageKey := ""
			switch {
			case key == "messages" && r.record.Protocol == "openai":
				messageKey = fmt.Sprintf("/messages/%d", i)
			case str(object(m)["role"]) == "user" && (responsesInput || key == "messages" && r.record.Protocol == "claude"):
				messageKey = fmt.Sprintf("/%s/%d", key, i)
			}
			r.in.message(m, messageKey, false, false)
		}
	}
	if v := body["prompt"]; v != nil {
		r.in.newUserMessage()
		r.in.text("user", "text", "", jsonText(v), "", "", 0, false)
	}
}
func (r *Capture) output(body map[string]any, stream bool) {
	if r.record.Model == "" {
		r.record.Model, _ = clip(str(body["model"]), 255)
	}
	switch str(body["status"]) {
	case "completed":
		r.record.ResponseStatus = "complete"
	case "failed":
		r.record.ResponseStatus = "error"
	case "incomplete", "cancelled":
		r.record.ResponseStatus = "interrupted"
	}
	for i, item := range array(body["choices"]) {
		choice := object(item)
		key := fmt.Sprintf("chat:%d", i)
		if index, ok := choice["index"].(float64); ok {
			key = fmt.Sprintf("chat:%d", int(index))
		}
		if m := choice["message"]; m != nil {
			r.out.message(m, key, true, false)
		}
		if m := choice["delta"]; m != nil {
			r.out.message(m, key, true, true)
		}
		r.out.text("assistant", "text", key+":0", str(choice["text"]), "", "", 0, stream)
		if choice["finish_reason"] != nil {
			r.record.ResponseStatus = "complete"
		}
	}
	for i, item := range array(body["output"]) {
		r.out.message(item, fmt.Sprintf("responses:%d", i), true, false)
	}
	if body["content"] != nil {
		r.out.message(body, "claude", true, false)
	}
	for i, item := range array(body["candidates"]) {
		c := object(item)
		r.out.message(c["content"], fmt.Sprintf("gemini:%d", i), true, stream)
		if str(c["finishReason"]) != "" {
			r.record.ResponseStatus = "complete"
		}
	}
	if body["error"] != nil {
		r.record.ResponseStatus = "error"
	}
}

func omittedConversationPartType(kind string) bool {
	switch kind {
	case "function_call_output", "custom_tool_call_output", "tool_result",
		"reasoning", "reasoning_text", "thinking", "redacted_thinking":
		return true
	}
	return false
}

// Some protocols carry tool results in a user envelope.
func userMessageHasContent(message map[string]any) bool {
	content := message["content"]
	if content == nil {
		content = message["parts"]
	}
	if _, ok := content.(string); ok {
		return true
	}
	for _, item := range array(content) {
		part := object(item)
		if !omittedConversationPartType(str(part["type"])) && part["functionResponse"] == nil && part["thought"] != true {
			return true
		}
	}
	return false
}
