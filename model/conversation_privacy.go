package model

import (
	"context"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
)

// Bit positions are persisted. Append new categories without moving existing ones.
var privacyHitCategories = [...]string{"email", "phone", "id_card", "bank_card", "api_key", "ip", "password", "custom", "private_person", "private_address", "private_date", "account", "url", "common_secret"}

// Named enterprise types share one filter bit; their display names come from
// the audit envelope. Keep that bit separate from unknown or omitted evidence.
const namedCustomPrivacyHit int64 = 1 << 61
const unclassifiedPrivacyHit int64 = 1 << 62

func privacyCategoryBit(category string) int64 {
	if strings.HasPrefix(category, "custom:") {
		return namedCustomPrivacyHit
	}
	if category == "ipv4" || category == "ipv6" {
		category = "ip"
	}
	i := slices.Index(privacyHitCategories[:], category)
	if i < 0 {
		return unclassifiedPrivacyHit
	}
	return 1 << i
}

func (r *ConversationRecord) setPrivacyHit(audit *types.ConversationAudit) {
	var categories int64
	r.PrivacyHitCategories = &categories
	r.PrivacyHitMode, r.PrivacyHitAction = "", ""
	if !audit.HasFindings() {
		return
	}
	r.addPrivacyFindings(audit.MatchedCategories, audit.Findings, audit.OmittedFindings)
	for _, attempt := range audit.Attempts {
		r.addPrivacyFindings(attempt.MatchedCategories, attempt.Findings, attempt.OmittedFindings)
	}
	if categories != 0 {
		r.PrivacyHitMode = audit.Mode
		if r.PrivacyHitAction == "" {
			r.PrivacyHitAction = "unknown"
		}
	}
}

func (r *ConversationRecord) addPrivacyFindings(categories []string, findings []types.ConversationAuditFinding, omitted int) {
	for _, category := range categories {
		*r.PrivacyHitCategories |= privacyCategoryBit(category)
	}
	// Historical evidence may lack categories for findings beyond its detail limit.
	if len(categories) == 0 && omitted > 0 {
		*r.PrivacyHitCategories |= unclassifiedPrivacyHit
	}
	for _, finding := range findings {
		*r.PrivacyHitCategories |= privacyCategoryBit(finding.Category)
		action := finding.Action
		switch action {
		case "observed", "replaced", "blocked":
		default:
			action = "unknown"
		}
		switch {
		case r.PrivacyHitAction == "":
			r.PrivacyHitAction = action
		case r.PrivacyHitAction == "unknown" || action == "unknown":
			r.PrivacyHitAction = "unknown"
		case r.PrivacyHitAction != action:
			r.PrivacyHitAction = "mixed"
		}
	}
}

// NULL marks a pre-index record. Commit each batch independently so retries
// skip completed rows, including retained requests with no audit at all.
func backfillConversationPrivacyHits(db *gorm.DB) error {
	const batchSize = 32 // A retained body can be up to 2 MiB.
	for {
		var ids []int64
		if err := db.Model(&ConversationRecord{}).Where("privacy_hit_categories IS NULL").
			Order("id").Limit(batchSize).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			var bodies []ConversationBody
			if err := tx.Where("record_id IN ?", ids).Find(&bodies).Error; err != nil {
				return err
			}
			for _, body := range bodies {
				var metadata struct {
					Audit *types.ConversationAudit `json:"audit"`
				}
				if err := common.UnmarshalJsonStr(string(body.Content), &metadata); err != nil {
					return err
				}
				var index ConversationRecord
				index.setPrivacyHit(metadata.Audit)
				if *index.PrivacyHitCategories == 0 {
					continue
				}
				if err := tx.Model(&ConversationRecord{}).Where("id = ? AND privacy_hit_categories IS NULL", body.RecordID).
					Select("privacy_hit_categories", "privacy_hit_mode", "privacy_hit_action").Updates(&index).Error; err != nil {
					return err
				}
			}
			return tx.Model(&ConversationRecord{}).Where("id IN ? AND privacy_hit_categories IS NULL", ids).
				UpdateColumn("privacy_hit_categories", 0).Error
		}); err != nil {
			return err
		}
	}
}

type ConversationPrivacyFilter struct {
	Username       string `form:"username" binding:"max=64"`
	StartTimestamp int64  `form:"start_timestamp" binding:"gte=0"`
	EndTimestamp   int64  `form:"end_timestamp" binding:"gte=0"`
	Mode           string `form:"mode" binding:"omitempty,oneof=off audit block replace"`
	Category       string `form:"category" binding:"omitempty,oneof=email phone id_card bank_card api_key ip password custom private_person private_address private_date account url common_secret"`
}

type ConversationPrivacyHit struct {
	ConversationSummary
	Mode       string   `json:"mode"`
	Action     string   `json:"action"`
	Categories []string `json:"categories"`
	Rules      []string `json:"rules"`
}

func ListConversationPrivacyHits(ctx context.Context, filter ConversationPrivacyFilter, offset, limit int) ([]ConversationPrivacyHit, int64, error) {
	query := DB.WithContext(ctx).Model(&ConversationRecord{}).Where("privacy_hit_categories > ?", 0)
	if filter.Mode != "" {
		query = query.Where("privacy_hit_mode = ?", filter.Mode)
	}
	if filter.Username != "" {
		query = query.Where("username = ?", filter.Username)
	}
	if filter.StartTimestamp > 0 {
		query = query.Where("created_at >= ?", filter.StartTimestamp)
	}
	if filter.EndTimestamp > 0 {
		query = query.Where("created_at <= ?", filter.EndTimestamp)
	}
	if filter.Category != "" {
		mask := privacyCategoryBit(filter.Category)
		if filter.Category == "custom" {
			mask |= namedCustomPrivacyHit
		}
		query = query.Where("(privacy_hit_categories & ?) <> 0", mask)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var records []ConversationRecord
	if err := query.Order("created_at DESC, id DESC").Offset(max(0, offset)).Limit(max(1, min(100, limit))).Find(&records).Error; err != nil {
		return nil, 0, err
	}
	summaries, err := summarizeConversationRecords(ctx, records)
	if err != nil {
		return nil, 0, err
	}
	hits := make([]ConversationPrivacyHit, len(summaries))
	ids := make([]int64, len(summaries))
	byID := make(map[int64]int, len(summaries))
	for i, summary := range summaries {
		ids[i], byID[summary.ID] = summary.ID, i
		categories := make([]string, 0, len(privacyHitCategories))
		for j, name := range privacyHitCategories {
			if *summary.PrivacyHitCategories&(1<<j) != 0 {
				categories = append(categories, name)
			}
		}
		hits[i] = ConversationPrivacyHit{ConversationSummary: summary, Mode: summary.PrivacyHitMode, Action: summary.PrivacyHitAction, Categories: categories, Rules: []string{}}
	}
	if len(ids) == 0 {
		return hits, total, nil
	}
	// The same evidence is present in historical and body-expired records.
	// Stream one bounded body at a time to avoid buffering a page of transcripts.
	rows, err := DB.WithContext(ctx).Model(&ConversationBody{}).Select("record_id, content").Where("record_id IN ?", ids).Rows()
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, 0, err
		}
		var content struct {
			Audit *types.ConversationAudit `json:"audit"`
		}
		if err := common.Unmarshal(raw, &content); err != nil {
			return nil, 0, err
		}
		if content.Audit != nil {
			hit := &hits[byID[id]]
			hit.Rules = content.Audit.RuleNames()
			hit.Categories = append(hit.Categories, namedPrivacyCategories(content.Audit)...)
		}
	}
	return hits, total, rows.Err()
}

func namedPrivacyCategories(audit *types.ConversationAudit) []string {
	var names []string
	add := func(category string) {
		if strings.HasPrefix(category, "custom:") && !slices.Contains(names, category) {
			names = append(names, category)
		}
	}
	for _, category := range audit.MatchedCategories {
		add(category)
	}
	for _, finding := range audit.Findings {
		add(finding.Category)
	}
	for _, attempt := range audit.Attempts {
		for _, category := range attempt.MatchedCategories {
			add(category)
		}
		for _, finding := range attempt.Findings {
			add(finding.Category)
		}
	}
	return names
}

type ConversationPrivacyHitLocation struct {
	RecordID int64 `json:"record_id"`
	Ordinal  int64 `json:"ordinal"`
}

// Ordinals count every retained request in the same order as ListConversationSession.
// Stream only IDs and indexed modes so navigation never loads the session's bodies.
func ListSessionPrivacyHits(ctx context.Context, key string) ([]ConversationPrivacyHitLocation, error) {
	query, err := conversationSessionRecords(ctx, key)
	if err != nil {
		return nil, err
	}
	rows, err := query.Select("id, COALESCE(privacy_hit_mode, '')").Order("created_at ASC, id ASC").Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ConversationPrivacyHitLocation, 0)
	var ordinal int64
	for rows.Next() {
		var id int64
		var mode string
		if err := rows.Scan(&id, &mode); err != nil {
			return nil, err
		}
		ordinal++
		if mode != "" {
			items = append(items, ConversationPrivacyHitLocation{RecordID: id, Ordinal: ordinal})
		}
	}
	return items, rows.Err()
}
