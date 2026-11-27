package operation_setting

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/MoeForge/moejs/engine"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/astrlinkguard"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/types"
)

const ConversationAuditPolicyOption = "conversation_audit_setting.policy"

type ConversationAuditRule struct {
	Name        string `json:"name"`
	Pattern     string `json:"pattern"`
	Category    string `json:"category"`
	Replacement string `json:"replacement,omitempty"`
}

// ConversationRedactionProfile masks content on the configured requests, independently
// of whether the Chat Completions audit records, blocks or replaces message text.
type ConversationRedactionProfile struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Enabled  bool            `json:"enabled"`
	Global   bool            `json:"global"`
	Groups   []string        `json:"groups"`
	Models   []string        `json:"models"`
	Channels []int           `json:"channels"`
	Config   json.RawMessage `json:"config"`
	// Migrated profiles retain their position relative to ordinary request processors.
	BeforeInstance        string         `json:"before_instance,omitempty"`
	ChannelBeforeInstance map[int]string `json:"channel_before_instance,omitempty"`
}

type ConversationAuditException struct {
	Scope string `json:"scope"`
	Value string `json:"value"`
	Mode  string `json:"mode"`
}

type AstrLinkGuardConfig struct {
	Enabled    bool     `json:"enabled"`
	Categories []string `json:"categories"`
}

type ConversationAuditPolicy struct {
	RuleTypes     map[string]bool              `json:"rule_types,omitzero"`
	Allowlist     ConversationAuditAllowlist   `json:"allowlist,omitempty"`
	Detector      string                       `json:"detector,omitempty"`
	RegexSource   string                       `json:"regex_source,omitempty"`
	AstrLinkGuard *AstrLinkGuardConfig         `json:"astrlink_guard,omitempty"`
	Version       int                          `json:"version"`
	Categories    []string                     `json:"categories"`
	Replacement   string                       `json:"replacement"`
	FinalCheck    string                       `json:"final_check"`
	MaskReplies   bool                         `json:"mask_replies"` // Legacy stored field, ignored when relaying replies.
	Exceptions    []ConversationAuditException `json:"exceptions"`

	Profiles            []ConversationRedactionProfile `json:"profiles,omitempty"`
	ChannelProfileOrder map[int][]string               `json:"channel_profile_order,omitempty"`
	DefaultMode         string                         `json:"default_mode"`
	Groups              map[string]string              `json:"groups,omitempty"`
	Rules               []ConversationAuditRule        `json:"rules"`
}

var activeConversationAuditPolicy atomic.Pointer[ConversationAuditPolicy]
var publishConversationAuditPolicy sync.Mutex

func init() {
	policy := ConversationAuditPolicy{DefaultMode: "off", Rules: []ConversationAuditRule{}}
	policy.setAuditDefaults()
	policy.Version = 2
	policy.Detector, policy.RegexSource = "regex", "builtin"
	activeConversationAuditPolicy.Store(&policy)
}

// GetConversationAuditPolicy returns the immutable policy for one request.
func GetConversationAuditPolicy() *ConversationAuditPolicy {
	return activeConversationAuditPolicy.Load()
}

// HasDetectors reports whether the unified policy has any selected detector.
func (p *ConversationAuditPolicy) HasDetectors() bool {
	if p.Detector == "local_model" {
		return p.GuardEnabled()
	}
	if p.RegexSource != "custom" && len(p.Categories) > 0 {
		return true
	}
	return p.RegexSource != "builtin" && slices.ContainsFunc(p.Rules, func(rule ConversationAuditRule) bool { return p.RuleTypeEnabled(rule.Category) })
}

// EffectiveRuleTypes preserves the switches known to a newer client when an
// old policy omits its type list. Only referenced legacy categories are inferred.
func (p *ConversationAuditPolicy) EffectiveRuleTypes(previous map[string]bool) map[string]bool {
	if p.RuleTypes != nil {
		return p.RuleTypes
	}
	return p.withReferencedLegacyTypes(maps.Clone(previous))
}

func (p *ConversationAuditPolicy) withReferencedLegacyTypes(configured map[string]bool) map[string]bool {
	for _, rule := range p.Rules {
		if rule.Category != "custom" && rule.Category != "api_key" {
			continue
		}
		if configured == nil {
			configured = make(map[string]bool)
		}
		if _, exists := configured[rule.Category]; !exists {
			configured[rule.Category] = true
		}
	}
	return configured
}

func (p *ConversationAuditPolicy) RuleTypeEnabled(category string) bool {
	if p.RuleTypes == nil {
		return category == "custom" || category == "api_key"
	}
	return p.RuleTypes[category]
}

func (p *ConversationAuditPolicy) GuardEnabled() bool {
	return p != nil && p.Version == 2 && p.Detector == "local_model" && p.AstrLinkGuard != nil && len(p.AstrLinkGuard.Categories) > 0
}

// A node only keeps the model resident while a policy can request inference.
func (p *ConversationAuditPolicy) needsGuardWorker() bool {
	return p.GuardEnabled() && (p.DefaultMode != "off" || slices.ContainsFunc(p.Exceptions, func(ex ConversationAuditException) bool {
		return ex.Mode != "off"
	}))
}

func (p *ConversationAuditPolicy) ModeFor(group string) string {
	if mode, ok := p.Groups[group]; ok {
		return mode
	}
	return p.DefaultMode
}

// AccountGroupModes projects the old dashboard's group map from the effective
// policy. Even an empty map must serialize as an object for those clients.
func (p *ConversationAuditPolicy) AccountGroupModes() map[string]string {
	groups := map[string]string{}
	if p.Version < 2 {
		maps.Copy(groups, p.Groups)
		return groups
	}
	for _, ex := range p.Exceptions {
		if ex.Scope == "account_group" {
			groups[ex.Value] = ex.Mode
		}
	}
	return groups
}

func (p *ConversationAuditPolicy) SetAccountGroupModes(groups map[string]string) {
	p.Exceptions = slices.DeleteFunc(slices.Clone(p.Exceptions), func(ex ConversationAuditException) bool { return ex.Scope == "account_group" })
	for _, group := range slices.Sorted(maps.Keys(groups)) {
		p.Exceptions = append(p.Exceptions, ConversationAuditException{Scope: "account_group", Value: group, Mode: groups[group]})
	}
}

// Resolve returns every applicable exception, including the ones superseded by a
// stricter match. Callers can explain the decision for the actual outgoing channel.
func (p *ConversationAuditPolicy) Resolve(accountGroup, routeGroup, model string, channelID int) (string, []ConversationAuditException) {
	selected := ""
	var matched []ConversationAuditException
	for _, ex := range p.Exceptions {
		var value string
		switch ex.Scope {
		case "account_group":
			value = accountGroup
		case "route_group":
			value = routeGroup
		case "model":
			value = model
			if value != ex.Value {
				value = reasoning.ParseModelModifiers(model).Base
			}
		case "channel":
			value = strconv.Itoa(channelID)
		}
		if value != ex.Value {
			continue
		}
		matched = append(matched, ex)
		if selected == "" || modeRank(ex.Mode) > modeRank(selected) {
			selected = ex.Mode
		}
	}
	if selected == "" {
		selected = p.DefaultMode
	}
	return selected, matched
}

func modeRank(mode string) int {
	return slices.Index([]string{"off", "audit", "replace", "block"}, mode)
}

var auditCategories = []string{"phone", "email", "id_card", "bank_card", "api_key", "password", "ip"}

// Also supplies the proposed unified settings when an administrator reviews a
// policy containing scope-specific detectors from an earlier release.
func (p *ConversationAuditPolicy) setAuditDefaults() {
	p.Categories = slices.Clone(auditCategories)
	p.FinalCheck = "reject"
	p.Replacement = "[REDACTED]"
	p.Exceptions = make([]ConversationAuditException, 0, len(p.Groups))
	for _, group := range slices.Sorted(maps.Keys(p.Groups)) {
		p.Exceptions = append(p.Exceptions, ConversationAuditException{Scope: "account_group", Value: group, Mode: p.Groups[group]})
	}
}

func (p *ConversationAuditPolicy) validateUnified() error {
	invalid := common.NewMessage("Invalid conversation audit policy")
	if len(p.Groups) != 0 || len(p.Profiles) != 0 || len(p.ChannelProfileOrder) != 0 ||
		p.Categories == nil || p.Replacement == "" || utf8.RuneCountInString(p.Replacement) > 64 ||
		(p.FinalCheck != "reject" && p.FinalCheck != "off") {
		return invalid
	}
	if p.Detector == "" {
		p.Detector = "regex"
		if p.AstrLinkGuard != nil && p.AstrLinkGuard.Enabled {
			p.Detector = "local_model"
		}
	}
	if p.RegexSource == "" {
		// An omitted source with both lists is the pre-selector regex policy.
		// Keep both active until an administrator explicitly saves a source.
		switch {
		case len(p.Rules) > 0 && len(p.Categories) == 0:
			p.RegexSource = "custom"
		case len(p.Rules) == 0 || p.Detector == "local_model":
			p.RegexSource = "builtin"
		}
	} else if p.RegexSource != "builtin" && p.RegexSource != "custom" {
		return invalid
	}
	if p.Detector != "regex" && p.Detector != "local_model" {
		return invalid
	}
	if p.Detector == "local_model" && p.AstrLinkGuard == nil {
		p.AstrLinkGuard = &AstrLinkGuardConfig{}
	}
	for category := range p.RuleTypes {
		if category == "custom" || category == "api_key" {
			// Older dashboards saved both preset switches, even in an empty policy.
			if !slices.ContainsFunc(p.Rules, func(rule ConversationAuditRule) bool { return rule.Category == category }) {
				delete(p.RuleTypes, category)
			}
			continue
		}
		name, ok := strings.CutPrefix(category, "custom:")
		if !ok || name == "" || name != strings.TrimSpace(name) || utf8.RuneCountInString(name) > 64 {
			return common.NewMessage("Invalid custom rule type")
		}
	}
	if err := p.Allowlist.normalize(); err != nil {
		return err
	}
	seenCategories := map[string]bool{}
	for _, category := range p.Categories {
		if !slices.Contains(auditCategories, category) || seenCategories[category] {
			return invalid
		}
		seenCategories[category] = true
	}
	if guard := p.AstrLinkGuard; guard != nil {
		guard.Enabled = p.Detector == "local_model"
		if guard.Categories == nil {
			guard.Categories = []string{"private_person", "private_address"}
		}
		seen := make(map[string]bool, len(guard.Categories))
		for _, category := range guard.Categories {
			if types.AstrLinkGuardAuditCategory(category) == "" || seen[category] {
				return invalid
			}
			seen[category] = true
		}
	}
	if p.Exceptions == nil {
		p.Exceptions = []ConversationAuditException{}
	}
	scopes := make(map[[2]string]bool, len(p.Exceptions))
	for i := range p.Exceptions {
		ex := &p.Exceptions[i]
		ex.Value = strings.TrimSpace(ex.Value)
		switch ex.Scope {
		case "channel":
			id, err := strconv.Atoi(ex.Value)
			if err != nil || id <= 0 || strconv.Itoa(id) != ex.Value {
				return invalid
			}
		case "account_group", "route_group", "model":
			if ex.Value == "" {
				return invalid
			}
		default:
			return invalid
		}
		key := [2]string{ex.Scope, ex.Value}
		if scopes[key] || !validConversationAuditMode(ex.Mode) {
			return invalid
		}
		scopes[key] = true
	}
	return nil
}

func validConversationAuditMode(mode string) bool {
	return modeRank(mode) >= 0
}

func ParseConversationAuditPolicy(value string) (*ConversationAuditPolicy, error) {
	return parseConversationAuditPolicy(value, false)
}

// Previous versions persisted the submitted JSON before filling in legacy
// switches. Restore those switches only while loading already-stored options.
func ParseStoredConversationAuditPolicy(value string) (*ConversationAuditPolicy, error) {
	return parseConversationAuditPolicy(value, true)
}

func parseConversationAuditPolicy(value string, stored bool) (*ConversationAuditPolicy, error) {
	var policy ConversationAuditPolicy
	if err := common.UnmarshalJsonStr(value, &policy); err != nil || !validConversationAuditMode(policy.DefaultMode) {
		return nil, common.NewMessage("Invalid conversation audit policy")
	}
	switch policy.Version {
	case 0, 1:
		policy.Version = 1
		if policy.Groups == nil {
			policy.Groups = map[string]string{}
		}
		for group, mode := range policy.Groups {
			if strings.TrimSpace(group) == "" || !validConversationAuditMode(mode) {
				return nil, common.NewMessage("Choose a valid sensitive data policy for each group")
			}
		}
		if policy.Profiles == nil {
			policy.Profiles = []ConversationRedactionProfile{}
		}
		profileIDs := make(map[string]bool, len(policy.Profiles))
		for i := range policy.Profiles {
			profile := &policy.Profiles[i]
			profile.Name = strings.TrimSpace(profile.Name)
			if strings.TrimSpace(profile.ID) == "" || profileIDs[profile.ID] || profile.Name == "" || utf8.RuneCountInString(profile.Name) > 64 {
				return nil, common.NewMessage("Invalid conversation audit policy")
			}
			profileIDs[profile.ID] = true
			profile.Groups = append([]string{}, profile.Groups...)
			profile.Models = append([]string{}, profile.Models...)
			profile.Channels = append([]int{}, profile.Channels...)
			if slices.ContainsFunc(profile.Groups, func(v string) bool { return strings.TrimSpace(v) == "" }) ||
				slices.ContainsFunc(profile.Models, func(v string) bool { return strings.TrimSpace(v) == "" || utf8.RuneCountInString(v) > 128 }) ||
				len(profile.Models) > 100 || slices.ContainsFunc(profile.Channels, func(id int) bool { return id <= 0 }) {
				return nil, common.NewMessage("Invalid conversation audit policy")
			}
		}
		policy.setAuditDefaults()
	case 2:
		if stored && policy.RuleTypes != nil {
			policy.RuleTypes = policy.withReferencedLegacyTypes(policy.RuleTypes)
		}
		if err := policy.validateUnified(); err != nil {
			return nil, err
		}
	default:
		return nil, common.NewMessage("Invalid conversation audit policy")
	}
	if len(policy.Rules) == 0 {
		policy.Rules = []ConversationAuditRule{}
		return &policy, nil
	}
	names := make(map[string]bool, len(policy.Rules))
	realm := engine.NewRealm()
	for i := range policy.Rules {
		rule := &policy.Rules[i]
		rule.Name = strings.TrimSpace(rule.Name)
		_, registered := policy.RuleTypes[rule.Category]
		if policy.Version == 1 || policy.RuleTypes == nil {
			registered = rule.Category == "custom" || rule.Category == "api_key"
		}
		if rule.Name == "" || utf8.RuneCountInString(rule.Replacement) > 64 || names[rule.Name] || strings.TrimSpace(rule.Pattern) == "" ||
			!registered {
			return nil, common.NewMessage("Each sensitive data rule needs a unique name, category and pattern")
		}
		names[rule.Name] = true
		// A leading (?i) enables case-insensitive JavaScript matching.
		pattern, ignoreCase := strings.CutPrefix(rule.Pattern, "(?i)")
		flags := "g"
		if ignoreCase {
			flags = "gi"
		}
		if _, err := realm.NewRegExp(engine.FromGoString(pattern), engine.FromGoString(flags)); err != nil {
			return nil, common.NewMessage("Invalid pattern for sensitive data rule {{name}}", map[string]any{"name": rule.Name})
		}
	}
	return &policy, nil
}

func LoadConversationAuditPolicy(value string) error {
	policy, err := ParseStoredConversationAuditPolicy(value)
	if err == nil {
		SetConversationAuditPolicy(policy)
	}
	return err
}

// SetConversationAuditPolicy publishes the validated, immutable settings snapshot.
func SetConversationAuditPolicy(policy *ConversationAuditPolicy) {
	publishConversationAuditPolicy.Lock()
	defer publishConversationAuditPolicy.Unlock()
	previous := activeConversationAuditPolicy.Swap(policy)
	if enabled := policy.needsGuardWorker(); enabled != previous.needsGuardWorker() {
		astrlinkguard.SetKeepWarm(enabled)
	}
}
