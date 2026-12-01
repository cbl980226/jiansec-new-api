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
	"github.com/QuantumNous/new-api/pkg/astrlinkguard"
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
func observePrivacy(audit **types.ConversationAudit, protocol, group, path, action string, f types.ConversationAuditFinding) {
	if *audit == nil {
		*audit = &types.ConversationAudit{Mode: "replace", Protocol: protocol, Group: group, Attempts: []types.ConversationAuditAttempt{}}
	}
	if !slices.Contains((*audit).MatchedCategories, f.Category) {
		(*audit).MatchedCategories = append((*audit).MatchedCategories, f.Category)
	}
	if i := slices.IndexFunc((*audit).Findings, func(prior types.ConversationAuditFinding) bool {
		return prior.Category == f.Category && prior.Rule == f.Rule && prior.Source == f.Source && prior.Action == action && prior.Path == path
	}); i >= 0 {
		(*audit).Findings[i].Count += f.Count
		return
	}
	if len((*audit).Findings) >= 64 {
		(*audit).OmittedFindings++
		return
	}
	f.Path, f.Action = path, action
	(*audit).Findings = append((*audit).Findings, f)
}

// These transports own the send after the last request-processing stage.
func (p *Plan) readOnlyEgress(channelType int) bool {
	return p.socket || p.submission != nil || channelType == constant.ChannelTypeAws || channelType == constant.ChannelTypeXunfei
}

// A candidate event or SDK input can be inspected before sending, even if
// the transport does not expose what it eventually puts on the wire.
func (i *conversationInspection) recordFinalFindings(candidate types.ConversationAuditAttempt) {
	for _, finding := range candidate.Findings {
		observePrivacy(&i.ConversationAudit, i.Protocol, i.Group, StageEgress+"/"+strings.TrimPrefix(finding.Path, "/"), finding.Action, finding)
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
		_, outcome := i.checkFinal(ctx, relaytypes.RelayFormat(call.Format), call.Body, nil, false, &p.media, &attempt)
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
	if (call.Stage == StageIngress || call.Stage == StageEgress) && p.privacyChannels != nil && call.privacyCounter == nil {
		if p.inspection != nil {
			call.privacyCounter = p.inspection.counter
		} else {
			if p.profileCounter == nil {
				p.profileCounter = conversationprivacy.NewRuleTypeCounter()
			}
			call.privacyCounter = p.profileCounter
		}
	}
	out := p.Run(ctx, call)
	for _, step := range out.Steps {
		if step.Plugin != privacyProcessor {
			continue
		}
		for _, f := range step.privacyFindings {
			source := "builtin"
			if f.Category == "custom" {
				source = "custom"
			}
			entry := types.ConversationAuditFinding{Rule: f.Rule, Category: f.Category, Count: f.Count, Source: source}
			switch step.Action {
			case "reject":
				observePrivacy(audit, p.privacyProtocol, call.Group, call.Stage, "blocked", entry)
			case "continue":
				if f.Count > f.Unchanged {
					entry.Count = f.Count - f.Unchanged
					observePrivacy(audit, p.privacyProtocol, call.Group, call.Stage, "replaced", entry)
				}
				if f.Unchanged > 0 {
					entry.Count = f.Unchanged
					observePrivacy(audit, p.privacyProtocol, call.Group, call.Stage, "observed", entry)
				}
			}
		}
	}
	if call.privacyCounter != nil && *audit != nil {
		(*audit).HitsBySource = call.privacyCounter.Hits
	}
	out.Steps = slices.DeleteFunc(out.Steps, func(step Step) bool { return step.Plugin == privacyProcessor })
	out.Record = slices.DeleteFunc(out.Record, func(entry relaycommon.RequestPluginRecord) bool { return entry.Plugin == privacyProcessor })
	return out
}

type conversationInspection struct {
	counter    *conversationprivacy.RuleTypeCounter
	options    *conversationprivacy.Options
	guard      conversationprivacy.Guard
	finalCheck string
	*types.ConversationAudit
	rules         []map[string]string
	replacedInput bool
	outbound      bool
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

func newConversationInspection(policy *operation_setting.ConversationAuditPolicy, group, routeGroup, model string, channel int, format relaytypes.RelayFormat, guardPath string) *conversationInspection {
	mode := policy.ModeFor(group)
	var matched []types.ConversationAuditException
	var options *conversationprivacy.Options
	var guard conversationprivacy.Guard
	activeRules := policy.Rules
	if policy.Version >= 2 {
		if !policy.HasDetectors() {
			return nil
		}
		categories := policy.Categories
		if policy.Detector == "local_model" || policy.RegexSource == "custom" {
			categories = nil
		}
		if policy.Detector == "local_model" || policy.RegexSource == "builtin" {
			activeRules = nil
		}
		if policy.GuardEnabled() {
			switch guardPath {
			case "/v1/chat/completions", "/pg/chat/completions", "/v1/messages", "/v1/responses":
				guard = conversationprivacy.Guard{Format: format, Categories: policy.AstrLinkGuard.Categories, Detect: astrlinkguard.Detect}
			}
		}
		action, matches := policy.Resolve(group, routeGroup, model, channel)
		mode = action
		for _, match := range matches {
			matched = append(matched, types.ConversationAuditException{Scope: match.Scope, Value: match.Value, Mode: match.Mode})
		}
		options = &conversationprivacy.Options{Categories: categories, Replacement: policy.Replacement, ModelOnly: policy.Detector == "local_model", Allowlist: policy.Allowlist}
	}
	if mode == "off" && (options == nil || len(policy.Exceptions) == 0) {
		return nil
	}
	audit := &types.ConversationAudit{
		Mode: mode, Group: group, Protocol: string(format), MatchedExceptions: matched,
		Findings: []types.ConversationAuditFinding{}, Attempts: []types.ConversationAuditAttempt{},
	}
	if options != nil {
		audit.PolicyVersion = policy.Version
		audit.HitSource = policy.RegexSource
		if policy.Detector == "local_model" {
			audit.HitSource = "local_model"
		}
	}
	rules := make([]map[string]string, 0, len(activeRules))
	for _, rule := range activeRules {
		if policy.Version >= 2 && !policy.RuleTypeEnabled(rule.Category) {
			continue
		}
		rules = append(rules, map[string]string{"id": rule.Name, "pattern": rule.Pattern, "category": rule.Category, "replacement": rule.Replacement})
	}
	counter := conversationprivacy.NewRuleTypeCounter()
	audit.HitsBySource = counter.Hits
	return &conversationInspection{counter: counter, ConversationAudit: audit, rules: rules, options: options, guard: guard, finalCheck: policy.FinalCheck}
}

func (i *conversationInspection) attempt(outcome, content string) types.ConversationAuditAttempt {
	return types.ConversationAuditAttempt{PolicyVersion: i.PolicyVersion, Mode: i.Mode, MatchedExceptions: i.MatchedExceptions, Outcome: outcome, ContentStatus: content}
}

func (i *conversationInspection) checkFinal(ctx context.Context, format relaytypes.RelayFormat, raw []byte, form *formBody, writable bool, media *requestMedia, attempt *types.ConversationAuditAttempt) ([]byte, Outcome) {
	final := *i
	final.outbound = true
	// A channel can convert the client protocol. Inspect the fields of the
	// actual upstream message and retain "unchecked" for unsupported formats.
	guardChecked := final.options == nil || !final.options.ModelOnly || final.guard.Detect != nil
	if final.guard.Detect != nil {
		final.guard.Format = format
		switch format {
		case relaytypes.RelayFormatOpenAI, relaytypes.RelayFormatClaude:
			guardChecked = form == nil && gjson.GetBytes(raw, "messages").IsArray()
		case relaytypes.RelayFormatOpenAIResponses:
			guardChecked = form == nil && gjson.GetBytes(raw, "input").Exists()
		default:
			guardChecked = false
		}
		if !guardChecked {
			final.guard = conversationprivacy.Guard{}
		}
	}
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
		if guardChecked {
			attempt.ContentStatus = "clear"
		}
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
			if guardChecked {
				attempt.ContentStatus = "clear"
			} else {
				attempt.ContentStatus = "unchecked"
			}
			return patched, Outcome{}
		}
	}
	if i.Mode == "replace" && i.options != nil && i.finalCheck == "off" {
		// Keep any successful replacements when the policy permits remaining hits.
		return patched, Outcome{}
	}
	attempt.Outcome = "blocked"
	markConversationFindings(attempt.Findings, "blocked")
	return nil, Outcome{Rejected: &Rejection{Code: "sensitive_content"}}
}

func (i *conversationInspection) checkBeforeSend() bool {
	return i.Mode == "audit" || i.Mode == "block" || i.Mode == "replace" && (i.options != nil || i.finalCheck != "off")
}

func (i *conversationInspection) scanBody(ctx context.Context, body []byte, form *formBody, media *requestMedia, masked bool, lengths map[string]int) ([]byte, bool, error) {
	guard := i.guard
	if form != nil {
		guard = conversationprivacy.Guard{}
	}
	// A channel can move an unchanged value to a different message or protocol
	// even when ingress only observed it. Keep original coordinates at ingress.
	options := i.options.ForInspection(i.counter, masked || i.outbound)
	patched, err := conversationprivacy.InspectWithGuard(ctx, body, i.rules, i.ConversationAudit, masked, lengths, options, guard)
	if i.options == nil || i.options.ModelOnly || media == nil || patched == nil || err != nil && i.Mode != "audit" {
		return patched, false, err
	}
	// Audit mode still records attachment rule matches if the model fails.
	patched, immutable, attachmentErr := i.inspectAttachments(ctx, patched, form, media, masked, options)
	return patched, immutable, errors.Join(err, attachmentErr)
}

// inspectIngress decides which body may proceed to the ingress plugins.
// The caller applies the decision to its request, event or preview.
func (i *conversationInspection) inspectIngress(ctx context.Context, body []byte, form *formBody, media *requestMedia, lengths map[string]int) (Outcome, error) {
	patched, immutable, err := i.scanBody(ctx, body, form, media, false, lengths)
	if err != nil {
		return i.ingressFailure(body), err
	}
	if immutable || i.Mode == "block" && len(i.Findings) > 0 {
		markConversationFindings(i.Findings, "blocked")
		return Outcome{Rejected: &Rejection{Code: "sensitive_content"}}, nil
	}
	if i.Mode == "replace" {
		return Outcome{Body: patched}, nil
	}
	return Outcome{Body: body}, nil
}

func (i *conversationInspection) ingressFailure(original []byte) Outcome {
	i.InspectionFailed = true
	if i.Mode == "audit" {
		return Outcome{Body: original}
	}
	return Outcome{Failed: &Failure{Class: "inspection_failed"}}
}

func (i *conversationInspection) recordIngressReplacement() {
	i.replacedInput = true
	if i.options == nil {
		markConversationFindings(i.Findings, "replaced")
	}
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
	common.SetContextKey(c, constant.ContextKeyConversationAudit, inspection)
	storage, err := common.GetBodyStorage(c)
	var body []byte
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
	var outcome Outcome
	if err != nil {
		outcome = inspection.ingressFailure(body)
	} else {
		lengths, _ := common.GetContextKeyType[map[string]int](c, constant.ContextKeyConversationInputLengths)
		outcome, err = inspection.inspectIngress(c.Request.Context(), body, form, media, lengths)
	}
	if outcome.Failed != nil {
		inspection.Attempts = append(inspection.Attempts, inspection.attempt("not_sent", ""))
		if errors.Is(err, common.ErrRequestBodyTooLarge) {
			return false, storeBodyError(err)
		}
		return false, settle(c, outcome)
	}
	if outcome.Rejected != nil {
		inspection.Attempts = append(inspection.Attempts, inspection.attempt("blocked", ""))
		return false, settle(c, outcome)
	}
	if !bytes.Equal(body, outcome.Body) {
		if form != nil {
			err = form.check(body, outcome.Body)
		}
		if err == nil {
			err = (stageBody{form: form}).replace(c, outcome.Body)
		}
		if err != nil {
			inspection.Attempts = append(inspection.Attempts, inspection.attempt("not_sent", ""))
			return false, storeBodyError(err)
		}
		inspection.recordIngressReplacement()
	}
	return inspection.replacedInput, nil
}

// A PDF, DOCX or truncated document exposes readable text but cannot be
// safely rewritten. Reuse the same bounded document reader as other stages.
func (i *conversationInspection) inspectAttachments(ctx context.Context, body []byte, form *formBody, cache *requestMedia, masked bool, options *conversationprivacy.Options) ([]byte, bool, error) {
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
		attachmentOptions := *options
		attachmentOptions.AttachmentRef = file.Ref
		attachmentOptions.ReadOnlyAttachment = !file.Rewritable || read.Truncated
		patched, err := conversationprivacy.Inspect(ctx, input, i.rules, &evidence, masked, nil, &attachmentOptions)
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
			observePrivacy(&i.ConversationAudit, i.Protocol, i.Group, file.Path, action, finding)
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
	patched, outcome := inspection.checkFinal(c.Request.Context(), format, raw, form, writable, media, observed)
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
