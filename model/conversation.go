package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type ConversationRecord struct {
	ID              int64  `json:"id" gorm:"primaryKey"`
	RequestID       string `json:"request_id" gorm:"size:128;index"`
	UserID          int    `json:"user_id" gorm:"index:idx_conversation_user_time,priority:1"`
	Username        string `json:"username" gorm:"size:64"`
	TokenID         int    `json:"token_id"`
	TokenName       string `json:"token_name" gorm:"size:255"`
	CreatedAt       int64  `json:"created_at" gorm:"autoCreateTime;index;index:idx_conversation_user_time,priority:2;index:idx_conversation_session_time,priority:2"`
	Model           string `json:"model" gorm:"size:255"`
	Tool            string `json:"tool" gorm:"size:255"`
	SessionID       string `json:"session_id" gorm:"size:255"`
	ConversationKey string `json:"conversation_key" gorm:"size:64;index:idx_conversation_session_time,priority:1"`
	Protocol        string `json:"protocol" gorm:"size:64"`
	StatusCode      int    `json:"status_code"`
	ResponseStatus  string `json:"response_status" gorm:"size:32"`
	Stream          bool   `json:"stream"`
	Truncated       bool   `json:"truncated"`
	CaptureError    string `json:"capture_error" gorm:"size:64"`
}

type ConversationSummary struct {
	ConversationRecord
	Title        string   `json:"title"`
	RequestCount int64    `json:"request_count"`
	Models       []string `json:"models"`
}

type ConversationBody struct {
	RecordID int64    `gorm:"primaryKey;autoIncrement:false"`
	Content  LongText `gorm:"not null"`
}

type ConversationDetail struct {
	ConversationRecord
	types.ConversationContent
}

type ConversationFilter struct {
	UserID         int    `form:"user_id" binding:"gte=0"`
	StartTimestamp int64  `form:"start_timestamp" binding:"gte=0"`
	EndTimestamp   int64  `form:"end_timestamp" binding:"gte=0"`
	Model          string `form:"model" binding:"max=255"`
	Tool           string `form:"tool" binding:"max=255"`
}

func ListConversationRecords(ctx context.Context, filter ConversationFilter, offset, limit int) ([]ConversationSummary, int64, error) {
	table := DB.NamingStrategy.TableName("ConversationRecord")
	// Select one latest anchor per reliable conversation before counting or
	// paging. Missing session identities always remain independent requests.
	newer := DB.Table(table + " AS newer").Select("1").Where(
		"newer.conversation_key = listed.conversation_key AND newer.user_id = listed.user_id AND newer.tool = listed.tool AND newer.session_id = listed.session_id",
	).Where("newer.created_at > listed.created_at OR (newer.created_at = listed.created_at AND newer.id > listed.id)")
	query := DB.WithContext(ctx).Model(&ConversationRecord{}).Table(table+" AS listed").Where(
		"listed.conversation_key = ? OR listed.session_id = ? OR NOT EXISTS (?)", "", "", newer,
	)
	if filter != (ConversationFilter{}) {
		matching := DB.Table(table+" AS matched").Select("1").Where(
			"matched.id = listed.id OR (listed.conversation_key <> ? AND listed.session_id <> ? AND matched.conversation_key = listed.conversation_key AND matched.user_id = listed.user_id AND matched.tool = listed.tool AND matched.session_id = listed.session_id)", "", "",
		)
		if filter.UserID > 0 {
			matching = matching.Where("matched.user_id = ?", filter.UserID)
		}
		if filter.StartTimestamp > 0 {
			matching = matching.Where("matched.created_at >= ?", filter.StartTimestamp)
		}
		if filter.EndTimestamp > 0 {
			matching = matching.Where("matched.created_at <= ?", filter.EndTimestamp)
		}
		if filter.Model != "" {
			matching = matching.Where("matched.model = ?", filter.Model)
		}
		if filter.Tool != "" {
			matching = matching.Where("matched.tool = ?", filter.Tool)
		}
		query = query.Where("EXISTS (?)", matching)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var anchors []ConversationRecord
	if err := query.Select("listed.*").Order("listed.created_at DESC, listed.id DESC").Offset(max(offset, 0)).Limit(max(1, min(limit, 100))).Find(&anchors).Error; err != nil {
		return nil, 0, err
	}
	items := make([]ConversationSummary, len(anchors))
	if len(anchors) == 0 {
		return items, total, nil
	}

	type groupIdentity struct {
		Key       string
		UserID    int
		Tool      string
		SessionID string
		RecordID  int64
	}
	byGroup := make(map[groupIdentity]int, len(anchors))
	scope := DB.Where("1 = 0")
	for i, record := range anchors {
		identity := groupIdentity{Key: record.ConversationKey, UserID: record.UserID, Tool: record.Tool, SessionID: record.SessionID}
		if record.ConversationKey == "" || record.SessionID == "" {
			identity.RecordID = record.ID
			scope = scope.Or("id = ?", record.ID)
		} else {
			scope = scope.Or("conversation_key = ? AND user_id = ? AND tool = ? AND session_id = ?", record.ConversationKey, record.UserID, record.Tool, record.SessionID)
		}
		byGroup[identity] = i
		items[i] = ConversationSummary{ConversationRecord: record, Models: []string{}}
	}
	// Statistics use all retained calls in the selected conversations. A model
	// or time filter determines which conversations match, not their titles or
	// complete call/model counts.
	var groups []struct {
		ConversationKey string
		UserID          int
		Tool            string
		SessionID       string
		StandaloneID    int64
		Model           string
		RequestCount    int64
	}
	standalone := "CASE WHEN conversation_key = '' OR session_id = '' THEN id ELSE 0 END"
	if err := DB.WithContext(ctx).Model(&ConversationRecord{}).Where(scope).
		Select("conversation_key, user_id, tool, session_id, " + standalone + " AS standalone_id, model, COUNT(*) AS request_count").
		Group("conversation_key, user_id, tool, session_id, model, " + standalone).
		Order("model ASC").Scan(&groups).Error; err != nil {
		return nil, 0, err
	}
	for _, group := range groups {
		identity := groupIdentity{Key: group.ConversationKey, UserID: group.UserID, Tool: group.Tool, SessionID: group.SessionID, RecordID: group.StandaloneID}
		i, ok := byGroup[identity]
		if !ok {
			continue
		}
		items[i].RequestCount += group.RequestCount
		if group.Model != "" {
			items[i].Models = append(items[i].Models, group.Model)
		}
	}
	for i := range items {
		title, err := loadConversationTitle(ctx, items[i].ConversationRecord)
		if err != nil {
			return nil, 0, err
		}
		items[i].Title = title
	}
	return items, total, nil
}

// loadConversationTitle reads bounded batches in chronological order. It keeps
// looking through context-only calls without loading a whole session's bodies.
func loadConversationTitle(ctx context.Context, anchor ConversationRecord) (string, error) {
	var createdAt, id int64
	for {
		query := DB.WithContext(ctx).Model(&ConversationRecord{}).Select("id, created_at")
		if anchor.ConversationKey == "" || anchor.SessionID == "" {
			query = query.Where("id = ?", anchor.ID)
		} else {
			query = query.Where("conversation_key = ? AND user_id = ? AND tool = ? AND session_id = ?", anchor.ConversationKey, anchor.UserID, anchor.Tool, anchor.SessionID)
		}
		if id > 0 {
			query = query.Where("created_at > ? OR (created_at = ? AND id > ?)", createdAt, createdAt, id)
		}
		var records []ConversationRecord
		if err := query.Order("created_at ASC, id ASC").Limit(8).Find(&records).Error; err != nil {
			return "", err
		}
		if len(records) == 0 {
			return "", nil
		}
		ids := make([]int64, len(records))
		for i := range records {
			ids[i] = records[i].ID
		}
		var bodies []ConversationBody
		if err := DB.WithContext(ctx).Where("record_id IN ?", ids).Find(&bodies).Error; err != nil {
			return "", err
		}
		byID := make(map[int64]LongText, len(bodies))
		for _, body := range bodies {
			byID[body.RecordID] = body.Content
		}
		for _, record := range records {
			body, ok := byID[record.ID]
			if !ok {
				return "", errors.New("conversation body unavailable")
			}
			var content types.ConversationContent
			if err := common.UnmarshalJsonStr(string(body), &content); err != nil {
				return "", err
			}
			if anchor.ConversationKey != "" && (content.Purpose == "title" || content.Purpose == "compact") {
				continue
			}
			if title := conversationTitle(content.Input); title != "" {
				return title, nil
			}
		}
		last := records[len(records)-1]
		createdAt, id = last.CreatedAt, last.ID
	}
}

// conversationTitle uses the user's own words, excluding agent-provided context.
func conversationTitle(parts []types.ConversationPart) string {
	for _, part := range parts {
		if part.Role != "user" || part.Kind != "text" {
			continue
		}
		text := strings.TrimSpace(part.Text)
		if text == "" || strings.HasPrefix(text, "<environment_context>") || strings.HasPrefix(text, "<system-reminder>") || strings.HasPrefix(text, "# AGENTS.md") || text == "[image]" {
			continue
		}
		text = strings.Join(strings.Fields(text), " ")
		characters := []rune(text)
		if len(characters) > 160 {
			return string(characters[:160])
		}
		return text
	}
	return ""
}

func ListConversationModels(ctx context.Context) ([]string, error) {
	models := make([]string, 0)
	err := DB.WithContext(ctx).Model(&ConversationRecord{}).Where("model <> ?", "").Distinct("model").Order("model ASC").Pluck("model", &models).Error
	return models, err
}

func GetConversationRecord(ctx context.Context, id int64) (*ConversationDetail, error) {
	var detail ConversationDetail
	if err := DB.WithContext(ctx).First(&detail.ConversationRecord, id).Error; err != nil {
		return nil, err
	}
	var body ConversationBody
	if err := DB.WithContext(ctx).First(&body, "record_id = ?", id).Error; err != nil {
		return nil, err
	}
	if err := common.UnmarshalJsonStr(string(body.Content), &detail.ConversationContent); err != nil {
		return nil, err
	}
	return &detail, nil
}

func ListConversationSession(ctx context.Context, key string, offset, limit int) ([]ConversationDetail, int64, error) {
	var anchor ConversationRecord
	if err := DB.WithContext(ctx).Where("conversation_key = ? AND session_id <> ?", key, "").First(&anchor).Error; err != nil {
		return nil, 0, err
	}
	// The server-generated key is also constrained by its stored owner, tool
	// and session, so a supplied key never expands the grouping boundary.
	query := DB.WithContext(ctx).Model(&ConversationRecord{}).Where(
		"conversation_key = ? AND user_id = ? AND tool = ? AND session_id = ?",
		key, anchor.UserID, anchor.Tool, anchor.SessionID,
	)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var records []ConversationRecord
	if err := query.Order("created_at ASC, id ASC").Offset(max(offset, 0)).Limit(max(1, min(limit, 100))).Find(&records).Error; err != nil {
		return nil, 0, err
	}
	items := make([]ConversationDetail, 0, len(records))
	if len(records) == 0 {
		return items, total, nil
	}
	ids := make([]int64, len(records))
	for i := range records {
		ids[i] = records[i].ID
	}
	var bodies []ConversationBody
	if err := DB.WithContext(ctx).Where("record_id IN ?", ids).Find(&bodies).Error; err != nil {
		return nil, 0, err
	}
	byID := make(map[int64]LongText, len(bodies))
	for _, body := range bodies {
		byID[body.RecordID] = body.Content
	}
	for _, record := range records {
		body, ok := byID[record.ID]
		if !ok {
			return nil, 0, errors.New("conversation body unavailable")
		}
		detail := ConversationDetail{ConversationRecord: record}
		if err := common.UnmarshalJsonStr(string(body), &detail.ConversationContent); err != nil {
			return nil, 0, err
		}
		items = append(items, detail)
	}
	return items, total, nil
}

func CountExpiredConversations(ctx context.Context, before int64) (int64, error) {
	var total int64
	err := DB.WithContext(ctx).Model(&ConversationRecord{}).Where("created_at < ?", before).Count(&total).Error
	return total, err
}

func DeleteExpiredConversationsBatch(ctx context.Context, before int64, batchSize int) (int64, error) {
	var deleted int64
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []int64
		if err := tx.Model(&ConversationRecord{}).Where("created_at < ?", before).
			Order("id ASC").Limit(max(1, min(batchSize, 500))).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("record_id IN ?", ids).Delete(&ConversationBody{}).Error; err != nil {
			return err
		}
		result := tx.Where("id IN ?", ids).Delete(&ConversationRecord{})
		deleted = result.RowsAffected
		return result.Error
	})
	return deleted, err
}

// CreateConversationRecord commits metadata and its bounded body atomically.
func CreateConversationRecord(record *ConversationRecord, content types.ConversationContent) error {
	if record == nil || record.UserID <= 0 {
		return errors.New("invalid conversation owner")
	}
	if content.Input == nil {
		content.Input = []types.ConversationPart{}
	}
	if content.Output == nil {
		content.Output = []types.ConversationPart{}
	}
	encoded, err := common.Marshal(content)
	if err != nil {
		return err
	}
	// The capture boundary applies 64 KiB per direction; this limit also bounds
	// JSON escaping and part metadata before they reach the database.
	if len(encoded) > 2*1024*1024 {
		return errors.New("conversation body exceeds storage limit")
	}
	record.ConversationKey = ""
	if record.SessionID != "" {
		identity, err := common.Marshal([]string{strconv.Itoa(record.UserID), record.Tool, record.SessionID})
		if err != nil {
			return err
		}
		digest := sha256.Sum256(identity)
		record.ConversationKey = hex.EncodeToString(digest[:])
	}
	// A failed INSERT must not print retained content, including when the
	// deployment enables GORM debug SQL. The capture boundary reports a safe
	// request reference and stage through the existing notification mechanism.
	return DB.Session(&gorm.Session{Logger: DB.Logger.LogMode(logger.Silent)}).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(record).Error; err != nil {
			return err
		}
		return tx.Create(&ConversationBody{RecordID: record.ID, Content: LongText(encoded)}).Error
	})
}
