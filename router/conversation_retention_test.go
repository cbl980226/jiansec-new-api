package router

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// The public surface is the real model route followed by the administrator API.
func newConversationAdminAPI(t *testing.T, h *relayHarness) (*gin.Engine, string, string) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = maps.Clone(previousOptions)
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	require.NoError(t, model.DB.AutoMigrate(&model.ConversationRecord{}, &model.ConversationBody{}, &model.UserSession{}, &model.AuditLog{}, &model.SystemTask{}))
	admin := model.User{Username: "retention-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "retention-admin"}
	require.NoError(t, model.DB.Create(&admin).Error)
	var user model.User
	require.NoError(t, model.DB.First(&user, h.userID).Error)
	user.AuthVersion = 1
	require.NoError(t, model.DB.Model(&user).Update("auth_version", 1).Error)
	tokens := make([]string, 0, 2)
	for _, actor := range []model.User{admin, user} {
		now := time.Now().Unix()
		sid := fmt.Sprintf("retention-%d", actor.Id)
		require.NoError(t, model.CreateUserSession(&model.UserSession{SID: sid, UserID: actor.Id, Version: 1, UserAuthVersion: 1, Status: model.UserSessionStatusActive, RefreshHash: "test-refresh-" + sid, LoginMethod: "password", LastActiveAt: now, ExpiresAt: now + 3600}))
		token, _, err := service.IssueAccessToken(service.AuthIdentity{UserID: actor.Id, SessionID: sid, UserAuthVersion: 1, SessionVersion: 1})
		require.NoError(t, err)
		tokens = append(tokens, token)
	}
	api := gin.New()
	SetApiRouter(api)
	return api, tokens[0], tokens[1]
}

func conversationAPIRequest(t *testing.T, api http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	api.ServeHTTP(response, request)
	return response
}

func TestConversationRetentionThroughRelay(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, userToken := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	result := h.post(t, "/v1/chat/completions", relayTestBody)
	require.Equal(t, http.StatusOK, result.status)
	response := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records", adminToken, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var listed struct {
		Success bool `json:"success"`
		Data    struct {
			Items []struct {
				model.ConversationRecord
				Title        string   `json:"title"`
				RequestCount int64    `json:"request_count"`
				Models       []string `json:"models"`
			} `json:"items"`
			Total int64 `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &listed))
	require.True(t, listed.Success, response.Body.String())
	require.EqualValues(t, 1, listed.Data.Total)
	require.Len(t, listed.Data.Items, 1)
	entry := listed.Data.Items[0]
	assert.Equal(t, h.userID, entry.UserID)
	assert.Equal(t, h.tokenID, entry.TokenID)
	assert.Equal(t, relayTestModel, entry.Model)
	assert.Empty(t, entry.SessionID, "a missing conversation identity must not prevent retention")
	assert.Empty(t, entry.ConversationKey)
	assert.Equal(t, "hello there", entry.Title)
	assert.EqualValues(t, 1, entry.RequestCount)
	assert.Equal(t, []string{relayTestModel}, entry.Models)
	assert.NotContains(t, response.Body.String(), `"input":`, "list responses expose the title, not the full retained body")
	assert.NotContains(t, response.Body.String(), `"output":`)
	detailPath := fmt.Sprintf("/api/conversation-retention/records/%d", entry.ID)
	detailResponse := conversationAPIRequest(t, api, http.MethodGet, detailPath, adminToken, "")
	require.Equal(t, http.StatusOK, detailResponse.Code)
	var detail struct {
		Data model.ConversationDetail `json:"data"`
	}
	require.NoError(t, common.Unmarshal(detailResponse.Body.Bytes(), &detail))
	assert.Contains(t, detail.Data.Input, types.ConversationPart{Role: "user", Kind: "text", Text: "hello there"})
	assert.Contains(t, detail.Data.Output, types.ConversationPart{Role: "assistant", Kind: "text", Text: "hi"})
	assert.NotContains(t, detailResponse.Body.String(), "upstream-test-key")
	assert.NotContains(t, detailResponse.Body.String(), relayTestToken)
	for _, endpoint := range []string{"/api/conversation-retention/records", detailPath, "/api/conversation-retention/settings"} {
		assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, endpoint, userToken, "").Code, endpoint)
	}
}

func TestConversationRetentionBudgetsPreserveRelay(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, _ := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	history := strings.Repeat("历史上下文", 20000)
	arguments := strings.Repeat("tool-data-", 2000)
	answer := "current-answer-" + strings.Repeat("答", 24000) + "-answer-tail"
	requestBody, err := common.Marshal(map[string]any{
		"model": relayTestModel, "max_tokens": 32,
		"messages": []map[string]any{{"role": "user", "content": history}, {"role": "assistant", "content": "old answer"}, {"role": "user", "content": "当前问题必须保留"}},
		"tools":    []any{map[string]any{"type": "function", "function": map[string]any{"name": "lookup", "description": arguments, "parameters": map[string]any{"type": "object"}}}},
	})
	require.NoError(t, err)
	h.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
		w.Header().Set("Content-Type", "application/json")
		body, encodeErr := common.Marshal(map[string]any{"id": "retained", "object": "chat.completion", "model": relayTestModel, "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": answer, "tool_calls": []any{map[string]any{"id": "call-1", "type": "function", "function": map[string]any{"name": "lookup", "arguments": arguments}}}}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 10, "total_tokens": 20}})
		if encodeErr != nil {
			panic(encodeErr)
		}
		_, _ = w.Write(body)
	}
	result := h.post(t, "/v1/chat/completions", string(requestBody))
	require.Equal(t, http.StatusOK, result.status)
	assert.Contains(t, result.body, "-answer-tail", "retention must not truncate the client response")
	var forwarded struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, common.Unmarshal([]byte(h.upstream.captured()[0].Body), &forwarded))
	assert.Equal(t, len(history), len(forwarded.Messages[0].Content), "retention must not truncate the provider request")
	response := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records", adminToken, "")
	require.Equal(t, http.StatusOK, response.Code)
	var listed struct {
		Data struct {
			Items []model.ConversationRecord `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &listed))
	require.Len(t, listed.Data.Items, 1)
	response = conversationAPIRequest(t, api, http.MethodGet, fmt.Sprintf("/api/conversation-retention/records/%d", listed.Data.Items[0].ID), adminToken, "")
	var detail struct {
		Data model.ConversationDetail `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &detail))
	assert.True(t, detail.Data.Truncated)
	assert.Contains(t, detail.Data.Input, types.ConversationPart{Role: "user", Kind: "text", Text: "当前问题必须保留"})
	for _, parts := range [][]types.ConversationPart{detail.Data.Input, detail.Data.Output} {
		bytesKept := 0
		for _, part := range parts {
			bytesKept += len(part.Text)
			if strings.HasPrefix(part.Kind, "tool_") {
				assert.LessOrEqual(t, len(part.Text), 8*1024)
			}
		}
		assert.LessOrEqual(t, bytesKept, 64*1024)
	}
	assert.NotContains(t, response.Body.String(), "-answer-tail")
}

func TestConversationRetentionStreamingToolBudget(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, _ := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	toolArguments := `{"query":"` + strings.Repeat("tool-data-", 2000) + `"}`
	answer := "current-answer-" + strings.Repeat("答", 20000) + "-retained-tail"
	events := []any{
		map[string]any{"id": "stream-1", "model": relayTestModel, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call-1", "type": "function", "function": map[string]any{"name": "lookup", "arguments": toolArguments[:1000]}}}}}}},
		map[string]any{"id": "stream-1", "model": relayTestModel, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": toolArguments[1000:]}}}}}}},
		map[string]any{"id": "stream-1", "model": relayTestModel, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": answer}, "finish_reason": "stop"}}},
		map[string]any{"id": "stream-1", "model": relayTestModel, "choices": []any{}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 10, "total_tokens": 20}},
	}
	var frames []string
	for _, event := range events {
		encoded, err := common.Marshal(event)
		require.NoError(t, err)
		frames = append(frames, "data: "+string(encoded)+"\n\n")
	}
	frames = append(frames, "data: [DONE]\n\n")
	h.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range frames {
			_, _ = w.Write([]byte(frame))
			w.(http.Flusher).Flush()
		}
	}
	result := h.post(t, "/v1/chat/completions", `{"model":"`+relayTestModel+`","messages":[{"role":"user","content":"current question"}],"stream":true,"max_tokens":32}`)
	require.Equal(t, http.StatusOK, result.status)
	assert.Contains(t, result.body, "-retained-tail")
	assert.Contains(t, result.body, "[DONE]")
	response := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records", adminToken, "")
	var listed struct {
		Data struct {
			Items []model.ConversationRecord `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &listed))
	require.Len(t, listed.Data.Items, 1)
	response = conversationAPIRequest(t, api, http.MethodGet, fmt.Sprintf("/api/conversation-retention/records/%d", listed.Data.Items[0].ID), adminToken, "")
	var detail struct {
		Data model.ConversationDetail `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &detail))
	assert.Empty(t, detail.Data.CaptureError)
	assert.True(t, detail.Data.Stream)
	assert.True(t, detail.Data.Truncated)
	var answerText string
	var toolParts []types.ConversationPart
	bytesKept := 0
	for _, part := range detail.Data.Output {
		bytesKept += len(part.Text)
		if part.Kind == "text" {
			answerText += part.Text
		}
		if part.Kind == "tool_call" {
			toolParts = append(toolParts, part)
		}
	}
	assert.Equal(t, len(answer), len(answerText))
	assert.True(t, strings.HasPrefix(answerText, "current-answer-"))
	assert.True(t, strings.HasSuffix(answerText, "-retained-tail"))
	require.Len(t, toolParts, 1)
	assert.Equal(t, "call-1", toolParts[0].CallID)
	assert.True(t, toolParts[0].Truncated)
	assert.LessOrEqual(t, len(toolParts[0].Text), 8*1024)
	assert.LessOrEqual(t, bytesKept, 64*1024)
}

func TestConversationRetentionFailureLeavesModelResponse(t *testing.T) {
	h := newRelayHarness(t)
	// There are no notification recipients until after this request. Delivery
	// and its rate limiter are exercised by the existing notification fixture.
	require.NoError(t, model.DB.AutoMigrate(&model.ConversationRecord{}, &model.ConversationBody{}, &model.SystemTask{}))
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	const failure = "retention:test-storage-failure"
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register(failure, func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "ConversationBody" {
			tx.AddError(errors.New("fixture storage unavailable"))
		}
	}))
	t.Cleanup(func() { model.DB.Callback().Create().Remove(failure) })
	result := h.post(t, "/v1/chat/completions", relayTestBody)
	require.Equal(t, http.StatusOK, result.status)
	assert.Contains(t, result.body, `"content":"hi"`)
	assert.NotContains(t, result.body, "storage unavailable")
	api, adminToken, _ := newConversationAdminAPI(t, h)
	response := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records", adminToken, "")
	require.Equal(t, http.StatusOK, response.Code)
	var listed struct {
		Data struct {
			Total int64 `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &listed))
	assert.Zero(t, listed.Data.Total, "a body failure must not leave an apparently complete record")
}

func TestConversationRetentionAdminManagement(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, userToken := newConversationAdminAPI(t, h)
	previous := *operation_setting.GetConversationRetentionSetting()
	t.Cleanup(func() { *operation_setting.GetConversationRetentionSetting() = previous })
	response := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/settings", adminToken, "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"retention_days":90`)
	for _, days := range []int{0, -1, 3651} {
		response = conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/settings", adminToken, fmt.Sprintf(`{"retention_days":%d}`, days))
		assert.Equal(t, http.StatusBadRequest, response.Code)
	}
	response = conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/settings", adminToken, `{"retention_days":30}`)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	response = conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/settings", adminToken, "")
	assert.Contains(t, response.Body.String(), `"retention_days":30`)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/settings", userToken, `{"retention_days":1}`).Code)
	controller.RegisterScheduledSystemTasks()
	cutoff := time.Now().Unix() - 3600
	response = conversationAPIRequest(t, api, http.MethodPost, "/api/conversation-retention/cleanup", adminToken, fmt.Sprintf(`{"before_timestamp":%d}`, cutoff))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var queued struct {
		Data struct {
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &queued))
	require.NotEmpty(t, queued.Data.TaskID)
	response = conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/cleanup/"+queued.Data.TaskID, adminToken, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), model.SystemTaskTypeConversationCleanup)
	other := model.SystemTask{TaskID: "retention-other-task", Type: model.SystemTaskTypeLogCleanup, Status: model.SystemTaskStatusPending}
	require.NoError(t, model.DB.Create(&other).Error)
	assert.Equal(t, http.StatusNotFound, conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/cleanup/"+other.TaskID, adminToken, "").Code)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodPost, "/api/conversation-retention/cleanup", userToken, fmt.Sprintf(`{"before_timestamp":%d}`, cutoff)).Code)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/cleanup/"+queued.Data.TaskID, userToken, "").Code)
}

func TestConversationRetentionHTTPProtocolMatrix(t *testing.T) {
	const claudeReply = `{"id":"msg-1","type":"message","role":"assistant","model":"gpt-4o-mini","content":[{"type":"tool_use","id":"call-output","name":"lookup","input":{"query":"weather"}},{"type":"text","text":"reply tail"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`
	const responsesReply = `{"id":"resp-1","object":"response","status":"completed","model":"gpt-4o-mini","output":[{"type":"function_call","id":"fc-1","call_id":"call-output","name":"lookup","arguments":"{\"query\":\"weather\"}"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"reply tail"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`
	const geminiReply = `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"query":"weather"}}},{"text":"reply tail"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`
	geminiThought, err := common.Marshal(map[string]any{"candidates": []any{map[string]any{"index": 0, "content": map[string]any{"role": "model", "parts": []any{map[string]any{"thought": true, "text": strings.Repeat("思考", 11000)}}}}}})
	require.NoError(t, err)
	cases := []struct {
		name, path, request, reply, outputCallID string
		channel                                  int
		events                                   []string
	}{
		{name: "claude", path: "/v1/messages", channel: constant.ChannelTypeAnthropic, outputCallID: "call-output",
			request: `{"model":"gpt-4o-mini","max_tokens":32,"system":"system context","messages":[{"role":"user","content":"current question"},{"role":"assistant","content":[{"type":"tool_use","id":"call-input","name":"lookup","input":{"query":"weather"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call-input","content":"sun"}]}]}`,
			reply:   claudeReply, events: []string{
				`{"type":"message_start","message":{"id":"msg-1","type":"message","role":"assistant","model":"gpt-4o-mini","content":[],"usage":{"input_tokens":3,"output_tokens":0}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call-output","name":"lookup","input":{}}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"weather\"}"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"reply "}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"tail"}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
				`{"type":"message_stop"}`,
			}},
		{name: "responses", path: "/v1/responses", channel: constant.ChannelTypeOpenAI, outputCallID: "call-output",
			request: `{"model":"gpt-4o-mini","max_output_tokens":32,"instructions":"system context","input":[{"role":"user","content":"current question"},{"type":"function_call","call_id":"call-input","name":"lookup","arguments":"{\"query\":\"weather\"}"},{"type":"function_call_output","call_id":"call-input","output":"sun"}]}`,
			reply:   responsesReply, events: []string{
				`{"type":"response.created","response":{"id":"resp-1","status":"in_progress"}}`,
				`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc-1","call_id":"call-output","name":"lookup","arguments":""}}`,
				`{"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"query\":\"weather\"}"}`,
				`{"type":"response.output_text.delta","output_index":1,"content_index":0,"delta":"reply "}`,
				`{"type":"response.output_text.delta","output_index":1,"content_index":0,"delta":"tail"}`,
				`{"type":"response.completed","response":` + responsesReply + `}`,
			}},
		{name: "gemini", path: "/v1beta/models/" + relayTestModel + ":generateContent", channel: constant.ChannelTypeGemini,
			request: `{"systemInstruction":{"parts":[{"text":"system context"}]},"contents":[{"role":"user","parts":[{"text":"current question"}]},{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"query":"weather"}}}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup","response":{"result":"sun"}}}]}],"generationConfig":{"maxOutputTokens":32}}`,
			reply:   geminiReply, events: []string{
				string(geminiThought),
				`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"query":"weather"}}}]}}]}`,
				`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"reply "}]}}]}`,
				`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"tail"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`,
			}},
	}
	for _, tc := range cases {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, stream), func(t *testing.T) {
				h := newRelayHarness(t)
				api, adminToken, _ := newConversationAdminAPI(t, h)
				h.install(t, h.newChannel(tc.channel, "upstream-test-key"))
				h.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
					if !stream {
						w.Header().Set("Content-Type", "application/json")
						_, _ = fmt.Fprint(w, tc.reply)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					for _, event := range tc.events {
						_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
						w.(http.Flusher).Flush()
					}
				}
				path := tc.path
				var request map[string]any
				require.NoError(t, common.UnmarshalJsonStr(tc.request, &request))
				if tc.name == "gemini" {
					if stream {
						path = strings.Replace(path, ":generateContent", ":streamGenerateContent", 1)
					}
				} else {
					request["stream"] = stream
				}
				body, err := common.Marshal(request)
				require.NoError(t, err)
				outcome := h.post(t, path, string(body))
				require.Equal(t, http.StatusOK, outcome.status, outcome.body)
				assert.Contains(t, outcome.body, "tail")
				listedResponse := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records", adminToken, "")
				require.Equal(t, http.StatusOK, listedResponse.Code)
				var listed struct {
					Data struct {
						Items []model.ConversationRecord `json:"items"`
					} `json:"data"`
				}
				require.NoError(t, common.Unmarshal(listedResponse.Body.Bytes(), &listed))
				require.Len(t, listed.Data.Items, 1)
				response := conversationAPIRequest(t, api, http.MethodGet, fmt.Sprintf("/api/conversation-retention/records/%d", listed.Data.Items[0].ID), adminToken, "")
				var detail struct {
					Data model.ConversationDetail `json:"data"`
				}
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &detail))
				assert.Empty(t, detail.Data.CaptureError)
				assert.Equal(t, "complete", detail.Data.ResponseStatus)
				assert.Contains(t, detail.Data.Input, types.ConversationPart{Role: "user", Kind: "text", Text: "current question"})
				inputCalls, inputResults, outputCalls, answers := 0, 0, 0, 0
				reasoning, outputBytes := 0, 0
				for _, part := range detail.Data.Input {
					if part.Kind == "tool_call" {
						inputCalls++
						assert.Equal(t, "lookup", part.Name)
						assert.JSONEq(t, `{"query":"weather"}`, part.Text)
					}
					if part.Kind == "tool_result" {
						inputResults++
						assert.Contains(t, part.Text, "sun")
						if tc.name != "gemini" {
							assert.Equal(t, "call-input", part.CallID)
						}
					}
				}
				for _, part := range detail.Data.Output {
					outputBytes += len(part.Text)
					assert.True(t, utf8.ValidString(part.Text))
					if part.Kind == "reasoning" {
						reasoning++
						assert.True(t, strings.HasPrefix(part.Text, "思考"))
						assert.NotContains(t, part.Text, "reply tail")
						assert.True(t, part.Truncated)
					}

					if part.Kind == "tool_call" {
						outputCalls++
						assert.Equal(t, "lookup", part.Name)
						assert.Equal(t, tc.outputCallID, part.CallID)
						assert.JSONEq(t, `{"query":"weather"}`, part.Text)
					}
					if part.Kind == "text" {
						answers++
						assert.True(t, part.Text == "reply tail", "assistant answer must remain separate from thinking")
					}
				}
				assert.Equal(t, 1, inputCalls)
				assert.Equal(t, 1, inputResults)
				assert.Equal(t, 1, outputCalls)
				assert.Equal(t, 1, answers)
				if tc.name == "gemini" && stream {
					assert.Equal(t, 1, reasoning)
					assert.LessOrEqual(t, outputBytes, 64*1024)
				}

			})
		}
	}
}

func TestConversationListGroupsBeforePagingAndKeepsSessionMetadataWhenFiltered(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, _ := newConversationAdminAPI(t, h)
	records := []model.ConversationRecord{
		{UserID: h.userID, Tool: "Codex", SessionID: "same-session", Model: "first-model", CreatedAt: 100, RequestID: "first"},
		{UserID: h.userID, Tool: "Codex", SessionID: "same-session", Model: "latest-model", CreatedAt: 200, RequestID: "latest"},
		{UserID: h.userID + 100, Tool: "Codex", SessionID: "same-session", Model: "other-model", CreatedAt: 300, RequestID: "other-owner"},
		{UserID: h.userID, Tool: "Cursor", SessionID: "same-session", Model: "other-model", CreatedAt: 250, RequestID: "other-tool"},
		{UserID: h.userID, Tool: "Codex", Model: "other-model", CreatedAt: 220, RequestID: "standalone-1"},
		{UserID: h.userID, Tool: "Codex", Model: "other-model", CreatedAt: 210, RequestID: "standalone-2"},
	}
	for i := range records {
		question := "Repeated question"
		if i == 0 {
			question = "请检查发布配置\n及回滚步骤"
		}
		if i == 1 {
			question = "Then inspect the logs"
		}
		require.NoError(t, model.CreateConversationRecord(&records[i], types.ConversationContent{Input: []types.ConversationPart{{Role: "user", Kind: "text", Text: question}}}))
	}
	var requests []string
	for page := 1; page <= 3; page++ {
		response := conversationAPIRequest(t, api, http.MethodGet, fmt.Sprintf("/api/conversation-retention/records?p=%d&page_size=2", page), adminToken, "")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var result struct {
			Data struct {
				Items []model.ConversationSummary `json:"items"`
				Total int64                       `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		require.EqualValues(t, 5, result.Data.Total)
		for _, item := range result.Data.Items {
			requests = append(requests, item.RequestID)
		}
	}
	assert.Equal(t, []string{"other-owner", "other-tool", "standalone-1", "standalone-2", "latest"}, requests)
	response := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records?model=first-model&start_timestamp=100&end_timestamp=100", adminToken, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var filtered struct {
		Data struct {
			Items []model.ConversationSummary `json:"items"`
			Total int64                       `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &filtered))
	require.EqualValues(t, 1, filtered.Data.Total)
	require.Len(t, filtered.Data.Items, 1)
	item := filtered.Data.Items[0]
	assert.Equal(t, "latest", item.RequestID)
	assert.EqualValues(t, 200, item.CreatedAt)
	assert.EqualValues(t, 2, item.RequestCount)
	assert.Equal(t, "请检查发布配置 及回滚步骤", item.Title)
	assert.Equal(t, []string{"first-model", "latest-model"}, item.Models)
}

func TestConversationModelSuggestionsUseRetainedModelsAndRequireAdmin(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, userToken := newConversationAdminAPI(t, h)
	for _, name := range []string{"old-custom-model", "active-model", "old-custom-model", ""} {
		record := model.ConversationRecord{UserID: h.userID, Model: name}
		require.NoError(t, model.CreateConversationRecord(&record, types.ConversationContent{}))
	}
	endpoint := "/api/conversation-retention/models"
	response := conversationAPIRequest(t, api, http.MethodGet, endpoint, adminToken, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var result struct {
		Data []string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	assert.Equal(t, []string{"active-model", "old-custom-model"}, result.Data)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, endpoint, userToken, "").Code)
	require.NoError(t, model.DB.AutoMigrate(&model.UserAccessToken{}))
	var admin model.User
	require.NoError(t, model.DB.Where("username = ?", "retention-admin").First(&admin).Error)
	pat := model.AccessTokenPrefix + strings.Repeat("r", 43)
	token := &model.UserAccessToken{Name: "retention-scope-test", TokenHash: model.AccessTokenFingerprint(pat), TokenHint: model.AccessTokenHint(pat)}
	require.NoError(t, token.SetScopes([]string{"log:read"}))
	require.NoError(t, model.CreateUserAccessToken(admin.Id, token, service.AccessTokenMaxPerUser))
	for _, path := range []string{endpoint, "/api/conversation-retention/records"} {
		assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, path, pat, "").Code, path)
	}
}

func TestConversationListTitleSkipsContextAndFindsLaterUserQuestion(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, _ := newConversationAdminAPI(t, h)
	// Agent bootstrap calls can precede the first actual question.
	for i := range 9 {
		record := model.ConversationRecord{UserID: h.userID, Tool: "Codex", SessionID: "bootstrap-session", Model: "bootstrap", CreatedAt: int64(100 + i)}
		require.NoError(t, model.CreateConversationRecord(&record, types.ConversationContent{Input: []types.ConversationPart{
			{Role: "system", Kind: "text", Text: "System instructions"},
			{Role: "user", Kind: "context", Text: "Context"},
			{Role: "user", Kind: "text", Text: "# AGENTS.md instructions"},
			{Role: "user", Kind: "text", Text: "<environment_context>workspace</environment_context>"},
			{Role: "tool", Kind: "text", Text: "Tool output"},
			{Role: "user", Kind: "media", Text: "image metadata"},
		}}))
	}
	titleCall := model.ConversationRecord{UserID: h.userID, Tool: "Codex", SessionID: "bootstrap-session", Model: "bootstrap", CreatedAt: 99}
	require.NoError(t, model.CreateConversationRecord(&titleCall, types.ConversationContent{Purpose: "title", Input: []types.ConversationPart{{Role: "user", Kind: "text", Text: "Choose a short label"}}}))
	question := model.ConversationRecord{UserID: h.userID, Tool: "Codex", SessionID: "bootstrap-session", Model: "question-model", CreatedAt: 109}
	require.NoError(t, model.CreateConversationRecord(&question, types.ConversationContent{Input: []types.ConversationPart{{Role: "user", Kind: "text", Text: strings.Repeat("说明", 81)}}}))
	followup := model.ConversationRecord{UserID: h.userID, Tool: "Codex", SessionID: "bootstrap-session", Model: "bootstrap", CreatedAt: 110}
	require.NoError(t, model.CreateConversationRecord(&followup, types.ConversationContent{Input: []types.ConversationPart{{Role: "user", Kind: "text", Text: "Later question"}}}))
	response := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records?model=question-model", adminToken, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var result struct {
		Data struct {
			Items []model.ConversationSummary `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.Len(t, result.Data.Items, 1)
	assert.Equal(t, strings.Repeat("说明", 80), result.Data.Items[0].Title)
	assert.EqualValues(t, 12, result.Data.Items[0].RequestCount)
	assert.Equal(t, followup.ID, result.Data.Items[0].ID)

	media := model.ConversationRecord{UserID: h.userID, Model: "media-only"}
	require.NoError(t, model.CreateConversationRecord(&media, types.ConversationContent{Input: []types.ConversationPart{{Role: "user", Kind: "media", Text: "image metadata"}}}))
	response = conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records?model=media-only", adminToken, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.Len(t, result.Data.Items, 1)
	assert.Empty(t, result.Data.Items[0].Title)
}

func TestConversationListTitlePreservesUserMarkup(t *testing.T) {
	for _, tc := range []struct{ name, question string }{
		{name: "HTML", question: `<div class="card">...</div> 请改成响应式布局`},
		{name: "XML", question: `<invoice><total>10</total></invoice> 请解释这个结构`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newRelayHarness(t)
			api, adminToken, _ := newConversationAdminAPI(t, h)
			record := model.ConversationRecord{UserID: h.userID, Tool: "Codex"}
			require.NoError(t, model.CreateConversationRecord(&record, types.ConversationContent{Input: []types.ConversationPart{
				{Role: "user", Kind: "text", Text: "<environment_context>workspace</environment_context>"},
				{Role: "user", Kind: "text", Text: "<system-reminder>agent context</system-reminder>"},
				{Role: "user", Kind: "text", Text: tc.question},
			}}))
			response := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records", adminToken, "")
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var result struct {
				Data struct {
					Items []model.ConversationSummary `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.Len(t, result.Data.Items, 1)
			assert.Equal(t, tc.question, result.Data.Items[0].Title)
		})
	}
}

func TestConversationClientSignalsThroughRelay(t *testing.T) {
	h := newRelayHarness(t)
	api, token, _ := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	for _, tc := range []struct {
		name, header, value, metadata string
		session, purpose              string
		rows, calls                   int
	}{
		{name: "title prompt alone", rows: 1, calls: 1},
		{name: "same text with blank identity", metadata: `{"session_id":"  ","request_purpose":"unrecognized"}`, rows: 2, calls: 1},
		{name: "Harness session header", header: "X-DeepSeek-Harness-Session-Id", value: "s1", session: "s1", rows: 3, calls: 1},
		{name: "same session in metadata", metadata: `{"session_id":"s1","request_purpose":"title"}`, session: "s1", purpose: "title", rows: 3, calls: 2},
		{name: "explicit purpose without session", header: "X-Request-Purpose", value: "chat", metadata: `{"request_purpose":"title"}`, purpose: "chat", rows: 4, calls: 1},
		{name: "Harness compaction", header: "X-DeepSeek-Harness-Compact", value: "1", purpose: "compact", rows: 5, calls: 1},
	} {
		t.Log(tc.name)
		body := map[string]any{"model": relayTestModel, "messages": []map[string]string{{"role": "user", "content": "Generate the session title"}}}
		if tc.metadata != "" {
			var meta map[string]any
			require.NoError(t, common.UnmarshalJsonStr(tc.metadata, &meta))
			body["metadata"] = meta
		}
		payload, err := common.Marshal(body)
		require.NoError(t, err)
		req, err := http.NewRequest(http.MethodPost, h.gateway.URL+"/v1/chat/completions", bytes.NewReader(payload))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+relayTestToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "deepseek-harness/0.2.2-rc.3")
		if tc.header != "" {
			req.Header.Set(tc.header, tc.value)
		}
		response, err := h.gateway.Client().Do(req)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.Equal(t, http.StatusOK, response.StatusCode)
		h.waitIdle(t)
		list := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records?tool=DeepSeek%20Harness", token, "")
		var result struct {
			Data struct{ Items []model.ConversationSummary }
		}
		require.NoError(t, common.Unmarshal(list.Body.Bytes(), &result))
		require.Len(t, result.Data.Items, tc.rows, tc.name)
		item := result.Data.Items[0]
		assert.Equal(t, "DeepSeek Harness", item.Tool)
		assert.Equal(t, tc.session, item.SessionID)
		assert.EqualValues(t, tc.calls, item.RequestCount)
		detail := conversationAPIRequest(t, api, http.MethodGet, fmt.Sprintf("/api/conversation-retention/records/%d", item.ID), token, "")
		var got struct{ Data struct{ Purpose string } }
		require.Equal(t, http.StatusOK, detail.Code)
		require.NoError(t, common.Unmarshal(detail.Body.Bytes(), &got))
		assert.Equal(t, tc.purpose, got.Data.Purpose)
	}
}
