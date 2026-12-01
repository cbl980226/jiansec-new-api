package controller

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/conversation"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	apptypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// wsPlugin rejects a create that asks for "forbidden", redacts "secret" from
// its input, masks "bad" in the reply and stops a reply that says "stopword".
const wsPlugin = `export const meta = {apiVersion: 1, key: "rp-ws", name: "WS", version: "1.0.0", author: {name: "Test"}};
export function ingress(ctx, req) {
  const input = req.body.input;
  if (input.includes("forbidden")) return {action: "reject", code: "blocked.ws", message: "Blocked"};
  if (!input.includes("secret")) return {action: "continue"};
  return {action: "continue", effects: [{type: "json.patch", ops: [{op: "replace", path: "/input", value: input.replaceAll("secret", "[redacted]")}]}]};
}
export function reply(ctx, res) {
  const result = {action: "continue", mask: []};
  for (const output of res.outputs) {
    if (output.text.includes("stopword")) return {action: "stop", code: "reply.blocked"};
    for (let i = output.text.indexOf("bad"); i >= 0; i = output.text.indexOf("bad", i + 1)) {
      result.mask.push({index: output.index, start: i, end: i + 3, category: "word"});
    }
  }
  return result;
}`

// Each response.create on one connection runs the request plugins as an
// HTTP request does; a rejection or a stop ends only that response.
func TestResponsesWebSocketRunsRequestPlugins(t *testing.T) {
	require.NoError(t, i18n.Init())
	plugin, err := jsplugin.DefaultRegistry.Register(wsPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: `[{"id":"ws","name":"WS","plugin":"rp-ws","enabled":true,"global":true}]`}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})
	previousErrorLog := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLog })

	usage := `"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}`
	received := make(chan string, 8)
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
		send := func(event string) bool {
			return assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event)))
		}
		for index := 1; ; index++ {
			_, create, err := ws.ReadMessage()
			if err != nil {
				return
			}
			received <- string(create)
			id := fmt.Sprintf("resp_%d", index)
			if !send(`{"type":"response.created","response":{"id":"` + id + `","status":"in_progress"}}`) {
				return
			}
			text := gjson.GetBytes(create, "input").Str
			switch {
			case strings.Contains(text, "[redacted]"):
				for _, delta := range []string{"a bad ", "word"} {
					if !send(`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"` + delta + `"}`) {
						return
					}
				}
				send(`{"type":"response.completed","response":{"id":"` + id + `","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"a bad word"}]}],` + usage + `}}`)
			case strings.Contains(text, "stop"):
				if !send(`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"say stopword now"}`) {
					return
				}
				_, cancel, err := ws.ReadMessage()
				if err != nil {
					return
				}
				received <- string(cancel)
				send(`{"type":"response.cancelled","response":{"id":"` + id + `","status":"cancelled",` + usage + `}}`)
			default:
				send(`{"type":"response.completed","response":{"id":"` + id + `","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],` + usage + `}}`)
			}
		}
	})
	client := fixture.client
	create := func(input string) {
		require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"`+input+`"}`)))
	}
	upstream := func() string {
		select {
		case message := <-received:
			return message
		case <-time.After(3 * time.Second):
			t.Fatal("upstream received nothing")
			return ""
		}
	}

	// A rejected create never reaches the upstream.
	create("a forbidden question")
	rejected := readResponsesWSTestEvent(t, client)
	assert.Equal(t, "error", rejected["type"])
	assert.Equal(t, float64(http.StatusBadRequest), rejected["status"])
	assert.Equal(t, "request_rejected", rejected["error"].(map[string]any)["code"])
	assert.Empty(t, received)

	// The ingress patch reaches the upstream and the reply is masked.
	create("my secret plan")
	assert.Equal(t, "my [redacted] plan", gjson.Get(upstream(), "input").Str)
	assert.Equal(t, "response.created", readResponsesWSTestEvent(t, client)["type"])
	var deltas []any
	for range 2 {
		event := readResponsesWSTestEvent(t, client)
		assert.Equal(t, "response.output_text.delta", event["type"])
		deltas = append(deltas, event["delta"])
	}
	assert.Equal(t, []any{"a *** ", "word"}, deltas)
	completed := readResponsesWSTestEvent(t, client)
	assert.Equal(t, "response.completed", completed["type"])
	encoded, err := common.Marshal(completed)
	require.NoError(t, err)
	assert.Equal(t, "a *** word", gjson.GetBytes(encoded, "response.output.0.content.0.text").Str)

	// A stop cancels the upstream response; the client gets the error. The
	// rejected create never reached the upstream, so this is its second.
	create("please stop")
	upstream()
	assert.Equal(t, "response.created", readResponsesWSTestEvent(t, client)["type"])
	cancel := upstream()
	assert.Equal(t, "response.cancel", gjson.Get(cancel, "type").Str)
	assert.Equal(t, "resp_2", gjson.Get(cancel, "response_id").Str)
	stopped := readResponsesWSTestEvent(t, client)
	assert.Equal(t, "error", stopped["type"])
	assert.Equal(t, float64(http.StatusBadRequest), stopped["status"])
	assert.Equal(t, "resp_2", stopped["response_id"])
	assert.Equal(t, "response_rejected", stopped["error"].(map[string]any)["code"])

	// The connection still serves the next create.
	create("hello")
	upstream()
	assert.Equal(t, "response.created", readResponsesWSTestEvent(t, client)["type"])
	assert.Equal(t, "response.completed", readResponsesWSTestEvent(t, client)["type"])

	fixture.closeAndWait(t)
	assertResponsesWSAccounting(t, fixture, []int{1000, 1000, 1000})
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).Order("id").Find(&logs).Error)
	for index, want := range []string{
		`[{"plugin":"rp-ws","stage":"ingress","changes":[{"op":"replace","path":"input","value":"my [redacted] plan"}]},{"plugin":"rp-ws","stage":"reply","masked":1,"findings":[{"category":"word","count":1}]}]`,
		`[{"plugin":"rp-ws","stage":"reply","rejected":{"code":"reply.blocked"}}]`,
		``,
	} {
		record := gjson.Get(logs[index].Other, "request_plugins")
		if want == "" {
			assert.False(t, record.Exists(), logs[index].Other)
			continue
		}
		assert.JSONEq(t, want, stripRecordNames(t, record.Raw), logs[index].Other)
	}
	var errorLogs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeError).Find(&errorLogs).Error)
	require.Len(t, errorLogs, 1)
	assert.Contains(t, errorLogs[0].Content, "Blocked")
	assert.JSONEq(t, `[{"plugin":"rp-ws","stage":"ingress","rejected":{"code":"blocked.ws"}}]`, stripRecordNames(t, gjson.Get(errorLogs[0].Other, "request_plugins").Raw))
}

// stripRecordNames drops the display names, which come from the plugin meta.
func stripRecordNames(t *testing.T, raw string) string {
	t.Helper()
	var entries []map[string]any
	require.NoError(t, common.UnmarshalJsonStr(raw, &entries))
	for _, entry := range entries {
		delete(entry, "name")
	}
	encoded, err := common.Marshal(entries)
	require.NoError(t, err)
	return string(encoded)
}

func enableWSConversationPrivacy(t *testing.T) {
	t.Helper()
	previous, err := common.Marshal(operation_setting.GetConversationAuditPolicy())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, operation_setting.LoadConversationAuditPolicy(string(previous))) })
	require.NoError(t, operation_setting.LoadConversationAuditPolicy(`{"default_mode":"off","profiles":[{"id":"staff","name":"Staff","enabled":true,"global":true,"config":{"categories":[],"rules":[{"id":"staff-id","pattern":"question-0|Realtime user question"}]}}]}`))
}

func TestConversationRetentionResponsesWebSocket(t *testing.T) {
	enableWSConversationPrivacy(t)
	answer := strings.Repeat("答", 20000)
	arguments := strings.Repeat("argument", 1400)
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
		for i := range 2 {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
			id := fmt.Sprintf("retention-%d", i)
			events := []map[string]any{{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress"}}}
			text := answer
			if i == 0 {
				events = append(events,
					map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"type": "function_call", "id": "fc1", "call_id": "call1", "name": "lookup", "arguments": ""}},
					map[string]any{"type": "response.function_call_arguments.delta", "output_index": 0, "delta": arguments},
					map[string]any{"type": "response.output_text.delta", "output_index": 1, "content_index": 0, "delta": text})
			} else {
				text = "second-terminal-answer"
			}
			events = append(events, map[string]any{"type": "response.completed", "response": map[string]any{"id": id, "status": "completed", "output": []any{
				map[string]any{"type": "function_call", "id": "fc1", "call_id": "call1", "name": "lookup", "arguments": arguments},
				map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text}}},
			}, "usage": map[string]int{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15}}})
			for _, event := range events {
				body, err := common.Marshal(event)
				if !assert.NoError(t, err) || !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, body)) {
					return
				}
			}
		}
		_, _, _ = ws.ReadMessage()
	})
	for i := range 2 {
		payload := fmt.Sprintf(`{"type":"response.create","model":"ws-billing","input":"question-%d","metadata":{"session_id":"retained-session"}}`, i)
		require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(payload)))
		for {
			event := readResponsesWSTestEvent(t, fixture.client)
			if event["type"] == "response.completed" {
				break
			}
			require.NotEqual(t, "error", event["type"], event)
		}
	}
	fixture.closeAndWait(t)
	require.Eventually(t, func() bool { return conversation.PendingWrites() == 0 }, 3*time.Second, 10*time.Millisecond)
	details := readRetainedWSConversations(t)
	require.Len(t, details, 2)
	assert.Equal(t, details[0].ConversationKey, details[1].ConversationKey)
	assert.NotEmpty(t, details[0].ConversationKey)
	for _, detail := range details {
		assert.Equal(t, fixture.user.Id, detail.UserID)
		assert.Equal(t, "retained-session", detail.SessionID)
		assert.Equal(t, "complete", detail.ResponseStatus)
		assert.Empty(t, detail.CaptureError)
		require.Len(t, detail.Input, 1)
		want := answer
		if detail.Input[0].Text == "question-1" {
			want = "second-terminal-answer"
			assert.Nil(t, detail.Audit)
		} else {
			require.NotNil(t, detail.Audit)
			assert.Equal(t, []string{"staff-id"}, detail.Audit.RuleNames())
		}
		count, total := 0, 0
		for _, part := range detail.Output {
			total += len(part.Text)
			if part.Kind == "text" {
				count++
				assert.Equal(t, want, part.Text)
			}
			if part.Kind == "tool_call" {
				assert.Equal(t, "lookup", part.Name)
				assert.Equal(t, "call1", part.CallID)
				assert.LessOrEqual(t, len(part.Text), 8192)
				assert.True(t, part.Truncated)
			}
		}
		assert.Equal(t, 1, count, "terminal snapshots must not repeat accumulated deltas")
		assert.LessOrEqual(t, total, 65536)
	}
}

func readRetainedWSConversations(t *testing.T) []model.ConversationDetail {
	t.Helper()
	require.NoError(t, model.DB.AutoMigrate(&model.UserSession{}, &model.AuditLog{}))
	admin := model.User{Username: "retention-ws-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "retention-ws-admin"}
	require.NoError(t, model.DB.Create(&admin).Error)
	now := time.Now().Unix()
	require.NoError(t, model.CreateUserSession(&model.UserSession{SID: "retention-ws-admin", UserID: admin.Id, Version: 1, UserAuthVersion: 1, Status: model.UserSessionStatusActive, RefreshHash: "ws-test-refresh", LoginMethod: "password", LastActiveAt: now, ExpiresAt: now + 3600}))
	token, _, err := service.IssueAccessToken(service.AuthIdentity{UserID: admin.Id, SessionID: "retention-ws-admin", UserAuthVersion: 1, SessionVersion: 1})
	require.NoError(t, err)
	api := gin.New()
	api.GET("/api/conversation-retention/records", middleware.AdminAuth(), ListConversationRecords)
	api.GET("/api/conversation-retention/records/:id", middleware.AdminAuth(), GetConversationRecord)
	api.GET("/api/conversation-retention/sessions/:key/records", middleware.AdminAuth(), ListConversationSession)
	request := httptest.NewRequest(http.MethodGet, "/api/conversation-retention/records", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	api.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var listed struct {
		Data struct {
			Items []model.ConversationRecord `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &listed))
	details := make([]model.ConversationDetail, 0, len(listed.Data.Items))
	for _, record := range listed.Data.Items {
		path := fmt.Sprintf("/api/conversation-retention/records/%d", record.ID)
		if record.ConversationKey != "" {
			path = "/api/conversation-retention/sessions/" + record.ConversationKey + "/records?page_size=100"
		}
		request = httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response = httptest.NewRecorder()
		api.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		if record.ConversationKey != "" {
			var session struct {
				Data struct {
					Items []model.ConversationDetail `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &session))
			details = append(details, session.Data.Items...)
			continue
		}
		var detail struct {
			Data model.ConversationDetail `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &detail))
		details = append(details, detail.Data)
	}
	return details
}

// The peer can receive a frame before the gateway returns from Write. Hold
// that return for response.done until the gateway closes the connection.
type realtimeDoneListener struct {
	net.Listener
	ctx context.Context
}

func (l realtimeDoneListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(l.ctx)
	return &realtimeDoneConn{Conn: conn, ctx: ctx, cancel: cancel}, nil
}

type realtimeDoneConn struct {
	net.Conn
	ctx    context.Context
	cancel context.CancelFunc
}

func (c *realtimeDoneConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if err == nil && bytes.Contains(p[:n], []byte(`"type":"response.done"`)) {
		<-c.ctx.Done()
	}
	return n, err
}

func (c *realtimeDoneConn) Close() error {
	c.cancel()
	return c.Conn.Close()
}

func TestConversationRetentionRealtimeTextAndTools(t *testing.T) {
	enableWSConversationPrivacy(t)
	for _, tc := range []struct {
		name, header string
		unified      bool
	}{
		{"session ID", "", false},
		{"Claude session", "X-Claude-Code-Session-Id", false},
		{"Magpie session", "X-Magpie-Session", false},
		{"Opencode session", "X-Opencode-Session", false},
		{"multiple events with a scoped audit policy", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := tc.header
			if tc.unified {
				old := operation_setting.GetConversationAuditPolicy()
				t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(old) })
				require.NoError(t, operation_setting.LoadConversationAuditPolicy(`{"version":2,"default_mode":"off","exceptions":[{"scope":"model","value":"ws-billing","mode":"audit"}],"categories":[],"replacement":"[private]","final_check":"reject","rules":[{"category":"custom","name":"instruction-rule","pattern":"Realtime instructions"},{"category":"custom","name":"question-rule","pattern":"Realtime user question"}]}`))
			}
			fixture := newResponsesWSBillingTest(t, `tier("base", p * 2)`, func(ws *websocket.Conn, _ *http.Request) {
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"session.created","session":{"id":"realtime-session"}}`))) {
					return
				}
				for {
					_, body, err := ws.ReadMessage()
					if err != nil {
						return
					}
					if gjson.GetBytes(body, "type").Str != "response.create" {
						continue
					}
					for _, event := range []string{
						`{"type":"response.created","response":{"id":"rt-1","status":"in_progress"}}`,
						`{"type":"response.text.delta","output_index":0,"content_index":0,"delta":"realtime answer"}`,
						`{"type":"response.done","response":{"id":"rt-1","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"text","text":"realtime answer"}]}],"usage":{"total_tokens":2,"input_tokens":1,"output_tokens":1,"input_token_details":{"text_tokens":1},"output_token_details":{"text_tokens":1}}}}`,
					} {
						if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
							return
						}
					}
				}
			})
			engine := gin.New()
			done := make(chan struct{})
			engine.GET("/v1/realtime", middleware.TokenAuth(), middleware.Distribute(), func(c *gin.Context) {
				defer close(done)
				c.Set(common.RequestIdKey, "retention-realtime")
				Relay(c, types.RelayFormatOpenAIRealtime)
			})
			gateway := httptest.NewUnstartedServer(engine)
			gateway.Listener = realtimeDoneListener{Listener: gateway.Listener, ctx: t.Context()}
			gateway.Start()
			defer gateway.Close()
			headers := http.Header{"Authorization": []string{"Bearer sk-" + fixture.token.Key}}
			if header != "" {
				headers.Set(header, "native-session")
			}
			client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(gateway.URL, "http")+"/v1/realtime?model=ws-billing", headers)
			require.NoError(t, err)
			defer client.Close()
			assert.Equal(t, "session.created", readResponsesWSTestEvent(t, client)["type"])
			for _, event := range []string{
				`{"type":"session.update","session":{"instructions":"Realtime instructions","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}]}}`,
				`{"type":"conversation.item.create","item":{"type":"message","role":"user","content":[{"type":"input_text","text":"Realtime user question"}]}}`,
				`{"type":"conversation.item.create","item":{"type":"function_call_output","call_id":"call-rt","output":"tool result"}}`,
				`{"type":"response.create","response":{}}`,
			} {
				require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(event)))
			}
			for {
				event := readResponsesWSTestEvent(t, client)
				if event["type"] == "response.done" {
					break
				}
				require.NotEqual(t, "error", event["type"], event)
			}
			require.NoError(t, client.Close())
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("Realtime handler did not finish")
			}
			fixture.closeAndWait(t)
			details := readRetainedWSConversations(t)
			require.Len(t, details, 1)
			detail := details[0]
			assert.Equal(t, fixture.user.Id, detail.UserID)
			wantSession := "realtime-session"
			if header != "" {
				wantSession = "native-session"
			}
			assert.Equal(t, wantSession, detail.SessionID)
			assert.Equal(t, "complete", detail.ResponseStatus)
			assert.Empty(t, detail.CaptureError)
			assert.Len(t, detail.Input, 2)
			assert.Contains(t, detail.Input, apptypes.ConversationPart{Role: "system", Kind: "context", Text: "Realtime instructions"})
			assert.Contains(t, detail.Input, apptypes.ConversationPart{Role: "user", Kind: "text", Text: "Realtime user question"})
			require.NotNil(t, detail.Audit)
			if tc.unified {
				assert.Equal(t, []apptypes.ConversationAuditException{{Scope: "model", Value: "ws-billing", Mode: "audit"}}, detail.Audit.MatchedExceptions)
				var rules []string
				for _, finding := range detail.Audit.Findings {
					if strings.HasPrefix(finding.Path, "egress/") {
						assert.Equal(t, "observed", finding.Action)
						rules = append(rules, finding.Rule)
					}
				}
				assert.ElementsMatch(t, []string{"instruction-rule", "question-rule"}, rules)
			} else {
				assert.Equal(t, []string{"staff-id"}, detail.Audit.RuleNames())
			}
			require.Len(t, detail.Output, 1)
			assert.Equal(t, "realtime answer", detail.Output[0].Text)
		})
	}
}

func TestConversationRetentionCustomToolsAndMissingMediaMetadata(t *testing.T) {
	patch := strings.Repeat("patch-content-", 800)
	result := strings.Repeat("tool-result-", 800)
	fixture := newResponsesWSBillingTest(t, `tier("base", p * 2)`, func(ws *websocket.Conn, _ *http.Request) {
		for round := range 2 {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
			id := fmt.Sprintf("custom-%d", round)
			tool := map[string]any{"type": "custom_tool_call", "id": "custom-item", "call_id": "custom-call", "name": "apply_patch", "input": ""}
			events := []map[string]any{{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress"}}}
			if round == 0 {
				events = append(events, map[string]any{"type": "response.output_item.added", "output_index": 0, "item": tool},
					map[string]any{"type": "response.custom_tool_call_input.delta", "output_index": 0, "delta": patch[:5000]},
					map[string]any{"type": "response.custom_tool_call_input.delta", "output_index": 0, "delta": patch[5000:]},
					map[string]any{"type": "response.custom_tool_call_input.done", "output_index": 0, "input": patch})
			}
			finalTool := map[string]any{"type": "custom_tool_call", "id": "custom-item", "call_id": "custom-call", "name": "apply_patch", "input": patch}
			events = append(events, map[string]any{"type": "response.completed", "response": map[string]any{"id": id, "status": "completed", "output": []any{finalTool}, "usage": map[string]int{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15}}})
			for _, event := range events {
				body, err := common.Marshal(event)
				if !assert.NoError(t, err) || !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, body)) {
					return
				}
			}
		}
		_, _, _ = ws.ReadMessage()
	})
	for range 2 {
		body, err := common.Marshal(map[string]any{"type": "response.create", "model": "ws-billing", "metadata": map[string]any{"user_id": `{"session_id":"custom-session"}`}, "input": []any{
			map[string]any{"type": "custom_tool_call", "call_id": "previous-call", "name": "apply_patch", "input": patch},
			map[string]any{"type": "custom_tool_call_output", "call_id": "previous-call", "output": result},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "input_text", "text": "Question after tool result"}, map[string]any{"type": "input_image", "image_url": "https://example.invalid/image.png"}}},
		}})
		require.NoError(t, err)
		require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, body))
		for {
			event := readResponsesWSTestEvent(t, fixture.client)
			if event["type"] == "response.completed" {
				break
			}
			require.NotEqual(t, "error", event["type"], event)
		}
	}
	fixture.closeAndWait(t)
	details := readRetainedWSConversations(t)
	require.Len(t, details, 2)
	for _, detail := range details {
		assert.Equal(t, "custom-session", detail.SessionID)
		assert.Empty(t, detail.CaptureError)
		require.Len(t, detail.Output, 1)
		output := detail.Output[0]
		assert.Equal(t, "tool_call", output.Kind)
		assert.Equal(t, "apply_patch", output.Name)
		assert.Equal(t, "custom-call", output.CallID)
		assert.Equal(t, patch[:8192], output.Text)
		assert.True(t, output.Truncated)
		assert.Len(t, detail.Input, 3)
		calls, media := 0, 0
		for _, part := range detail.Input {
			switch part.Kind {
			case "tool_call":
				calls++
				assert.Equal(t, "previous-call", part.CallID)
				assert.Equal(t, patch[:8192], part.Text)
				assert.True(t, part.Truncated)
			case "media":
				media++
				var metadata struct {
					URL     string   `json:"url"`
					Missing []string `json:"missing"`
				}
				require.NoError(t, common.UnmarshalJsonStr(part.Text, &metadata))
				assert.Equal(t, "https://example.invalid/image.png", metadata.URL)
				assert.ElementsMatch(t, []string{"filename", "mime_type", "size"}, metadata.Missing)
			}
		}
		assert.Equal(t, 1, calls)
		assert.Equal(t, 1, media)
		assert.Contains(t, detail.Input, apptypes.ConversationPart{Role: "user", Kind: "text", Text: "Question after tool result"})
	}
}

func TestConversationRetentionLateRealtimeTranscription(t *testing.T) {
	fixture := newResponsesWSBillingTest(t, `tier("base", p * 2)`, func(ws *websocket.Conn, _ *http.Request) {
		send := func(event string) bool {
			return assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event)))
		}
		if !send(`{"type":"session.created","session":{"id":"late-transcript-session","input_audio_format":"pcm16","output_audio_format":"pcm16"}}`) {
			return
		}
		for {
			_, body, err := ws.ReadMessage()
			if err != nil {
				return
			}
			switch gjson.GetBytes(body, "type").Str {
			case "input_audio_buffer.commit":
				if !send(`{"type":"input_audio_buffer.committed","item_id":"audio-item-a"}`) {
					return
				}
				if !send(`{"type":"response.created","response":{"id":"response-a","status":"in_progress"}}`) {
					return
				}
				if !send(`{"type":"response.done","response":{"id":"response-a","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"text","text":"answer A"}]}],"usage":{"total_tokens":2,"input_tokens":1,"output_tokens":1,"input_token_details":{"text_tokens":1},"output_token_details":{"text_tokens":1}}}}`) {
					return
				}
				if !send(`{"type":"conversation.item.input_audio_transcription.completed","item_id":"audio-item-a","transcript":"question A"}`) {
					return
				}
			case "response.create":
				if !send(`{"type":"response.created","response":{"id":"response-b","status":"in_progress"}}`) {
					return
				}
				if !send(`{"type":"response.done","response":{"id":"response-b","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"text","text":"answer B"}]}],"usage":{"total_tokens":2,"input_tokens":1,"output_tokens":1,"input_token_details":{"text_tokens":1},"output_token_details":{"text_tokens":1}}}}`) {
					return
				}
			}
		}
	})
	engine := gin.New()
	done := make(chan struct{})
	engine.GET("/v1/realtime", middleware.TokenAuth(), middleware.Distribute(), func(c *gin.Context) {
		defer close(done)
		c.Set(common.RequestIdKey, "late-transcript")
		Relay(c, types.RelayFormatOpenAIRealtime)
	})
	gateway := httptest.NewServer(engine)
	defer gateway.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(gateway.URL, "http")+"/v1/realtime?model=ws-billing", http.Header{"Authorization": []string{"Bearer sk-" + fixture.token.Key}})
	require.NoError(t, err)
	defer client.Close()
	assert.Equal(t, "session.created", readResponsesWSTestEvent(t, client)["type"])
	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"input_audio_buffer.append","audio":"AAA="}`)))
	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"input_audio_buffer.commit"}`)))
	for {
		event := readResponsesWSTestEvent(t, client)
		if event["type"] == "conversation.item.input_audio_transcription.completed" {
			break
		}
		require.NotEqual(t, "error", event["type"], event)
	}
	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"conversation.item.create","item":{"type":"message","role":"user","content":[{"type":"input_text","text":"question B"}]}}`)))
	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","response":{}}`)))
	for {
		event := readResponsesWSTestEvent(t, client)
		if event["type"] == "response.done" {
			break
		}
		require.NotEqual(t, "error", event["type"], event)
	}
	require.NoError(t, client.Close())
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Realtime handler did not finish")
	}
	fixture.closeAndWait(t)
	details := readRetainedWSConversations(t)
	require.Len(t, details, 3, "a late transcript is an explicitly correlated event, never the next response's input")
	transcript, linkedAudio, second := 0, false, false
	for _, detail := range details {
		assert.Equal(t, "complete", detail.ResponseStatus)
		assert.Equal(t, "late-transcript-session", detail.SessionID)
		if detail.Protocol == "openai_realtime_transcription" {
			transcript++
			assert.Equal(t, []apptypes.ConversationPart{{Role: "user", Kind: "text", CallID: "audio-item-a", Text: "question A"}}, detail.Input)
			assert.Empty(t, detail.Output)
			continue
		}
		for _, part := range detail.Input {
			if part.Kind == "media" && part.CallID == "audio-item-a" {
				linkedAudio = true
			}
			assert.NotEqual(t, "question A", part.Text)
		}
		if len(detail.Output) > 0 && detail.Output[0].Text == "answer B" {
			second = true
			assert.Equal(t, []apptypes.ConversationPart{{Role: "user", Kind: "text", Text: "question B"}}, detail.Input)
		}
	}
	assert.Equal(t, 1, transcript)
	assert.True(t, linkedAudio)
	assert.True(t, second)
}
