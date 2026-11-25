package requestplugin

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/conversationprivacy"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/requestpatch"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// These in-memory identities are never read from request-plugin settings.
const privacyProcessor = "$conversation-privacy"
const privacyProfilePrefix = "$privacy/"

func (p *Plan) channelBindings(channel int, ordinary []string) []string {
	if p == nil || len(p.privacyChannels[channel]) == 0 {
		return ordinary
	}
	return orderedPrivacyIDs(ordinary, p.privacyChannels[channel], p.channelAnchors[channel])
}

// Migrated profiles keep their position relative to ordinary processors.
// New profiles run first, so subsequent processing sees the redacted text.
func orderedPrivacyIDs(ordinary, profiles []string, anchors map[string]string) []string {
	before := make(map[string][]string)
	ordered := make([]string, 0, len(ordinary)+len(profiles))
	for _, id := range profiles {
		anchor := anchors[id]
		if anchor == "$end" || slices.Contains(ordinary, anchor) {
			before[anchor] = append(before[anchor], id)
		} else {
			ordered = append(ordered, id)
		}
	}
	for _, id := range ordinary {
		ordered = append(ordered, before[id]...)
		ordered = append(ordered, id)
	}
	return append(ordered, before["$end"]...)
}

// observePrivacy adds bounded evidence without retaining the request or reply.
func observePrivacy(audit **types.ConversationAudit, protocol, group, path, action string, findings []relaycommon.RequestPluginFinding) {
	if len(findings) == 0 {
		return
	}
	if *audit == nil {
		*audit = &types.ConversationAudit{Mode: "replace", Protocol: protocol, Group: group, Attempts: []types.ConversationAuditAttempt{}}
	}
	for _, f := range findings {
		if !slices.Contains((*audit).MatchedCategories, f.Category) {
			(*audit).MatchedCategories = append((*audit).MatchedCategories, f.Category)
		}
		if i := slices.IndexFunc((*audit).Findings, func(prior types.ConversationAuditFinding) bool {
			return prior.Category == f.Category && prior.Rule == f.Rule && prior.Action == action && prior.Path == path
		}); i >= 0 {
			(*audit).Findings[i].Count += f.Count
			continue
		}
		if len((*audit).Findings) >= 64 {
			(*audit).OmittedFindings++
			continue
		}
		(*audit).Findings = append((*audit).Findings, types.ConversationAuditFinding{Rule: f.Rule, Category: f.Category, Path: path, Count: f.Count, Action: action})
	}
}

// These transports own the send after the last request-processing stage.
func (p *Plan) readOnlyEgress(channelType int) bool {
	return p.socket || p.submission != nil || channelType == constant.ChannelTypeAws || channelType == constant.ChannelTypeXunfei
}

// A candidate event or SDK input can be inspected before sending, even if
// the transport does not expose what it eventually puts on the wire.
func (i *conversationInspection) recordFinalFindings(candidate types.ConversationAuditAttempt) {
	for _, finding := range candidate.Findings {
		observePrivacy(&i.ConversationAudit, i.Protocol, i.Group, StageEgress+"/"+strings.TrimPrefix(finding.Path, "/"), finding.Action, []relaycommon.RequestPluginFinding{{Rule: finding.Rule, Category: finding.Category, Count: finding.Count}})
	}
	i.OmittedFindings += candidate.OmittedFindings
	for _, category := range candidate.MatchedCategories {
		if !slices.Contains(i.MatchedCategories, category) {
			i.MatchedCategories = append(i.MatchedCategories, category)
		}
	}
}

// runAudited submits the built-in profiles to the same media and transport
// guards. Their evidence belongs to conversation audit, not to plugin logs.
func (p *Plan) runAudited(ctx context.Context, call Call, audit **types.ConversationAudit) Outcome {
	// A read-only candidate can be observed or rejected before transport.
	if i := p.inspection; p.policy != nil && i != nil && i.checkBeforeSend() && call.Stage == StageEgress && call.Body != nil && p.readOnlyEgress(call.channelType()) {
		attempt := i.attempt("unknown", "unchecked")
		if call.Channel != nil {
			attempt.ChannelID = call.Channel.ID
		}
		_, outcome := i.checkFinal(ctx, call.Body, nil, false, &p.media, &attempt)
		if !p.socket && p.submission == nil {
			i.recordFinalFindings(attempt)
			if outcome.Rejected != nil || outcome.Failed != nil {
				stop := i.attempt(attempt.Outcome, "unchecked")
				stop.ChannelID = attempt.ChannelID
				i.Attempts = append(i.Attempts, stop)
			}
		} else if attempt.ContentStatus == "matched" || outcome.Failed != nil {
			i.Attempts = append(i.Attempts, attempt)
		}
		if outcome.Rejected != nil || outcome.Failed != nil {
			return outcome
		}
	}
	out := p.Run(ctx, call)
	for _, step := range out.Steps {
		if step.Plugin != privacyProcessor {
			continue
		}
		for _, f := range step.privacyFindings {
			entry := relaycommon.RequestPluginFinding{Rule: f.Rule, Category: f.Category, Count: f.Count}
			switch step.Action {
			case "reject":
				observePrivacy(audit, p.privacyProtocol, call.Group, call.Stage, "blocked", []relaycommon.RequestPluginFinding{entry})
			case "continue":
				if f.Count > f.Unchanged {
					entry.Count = f.Count - f.Unchanged
					observePrivacy(audit, p.privacyProtocol, call.Group, call.Stage, "replaced", []relaycommon.RequestPluginFinding{entry})
				}
				if f.Unchanged > 0 {
					entry.Count = f.Unchanged
					observePrivacy(audit, p.privacyProtocol, call.Group, call.Stage, "observed", []relaycommon.RequestPluginFinding{entry})
				}
			}
		}
	}
	out.Steps = slices.DeleteFunc(out.Steps, func(step Step) bool { return step.Plugin == privacyProcessor })
	out.Record = slices.DeleteFunc(out.Record, func(entry relaycommon.RequestPluginRecord) bool { return entry.Plugin == privacyProcessor })
	return out
}

type conversationInspection struct {
	options    *conversationprivacy.Options
	finalCheck string
	*types.ConversationAudit
	rules         []map[string]string
	replacedInput bool
}

// ConversationAudit returns the completed observations to the transcript writer.
func ConversationAudit(c *gin.Context) *types.ConversationAudit {
	if inspection, ok := common.GetContextKeyType[*conversationInspection](c, constant.ContextKeyConversationAudit); ok && inspection != nil {
		return inspection.ConversationAudit
	}
	if p := planOf(c); p != nil && p.privacyAudit != nil {
		p.privacyAudit.Attempts = p.privacyAttempts
		return p.privacyAudit
	}
	return nil
}

// TrackConversationAttempt associates actual HTTP sends with their selected
// channel. An adaptor using its own transport leaves an unobserved attempt.
func TrackConversationAttempt(c *gin.Context, channelID int) func() {
	fallback := types.ConversationAuditAttempt{Outcome: "unknown", ContentStatus: "unchecked"}
	var attempts *[]types.ConversationAuditAttempt
	if inspection, ok := common.GetContextKeyType[*conversationInspection](c, constant.ContextKeyConversationAudit); ok && inspection != nil {
		attempts = &inspection.Attempts
		fallback = inspection.attempt("unknown", "unchecked")
	} else if p := planOf(c); p != nil && p.privacyChannels != nil {
		attempts = &p.privacyAttempts
	} else {
		return nil
	}
	first := len(*attempts)
	return func() {
		if len(*attempts) == first {
			*attempts = append(*attempts, fallback)
		}
		for i := first; i < len(*attempts); i++ {
			(*attempts)[i].ChannelID = channelID
		}
	}
}

func markConversationFindings(findings []types.ConversationAuditFinding, action string) {
	for i := range findings {
		findings[i].Action = action
	}
}

func newConversationInspection(policy *operation_setting.ConversationAuditPolicy, group, routeGroup, model string, channel int, format relaytypes.RelayFormat) *conversationInspection {
	mode := policy.ModeFor(group)
	var matched []types.ConversationAuditException
	var options *conversationprivacy.Options
	if policy.Version >= 2 {
		if len(policy.Categories) == 0 && len(policy.Rules) == 0 {
			return nil
		}
		action, matches := policy.Resolve(group, routeGroup, model, channel)
		mode = action
		for _, match := range matches {
			matched = append(matched, types.ConversationAuditException{Scope: match.Scope, Value: match.Value, Mode: match.Mode})
		}
		options = &conversationprivacy.Options{Categories: policy.Categories, Replacement: policy.Replacement}
	}
	if mode == "off" && (options == nil || !policy.MaskReplies && len(policy.Exceptions) == 0) {
		return nil
	}
	audit := &types.ConversationAudit{
		Mode: mode, Group: group, Protocol: string(format), MatchedExceptions: matched,
		Findings: []types.ConversationAuditFinding{}, Attempts: []types.ConversationAuditAttempt{},
	}
	if options != nil {
		audit.PolicyVersion = policy.Version
	}
	rules := make([]map[string]string, 0, len(policy.Rules))
	for _, rule := range policy.Rules {
		rules = append(rules, map[string]string{"id": rule.Name, "pattern": rule.Pattern, "category": rule.Category, "replacement": rule.Replacement})
	}
	return &conversationInspection{ConversationAudit: audit, rules: rules, options: options, finalCheck: policy.FinalCheck}
}

func (i *conversationInspection) attempt(outcome, content string) types.ConversationAuditAttempt {
	return types.ConversationAuditAttempt{PolicyVersion: i.PolicyVersion, Mode: i.Mode, MatchedExceptions: i.MatchedExceptions, Outcome: outcome, ContentStatus: content}
}

func (i *conversationInspection) checkFinal(ctx context.Context, raw []byte, form *formBody, writable bool, media *requestMedia, attempt *types.ConversationAuditAttempt) ([]byte, Outcome) {
	final := *i
	final.ConversationAudit = &types.ConversationAudit{Mode: i.Mode}
	if !writable && i.options != nil {
		final.Mode = "audit"
	}
	patched, immutable, err := final.scanBody(ctx, raw, form, media, i.replacedInput, nil)
	attempt.Findings, attempt.MatchedCategories, attempt.OmittedFindings = final.Findings, final.MatchedCategories, final.OmittedFindings
	failed := Outcome{Failed: &Failure{Class: "inspection_failed"}}
	if err != nil {
		i.InspectionFailed = true
		if i.Mode == "audit" {
			return raw, Outcome{}
		}
		return nil, failed
	}
	if !final.HasFindings() {
		attempt.ContentStatus = "clear"
		return raw, Outcome{}
	}
	attempt.ContentStatus = "matched"
	if i.Mode == "audit" {
		return raw, Outcome{}
	}
	if i.Mode == "replace" && writable && !immutable {
		final.ConversationAudit = &types.ConversationAudit{Mode: "audit"}
		_, _, err = final.scanBody(ctx, patched, form, media, true, nil)
		if err != nil {
			i.InspectionFailed = true
			return nil, failed
		}
		if !final.HasFindings() {
			markConversationFindings(attempt.Findings, "replaced")
			attempt.ContentStatus = "clear"
			return patched, Outcome{}
		}
	}
	attempt.Outcome = "blocked"
	markConversationFindings(attempt.Findings, "blocked")
	return nil, Outcome{Rejected: &Rejection{Code: "sensitive_content"}}
}

func (i *conversationInspection) checkBeforeSend() bool {
	return i.Mode == "audit" || i.Mode == "block" || i.Mode == "replace" && i.finalCheck != "off"
}

func (i *conversationInspection) scanBody(ctx context.Context, body []byte, form *formBody, media *requestMedia, masked bool, lengths map[string]int) ([]byte, bool, error) {
	patched, err := conversationprivacy.Inspect(ctx, body, i.rules, i.ConversationAudit, masked, lengths, i.options)
	if err != nil || i.options == nil || media == nil {
		return patched, false, err
	}
	return i.inspectAttachments(ctx, patched, form, media, masked)
}

// inspectConversation runs once before ordinary ingress plugins. The retention
// middleware has already captured the original body; all parsing, retries and
// upstream conversions subsequently consume the policy-adjusted body.
func inspectConversation(c *gin.Context, format relaytypes.RelayFormat, inspection *conversationInspection, media *requestMedia) (bool, *relaytypes.NewAPIError) {
	if format == relaytypes.RelayFormatOpenAIRealtime {
		return false, nil
	}
	if inspection == nil || inspection.Mode == "off" {
		return false, nil
	}
	audit := inspection.ConversationAudit
	mode := audit.Mode
	common.SetContextKey(c, constant.ContextKeyConversationAudit, inspection)
	storage, err := common.GetBodyStorage(c)
	var body, patched []byte
	var form *formBody
	if err == nil {
		body, err = storage.Bytes()
		if err == nil {
			if boundary := formBoundary(c.Request.Header.Get("Content-Type")); boundary != "" {
				form, body, err = readForm(boundary, body)
			} else if !jsonRequest(c) && !gjson.ValidBytes(body) && format != relaytypes.RelayFormatOpenAI {
				return false, nil
			}
		}
	}
	if err == nil {
		lengths, _ := common.GetContextKeyType[map[string]int](c, constant.ContextKeyConversationInputLengths)
		var immutable bool
		patched, immutable, err = inspection.scanBody(c.Request.Context(), body, form, media, false, lengths)
		if err == nil && immutable {
			markConversationFindings(audit.Findings, "blocked")
			audit.Attempts = append(audit.Attempts, inspection.attempt("blocked", ""))
			return false, settle(c, Outcome{Rejected: &Rejection{Code: "sensitive_content"}})
		}
	}
	if err != nil {
		audit.InspectionFailed = true
		if mode == "audit" {
			return false, nil
		}
		audit.Attempts = append(audit.Attempts, inspection.attempt("not_sent", ""))
		if errors.Is(err, common.ErrRequestBodyTooLarge) {
			return false, storeBodyError(err)
		}
		return false, settle(c, Outcome{Failed: &Failure{Class: "inspection_failed"}})
	}
	if mode == "block" && len(audit.Findings) > 0 {
		markConversationFindings(audit.Findings, "blocked")
		audit.Attempts = append(audit.Attempts, inspection.attempt("blocked", ""))
		return false, settle(c, Outcome{Rejected: &Rejection{Code: "sensitive_content"}})
	}
	if mode == "replace" && !bytes.Equal(body, patched) {
		if form != nil {
			err = form.check(body, patched)
		}
		if err == nil {
			err = (stageBody{form: form}).replace(c, patched)
		}
		if err != nil {
			audit.Attempts = append(audit.Attempts, inspection.attempt("not_sent", ""))
			return false, storeBodyError(err)
		}
		inspection.replacedInput = true
		if inspection.options == nil {
			markConversationFindings(audit.Findings, "replaced")
		}
	}
	return inspection.replacedInput, nil
}

// A PDF, DOCX or truncated document exposes readable text but cannot be
// safely rewritten. Reuse the same bounded document reader as other stages.
func (i *conversationInspection) inspectAttachments(ctx context.Context, body []byte, form *formBody, cache *requestMedia, masked bool) ([]byte, bool, error) {
	var media []inlineMedia
	view := body
	if form == nil {
		view, media = scanMedia(body)
	}
	files := newCallMedia(cache, view, media, form)
	var changes []requestpatch.Operation
	blocked := false
	for _, file := range files.Attachments() {
		if file.Ref == "" || file.Kind != "document" {
			continue
		}
		read, ok := files.MediaText(ctx, file.Ref, jsplugin.MaxMediaTextChars)
		if !ok || read.Text == "" {
			continue
		}
		input, err := common.Marshal(map[string]string{"input": read.Text})
		if err != nil {
			return nil, false, err
		}
		evidence := types.ConversationAudit{Mode: i.Mode}
		patched, err := conversationprivacy.Inspect(ctx, input, i.rules, &evidence, masked, nil, i.options)
		if err != nil {
			return nil, false, err
		}
		if len(evidence.Findings) == 0 {
			continue
		}
		applied := false
		if i.Mode == "replace" {
			switch {
			case !file.Rewritable || read.Truncated:
				blocked = blocked || i.finalCheck != "off"
			case !bytes.Equal(patched, input):
				index, _ := parseMediaRef(file.Ref)
				ops, err := mediaTextOps(media[index], gjson.GetBytes(patched, "input").String())
				if err != nil {
					return nil, false, err
				}
				changes = append(changes, ops...)
				applied = true
			}
		}
		for _, finding := range evidence.Findings {
			action := "observed"
			if applied {
				action = finding.Action
			}
			observePrivacy(&i.ConversationAudit, i.Protocol, i.Group, file.Path, action, []relaycommon.RequestPluginFinding{{Rule: finding.Rule, Category: finding.Category, Count: finding.Count}})
		}
	}
	if blocked || len(changes) == 0 {
		return body, blocked, nil
	}
	patched, _, err := requestpatch.Apply(body, nil, []requestpatch.Effect{{Type: requestpatch.EffectJSONPatch, Ops: changes}}, relaycommon.IsRequestPluginProtectedHeader)
	return patched, false, err
}

// InspectUpstreamConversation checks the final serialized request after
// existing request processing and channel overrides. Only the standard sender
// supplies a writable body before signing; a signed request is read-only.
func InspectUpstreamConversation(c *gin.Context, req *http.Request, format relaytypes.RelayFormat, writable bool) (*types.ConversationAuditAttempt, *relaytypes.NewAPIError) {
	inspection, ok := common.GetContextKeyType[*conversationInspection](c, constant.ContextKeyConversationAudit)
	attempt := types.ConversationAuditAttempt{Destination: req.URL.Hostname(), Outcome: "not_sent", ContentStatus: "unchecked"}
	if !ok || inspection == nil {
		if p := planOf(c); p != nil && p.privacyChannels != nil {
			p.privacyAttempts = append(p.privacyAttempts, attempt)
			return &p.privacyAttempts[len(p.privacyAttempts)-1], nil
		}
		return nil, nil
	}
	attempt.PolicyVersion, attempt.Mode, attempt.MatchedExceptions = inspection.PolicyVersion, inspection.Mode, inspection.MatchedExceptions
	inspection.Attempts = append(inspection.Attempts, attempt)
	observed := &inspection.Attempts[len(inspection.Attempts)-1]
	contentType := req.Header.Get("Content-Type")
	boundary := formBoundary(contentType)
	if !inspection.checkBeforeSend() || req.GetBody == nil {
		return observed, nil
	}
	if inspection.options == nil && (boundary != "" || format != relaytypes.RelayFormatOpenAI) {
		return observed, nil
	}
	if boundary == "" && !strings.Contains(strings.ToLower(contentType), "json") {
		return observed, nil
	}
	reader, err := req.GetBody()
	var raw []byte
	if err == nil {
		raw, err = io.ReadAll(reader)
		_ = reader.Close()
	}
	var form *formBody
	if err == nil && boundary != "" {
		form, raw, err = readForm(boundary, raw)
	}
	if err == nil {
		// Custom provider adaptors can preserve the input format in relay
		// metadata while constructing a vendor-specific body and endpoint.
		body := gjson.ParseBytes(raw)
		if inspection.options == nil && (!body.Get("messages").IsArray() || body.Get("system").Exists() || body.Get("anthropic_version").Exists() || strings.HasSuffix(req.URL.Path, "/v1/messages")) {
			return observed, nil
		}
	}
	if err != nil {
		inspection.InspectionFailed = true
		if inspection.Mode == "audit" {
			return observed, nil
		}
		return observed, settle(c, Outcome{Failed: &Failure{Class: "inspection_failed"}})
	}
	var media *requestMedia
	if plan := planOf(c); plan != nil {
		media = &plan.media
	}
	patched, outcome := inspection.checkFinal(c.Request.Context(), raw, form, writable, media, observed)
	if apiErr := settle(c, outcome); apiErr != nil {
		return observed, apiErr
	}
	if !bytes.Equal(patched, raw) {
		if form != nil {
			if err = form.check(raw, patched); err == nil {
				patched, err = form.rebuild(patched)
			}
			if err != nil {
				observed.Outcome = "not_sent"
				return observed, storeBodyError(err)
			}
		}
		if OverBodyLimit(patched) {
			observed.Outcome = "not_sent"
			return observed, storeBodyError(common.ErrRequestBodyTooLarge)
		}
		_ = req.Body.Close()
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(patched)), nil }
		req.Body, _ = req.GetBody()
		req.ContentLength = int64(len(patched))
	}
	return observed, nil
}
