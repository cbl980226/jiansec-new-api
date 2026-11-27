package model

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The empty rule key holds the distinct location count for the category.
// Binary category keys keep administrator-supplied names distinct on all databases.
// Rule names have no length limit in existing policies, so only their digest is indexed.
type ConversationHit struct {
	RecordID  int64  `gorm:"primaryKey;autoIncrement:false"`
	Source    string `gorm:"size:16;primaryKey;index:idx_conv_hit_time,priority:1;index:idx_conv_hit_category,priority:1"`
	Category  []byte `gorm:"size:288;primaryKey;index:idx_conv_hit_category,priority:2"`
	RuleKey   string `gorm:"size:64;primaryKey"`
	RuleName  LongText
	HitCount  int
	CreatedAt int64  `gorm:"autoCreateTime:false;index:idx_conv_hit_time,priority:2;index:idx_conv_hit_category,priority:3"`
	RequestID string `gorm:"size:128;index"`
}

type hitCategory struct{ Source, Category string }

type ConversationRuleTypeStat struct {
	Category     string `json:"category"`
	RequestCount int    `json:"request_count"`
	HitCount     int    `json:"hit_count"`
	RuleCount    int    `json:"rule_count"`
}
type ConversationRuleStat struct {
	Name         string `json:"name"`
	RequestCount int    `json:"request_count"`
	HitCount     int    `json:"hit_count"`
}
type ConversationRuleRequest struct {
	RecordID           int64    `json:"record_id"`
	RequestID          string   `json:"request_id"`
	CreatedAt          int64    `json:"created_at"`
	Rules              []string `json:"rules" gorm:"-"`
	Sources            []string `json:"sources" gorm:"-"`
	HitCount           int      `json:"hit_count"`
	Title              string   `json:"title"`
	Username           string   `json:"username"`
	Group              string   `json:"group"`
	Model              string   `json:"model"`
	Action             string   `json:"action"`
	BodyExpired        bool     `json:"body_expired"`
	Tool               string   `json:"-"`
	HasOtherHitCapture bool     `json:"-"`
}
type ConversationRuleStats struct {
	RequestCount int                        `json:"request_count"`
	Types        []ConversationRuleTypeStat `json:"types"`
	Rules        []ConversationRuleStat     `json:"rules"`
	Requests     []ConversationRuleRequest  `json:"requests"`
	Total        int                        `json:"total"`
}

func writeConversationHits(tx *gorm.DB, record *ConversationRecord, source string, hits map[string]*types.ConversationRuleTypeHits) error {
	var rows []ConversationHit
	for category, counts := range hits {
		if counts == nil || counts.Count <= 0 {
			continue
		}
		row := ConversationHit{RecordID: record.ID, RequestID: record.RequestID, CreatedAt: record.CreatedAt,
			Source: source, Category: []byte(category), HitCount: counts.Count}
		rows = append(rows, row)
		for name, n := range counts.Rules {
			if name == "" || n <= 0 {
				continue
			}
			key := sha256.Sum256([]byte(name))
			row.RuleKey, row.RuleName, row.HitCount = hex.EncodeToString(key[:]), LongText(name), n
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(rows, 80).Error
}

func ListConversationRuleStats(ctx context.Context, source string, start, end int64, category string, configured map[string]bool, offset, limit int) (*ConversationRuleStats, error) {
	db := DB.WithContext(ctx)
	table := db.NamingStrategy.TableName("ConversationHit")
	// Keep one request per category, also for older installations with duplicate captures.
	newer := db.Table(table + " AS newer").Select("1").
		Where("newer.request_id = hit.request_id AND newer.source = hit.source AND newer.category = hit.category AND newer.rule_key = ''").
		Where("newer.created_at > hit.created_at OR (newer.created_at = hit.created_at AND newer.record_id > hit.record_id)")
	scope := db.Table(table + " AS hit")
	if source != "all" {
		scope = scope.Where("hit.source = ?", source)
	}
	if start > 0 {
		scope = scope.Where("hit.created_at >= ?", start)
	}
	if end >= 0 {
		scope = scope.Where("hit.created_at <= ?", end)
		newer = newer.Where("newer.created_at <= ?", end)
	}
	scope = scope.Where("(hit.request_id = '' OR NOT EXISTS (?))", newer).Session(&gorm.Session{})
	out := &ConversationRuleStats{Types: []ConversationRuleTypeStat{}, Rules: []ConversationRuleStat{}, Requests: []ConversationRuleRequest{}}
	// A legacy capture without a request ID is identified by its own record.
	const distinctRequests = "COUNT(DISTINCT NULLIF(hit.request_id, '')) + COUNT(DISTINCT CASE WHEN COALESCE(hit.request_id, '') = '' THEN hit.record_id END)"
	if err := scope.Select("hit.category, " + distinctRequests + " AS request_count, SUM(CASE WHEN hit.rule_key = '' THEN hit.hit_count ELSE 0 END) AS hit_count, COUNT(DISTINCT NULLIF(hit.rule_key, '')) AS rule_count").
		Group("hit.category").Scan(&out.Types).Error; err != nil {
		return nil, err
	}
	present := make(map[string]bool, len(out.Types))
	for _, t := range out.Types {
		present[t.Category] = true
		if t.Category == category {
			out.Total = t.RequestCount
		}
	}
	for name := range configured {
		if !present[name] {
			out.Types = append(out.Types, ConversationRuleTypeStat{Category: name})
		}
	}
	slices.SortFunc(out.Types, func(a, b ConversationRuleTypeStat) int {
		return cmp.Or(cmp.Compare(b.RequestCount, a.RequestCount), cmp.Compare(a.Category, b.Category))
	})
	if category == "" {
		err := scope.Where("hit.rule_key = ''").Select(distinctRequests).Scan(&out.RequestCount).Error
		return out, err
	}
	out.RequestCount = out.Total
	if out.Total == 0 {
		return out, nil
	}
	detail := scope.Where("hit.category = ?", []byte(category)).Session(&gorm.Session{})
	if source == "all" || source == "custom" {
		if err := detail.Where("hit.source = ? AND hit.rule_key <> ''", "custom").Select("MAX(hit.rule_name) AS name, COUNT(*) AS request_count, SUM(hit.hit_count) AS hit_count").
			Group("hit.rule_key").Scan(&out.Rules).Error; err != nil {
			return nil, err
		}
		slices.SortFunc(out.Rules, func(a, b ConversationRuleStat) int { return cmp.Compare(a.Name, b.Name) })
	}
	// Paginate logical requests after combining the category counts from their detectors.
	// Use one retained capture for opening the detail, also when historical captures repeat.
	perRequest := detail.Where("hit.rule_key = ''").
		Select("MAX(hit.record_id) AS record_id, SUM(hit.hit_count) AS hit_count").
		Group("hit.request_id, CASE WHEN COALESCE(hit.request_id, '') = '' THEN hit.record_id ELSE 0 END")
	records := db.NamingStrategy.TableName("ConversationRecord")
	otherCapture := db.Table(table + " AS other_hit").Select("1").
		Where("rec.request_id <> '' AND other_hit.request_id = rec.request_id AND other_hit.record_id <> rec.id AND other_hit.rule_key = ''")
	if err := db.Table("(?) AS matches", perRequest).Joins("JOIN "+records+" AS rec ON rec.id = matches.record_id").
		Select("matches.record_id, rec.request_id, rec.created_at, matches.hit_count, rec.username, rec.model, rec.tool, rec.privacy_hit_action AS action, rec.body_expired, EXISTS (?) AS has_other_hit_capture", otherCapture).
		Order("rec.created_at DESC, rec.id DESC").Offset(max(offset, 0)).Limit(max(1, min(limit, 100))).Scan(&out.Requests).Error; err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(out.Requests))
	byID := make(map[int64]*ConversationRuleRequest, len(out.Requests))
	for i := range out.Requests {
		row := &out.Requests[i]
		if row.Action == "" {
			row.Action = "unknown"
		}
		row.Rules = []string{}
		ids = append(ids, row.RecordID)
		byID[row.RecordID] = row
	}
	if len(ids) == 0 {
		return out, nil
	}
	var entries []ConversationHit
	page := db.Model(&ConversationRecord{}).Select("id", "request_id").Where("id IN ?", ids)
	if err := detail.Joins("JOIN (?) AS page ON page.id = hit.record_id OR (page.request_id <> '' AND page.request_id = hit.request_id)", page).
		Select("page.id AS record_id, hit.source, hit.rule_name").Scan(&entries).Error; err != nil {
		return nil, err
	}
	for _, entry := range entries {
		row := byID[entry.RecordID]
		if !slices.Contains(row.Sources, entry.Source) {
			row.Sources = append(row.Sources, entry.Source)
		}
		if entry.Source == "custom" && entry.RuleName != "" {
			row.Rules = append(row.Rules, string(entry.RuleName))
		}
	}
	for _, row := range byID {
		slices.Sort(row.Sources)
		slices.Sort(row.Rules)
	}
	coverage := make(map[int64]map[hitCategory]int, len(ids))
	var counts []struct {
		Source   string
		RecordID int64
		Category string
		HitCount int
	}
	if err := db.Model(&ConversationHit{}).Select("record_id, source, category, SUM(hit_count) AS hit_count").
		Where("record_id IN ? AND rule_key = ''", ids).Group("record_id, source, category").Scan(&counts).Error; err != nil {
		return nil, err
	}
	for _, v := range counts {
		if coverage[v.RecordID] == nil {
			coverage[v.RecordID] = map[hitCategory]int{}
		}
		coverage[v.RecordID][hitCategory{v.Source, v.Category}] = v.HitCount
	}
	// Only the current page needs titles. Never aggregate transcripts or persist excerpts.
	rows, err := db.Model(&ConversationBody{}).Select("record_id", "content").Where("record_id IN ?", ids).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var content struct {
			Input []types.ConversationPart `json:"input"`
			Audit *types.ConversationAudit `json:"audit"`
		}
		if err := common.Unmarshal(raw, &content); err != nil {
			return nil, err
		}
		row := byID[id]
		if content.Audit != nil {
			row.Group = content.Audit.Group
		}
		// Ranges on this body cannot verify private values found only in another capture.
		if !row.BodyExpired && !row.HasOtherHitCapture {
			row.Title = hitRequestTitle(row.Tool, content.Input, content.Audit, coverage[id])
		}
	}
	return out, rows.Err()
}

// Only use an excerpt when the retained input offsets cover the known user
// findings. An outbound conversion can expose a match the ingress never saw.
func verifiedHitValues(input []types.ConversationPart, audit *types.ConversationAudit, totals map[hitCategory]int) ([]string, bool) {
	if audit == nil || audit.InspectionFailed {
		return nil, false
	}
	type evidence struct{ category, rule string }
	type site struct{ part, start, end int }
	positions := map[hitCategory]map[site]bool{}
	rules := map[evidence]int{}
	passes := append([]types.ConversationAuditAttempt{{Findings: audit.Findings, OmittedFindings: audit.OmittedFindings}}, audit.Attempts...)
	sources := map[evidence]string{}
	for _, pass := range passes {
		if pass.OmittedFindings > 0 {
			return nil, false
		}
		for _, f := range pass.Findings {
			if f.Path == "reply" || strings.HasPrefix(f.Path, "reply/") {
				continue
			}
			k := evidence{statCategory(f.Category), f.Rule}
			source := audit.HitSource
			if source == "" {
				source = historicalHitSource(f)
			}
			if old, ok := sources[k]; ok && old != source {
				return nil, false
			}
			sources[k] = source
			if (f.Role == "" || f.Role == "user") && totals[hitCategory{source, k.category}] == 0 {
				return nil, false
			}
		}
	}
	var replacements []string
	values := map[string]bool{}
	for i, part := range input {
		if part.RangesTruncated {
			return nil, false
		}
		if len(part.Ranges) == 0 {
			continue
		}
		units := utf16.Encode([]rune(part.Text))
		for _, m := range part.Ranges {
			if m.Start < 0 || m.End <= m.Start || m.End > len(units) {
				return nil, false
			}
			k := evidence{statCategory(m.Category), m.Rule}
			cat := hitCategory{sources[k], k.category}
			if positions[cat] == nil {
				positions[cat] = map[site]bool{}
			}
			positions[cat][site{i, m.Start, m.End}] = true
			value := string(utf16.Decode(units[m.Start:m.End]))
			if !values[value] {
				values[value] = true
				replacements = append(replacements, value)
			}
			if part.Role == "user" {
				rules[k]++
			}
		}
	}
	for cat, n := range totals {
		if len(positions[cat]) < n {
			return nil, false
		}
	}
	for _, pass := range passes {
		observed := map[evidence]int{}
		for _, f := range pass.Findings {
			if f.Path == "reply" || strings.HasPrefix(f.Path, "reply/") || f.Role != "" && f.Role != "user" {
				continue
			}
			key := evidence{statCategory(f.Category), f.Rule}
			observed[key] += f.Count
			if f.Count <= 0 || observed[key] > rules[key] {
				return nil, false
			}
		}
	}
	return replacements, true
}

func hitRequestTitle(tool string, input []types.ConversationPart, audit *types.ConversationAudit, totals map[hitCategory]int) string {
	replacements, verified := verifiedHitValues(input, audit, totals)
	if !verified {
		return ""
	}
	// Also mask a known value if the excerpt repeats it outside a labelled field.
	// Prefer the longest literal when a shorter one is its prefix.
	slices.SortFunc(replacements, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	var pairs []string
	for _, value := range replacements {
		pairs = append(pairs, value, "[…]")
	}
	mask := strings.NewReplacer(pairs...)
	for i := len(input) - 1; i >= 0; i-- {
		part := input[i]
		if part.Role != "user" || part.Kind != "text" {
			continue
		}
		if part.Truncated || part.RangesTruncated || audit == nil {
			return ""
		}
		if len(part.Ranges) > 0 {
			units := utf16.Encode([]rune(part.Text))
			ranges := slices.Clone(part.Ranges)
			slices.SortFunc(ranges, func(a, b types.ConversationRange) int { return cmp.Compare(a.Start, b.Start) })
			var masked []uint16
			last := 0
			for _, match := range ranges {
				if match.Start < 0 || match.End <= match.Start || match.End > len(units) {
					return ""
				}
				if match.End <= last {
					continue
				}
				if match.Start >= last {
					masked = append(masked, units[last:match.Start]...)
					masked = append(masked, '[', '…', ']')
				}
				last = match.End
			}
			part.Text = string(utf16.Decode(append(masked, units[last:]...)))
		}
		part.Text = mask.Replace(part.Text)
		if title := conversationTitle(tool, []types.ConversationPart{part}); title != "" {
			return title
		}
	}
	return ""
}
