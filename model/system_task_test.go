package model

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/glebarez/sqlite"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

// This fixture lets the database reject metadata deletion after body deletion,
// proving that cleanup rolls the entire batch back on a storage failure.
type conversationCleanupHold struct {
	ID       int64 `gorm:"primaryKey"`
	RecordID int64
	Record   ConversationRecord `gorm:"foreignKey:RecordID;constraint:OnDelete:RESTRICT"`
}

// Frozen persistent user/option fields from the latest upstream release at the
// time of this change, v1.0.0-rc.51 (2026-11-13). Sources:
// https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.51/model/user.go
// https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.51/model/option.go
type retentionReleasedUser struct {
	Id                   int
	Username             string         `gorm:"unique;index"`
	Password             string         `gorm:"not null"`
	DisplayName          string         `gorm:"index"`
	Role                 int            `gorm:"type:int;default:1"`
	Status               int            `gorm:"type:int;default:1"`
	Email                string         `gorm:"index"`
	GitHubId             string         `gorm:"column:github_id;index"`
	DiscordId            string         `gorm:"column:discord_id;index"`
	OidcId               string         `gorm:"column:oidc_id;index"`
	WeChatId             string         `gorm:"column:wechat_id;index"`
	TelegramId           string         `gorm:"column:telegram_id;index"`
	AccessToken          *string        `gorm:"type:char(32);column:access_token;uniqueIndex"`
	AccessTokenCreatedAt *int64         `gorm:"type:bigint;column:access_token_created_at"`
	Quota                int            `gorm:"type:int;default:0"`
	UsedQuota            int            `gorm:"type:int;default:0;column:used_quota"`
	RequestCount         int            `gorm:"type:int;default:0"`
	Group                string         `gorm:"type:varchar(64);default:'default'"`
	AffCode              string         `gorm:"type:varchar(32);column:aff_code;uniqueIndex"`
	AffCount             int            `gorm:"type:int;default:0;column:aff_count"`
	AffQuota             int            `gorm:"type:int;default:0;column:aff_quota"`
	AffHistoryQuota      int            `gorm:"type:int;default:0;column:aff_history"`
	InviterId            int            `gorm:"type:int;column:inviter_id;index"`
	DeletedAt            gorm.DeletedAt `gorm:"index"`
	LinuxDOId            string         `gorm:"column:linux_do_id;index"`
	Setting              string         `gorm:"type:text;column:setting"`
	Remark               string         `gorm:"type:varchar(255)"`
	StripeCustomer       string         `gorm:"type:varchar(64);column:stripe_customer;index"`
	CreatedAt            int64          `gorm:"autoCreateTime;column:created_at"`
	LastLoginAt          int64          `gorm:"default:0;column:last_login_at"`
	AuthVersion          int64          `gorm:"type:bigint;not null;default:1;column:auth_version"`
}

func (retentionReleasedUser) TableName() string { return "history_test_users" }

type retentionReleasedOption struct {
	Key   string `gorm:"primaryKey"`
	Value string
}

func (retentionReleasedOption) TableName() string { return "history_test_options" }

// Counts database round trips while listing a page through the public model function.
type conversationQueryCounter struct {
	logger.Interface
	reads int
}

func (c *conversationQueryCounter) Trace(context.Context, time.Time, func() (string, int64), error) {
	c.reads++
}

func TestConversationRetentionDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			t.Run("standalone-page-titles", func(t *testing.T) {
				db := useSystemTaskMatrixDB(t, dialect)
				require.NoError(t, db.AutoMigrate(&ConversationRecord{}, &ConversationBody{}, &ConversationHit{}))
				t.Cleanup(func() {
					require.NoError(t, db.Migrator().DropTable(&ConversationHit{}, &ConversationBody{}, &ConversationRecord{}))
				})
				for i := range 100 {
					record := ConversationRecord{UserID: 7, CreatedAt: int64(i + 1)}
					content := types.ConversationContent{Input: []types.ConversationPart{{Role: "user", Kind: "text", Text: fmt.Sprintf("Question %d", i+1)}}}
					require.NoError(t, CreateConversationRecord(&record, content))
				}
				counter := &conversationQueryCounter{Interface: db.Logger}
				DB = db.Session(&gorm.Session{Logger: counter})
				var singleRecordReads int
				for _, size := range []int{1, 20, 100} {
					counter.reads = 0
					page, total, err := ListConversationRecords(t.Context(), ConversationFilter{UserID: 7}, 0, size)
					require.NoError(t, err)
					require.EqualValues(t, 100, total)
					require.Len(t, page, size)
					for i, item := range page {
						assert.Equal(t, fmt.Sprintf("Question %d", 100-i), item.Title)
					}
					t.Logf("standalone requests per page: %d, database reads: %d", size, counter.reads)
					if size == 1 {
						singleRecordReads = counter.reads
					} else {
						assert.Equal(t, singleRecordReads, counter.reads, "listing more independent requests must not add a database round trip")
					}
				}
			})
			t.Run("named-custom-filter", func(t *testing.T) {
				db := useSystemTaskMatrixDB(t, dialect)
				require.NoError(t, db.AutoMigrate(&Option{}, &ConversationRecord{}, &ConversationBody{}, &ConversationHit{}))
				t.Cleanup(func() {
					require.NoError(t, db.Migrator().DropTable(&ConversationHit{}, &ConversationBody{}, &ConversationRecord{}, &Option{}))
				})
				// An older release indexed a named category as unknown. Its retained
				// audit envelope is still available after the transcript expires.
				legacy := ConversationRecord{ID: 11, UserID: 1, RequestID: "old-staff", CreatedAt: 1, BodyExpired: true}
				unknown := unclassifiedPrivacyHit
				legacy.PrivacyHitCategories = &unknown
				require.NoError(t, db.Create(&legacy).Error)
				require.NoError(t, db.Create(&ConversationBody{RecordID: legacy.ID, Content: `{"audit":{"mode":"audit","findings":[{"category":"custom:Staff","rule":"Employee number","count":1,"action":"observed"}]}}`}).Error)
				for i, category := range []string{"custom:Projects", "custom", "unrecognized"} {
					record := ConversationRecord{UserID: 1, RequestID: fmt.Sprintf("new-%d", i), CreatedAt: int64(2 + i)}
					audit := &types.ConversationAudit{Mode: "audit", MatchedCategories: []string{category}, Findings: []types.ConversationAuditFinding{{Category: category, Rule: "Rule", Action: "observed", Count: 1}}}
					require.NoError(t, CreateConversationRecord(&record, types.ConversationContent{Audit: audit}))
				}
				for range 2 {
					require.NoError(t, migrateConversationRetention(db))
					hits, total, err := ListConversationPrivacyHits(t.Context(), ConversationPrivacyFilter{Category: "custom"}, 0, 10)
					require.NoError(t, err)
					require.EqualValues(t, 3, total)
					require.Len(t, hits, 3)
					assert.Equal(t, []string{"custom"}, hits[0].Categories)
					assert.Equal(t, []string{"custom:Projects"}, hits[1].Categories)
					assert.Equal(t, []string{"custom:Staff"}, hits[2].Categories)
				}
			})
			t.Run("retained-hit-history", func(t *testing.T) {
				db := useSystemTaskMatrixDB(t, dialect)
				ctx := context.Background()
				require.NoError(t, db.AutoMigrate(&Option{}, &ConversationRecord{}, &ConversationBody{}, &ConversationHit{}))
				t.Cleanup(func() {
					require.NoError(t, db.Migrator().DropTable(&ConversationHit{}, &ConversationBody{}, &ConversationRecord{}, &Option{}))
				})
				require.NoError(t, db.Migrator().DropColumn(&ConversationRecord{}, "HitStatsVersion"))
				custom := LongText(`{"custom:Staff":{"count":2,"rules":{"Staff":2}}}`)
				samples := []struct {
					record ConversationRecord
					body   LongText
				}{
					{ConversationRecord{ID: 1, UserID: 1, RequestID: "old-regex", CreatedAt: 10, BodyExpired: true}, `{"audit":{"group":"team","findings":[{"category":"email","rule":"email","count":2,"action":"observed"}]},"input":[],"output":[]}`},
					{ConversationRecord{ID: 2, UserID: 1, RequestID: "old-model", CreatedAt: 11, BodyExpired: true}, `{"audit":{"findings":[{"source":"astrlink_guard","category":"email","rule":"astrlink-guard:email","count":1,"action":"replaced"}]},"input":[],"output":[]}`},
					{ConversationRecord{ID: 3, UserID: 1, RequestID: "ambiguous", CreatedAt: 12}, `{"audit":{"findings":[{"category":"email","rule":"email","count":2}],"attempts":[{"findings":[{"category":"email","rule":"email","count":2}]}]},"input":[],"output":[]}`},
					{ConversationRecord{ID: 4, UserID: 1, RequestID: "old-custom", CreatedAt: 13, CustomRuleHits: &custom}, `{"audit":{"mode":"audit","findings":[{"category":"custom","rule":"Legacy reference","path":"ingress","count":1,"action":"replaced"}]}}`},
					{ConversationRecord{ID: 5, UserID: 1, RequestID: "dual", CreatedAt: 14, BodyExpired: true}, `{"audit":{"mode":"audit","findings":[{"category":"phone","rule":"phone","count":2},{"source":"astrlink_guard","category":"phone","rule":"astrlink-guard:phone","count":1}]},"input":[],"output":[]}`},
					{ConversationRecord{ID: 6, UserID: 1, RequestID: "out", CreatedAt: 15, BodyExpired: true}, `{"audit":{"mode":"audit","findings":[{"source":"astrlink_guard","category":"private_address","rule":"astrlink-guard:private_address","path":"egress/input","count":1}]},"input":[],"output":[]}`},
					{ConversationRecord{ID: 7, UserID: 1, RequestID: "presence", CreatedAt: 16}, `{"audit":{"mode":"audit","findings":[{"category":"phone","rule":"phone","path":"egress","count":1}]},"input":[],"output":[]}`},
					{ConversationRecord{ID: 8, UserID: 1, RequestID: "coalesced", CreatedAt: 17}, `{"audit":{"mode":"audit","findings":[{"category":"phone","rule":"phone","path":"egress/messages/0/content","count":2}],"attempts":[{"outcome":"unknown"},{"outcome":"unknown"}]}}`},
					{ConversationRecord{ID: 11, UserID: 1, RequestID: "unknown-paths", CreatedAt: 17}, `{"audit":{"mode":"audit","findings":[{"category":"phone","rule":"phone","path":"egress/messages/0/content","count":1},{"category":"phone","rule":"phone","path":"egress/input/1/content","count":1}],"attempts":[{"outcome":"unknown"},{"outcome":"unknown"}]}}`},
					{ConversationRecord{ID: 9, UserID: 1, RequestID: "reply-only", CreatedAt: 18}, `{"audit":{"mode":"replace","findings":[{"category":"phone","rule":"phone","path":"reply","count":1}]}}`},
					{ConversationRecord{ID: 10, UserID: 1, RequestID: "partial-history", CreatedAt: 19}, `{"audit":{"mode":"audit","findings":[{"role":"user","category":"bank_card","rule":"bank_card","count":1},{"role":"user","source":"astrlink_guard","category":"bank_card","rule":"astrlink-guard:payment_card","count":1}],"attempts":[{"findings":[{"role":"user","source":"astrlink_guard","category":"bank_card","rule":"astrlink-guard:payment_card","count":1}]}]},"input":[{"role":"user","kind":"text","text":"abc def private","ranges":[{"category":"bank_card","rule":"bank_card","start":0,"end":3},{"category":"bank_card","rule":"astrlink-guard:payment_card","start":4,"end":7}]}]}`},
				}
				for i, source := range []string{"builtin", "local_model"} {
					// Each historical capture covers only one of the two IP addresses.
					body := fmt.Sprintf(`{"audit":{"mode":"audit","findings":[{"source":%q,"category":"ip","rule":"ip","role":"user","count":1}]},"input":[{"kind":"text","role":"user","text":"A 192.0.2.1 B 192.0.2.2","ranges":[{"category":"ip","rule":"ip","start":%d,"end":%d}]}]}`, source, 2+12*i, 11+12*i)
					record := ConversationRecord{ID: int64(12 + i), UserID: 1, RequestID: "repeat", CreatedAt: 18}
					require.NoError(t, db.Omit("HitStatsVersion").Create(&record).Error)
					require.NoError(t, db.Create(&ConversationBody{RecordID: record.ID, Content: LongText(body)}).Error)
				}
				for _, s := range samples {
					require.NoError(t, db.Omit("HitStatsVersion").Create(&s.record).Error)
					require.NoError(t, db.Create(&ConversationBody{RecordID: s.record.ID, Content: s.body}).Error)
				}
				for _, id := range []int64{14, 15} {
					record := ConversationRecord{ID: id, UserID: 1, RequestID: fmt.Sprintf("legacy-profile-%d", id), CreatedAt: 21}
					require.NoError(t, db.Omit("HitStatsVersion").Create(&record).Error)
					const repeated = `{"audit":{"mode":"replace","findings":[{"category":"email","rule":"email","path":"ingress","action":"observed","count":2}]}}`
					require.NoError(t, db.Create(&ConversationBody{RecordID: id, Content: repeated}).Error)
					if id == 15 {
						// The previous preview already indexed these two observations as two sites.
						require.NoError(t, db.Create(&ConversationHit{RecordID: id, RequestID: record.RequestID, CreatedAt: 21, Source: "builtin", Category: []byte("email"), HitCount: 2}).Error)
					}
				}
				for range 2 {
					require.NoError(t, migrateConversationRetention(db))
				}
				uncertain, err := ListConversationRuleStats(ctx, "builtin", 21, 21, "email", nil, 0, 20)
				require.NoError(t, err)
				assert.Zero(t, uncertain.Total, "bare profile observations cannot identify distinct locations on either upgrade path")
				for _, tc := range []struct {
					source, category string
					id               int64
					count            int
				}{{"builtin", "email", 1, 2}, {"local_model", "email", 2, 1}, {"custom", "custom:Staff", 4, 2}, {"custom", "custom", 4, 1}, {"builtin", "phone", 5, 2}, {"local_model", "phone", 5, 1}, {"local_model", "private_address", 6, 1}, {"builtin", "bank_card", 10, 1}} {
					stats, err := ListConversationRuleStats(ctx, tc.source, 0, -1, tc.category, nil, 0, 20)
					require.NoError(t, err)
					require.Equal(t, 1, stats.Total)
					require.Len(t, stats.Requests, 1)
					assert.Equal(t, tc.id, stats.Requests[0].RecordID)
					assert.Equal(t, tc.count, stats.Requests[0].HitCount)
					assert.Empty(t, stats.Requests[0].Title)
					recent, err := ListConversationRuleStats(ctx, tc.source, 1000, 2000, tc.category, nil, 0, 20)
					require.NoError(t, err)
					assert.Zero(t, recent.Total)
				}
				merged, err := ListConversationRuleStats(ctx, "all", 0, -1, "phone", nil, 0, 20)
				require.NoError(t, err)
				require.Equal(t, 1, merged.Total)
				require.Len(t, merged.Requests, 1, "a request detected by both methods is shown once")
				assert.EqualValues(t, 5, merged.Requests[0].RecordID)
				assert.Equal(t, 3, merged.Requests[0].HitCount)
				assert.Equal(t, []string{"builtin", "local_model"}, merged.Requests[0].Sources)
				ips, err := ListConversationRuleStats(ctx, "all", 0, -1, "ip", nil, 0, 20)
				require.NoError(t, err)
				require.Len(t, ips.Requests, 1)
				assert.Equal(t, []string{"builtin", "local_model"}, ips.Requests[0].Sources)
				assert.Empty(t, ips.Requests[0].Title, "neither capture covers all private values")
				for page, want := range []struct {
					id     int64
					source string
				}{{2, "local_model"}, {1, "builtin"}} {
					emails, err := ListConversationRuleStats(ctx, "all", 10, 11, "email", nil, page, 1)
					require.NoError(t, err)
					require.Equal(t, 2, emails.Total)
					require.Len(t, emails.Requests, 1)
					assert.Equal(t, want.id, emails.Requests[0].RecordID)
					assert.Equal(t, []string{want.source}, emails.Requests[0].Sources)
				}
				_, err = (ConversationCleanup{BeforeTimestamp: 20}).DeleteBatch(ctx, 20)
				require.NoError(t, err)
				stats, err := ListConversationRuleStats(ctx, "builtin", 0, -1, "email", nil, 0, 20)
				require.NoError(t, err)
				assert.Zero(t, stats.Total)
			})
			t.Run("privacy-index", func(t *testing.T) {
				db := useSystemTaskMatrixDB(t, dialect)
				ctx := context.Background()
				require.NoError(t, db.AutoMigrate(&Option{}, &ConversationRecord{}, &ConversationBody{}, &ConversationHit{}))
				t.Cleanup(func() {
					require.NoError(t, db.Migrator().DropTable(&ConversationHit{}, &ConversationBody{}, &ConversationRecord{}, &Option{}))
				})
				// Raw legacy JSON intentionally has no precise ranges. Body expiry kept
				// its audit envelope intact; an upgrade must also index those records.
				legacy := ConversationRecord{ID: 1, UserID: 7, Username: "old-owner", Tool: "editor", SessionID: "session", CreatedAt: 40, BodyExpired: true}
				live := ConversationRecord{UserID: 7, Username: "old-owner", Tool: "editor", SessionID: "session", CreatedAt: 41}
				upstream := types.ConversationContent{
					Input: []types.ConversationPart{{Role: "user", Kind: "text", Text: "Earliest retained question"}},
					Audit: &types.ConversationAudit{Mode: "replace", Attempts: []types.ConversationAuditAttempt{
						{Findings: []types.ConversationAuditFinding{{Category: "ipv6", Action: "replaced", Count: 1}, {Category: "private_person", Rule: "astrlink-guard:private_person", Action: "replaced", Count: 1}}},
						{Findings: []types.ConversationAuditFinding{{Category: "ipv4", Action: "blocked", Count: 1}}, MatchedCategories: []string{"ipv4", "phone"}, OmittedFindings: 1},
					}},
				}
				// Supply the same reliable identity as the normal writer without
				// introducing a test dependency on the identity hash algorithm.
				live.ID = 2
				require.NoError(t, CreateConversationRecord(&live, upstream))
				legacy.ConversationKey = live.ConversationKey
				require.NoError(t, db.Create(&legacy).Error)
				require.NoError(t, db.Create(&ConversationBody{RecordID: legacy.ID, Content: `{"audit":{"mode":"audit","findings":[{"category":"email","action":"observed","count":1}]},"input":[],"output":[]}`}).Error)
				noEvidence := live
				noEvidence.ID, noEvidence.CreatedAt = 3, 41
				require.NoError(t, CreateConversationRecord(&noEvidence, types.ConversationContent{}))
				for range 2 {
					require.NoError(t, migrateConversationRetention(db))
				}
				hits, total, err := ListConversationPrivacyHits(ctx, ConversationPrivacyFilter{Username: "old-owner"}, 0, 10)
				require.NoError(t, err)
				require.EqualValues(t, 2, total)
				require.Len(t, hits, 2)
				for _, hit := range hits {
					assert.Equal(t, "Earliest retained question", hit.Title)
					assert.EqualValues(t, 3, hit.RequestCount)
				}
				assert.Equal(t, live.ID, hits[0].ID)
				assert.Equal(t, []string{"phone", "ip", "private_person"}, hits[0].Categories)
				assert.Equal(t, "mixed", hits[0].Action)
				assert.Equal(t, legacy.ID, hits[1].ID)
				assert.Equal(t, []string{"email"}, hits[1].Categories)
				assert.Equal(t, "observed", hits[1].Action)
				hits, total, err = ListConversationPrivacyHits(ctx, ConversationPrivacyFilter{Category: "private_person"}, 0, 10)
				require.NoError(t, err)
				require.EqualValues(t, 1, total)
				require.Len(t, hits, 1)
				assert.Equal(t, live.ID, hits[0].ID)
				hits, total, err = ListConversationPrivacyHits(ctx, ConversationPrivacyFilter{Category: "private_address"}, 0, 10)
				require.NoError(t, err)
				assert.Zero(t, total)
				assert.Empty(t, hits)
				anchors, err := ListSessionPrivacyHits(ctx, live.ConversationKey)
				require.NoError(t, err)
				assert.Equal(t, []ConversationPrivacyHitLocation{{RecordID: legacy.ID, Ordinal: 1}, {RecordID: live.ID, Ordinal: 2}}, anchors)
				hits, total, err = ListConversationPrivacyHits(ctx, ConversationPrivacyFilter{Mode: "replace", Category: "phone", StartTimestamp: 41, EndTimestamp: 41}, 0, 1)
				require.NoError(t, err)
				require.EqualValues(t, 1, total)
				require.Len(t, hits, 1)
				assert.Equal(t, live.ID, hits[0].ID)
				_, err = ExpireConversationBodiesBatch(ctx, 50, 10)
				require.NoError(t, err)
				hits, total, err = ListConversationPrivacyHits(ctx, ConversationPrivacyFilter{}, 1, 1)
				require.NoError(t, err)
				require.EqualValues(t, 2, total)
				require.Len(t, hits, 1)
				assert.Equal(t, legacy.ID, hits[0].ID)
				assert.Empty(t, hits[0].Title)
				deleted, err := (ConversationCleanup{Scope: CleanupSelectedConversations, RecordIDs: []int64{live.ID}, MaxRecordID: 3}).DeleteBatch(ctx, 10)
				require.NoError(t, err)
				require.EqualValues(t, 3, deleted)
				_, total, err = ListConversationPrivacyHits(ctx, ConversationPrivacyFilter{}, 0, 10)
				require.NoError(t, err)
				assert.Zero(t, total)
				// The final request mode can be off even when an earlier attempt
				// produced evidence, or the independent reply mask replaced text.
				for j, audit := range []*types.ConversationAudit{
					{Mode: "off", Findings: []types.ConversationAuditFinding{{Category: "phone", Rule: "phone", Path: "reply", Count: 1, Action: "replaced"}}},
					{Mode: "off", Attempts: []types.ConversationAuditAttempt{{Mode: "replace", Findings: []types.ConversationAuditFinding{{Category: "email", Rule: "email", Count: 1, Action: "replaced"}}}}},
					{Mode: "off"},
				} {
					row := ConversationRecord{UserID: 7, Username: "new-owner", CreatedAt: int64(100 + j)}
					require.NoError(t, CreateConversationRecord(&row, types.ConversationContent{Audit: audit}))
				}
				for _, mode := range []string{"", "off"} {
					hits, total, err = ListConversationPrivacyHits(ctx, ConversationPrivacyFilter{Mode: mode}, 0, 10)
					require.NoError(t, err)
					require.EqualValues(t, 2, total)
					require.Len(t, hits, 2)
					assert.Equal(t, []string{"email"}, hits[0].Rules)
					assert.Equal(t, []string{"phone"}, hits[1].Rules)
				}

				const staff = "custom:员工编号"
				grouped := ConversationRecord{UserID: 7, RequestID: "req-regex", CreatedAt: 160}
				require.NoError(t, CreateConversationRecord(&grouped, types.ConversationContent{Audit: &types.ConversationAudit{HitSource: "custom", HitsBySource: types.ConversationHitCounts{"custom": {staff: {Count: 2, Rules: map[string]int{"正式": 2, "通用": 1}}}}}}))
				_, err = ExpireConversationBodiesBatch(ctx, 200, 20)
				require.NoError(t, err)
				stats, err := ListConversationRuleStats(ctx, "custom", 159, 160, staff, map[string]bool{staff: false, "custom:项目": true}, 0, 20)
				require.NoError(t, err)
				assert.Equal(t, []ConversationRuleTypeStat{{Category: staff, RequestCount: 1, HitCount: 2, RuleCount: 2}, {Category: "custom:项目"}}, stats.Types)
				require.Len(t, stats.Requests, 1)
				assert.Equal(t, []string{"正式", "通用"}, stats.Requests[0].Rules)
				assert.Equal(t, []ConversationRuleStat{{Name: "正式", RequestCount: 1, HitCount: 2}, {Name: "通用", RequestCount: 1, HitCount: 1}}, stats.Rules)
				_, err = (ConversationCleanup{Scope: CleanupSelectedConversations, RecordIDs: []int64{grouped.ID}, MaxRecordID: grouped.ID}).DeleteBatch(ctx, 5)
				require.NoError(t, err)
				stats, err = ListConversationRuleStats(ctx, "custom", 159, 160, staff, nil, 0, 20)
				require.NoError(t, err)
				assert.Zero(t, stats.Total)

			})
			t.Run("manual-cleanup", func(t *testing.T) {
				db := useSystemTaskMatrixDB(t, dialect)
				require.NoError(t, db.AutoMigrate(&ConversationRecord{}, &ConversationBody{}, &ConversationHit{}))
				t.Cleanup(func() {
					require.NoError(t, db.Migrator().DropTable(&ConversationHit{}, &ConversationBody{}, &ConversationRecord{}))
				})
				ctx := context.Background()
				rows := []ConversationRecord{
					{UserID: 1, Tool: "editor", SessionID: "shared", CreatedAt: 100},
					{UserID: 2, Tool: "editor", SessionID: "shared", CreatedAt: 99},
					{UserID: 1, Tool: "editor", CreatedAt: 100},
					{UserID: 1, Tool: "editor", SessionID: "shared", CreatedAt: 101},
					{UserID: 1, Tool: "other", SessionID: "shared", CreatedAt: 100},
				}
				for i := range rows {
					require.NoError(t, CreateConversationRecord(&rows[i], types.ConversationContent{}))
				}
				boundary, err := LatestConversationRecordID(ctx)
				require.NoError(t, err)
				later := ConversationRecord{UserID: 1, Tool: "editor", SessionID: "shared", CreatedAt: 99}
				require.NoError(t, CreateConversationRecord(&later, types.ConversationContent{}))

				selected := ConversationCleanup{Scope: CleanupSelectedConversations, RecordIDs: []int64{rows[0].ID, rows[2].ID}, MaxRecordID: boundary}
				count, err := selected.Count(ctx)
				require.NoError(t, err)
				require.EqualValues(t, 3, count)
				for range 3 {
					deleted, err := selected.DeleteBatch(ctx, 1)
					require.NoError(t, err)
					require.EqualValues(t, 1, deleted)
				}
				before := ConversationCleanup{Scope: CleanupConversationsBefore, BeforeTimestamp: 100, MaxRecordID: boundary}
				deleted, err := before.DeleteBatch(ctx, 100)
				require.NoError(t, err)
				require.EqualValues(t, 1, deleted)
				remaining, _, err := ListConversationRecords(ctx, ConversationFilter{}, 0, 10)
				require.NoError(t, err)
				require.Len(t, remaining, 2)
				assert.Equal(t, rows[4].ID, remaining[0].ID)
				assert.Equal(t, later.ID, remaining[1].ID)

				all := ConversationCleanup{Scope: CleanupAllConversations, MaxRecordID: boundary}
				deleted, err = all.DeleteBatch(ctx, 100)
				require.NoError(t, err)
				assert.EqualValues(t, 1, deleted)
				deleted, err = all.DeleteBatch(ctx, 100)
				require.NoError(t, err)
				assert.Zero(t, deleted)
				_, err = GetConversationRecord(ctx, later.ID)
				require.NoError(t, err)
				var bodies []int64
				require.NoError(t, db.Model(&ConversationBody{}).Pluck("record_id", &bodies).Error)
				assert.Equal(t, []int64{later.ID}, bodies)
			})
			for _, tc := range []struct {
				name           string
				oldRecordTable bool
				oldDays        string
				wantRecord     string
				wantBody       string
			}{
				{"new", false, "", "30", "7"},
				{"old-default", true, "", "90", "90"},
				{"old-explicit", true, "47", "47", "47"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					db := useSystemTaskMatrixDB(t, dialect)
					t.Cleanup(func() {
						require.NoError(t, db.Migrator().DropTable(&ConversationHit{}, &ConversationBody{}, &ConversationRecord{}, &Option{}))
					})
					require.NoError(t, db.AutoMigrate(&Option{}))
					if tc.oldRecordTable {
						require.NoError(t, db.AutoMigrate(&ConversationRecord{}, &ConversationBody{}, &ConversationHit{}))
						require.NoError(t, db.Migrator().DropColumn(&ConversationRecord{}, "BodyExpired"))
						require.NoError(t, db.Migrator().DropColumn(&ConversationRecord{}, "CustomRuleHits"))
						require.NoError(t, db.Omit("BodyExpired", "CustomRuleHits").Create(&ConversationRecord{ID: 43, UserID: 42}).Error)
						require.NoError(t, db.Create(&ConversationBody{RecordID: 43, Content: `{"input":[{"role":"user","kind":"text","text":"original"}],"output":[]}`}).Error)
					}
					if tc.oldDays != "" {
						require.NoError(t, db.Create(&Option{Key: operation_setting.ConversationRetentionDaysOptionKey, Value: tc.oldDays}).Error)
					}
					for range 2 {
						require.NoError(t, migrateConversationRetention(db))
					}
					for key, want := range map[string]string{
						operation_setting.ConversationRetentionDaysOptionKey:     tc.wantRecord,
						operation_setting.ConversationBodyRetentionDaysOptionKey: tc.wantBody,
					} {
						var opt Option
						require.NoError(t, db.Where(&Option{Key: key}).First(&opt).Error)
						assert.Equal(t, want, opt.Value)
					}
					if tc.oldRecordTable {
						item, err := GetConversationRecord(context.Background(), 43)
						require.NoError(t, err)
						assert.False(t, item.BodyExpired)
						require.Len(t, item.Input, 1)
						assert.Equal(t, "original", item.Input[0].Text)
					}
				})
			}
			for _, upgrade := range []bool{false, true} {
				t.Run(fmt.Sprintf("upgrade=%v", upgrade), func(t *testing.T) {
					db := useSystemTaskMatrixDB(t, dialect)
					ctx := context.Background()
					if dialect == "sqlite" {
						require.NoError(t, db.Exec("PRAGMA foreign_keys = ON").Error)
					}
					t.Cleanup(func() {
						require.NoError(t, db.Migrator().DropTable(&conversationCleanupHold{}, &ConversationHit{}, &ConversationBody{}, &ConversationRecord{}, &retentionReleasedUser{}, &retentionReleasedOption{}))
					})
					if upgrade {
						require.NoError(t, db.AutoMigrate(&retentionReleasedUser{}, &retentionReleasedOption{}))
						require.NoError(t, db.Create(&retentionReleasedUser{Id: 71, Username: "release-owner", Password: "placeholder-hash", AffCode: "release-aff", Quota: 1234, Setting: `{"language":"zh"}`}).Error)
						require.NoError(t, db.Create(&retentionReleasedOption{Key: "SystemName", Value: "new-api"}).Error)
					}
					require.NoError(t, db.AutoMigrate(&Option{}))
					require.NoError(t, migrateConversationRetention(db))
					require.NoError(t, migrateConversationRetention(db))

					content := types.ConversationContent{
						Input:  []types.ConversationPart{{Role: "user", Kind: "text", Text: strings.Repeat("界", 21845) + "a"}},
						Output: []types.ConversationPart{{Role: "assistant", Kind: "text", Text: strings.Repeat("\"\n", 32768)}},
					}
					old := ConversationRecord{UserID: 71, RequestID: "old-budget", Tool: "editor", SessionID: "session-1", CreatedAt: 999}
					require.NoError(t, CreateConversationRecord(&old, content))
					boundary := ConversationRecord{UserID: 71, RequestID: "at-boundary", CreatedAt: 1000}
					require.NoError(t, CreateConversationRecord(&boundary, types.ConversationContent{}))
					// Repeated startup migrations preserve data as well as the wider JSON
					// column (the two UTF-8 budgets plus escaping exceed MySQL TEXT).
					require.NoError(t, migrateConversationRetention(db))
					require.NoError(t, migrateConversationRetention(db))
					read, err := GetConversationRecord(ctx, old.ID)
					require.NoError(t, err)
					assert.Equal(t, content, read.ConversationContent)
					assert.Equal(t, old.ConversationKey, read.ConversationKey)

					// A body write failure must not leave a metadata-only record.
					require.NoError(t, db.Create(&ConversationBody{RecordID: 99001, Content: `{}`}).Error)
					failed := ConversationRecord{ID: 99001, UserID: 72, RequestID: "body-write-failed"}
					require.Error(t, CreateConversationRecord(&failed, content))
					_, total, err := ListConversationRecords(ctx, ConversationFilter{UserID: 72}, 0, 20)
					require.NoError(t, err)
					assert.Zero(t, total)
					require.NoError(t, db.Delete(&ConversationBody{}, "record_id = ?", 99001).Error)

					require.NoError(t, db.AutoMigrate(&conversationCleanupHold{}))
					require.NoError(t, db.Create(&conversationCleanupHold{RecordID: old.ID}).Error)
					_, err = DeleteExpiredConversationsBatch(ctx, 1000, 100)
					require.Error(t, err)
					read, err = GetConversationRecord(ctx, old.ID)
					require.NoError(t, err)
					assert.Equal(t, content, read.ConversationContent, "body deletion must roll back with metadata deletion")
					require.NoError(t, db.Migrator().DropTable(&conversationCleanupHold{}))

					count, err := CountExpiredConversations(ctx, 1000)
					require.NoError(t, err)
					assert.EqualValues(t, 1, count)
					deleted, err := DeleteExpiredConversationsBatch(ctx, 1000, 100)
					require.NoError(t, err)
					assert.EqualValues(t, 1, deleted)
					_, err = GetConversationRecord(ctx, old.ID)
					assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
					read, err = GetConversationRecord(ctx, boundary.ID)
					require.NoError(t, err)
					assert.Equal(t, "at-boundary", read.RequestID)
					var remainingBodies int64
					require.NoError(t, db.Model(&ConversationBody{}).Count(&remainingBodies).Error)
					assert.EqualValues(t, 1, remainingBodies, "cleanup leaves no detached bodies")
					first := ConversationRecord{UserID: 73, Tool: "editor", SessionID: "summary-session", CreatedAt: 2000, Model: "first-model"}
					latest := ConversationRecord{UserID: 73, Tool: "editor", SessionID: "summary-session", CreatedAt: 2001, Model: "latest-model"}
					independent := ConversationRecord{UserID: 73, Tool: "editor", CreatedAt: 2001, Model: "latest-model"}
					require.NoError(t, CreateConversationRecord(&first, types.ConversationContent{Input: []types.ConversationPart{{Role: "user", Kind: "text", Text: "最早的问题"}}}))
					require.NoError(t, CreateConversationRecord(&latest, types.ConversationContent{Input: []types.ConversationPart{{Role: "user", Kind: "text", Text: "后续问题"}}}))
					require.NoError(t, CreateConversationRecord(&independent, types.ConversationContent{}))
					summaries, total, err := ListConversationRecords(ctx, ConversationFilter{UserID: 73}, 0, 1)
					require.NoError(t, err)
					require.EqualValues(t, 2, total)
					require.Len(t, summaries, 1)
					assert.Equal(t, independent.ID, summaries[0].ID, "equal timestamps use the record ID as a stable tie-break")
					assert.Empty(t, summaries[0].Title)
					summaries, total, err = ListConversationRecords(ctx, ConversationFilter{UserID: 73}, 1, 1)
					require.NoError(t, err)
					require.EqualValues(t, 2, total)
					require.Len(t, summaries, 1)
					assert.Equal(t, latest.ID, summaries[0].ID)
					assert.Equal(t, "最早的问题", summaries[0].Title)
					assert.EqualValues(t, 2, summaries[0].RequestCount)
					assert.Equal(t, []string{"first-model", "latest-model"}, summaries[0].Models)
					summaries, total, err = ListConversationRecords(ctx, ConversationFilter{UserID: 73, Model: "first-model", EndTimestamp: 2000}, 0, 20)
					require.NoError(t, err)
					require.EqualValues(t, 1, total)
					require.Len(t, summaries, 1)
					assert.Equal(t, latest.ID, summaries[0].ID)
					assert.EqualValues(t, 2, summaries[0].RequestCount)
					assert.Equal(t, "最早的问题", summaries[0].Title)
					assert.Equal(t, []string{"first-model", "latest-model"}, summaries[0].Models)
					names, err := ListConversationModels(ctx)
					require.NoError(t, err)
					assert.Equal(t, []string{"first-model", "latest-model"}, names)
					expiredBodies, err := ExpireConversationBodiesBatch(ctx, 2001, 1)
					require.NoError(t, err)
					// The oldest remaining row is the metadata boundary at 1000.
					assert.EqualValues(t, 1, expiredBodies)
					expiredBodies, err = ExpireConversationBodiesBatch(ctx, 2001, 100)
					require.NoError(t, err)
					assert.EqualValues(t, 1, expiredBodies)
					expiredBodies, err = ExpireConversationBodiesBatch(ctx, 2001, 100)
					require.NoError(t, err)
					assert.Zero(t, expiredBodies)
					session, _, err := ListConversationSession(ctx, latest.ConversationKey, 0, 20)
					require.NoError(t, err)
					require.Len(t, session, 2)
					assert.True(t, session[0].BodyExpired)
					assert.Empty(t, session[0].Input)
					assert.False(t, session[1].BodyExpired)
					summaries, _, err = ListConversationRecords(ctx, ConversationFilter{UserID: 73, Model: "first-model"}, 0, 20)
					require.NoError(t, err)
					require.Len(t, summaries, 1)
					assert.Equal(t, "后续问题", summaries[0].Title)
					if upgrade {
						var user retentionReleasedUser
						require.NoError(t, db.First(&user, 71).Error)
						assert.Equal(t, "release-owner", user.Username)
						assert.Equal(t, 1234, user.Quota)
						assert.Equal(t, `{"language":"zh"}`, user.Setting)
						var systemName Option
						require.NoError(t, db.Where(&Option{Key: "SystemName"}).First(&systemName).Error)
						assert.Equal(t, "new-api", systemName.Value)
						require.Error(t, db.Create(&retentionReleasedUser{Username: "release-owner", Password: "placeholder", AffCode: "different-aff"}).Error)
						require.Error(t, db.Create(&retentionReleasedUser{Username: "different-owner", Password: "placeholder", AffCode: "release-aff"}).Error)
						require.Error(t, db.Create(&retentionReleasedOption{Key: "SystemName", Value: "duplicate"}).Error)
					}
				})
			}
		})
	}
}

// useSystemTaskMatrixDB points DB at a fresh system_tasks table on dialect,
// skipping MySQL and PostgreSQL unless TEST_MYSQL_DSN / TEST_POSTGRES_DSN are set.
func useSystemTaskMatrixDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var dialector gorm.Dialector
	switch dialect {
	case "sqlite":
		dialector = sqlite.Open(":memory:")
	case "mysql":
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dsn == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		dialector = mysql.Open(dsn)
	case "postgres":
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		dialector = postgres.Open(dsn)
	}
	db, err := gorm.Open(dialector, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "history_test_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		require.NoError(t, db.Migrator().DropTable(&SystemTask{}))
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&SystemTask{}))
	var version string
	versionQuery := "SELECT version()"
	if dialect == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database version: %s", version)
	return db
}

func TestSystemTaskHistoryDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)

			tasks := []SystemTask{
				{TaskID: "model-failed-old", Type: SystemTaskTypeModelUpdate, Status: SystemTaskStatusFailed},
				{TaskID: "model-success", Type: SystemTaskTypeModelUpdate, Status: SystemTaskStatusSucceeded},
				{TaskID: "channel-failed", Type: SystemTaskTypeChannelTest, Status: SystemTaskStatusFailed},
				{TaskID: "model-failed-recent", Type: SystemTaskTypeModelUpdate, Status: SystemTaskStatusFailed},
				{TaskID: "model-latest", Type: SystemTaskTypeModelUpdate, Status: SystemTaskStatusSucceeded},
				{TaskID: "channel-pending", Type: SystemTaskTypeChannelTest, Status: SystemTaskStatusPending},
				{TaskID: "channel-running", Type: SystemTaskTypeChannelTest, Status: SystemTaskStatusRunning},
				{TaskID: "log-only-history", Type: SystemTaskTypeLogCleanup, Status: SystemTaskStatusSucceeded},
			}
			require.NoError(t, db.Create(&tasks).Error)
			filter := SystemTaskFilter{Scope: "history", Type: SystemTaskTypeModelUpdate, Status: SystemTaskStatusFailed}
			page, total, err := ListSystemTasks(filter, 1, 1)
			require.NoError(t, err)
			assert.EqualValues(t, 2, total)
			require.Len(t, page, 1)
			assert.Equal(t, "model-failed-old", page[0].TaskID)
			page, total, err = ListSystemTasks(filter, 2, 1)
			require.NoError(t, err)
			assert.EqualValues(t, 2, total)
			assert.Empty(t, page)

			active, total, err := ListSystemTasks(SystemTaskFilter{Scope: "active"}, 0, 20)
			require.NoError(t, err)
			assert.EqualValues(t, 2, total)
			require.Len(t, active, 2)
			assert.Equal(t, "channel-running", active[0].TaskID)
			assert.Equal(t, "channel-pending", active[1].TaskID)

			deleted, err := DeleteSystemTaskHistory(filter)
			require.NoError(t, err)
			assert.EqualValues(t, 2, deleted)
			_, total, err = ListSystemTasks(SystemTaskFilter{Scope: "history"}, 0, 20)
			require.NoError(t, err)
			assert.EqualValues(t, 4, total, "other types and statuses are untouched")

			deleted, err = DeleteSystemTaskHistory(SystemTaskFilter{Scope: "active", Status: SystemTaskStatusRunning})
			require.NoError(t, err)
			assert.Zero(t, deleted, "caller cannot override the terminal-status restriction")
			deleted, err = DeleteSystemTaskHistory(SystemTaskFilter{})
			require.NoError(t, err)
			assert.EqualValues(t, 2, deleted)
			remaining, total, err := ListSystemTasks(SystemTaskFilter{}, 0, 100)
			require.NoError(t, err)
			assert.EqualValues(t, 4, total)
			var remainingIDs []string
			for _, task := range remaining {
				remainingIDs = append(remainingIDs, task.TaskID)
			}
			assert.ElementsMatch(t, []string{"model-latest", "channel-pending", "channel-running", "log-only-history"}, remainingIDs)
			latest, err := GetLatestSystemTasks([]string{SystemTaskTypeModelUpdate, SystemTaskTypeChannelTest, SystemTaskTypeLogCleanup})
			require.NoError(t, err)
			assert.Equal(t, "model-latest", latest[SystemTaskTypeModelUpdate].TaskID)
			assert.Equal(t, "channel-running", latest[SystemTaskTypeChannelTest].TaskID)
			assert.Equal(t, "log-only-history", latest[SystemTaskTypeLogCleanup].TaskID)
			deleted, err = DeleteSystemTaskHistory(SystemTaskFilter{})
			require.NoError(t, err)
			assert.Zero(t, deleted, "repeated cleanup preserves the scheduler's latest runs")
		})
	}
}

// The daily cleanup deletes finished rows older than the retention in
// batches, and keeps active rows, newer rows and the newest row of each type.
func TestDeleteFinishedSystemTasksDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			const cutoff int64 = 1_000_000
			old := make([]SystemTask, systemTaskCleanupBatchSize+1)
			for i := range old {
				old[i] = SystemTask{TaskID: fmt.Sprintf("sync-old-%d", i), Type: SyncTaskType(SyncTopicChannels), Status: SystemTaskStatusSucceeded, CreatedAt: 10, UpdatedAt: cutoff - 1}
			}
			require.NoError(t, db.CreateInBatches(&old, 200).Error)
			kept := []SystemTask{
				{TaskID: "test-old-pending", Type: SystemTaskTypeChannelTest, Status: SystemTaskStatusPending, CreatedAt: 10, UpdatedAt: 10},
				{TaskID: "test-old-running", Type: SystemTaskTypeChannelTest, Status: SystemTaskStatusRunning, CreatedAt: 10, UpdatedAt: 10},
				{TaskID: "sync-at-cutoff", Type: SyncTaskType(SyncTopicChannels), Status: SystemTaskStatusSucceeded, CreatedAt: 10, UpdatedAt: cutoff},
				{TaskID: "sync-newest", Type: SyncTaskType(SyncTopicChannels), Status: SystemTaskStatusFailed, CreatedAt: 10, UpdatedAt: 10},
				{TaskID: "log-newest", Type: SystemTaskTypeLogCleanup, Status: SystemTaskStatusFailed, CreatedAt: 10, UpdatedAt: 10},
			}
			deletedRows := []SystemTask{
				{TaskID: "log-old-failed", Type: SystemTaskTypeLogCleanup, Status: SystemTaskStatusFailed, CreatedAt: 10, UpdatedAt: 10},
			}
			require.NoError(t, db.Create(&deletedRows).Error)
			require.NoError(t, db.Create(&kept).Error)

			deleted, err := DeleteFinishedSystemTasks(context.Background(), cutoff)
			require.NoError(t, err)
			assert.EqualValues(t, len(old)+len(deletedRows), deleted)
			var remaining []string
			require.NoError(t, db.Model(&SystemTask{}).Order("id").Pluck("task_id", &remaining).Error)
			assert.Equal(t, []string{"test-old-pending", "test-old-running", "sync-at-cutoff", "sync-newest", "log-newest"}, remaining)

			deleted, err = DeleteFinishedSystemTasks(context.Background(), cutoff)
			require.NoError(t, err)
			assert.Zero(t, deleted)
		})
	}
}

type testSystemTaskPayload struct {
	TargetTimestamp int64 `json:"target_timestamp"`
	BatchSize       int   `json:"batch_size"`
}

type testSystemTaskState struct {
	Total     int64 `json:"total"`
	Processed int64 `json:"processed"`
	Progress  int   `json:"progress"`
	Remaining int64 `json:"remaining"`
}

func createLegacyPendingSystemTask(t *testing.T, taskType string) *SystemTask {
	t.Helper()
	taskID, err := GenerateSystemTaskID()
	require.NoError(t, err)
	task := &SystemTask{
		TaskID: taskID,
		Type:   taskType,
		Status: SystemTaskStatusPending,
	}
	require.NoError(t, DB.Create(task).Error)
	return task
}

func TestSystemTaskCreateAndActiveLifecycle(t *testing.T) {
	truncateTables(t)

	payload := testSystemTaskPayload{TargetTimestamp: 1000, BatchSize: 100}
	state := testSystemTaskState{}
	task, err := CreateSystemTask(SystemTaskTypeLogCleanup, payload, state)
	require.NoError(t, err)
	require.NotNil(t, task.ActiveKey)
	assert.Equal(t, SystemTaskTypeLogCleanup, *task.ActiveKey)

	var decodedPayload testSystemTaskPayload
	require.NoError(t, task.DecodePayload(&decodedPayload))
	assert.Equal(t, payload, decodedPayload)

	activeTask, err := GetActiveSystemTask(SystemTaskTypeLogCleanup)
	require.NoError(t, err)
	require.NotNil(t, activeTask)
	assert.Equal(t, task.TaskID, activeTask.TaskID)

	runnerID := "runner-a"
	claimedTask, claimed, err := ClaimSystemTask(task.ID, SystemTaskTypeLogCleanup, runnerID, common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	err = FinishSystemTask(claimedTask.TaskID, runnerID, SystemTaskStatusSucceeded, map[string]int64{"deleted_count": 0}, "")
	require.NoError(t, err)

	finishedTask, err := GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, finishedTask)
	assert.Nil(t, finishedTask.ActiveKey)

	activeTask, err = GetActiveSystemTask(SystemTaskTypeLogCleanup)
	require.NoError(t, err)
	require.Nil(t, activeTask)

	_, err = CreateSystemTask(SystemTaskTypeLogCleanup, payload, state)
	require.NoError(t, err)
}

func TestSystemTaskActiveKeyPreventsDuplicateActiveRun(t *testing.T) {
	truncateTables(t)

	payload := testSystemTaskPayload{TargetTimestamp: 1000, BatchSize: 100}
	task, err := CreateSystemTask(SystemTaskTypeLogCleanup, payload, testSystemTaskState{})
	require.NoError(t, err)
	_, err = CreateSystemTask(SystemTaskTypeLogCleanup, payload, testSystemTaskState{})
	require.Error(t, err)

	activeTask, err := GetActiveSystemTask(SystemTaskTypeLogCleanup)
	require.NoError(t, err)
	require.NotNil(t, activeTask)
	assert.Equal(t, task.TaskID, activeTask.TaskID)
}

func TestSystemTaskLockPreventsConcurrentClaim(t *testing.T) {
	truncateTables(t)

	payload := testSystemTaskPayload{TargetTimestamp: 1000, BatchSize: 100}
	task, err := CreateSystemTask(SystemTaskTypeLogCleanup, payload, testSystemTaskState{})
	require.NoError(t, err)
	secondTask := createLegacyPendingSystemTask(t, SystemTaskTypeLogCleanup)

	claimedTask, claimed, err := ClaimSystemTask(task.ID, SystemTaskTypeLogCleanup, "runner-a", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	_, claimed, err = ClaimSystemTask(secondTask.ID, SystemTaskTypeLogCleanup, "runner-b", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.False(t, claimed)

	assert.Equal(t, "runner-a", claimedTask.LockedBy)

	reloadedSecond, err := GetSystemTaskByTaskID(secondTask.TaskID)
	require.NoError(t, err)
	require.NotNil(t, reloadedSecond)
	assert.Equal(t, SystemTaskStatusPending, reloadedSecond.Status)
}

func TestExpiredSystemTaskLockFailsOldRunAndClaimsLegacyPendingRun(t *testing.T) {
	truncateTables(t)

	first, err := CreateSystemTask(SystemTaskTypeLogCleanup, nil, nil)
	require.NoError(t, err)
	_, claimed, err := ClaimSystemTask(first.ID, SystemTaskTypeLogCleanup, "runner-a", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	require.NoError(t, DB.Model(&SystemTaskLock{}).
		Where("task_id = ?", first.TaskID).
		Update("locked_until", common.GetTimestamp()-1).Error)

	second := createLegacyPendingSystemTask(t, SystemTaskTypeLogCleanup)
	claimedTask, claimed, err := ClaimSystemTask(second.ID, SystemTaskTypeLogCleanup, "runner-b", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)
	assert.Equal(t, second.TaskID, claimedTask.TaskID)
	assert.Equal(t, "runner-b", claimedTask.LockedBy)

	reloadedFirst, err := GetSystemTaskByTaskID(first.TaskID)
	require.NoError(t, err)
	require.NotNil(t, reloadedFirst)
	assert.Equal(t, SystemTaskStatusFailed, reloadedFirst.Status)
	assert.Equal(t, "task lease expired", reloadedFirst.Error)
	assert.Nil(t, reloadedFirst.ActiveKey)
}

func TestExpireStaleSystemTaskLockFailsOldRunAndAllowsNewRun(t *testing.T) {
	truncateTables(t)

	first, err := CreateSystemTask(SystemTaskTypeLogCleanup, nil, nil)
	require.NoError(t, err)
	_, claimed, err := ClaimSystemTask(first.ID, SystemTaskTypeLogCleanup, "runner-a", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	require.NoError(t, DB.Model(&SystemTaskLock{}).
		Where("task_id = ?", first.TaskID).
		Update("locked_until", common.GetTimestamp()-1).Error)

	require.NoError(t, ExpireStaleSystemTaskLocks(common.GetTimestamp()))

	reloadedFirst, err := GetSystemTaskByTaskID(first.TaskID)
	require.NoError(t, err)
	require.NotNil(t, reloadedFirst)
	assert.Equal(t, SystemTaskStatusFailed, reloadedFirst.Status)
	assert.Equal(t, "task lease expired", reloadedFirst.Error)
	assert.Nil(t, reloadedFirst.ActiveKey)

	var lockCount int64
	require.NoError(t, DB.Model(&SystemTaskLock{}).Where("task_id = ?", first.TaskID).Count(&lockCount).Error)
	assert.Equal(t, int64(0), lockCount)

	second, err := CreateSystemTask(SystemTaskTypeLogCleanup, nil, nil)
	require.NoError(t, err)
	require.NotEqual(t, first.TaskID, second.TaskID)
}

func TestFindEarliestPendingSystemTasks(t *testing.T) {
	truncateTables(t)

	empty, err := FindEarliestPendingSystemTasks(nil)
	require.NoError(t, err)
	assert.Empty(t, empty)

	firstA, err := CreateSystemTask("type_a", nil, nil)
	require.NoError(t, err)
	ignoredB, err := CreateSystemTask("type_b", nil, nil)
	require.NoError(t, err)
	_, claimed, err := ClaimSystemTask(ignoredB.ID, "type_b", "runner-b", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)
	require.NoError(t, FinishSystemTask(ignoredB.TaskID, "runner-b", SystemTaskStatusFailed, nil, "failed"))
	firstB, err := CreateSystemTask("type_b", nil, nil)
	require.NoError(t, err)
	ignoredC, err := CreateSystemTask("type_c", nil, nil)
	require.NoError(t, err)
	_, claimed, err = ClaimSystemTask(ignoredC.ID, "type_c", "runner-c", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)
	require.NoError(t, FinishSystemTask(ignoredC.TaskID, "runner-c", SystemTaskStatusFailed, nil, "failed"))

	tasks, err := FindEarliestPendingSystemTasks([]string{"type_a", "type_b", "type_c", "missing"})
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	assert.Equal(t, firstA.TaskID, tasks["type_a"].TaskID)
	assert.Equal(t, firstB.TaskID, tasks["type_b"].TaskID)
	assert.Nil(t, tasks["type_c"])
	assert.Nil(t, tasks["missing"])
}

func TestGetLatestSystemTask(t *testing.T) {
	truncateTables(t)

	latest, err := GetLatestSystemTask(SystemTaskTypeChannelTest)
	require.NoError(t, err)
	require.Nil(t, latest)

	first, err := CreateSystemTask(SystemTaskTypeChannelTest, nil, nil)
	require.NoError(t, err)

	runnerID := "runner-a"
	_, claimed, err := ClaimSystemTask(first.ID, SystemTaskTypeChannelTest, runnerID, common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)
	require.NoError(t, FinishSystemTask(first.TaskID, runnerID, SystemTaskStatusSucceeded, nil, ""))

	second, err := CreateSystemTask(SystemTaskTypeChannelTest, nil, nil)
	require.NoError(t, err)

	latest, err = GetLatestSystemTask(SystemTaskTypeChannelTest)
	require.NoError(t, err)
	require.NotNil(t, latest)
	assert.Equal(t, second.TaskID, latest.TaskID)
}

func TestGetLatestSystemTasks(t *testing.T) {
	truncateTables(t)

	empty, err := GetLatestSystemTasks(nil)
	require.NoError(t, err)
	assert.Empty(t, empty)

	firstA, err := CreateSystemTask("type_a", nil, nil)
	require.NoError(t, err)
	firstB, err := CreateSystemTask("type_b", nil, nil)
	require.NoError(t, err)
	_, claimed, err := ClaimSystemTask(firstA.ID, "type_a", "runner-a", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)
	require.NoError(t, FinishSystemTask(firstA.TaskID, "runner-a", SystemTaskStatusSucceeded, nil, ""))
	secondA, err := CreateSystemTask("type_a", nil, nil)
	require.NoError(t, err)

	tasks, err := GetLatestSystemTasks([]string{"type_a", "type_b", "missing"})
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	assert.NotEqual(t, firstA.TaskID, tasks["type_a"].TaskID)
	assert.Equal(t, secondA.TaskID, tasks["type_a"].TaskID)
	assert.Equal(t, firstB.TaskID, tasks["type_b"].TaskID)
	assert.Nil(t, tasks["missing"])
}

func TestRenewSystemTaskLock(t *testing.T) {
	truncateTables(t)

	task, err := CreateSystemTask(SystemTaskTypeLogCleanup, nil, nil)
	require.NoError(t, err)

	runnerID := "runner-a"
	_, claimed, err := ClaimSystemTask(task.ID, SystemTaskTypeLogCleanup, runnerID, common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	newLockUntil := common.GetTimestamp() + 600
	require.NoError(t, RenewSystemTaskLock(task.TaskID, runnerID, newLockUntil))

	var lock SystemTaskLock
	require.NoError(t, DB.Where("task_id = ?", task.TaskID).First(&lock).Error)
	assert.Equal(t, newLockUntil, lock.LockedUntil)

	// A different runner cannot renew a lease it does not hold.
	assert.ErrorIs(t, RenewSystemTaskLock(task.TaskID, "runner-b", common.GetTimestamp()+600), ErrSystemTaskLockLost)

	// After the task finishes it is no longer running, so renew fails.
	require.NoError(t, FinishSystemTask(task.TaskID, runnerID, SystemTaskStatusSucceeded, nil, ""))
	assert.ErrorIs(t, RenewSystemTaskLock(task.TaskID, runnerID, common.GetTimestamp()+600), ErrSystemTaskLockLost)
}

func TestFinishSystemTaskRetainsExecutor(t *testing.T) {
	truncateTables(t)

	task, err := CreateSystemTask(SystemTaskTypeLogCleanup, nil, nil)
	require.NoError(t, err)

	runnerID := "node-1-abc123"
	_, claimed, err := ClaimSystemTask(task.ID, SystemTaskTypeLogCleanup, runnerID, common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	require.NoError(t, FinishSystemTask(task.TaskID, runnerID, SystemTaskStatusSucceeded, nil, ""))

	reloaded, err := GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, SystemTaskStatusSucceeded, reloaded.Status)
	assert.Equal(t, runnerID, reloaded.LockedBy, "executor-of-record must be retained for history")

	var lockCount int64
	require.NoError(t, DB.Model(&SystemTaskLock{}).Where("task_id = ?", task.TaskID).Count(&lockCount).Error)
	assert.Equal(t, int64(0), lockCount)
}

func TestSystemTaskUpdatesRequireCurrentLock(t *testing.T) {
	truncateTables(t)

	task, err := CreateSystemTask(SystemTaskTypeLogCleanup, nil, nil)
	require.NoError(t, err)

	runnerID := "runner-a"
	_, claimed, err := ClaimSystemTask(task.ID, SystemTaskTypeLogCleanup, runnerID, common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	require.NoError(t, DB.Model(&SystemTaskLock{}).
		Where("task_id = ?", task.TaskID).
		Updates(map[string]any{"locked_by": "runner-b"}).Error)

	assert.ErrorIs(t, UpdateSystemTaskState(task.TaskID, runnerID, testSystemTaskState{Progress: 10}), ErrSystemTaskLockLost)
	assert.ErrorIs(t, FinishSystemTask(task.TaskID, runnerID, SystemTaskStatusSucceeded, nil, ""), ErrSystemTaskLockLost)
}

func TestSystemTaskUpdatesRequireUnexpiredLock(t *testing.T) {
	truncateTables(t)

	task, err := CreateSystemTask(SystemTaskTypeLogCleanup, nil, nil)
	require.NoError(t, err)

	runnerID := "runner-a"
	_, claimed, err := ClaimSystemTask(task.ID, SystemTaskTypeLogCleanup, runnerID, common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	require.NoError(t, DB.Model(&SystemTaskLock{}).
		Where("task_id = ?", task.TaskID).
		Update("locked_until", common.GetTimestamp()-1).Error)

	assert.ErrorIs(t, UpdateSystemTaskState(task.TaskID, runnerID, testSystemTaskState{Progress: 10}), ErrSystemTaskLockLost)
	assert.ErrorIs(t, FinishSystemTask(task.TaskID, runnerID, SystemTaskStatusSucceeded, nil, ""), ErrSystemTaskLockLost)

	reloaded, err := GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, SystemTaskStatusRunning, reloaded.Status)
	assert.Empty(t, reloaded.State)
}

func TestUpdateSystemTaskStateIdenticalPayloadDoesNotLoseLock(t *testing.T) {
	// SQLite reports matched rows for unchanged UPDATEs, so this case passed
	// even before the fix. The MySQL regression is covered by
	// TestUpdateSystemTaskStateIdenticalPayloadDoesNotLoseLockConfiguredDatabases.
	truncateTables(t)
	runUpdateSystemTaskStateIdenticalPayloadKeepsLock(t, SystemTaskTypeLogCleanup)
}

func runUpdateSystemTaskStateIdenticalPayloadKeepsLock(t *testing.T, taskType string) {
	t.Helper()
	// Two persists in the same second so MySQL's unchanged-row UPDATE returns 0.

	task, err := CreateSystemTask(taskType, nil, nil)
	require.NoError(t, err)

	runnerID := "runner-a"
	_, claimed, err := ClaimSystemTask(task.ID, taskType, runnerID, common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	state := testSystemTaskState{Total: 10, Processed: 10, Progress: 100, Remaining: 0}
	require.NoError(t, UpdateSystemTaskState(task.TaskID, runnerID, state))
	require.NoError(t, UpdateSystemTaskState(task.TaskID, runnerID, state), "identical state persist must not be treated as lock loss")

	require.NoError(t, FinishSystemTask(task.TaskID, runnerID, SystemTaskStatusSucceeded, map[string]int64{"deleted_count": 10}, ""))
	finished, err := GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	assert.Equal(t, SystemTaskStatusSucceeded, finished.Status)
}
