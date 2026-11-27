package model

import (
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
)

// Use only the evidence produced by the original detector. Loading today's
// policy or rerunning a model would change historical attribution.
func historicalHitSource(f types.ConversationAuditFinding) string {
	switch f.Source {
	case "astrlink_guard", "local_model":
		return "local_model"
	case "builtin", "custom":
		return f.Source
	case "":
	default:
		return ""
	}
	if strings.HasPrefix(f.Category, "custom:") || f.Category == "custom" {
		if f.Rule != "" {
			return "custom"
		}
		return ""
	}
	if f.Category == "api_key" {
		// Older enterprise rules were allowed both this category and this name.
		if f.Rule != "" && f.Rule != "api_key" {
			return "custom"
		}
		return ""
	}
	if f.Rule == f.Category && slices.Contains([]string{"email", "phone", "id_card", "bank_card", "password", "ipv4", "ipv6"}, f.Category) {
		return "builtin"
	}
	return ""
}

func statCategory(category string) string {
	if category == "ipv4" || category == "ipv6" {
		return "ip"
	}
	return category
}

type hitSourceCategory struct{ source, category string }

// Live requests carry counters from every inspector. Historical summaries
// may also identify aggregates incorrectly written by the earlier index.
func conversationHitCounts(content types.ConversationContent) (types.ConversationHitCounts, []hitSourceCategory) {
	a := content.Audit
	if a == nil {
		return nil, nil
	}
	if a.HitsBySource != nil || a.InspectionFailed {
		return a.HitsBySource, nil
	}
	type sample struct {
		pass      int
		ambiguous bool
		rules     map[string]int
	}
	buckets := map[hitSourceCategory]*sample{}
	passes := append([]types.ConversationAuditAttempt{{Findings: a.Findings, MatchedCategories: a.MatchedCategories, OmittedFindings: a.OmittedFindings}}, a.Attempts...)
	unknown := map[string]bool{}
	for pass, entry := range passes {
		if entry.OmittedFindings > 0 {
			if len(entry.MatchedCategories) == 0 {
				return nil, nil
			}
			for _, cat := range entry.MatchedCategories {
				unknown[statCategory(cat)] = true
			}
		}
		for _, f := range entry.Findings {
			if f.Path == "reply" || strings.HasPrefix(f.Path, "reply/") {
				continue
			}
			cat := statCategory(f.Category)
			from := historicalHitSource(f)
			if from == "" || f.Rule == "" || f.Count <= 0 {
				unknown[cat] = true
				continue
			}
			key := hitSourceCategory{from, cat}
			stage := pass * 3
			if strings.HasPrefix(f.Path, "egress/") {
				stage++
			} else if f.Path == "ingress" {
				stage += 2
			}
			b := buckets[key]
			if b == nil {
				b = &sample{pass: stage, rules: map[string]int{}}
				buckets[key] = b
			}
			// A bare egress stage from a legacy profile reports presence only.
			if b.pass != stage || f.Path == "egress" {
				b.ambiguous = true
			}
			b.rules[f.Rule] += f.Count
		}
	}
	out := types.ConversationHitCounts{}
	var unverified []hitSourceCategory
	for key, b := range buckets {
		cat := key.category
		if b.ambiguous || unknown[cat] {
			continue
		}
		count := 0
		for _, n := range b.rules {
			count += n
		}
		// Old profiles merged bare ingress findings across rules and profile
		// instances. Repeated observations cannot establish distinct sites.
		if b.pass%3 == 2 && count > 1 {
			unverified = append(unverified, key)
			continue
		}
		// Top-level egress findings can merge observations from multiple sends.
		// Only a singleton is exact when their original attempt is unknown.
		if b.pass == 1 && count > 1 && len(a.Attempts) != 1 {
			continue
		}
		// Different custom rules may match the exact same location. In that
		// case require complete original offsets and agreement with each rule.
		if len(b.rules) > 1 && !(key.source == "builtin" && cat == "ip") {
			if b.pass != 0 {
				continue
			}
			locations := map[[3]int]bool{}
			perRule := map[string]int{}
			complete := true
			for i, part := range content.Input {
				if part.RangesTruncated {
					complete = false
					break
				}
				limit := 0
				if len(part.Ranges) > 0 {
					limit = len(utf16.Encode([]rune(part.Text)))
				}
				for _, r := range part.Ranges {
					if _, belongs := b.rules[r.Rule]; !belongs || statCategory(r.Category) != cat {
						continue
					}
					if r.Start < 0 || r.End <= r.Start || r.End > limit {
						complete = false
						break
					}
					locations[[3]int{i, r.Start, r.End}] = true
					perRule[r.Rule]++
				}
			}
			for rule, n := range b.rules {
				if perRule[rule] != n {
					complete = false
				}
			}
			if !complete || len(perRule) != len(b.rules) {
				continue
			}
			count = len(locations)
		}
		if out[key.source] == nil {
			out[key.source] = map[string]*types.ConversationRuleTypeHits{}
		}
		hit := &types.ConversationRuleTypeHits{Count: count}
		if key.source == "custom" {
			hit.Rules = b.rules
		}
		out[key.source][cat] = hit
	}
	return out, unverified
}

// The original index had a boolean completion marker. An unset version also
// rechecks installations which already ran that index before named types and
// legacy ingress counts were repaired.
const conversationHitIndexVersion = 2

func backfillConversationHitStats(db *gorm.DB) error {
	for {
		done := false
		err := db.Transaction(func(tx *gorm.DB) error {
			var records []ConversationRecord
			err := lockForUpdate(tx).Select("id", "request_id", "created_at", "custom_rule_hits", "privacy_hit_categories").
				Where("hit_stats_version IS NULL OR hit_stats_version < ?", conversationHitIndexVersion).
				Order("id").Limit(32).Find(&records).Error
			if err != nil {
				return err
			}
			if len(records) == 0 {
				done = true
				return nil
			}
			ids := make([]int64, 0, len(records))
			var needBody []int64
			for _, r := range records {
				if r.PrivacyHitCategories != nil && *r.PrivacyHitCategories != 0 {
					needBody = append(needBody, r.ID)
				}
			}
			var bodies []ConversationBody
			if len(needBody) > 0 {
				if err := tx.Where("record_id IN ?", needBody).Find(&bodies).Error; err != nil {
					return err
				}
			}
			byID := make(map[int64]LongText, len(bodies))
			for _, b := range bodies {
				byID[b.RecordID] = b.Content
			}
			var namedIDs []int64
			for _, record := range records {
				ids = append(ids, record.ID)
				var savedCustom map[string]*types.ConversationRuleTypeHits
				if record.CustomRuleHits != nil {
					if err := common.UnmarshalJsonStr(string(*record.CustomRuleHits), &savedCustom); err != nil {
						return err
					}
					if err := writeConversationHits(tx, &record, "custom", savedCustom); err != nil {
						return err
					}
				}
				raw, ok := byID[record.ID]
				if !ok {
					continue
				}
				var content types.ConversationContent
				if err := common.UnmarshalJsonStr(string(raw), &content); err != nil {
					return err
				}
				if content.Audit != nil && *record.PrivacyHitCategories&namedCustomPrivacyHit == 0 && len(namedPrivacyCategories(content.Audit)) > 0 {
					namedIDs = append(namedIDs, record.ID)
				}
				counts, unverified := conversationHitCounts(content)
				for _, group := range unverified {
					if group.source == "custom" && savedCustom[group.category] != nil {
						continue
					}
					if err := tx.Where("record_id = ? AND source = ? AND category = ?", record.ID, group.source, []byte(group.category)).Delete(&ConversationHit{}).Error; err != nil {
						return err
					}
				}
				for source, hits := range counts {
					if source == "custom" {
						for category := range savedCustom {
							delete(hits, category)
						}
					}
					if err := writeConversationHits(tx, &record, source, hits); err != nil {
						return err
					}
				}
			}
			if len(namedIDs) > 0 {
				if err := tx.Model(&ConversationRecord{}).Where("id IN ?", namedIDs).
					UpdateColumn("privacy_hit_categories", gorm.Expr("privacy_hit_categories | ?", namedCustomPrivacyHit)).Error; err != nil {
					return err
				}
			}
			return tx.Model(&ConversationRecord{}).Where("id IN ?", ids).UpdateColumn("hit_stats_version", conversationHitIndexVersion).Error
		})
		if err != nil || done {
			return err
		}
	}
}
