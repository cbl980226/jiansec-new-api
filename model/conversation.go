package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type ConversationRecord struct {
	ID                   int64     `json:"id" gorm:"primaryKey"`
	RequestID            string    `json:"request_id" gorm:"size:128;index"`
	UserID               int       `json:"user_id" gorm:"index:idx_conversation_user_time,priority:1"`
	Username             string    `json:"username" gorm:"size:64"`
	TokenID              int       `json:"token_id"`
	TokenName            string    `json:"token_name" gorm:"size:255"`
	CreatedAt            int64     `json:"created_at" gorm:"autoCreateTime;index;index:idx_conversation_user_time,priority:2;index:idx_conversation_session_time,priority:2;index:idx_conversation_privacy_time,priority:2"`
	Model                string    `json:"model" gorm:"size:255"`
	Tool                 string    `json:"tool" gorm:"size:255"`
	SessionID            string    `json:"session_id" gorm:"size:255"`
	ConversationKey      string    `json:"conversation_key" gorm:"size:64;index:idx_conversation_session_time,priority:1"`
	Protocol             string    `json:"protocol" gorm:"size:64"`
	StatusCode           int       `json:"status_code"`
	ResponseStatus       string    `json:"response_status" gorm:"size:32"`
	Stream               bool      `json:"stream"`
	Truncated            bool      `json:"truncated"`
	CaptureError         string    `json:"capture_error" gorm:"size:64"`
	BodyExpired          bool      `json:"body_expired,omitempty"`
	PrivacyHitCategories *int64    `json:"-" gorm:"index"`
	HitStatsVersion      int       `json:"-" gorm:"index"`
	CustomRuleHits       *LongText `json:"-"`
	PrivacyHitMode       string    `json:"-" gorm:"size:8;index:idx_conversation_privacy_time,priority:1"`
	PrivacyHitAction     string    `json:"-" gorm:"size:8"`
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

func migrateConversationRetention(db *gorm.DB) error {
	// Seed the periods before altering the table. An existing capture installation
	// without an explicit option operated with the former 90-day default.
	existing := db.Migrator().HasTable(&ConversationRecord{})
	if err := db.Transaction(func(tx *gorm.DB) error {
		recordDays := operation_setting.DefaultConversationRetentionDays
		if existing {
			recordDays = 90
		}
		record := Option{Key: operation_setting.ConversationRetentionDaysOptionKey}
		saved := tx.Where(&record).Attrs(Option{Value: strconv.Itoa(recordDays)}).FirstOrCreate(&record)
		if saved.Error != nil {
			return saved.Error
		}
		bodyDays := strconv.Itoa(operation_setting.DefaultConversationBodyRetentionDays)
		if existing || saved.RowsAffected == 0 {
			bodyDays = record.Value
		}
		body := Option{Key: operation_setting.ConversationBodyRetentionDaysOptionKey}
		return tx.Where(&body).Attrs(Option{Value: bodyDays}).FirstOrCreate(&body).Error
	}); err != nil {
		return err
	}
	if err := db.AutoMigrate(&ConversationRecord{}, &ConversationBody{}, &ConversationHit{}); err != nil {
		return err
	}
	if err := backfillConversationPrivacyHits(db); err != nil {
		return err
	}
	return backfillConversationHitStats(db)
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
	items, err := summarizeConversationRecords(ctx, anchors)
	return items, total, err
}

// summarizeConversationRecords resolves the full retained session for each
// listed request, including when several privacy hits share one session.
func summarizeConversationRecords(ctx context.Context, anchors []ConversationRecord) ([]ConversationSummary, error) {
	items := make([]ConversationSummary, len(anchors))
	if len(anchors) == 0 {
		return items, nil
	}

	type groupIdentity struct {
		Key       string
		UserID    int
		Tool      string
		SessionID string
		RecordID  int64
	}
	byGroup := make(map[groupIdentity][]int, len(anchors))
	scope := DB.Where("1 = 0")
	for i, record := range anchors {
		identity := groupIdentity{Key: record.ConversationKey, UserID: record.UserID, Tool: record.Tool, SessionID: record.SessionID}
		if record.ConversationKey == "" || record.SessionID == "" {
			identity.RecordID = record.ID
		}
		if len(byGroup[identity]) == 0 {
			if identity.RecordID != 0 {
				scope = scope.Or("id = ?", record.ID)
			} else {
				scope = scope.Or("conversation_key = ? AND user_id = ? AND tool = ? AND session_id = ?", record.ConversationKey, record.UserID, record.Tool, record.SessionID)
			}
		}
		byGroup[identity] = append(byGroup[identity], i)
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
		return nil, err
	}
	for _, group := range groups {
		identity := groupIdentity{Key: group.ConversationKey, UserID: group.UserID, Tool: group.Tool, SessionID: group.SessionID, RecordID: group.StandaloneID}
		for _, i := range byGroup[identity] {
			items[i].RequestCount += group.RequestCount
			if group.Model != "" {
				items[i].Models = append(items[i].Models, group.Model)
			}
		}
	}
	standaloneIndexes := make(map[int64]int)
	for identity, indexes := range byGroup {
		anchor := anchors[indexes[0]]
		if identity.RecordID != 0 {
			if !anchor.BodyExpired {
				standaloneIndexes[anchor.ID] = indexes[0]
			}
			continue
		}
		title, err := loadSessionTitle(ctx, anchor)
		if err != nil {
			return nil, err
		}
		for _, i := range indexes {
			items[i].Title = title
		}
	}
	if err := loadStandaloneTitles(ctx, items, standaloneIndexes); err != nil {
		return nil, err
	}
	return items, nil
}

// Read one body at a time while filling titles for the current page. A record
// cleaned up or expired since the list query no longer supplies a title.
func loadStandaloneTitles(ctx context.Context, items []ConversationSummary, indexes map[int64]int) error {
	if len(indexes) == 0 {
		return nil
	}
	records := DB.NamingStrategy.TableName("ConversationRecord")
	bodies := DB.NamingStrategy.TableName("ConversationBody")
	rows, err := DB.WithContext(ctx).Table(records+" AS r").Select("r.id, b.content").
		Joins("LEFT JOIN "+bodies+" AS b ON b.record_id = r.id").
		Where("r.id IN ?", slices.Collect(maps.Keys(indexes))).
		Where("r.body_expired IS NULL OR r.body_expired = ?", false).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var body *string
		if err := rows.Scan(&id, &body); err != nil {
			return err
		}
		if body == nil {
			return errors.New("conversation body unavailable")
		}
		item := &items[indexes[id]]
		item.Title, err = item.titleFromBody(*body)
		if err != nil {
			return err
		}
	}
	return rows.Err()
}

// loadSessionTitle reads bounded batches in chronological order. It keeps
// looking through context-only calls without loading a whole session's bodies.
func loadSessionTitle(ctx context.Context, anchor ConversationRecord) (string, error) {
	var createdAt, id int64
	for {
		query := DB.WithContext(ctx).Model(&ConversationRecord{}).Select("id, created_at").
			Where("body_expired IS NULL OR body_expired = ?", false).
			Where("conversation_key = ? AND user_id = ? AND tool = ? AND session_id = ?", anchor.ConversationKey, anchor.UserID, anchor.Tool, anchor.SessionID)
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
			title, err := anchor.titleFromBody(string(body))
			if err != nil || title != "" {
				return title, err
			}
		}
		last := records[len(records)-1]
		createdAt, id = last.CreatedAt, last.ID
	}
}

func (record ConversationRecord) titleFromBody(body string) (string, error) {
	var content types.ConversationContent
	if err := common.UnmarshalJsonStr(body, &content); err != nil {
		return "", err
	}
	if record.ConversationKey != "" && (content.Purpose == "title" || content.Purpose == "compact") {
		return "", nil
	}
	return conversationTitle(record.Tool, content.Input), nil
}

var codexDesktopImageResult = regexp.MustCompile(`^\[From the result of view_image \(tool call [^()\s]+\):\]$`)

// codexDesktopTitleText extracts the prompt when the desktop client combines
// workspace instructions, environment context and user text in one message.
func codexDesktopTitleText(source string, following []types.ConversationPart) string {
	text := source
	if len(following) > 0 && following[0].Role == "user" && following[0].Kind == "media" && codexDesktopImageResult.MatchString(text) {
		return ""
	}
	header, body, _ := strings.Cut(text, "\n")
	header = strings.TrimSpace(header)
	if (header == "# AGENTS.md instructions" || strings.HasPrefix(header, "# AGENTS.md instructions for ")) && strings.HasPrefix(strings.TrimSpace(body), "<INSTRUCTIONS>") {
		_, tail, _ := strings.Cut(body, "</INSTRUCTIONS>")
		text = strings.TrimSpace(tail)
	}
	if strings.HasPrefix(text, "<environment_context>") {
		_, tail, _ := strings.Cut(text, "</environment_context>")
		text = strings.TrimSpace(tail)
	}
	const titleInstructions = "You are a helpful assistant. You will be presented with a user prompt, and your job is to provide a short title for a task that will be created from that prompt."
	if strings.HasPrefix(text, titleInstructions) {
		if _, prompt, ok := strings.Cut(text, "\n\nUser prompt:\n"); ok {
			return strings.TrimSpace(prompt)
		}
		return source
	}
	return text
}

// conversationTitle uses the user's own words, excluding agent-provided context.
func conversationTitle(tool string, parts []types.ConversationPart) string {
	for i, part := range parts {
		if part.Role != "user" || part.Kind != "text" {
			continue
		}
		text := strings.TrimSpace(part.Text)
		if strings.EqualFold(tool, "Codex Desktop") {
			text = codexDesktopTitleText(text, parts[i+1:])
		}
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

func conversationSessionRecords(ctx context.Context, key string) (*gorm.DB, error) {
	var anchor ConversationRecord
	if err := DB.WithContext(ctx).Where("conversation_key = ? AND session_id <> ?", key, "").First(&anchor).Error; err != nil {
		return nil, err
	}
	// The server-generated key is also constrained by its stored owner, tool
	// and session, so a supplied key never expands the grouping boundary.
	return DB.WithContext(ctx).Model(&ConversationRecord{}).Where(
		"conversation_key = ? AND user_id = ? AND tool = ? AND session_id = ?",
		key, anchor.UserID, anchor.Tool, anchor.SessionID,
	), nil
}

func ListConversationSession(ctx context.Context, key string, offset, limit int) ([]ConversationDetail, int64, error) {
	query, err := conversationSessionRecords(ctx, key)
	if err != nil {
		return nil, 0, err
	}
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
	return CountConversationCleanupTargets(ctx, before, 0)
}

// ConversationCleanup is the persisted scope of a background deletion. Jobs
// queued before manual selection was available use an empty Scope and a cutoff.
type ConversationCleanup struct {
	Scope               string  `json:"scope,omitempty"`
	BeforeTimestamp     int64   `json:"before_timestamp,omitempty"`
	BodyBeforeTimestamp int64   `json:"body_before_timestamp,omitempty"`
	RecordIDs           []int64 `json:"record_ids,omitempty"`
	MaxRecordID         int64   `json:"max_record_id,omitempty"`
}

const (
	CleanupSelectedConversations      = "selected"
	CleanupConversationsBefore        = "before"
	CleanupAllConversations           = "all"
	ConversationRetentionScanInterval = time.Hour
)

// RecentConversationRetentionScanID identifies the row that determines the
// next scan deadline and must survive task history cleanup. Manual and legacy
// cutoff-only tasks have no body cutoff.
func RecentConversationRetentionScanID(maxID, since int64) (int64, error) {
	rows, err := DB.Model(&SystemTask{}).Select("id", "payload").
		Where("type = ? AND id <= ? AND updated_at > ?", SystemTaskTypeConversationCleanup, maxID, since).
		Order("id DESC").Rows()
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var payload string
		if err := rows.Scan(&id, &payload); err != nil {
			return 0, err
		}
		if gjson.Get(payload, "body_before_timestamp").Int() > 0 && gjson.Get(payload, "scope").String() == "" {
			return id, nil
		}
	}
	return 0, rows.Err()
}

// LatestConversationRecordID bounds a manual cleanup at the time it is submitted.
func LatestConversationRecordID(ctx context.Context) (int64, error) {
	var id int64
	err := DB.WithContext(ctx).Model(&ConversationRecord{}).Select("COALESCE(MAX(id), 0)").Scan(&id).Error
	return id, err
}

func (p ConversationCleanup) records(db *gorm.DB) *gorm.DB {
	query := db.Model(&ConversationRecord{})
	if p.Scope != "" {
		query = query.Where("id <= ?", p.MaxRecordID)
	}
	switch p.Scope {
	case "", CleanupConversationsBefore:
		return query.Where("created_at < ?", p.BeforeTimestamp)
	case CleanupAllConversations:
		return query
	case CleanupSelectedConversations:
		// A row represents either one standalone request or an entire session
		// identified by the same tuple used by ListConversationRecords.
		sessions := db.Model(&ConversationRecord{}).Select("conversation_key, user_id, tool, session_id").
			Where("id <= ? AND id IN ? AND conversation_key <> '' AND session_id <> ''", p.MaxRecordID, p.RecordIDs)
		return query.Where("id IN ? OR (conversation_key, user_id, tool, session_id) IN (?)", p.RecordIDs, sessions)
	default:
		return query.Where("1 = 0")
	}
}

func CountConversationCleanupTargets(ctx context.Context, recordBefore, bodyBefore int64) (int64, error) {
	return (ConversationCleanup{BeforeTimestamp: recordBefore, BodyBeforeTimestamp: bodyBefore}).Count(ctx)
}

// Count includes each record only once even when both automatic retention periods elapsed.
func (p ConversationCleanup) Count(ctx context.Context) (int64, error) {
	var total int64
	query := p.records(DB.WithContext(ctx))
	if p.Scope == "" && p.BodyBeforeTimestamp > p.BeforeTimestamp {
		query = query.Or("created_at < ? AND (body_expired IS NULL OR body_expired = ?)", p.BodyBeforeTimestamp, false)
	}
	err := query.Count(&total).Error
	return total, err
}

// ExpireConversationBodiesBatch keeps non-transcript evidence, which older
// captures store in the same JSON envelope as the request and response.
func ExpireConversationBodiesBatch(ctx context.Context, before int64, batchSize int) (int64, error) {
	var expired int64
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []int64
		if err := tx.Model(&ConversationRecord{}).Where("created_at < ?", before).
			Where("body_expired IS NULL OR body_expired = ?", false).
			Order("created_at, id").Limit(max(1, min(batchSize, 500))).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		for _, id := range ids {
			var body ConversationBody
			if err := tx.First(&body, "record_id = ?", id).Error; err != nil {
				return err
			}
			// Decode only metadata, without materializing the original transcript.
			var metadata struct {
				Purpose string                   `json:"purpose"`
				Audit   *types.ConversationAudit `json:"audit"`
			}
			if err := common.UnmarshalJsonStr(string(body.Content), &metadata); err != nil {
				return err
			}
			content, err := common.Marshal(types.ConversationContent{
				Purpose: metadata.Purpose, Audit: metadata.Audit,
				Input: []types.ConversationPart{}, Output: []types.ConversationPart{},
			})
			if err != nil {
				return err
			}
			if err := tx.Model(&body).Update("content", LongText(content)).Error; err != nil {
				return err
			}
		}
		result := tx.Model(&ConversationRecord{}).Where("id IN ?", ids).Update("body_expired", true)
		expired = result.RowsAffected
		return result.Error
	})
	return expired, err
}

func DeleteExpiredConversationsBatch(ctx context.Context, before int64, batchSize int) (int64, error) {
	return (ConversationCleanup{BeforeTimestamp: before}).DeleteBatch(ctx, batchSize)
}

func (p ConversationCleanup) DeleteBatch(ctx context.Context, batchSize int) (int64, error) {
	var deleted int64
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []int64
		query := p.records(tx)
		if p.Scope == CleanupSelectedConversations {
			// Keep the selected anchors until every other member has been
			// deleted. Later batches and retries can still resolve the session.
			query = query.Clauses(clause.OrderBy{Expression: clause.Expr{
				SQL: "CASE WHEN id IN ? THEN 1 ELSE 0 END, id", Vars: []any{p.RecordIDs},
			}})
		} else {
			query = query.Order("id")
		}
		if err := query.Limit(max(1, min(batchSize, 500))).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("record_id IN ?", ids).Delete(&ConversationHit{}).Error; err != nil {
			return err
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
	record.setPrivacyHit(content.Audit)
	record.HitStatsVersion = conversationHitIndexVersion
	record.CustomRuleHits = nil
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
		counts, _ := conversationHitCounts(content)
		for source, hits := range counts {
			if err := writeConversationHits(tx, record, source, hits); err != nil {
				return err
			}
		}
		return tx.Create(&ConversationBody{RecordID: record.ID, Content: LongText(encoded)}).Error
	})
}
