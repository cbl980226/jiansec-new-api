package operation_setting

import (
	"net/netip"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/net/idna"
)

type ConversationAuditAllowlistEntry struct {
	Type  string `json:"type"`
	Value string `json:"value"`

	prefix netip.Prefix
}

type ConversationAuditAllowlist []ConversationAuditAllowlistEntry

func auditDomain(domain string) string {
	host, err := idna.Lookup.ToASCII(strings.TrimSuffix(domain, "."))
	if err != nil || len(host) == 0 || len(host) > 253 {
		return ""
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return ""
		}
	}
	return strings.ToLower(host)
}

func (list ConversationAuditAllowlist) normalize() error {
	invalid := common.NewMessage("Invalid conversation audit allowlist")
	if len(list) > 128 {
		return invalid
	}
	seen := make(map[[2]string]bool, len(list))
	for i := range list {
		entry := &list[i]
		switch entry.Type {
		case "exact":
			if strings.TrimSpace(entry.Value) == "" {
				return invalid
			}
		case "domain_suffix":
			entry.Value = auditDomain(strings.TrimPrefix(strings.TrimSpace(entry.Value), "."))
			if entry.Value == "" {
				return invalid
			}
		case "ip_cidr":
			prefix, err := netip.ParsePrefix(strings.TrimSpace(entry.Value))
			if err != nil {
				return invalid
			}
			entry.prefix = prefix.Masked()
			entry.Value = entry.prefix.String()
		default:
			return invalid
		}
		key := [2]string{entry.Type, entry.Value}
		if seen[key] {
			return invalid
		}
		seen[key] = true
	}
	return nil
}

// Match returns the first allowlist entry type that retains this particular
// detected span. Domains apply only to the hostname in an email or URL.
func (list ConversationAuditAllowlist) Match(category, value string) string {
	var host string
	var addr netip.Addr
	switch category {
	case "email":
		if at := strings.LastIndexByte(value, '@'); at >= 0 {
			host = auditDomain(value[at+1:])
		}
	case "url":
		raw := value
		if !strings.Contains(raw, "://") && !strings.HasPrefix(raw, "//") {
			raw = "//" + raw
		}
		if u, err := url.Parse(raw); err == nil {
			host = auditDomain(u.Hostname())
		}
	case "ip", "ipv4", "ipv6":
		addr, _ = netip.ParseAddr(value)
	}
	for _, entry := range list {
		switch entry.Type {
		case "exact":
			if value == entry.Value {
				return entry.Type
			}
		case "domain_suffix":
			if host == entry.Value || strings.HasSuffix(host, "."+entry.Value) {
				return entry.Type
			}
		case "ip_cidr":
			if entry.prefix.Contains(addr) {
				return entry.Type
			}
		}
	}
	return ""
}
