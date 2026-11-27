package router

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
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
	require.NoError(t, model.DB.AutoMigrate(&model.ConversationRecord{}, &model.ConversationBody{}, &model.ConversationHit{}, &model.UserSession{}, &model.AuditLog{}, &model.SystemTask{}))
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
	const systemInstruction = "Use the configured tools."
	const developerInstruction = "Keep the response brief."
	// An oversized definition would mark the record truncated if captured.
	toolDescription := strings.Repeat("Look up a record. ", 4000)
	request := fmt.Sprintf(`{
		"model": %q,
		"max_tokens": 32,
		"messages": [
			{"role":"system","content":%q},
			{"role":"developer","content":%q},
			{"role":"user","content":"hello there"},
			{"role":"assistant","content":"hi"},
			{"role":"user","content":"Find a record"}
		],
		"tools": [{"type":"function","function":{"name":"lookup","description":%q,"parameters":{"type":"object"}}}]
	}`, relayTestModel, systemInstruction, developerInstruction, toolDescription)
	result := h.post(t, "/v1/chat/completions", request)
	require.Equal(t, http.StatusOK, result.status)
	forwarded := h.upstream.captured()
	require.Len(t, forwarded, 1)
	assert.Equal(t, systemInstruction, gjson.Get(forwarded[0].Body, "messages.0.content").String())
	assert.Equal(t, developerInstruction, gjson.Get(forwarded[0].Body, "messages.1.content").String())
	assert.True(t, toolDescription == gjson.Get(forwarded[0].Body, "tools.0.function.description").String(), "forward the full tool definition")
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
	assert.False(t, detail.Data.Truncated, "tool definitions must not consume the retention budget")
	require.Equal(t, 5, len(detail.Data.Input), "retain the instructions and dialogue")
	assert.Equal(t, []types.ConversationPart{
		{Role: "system", Kind: "context", Text: systemInstruction},
		{Role: "developer", Kind: "context", Text: developerInstruction},
		{Role: "user", Kind: "text", Text: "hello there"},
		{Role: "assistant", Kind: "text", Text: "hi"},
		{Role: "user", Kind: "text", Text: "Find a record"},
	}, detail.Data.Input)
	assert.Contains(t, detail.Data.Output, types.ConversationPart{Role: "assistant", Kind: "text", Text: "hi"})
	assert.NotContains(t, detailResponse.Body.String(), "upstream-test-key")
	assert.NotContains(t, detailResponse.Body.String(), relayTestToken)
	for _, endpoint := range []string{"/api/conversation-retention/records", detailPath, "/api/conversation-retention/settings"} {
		assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, endpoint, userToken, "").Code, endpoint)
	}
}

func TestConversationAuditThroughRelay(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, userToken := newConversationAdminAPI(t, h)
	destination, err := url.Parse(h.upstream.URL)
	require.NoError(t, err)
	// The account belongs to vip while its API token routes through default.
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", h.userID).Update("group", "vip").Error)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	const policyURL = "/api/conversation-retention/audit-policy"
	const userText = "🚀 联系：Contact 13800138000 about the ticket. Check 10.24.8.17:8443. Review the password policy at 13:45."
	const toolText = `Internal report RPT-4217 is ready. Host [2001:db8::27]:8443, password = "ticket-Only42!".`
	ticket := fmt.Sprintf(`{"model":"%s","messages":[{"role":"user","content":%q},{"role":"assistant","tool_calls":[{"id":"lookup-1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},{"role":"tool","tool_call_id":"lookup-1","content":%q}]}`, relayTestModel, userText, toolText)
	const rules = `[{"name":"report-number","pattern":"RPT-[0-9]{4}","category":"custom"}]`
	initial := conversationAPIRequest(t, api, http.MethodGet, policyURL, adminToken, "")
	require.Equal(t, http.StatusOK, initial.Code, initial.Body.String())
	originalPolicy := gjson.GetBytes(initial.Body.Bytes(), "data").Raw
	require.Equal(t, "off", gjson.Get(originalPolicy, "default_mode").String())
	t.Cleanup(func() {
		response := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, originalPolicy)
		assert.Equal(t, http.StatusOK, response.Code, response.Body.String())
	})
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, policyURL, userToken, "").Code)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodPut, policyURL, userToken, originalPolicy).Code)

	t.Run("saved reply masking no longer filters replies", func(t *testing.T) {
		const profile = `{"version":2,"default_mode":"off","categories":[],"rules":[{"name":"reply-token","pattern":"^hi$","category":"custom"}],"mask_replies":true,"final_check":"reject","replacement":"***","exceptions":[]}`
		saved := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, profile)
		require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
		result := h.post(t, "/v1/chat/completions", relayTestBody)
		require.Equal(t, http.StatusOK, result.status, result.body)
		assert.Equal(t, "hi", gjson.Get(result.body, "choices.0.message.content").String())
		hits := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/privacy-hits", adminToken, "")
		require.Equal(t, http.StatusOK, hits.Code, hits.Body.String())
		assert.Empty(t, gjson.GetBytes(hits.Body.Bytes(), "data.items").Array())
	})

	t.Run("dashboard_session_policy_access", func(t *testing.T) {
		root := model.User{Username: "audit-settings-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "audit-test"}
		require.NoError(t, model.DB.Create(&root).Error)
		suffix, err := common.GenerateRandomCharsKey(43)
		require.NoError(t, err)
		raw := model.AccessTokenPrefix + suffix
		token := &model.UserAccessToken{Name: "audit options fixture", TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
		require.NoError(t, token.SetScopes([]string{"option:read", "option:write"}))
		require.NoError(t, model.CreateUserAccessToken(root.Id, token, service.AccessTokenMaxPerUser))
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			denied := conversationAPIRequest(t, api, method, policyURL, raw, originalPolicy)
			assert.Equal(t, http.StatusForbidden, denied.Code)
			assert.Contains(t, denied.Body.String(), "AUTH_SESSION_REQUIRED")
		}
		const policy = `{"version":2,"detector":"regex","regex_source":"builtin","default_mode":"audit","categories":["phone","email","id_card","bank_card","api_key","password","ip"],"rules":[],"mask_replies":false,"final_check":"reject","replacement":"[REDACTED]","exceptions":[]}`
		saved := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, policy)
		require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
		const optionURL = "/api/option/"
		const retentionURL = "/api/conversation-retention/settings"
		periods, err := common.Marshal(operation_setting.ConversationRetentionSnapshot())
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, conversationAPIRequest(t, api, http.MethodPut, retentionURL, adminToken, string(periods)).Code)
		t.Cleanup(func() {
			assert.Equal(t, http.StatusOK, conversationAPIRequest(t, api, http.MethodPut, retentionURL, adminToken, string(periods)).Code)
		})
		options := conversationAPIRequest(t, api, http.MethodGet, optionURL, raw, "")
		require.Equal(t, http.StatusOK, options.Code)
		require.True(t, gjson.GetBytes(options.Body.Bytes(), "success").Bool())
		for key, value := range map[string]string{
			operation_setting.ConversationAuditPolicyOption:          originalPolicy,
			operation_setting.ConversationRetentionDaysOptionKey:     "1",
			operation_setting.ConversationBodyRetentionDaysOptionKey: "1",
		} {
			option := gjson.GetBytes(options.Body.Bytes(), fmt.Sprintf(`data.#(key==%q)`, key))
			assert.False(t, option.Exists(), key)
			body, err := common.Marshal(model.Option{Key: key, Value: value})
			require.NoError(t, err)
			write := conversationAPIRequest(t, api, http.MethodPut, optionURL, raw, string(body))
			assert.Equal(t, http.StatusForbidden, write.Code, key)
		}
		retained := conversationAPIRequest(t, api, http.MethodGet, retentionURL, adminToken, "")
		require.Equal(t, http.StatusOK, retained.Code)
		assert.JSONEq(t, string(periods), gjson.GetBytes(retained.Body.Bytes(), "data").Raw)
		saved = conversationAPIRequest(t, api, http.MethodGet, policyURL, adminToken, "")
		require.Equal(t, http.StatusOK, saved.Code)
		expected, err := sjson.Set(policy, "groups", map[string]string{})
		require.NoError(t, err)
		assert.JSONEq(t, expected, gjson.GetBytes(saved.Body.Bytes(), "data").Raw)
	})

	for _, tc := range []struct {
		mode, defaultMode, groups, action string
	}{
		{"off", "off", `{}`, ""},
		{"audit", "audit", `{}`, "observed"},
		{"replace", "off", `{"vip":"replace"}`, "replaced"},
		{"block", "block", `{"default":"off"}`, "blocked"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			policy := fmt.Sprintf(`{"default_mode":%q,"groups":%s,"rules":%s,"profiles":[]}`, tc.defaultMode, tc.groups, rules)
			response := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, policy)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			if tc.mode == "audit" {
				invalid := strings.Replace(policy, "RPT-[0-9]{4}", "(unclosed", 1)
				invalid = strings.Replace(invalid, `"default_mode":"audit"`, `"default_mode":"off"`, 1)
				rejected := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, invalid)
				require.Equal(t, http.StatusBadRequest, rejected.Code, rejected.Body.String())
				current := conversationAPIRequest(t, api, http.MethodGet, policyURL, adminToken, "")
				require.Equal(t, http.StatusOK, current.Code)
				assert.JSONEq(t, gjson.GetBytes(response.Body.Bytes(), "data").Raw, gjson.GetBytes(current.Body.Bytes(), "data").Raw)
			}
			h.upstream.reset()
			result := h.post(t, "/v1/chat/completions", ticket)
			upstream := h.upstream.captured()
			if tc.mode == "block" {
				require.GreaterOrEqual(t, result.status, 400, result.body)
				assert.Empty(t, upstream)
			} else {
				require.Equal(t, http.StatusOK, result.status, result.body)
				require.Len(t, upstream, 1)
				user := gjson.Get(upstream[0].Body, "messages.0.content").String()
				tool := gjson.Get(upstream[0].Body, "messages.2.content").String()
				if tc.mode == "replace" {
					assert.NotContains(t, upstream[0].Body, "13800138000")
					assert.Contains(t, upstream[0].Body, "RPT-4217", "inactive enterprise rules do not replace the report number")
					assert.Equal(t, "🚀 联系：Contact [REDACTED] about the ticket. Check [REDACTED]:8443. Review the password policy at 13:45.", user)
					assert.Equal(t, `Internal report RPT-4217 is ready. Host [[REDACTED]]:8443, password = "[REDACTED]".`, tool)
				} else {
					assert.Equal(t, userText, user)
					assert.Equal(t, toolText, tool)
				}
			}

			detail := latestConversationAuditDetail(t, api, adminToken)
			assert.Equal(t, userText, detail.Get(`input.#(role=="user").text`).String())
			assert.False(t, detail.Get(`input.#(kind=="tool_result")`).Exists())
			assert.NotContains(t, detail.Raw, "RPT-4217")
			if tc.mode != "block" {
				assert.Equal(t, "hi", detail.Get(`output.#(role=="assistant").text`).String())
			}
			audit := detail.Get("audit")
			if tc.mode == "off" {
				assert.Empty(t, audit.Get("findings").Array())
				assert.False(t, detail.Get(`input.#(role=="user").ranges`).Exists())
				// Enabling audit later does not retroactively add evidence to a retained request.
				changed := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, `{"default_mode":"audit","groups":{},"rules":[]}`)
				require.Equal(t, http.StatusOK, changed.Code)
				reopened := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records/"+detail.Get("id").String(), adminToken, "")
				require.Equal(t, http.StatusOK, reopened.Code)
				assert.Empty(t, gjson.GetBytes(reopened.Body.Bytes(), "data.audit.findings").Array())
				return
			}
			ranges := detail.Get(`input.#(role=="user").ranges`)
			require.Len(t, ranges.Array(), 2)
			for _, mark := range []struct {
				category   string
				start, end int64
			}{{"phone", 14, 25}, {"ipv4", 50, 60}} {
				got := ranges.Get(fmt.Sprintf(`#(category==%q)`, mark.category))
				assert.Equal(t, mark.start, got.Get("start").Int())
				assert.Equal(t, mark.end, got.Get("end").Int())
			}
			assert.Empty(t, detail.Get(`output.#.ranges`).Array())
			assert.Equal(t, tc.mode, audit.Get("mode").String())
			assert.Equal(t, "vip", audit.Get("group").String())
			findings := audit.Get("findings")
			require.Len(t, findings.Array(), 4)
			for _, expected := range []struct{ category, path, value string }{
				{"phone", "/messages/0/content", "13800138000"},
				{"ipv4", "/messages/0/content", "10.24.8.17"},
				{"ipv6", "/messages/2/content", "2001:db8::27"},
				{"password", "/messages/2/content", "ticket-Only42!"},
			} {
				finding := findings.Get(fmt.Sprintf(`#(category==%q)`, expected.category))
				assert.Equal(t, tc.action, finding.Get("action").String(), expected.category)
				assert.Equal(t, expected.path, finding.Get("path").String(), expected.category)
				assert.EqualValues(t, 1, finding.Get("count").Int(), expected.category)
				assert.NotContains(t, audit.Raw, expected.value)
			}
			assert.False(t, findings.Get(`#(category=="custom")`).Exists())
			attempts := audit.Get("attempts").Array()
			require.Len(t, attempts, 1)
			if tc.mode == "block" {
				assert.Equal(t, "blocked", attempts[0].Get("outcome").String())
			} else {
				assert.Equal(t, "sent", attempts[0].Get("outcome").String())
				assert.Equal(t, destination.Hostname(), attempts[0].Get("destination").String())
				if tc.mode == "audit" {
					assert.Equal(t, "matched", attempts[0].Get("content_status").String())
				}
			}
		})
	}
	for _, tc := range []struct {
		mode, channelText, sentText string
	}{
		{"audit", "Channel removed the phone.", "Channel removed the phone."},
		{"replace", "New callback 13900139000.", "New callback [REDACTED]."},
	} {
		t.Run(tc.mode+"_after_channel_override", func(t *testing.T) {
			policy := fmt.Sprintf(`{"default_mode":%q,"groups":{},"rules":[]}`, tc.mode)
			response := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, policy)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			channel := h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key")
			override := fmt.Sprintf(`{"messages":[{"role":"user","content":%q}]}`, tc.channelText)
			channel.ParamOverride = &override
			h.install(t, channel)
			h.upstream.reset()
			inbound := ticket
			if tc.mode == "replace" {
				inbound = relayTestBody
			}
			result := h.post(t, "/v1/chat/completions", inbound)
			require.Equal(t, http.StatusOK, result.status, result.body)
			requests := h.upstream.captured()
			require.Len(t, requests, 1)
			assert.Equal(t, tc.sentText, gjson.Get(requests[0].Body, "messages.0.content").String())
			detail := latestConversationAuditDetail(t, api, adminToken)
			audit := detail.Get("audit")
			assert.Equal(t, "sent", audit.Get("attempts.0.outcome").String())
			assert.Equal(t, "clear", audit.Get("attempts.0.content_status").String())
			if tc.mode == "replace" {
				assert.False(t, detail.Get(`input.#(role=="user").ranges`).Exists(), "an egress-only finding has no location in the original input")
				assert.Empty(t, audit.Get("findings").Array(), "the client sent a clean message")
				sentFindings := audit.Get("attempts.0.findings").Array()
				require.Len(t, sentFindings, 1)
				assert.Equal(t, "phone", sentFindings[0].Get("category").String())
				assert.Equal(t, "/messages/0/content", sentFindings[0].Get("path").String())
				assert.Equal(t, "replaced", sentFindings[0].Get("action").String())
			}
		})
	}
	t.Run("overlapping_source_matches", func(t *testing.T) {
		prior := operation_setting.GetConversationAuditPolicy()
		t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(prior) })
		h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
		h.upstream.reset()
		policy := `{"version":2,"detector":"regex","regex_source":"custom","categories":["phone"],"replacement":"[REDACTED]","final_check":"reject","default_mode":"replace","rules":[{"name":"report-number","pattern":"RPT-[0-9]{11}","category":"custom"},{"name":"report-suffix","pattern":"13800138000","category":"custom"},{"name":"literal-marker","pattern":"REDACTED","category":"custom"}]}`
		response := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, policy)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		body := strings.Replace(relayTestBody, "hello there", "Review RPT-13800138000 today.", 1)
		result := h.post(t, "/v1/chat/completions", body)
		require.Equal(t, http.StatusOK, result.status, result.body)
		requests := h.upstream.captured()
		require.Len(t, requests, 1)
		assert.Equal(t, "Review [REDACTED] today.", gjson.Get(requests[0].Body, "messages.0.content").String())
		audit := latestConversationAuditDetail(t, api, adminToken).Get("audit")
		findings := audit.Get("findings")
		require.Len(t, findings.Array(), 2)
		assert.Equal(t, "replaced", findings.Get(`#(rule=="report-suffix").action`).String())
		assert.Equal(t, "replaced", findings.Get(`#(rule=="report-number").action`).String())
		assert.NotContains(t, audit.Raw, "literal-marker", "generated replacement text is not a source or egress hit")
	})
	t.Run("all matched categories remain filterable after the evidence limit", func(t *testing.T) {
		response := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, `{"default_mode":"audit","groups":{},"rules":[]}`)
		require.Equal(t, http.StatusOK, response.Code)
		messages := strings.Repeat(`{"role":"user","content":"Contact user@example.test"},`, 64) +
			fmt.Sprintf(`{"role":"user","content":%q},{"role":"user","content":"last@example.test"},{"role":"user","content":"all clear"}`, strings.Repeat("198.51.100.27 ", 193))
		result := h.post(t, "/v1/chat/completions", fmt.Sprintf(`{"model":%q,"messages":[%s]}`, relayTestModel, messages))
		require.Equal(t, http.StatusOK, result.status)
		detail := latestConversationAuditDetail(t, api, adminToken)
		for _, evidence := range []gjson.Result{detail.Get("audit"), detail.Get("audit.attempts.0")} {
			assert.Len(t, evidence.Get("findings").Array(), 64)
			assert.EqualValues(t, 2, evidence.Get("omitted_findings").Int())
			assert.JSONEq(t, `["email","ipv4"]`, evidence.Get("matched_categories").Raw)
		}
		assert.Len(t, detail.Get("input.64.ranges").Array(), 192)
		assert.Equal(t, "ipv4", detail.Get("input.64.ranges.0.category").String())
		assert.True(t, detail.Get("input.64.ranges_truncated").Bool())
		assert.Empty(t, detail.Get("input.65.ranges").Array())
		assert.True(t, detail.Get("input.65.ranges_truncated").Bool())
		assert.False(t, detail.Get("input.63.ranges_truncated").Exists())
		assert.False(t, detail.Get("input.66.ranges_truncated").Exists())
		list := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/privacy-hits?category=ip", adminToken, "")
		require.Equal(t, http.StatusOK, list.Code)
		row := gjson.GetBytes(list.Body.Bytes(), fmt.Sprintf("data.items.#(id==%d)", detail.Get("id").Int()))
		assert.JSONEq(t, `["email","ip"]`, row.Get("categories").Raw)
	})
	t.Run("only complete matches in the retained input prefix have ranges", func(t *testing.T) {
		response := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, `{"default_mode":"block","groups":{},"rules":[]}`)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		const prefix = "🚀 13800138000 "
		// The 64 KiB UTF-8 prefix stops four digits into the second number.
		filler := strings.Repeat("界", (64*1024-len(prefix)-len(" 1390"))/len("界"))
		body := strings.Replace(relayTestBody, "hello there", prefix+filler+" 13900139000", 1)
		result := h.post(t, "/v1/chat/completions", body)
		require.GreaterOrEqual(t, result.status, 400)
		detail := latestConversationAuditDetail(t, api, adminToken)
		assert.EqualValues(t, 2, detail.Get(`audit.findings.#(category=="phone").count`).Int())
		part := detail.Get("input.0")
		assert.True(t, part.Get("truncated").Bool())
		require.True(t, strings.HasSuffix(part.Get("text").String(), " 1390"))
		assert.JSONEq(t, `[{"start":3,"end":14,"category":"phone","rule":"phone"}]`, part.Get("ranges").Raw)
	})
	t.Run("local_validation_rejects_before_sending", func(t *testing.T) {
		response := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, `{"default_mode":"audit","groups":{},"rules":[]}`)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		h.upstream.reset()
		body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"Contact test@example.invalid"}],"web_search_options":{"search_context_size":"invalid"}}`, relayTestModel)
		result := h.post(t, "/v1/chat/completions", body)
		require.Equal(t, http.StatusBadRequest, result.status, result.body)
		require.Contains(t, result.body, "invalid search_context_size")
		require.Empty(t, h.upstream.captured())
		audit := latestConversationAuditDetail(t, api, adminToken).Get("audit")
		assert.Equal(t, "observed", audit.Get(`findings.#(category=="email").action`).String())
		attempts := audit.Get("attempts").Array()
		require.Len(t, attempts, 1)
		assert.Equal(t, "not_sent", attempts[0].Get("outcome").String())
	})
	t.Run("unobserved_attempt_before_non_chat_retry", func(t *testing.T) {
		response := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, `{"default_mode":"audit","groups":{},"rules":[]}`)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		previousRetries := common.RetryTimes
		common.RetryTimes = 1
		t.Cleanup(func() { common.RetryTimes = previousRetries })
		// The AWS SDK rejects the malformed fixture credential before making a network call.
		primary := h.newChannel(constant.ChannelTypeAws, "invalid-sdk-credential")
		priority := int64(10)
		primary.Priority = &priority
		h.install(t, primary)
		backup := h.newChannel(constant.ChannelTypeAnthropic, "upstream-test-key")
		require.NoError(t, backup.Insert())
		model.InitChannelCache()
		h.upstream.reset()
		h.upstream.respond = respondWith(http.StatusOK, "application/json", `{"id":"msg-test","type":"message","role":"assistant","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":4,"output_tokens":1}}`)
		result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "Call 13800138000.", 1))
		require.Equal(t, http.StatusOK, result.status, result.body)
		requests := h.upstream.captured()
		require.Len(t, requests, 1)
		assert.Contains(t, requests[0].URL, "/v1/messages")
		assert.Contains(t, requests[0].Body, "13800138000")
		attempts := latestConversationAuditDetail(t, api, adminToken).Get("audit.attempts").Array()
		require.Len(t, attempts, 2)
		assert.Equal(t, "unknown", attempts[0].Get("outcome").String())
		assert.Equal(t, "unchecked", attempts[0].Get("content_status").String())
		assert.Equal(t, "sent", attempts[1].Get("outcome").String())
		assert.Equal(t, "matched", attempts[1].Get("content_status").String(), "the outgoing Claude request is inspected on the retry")
	})
}

// Exercise the real retry loop: the second channel must receive its own policy's
// representation, including when the first channel already received masked text.
func TestUnifiedConversationPrivacyAcrossChannelRetry(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	previous := operation_setting.GetConversationAuditPolicy()
	oldRetries := common.RetryTimes
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous); common.RetryTimes = oldRetries })
	common.RetryTimes = 1
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", h.userID).Update("group", "research").Error)
	primary := h.newChannel(constant.ChannelTypeOpenAI, "primary-test-key")
	priority := int64(10)
	primary.Priority = &priority
	h.install(t, primary)
	backup := h.newChannel(constant.ChannelTypeOpenAI, "secondary-test-key")
	require.NoError(t, backup.Insert())
	model.InitChannelCache()
	h.upstream.respond = func(w http.ResponseWriter, attempt int, req capturedRequest) {
		if attempt == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":{"message":"upstream temporarily unavailable","type":"upstream_error"}}`)
			return
		}
		writeChat(w, req)
	}
	const phone = "13800138000"
	const mask = "[CONTACT]"
	for _, tc := range []struct {
		name          string
		external      int
		first, second string
	}{
		{"external primary", primary.Id, mask, phone},
		{"external backup", backup.Id, phone, mask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := fmt.Sprintf(`{"version":2,"default_mode":"block","categories":["phone"],"replacement":"[CONTACT]","final_check":"reject","exceptions":[{"scope":"account_group","value":"research","mode":"audit"},{"scope":"channel","value":"%d","mode":"replace"}]}`, tc.external)
			saved := conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/audit-policy", admin, policy)
			require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
			h.upstream.reset()
			result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", phone, 1))
			require.Equal(t, http.StatusOK, result.status, result.body)
			requests := h.upstream.captured()
			require.Len(t, requests, 2)
			assert.Equal(t, tc.first, gjson.Get(requests[0].Body, "messages.0.content").String())
			assert.Equal(t, tc.second, gjson.Get(requests[1].Body, "messages.0.content").String())
			attempts := latestConversationAuditDetail(t, api, admin).Get("audit.attempts").Array()
			require.Len(t, attempts, 2)
			for i, channelID := range []int{primary.Id, backup.Id} {
				attempt := attempts[i]
				assert.EqualValues(t, channelID, attempt.Get("channel_id").Int())
				assert.EqualValues(t, 2, attempt.Get("policy_version").Int())
				assert.Equal(t, "research", attempt.Get(`matched_exceptions.#(scope=="account_group").value`).String())
				if channelID == tc.external {
					assert.Equal(t, "replace", attempt.Get("mode").String())
					assert.Len(t, attempt.Get("matched_exceptions").Array(), 2)
				} else {
					assert.Equal(t, "audit", attempt.Get("mode").String())
					assert.Len(t, attempt.Get("matched_exceptions").Array(), 1)
				}
			}
		})
	}
}

func latestConversationAuditDetail(t *testing.T, api http.Handler, adminToken string) gjson.Result {
	t.Helper()
	const records = "/api/conversation-retention/records"
	response := conversationAPIRequest(t, api, http.MethodGet, records, adminToken, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	items := gjson.GetBytes(response.Body.Bytes(), "data.items").Array()
	require.NotEmpty(t, items)
	response = conversationAPIRequest(t, api, http.MethodGet, records+"/"+items[0].Get("id").String(), adminToken, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	return gjson.GetBytes(response.Body.Bytes(), "data")
}

func TestStoredV1RulesKeepUnifiedInspection(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	channel := h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key")
	channel.SetSetting(dto.ChannelSettings{PassThroughBodyEnabled: true})
	h.install(t, channel)
	previous := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous) })
	const legacy = `{"version":1,"default_mode":"audit","rules":[{"name":"Staff number","category":"custom","pattern":"EMP-[0-9]+"}]}`
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: legacy}))
	file := base64.StdEncoding.EncodeToString([]byte("EMP-123"))
	chat := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":[{"type":"text","text":"Read the file"},{"type":"file","file":{"filename":"staff.txt","file_data":"data:text/plain;base64,%s"}}]}]}`, relayTestModel, file)
	result := h.post(t, "/v1/chat/completions", chat)
	require.Equal(t, http.StatusOK, result.status, result.body)
	audit := latestConversationAuditDetail(t, api, admin).Get("audit")
	assert.EqualValues(t, 1, audit.Get(`findings.#(rule=="Staff number").count`).Int())
	h.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_test","object":"response","model":"gpt-4o-mini","status":"completed","output":[]}`)
	}
	result = h.post(t, "/v1/responses", fmt.Sprintf(`{"model":%q,"input":"Summarize the meeting"}`, relayTestModel))
	require.Equal(t, http.StatusOK, result.status, result.body)
	audit = latestConversationAuditDetail(t, api, admin).Get("audit")
	assert.Equal(t, "clear", audit.Get("attempts.0.content_status").String())
}

func TestConversationAuditExclusiveDetector(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	previous := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous) })
	const policy = `{"version":2,"default_mode":"replace","categories":["email"],"detector":"regex","regex_source":"%s","replacement":"[MASK]","final_check":"reject","rules":[{"name":"ticket","category":"custom","pattern":"RPT-[0-9]+"}]}`
	const message = "user@corp.example RPT-42"
	t.Run("existing v2 keeps both regex sources until a source is saved", func(t *testing.T) {
		previousRetention := operation_setting.ConversationRetentionSnapshot().Options()
		t.Cleanup(func() { require.NoError(t, model.UpdateOptionsBulk(previousRetention)) })
		const old = `{"version":2,"default_mode":"replace","categories":["email"],"replacement":"[MASK]","final_check":"reject","rules":[{"name":"ticket","category":"custom","pattern":"RPT-[0-9]+"}]}`
		require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: old}))
		const path = "/api/conversation-retention/audit-settings"
		settings := conversationAPIRequest(t, api, http.MethodGet, path, admin, "")
		require.Equal(t, http.StatusOK, settings.Code)
		draft, err := sjson.Set(gjson.GetBytes(settings.Body.Bytes(), "data").Raw, "retention.body_retention_days", 5)
		require.NoError(t, err)
		for _, tc := range []struct{ source, want string }{
			{"", "[MASK] [MASK]"},
			{"custom", "user@corp.example [MASK]"},
			{"", "user@corp.example [MASK]"}, // A previously opened retention form omits the source.
		} {
			payload := draft
			if tc.source != "" {
				payload, err = sjson.Set(draft, "policy.regex_source", tc.source)
				require.NoError(t, err)
			}
			saved := conversationAPIRequest(t, api, http.MethodPut, path, admin, payload)
			require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
			h.upstream.reset()
			result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", message, 1))
			require.Equal(t, http.StatusOK, result.status)
			sent := h.upstream.captured()
			require.Len(t, sent, 1)
			assert.Equal(t, tc.want, gjson.Get(sent[0].Body, "messages.0.content").String())
		}
	})
	for _, tc := range []struct{ source, want string }{
		{"builtin", "[MASK] RPT-42"},
		{"custom", "user@corp.example [MASK]"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			res := conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/audit-policy", admin, fmt.Sprintf(policy, tc.source))
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			h.upstream.reset()
			res2 := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", message, 1))
			require.Equal(t, http.StatusOK, res2.status, res2.body)
			sent := h.upstream.captured()
			require.Len(t, sent, 1)
			assert.Equal(t, tc.want, gjson.Get(sent[0].Body, "messages.0.content").String())
		})
	}
	t.Run("older dashboard retains the selected rule source", func(t *testing.T) {
		const path = "/api/conversation-retention/audit-policy"
		draft := fmt.Sprintf(policy, "custom")
		saved := conversationAPIRequest(t, api, http.MethodPut, path, admin, draft)
		require.Equal(t, http.StatusOK, saved.Code)
		legacy := strings.Replace(draft, `"detector":"regex","regex_source":"custom",`, "", 1)
		policyOnlyAction := strings.Replace(legacy, `"default_mode":"replace"`, `"default_mode":"block"`, 1)
		saved = conversationAPIRequest(t, api, http.MethodPut, path, admin, policyOnlyAction)
		require.Equal(t, http.StatusOK, saved.Code)
		assert.Equal(t, "custom", gjson.GetBytes(saved.Body.Bytes(), "data.regex_source").String())
	})
	t.Run("allow only matched values across ingress and egress", func(t *testing.T) {
		const draft = `{"version":2,"default_mode":"replace","detector":"regex","regex_source":"builtin","categories":["email","ip"],"replacement":"[MASK]","final_check":"reject","allowlist":[{"type":"exact","value":"support@example.com"},{"type":"domain_suffix","value":"docs.example.org"},{"type":"ip_cidr","value":"192.0.2.0/24"},{"type":"ip_cidr","value":"2001:db8::/32"}]}`
		res := conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/audit-policy", admin, draft)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		const input = "support@example.com help@Sub.Docs.Example.org other@notdocs.example.org 192.0.2.17 192.0.3.17 2001:db8::42"
		const want = "support@example.com help@Sub.Docs.Example.org [MASK] 192.0.2.17 [MASK] 2001:db8::42"
		h.upstream.reset()
		result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", input, 1))
		require.Equal(t, http.StatusOK, result.status, result.body)
		sent := h.upstream.captured()
		require.Len(t, sent, 1)
		assert.Equal(t, want, gjson.Get(sent[0].Body, "messages.0.content").String())
		for _, invalid := range []string{
			strings.Replace(draft, "192.0.2.0/24", "192.0.2.0/42", 1),
			strings.Replace(draft, "docs.example.org", "https://docs.example.org/path", 1),
			strings.Replace(draft, "ip_cidr", "other", 1),
		} {
			rr := conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/audit-policy", admin, invalid)
			assert.Equal(t, http.StatusBadRequest, rr.Code)
		}
	})
}

// Set ASTRLINK_GUARD_HOME to the bundled worker and model to run the same
// route-level assertions against the weights shipped in the gateway image.
func TestAstrLinkGuardThroughRelay(t *testing.T) {
	if _, configured := os.LookupEnv("ASTRLINK_GUARD_HOME"); !configured {
		if _, err := os.Stat(filepath.Join("/opt/astrlink-guard", "astrlink-privacy-worker")); os.IsNotExist(err) {
			t.Skip("set ASTRLINK_GUARD_HOME to run the bundled INT8 model")
		}
	}
	const user = "🚀 请联系张伟，邮箱 zhang@example.org。"
	const tool = "收货地址：北京市海淀区中关村大街 27 号。"
	const protected = "请联系李雷核对结果。"
	const mask = "[PRIVATE]"
	for _, tc := range []struct {
		name, path, body, userPath, toolPath, instructionPath, reply string
		channel                                                      int
	}{
		{"chat stream passthrough", "/v1/chat/completions",
			`{"model":"gpt-4o-mini","stream":true,"messages":[{"role":"system","content":%q},{"role":"user","content":%q},{"role":"assistant","tool_calls":[{"id":"c","type":"function","function":{"name":"lookup","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c","content":%q}]}`,
			"messages.1.content", "messages.3.content", "messages.0.content", "", constant.ChannelTypeOpenAI},
		{"responses", "/v1/responses",
			`{"model":"gpt-4o-mini","instructions":%q,"input":[{"role":"user","content":[{"type":"input_text","text":%q}]},{"type":"function_call","call_id":"c","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"c","output":%q}]}`,
			"input.0.content.0.text", "input.2.output", "instructions", `{"id":"resp_1","object":"response","model":"gpt-4o-mini","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`, constant.ChannelTypeOpenAI},
		{"claude", "/v1/messages",
			`{"model":"gpt-4o-mini","max_tokens":32,"system":%q,"messages":[{"role":"user","content":%q},{"role":"assistant","content":[{"type":"tool_use","id":"c","name":"lookup","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":%q}]}]}`,
			"messages.0.content", "messages.2.content.0.content", "system", `{"id":"msg_1","type":"message","role":"assistant","model":"gpt-4o-mini","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`, constant.ChannelTypeAnthropic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newRelayHarness(t)
			api, admin, _ := newConversationAdminAPI(t, h)
			channel := h.newChannel(tc.channel, "upstream-test-key")
			if tc.reply == "" {
				channel.SetSetting(dto.ChannelSettings{PassThroughBodyEnabled: true})
			} else {
				h.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, tc.reply)
				}
			}
			h.install(t, channel)
			previous := operation_setting.GetConversationAuditPolicy()
			t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous) })
			const path = "/api/conversation-retention/audit-policy"
			const policy = `{"version":2,"default_mode":"%s","categories":["email"],"replacement":"[PRIVATE]","final_check":"reject","astrlink_guard":{"enabled":true,"categories":["private_person","private_address","email"]}}`
			for _, mode := range []string{"audit", "replace", "block"} {
				t.Run(mode, func(t *testing.T) {
					saved := conversationAPIRequest(t, api, http.MethodPut, path, admin, fmt.Sprintf(policy, mode))
					require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
					h.upstream.reset()
					result := h.post(t, tc.path, fmt.Sprintf(tc.body, protected, user, tool))
					sent := h.upstream.captured()
					if mode == "block" {
						require.Equal(t, http.StatusBadRequest, result.status, result.body)
						require.Empty(t, sent)
					} else {
						require.Equal(t, http.StatusOK, result.status, result.body)
						require.Len(t, sent, 1)
						assert.Contains(t, gjson.Get(sent[0].Body, tc.instructionPath).String(), protected)
						u, v := user, tool
						if mode == "replace" {
							u, v = "🚀 请联系"+mask+"，邮箱 "+mask+"。", "收货地址："+mask+"。"
						}
						assert.Equal(t, u, gjson.Get(sent[0].Body, tc.userPath).String())
						assert.Equal(t, v, gjson.Get(sent[0].Body, tc.toolPath).String())
					}
					detail := latestConversationAuditDetail(t, api, admin)
					nameRange := detail.Get(`input.#(role=="user").ranges.#(category=="private_person")`)
					require.True(t, nameRange.Exists(), "model matches should locate the retained user text")
					assert.EqualValues(t, 6, nameRange.Get("start").Int())
					assert.EqualValues(t, 8, nameRange.Get("end").Int())
					audit := detail.Get("audit")
					assert.False(t, audit.Get("inspection_failed").Bool(), audit.Raw)
					assert.Equal(t, "astrlink_guard", audit.Get(`findings.#(category=="private_person").source`).String(), audit.Raw)
					assert.Equal(t, "astrlink_guard", audit.Get(`findings.#(category=="private_address").source`).String(), audit.Raw)
					assert.True(t, audit.Get(`findings.#(rule=="astrlink-guard:email")`).Exists(), audit.Raw)
					assert.False(t, audit.Get(`findings.#(rule=="email")`).Exists(), audit.Raw)
					stats := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=local_model&period=all&category=email", admin, "")
					require.Equal(t, http.StatusOK, stats.Code, stats.Body.String())
					require.Equal(t, detail.Get("id").Int(), gjson.GetBytes(stats.Body.Bytes(), "data.requests.0.record_id").Int())
					assert.EqualValues(t, 1, gjson.GetBytes(stats.Body.Bytes(), "data.requests.0.hit_count").Int())
				})
			}
		})
	}
	t.Run("channel override and retry select the effective model policy", func(t *testing.T) {
		h := newRelayHarness(t)
		api, admin, _ := newConversationAdminAPI(t, h)
		previous, retries := operation_setting.GetConversationAuditPolicy(), common.RetryTimes
		t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous); common.RetryTimes = retries })
		common.RetryTimes = 1
		primary := h.newChannel(constant.ChannelTypeOpenAI, "primary-test-key")
		priority := int64(10)
		primary.Priority = &priority
		override := `{"messages":[{"role":"user","content":"请联系李雷核对结果。"}]}`
		primary.ParamOverride = &override
		h.install(t, primary)
		backup := h.newChannel(constant.ChannelTypeOpenAI, "backup-test-key")
		require.NoError(t, backup.Insert())
		model.InitChannelCache()
		policy := fmt.Sprintf(`{"version":2,"default_mode":"audit","categories":[],"replacement":"[PRIVATE]","final_check":"reject","exceptions":[{"scope":"channel","value":"%d","mode":"replace"}],"astrlink_guard":{"enabled":true,"categories":["private_person"]}}`, primary.Id)
		saved := conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/audit-policy", admin, policy)
		require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
		h.upstream.respond = func(w http.ResponseWriter, attempt int, req capturedRequest) {
			if attempt == 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, `{"error":{"message":"unavailable","type":"upstream_error"}}`)
				return
			}
			writeChat(w, req)
		}
		result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "请联系张伟", 1))
		require.Equal(t, http.StatusOK, result.status, result.body)
		sent := h.upstream.captured()
		require.Len(t, sent, 2)
		assert.Equal(t, "请联系[PRIVATE]核对结果。", gjson.Get(sent[0].Body, "messages.0.content").String())
		assert.Equal(t, "请联系张伟", gjson.Get(sent[1].Body, "messages.0.content").String())
		attempts := latestConversationAuditDetail(t, api, admin).Get("audit.attempts").Array()
		require.Len(t, attempts, 2)
		assert.Equal(t, "astrlink_guard", attempts[0].Get(`findings.#(action=="replaced").source`).String())
		assert.Equal(t, "audit", attempts[1].Get("mode").String())
	})
}

func TestAstrLinkGuardUnavailableThroughRelay(t *testing.T) {
	t.Setenv("ASTRLINK_GUARD_HOME", t.TempDir())
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	previous := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous) })
	const path = "/api/conversation-retention/audit-policy"
	const policy = `{"version":2,"default_mode":"%s","categories":["email"],"replacement":"[PRIVATE]","final_check":"reject","astrlink_guard":{"enabled":true,"categories":["private_person"]}}`
	t.Run("older settings form preserves the detector", func(t *testing.T) {
		saved := conversationAPIRequest(t, api, http.MethodPut, path, admin, fmt.Sprintf(policy, "audit"))
		require.Equal(t, http.StatusOK, saved.Code)
		legacy, err := sjson.Delete(fmt.Sprintf(policy, "off"), "astrlink_guard")
		require.NoError(t, err)
		saved = conversationAPIRequest(t, api, http.MethodPut, path, admin, legacy)
		require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
		stored := conversationAPIRequest(t, api, http.MethodGet, path, admin, "")
		assert.True(t, gjson.GetBytes(stored.Body.Bytes(), "data.astrlink_guard.enabled").Bool())
		assert.JSONEq(t, `["private_person"]`, gjson.GetBytes(stored.Body.Bytes(), "data.astrlink_guard.categories").Raw)
	})
	raw := strings.Replace(relayTestBody, "hello there", "send to help@example.org", 1)
	for _, mode := range []string{"audit", "block", "replace", "off"} {
		t.Run(mode, func(t *testing.T) {
			saved := conversationAPIRequest(t, api, http.MethodPut, path, admin, fmt.Sprintf(policy, mode))
			require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
			h.upstream.reset()
			result := h.post(t, "/v1/chat/completions", raw)
			if mode == "off" {
				require.Equal(t, http.StatusOK, result.status, result.body)
				require.Len(t, h.upstream.captured(), 1)
				return
			}
			audit := latestConversationAuditDetail(t, api, admin).Get("audit")
			require.True(t, audit.Get("inspection_failed").Bool(), audit.Raw)
			if mode == "audit" {
				require.Equal(t, http.StatusOK, result.status, result.body)
				sent := h.upstream.captured()
				require.Len(t, sent, 1)
				assert.Contains(t, sent[0].Body, "help@example.org")
				assert.Empty(t, audit.Get("matched_categories").Array(), "a failed model cannot fall back to email rules")
			} else {
				assert.GreaterOrEqual(t, result.status, 400)
				assert.Empty(t, h.upstream.captured())
			}
		})
	}
}

func TestConversationAuditSensitiveDataCategories(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, _ := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	const policyURL = "/api/conversation-retention/audit-policy"
	initial := conversationAPIRequest(t, api, http.MethodGet, policyURL, adminToken, "")
	require.Equal(t, http.StatusOK, initial.Code, initial.Body.String())
	policy := gjson.GetBytes(initial.Body.Bytes(), "data").Raw
	t.Cleanup(func() {
		res := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, policy)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	})
	const draft = `{"version":2,"detector":"regex","regex_source":"%s","default_mode":"replace","categories":["phone","email","id_card","bank_card","api_key","password","ip"],"replacement":"[REDACTED]","final_check":"reject","rules":[{"name":"service-token","pattern":"SVC-[A-F0-9]{8}","category":"api_key"},{"name":"report-number","pattern":"RPT-[0-9]{4}","category":"custom"}]}`

	// Only the synthetic value should change. Its label, delimiters and neighbouring text stay intact.
	type sample struct {
		category, input, sensitive string
	}
	builtin := []sample{
		{"phone", "13800138000 alongside ORD-830012", "13800138000"},
		{"email", "case@example.test alongside case-user", "case@example.test"},
		{"id_card", "11010519491231002X alongside INV-110105194912310020", "11010519491231002X"},
		{"bank_card", "4111111111111111 alongside TX-4111111111111112", "4111111111111111"},
		{"api_key", "sk-proj-abc123DEF456ghi789JKL0 alongside release-v2.13.4", "sk-proj-abc123DEF456ghi789JKL0"},
		{"password", "服务器密码：演示@42!；请核对配置。", "演示@42!"},
		{"password", "服务器密码：“演示 口令@42!”；请核对配置。", "演示 口令@42!"},
		{"password", `{"password": "demo pass! 42", "port": 8443}`, "demo pass! 42"},
		{"password", `{"password":null,"pwd":"合成密码"}`, "合成密码"},
		{"password", `'password': PlainExample!`, "PlainExample!"},
		{"password", "pwd=demo@42!#v2&port=8443", "demo@42!#v2"},
		{"ipv6", "prefix 2001:db8:8::/64", "2001:db8:8::"},
		{"ipv6", "mapped [::ffff:10.24.8.17]:443", "::ffff:10.24.8.17"},
		{"ipv4", "direct 10.24.8.17:443", "10.24.8.17"},
		{"", `password=[REDACTED] and {"password":"[REDACTED]"} at 09:12:16, invalid address 2001:db8::1::2`, ""},
	}
	custom := []sample{
		{"api_key", "SVC-ABCD1234 alongside SVC-public", "SVC-ABCD1234"},
		{"custom", "RPT-4217 alongside TICKET-4217", "RPT-4217"},
	}
	for _, tc := range []struct {
		source string
		pairs  []sample
	}{{"builtin", builtin}, {"custom", custom}} {
		t.Run(tc.source, func(t *testing.T) {
			response := conversationAPIRequest(t, api, http.MethodPut, policyURL, adminToken, fmt.Sprintf(draft, tc.source))
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			pairs := tc.pairs
			h.upstream.reset()
			messages := make([]map[string]string, 0, len(pairs))
			for _, pair := range pairs {
				messages = append(messages, map[string]string{"role": "user", "content": pair.input})
			}
			body, err := common.Marshal(map[string]any{"model": relayTestModel, "messages": messages})
			require.NoError(t, err)
			result := h.post(t, "/v1/chat/completions", string(body))
			require.Equal(t, http.StatusOK, result.status, result.body)
			upstream := h.upstream.captured()
			require.Len(t, upstream, 1)
			sent := gjson.Get(upstream[0].Body, "messages").Array()
			require.Len(t, sent, len(pairs))
			findings := latestConversationAuditDetail(t, api, adminToken).Get("audit.findings")
			expectedFindings := 0
			for i, pair := range pairs {
				path := fmt.Sprintf("/messages/%d/content", i)
				finding := findings.Get(fmt.Sprintf(`#(path==%q)`, path))
				if pair.sensitive == "" {
					assert.Equal(t, pair.input, sent[i].Get("content").String())
					assert.False(t, finding.Exists(), path)
					continue
				}
				expectedFindings++
				assert.Equal(t, strings.Replace(pair.input, pair.sensitive, "[REDACTED]", 1), sent[i].Get("content").String())
				assert.Equal(t, pair.category, finding.Get("category").String(), path)
				assert.EqualValues(t, 1, finding.Get("count").Int(), path)
			}
			assert.Len(t, findings.Array(), expectedFindings)
		})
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
		body, encodeErr := common.Marshal(map[string]any{"id": "retained", "object": "chat.completion", "model": relayTestModel, "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": answer, "reasoning_content": "reasoning note", "tool_calls": []any{map[string]any{"id": "call-1", "type": "function", "function": map[string]any{"name": "lookup", "arguments": arguments}}}}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 10, "total_tokens": 20}})
		if encodeErr != nil {
			panic(encodeErr)
		}
		_, _ = w.Write(body)
	}
	result := h.post(t, "/v1/chat/completions", string(requestBody))
	require.Equal(t, http.StatusOK, result.status)
	assert.Contains(t, result.body, "-answer-tail", "retention must not truncate the client response")
	assert.Contains(t, result.body, "reasoning note")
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
	assert.False(t, gjson.GetBytes(response.Body.Bytes(), `data.output.#(kind=="reasoning")`).Exists())
	assert.Contains(t, detail.Data.Input, types.ConversationPart{Role: "user", Kind: "text", Text: "当前问题必须保留"})
	for _, parts := range [][]types.ConversationPart{detail.Data.Input, detail.Data.Output} {
		bytesKept := 0
		for _, part := range parts {
			assert.False(t, strings.ContainsRune(part.Text, '\uFFFD'), "truncation must preserve complete UTF-8 characters")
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
	require.NoError(t, model.DB.AutoMigrate(&model.ConversationRecord{}, &model.ConversationBody{}, &model.ConversationHit{}, &model.SystemTask{}))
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
	assert.Contains(t, response.Body.String(), `"retention_days":30`)
	assert.Contains(t, response.Body.String(), `"body_retention_days":7`)
	for _, days := range []int{0, -1, 3651} {
		response = conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/settings", adminToken, fmt.Sprintf(`{"retention_days":%d}`, days))
		assert.Equal(t, http.StatusBadRequest, response.Code)
	}
	response = conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/settings", adminToken, `{"retention_days":30}`)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	response = conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/settings", adminToken, "")
	assert.Contains(t, response.Body.String(), `"retention_days":30`)
	assert.Contains(t, response.Body.String(), `"body_retention_days":30`)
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

func TestImagePrivacyHitRetainsOnlyEvidence(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	const policyURL = "/api/conversation-retention/audit-policy"
	previous := conversationAPIRequest(t, api, http.MethodGet, policyURL, admin, "")
	require.Equal(t, http.StatusOK, previous.Code, previous.Body.String())
	t.Cleanup(func() {
		policy := gjson.GetBytes(previous.Body.Bytes(), "data").Raw
		assert.Equal(t, http.StatusOK, conversationAPIRequest(t, api, http.MethodPut, policyURL, admin, policy).Code)
	})
	saved := conversationAPIRequest(t, api, http.MethodPut, policyURL, admin, `{"default_mode":"block","groups":{},"rules":[]}`)
	require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
	const path = "/v1/images/generations"
	h.post(t, path, fmt.Sprintf(`{"model":%q,"prompt":"Paint a quiet garden"}`, relayTestModel))
	const address = "owner@example.test"
	prompt := "Draw a card for " + address
	generated := h.post(t, path, fmt.Sprintf(`{"model":%q,"prompt":%q}`, relayTestModel, prompt))
	require.GreaterOrEqual(t, generated.status, http.StatusBadRequest, generated.body)
	const fileContents = "private-image-bytes"
	contentType, body := multipartRequest(t, map[string]string{"model": relayTestModel, "prompt": prompt},
		formFile{field: "image", filename: "card.png", contentType: "image/png", content: []byte(fileContents)})
	edited := h.send(t, "/v1/images/edits", contentType, body)
	require.GreaterOrEqual(t, edited.status, http.StatusBadRequest, edited.body)
	hits := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/privacy-hits", admin, "")
	require.Equal(t, http.StatusOK, hits.Code, hits.Body.String())
	rows := gjson.GetBytes(hits.Body.Bytes(), "data.items").Array()
	require.Len(t, rows, 2)
	for _, row := range rows {
		assert.Equal(t, "openai_image", row.Get("protocol").String())
		assert.Equal(t, "blocked", row.Get("action").String())
		assert.JSONEq(t, `["email"]`, row.Get("rules").Raw)
		detail := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records/"+row.Get("id").String(), admin, "")
		require.Equal(t, http.StatusOK, detail.Code, detail.Body.String())
		assert.JSONEq(t, "[]", gjson.GetBytes(detail.Body.Bytes(), "data.input").Raw)
		assert.JSONEq(t, "[]", gjson.GetBytes(detail.Body.Bytes(), "data.output").Raw)
		assert.NotContains(t, detail.Body.String(), address)
		assert.NotContains(t, detail.Body.String(), fileContents)
	}
	records := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records", admin, "")
	require.Equal(t, http.StatusOK, records.Code)
	assert.EqualValues(t, 2, gjson.GetBytes(records.Body.Bytes(), "data.total").Int())
	t.Run("replacement reaches image upstream and lists the rule", func(t *testing.T) {
		const configured = `{"version":2,"default_mode":"replace","categories":["phone"],"rules":[],"final_check":"reject","replacement":"[PHONE]","exceptions":[]}`
		resp := conversationAPIRequest(t, api, http.MethodPut, policyURL, admin, configured)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		h.upstream.reset()
		h.upstream.respond = respondWith(http.StatusOK, "application/json", `{"created":1,"data":[{"url":"https://example.test/generated.png"}]}`)
		result := h.post(t, path, fmt.Sprintf(`{"model":%q,"prompt":"Make a card for 13800138000"}`, relayTestModel))
		require.Equal(t, http.StatusOK, result.status, result.body)
		sent := h.upstream.captured()
		require.Len(t, sent, 1)
		assert.Equal(t, "Make a card for [PHONE]", gjson.Get(sent[0].Body, "prompt").String())
		hits := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/privacy-hits", admin, "")
		require.Equal(t, http.StatusOK, hits.Code)
		replaced := gjson.GetBytes(hits.Body.Bytes(), `data.items.#(action=="replaced")`)
		assert.Equal(t, "openai_image", replaced.Get("protocol").String())
		assert.JSONEq(t, `["phone"]`, replaced.Get("rules").Raw)
		assert.NotContains(t, hits.Body.String(), "13800138000")
	})

}

func TestConversationPrivacyHitDashboard(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, user := newConversationAdminAPI(t, h)
	const hits = "/api/conversation-retention/privacy-hits"
	record := model.ConversationRecord{UserID: h.userID, Username: "capture-owner", Tool: "editor", SessionID: "privacy-session", CreatedAt: 10}
	content := types.ConversationContent{Input: []types.ConversationPart{{Role: "user", Kind: "text", Text: "Review these changes"}}}
	require.NoError(t, model.CreateConversationRecord(&record, content))
	record.ID = 0
	record.CreatedAt = 11
	content.Audit = &types.ConversationAudit{
		Mode: "replace", Findings: []types.ConversationAuditFinding{{Category: "ipv4", Rule: "ipv4", Count: 1, Action: "replaced"}},
		Attempts: []types.ConversationAuditAttempt{{Findings: []types.ConversationAuditFinding{
			{Category: "ipv4", Rule: "internal-host", Count: 1, Action: "replaced"},
			{Category: "ipv4", Rule: "ipv4", Count: 1, Action: "replaced"},
		}}},
	}
	require.NoError(t, model.CreateConversationRecord(&record, content))
	list := conversationAPIRequest(t, api, http.MethodGet, hits, admin, "")
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	data := gjson.GetBytes(list.Body.Bytes(), "data")
	require.EqualValues(t, 1, data.Get("total").Int())
	row := data.Get("items.0")
	assert.Equal(t, record.ID, row.Get("id").Int())
	assert.Equal(t, "capture-owner", row.Get("username").String())
	assert.Equal(t, "Review these changes", row.Get("title").String())
	assert.EqualValues(t, 2, row.Get("request_count").Int())
	assert.Equal(t, "replace", row.Get("mode").String())
	assert.Equal(t, "replaced", row.Get("action").String())
	assert.JSONEq(t, `["ip"]`, row.Get("categories").Raw)
	assert.JSONEq(t, `["ipv4","internal-host"]`, row.Get("rules").Raw)
	assert.False(t, row.Get("input").Exists())
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, hits, user, "").Code)
	for _, invalid := range []string{"?category=unsupported", "?mode=unsupported", "?p=0", "?start_timestamp=3&end_timestamp=2"} {
		assert.Equal(t, http.StatusBadRequest, conversationAPIRequest(t, api, http.MethodGet, hits+invalid, admin, "").Code)
	}
	list = conversationAPIRequest(t, api, http.MethodGet, hits+"?username=someone-else", admin, "")
	require.Equal(t, http.StatusOK, list.Code)
	assert.Zero(t, gjson.GetBytes(list.Body.Bytes(), "data.total").Int())

	firstHit := record.ID
	record.ID = 0
	require.NoError(t, model.CreateConversationRecord(&record, types.ConversationContent{}))
	record.ID = 0
	require.NoError(t, model.CreateConversationRecord(&record, content))
	endpoint := "/api/conversation-retention/sessions/" + record.ConversationKey + "/privacy-hits"
	locator := conversationAPIRequest(t, api, http.MethodGet, endpoint, admin, "")
	require.Equal(t, http.StatusOK, locator.Code, locator.Body.String())
	assert.JSONEq(t, fmt.Sprintf(`[{"record_id":%d,"ordinal":2},{"record_id":%d,"ordinal":4}]`, firstHit, record.ID),
		gjson.GetBytes(locator.Body.Bytes(), "data").Raw)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, endpoint, user, "").Code)
}

func TestConversationManualCleanupScopes(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, user := newConversationAdminAPI(t, h)
	const endpoint = "/api/conversation-retention/cleanup"
	for _, body := range []string{`{}`, `{"scope":"other"}`, `{"scope":"selected","record_ids":[]}`, `{"scope":"selected","record_ids":[-1]}`, `{"scope":"all","before_timestamp":1}`, `{"scope":"before","before_timestamp":1,"record_ids":[1]}`} {
		r := conversationAPIRequest(t, api, http.MethodPost, endpoint, admin, body)
		assert.Equal(t, http.StatusBadRequest, r.Code, body)
	}
	row := model.ConversationRecord{UserID: h.userID, RequestID: "selected", SessionID: "retry-session"}
	require.NoError(t, model.CreateConversationRecord(&row, types.ConversationContent{}))
	selected := fmt.Sprintf(`{"scope":"selected","record_ids":[%d]}`, row.ID)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodPost, endpoint, user, selected).Code)
	queued := conversationAPIRequest(t, api, http.MethodPost, endpoint, admin, selected)
	require.Equal(t, http.StatusOK, queued.Code, queued.Body.String())
	taskID := gjson.GetBytes(queued.Body.Bytes(), "data.task_id").String()
	require.NotEmpty(t, taskID)
	later := model.ConversationRecord{UserID: row.UserID, RequestID: "after-submit", SessionID: row.SessionID}
	require.NoError(t, model.CreateConversationRecord(&later, types.ConversationContent{}))
	retry := conversationAPIRequest(t, api, http.MethodPost, endpoint, admin, selected)
	require.Equal(t, http.StatusOK, retry.Code, retry.Body.String())
	assert.Equal(t, taskID, gjson.GetBytes(retry.Body.Bytes(), "data.task_id").String())
	conflict := conversationAPIRequest(t, api, http.MethodPost, endpoint, admin, `{"scope":"all"}`)
	assert.Equal(t, http.StatusConflict, conflict.Code)
	status := conversationAPIRequest(t, api, http.MethodGet, endpoint+"/"+taskID, admin, "")
	assert.Equal(t, model.SystemTaskStatusPending, model.SystemTaskStatus(gjson.GetBytes(status.Body.Bytes(), "data.status").String()))
	assert.Equal(t, row.ID, gjson.GetBytes(status.Body.Bytes(), "data.payload.max_record_id").Int())
}

func TestConversationAuditSettingsCommitPolicyAndRetentionTogether(t *testing.T) {
	h := newRelayHarness(t)
	api, adminToken, userToken := newConversationAdminAPI(t, h)
	previousRetention := *operation_setting.GetConversationRetentionSetting()
	previousAudit, err := common.Marshal(operation_setting.GetConversationAuditPolicy())
	require.NoError(t, err)
	t.Cleanup(func() {
		*operation_setting.GetConversationRetentionSetting() = previousRetention
		require.NoError(t, operation_setting.LoadConversationAuditPolicy(string(previousAudit)))
	})
	const path = "/api/conversation-retention/audit-settings"
	const valid = `{"policy":{"version":2,"detector":"regex","regex_source":"builtin","default_mode":"off","categories":[],"rules":[],"mask_replies":true,"final_check":"reject","replacement":"[MASK]","exceptions":[{"scope":"channel","value":"10","mode":"block"}]},"retention":{"retention_days":40,"body_retention_days":8}}`
	response := conversationAPIRequest(t, api, http.MethodPut, path, adminToken, valid)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	assert.JSONEq(t, "{}", gjson.GetBytes(envelope.Data, "policy.groups").Raw, "older forms enumerate the group map")
	canonical, err := sjson.DeleteBytes(envelope.Data, "policy.groups")
	require.NoError(t, err)
	assert.JSONEq(t, valid, string(canonical))
	for _, invalid := range []string{
		strings.Replace(valid, `"body_retention_days":8`, `"body_retention_days":41`, 1),
		strings.Replace(valid, `"body_retention_days":8`, `"body_retention_days":0`, 1),
		strings.Replace(valid, `"default_mode":"off"`, `"default_mode":"bad"`, 1),
		strings.Replace(valid, `"version":2`, `"version":-1`, 1),
		`{"policy":{"default_mode":"audit"}}`,
	} {
		response = conversationAPIRequest(t, api, http.MethodPut, path, adminToken, invalid)
		require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	}
	response = conversationAPIRequest(t, api, http.MethodGet, path, adminToken, "")
	require.Equal(t, http.StatusOK, response.Code)
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	canonical, err = sjson.DeleteBytes(envelope.Data, "policy.groups")
	require.NoError(t, err)
	assert.JSONEq(t, valid, string(canonical))
	// Both clients return all fields from GET. The old form edits groups;
	// the unified form edits exceptions and carries the untouched group map.
	put := func(body []byte) gjson.Result {
		saved := conversationAPIRequest(t, api, http.MethodPut, path, adminToken, string(body))
		require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
		return gjson.GetBytes(saved.Body.Bytes(), "data")
	}
	old, err := sjson.SetBytes(envelope.Data, "policy.groups.research", "replace")
	require.NoError(t, err)
	updated := put(old)
	assert.Equal(t, "replace", updated.Get("policy.groups.research").String())
	assert.Equal(t, "replace", updated.Get(`policy.exceptions.#(scope=="account_group").mode`).String())
	assert.Equal(t, "block", updated.Get(`policy.exceptions.#(scope=="channel").mode`).String())
	assert.True(t, updated.Get("policy.mask_replies").Bool())
	assert.Equal(t, "[MASK]", updated.Get("policy.replacement").String())
	newer, err := sjson.Set(updated.Raw, "policy.exceptions.1.mode", "audit")
	require.NoError(t, err)
	updated = put([]byte(newer))
	assert.Equal(t, "audit", updated.Get("policy.groups.research").String())

	// A form opened before upgrade submits its old off/empty policy even
	// when only the retention period was edited. It must not erase a newly
	// migrated global replacement, including when no original rules existed.
	migrated, err := sjson.Set(valid, "policy.default_mode", "replace")
	require.NoError(t, err)
	migrated, err = sjson.Set(migrated, "policy.rules", []map[string]string{{"name": "staff", "category": "custom", "pattern": "EMP-[0-9]+", "replacement": "[ID]"}})
	require.NoError(t, err)
	expected := put([]byte(migrated))
	const stale = `{"policy":{"default_mode":"off","groups":{},"rules":[]},"retention":{"retention_days":41,"body_retention_days":9}}`
	rejected := conversationAPIRequest(t, api, http.MethodPut, path, adminToken, stale)
	require.Equal(t, http.StatusConflict, rejected.Code, rejected.Body.String())
	fresh := conversationAPIRequest(t, api, http.MethodGet, path, adminToken, "")
	require.Equal(t, http.StatusOK, fresh.Code)
	assert.JSONEq(t, expected.Raw, gjson.GetBytes(fresh.Body.Bytes(), "data").Raw)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, path, userToken, "").Code)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodPut, path, userToken, valid).Code)
	t.Run("saving retention preserves a migrated detector and its ordered replacements", func(t *testing.T) {
		const migratedChain = `{"default_mode":"off","profiles":[{"id":"chain","name":"Chain","enabled":true,"global":true,"config":{"categories":[],"finalCheck":"off","rules":[{"pattern":"ID-[0-9]+","replacement":"INTERNAL"},{"pattern":"INTERNAL","replacement":"[PRIVATE]"}]}}]}`
		require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: migratedChain}))
		current := conversationAPIRequest(t, api, http.MethodGet, path, adminToken, "")
		require.Equal(t, http.StatusOK, current.Code, current.Body.String())
		legacy := gjson.GetBytes(current.Body.Bytes(), "data")
		require.EqualValues(t, 1, legacy.Get("policy.version").Int())
		assert.JSONEq(t, "{}", legacy.Get("policy.groups").Raw)
		edited, err := sjson.Set(legacy.Raw, "retention.body_retention_days", 5)
		require.NoError(t, err)
		updated := put([]byte(edited))
		assert.EqualValues(t, 5, updated.Get("retention.body_retention_days").Int())
		h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
		result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "ID-123", 1))
		require.Equal(t, http.StatusOK, result.status, result.body)
		sent := h.upstream.captured()
		require.Len(t, sent, 1)
		assert.Equal(t, "[PRIVATE]", gjson.Get(sent[0].Body, "messages.0.content").String())
	})

}

func TestConversationRetentionHTTPProtocolMatrix(t *testing.T) {
	const claudeReply = `{"id":"msg-1","type":"message","role":"assistant","model":"gpt-4o-mini","content":[{"type":"thinking","thinking":"reasoning note","signature":"c2ln"},{"type":"tool_use","id":"call-output","name":"lookup","input":{"query":"weather"}},{"type":"text","text":"reply tail"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`
	const responsesReply = `{"id":"resp-1","object":"response","status":"completed","model":"gpt-4o-mini","output":[{"type":"reasoning","id":"rs-1","summary":[{"type":"summary_text","text":"reasoning note"}]},{"type":"function_call","id":"fc-1","call_id":"call-output","name":"lookup","arguments":"{\"query\":\"weather\"}"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"reply tail"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`
	const geminiReply = `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"thought":true,"text":"reasoning note"},{"functionCall":{"name":"lookup","args":{"query":"weather"}}},{"text":"reply tail"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`
	geminiThought, err := common.Marshal(map[string]any{"candidates": []any{map[string]any{"index": 0, "content": map[string]any{"role": "model", "parts": []any{map[string]any{"thought": true, "text": "reasoning note " + strings.Repeat("思考", 11000)}}}}}})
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
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"reasoning note"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call-output","name":"lookup","input":{}}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"query\":"}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"weather\"}"}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"reply "}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"tail"}}`,
				`{"type":"content_block_stop","index":2}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
				`{"type":"message_stop"}`,
			}},
		{name: "responses", path: "/v1/responses", channel: constant.ChannelTypeOpenAI, outputCallID: "call-output",
			request: `{"model":"gpt-4o-mini","max_output_tokens":32,"instructions":"system context","input":[{"role":"user","content":"current question"},{"type":"function_call","call_id":"call-input","name":"lookup","arguments":"{\"query\":\"weather\"}"},{"type":"function_call_output","call_id":"call-input","output":"sun"}]}`,
			reply:   responsesReply, events: []string{
				`{"type":"response.created","response":{"id":"resp-1","status":"in_progress"}}`,
				`{"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":0,"delta":"reasoning note"}`,
				`{"type":"response.reasoning_summary_text.done","output_index":0,"summary_index":0,"text":"reasoning note"}`,
				`{"type":"response.content_part.added","output_index":0,"content_index":0,"item_id":"rs-1","part":{"type":"reasoning_text","text":""}}`,
				`{"type":"response.content_part.done","output_index":0,"content_index":0,"item_id":"rs-1","part":{"type":"reasoning_text","text":"reasoning detail"}}`,
				`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc-1","call_id":"call-output","name":"lookup","arguments":""}}`,
				`{"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"query\":\"weather\"}"}`,
				`{"type":"response.output_text.delta","output_index":2,"content_index":0,"delta":"reply "}`,
				`{"type":"response.output_text.delta","output_index":2,"content_index":0,"delta":"tail"}`,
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
				assert.Contains(t, outcome.body, "reasoning note")
				if tc.name == "responses" && stream {
					assert.Contains(t, outcome.body, "reasoning detail")
				}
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
				assert.False(t, detail.Data.Truncated, "reasoning must not consume the retention budget")
				assert.Contains(t, detail.Data.Input, types.ConversationPart{Role: "system", Kind: "context", Text: "system context"})
				assert.Contains(t, detail.Data.Input, types.ConversationPart{Role: "user", Kind: "text", Text: "current question"})
				assert.Len(t, detail.Data.Input, 3, "retain the instructions, question and tool call")
				inputCalls, outputCalls, answers := 0, 0, 0
				for _, part := range detail.Data.Input {
					if part.Kind == "tool_call" {
						inputCalls++
						assert.Equal(t, "lookup", part.Name)
						assert.JSONEq(t, `{"query":"weather"}`, part.Text)
					}
				}
				assert.Equal(t, 2, len(detail.Data.Output), "retain the reply and tool call")
				for _, part := range detail.Data.Output {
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
				assert.Equal(t, 1, outputCalls)
				assert.Equal(t, 1, answers)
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
	preview := conversationAPIRequest(t, api, http.MethodPost, "/api/conversation-retention/audit-policy/preview", pat, "{}")
	require.Equal(t, http.StatusForbidden, preview.Code)
	assert.Contains(t, preview.Body.String(), "AUTH_SESSION_REQUIRED")
	for _, path := range []string{endpoint, "/api/conversation-retention/records", "/api/conversation-retention/privacy-hits", "/api/conversation-retention/sessions/" + strings.Repeat("a", 64) + "/privacy-hits"} {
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

func TestConversationListClientSpecificTitle(t *testing.T) {
	const question = "这个图片是啥？"
	const desktopContext = "# AGENTS.md instructions\n\n<INSTRUCTIONS>Workspace rules</INSTRUCTIONS><environment_context>Workspace</environment_context>"
	const titleIntro = "You are a helpful assistant. You will be presented with a user prompt, and your job is to provide a short title for a task that will be created from that prompt."
	const imageResult = "[From the result of view_image (tool call call_example):]"
	for _, tc := range []struct {
		name, tool, input, want string
		followedByImage         bool
	}{
		{"desktop question after context", "Codex Desktop", desktopContext + question, question, false},
		{"desktop workspace instructions", "Codex Desktop", strings.Replace(desktopContext, "instructions\n", "instructions for /workspace\n", 1) + question, question, false},
		{"desktop background prompt", "Codex Desktop", desktopContext + titleIntro + "\nGenerate a concise UI title.\n\nUser prompt:\n" + question, question, false},
		{"quoted instructions without a prompt envelope", "Codex Desktop", titleIntro, titleIntro[:160], false},
		{"incomplete background prompt", "Codex Desktop", desktopContext + titleIntro, "", false},
		{"ordinary question about prompts", "Codex Desktop", "解释下面的格式\n\nUser prompt:\n示例", "解释下面的格式 User prompt: 示例", false},
		{"other client with the same text", "Other Harness", desktopContext + question, "", false},
		{"desktop tool image", "Codex Desktop", imageResult, "", true},
		{"literal tool marker in a question", "Codex Desktop", imageResult, imageResult, false},
		{"other client with the same image", "Other Harness", imageResult, imageResult, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newRelayHarness(t)
			api, adminToken, _ := newConversationAdminAPI(t, h)
			record := model.ConversationRecord{UserID: h.userID, Tool: tc.tool, SessionID: "sample-session"}
			parts := []types.ConversationPart{{Role: "user", Kind: "text", Text: tc.input}}
			if tc.followedByImage {
				parts = append(parts, types.ConversationPart{Role: "user", Kind: "media", Text: `{"type":"image_url"}`})
			}
			require.NoError(t, model.CreateConversationRecord(&record, types.ConversationContent{Input: parts}))
			response := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records", adminToken, "")
			require.Equal(t, http.StatusOK, response.Code)
			var result struct {
				Data struct {
					Items []model.ConversationSummary `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.Len(t, result.Data.Items, 1)
			assert.Equal(t, tc.want, result.Data.Items[0].Title)
		})
	}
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

func TestConversationAuditDraftPreview(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, user := newConversationAdminAPI(t, h)
	const path = "/api/conversation-retention/audit-policy/preview"
	const draft = `{"policy":{"version":2,"detector":"regex","regex_source":"builtin","default_mode":"replace","categories":["email","phone"],"rules":[],"replacement":"[private]","final_check":"reject","allowlist":[{"type":"exact","value":"team@example.com"}],"exceptions":[{"scope":"account_group","value":"external","mode":"block"}]},"text":"team@example.com 13800000000","context":{}}`
	previous := operation_setting.GetConversationAuditPolicy()
	require.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodPost, path, user, draft).Code)
	preview := func(payload string) gjson.Result {
		t.Helper()
		res := conversationAPIRequest(t, api, http.MethodPost, path, admin, payload)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		return gjson.GetBytes(res.Body.Bytes(), "data")
	}
	result := preview(draft)
	assert.Equal(t, "team@example.com [private]", result.Get("output").String())
	assert.Equal(t, "replace", result.Get("disposition").String())
	matches := result.Get("matches").Array()
	require.Len(t, matches, 2)
	assert.Equal(t, "exact", matches[0].Get("allowlist_type").String())
	assert.Equal(t, "builtin", matches[1].Get("source").String())
	assert.EqualValues(t, 17, matches[1].Get("start").Int())
	blocked, err := sjson.Set(draft, "context.account_group", "external")
	require.NoError(t, err)
	result = preview(blocked)
	assert.Equal(t, "reject", result.Get("disposition").String())
	assert.Equal(t, "external", result.Get("matched_exceptions.0.value").String())
	assert.False(t, result.Get("output").Exists())
	exemptOnly, err := sjson.Set(blocked, "text", "team@example.com")
	require.NoError(t, err)
	result = preview(exemptOnly)
	assert.Equal(t, "pass", result.Get("disposition").String())
	assert.Equal(t, "team@example.com", result.Get("output").String())
	unsafeReplacement, err := sjson.Set(draft, "policy.replacement", "13800000000")
	require.NoError(t, err)
	result = preview(unsafeReplacement)
	assert.Equal(t, "reject", result.Get("disposition").String())
	assert.False(t, result.Get("output").Exists())
	t.Setenv("ASTRLINK_GUARD_HOME", t.TempDir())
	modelDraft, err := sjson.Set(draft, "policy.detector", "local_model")
	require.NoError(t, err)
	for _, mode := range []string{"audit", "block", "replace"} {
		scoped, err := sjson.Set(modelDraft, "policy.default_mode", mode)
		require.NoError(t, err)
		result = preview(scoped)
		assert.True(t, result.Get("inspection_failed").Bool(), mode)
		if mode == "audit" {
			assert.Equal(t, "pass", result.Get("disposition").String())
			assert.Equal(t, "team@example.com 13800000000", result.Get("output").String())
		} else {
			assert.Equal(t, "reject", result.Get("disposition").String())
			assert.False(t, result.Get("output").Exists())
		}
	}
	assert.Same(t, previous, operation_setting.GetConversationAuditPolicy())
	assert.Empty(t, h.upstream.captured())
	listed := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/records", admin, "")
	assert.EqualValues(t, 0, gjson.GetBytes(listed.Body.Bytes(), "data.total").Int())
}

func TestConversationAuditCustomRuleTypes(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	const path = "/api/conversation-retention/audit-policy/preview"
	const draft = `{"policy":{"version":2,"detector":"regex","regex_source":"custom","default_mode":"replace","categories":[],"rule_types":{"custom":true,"api_key":true,"custom:员工编号":true},"rules":[{"name":"正式","category":"custom:员工编号","pattern":"EMP-[0-9]+"},{"name":"外包","category":"custom:员工编号","pattern":"EXT-[0-9]+"}],"replacement":"[REDACTED]","final_check":"reject"},"text":"EMP-123 EXT-456","context":{}}`
	preview := func(payload string) gjson.Result {
		t.Helper()
		response := conversationAPIRequest(t, api, http.MethodPost, path, admin, payload)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		return gjson.GetBytes(response.Body.Bytes(), "data")
	}
	result := preview(draft)
	assert.Equal(t, "[REDACTED] [REDACTED]", result.Get("output").String())
	assert.Equal(t, []string{"custom:员工编号", "custom:员工编号"}, []string{result.Get("matches.0.category").String(), result.Get("matches.1.category").String()})
	disabled, err := sjson.Set(draft, "policy.rule_types.custom:员工编号", false)
	require.NoError(t, err)
	result = preview(disabled)
	assert.Equal(t, "EMP-123 EXT-456", result.Get("output").String())
	assert.Empty(t, result.Get("matches").Array())
}

func TestConversationCustomTypeStatisticsThroughRelay(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, user := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeGemini, "upstream-test-key"))
	h.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"OK"}]},"finishReason":"STOP"}]}`)
	}
	const statsPath = "/api/conversation-retention/rule-type-stats"
	const policyPath = "/api/conversation-retention/audit-policy"
	previous := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous) })
	const policy = `{"version":2,"detector":"regex","regex_source":"custom","default_mode":"audit","categories":[],"replacement":"[REDACTED]","final_check":"reject","rule_types":{"custom:员工编号":true,"custom:项目":true},"rules":[{"name":"正式","category":"custom:员工编号","pattern":"EMP-[0-9]+"},{"name":"外包","category":"custom:员工编号","pattern":"EXT-[0-9]+"},{"name":"员工通用","category":"custom:员工编号","pattern":"EMP-[0-9]+"}]}`
	save := func(p string) {
		t.Helper()
		r := conversationAPIRequest(t, api, http.MethodPut, policyPath, admin, p)
		require.Equal(t, http.StatusOK, r.Code, r.Body.String())
	}
	save(policy)
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, statsPath, user, "").Code)
	read := func() gjson.Result {
		t.Helper()
		r := conversationAPIRequest(t, api, http.MethodGet, statsPath+"?category="+url.QueryEscape("custom:员工编号"), admin, "")
		require.Equal(t, http.StatusOK, r.Code, r.Body.String())
		return gjson.GetBytes(r.Body.Bytes(), "data")
	}
	assert.Zero(t, read().Get("total").Int())
	post := h.post(t, "/v1/chat/completions", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"EMP-123 EXT-456 EMP-123"}]}`, relayTestModel))
	require.Equal(t, http.StatusOK, post.status, post.body)
	latestConversationAuditDetail(t, api, admin)
	changed, err := sjson.Set(policy, "rules.0.category", "custom:项目")
	require.NoError(t, err)
	changed, err = sjson.Set(changed, "rule_types.custom:员工编号", false)
	require.NoError(t, err)
	save(changed)
	result := read()
	employee := result.Get(`types.#(category=="custom:员工编号")`)
	assert.EqualValues(t, 1, employee.Get("request_count").Int())
	assert.EqualValues(t, 3, employee.Get("hit_count").Int())
	assert.EqualValues(t, 3, employee.Get("rule_count").Int())
	assert.EqualValues(t, 2, result.Get(`rules.#(name=="正式").hit_count`).Int())
	assert.EqualValues(t, 1, result.Get(`rules.#(name=="员工通用").request_count`).Int())
	assert.EqualValues(t, 1, result.Get("total").Int())
	assert.EqualValues(t, 3, result.Get("requests.0.hit_count").Int())
	assert.NotEmpty(t, result.Get("requests.0.request_id").String())
	assert.Zero(t, result.Get(`types.#(category=="custom:项目").request_count`).Int())
	assert.NotContains(t, result.Raw, "EMP-123")

	block, err := sjson.Set(policy, "default_mode", "block")
	require.NoError(t, err)
	save(block)
	contentType, body := multipartRequest(t, map[string]string{"model": relayTestModel, "prompt": "draw a card"},
		formFile{field: "image", filename: "card.png", contentType: "image/png", content: []byte("test-image")},
		formFile{field: "attachment", filename: "first.txt", contentType: "text/plain", content: []byte("EMP-123")},
		formFile{field: "attachment", filename: "second.txt", contentType: "text/plain", content: []byte("EMP-123")})
	edited := h.send(t, "/v1/images/edits", contentType, body)
	require.GreaterOrEqual(t, edited.status, http.StatusBadRequest, edited.body)
	updated := read()
	assert.EqualValues(t, 2, updated.Get("total").Int())
	assert.EqualValues(t, 5, updated.Get(`types.#(category=="custom:员工编号").hit_count`).Int())
	cleared, err := sjson.Set(policy, "rules", []operation_setting.ConversationAuditRule{})
	require.NoError(t, err)
	cleared, err = sjson.Set(cleared, "rule_types", map[string]bool{})
	require.NoError(t, err)
	save(cleared)
	history := read()
	assert.EqualValues(t, 5, history.Get(`types.#(category=="custom:员工编号").hit_count`).Int())
	assert.EqualValues(t, 2, history.Get("total").Int())
	assert.False(t, history.Get(`types.#(category=="custom:项目")`).Exists())
}

func TestLegacyProfileHitsInStatistics(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	prior := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(prior) })
	const legacy = `{"version":1,"default_mode":"audit","rules":[],"profiles":[{"id":"office","name":"Office","enabled":true,"global":true,"config":{"categories":[],"rules":[{"id":"Employee number","pattern":"EMP-[0-9]+","replacement":"[STAFF]"}],"finalCheck":"off"}}]}`
	for i, tc := range []struct {
		mode           string
		siteRules      []operation_setting.ConversationAuditRule
		profilePattern string
		input          string
		totalHits      int
		employeeHits   int
	}{
		{"audit", []operation_setting.ConversationAuditRule{}, "EMP-[0-9]+", "EMP-123 EMP-456 qa@example.org", 2, 2},
		{"audit", []operation_setting.ConversationAuditRule{{Name: "Employee number", Pattern: "EMP-[0-9]+", Category: "custom"}}, "EMP-[0-9]+", "EMP-123 EMP-456", 4, 4},
		{"audit", []operation_setting.ConversationAuditRule{{Name: "Project", Pattern: "PRJ-[0-9]+", Category: "custom"}}, "EMP-[0-9]+", "EMP-123 EMP-456 PRJ-7", 7, 6},
		{"audit", []operation_setting.ConversationAuditRule{{Name: "Site number", Pattern: "(?<=site )EMP-[0-9]+", Category: "custom"}}, "(?<=office )EMP-[0-9]+", "site EMP-123 office EMP-123", 9, 7},
		{"replace", []operation_setting.ConversationAuditRule{{Name: "Site number", Pattern: "(?<=site )EMP-[0-9]+", Category: "custom"}}, "(?<=office )EMP-[0-9]+", "site EMP-123 office EMP-123", 11, 8},
	} {
		policy, err := sjson.Set(legacy, "rules", tc.siteRules)
		require.NoError(t, err)
		policy, err = sjson.Set(policy, "default_mode", tc.mode)
		require.NoError(t, err)
		policy, err = sjson.Set(policy, "profiles.0.config.rules.0.pattern", tc.profilePattern)
		require.NoError(t, err)
		require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: policy}))
		result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", tc.input, 1))
		require.Equal(t, http.StatusOK, result.status, result.body)
		evidence := latestConversationAuditDetail(t, api, admin).Get("audit.findings")
		require.True(t, evidence.Get(`#(rule=="Employee number")`).Exists())
		for _, source := range []string{"all", "custom"} {
			reply := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source="+source+"&period=all&category=custom", admin, "")
			require.Equal(t, http.StatusOK, reply.Code)
			stats := gjson.GetBytes(reply.Body.Bytes(), "data")
			require.EqualValues(t, i+1, stats.Get("total").Int(), source)
			assert.EqualValues(t, tc.totalHits, stats.Get(`types.#(category=="custom").hit_count`).Int())
			assert.EqualValues(t, tc.employeeHits, stats.Get(`rules.#(name=="Employee number").hit_count`).Int())
		}
	}
	t.Run("two old profiles replace different copies of the same value", func(t *testing.T) {
		const two = `{"version":1,"default_mode":"audit","profiles":[{"id":"site","name":"Site","enabled":true,"global":true,"config":{"categories":[],"rules":[{"id":"Site number","pattern":"(?<=site )EMP-[0-9]+"}],"finalCheck":"off"}},{"id":"office","name":"Office","enabled":true,"global":true,"config":{"categories":[],"rules":[{"id":"Office number","pattern":"(?<=office )EMP-[0-9]+"}],"finalCheck":"off"}}]}`
		require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: two}))
		result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "site EMP-123 office EMP-123", 1))
		require.Equal(t, http.StatusOK, result.status)
		evidence := latestConversationAuditDetail(t, api, admin).Get("audit.findings")
		require.True(t, evidence.Get(`#(rule=="Site number")`).Exists())
		require.True(t, evidence.Get(`#(rule=="Office number")`).Exists())
		reply := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=all&period=all&category=custom", admin, "")
		require.Equal(t, http.StatusOK, reply.Code)
		assert.EqualValues(t, 2, gjson.GetBytes(reply.Body.Bytes(), "data.requests.0.hit_count").Int())
	})
	t.Run("earlier email replacements preserve the locations of employee numbers", func(t *testing.T) {
		const policy = `{"version":1,"default_mode":"audit","rules":[{"name":"Site number","pattern":"(?<=site )EMP-[0-9]+","category":"custom"}],"profiles":[{"id":"office","name":"Office","enabled":true,"global":true,"config":{"categories":["email"],"rules":[{"id":"Office number","pattern":"(?<=office )EMP-[0-9]+"}],"finalCheck":"off"}}]}`
		msg := "first@example.org site EMP-123 office EMP-123 last@example.org"
		separate := strings.Replace(policy, `"profiles":[`, `"profiles":[{"id":"mail","name":"Mail","enabled":true,"global":true,"config":{"categories":["email"],"finalCheck":"off"}},`, 1)
		for _, tc := range []struct{ policy, body string }{
			{policy, strings.Replace(relayTestBody, "hello there", msg, 1)},
			{separate, strings.Replace(relayTestBody, "hello there", msg, 1)},
			{separate, fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"site EMP-123 office EMP-123"},{"role":"user","content":"qa@example.org"}]}`, relayTestModel)},
		} {
			require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: tc.policy}))
			result := h.post(t, "/v1/chat/completions", tc.body)
			require.Equal(t, http.StatusOK, result.status)
			latestConversationAuditDetail(t, api, admin)
			reply := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=all&period=all&category=custom", admin, "")
			require.Equal(t, http.StatusOK, reply.Code)
			assert.EqualValues(t, 2, gjson.GetBytes(reply.Body.Bytes(), "data.requests.0.hit_count").Int())
		}
	})
}

func TestLegacyProfileCountsMatchesIntroducedBeforeSending(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	channel := h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key")
	override := `{"messages":[{"role":"user","content":"Review EMP-123 and EMP-456"}]}`
	channel.ParamOverride = &override
	h.install(t, channel)
	prior := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(prior) })
	const policy = `{"version":1,"default_mode":"audit","rules":[],"profiles":[{"id":"office","name":"Office","enabled":true,"global":true,"config":{"categories":[],"rules":[{"id":"Employee number","pattern":"EMP-[0-9]+"}],"finalCheck":"reject"}}]}`
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: policy}))
	result := h.post(t, "/v1/chat/completions", relayTestBody)
	require.GreaterOrEqual(t, result.status, http.StatusBadRequest)
	require.Empty(t, h.upstream.captured())
	require.True(t, latestConversationAuditDetail(t, api, admin).Get(`audit.findings.#(path=="egress")`).Exists())
	reply := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=all&period=all&category=custom", admin, "")
	require.Equal(t, http.StatusOK, reply.Code)
	stats := gjson.GetBytes(reply.Body.Bytes(), "data")
	assert.EqualValues(t, 1, stats.Get("total").Int())
	assert.EqualValues(t, 2, stats.Get("requests.0.hit_count").Int())
	assert.EqualValues(t, 2, stats.Get(`rules.#(name=="Employee number").hit_count`).Int())
}

func TestLegacyProfileStatisticsAfterInsertingSystemPrompt(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	channel := h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key")
	channel.SetSetting(dto.ChannelSettings{SystemPrompt: "Use short sentences."})
	h.install(t, channel)
	prior := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(prior) })
	const policy = `{"version":1,"default_mode":"audit","profiles":[{"id":"office","name":"Office","enabled":true,"global":true,"config":{"categories":[],"rules":[{"id":"Employee number","pattern":"EMP-[0-9]+"}],"finalCheck":"off"}}]}`
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: policy}))
	result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "Mail qa@example.org", 1))
	require.Equal(t, http.StatusOK, result.status)
	sent := h.upstream.captured()
	require.Len(t, sent, 1)
	require.Equal(t, "Mail qa@example.org", gjson.Get(sent[0].Body, "messages.1.content").String())
	latestConversationAuditDetail(t, api, admin)
	reply := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=all&period=all&category=email", admin, "")
	require.Equal(t, http.StatusOK, reply.Code)
	assert.EqualValues(t, 1, gjson.GetBytes(reply.Body.Bytes(), "data.requests.0.hit_count").Int())

	channelOnly, err := sjson.Set(policy, "profiles.0.global", false)
	require.NoError(t, err)
	channelOnly, err = sjson.Set(channelOnly, "profiles.0.channels", []int{channel.Id})
	require.NoError(t, err)
	channelOnly, err = sjson.Set(channelOnly, "profiles.0.config.categories", []string{"email"})
	require.NoError(t, err)
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: channelOnly}))
	h.upstream.reset()
	result = h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "Mail qa@example.org", 1))
	require.Equal(t, http.StatusOK, result.status)
	sent = h.upstream.captured()
	require.Len(t, sent, 1)
	require.Equal(t, "Mail [REDACTED]", gjson.Get(sent[0].Body, "messages.1.content").String())
	latestConversationAuditDetail(t, api, admin)
	reply = conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=all&period=all&category=email", admin, "")
	require.Equal(t, http.StatusOK, reply.Code)
	assert.EqualValues(t, 1, gjson.GetBytes(reply.Body.Bytes(), "data.requests.0.hit_count").Int())

	channelOnly, err = sjson.Set(channelOnly, "rules", []operation_setting.ConversationAuditRule{{Name: "Site number", Pattern: "(?<=site )EMP-[0-9]+", Category: "custom"}})
	require.NoError(t, err)
	channelOnly, err = sjson.Set(channelOnly, "profiles.0.config.rules.0.pattern", "(?<=office )EMP-[0-9]+")
	require.NoError(t, err)
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationAuditPolicyOption: channelOnly}))
	result = h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "site EMP-123 office EMP-123", 1))
	require.Equal(t, http.StatusOK, result.status)
	latestConversationAuditDetail(t, api, admin)
	reply = conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=all&period=all&category=custom", admin, "")
	require.Equal(t, http.StatusOK, reply.Code)
	assert.EqualValues(t, 2, gjson.GetBytes(reply.Body.Bytes(), "data.requests.0.hit_count").Int())
}

func TestConversationHitStatisticsThroughRelay(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, user := newConversationAdminAPI(t, h)
	h.install(t, h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key"))
	previous := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous) })
	const stats = "/api/conversation-retention/rule-type-stats?source=builtin&period=all&category=email"
	policy := `{"version":2,"detector":"regex","regex_source":"builtin","default_mode":"audit","categories":["email"],"replacement":"[PRIVATE]","final_check":"reject","allowlist":[{"type":"exact","value":"public@example.org"}]}`
	saved := conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/audit-policy", admin, policy)
	require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
	result := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "Contact demo@example.org or demo@example.org, copy public@example.org", 1))
	require.Equal(t, http.StatusOK, result.status, result.body)
	record := latestConversationAuditDetail(t, api, admin)
	reply := conversationAPIRequest(t, api, http.MethodGet, stats, admin, "")
	require.Equal(t, http.StatusOK, reply.Code, reply.Body.String())
	data := gjson.GetBytes(reply.Body.Bytes(), "data")
	require.EqualValues(t, 1, data.Get("total").Int(), data.Raw)
	assert.EqualValues(t, 2, data.Get("requests.0.hit_count").Int())
	assert.Equal(t, record.Get("id").Int(), data.Get("requests.0.record_id").Int())
	assert.Contains(t, data.Get("requests.0.title").String(), "Contact")
	assert.NotContains(t, data.Raw, "demo@example.org")
	assert.Equal(t, "observed", data.Get("requests.0.action").String())
	assert.Equal(t, http.StatusForbidden, conversationAPIRequest(t, api, http.MethodGet, stats, user, "").Code)
	custom := conversationAPIRequest(t, api, http.MethodGet, strings.Replace(stats, "source=builtin", "source=custom", 1), admin, "")
	assert.Zero(t, gjson.GetBytes(custom.Body.Bytes(), "data.total").Int())
	legacy, err := operation_setting.ParseConversationAuditPolicy(`{"version":1,"default_mode":"audit","groups":{},"rules":[{"name":"Staff","category":"custom","pattern":"EMP-[0-9]+"}]}`)
	require.NoError(t, err)
	operation_setting.SetConversationAuditPolicy(legacy)
	result = h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "Ask legacy@example.org about EMP-314", 1))
	require.Equal(t, http.StatusOK, result.status, result.body)
	latestConversationAuditDetail(t, api, admin)
	for _, tc := range []struct {
		source, category string
		total            int64
	}{{"builtin", "email", 2}, {"custom", "custom", 1}} {
		reply = conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?period=all&source="+tc.source+"&category="+tc.category, admin, "")
		require.Equal(t, tc.total, gjson.GetBytes(reply.Body.Bytes(), "data.total").Int(), tc.source)
	}
	all := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=all&period=all", admin, "")
	require.Equal(t, http.StatusOK, all.Code, all.Body.String())
	overview := gjson.GetBytes(all.Body.Bytes(), "data")
	assert.EqualValues(t, 2, overview.Get("request_count").Int(), "the second request matches both sources")
	assert.EqualValues(t, 2, overview.Get(`types.#(category=="email").request_count`).Int())
	assert.EqualValues(t, 1, overview.Get(`types.#(category=="custom").request_count`).Int())
}

func TestConversationReintroducedMatchThroughRelay(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	channel := h.newChannel(constant.ChannelTypeOpenAI, "upstream-test-key")
	override := `{"messages":[{"role":"user","content":"Contact [MASK]"},{"role":"user","content":"Notify again at qa@example.org"}]}`
	priority := int64(10)
	channel.Priority = &priority
	channel.ParamOverride = &override
	h.install(t, channel)
	backup := h.newChannel(constant.ChannelTypeOpenAI, "backup-test-key")
	second := `{"messages":[{"role":"user","content":"Contact [MASK]"},{"role":"user","content":"No address here"},{"role":"user","content":"Notify again at qa@example.org"}]}`
	backup.ParamOverride = &second
	require.NoError(t, backup.Insert())
	model.InitChannelCache()
	retries := common.RetryTimes
	common.RetryTimes = 1
	t.Cleanup(func() { common.RetryTimes = retries })
	h.upstream.respond = func(w http.ResponseWriter, attempt int, req capturedRequest) {
		if attempt == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":{"message":"unavailable","type":"upstream_error"}}`)
			return
		}
		writeChat(w, req)
	}
	previous := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous) })
	saved := conversationAPIRequest(t, api, http.MethodPut, "/api/conversation-retention/audit-policy", admin, `{"version":2,"detector":"regex","regex_source":"builtin","default_mode":"replace","categories":["email"],"replacement":"[MASK]","final_check":"reject"}`)
	require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
	res := h.post(t, "/v1/chat/completions", strings.Replace(relayTestBody, "hello there", "Contact qa@example.org", 1))
	require.Equal(t, http.StatusOK, res.status, res.body)
	latestConversationAuditDetail(t, api, admin)
	q := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=builtin&period=all&category=email", admin, "")
	require.Len(t, h.upstream.captured(), 2)
	assert.EqualValues(t, 3, gjson.GetBytes(q.Body.Bytes(), "data.requests.0.hit_count").Int())
	assert.Empty(t, gjson.GetBytes(q.Body.Bytes(), "data.requests.0.title").String(), "some matches cannot be located in the retained input")
	q = conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats?source=builtin&start_timestamp=0&end_timestamp=0&category=email", admin, "")
	require.Equal(t, http.StatusOK, q.Code)
	assert.Zero(t, gjson.GetBytes(q.Body.Bytes(), "data.total").Int())
}

func TestConversationRuleTypesCanBeEmpty(t *testing.T) {
	h := newRelayHarness(t)
	api, admin, _ := newConversationAdminAPI(t, h)
	previous := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous) })
	const path = "/api/conversation-retention/audit-policy"
	const empty = `{"version":2,"detector":"regex","regex_source":"custom","default_mode":"replace","categories":[],"replacement":"[MASK]","final_check":"reject","rules":[]}`
	put := func(body string) gjson.Result {
		t.Helper()
		res := conversationAPIRequest(t, api, http.MethodPut, path, admin, body)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		return gjson.GetBytes(res.Body.Bytes(), "data")
	}
	put(empty)
	stats := conversationAPIRequest(t, api, http.MethodGet, "/api/conversation-retention/rule-type-stats", admin, "")
	require.Equal(t, http.StatusOK, stats.Code, stats.Body.String())
	assert.Empty(t, gjson.GetBytes(stats.Body.Bytes(), "data.types").Array())
	legacy, err := sjson.Set(empty, "rules", []operation_setting.ConversationAuditRule{{Name: "Token", Category: "api_key", Pattern: "SVC-[0-9]+"}})
	require.NoError(t, err)
	assert.True(t, put(legacy).Get("rule_types.api_key").Bool())
	stored, err := sjson.Set(legacy, "rule_types", map[string]bool{"api_key": false, "custom": true, "custom:Project": true})
	require.NoError(t, err)
	got := put(stored)
	assert.JSONEq(t, `{"api_key":false,"custom:Project":true}`, got.Get("rule_types").Raw)
	got = put(legacy)
	assert.JSONEq(t, `{"api_key":false,"custom:Project":true}`, got.Get("rule_types").Raw)
	cleared, err := sjson.Set(empty, "rule_types", map[string]bool{})
	require.NoError(t, err)
	got = put(cleared)
	assert.Empty(t, got.Get("rules").Array())
	assert.JSONEq(t, "{}", got.Get("rule_types").Raw)
	res := conversationAPIRequest(t, api, http.MethodGet, path, admin, "")
	assert.JSONEq(t, "{}", gjson.GetBytes(res.Body.Bytes(), "data.rule_types").Raw)
	dangling, err := sjson.Set(legacy, "rule_types", map[string]bool{})
	require.NoError(t, err)
	res = conversationAPIRequest(t, api, http.MethodPut, path, admin, dangling)
	assert.Equal(t, http.StatusBadRequest, res.Code)
}
