package conversationprivacy

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/netip"
	"strings"

	"github.com/MoeForge/moejs"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/types"
	"github.com/tidwall/sjson"
)

//go:embed privacy.js
var source string

// Processor is the gateway-owned text processor used by conversation audit.
// Its code and configuration are independent of the plugin catalog.
var Processor = mustCompile()

func mustCompile() *jsplugin.LoadedPlugin {
	processor, err := jsplugin.CompileTextProcessor(source, "Conversation privacy")
	if err != nil {
		panic(err)
	}
	return processor
}

func ValidateConfig(config json.RawMessage) (json.RawMessage, error) {
	return Processor.ValidateConfig(config)
}

// IPv6 candidates come from message text. Validate their address syntax with
// the standard parser, including compressed addresses and embedded IPv4 tails.
func isServerIPv6(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	if len(args) != 1 {
		return moejs.Bool(false), nil
	}
	addr, err := netip.ParseAddr(args[0].String())
	return moejs.Bool(err == nil && addr.Is6() && !addr.Unmap().IsLoopback() && !addr.Unmap().IsUnspecified()), nil
}

type Options struct {
	Categories  []string `json:"categories"`
	Replacement string   `json:"replacement"`
}

func InspectReply(ctx context.Context, options *Options, rules []map[string]string, stream bool, outputs []jsplugin.ReplyOutput) (jsplugin.ReplyResult, error) {
	return Processor.CallTextInspectionReply(ctx, stream, outputs, options, rules, moejs.NativeFunc(isServerIPv6))
}

// InspectConversation returns matches in the original chat message fields and
// applies individual string replacements without re-encoding other JSON values.
func InspectConversation(ctx context.Context, body []byte, rules []map[string]string, audit *types.ConversationAudit, checkMaskedText bool, retainedInputLengths map[string]int) ([]byte, error) {
	return Inspect(ctx, body, rules, audit, checkMaskedText, retainedInputLengths, nil)
}

func Inspect(ctx context.Context, body []byte, rules []map[string]string, audit *types.ConversationAudit, checkMaskedText bool, retainedInputLengths map[string]int, options *Options) ([]byte, error) {
	var result struct {
		Findings          []types.ConversationAuditFinding        `json:"findings"`
		MatchedCategories []string                                `json:"matchedCategories"`
		Omitted           int                                     `json:"omitted"`
		InputRanges       map[string]types.ConversationPartRanges `json:"inputRanges"`
		Changes           []struct {
			Path string `json:"path"`
			Text string `json:"text"`
		} `json:"changes"`
	}
	err := Processor.Engine.CallInto(ctx, &result, "inspectConversation", jsplugin.RawJSON(body), rules, audit.Mode == "replace", checkMaskedText, moejs.NativeFunc(isServerIPv6), retainedInputLengths, options)
	if err != nil {
		return nil, err
	}
	audit.Findings, audit.OmittedFindings = result.Findings, result.Omitted
	audit.MatchedCategories = result.MatchedCategories
	if len(result.InputRanges) > 0 {
		audit.InputRanges = result.InputRanges
	}
	for _, change := range result.Changes {
		// collectContent emits only fixed member names and array indices.
		path := strings.ReplaceAll(strings.TrimPrefix(change.Path, "/"), "/", ".")
		body, err = sjson.SetBytes(body, path, change.Text)
		if err != nil {
			return nil, err
		}
	}
	return body, nil
}
