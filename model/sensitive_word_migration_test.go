package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func optionsRevision(t *testing.T) int64 {
	t.Helper()
	revisions, err := GetLatestSyncRevisions()
	require.NoError(t, err)
	return revisions[SyncTopicOptions]
}

// The old words become one global request-filter instance after the saved
// ones, enabled when both old switches were on; the old options go, and a
// second start changes nothing.
func TestMigrateSensitiveWords(t *testing.T) {
	keep := `{"id":"rp_keep","name":"Keep","plugin":"request-redact","enabled":true,"global":true,"groups":[],"models":[],"config":{"replacement":"[X]"}}`
	tests := map[string]struct {
		options   map[string]string
		language  string
		instances []string
		enabled   bool
		name      string
	}{
		"both switches on": {
			options:   map[string]string{"CheckSensitiveEnabled": "true", "CheckSensitiveOnPromptEnabled": "true", "StopOnSensitiveEnabled": "false", "SensitiveWords": " Bad \n\nworse\r\n", "StreamCacheQueueLength": "3", request_plugin_setting.InstancesOption: "[" + keep + "]"},
			instances: []string{keep},
			enabled:   true,
			name:      "敏感词",
		},
		"one switch on, no saved instances, English": {
			options:  map[string]string{"CheckSensitiveEnabled": "true", "SensitiveWords": "Bad\nworse"},
			language: "en",
			name:     "Sensitive words",
		},
		"Chinese by region": {
			options:  map[string]string{"CheckSensitiveOnPromptEnabled": "true", "SensitiveWords": "Bad\nworse"},
			language: "zh-TW",
			name:     "敏感词",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			db := useFrontendOptionMigrationDB(t)
			require.NoError(t, db.AutoMigrate(&SystemTask{}))
			previousLanguage := common.DefaultLanguage
			common.DefaultLanguage = tc.language
			t.Cleanup(func() { common.DefaultLanguage = previousLanguage })
			for key, value := range tc.options {
				require.NoError(t, db.Create(&Option{Key: key, Value: value}).Error)
			}

			require.NoError(t, MigrateSensitiveWords())
			for _, key := range retiredSensitiveOptionKeys {
				requireOptionMissing(t, db, key)
			}
			saved := requireOptionValue(t, db, request_plugin_setting.InstancesOption)
			instances := gjson.Parse(saved).Array()
			require.Len(t, instances, len(tc.instances)+1)
			for index, instance := range tc.instances {
				assert.JSONEq(t, instance, instances[index].Raw)
			}
			migrated := instances[len(tc.instances)]
			assert.Regexp(t, `^rp_[a-z2-7]{8}$`, migrated.Get("id").Str)
			withoutID, err := sjson.Delete(migrated.Raw, "id")
			require.NoError(t, err)
			assert.JSONEq(t, `{"name":"`+tc.name+`","plugin":"request-filter","enabled":`+map[bool]string{true: "true", false: "false"}[tc.enabled]+`,
				"global":true,"groups":[],"models":[],
				"config":{"rules":[],"keywords":"Bad\nworse","keywordsCaseSensitive":false,"message":"","replies":false}}`, withoutID)
			revision := optionsRevision(t)
			assert.NotZero(t, revision, "the other nodes reload the options")

			require.NoError(t, MigrateSensitiveWords())
			assert.Equal(t, saved, requireOptionValue(t, db, request_plugin_setting.InstancesOption))
			assert.Equal(t, revision, optionsRevision(t))
		})
	}
}

func TestMigrateSensitiveWordsWithoutWords(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	require.NoError(t, db.AutoMigrate(&SystemTask{}))

	// Nothing to move: no write, no reload.
	require.NoError(t, MigrateSensitiveWords())
	assert.Zero(t, optionsRevision(t))

	// Switches without words leave no instance behind.
	require.NoError(t, db.Create(&[]Option{{Key: "CheckSensitiveEnabled", Value: "true"}, {Key: "SensitiveWords", Value: " \n "}}).Error)
	require.NoError(t, MigrateSensitiveWords())
	requireOptionMissing(t, db, "CheckSensitiveEnabled")
	requireOptionMissing(t, db, "SensitiveWords")
	requireOptionMissing(t, db, request_plugin_setting.InstancesOption)

	// An instance list it cannot read keeps everything as it was.
	require.NoError(t, db.Create(&[]Option{{Key: "SensitiveWords", Value: "bad"}, {Key: request_plugin_setting.InstancesOption, Value: "{"}}).Error)
	require.Error(t, MigrateSensitiveWords())
	assert.Equal(t, "bad", requireOptionValue(t, db, "SensitiveWords"))
	assert.Equal(t, "{", requireOptionValue(t, db, request_plugin_setting.InstancesOption))
}

func TestMigrateConversationRedaction(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			require.Error(t, CheckConversationRedactionMigration(), "a follower must not serve when the option table cannot be read")
			require.NoError(t, db.AutoMigrate(&retentionReleasedOption{}, &Channel{}, &TaskPlugin{}))
			require.NoError(t, CheckConversationRedactionMigration())
			t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&TaskPlugin{}, &Channel{}, &Option{})) })
			for range 2 {
				require.NoError(t, MigrateConversationRedaction())
			}
			requireOptionMissing(t, db, "conversation_audit_setting.policy")

			const keep = `{"id":"keep","plugin":"request-filter","config":{"future_key":true}}`
			input := `[{"id":"p1","name":"Finance","enabled":true,"groups":["finance"],"models":["model-a"],"plugin":"request-redact","config":{"replacement":"[MASK]"}},` + keep + `,{"id":"p2","name":"Disabled","enabled":false,"plugin":"request-redact","config":{}}]`
			require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: input}).Error)
			require.ErrorContains(t, CheckConversationRedactionMigration(), "master node")
			assert.Equal(t, input, requireOptionValue(t, db, request_plugin_setting.InstancesOption), "the replica check is read only")
			require.NoError(t, db.Create(&Option{Key: "conversation_audit_setting.policy", Value: `{"default_mode":"audit","groups":{"staff":"block"},"rules":[]}`}).Error)
			settings := `{"request_plugins":["p2","keep","p1"],"future_setting":9007199254740993}`
			channel := Channel{Id: 33, Key: "test", Setting: &settings}
			require.NoError(t, db.Create(&channel).Error)
			second := `{"request_plugins":["p1","p2"]}`
			require.NoError(t, db.Create(&Channel{Id: 34, Key: "test", Setting: &second}).Error)
			invalid, err := sjson.Set(input, "0.config.rules", []map[string]string{{"pattern": "["}})
			require.NoError(t, err)
			require.NoError(t, db.Model(&Option{Key: request_plugin_setting.InstancesOption}).Update("value", invalid).Error)
			require.Error(t, MigrateConversationRedaction(), "invalid policy must leave the legacy data available for repair")
			assert.Equal(t, invalid, requireOptionValue(t, db, request_plugin_setting.InstancesOption))
			var unchanged Channel
			require.NoError(t, db.First(&unchanged, 33).Error)
			require.NotNil(t, unchanged.Setting)
			assert.Equal(t, settings, *unchanged.Setting)
			require.NoError(t, db.Model(&Option{Key: request_plugin_setting.InstancesOption}).Update("value", input).Error)
			for range 2 {
				require.NoError(t, MigrateConversationRedaction())
				require.NoError(t, CheckConversationRedactionMigration())
				saved := gjson.Parse(requireOptionValue(t, db, "conversation_audit_setting.policy"))
				assert.Equal(t, "audit", saved.Get("default_mode").Str)
				assert.Equal(t, "block", saved.Get("groups.staff").Str)
				profiles := saved.Get("profiles").Array()
				require.Len(t, profiles, 2)
				assert.Equal(t, "p1", profiles[0].Get("id").Str)
				assert.Equal(t, "keep", profiles[0].Get("before_instance").Str)
				assert.Equal(t, "$end", profiles[0].Get("channel_before_instance.33").Str)
				assert.Equal(t, "$end", profiles[1].Get("before_instance").Str)
				assert.Equal(t, "keep", profiles[1].Get("channel_before_instance.33").Str)
				assert.True(t, profiles[0].Get("enabled").Bool())
				assert.Equal(t, "finance", profiles[0].Get("groups.0").Str)
				assert.Equal(t, "model-a", profiles[0].Get("models.0").Str)
				assert.Equal(t, "[MASK]", profiles[0].Get("config.replacement").Str)
				assert.Equal(t, "p2", profiles[1].Get("id").Str)
				assert.False(t, profiles[1].Get("enabled").Bool())
				for _, profile := range profiles {
					assert.Equal(t, "[33,34]", profile.Get("channels").Raw)
				}
				assert.JSONEq(t, `["p2","p1"]`, saved.Get("channel_profile_order.33").Raw)
				assert.JSONEq(t, `["p1","p2"]`, saved.Get("channel_profile_order.34").Raw)
				assert.JSONEq(t, "["+keep+"]", requireOptionValue(t, db, request_plugin_setting.InstancesOption))
				channel = Channel{}
				require.NoError(t, db.First(&channel, 33).Error)
				require.NotNil(t, channel.Setting)
				assert.JSONEq(t, `{"request_plugins":["keep"],"future_setting":9007199254740993}`, *channel.Setting)
			}
			assert.Error(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: "duplicate"}).Error)

			// An enabled instance could depend on a disabled factory; preserve its effective state.
			const dormant = `[{"id":"dormant","plugin":"request-redact","name":"Dormant","enabled":true,"global":true,"config":{}}]`
			require.NoError(t, db.Model(&Option{Key: request_plugin_setting.InstancesOption}).Update("value", dormant).Error)
			require.NoError(t, db.Create(&Option{Key: "TaskPluginDisabledFactoryKeys", Value: `["request-redact","keep-factory"]`}).Error)
			override := TaskPlugin{Key: "request-redact", Version: "custom", Active: true, Enabled: true, Source: "custom source", SourceHash: "custom-hash"}
			require.NoError(t, db.Create(&override).Error)
			require.ErrorContains(t, MigrateConversationRedaction(), "custom JavaScript")
			assert.Equal(t, dormant, requireOptionValue(t, db, request_plugin_setting.InstancesOption))
			require.NoError(t, db.Model(&override).Update("enabled", false).Error)
			require.NoError(t, MigrateConversationRedaction())
			updated := gjson.Parse(requireOptionValue(t, db, "conversation_audit_setting.policy"))
			require.Len(t, updated.Get("profiles").Array(), 3)
			assert.False(t, updated.Get("profiles.2.enabled").Bool())
			assert.JSONEq(t, `["keep-factory"]`, requireOptionValue(t, db, "TaskPluginDisabledFactoryKeys"))
			require.NoError(t, db.First(&override, override.Id).Error)
			assert.False(t, override.Active)
			assert.Equal(t, LongText("custom source"), override.Source)
			catalog, err := ListTaskPlugins()
			require.NoError(t, err)
			assert.Empty(t, catalog)
			revision := optionsRevision(t)
			require.NoError(t, MigrateConversationRedaction())
			assert.Equal(t, revision, optionsRevision(t))
			t.Run("sole global processor becomes unified on either upgrade path", func(t *testing.T) {
				const only = `[{"id":"only","plugin":"request-redact","name":"Only","enabled":true,"global":true,"config":{"replacement":"[PRIVATE]"}}]`
				const moved = `{"default_mode":"off","profiles":[{"id":"only","name":"Only","enabled":true,"global":true,"before_instance":"$end","config":{"replacement":"[PRIVATE]"}}]}`
				for _, pair := range [][2]string{{only, `{"default_mode":"off"}`}, {"[]", moved}} {
					require.NoError(t, db.Save(&Option{Key: request_plugin_setting.InstancesOption, Value: pair[0]}).Error)
					require.NoError(t, db.Save(&Option{Key: operation_setting.ConversationAuditPolicyOption, Value: pair[1]}).Error)
					for range 2 {
						require.NoError(t, MigrateConversationRedaction())
					}
					result := gjson.Parse(requireOptionValue(t, db, operation_setting.ConversationAuditPolicyOption))
					assert.EqualValues(t, 2, result.Get("version").Int())
					assert.Equal(t, "replace", result.Get("default_mode").String())
					assert.Equal(t, "[PRIVATE]", result.Get("replacement").String())
					assert.False(t, result.Get("profiles").Exists())
					assert.JSONEq(t, "[]", requireOptionValue(t, db, request_plugin_setting.InstancesOption))
				}
			})
			t.Run("sequential replacements survive an upgrade", func(t *testing.T) {
				const only = `[{"id":"chain","plugin":"request-redact","name":"Chain","enabled":true,"global":true,"config":{"categories":[],"finalCheck":"off","rules":[{"pattern":"ID-[0-9]+","replacement":"INTERNAL"},{"pattern":"INTERNAL","replacement":"[PRIVATE]"}]}}]`
				require.NoError(t, db.Save(&Option{Key: request_plugin_setting.InstancesOption, Value: only}).Error)
				const key = operation_setting.ConversationAuditPolicyOption
				require.NoError(t, db.Save(&Option{Key: key, Value: `{"default_mode":"off"}`}).Error)
				for range 2 {
					require.NoError(t, MigrateConversationRedaction())
				}
				policy, err := parseConversationAuditPolicy(requireOptionValue(t, db, key))
				require.NoError(t, err)
				require.Equal(t, 1, policy.Version, "the sequential detector must stay active until the administrator opts in to unified matching")
				require.Len(t, policy.Profiles, 1)
				assert.True(t, policy.Profiles[0].Enabled)
				assert.JSONEq(t, `[{"pattern":"ID-[0-9]+","replacement":"INTERNAL"},{"pattern":"INTERNAL","replacement":"[PRIVATE]"}]`, gjson.GetBytes(policy.Profiles[0].Config, "rules").Raw)
				assert.JSONEq(t, "[]", requireOptionValue(t, db, request_plugin_setting.InstancesOption))
			})

		})
	}
}

func TestUnifiedConversationPolicyScopesAndStoredSettings(t *testing.T) {
	policy, err := parseConversationAuditPolicy(`{"default_mode":"block","groups":{"research":"audit"},"rules":[]}`)
	require.NoError(t, err)
	require.Equal(t, 2, policy.Version)
	assert.Len(t, policy.Categories, 7)
	assert.Equal(t, "regex", policy.Detector)
	assert.Equal(t, "builtin", policy.RegexSource)
	legacyMixed, err := parseConversationAuditPolicy(`{"default_mode":"block","rules":[{"name":"staff","category":"custom","pattern":"STAFF-[0-9]+"}]}`)
	require.NoError(t, err)
	assert.Equal(t, 2, legacyMixed.Version)
	assert.Empty(t, legacyMixed.RegexSource, "keep both existing regex sources")
	mode, matches := policy.Resolve("research", "personal", "gen", 10)
	assert.Equal(t, "audit", mode)
	require.Len(t, matches, 1)
	assert.Equal(t, "account_group", matches[0].Scope)

	const oldScoped = `{"default_mode":"off","profiles":[{"id":"staff","name":"Staff","enabled":true,"global":false,"groups":["finance"],"config":{"categories":[],"rules":[{"id":"employee","pattern":"EMP-[0-9]+","replacement":"[ID]"}],"replacement":"[PRIVATE]"}}]}`
	scoped, err := parseConversationAuditPolicy(oldScoped)
	require.NoError(t, err)
	require.Equal(t, 2, scoped.Version)
	assert.Empty(t, scoped.Profiles)
	require.Len(t, scoped.Rules, 1)
	assert.Equal(t, "[ID]", scoped.Rules[0].Replacement)
	assert.Equal(t, "[PRIVATE]", scoped.Replacement)
	assert.Empty(t, scoped.Categories)
	mode, _ = scoped.Resolve("other", "finance", "gen", 2)
	assert.Equal(t, "replace", mode)
	mode, _ = scoped.Resolve("finance", "other", "gen", 2)
	assert.Equal(t, "off", mode)
	complex, err := sjson.Set(oldScoped, "profiles.0.config.replies", true)
	require.NoError(t, err)
	preserved, err := parseConversationAuditPolicy(complex)
	require.NoError(t, err)
	assert.Equal(t, 1, preserved.Version, "scoped reply masking cannot become an equivalent site-wide toggle")
	require.Len(t, preserved.Profiles, 1)

	const unified = `{"version":2,"default_mode":"block","categories":[],"rules":[{"name":"staff","category":"custom","pattern":"STAFF-[0-9]+","replacement":"[STAFF]"}],"replacement":"[MASK]","final_check":"off","mask_replies":true,"exceptions":[{"scope":"account_group","value":"research","mode":"audit"},{"scope":"channel","value":"12","mode":"replace"},{"scope":"model","value":"quiet","mode":"off"}]}`
	policy, err = parseConversationAuditPolicy(unified)
	require.NoError(t, err)
	assert.Empty(t, policy.Categories)
	assert.True(t, policy.MaskReplies)
	assert.Equal(t, "[STAFF]", policy.Rules[0].Replacement)
	mode, matches = policy.Resolve("research", "personal", "gen", 12)
	assert.Equal(t, "replace", mode)
	assert.Len(t, matches, 2)
	mode, matches = policy.Resolve("other", "research", "quiet", 7)
	assert.Equal(t, "off", mode)
	assert.Len(t, matches, 1)
	mode, matches = policy.Resolve("other", "research", "gen", 7)
	assert.Equal(t, "block", mode)
	assert.Empty(t, matches)
	for path, value := range map[string]any{
		"exceptions.0.scope": "unknown", "exceptions.1.value": "0", "version": 3,
		"categories": []string{"made_up"}, "final_check": "maybe",
		"profiles": []map[string]any{{"id": "stale"}}, "groups": map[string]string{"ghost": "off"},
	} {
		raw, err := sjson.Set(unified, path, value)
		require.NoError(t, err)
		_, err = parseConversationAuditPolicy(raw)
		assert.Error(t, err, path)
	}
	encoded, err := common.Marshal(policy)
	require.NoError(t, err)
	canonical, err := sjson.Set(unified, "detector", "regex")
	require.NoError(t, err)
	canonical, err = sjson.Set(canonical, "regex_source", "custom")
	require.NoError(t, err)
	assert.JSONEq(t, canonical, string(encoded))
}

func TestUnifiedConversationPolicyPersistenceAcrossDatabases(t *testing.T) {
	const key = operation_setting.ConversationAuditPolicyOption
	const legacy = `{"default_mode":"replace","groups":{"research":"audit"},"rules":[]}`
	previous := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(previous) })
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			require.NoError(t, db.AutoMigrate(&retentionReleasedOption{}))
			t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&Option{})) })
			require.NoError(t, db.Create(&Option{Key: key, Value: legacy}).Error)
			require.NoError(t, db.Create(&Option{Key: "another-option", Value: "preserve"}).Error)
			policy, err := parseConversationAuditPolicy(requireOptionValue(t, db, key))
			require.NoError(t, err)
			require.Equal(t, 2, policy.Version)
			policy.MaskReplies = true
			policy.RuleTypes = map[string]bool{}
			policy.Detector = "regex"
			policy.RegexSource = "custom"
			policy.Allowlist = operation_setting.ConversationAuditAllowlist{{Type: "ip_cidr", Value: "192.0.2.0/24"}}
			policy.Exceptions = append(policy.Exceptions, operation_setting.ConversationAuditException{Scope: "channel", Value: "23", Mode: "replace"})
			encoded, err := common.Marshal(policy)
			require.NoError(t, err)
			common.OptionMapRWMutex.Lock()
			if common.OptionMap == nil {
				common.OptionMap = make(map[string]string)
			}
			common.OptionMapRWMutex.Unlock()
			for range 2 {
				require.NoError(t, UpdateOptionsBulk(map[string]string{key: string(encoded)}))
				saved := requireOptionValue(t, db, key)
				require.NoError(t, updateOptionMap(key, saved))
				live := operation_setting.GetConversationAuditPolicy()
				mode, matched := live.Resolve("research", "", "", 23)
				assert.Equal(t, "replace", mode)
				assert.Len(t, matched, 2)
				assert.True(t, live.MaskReplies)
				assert.Equal(t, "regex", live.Detector)
				assert.Equal(t, "custom", live.RegexSource)
				assert.NotNil(t, live.RuleTypes)
				assert.Empty(t, live.RuleTypes)
				assert.Equal(t, "ip_cidr", live.Allowlist.Match("ip", "192.0.2.8"))
			}
			// The previous gateway accepted this raw option and supplied the missing
			// reserved switch in memory. Startup must still activate its existing rule.
			const oldPartial = `{"version":2,"detector":"regex","regex_source":"custom","default_mode":"block","categories":[],"replacement":"[MASK]","final_check":"reject","rule_types":{"custom:Project":false},"rules":[{"name":"token","pattern":"TOK","category":"api_key"}]}`
			require.NoError(t, db.Model(&Option{}).Where(&Option{Key: key}).Update("value", oldPartial).Error)
			require.NoError(t, updateOptionMap(key, requireOptionValue(t, db, key)))
			active := operation_setting.GetConversationAuditPolicy()
			assert.True(t, active.HasDetectors())
			assert.Equal(t, map[string]bool{"api_key": true, "custom:Project": false}, active.EffectiveRuleTypes(nil))
			assert.Equal(t, "preserve", requireOptionValue(t, db, "another-option"))
		})
	}
}
