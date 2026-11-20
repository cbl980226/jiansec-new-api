package operation_setting

import (
	"strings"
	"sync/atomic"

	"github.com/MoeForge/moejs/engine"
	"github.com/QuantumNous/new-api/common"
)

const ConversationAuditPolicyOption = "conversation_audit_setting.policy"

type ConversationAuditRule struct {
	Name     string `json:"name"`
	Pattern  string `json:"pattern"`
	Category string `json:"category"`
}

type ConversationAuditPolicy struct {
	DefaultMode string                  `json:"default_mode"`
	Groups      map[string]string       `json:"groups"`
	Rules       []ConversationAuditRule `json:"rules"`
}

var activeConversationAuditPolicy atomic.Pointer[ConversationAuditPolicy]

func init() {
	activeConversationAuditPolicy.Store(&ConversationAuditPolicy{
		DefaultMode: "off", Groups: map[string]string{}, Rules: []ConversationAuditRule{},
	})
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

func validConversationAuditMode(mode string) bool {
	return mode == "off" || mode == "audit" || mode == "replace" || mode == "block"
}

func ParseConversationAuditPolicy(value string) (*ConversationAuditPolicy, error) {
	var policy ConversationAuditPolicy
	if err := common.UnmarshalJsonStr(value, &policy); err != nil || !validConversationAuditMode(policy.DefaultMode) {
		return nil, common.NewMessage("Invalid conversation audit policy")
	}
	if policy.Groups == nil {
		policy.Groups = map[string]string{}
	}
	for group, mode := range policy.Groups {
		if strings.TrimSpace(group) == "" || !validConversationAuditMode(mode) {
			return nil, common.NewMessage("Choose a valid sensitive data policy for each group")
		}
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
		if rule.Name == "" || names[rule.Name] || strings.TrimSpace(rule.Pattern) == "" ||
			(rule.Category != "custom" && rule.Category != "api_key") {
			return nil, common.NewMessage("Each sensitive data rule needs a unique name, category and pattern")
		}
		names[rule.Name] = true
		// request-redact accepts JavaScript patterns and a leading Go-style (?i).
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
