package conversationprivacy

import (
	"context"
	_ "embed"
	"encoding/json"
	"hash/maphash"
	"maps"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"github.com/MoeForge/moejs"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/operation_setting"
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

// PreviewMatch describes a range in the administrator's sample text, using
// UTF-16 offsets so the console can highlight it without storing the value.
type PreviewMatch struct {
	Start         int    `json:"start"`
	End           int    `json:"end"`
	Category      string `json:"category"`
	Rule          string `json:"rule"`
	Source        string `json:"source"`
	AllowlistType string `json:"allowlist_type,omitempty"`
}

type ruleValue struct {
	source, category, rule string
	fingerprint            uint64
}

// The same client message can have a different JSON path in the upstream
// protocol. Match equal values by their occurrence within each inspection;
// later checks then add only newly observed occurrences. Only a request-local
// keyed fingerprint is kept. The database receives counts and rule names.
type wireMatch struct {
	ruleValue
	layout string
}

type profileValue struct {
	ruleValue
	version uint64
}

type profileField struct {
	path   string
	digest uint64
}

// Each edit stores the start and end of the replacement and the cumulative
// shift in UTF-16 units. The untouched ranges still refer to the parent field.
type fieldRewrite struct {
	parent profileField
	edits  []fieldEdit
}

type fieldEdit struct {
	Start int `json:"start"`
	End   int `json:"end"`
	Shift int `json:"shift"`
}

type matchSites map[ruleValue]map[uint64]bool

func (m matchSites) add(key ruleValue, site uint64) {
	if m[key] == nil {
		m[key] = make(map[uint64]bool)
	}
	m[key][site] = true
}

type RuleTypeCounter struct {
	before       map[ruleValue]int
	introduced   map[wireMatch]map[uint64]bool
	Hits         types.ConversationHitCounts
	seed         maphash.Seed
	observed     map[ruleValue]int
	removed      matchSites
	profileSites map[profileValue]map[uint64]bool
	firstFields  map[string]uint64
	fieldHistory map[profileField]fieldRewrite
}

func NewRuleTypeCounter() *RuleTypeCounter {
	return &RuleTypeCounter{introduced: make(map[wireMatch]map[uint64]bool), Hits: make(types.ConversationHitCounts), seed: maphash.MakeSeed(), observed: make(map[ruleValue]int)}
}

// ForInspection shares one occurrence count across the body and all its
// attachments; a recheck starts a new pass over the same request.
func (o *Options) ForInspection(counter *RuleTypeCounter, afterMask bool) *Options {
	if counter == nil {
		return o
	}
	var scan Options
	if o != nil {
		scan = *o
	} else {
		scan.legacyRules = true
	}
	scan.counter = counter
	scan.afterMask = afterMask
	if afterMask {
		scan.restored = make(map[ruleValue]int)
	} else {
		counter.removed = make(matchSites)
	}
	scan.occurrences = make(map[ruleValue]int)
	if !afterMask {
		counter.before = scan.occurrences
	}
	return &scan
}

func (o *Options) countOccurrence(key ruleValue, site uint64, removed bool, layout string, snapshot *uint64) {
	o.occurrences[key]++
	counter := o.counter
	n := o.occurrences[key]
	// Untouched ranges in the original fields share a coordinate system,
	// including when another field or another part of this field was masked.
	verifiedSites := 0
	if snapshot != nil {
		k := profileValue{key, *snapshot}
		sites := counter.profileSites[k]
		if sites == nil {
			sites = make(map[uint64]bool)
			counter.profileSites[k] = sites
		}
		sites[site] = true
		verifiedSites = len(sites)
	}
	places := counter.removed[key]
	if o.afterMask {
		// A value removed at ingress and introduced at a different location
		// by a later processor is a new match. A restoration at its original
		// location and repeated checks of the same output count just once.
		if places[site] {
			o.restored[key]++
		}
		n += max(0, len(places)-o.restored[key])
		// Once every original copy was masked, distinct later sites in the
		// same wire layout can be combined across retries. Different wire
		// layouts still use the maximum to deduplicate protocol conversions.
		if len(places) > 0 && len(places) == counter.before[key] && !places[site] {
			wire := wireMatch{key, layout}
			sites := counter.introduced[wire]
			if sites == nil {
				sites = map[uint64]bool{}
				counter.introduced[wire] = sites
			}
			sites[site] = true
			n = max(n, len(places)+len(sites))
		}
	} else if removed && !o.ReadOnlyAttachment {
		counter.removed.add(key, site)
	}
	if removed && o.profileMasks != nil {
		o.profileMasks.add(key, site)
	}
	n = max(n, verifiedSites)
	delta := n - counter.observed[key]
	if delta <= 0 {
		return
	}
	counter.observed[key] = n
	categories := counter.Hits[key.source]
	if categories == nil {
		categories = make(map[string]*types.ConversationRuleTypeHits)
		counter.Hits[key.source] = categories
	}
	hits := categories[key.category]
	if hits == nil {
		hits = &types.ConversationRuleTypeHits{Rules: make(map[string]int)}
		categories[key.category] = hits
	}
	if key.rule == "" {
		hits.Count += delta
	} else {
		hits.Rules[key.rule] += delta
	}
}

type Options struct {
	AttachmentRef      string `json:"-"`
	ReadOnlyAttachment bool   `json:"-"`
	afterMask          bool
	restored           map[ruleValue]int
	counter            *RuleTypeCounter
	legacyRules        bool
	upstreamProfile    bool
	occurrences        map[ruleValue]int
	profileMasks       matchSites
	profileSeen        map[profileValue]map[uint64]bool
	pendingRewrites    map[profileField]fieldRewrite
	Allowlist          operation_setting.ConversationAuditAllowlist `json:"-"`
	Preview            *[]PreviewMatch                              `json:"-"`
	ModelOnly          bool                                         `json:"-"`
	Categories         []string                                     `json:"categories"`
	Replacement        string                                       `json:"replacement"`
}

// ProfileMatchObserver counts the matches actually visited by one legacy
// processor, including its attachments. Only request-local fingerprints persist
// across passes. A profile must not reset the site's ingress/recheck state.
func (counter *RuleTypeCounter) ProfileMatchObserver(originalInput bool) (moejs.NativeFunc, func()) {
	// A prior site rule may already have removed some occurrences of this
	// value before a legacy ingress or final check sees the remaining ones.
	pass := &Options{
		counter: counter, legacyRules: true, upstreamProfile: !originalInput, afterMask: true,
		restored: make(map[ruleValue]int), occurrences: make(map[ruleValue]int), profileMasks: make(matchSites),
		profileSeen: make(map[profileValue]map[uint64]bool), pendingRewrites: make(map[profileField]fieldRewrite),
	}
	return pass.matchCounter(), func() {
		// Only successfully applied changes can hide a previously observed
		// occurrence from the next legacy processor.
		if counter.removed == nil {
			counter.removed = make(matchSites)
		}
		for key, sites := range pass.profileMasks {
			for site := range sites {
				counter.removed.add(key, site)
			}
		}
		maps.Copy(counter.fieldHistory, pass.pendingRewrites)
	}
}

// Original offsets are comparable across legacy processors. A match inside a
// replacement stays in that field version because it has no original offset.
func (o *Options) originalProfileRange(field profileField, start, end int) (profileField, int, int) {
	for {
		rewrite, ok := o.pendingRewrites[field]
		if !ok {
			rewrite, ok = o.counter.fieldHistory[field]
			if !ok {
				o.counter.fieldHistory[field] = fieldRewrite{}
			}
		}
		if len(rewrite.edits) == 0 {
			break
		}
		last := sort.Search(len(rewrite.edits), func(i int) bool { return rewrite.edits[i].Start >= end }) - 1
		if last >= 0 {
			edit := rewrite.edits[last]
			if edit.End > start {
				break
			}
			start, end = start-edit.Shift, end-edit.Shift
		}
		field = rewrite.parent
	}
	if first, ok := o.counter.firstFields[field.path]; (!ok && !o.upstreamProfile) || (ok && field.digest == first) {
		o.counter.firstFields[field.path] = field.digest
		field.digest = 0
	}
	return field, start, end
}

func (o *Options) matchCounter() moejs.NativeFunc {
	trackFields := o.legacyRules && (!o.afterMask || o.profileMasks != nil)
	if trackFields && o.counter.profileSites == nil {
		o.counter.profileSites = make(map[profileValue]map[uint64]bool)
		o.counter.firstFields = make(map[string]uint64)
		o.counter.fieldHistory = make(map[profileField]fieldRewrite)
	}
	// A channel may prepend a system message or convert the protocol before
	// running a channel-bound profile. The same unique field can move paths.
	var earlierPaths map[uint64]string
	if o.upstreamProfile {
		earlierPaths = make(map[uint64]string, len(o.counter.fieldHistory))
		for field := range o.counter.fieldHistory {
			path, exists := earlierPaths[field.digest]
			if exists && path != field.path {
				earlierPaths[field.digest] = ""
			} else {
				earlierPaths[field.digest] = field.path
			}
		}
	}
	// Hash a field once while scanning its matches. Only digests and offsets
	// survive the inspector invocation.
	var lastText string
	var digest uint64
	fieldID := func(path, text string) profileField {
		if text != lastText {
			digest, lastText = maphash.String(o.counter.seed, text), text
		}
		if earlier := earlierPaths[digest]; earlier != "" {
			path = earlier
		}
		return profileField{path, digest}
	}
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if len(args) == 5 && args[0].String() == "rewrite" {
			path := o.AttachmentRef + "\x00" + args[1].String()
			from, to := fieldID(path, args[2].String()), fieldID(path, args[3].String())
			// Returning to an already known field must keep its earlier origin.
			_, pending := o.pendingRewrites[to]
			_, known := o.counter.fieldHistory[to]
			if !pending && !known && to.digest != o.counter.firstFields[path] {
				rewrite := fieldRewrite{parent: from}
				if err := common.UnmarshalJsonStr(args[4].String(), &rewrite.edits); err != nil {
					return moejs.Undefined(), err
				}
				o.pendingRewrites[to] = rewrite
			}
			return moejs.Undefined(), nil
		}
		key := ruleValue{source: args[4].String(), category: args[0].String(), rule: args[1].String(), fingerprint: maphash.String(o.counter.seed, args[2].String())}
		wirePath := o.AttachmentRef + "\x00" + args[6].String()
		path := wirePath
		start, end := int(args[9].AsNumber()), int(args[10].AsNumber())
		var coordinates *uint64
		if trackFields {
			var field profileField
			field, start, end = o.originalProfileRange(fieldID(path, args[8].String()), start, end)
			path, coordinates = field.path, &field.digest
		}
		position := ":" + strconv.Itoa(start) + ":" + strconv.Itoa(end)
		site := maphash.String(o.counter.seed, path+position)
		removed, layout := args[5].AsNumber() == 1, args[7].String()
		if key.rule != "" {
			o.countOccurrence(key, site, removed, layout, coordinates)
		}
		if args[3].AsNumber() == 1 {
			key.rule = ""
			if o.profileSeen != nil && coordinates != nil {
				version := profileValue{key, *coordinates}
				if o.profileSeen[version] == nil {
					o.profileSeen[version] = make(map[uint64]bool)
				}
				localSite := site
				if wirePath != path {
					localSite = maphash.String(o.counter.seed, wirePath+position)
				}
				if o.profileSeen[version][localSite] {
					return moejs.Undefined(), nil
				}
				o.profileSeen[version][localSite] = true
			}
			o.countOccurrence(key, site, removed, layout, coordinates)
		}
		return moejs.Undefined(), nil
	}
}

// InspectConversation returns matches in the original chat message fields and
// applies individual string replacements without re-encoding other JSON values.
func InspectConversation(ctx context.Context, body []byte, rules []map[string]string, audit *types.ConversationAudit, checkMaskedText bool, retainedInputLengths map[string]int) ([]byte, error) {
	return Inspect(ctx, body, rules, audit, checkMaskedText, retainedInputLengths, nil)
}

func Inspect(ctx context.Context, body []byte, rules []map[string]string, audit *types.ConversationAudit, checkMaskedText bool, retainedInputLengths map[string]int, options *Options) ([]byte, error) {
	return InspectWithGuard(ctx, body, rules, audit, checkMaskedText, retainedInputLengths, options, Guard{})
}

// InspectWithGuard uses only the selected detector, including when a model
// returns no matches or fails. Rules never substitute for failed inference.
func InspectWithGuard(ctx context.Context, body []byte, rules []map[string]string, audit *types.ConversationAudit, checkMaskedText bool, retainedInputLengths map[string]int, options *Options, guard Guard) ([]byte, error) {
	replacement := "[REDACTED]"
	if options != nil && options.Replacement != "" {
		replacement = options.Replacement
	}
	fields, guardErr := guard.match(ctx, body, replacement)
	if fields == nil && (len(guard.Categories) > 0 || options != nil && options.ModelOnly) {
		fields = []guardField{}
	}
	var result struct {
		Preview           []PreviewMatch                          `json:"preview"`
		Findings          []types.ConversationAuditFinding        `json:"findings"`
		MatchedCategories []string                                `json:"matchedCategories"`
		Omitted           int                                     `json:"omitted"`
		InputRanges       map[string]types.ConversationPartRanges `json:"inputRanges"`
		Changes           []struct {
			Path string `json:"path"`
			Text string `json:"text"`
		} `json:"changes"`
	}
	var matchAllowlist any
	if options != nil && len(options.Allowlist) > 0 {
		matchAllowlist = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			return moejs.String(options.Allowlist.Match(args[0].String(), args[1].String())), nil
		})
	}
	var countRule any
	if options != nil && options.occurrences != nil {
		countRule = options.matchCounter()
	}
	preview := options != nil && options.Preview != nil
	processorOptions := options
	if options != nil && options.legacyRules {
		processorOptions = nil
	}
	err := Processor.Engine.CallInto(ctx, &result, "inspectConversation", jsplugin.RawJSON(body), rules, audit.Mode == "replace" && guardErr == nil, checkMaskedText, moejs.NativeFunc(isServerIPv6), retainedInputLengths, processorOptions, fields, matchAllowlist, preview, countRule)
	if err != nil {
		return nil, err
	}
	if preview {
		*options.Preview = result.Preview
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
	return body, guardErr
}
