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
	d.put(key, types.ConversationPart{Role: role, Kind: kind, Text: text, Name: name, CallID: callID}, priority, appendText, kind == "tool_call" || kind == "tool_result" || name == "Tool definition")
}
func (d *direction) message(v any, key string, output bool, appendText bool) {
	if key == "" {
		key = fmt.Sprintf("input:%d", d.next)
		d.next++
	}
	m := object(v)
	role := str(m["role"])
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
	if role == "user" && !output && userMessageHasContent(m) {
		d.newUserMessage()
		priority = 0
	}
	if role == "tool" || role == "function" {
		priority, kind = 1, "tool_result"
	}
	name, callID := str(m["name"]), str(m["tool_call_id"])
	if callID == "" {
		callID = str(m["call_id"])
	}
	switch str(m["type"]) {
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
	case "function_call_output", "custom_tool_call_output", "tool_result":
		content := m["output"]
		if content == nil {
			content = m["content"]
		}
		if callID == "" {
			callID = str(m["tool_use_id"])
		}
		d.text("tool", "tool_result", key+":tool", toolResultText(content), name, callID, 1, appendText)
		return
	case "reasoning":
		for i, item := range array(m["summary"]) {
			d.text("assistant", "reasoning", fmt.Sprintf("%s:reasoning:%d", key, i), str(object(item)["text"]), "", "", 1, appendText)
		}
		return
	}
	content := m["content"]
	if content == nil {
		content = m["parts"]
	}
	if kind == "tool_result" {
		d.text(role, kind, key+":0", toolResultText(content), name, callID, 1, appendText)
		return
	}
	if s, ok := content.(string); ok {
		d.text(role, kind, key+":0", s, name, callID, priority, appendText)
	}
	for i, item := range array(content) {
		part := object(item)
		partKey := fmt.Sprintf("%s:%d", key, i)
		ptype := str(part["type"])
		switch ptype {
		case "tool_use", "function_call", "custom_tool_call", "tool_result", "function_call_output", "custom_tool_call_output":
			d.message(part, partKey, output, appendText)
		case "thinking", "reasoning":
			text := str(part["thinking"])
			if text == "" {
				text = str(part["text"])
			}
			d.text(role, "reasoning", partKey, text, "", "", 1, appendText)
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
			} else if f := object(part["functionResponse"]); f != nil {
				d.text("tool", "tool_result", partKey, jsonText(f["response"]), str(f["name"]), str(f["id"]), 1, false)
			} else {
				text := str(part["text"])
				if text == "" {
					text = str(part["refusal"])
				}
				pk, partPriority := kind, priority
				if part["thought"] == true {
					pk, partKey, partPriority = "reasoning", partKey+":reasoning", 1
				}
				d.text(role, pk, partKey, text, name, callID, partPriority, appendText)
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
	for _, field := range []string{"reasoning_content", "reasoning"} {
		d.text(role, "reasoning", key+":"+field, str(m[field]), "", "", 1, appendText)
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
	for _, tool := range array(body["tools"]) {
		declarations := array(object(tool)["functionDeclarations"])
		if declarations == nil {
			declarations = array(object(tool)["function_declarations"])
		}
		if declarations == nil {
			declarations = []any{tool}
		}
		for _, definition := range declarations {
			r.in.text("system", "context", "", jsonText(definition), "Tool definition", "", 1, false)
		}
	}
	for _, key := range []string{"messages", "input", "contents"} {
		if s, ok := body[key].(string); ok {
			r.in.newUserMessage()
			r.in.text("user", "text", "", s, "", "", 0, false)
		}
		for _, m := range array(body[key]) {
			r.in.message(m, "", false, false)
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

// A Claude tool result is carried in a user envelope but is not a new user question.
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
		kind := str(part["type"])
		if kind != "tool_result" && kind != "function_call_output" && kind != "custom_tool_call_output" && part["functionResponse"] == nil {
			return true
		}
	}
	return false
}

func toolResultText(value any) string {
	items, ok := value.([]any)
	if !ok {
		return jsonText(value)
	}
	var text strings.Builder
	for _, item := range items {
		part := object(item)
		if part == nil {
			text.WriteString(jsonText(item))
		} else if str(part["type"]) == "text" || str(part["type"]) == "input_text" || str(part["type"]) == "output_text" {
			text.WriteString(str(part["text"]))
		} else {
			text.WriteString(mediaText(part))
		}
		if text.Len() > toolBudget {
			break
		}
	}
	return text.String()
}
