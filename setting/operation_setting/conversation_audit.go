package operation_setting

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/MoeForge/moejs/engine"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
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

type ConversationAuditPolicy struct {
	Version     int                          `json:"version"`
	Categories  []string                     `json:"categories"`
	Replacement string                       `json:"replacement"`
	FinalCheck  string                       `json:"final_check"`
	MaskReplies bool                         `json:"mask_replies"` // Legacy stored field, ignored when relaying replies.
	Exceptions  []ConversationAuditException `json:"exceptions"`

	Profiles            []ConversationRedactionProfile `json:"profiles,omitempty"`
	ChannelProfileOrder map[int][]string               `json:"channel_profile_order,omitempty"`
	DefaultMode         string                         `json:"default_mode"`
	Groups              map[string]string              `json:"groups,omitempty"`
	Rules               []ConversationAuditRule        `json:"rules"`
}

var activeConversationAuditPolicy atomic.Pointer[ConversationAuditPolicy]

func init() {
	policy := ConversationAuditPolicy{DefaultMode: "off", Rules: []ConversationAuditRule{}}
	policy.setAuditDefaults()
	policy.Version = 2
	activeConversationAuditPolicy.Store(&policy)
}

// GetConversationAuditPolicy returns the immutable policy for one request.
func GetConversationAuditPolicy() *ConversationAuditPolicy {
	return activeConversationAuditPolicy.Load()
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
	seenCategories := map[string]bool{}
	for _, category := range p.Categories {
		if !slices.Contains(auditCategories, category) || seenCategories[category] {
			return invalid
		}
		seenCategories[category] = true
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
		if rule.Name == "" || utf8.RuneCountInString(rule.Replacement) > 64 || names[rule.Name] || strings.TrimSpace(rule.Pattern) == "" ||
			(rule.Category != "custom" && rule.Category != "api_key") {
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
	policy, err := ParseConversationAuditPolicy(value)
	if err == nil {
		activeConversationAuditPolicy.Store(policy)
	}
	return err
}

// SetConversationAuditPolicy publishes the validated, immutable settings snapshot.
func SetConversationAuditPolicy(policy *ConversationAuditPolicy) {
	activeConversationAuditPolicy.Store(policy)
}
