package requestplugin

import (
	"bytes"
	"context"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/conversationprivacy"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/tidwall/gjson"
)

type AuditPreviewContext struct {
	AccountGroup string `json:"account_group"`
	RoutingGroup string `json:"routing_group"`
	Model        string `json:"model"`
	ChannelID    int    `json:"channel_id"`
}

type AuditPreview struct {
	InspectionFailed  bool                                           `json:"inspection_failed,omitempty"`
	MatchedExceptions []operation_setting.ConversationAuditException `json:"matched_exceptions,omitempty"`
	Mode              string                                         `json:"mode"`
	Disposition       string                                         `json:"disposition"`
	Output            *string                                        `json:"output,omitempty"`
	Matches           []conversationprivacy.PreviewMatch             `json:"matches"`
}

// PreviewConversationAudit runs the user's sample through the same ingress check
// and replacement recheck as a text-only Chat Completions request.
func PreviewConversationAudit(ctx context.Context, policy *operation_setting.ConversationAuditPolicy, scope AuditPreviewContext, text string) (*AuditPreview, error) {
	mode, matched := policy.Resolve(scope.AccountGroup, scope.RoutingGroup, scope.Model, scope.ChannelID)
	result := &AuditPreview{MatchedExceptions: matched, Mode: mode, Disposition: "pass", Output: &text, Matches: []conversationprivacy.PreviewMatch{}}
	const format = relaytypes.RelayFormatOpenAI
	inspection := newConversationInspection(policy, scope.AccountGroup, scope.RoutingGroup, scope.Model, scope.ChannelID, format, "/v1/chat/completions")
	if inspection == nil || mode == "off" {
		return result, nil
	}
	body, err := common.Marshal(map[string]any{"messages": []map[string]string{{"role": "user", "content": text}}})
	if err != nil {
		return nil, err
	}
	inspection.counter = nil
	inspection.options.Preview = &result.Matches
	patched, _, err := inspection.scanBody(ctx, body, nil, nil, false, nil)
	inspection.options.Preview = nil
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		result.InspectionFailed = true
		if mode != "audit" {
			result.Disposition, result.Output = "reject", nil
		}
		return result, nil
	}
	if !inspection.HasFindings() {
		return result, nil
	}
	switch mode {
	case "audit":
		result.Disposition = "audit"
	case "block":
		result.Disposition, result.Output = "reject", nil
	case "replace":
		inspection.replacedInput = !bytes.Equal(body, patched)
		if inspection.checkBeforeSend() {
			attempt := types.ConversationAuditAttempt{}
			var outcome Outcome
			patched, outcome = inspection.checkFinal(ctx, format, patched, nil, true, nil, &attempt)
			if outcome.Failed != nil {
				result.InspectionFailed = true
				result.Disposition, result.Output = "reject", nil
				return result, nil
			}
			if outcome.Rejected != nil {
				result.Disposition, result.Output = "reject", nil
				return result, nil
			}
		}
		output := gjson.GetBytes(patched, "messages.0.content").String()
		result.Output = &output
		if output != text {
			result.Disposition = "replace"
		}
	}
	return result, nil
}
