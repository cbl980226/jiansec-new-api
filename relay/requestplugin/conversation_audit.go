package requestplugin

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/plugins"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type conversationInspection struct {
	*types.ConversationAudit
	rules         []map[string]string
	replacedInput bool
}

// ConversationAudit returns the completed observations to the transcript writer.
func ConversationAudit(c *gin.Context) *types.ConversationAudit {
	if inspection, ok := common.GetContextKeyType[*conversationInspection](c, constant.ContextKeyConversationAudit); ok {
		return inspection.ConversationAudit
	}
	return nil
}

// TrackConversationAttempt associates actual HTTP sends with their selected
// channel. An adaptor using its own transport leaves an unobserved attempt.
func TrackConversationAttempt(c *gin.Context, channelID int) func() {
	audit := ConversationAudit(c)
	if audit == nil {
		return nil
	}
	first := len(audit.Attempts)
	return func() {
		if len(audit.Attempts) == first {
			audit.Attempts = append(audit.Attempts, types.ConversationAuditAttempt{Outcome: "unknown", ContentStatus: "unchecked"})
		}
		for i := first; i < len(audit.Attempts); i++ {
			audit.Attempts[i].ChannelID = channelID
		}
	}
}

func markConversationFindings(findings []types.ConversationAuditFinding, action string) {
	for i := range findings {
		findings[i].Action = action
	}
}

// inspectConversation runs once before ordinary ingress plugins. The retention
// middleware has already captured the original body; all parsing, retries and
// upstream conversions subsequently consume the policy-adjusted body.
func inspectConversation(c *gin.Context) *relaytypes.NewAPIError {
	group := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	policy := operation_setting.GetConversationAuditPolicy()
	mode := policy.ModeFor(group)
	if mode == "off" {
		return nil
	}
	audit := &types.ConversationAudit{
		Mode: mode, Group: group,
		Findings: []types.ConversationAuditFinding{}, Attempts: []types.ConversationAuditAttempt{},
	}
	rules := make([]map[string]string, 0, len(policy.Rules))
	for _, rule := range policy.Rules {
		rules = append(rules, map[string]string{"id": rule.Name, "pattern": rule.Pattern, "category": rule.Category})
	}
	inspection := &conversationInspection{ConversationAudit: audit, rules: rules}
	common.SetContextKey(c, constant.ContextKeyConversationAudit, inspection)
	storage, err := common.GetBodyStorage(c)
	var body, patched []byte
	if err == nil {
		body, err = storage.Bytes()
	}
	if err == nil {
		lengths, _ := common.GetContextKeyType[map[string]int](c, constant.ContextKeyConversationInputLengths)
		patched, err = plugins.InspectConversation(c.Request.Context(), body, rules, audit, false, lengths)
	}
	if err != nil {
		audit.InspectionFailed = true
		if mode == "audit" {
			return nil
		}
		audit.Attempts = append(audit.Attempts, types.ConversationAuditAttempt{Outcome: "not_sent"})
		if errors.Is(err, common.ErrRequestBodyTooLarge) {
			return storeBodyError(err)
		}
		return settle(c, Outcome{Failed: &Failure{Class: "inspection_failed"}})
	}
	if mode == "block" && len(audit.Findings) > 0 {
		markConversationFindings(audit.Findings, "blocked")
		audit.Attempts = append(audit.Attempts, types.ConversationAuditAttempt{Outcome: "blocked"})
		return settle(c, Outcome{Rejected: &Rejection{Code: "sensitive_content"}})
	}
	if mode == "replace" && !bytes.Equal(body, patched) {
		if err = replaceStoredBody(c, patched); err != nil {
			audit.Attempts = append(audit.Attempts, types.ConversationAuditAttempt{Outcome: "not_sent"})
			return storeBodyError(err)
		}
		inspection.replacedInput = true
		markConversationFindings(audit.Findings, "replaced")
	}
	return nil
}

// InspectUpstreamConversation checks the actual serialized Chat messages, after
// existing request processing and channel overrides. Only the standard sender
// supplies a writable body before signing; a signed request is read-only.
func InspectUpstreamConversation(c *gin.Context, req *http.Request, format relaytypes.RelayFormat, writable bool) (*types.ConversationAuditAttempt, *relaytypes.NewAPIError) {
	inspection, ok := common.GetContextKeyType[*conversationInspection](c, constant.ContextKeyConversationAudit)
	if !ok {
		return nil, nil
	}
	inspection.Attempts = append(inspection.Attempts, types.ConversationAuditAttempt{
		Destination: req.URL.Hostname(), Outcome: "not_sent", ContentStatus: "unchecked",
	})
	attempt := &inspection.Attempts[len(inspection.Attempts)-1]
	if format != relaytypes.RelayFormatOpenAI || req.GetBody == nil || !strings.Contains(strings.ToLower(req.Header.Get("Content-Type")), "json") {
		return attempt, nil
	}
	reader, err := req.GetBody()
	var raw []byte
	if err == nil {
		raw, err = io.ReadAll(reader)
		_ = reader.Close()
	}
	if err == nil {
		// Custom provider adaptors can preserve the input format in relay
		// metadata while constructing a vendor-specific body and endpoint.
		body := gjson.ParseBytes(raw)
		if !body.Get("messages").IsArray() || body.Get("system").Exists() || body.Get("anthropic_version").Exists() || strings.HasSuffix(req.URL.Path, "/v1/messages") {
			return attempt, nil
		}
	}
	final := types.ConversationAudit{Mode: inspection.Mode}
	var patched []byte
	if err == nil {
		patched, err = plugins.InspectConversation(c.Request.Context(), raw, inspection.rules, &final, inspection.replacedInput, nil)
	}
	attempt.Findings, attempt.OmittedFindings = final.Findings, final.OmittedFindings
	attempt.MatchedCategories = final.MatchedCategories
	if err != nil {
		if inspection.Mode == "audit" {
			return attempt, nil
		}
		return attempt, settle(c, Outcome{Failed: &Failure{Class: "inspection_failed"}})
	}
	if len(final.Findings) == 0 {
		attempt.ContentStatus = "clear"
		return attempt, nil
	}
	attempt.ContentStatus = "matched"
	if inspection.Mode == "audit" {
		return attempt, nil
	}
	if inspection.Mode == "replace" && writable {
		// A configured pattern can also match the replacement marker. Verify
		// those exact bytes before recording that the final text is clear.
		check := types.ConversationAudit{Mode: "audit"}
		if _, err := plugins.InspectConversation(c.Request.Context(), patched, inspection.rules, &check, true, nil); err != nil {
			return attempt, settle(c, Outcome{Failed: &Failure{Class: "inspection_failed"}})
		}
		if len(check.Findings) == 0 {
			_ = req.Body.Close()
			req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(patched)), nil }
			req.Body, _ = req.GetBody()
			req.ContentLength = int64(len(patched))
			markConversationFindings(attempt.Findings, "replaced")
			attempt.ContentStatus = "clear"
			return attempt, nil
		}
	}
	attempt.Outcome = "blocked"
	markConversationFindings(attempt.Findings, "blocked")
	return attempt, settle(c, Outcome{Rejected: &Rejection{Code: "sensitive_content"}})
}
