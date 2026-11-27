package model

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RetiredRequestRedactionPlugin identifies legacy instances and archived plugin versions.
const RetiredRequestRedactionPlugin = "request-redact"

// CheckConversationRedactionMigration prevents a replica from serving requests
// before the master has moved the legacy processor into the audit policy.
func CheckConversationRedactionMigration() error {
	var option Option
	if err := DB.Select("value").Where(&Option{Key: request_plugin_setting.InstancesOption}).Limit(1).Find(&option).Error; err != nil {
		return fmt.Errorf("read request processing settings to verify conversation redaction migration: %w", err)
	}
	if strings.TrimSpace(option.Value) == "" {
		return nil
	}
	var instances []struct {
		Plugin string `json:"plugin"`
	}
	if err := common.UnmarshalJsonStr(option.Value, &instances); err != nil {
		return fmt.Errorf("read request processing instances to verify conversation redaction migration: %w", err)
	}
	for _, instance := range instances {
		if instance.Plugin == RetiredRequestRedactionPlugin {
			return fmt.Errorf("the master node must migrate %s instances to the conversation audit policy before this replica can start", RetiredRequestRedactionPlugin)
		}
	}
	return nil
}

// MigrateConversationRedaction transfers the retired request processor's
// instances and channel binding order before the node loads its configuration.
func MigrateConversationRedaction() error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var options []Option
		keys := []any{request_plugin_setting.InstancesOption, operation_setting.ConversationAuditPolicyOption, setting.TaskPluginDisabledFactoryKeysKey}
		if err := lockForUpdate(tx).Where(clause.IN{Column: clause.Column{Name: "key"}, Values: keys}).Find(&options).Error; err != nil {
			return err
		}
		values := make(map[string]string, len(options))
		for _, option := range options {
			values[option.Key] = option.Value
		}
		var instances []json.RawMessage
		if raw := values[request_plugin_setting.InstancesOption]; strings.TrimSpace(raw) != "" {
			if err := common.UnmarshalJsonStr(raw, &instances); err != nil {
				return fmt.Errorf("read request processing instances: %w", err)
			}
		}
		remaining := make([]json.RawMessage, 0, len(instances))
		var redaction []request_plugin_setting.Instance
		before := make(map[string]string)
		// Read backwards so each migrated rule knows the next ordinary processor.
		next := "$end"
		for _, raw := range slices.Backward(instances) {
			if gjson.GetBytes(raw, "plugin").String() != RetiredRequestRedactionPlugin {
				remaining = append(remaining, raw)
				next = gjson.GetBytes(raw, "id").String()
				continue
			}
			var instance request_plugin_setting.Instance
			if err := common.Unmarshal(raw, &instance); err != nil {
				return fmt.Errorf("read request-redact instance: %w", err)
			}
			if instance.PluginScope != nil {
				return fmt.Errorf("request-redact instance %q uses a custom plugin scope; explicitly assign its intended groups, models or channels before upgrading", instance.Name)
			}
			before[instance.ID] = next
			redaction = append(redaction, instance)
		}
		slices.Reverse(remaining)
		slices.Reverse(redaction)
		disabled := setting.ParseTaskPluginDisabledFactoryKeys(values[setting.TaskPluginDisabledFactoryKeysKey])
		factoryDisabled := slices.Contains(disabled, RetiredRequestRedactionPlugin)
		var overrides []TaskPlugin
		if err := tx.Select("id", "version", "active", "enabled", "source_hash").Where(&TaskPlugin{Key: RetiredRequestRedactionPlugin, Active: true}).Find(&overrides).Error; err != nil {
			return err
		}
		upgraded := false
		savedPolicy := values[operation_setting.ConversationAuditPolicyOption]
		if len(instances) == 0 && gjson.Get(savedPolicy, "profiles.#").Int() == 1 {
			policy, err := parseConversationAuditPolicy(savedPolicy)
			if err != nil {
				return err
			}
			if policy.Version == 1 {
				policy = unifiedRedactionPolicy(policy, false)
			}
			if policy != nil && policy.Version == 2 {
				raw, err := common.Marshal(policy)
				if err != nil {
					return err
				}
				if err := tx.Save(&Option{Key: operation_setting.ConversationAuditPolicyOption, Value: string(raw)}).Error; err != nil {
					return err
				}
				upgraded = true
			}
		}
		if len(redaction) == 0 && !factoryDisabled && len(overrides) == 0 && !upgraded {
			return nil
		}
		available := !factoryDisabled
		for _, override := range overrides {
			if !override.Active || !override.Enabled {
				continue
			}
			available = true
			switch override.SourceHash {
			// Unmodified factory sources shipped in 7b857f5a1, 5c4ca019c and 17914af13.
			case "4edd19826e51b19a612d749d9d8ff116e902174f8d47b4ee10c5696d39410d0a",
				"4d6d7ce289e01141e874e3b7ef3a9830eda26e96fc74d156c639273b8c846146",
				"7eb11399865e1ce236cf0ac23ae6d5943b5dee730cb45d1a5c461480e40d9c28":
			default:
				return fmt.Errorf("request-redact version %s has custom JavaScript; export its source and disable the override before upgrading", override.Version)
			}
		}
		channelsChanged := false
		if len(redaction) > 0 {
			policy := operation_setting.ConversationAuditPolicy{DefaultMode: "off"}
			if raw, exists := values[operation_setting.ConversationAuditPolicyOption]; exists {
				parsed, err := operation_setting.ParseStoredConversationAuditPolicy(raw)
				if err != nil {
					return err
				}
				if parsed.Version == 2 {
					return fmt.Errorf("found retired request-redact instances alongside a unified audit policy; remove the obsolete bindings before starting")
				}
				policy = *parsed
			}
			profileIndex := make(map[string]int, len(redaction))
			for _, instance := range redaction {
				profileIndex[instance.ID] = len(policy.Profiles)
				policy.Profiles = append(policy.Profiles, operation_setting.ConversationRedactionProfile{
					ID: instance.ID, Name: instance.Name, Enabled: instance.Enabled && available,
					Global: instance.Global, Groups: instance.Groups, Models: instance.Models, Config: instance.Config, BeforeInstance: before[instance.ID],
				})
			}
			if err := migrateRedactionChannelBindings(tx, &policy, profileIndex); err != nil {
				return err
			}
			for _, index := range profileIndex {
				if len(policy.Profiles[index].Channels) > 0 {
					channelsChanged = true
					break
				}
			}
			encoded, err := common.Marshal(policy)
			if err != nil {
				return err
			}
			norm, err := parseConversationAuditPolicy(string(encoded))
			if err != nil {
				return fmt.Errorf("migrate request-redact settings: %w", err)
			}
			if len(remaining) == 0 && norm.Version == 1 && len(norm.Profiles) == 1 {
				if unified := unifiedRedactionPolicy(norm, false); unified != nil {
					norm = unified
				}
			}
			encoded, err = common.Marshal(norm)
			if err != nil {
				return err
			}
			if err := tx.Save(&Option{Key: operation_setting.ConversationAuditPolicyOption, Value: string(encoded)}).Error; err != nil {
				return err
			}
			encoded, err = common.Marshal(remaining)
			if err != nil {
				return err
			}
			if err := tx.Save(&Option{Key: request_plugin_setting.InstancesOption, Value: string(encoded)}).Error; err != nil {
				return err
			}
		}
		if factoryDisabled {
			keep := slices.DeleteFunc(disabled, func(key string) bool { return key == RetiredRequestRedactionPlugin })
			encoded, err := common.Marshal(keep)
			if err != nil {
				return err
			}
			if err = tx.Save(&Option{Key: setting.TaskPluginDisabledFactoryKeysKey, Value: string(encoded)}).Error; err != nil {
				return err
			}
		}
		if len(overrides) > 0 {
			// Keep the historical source for recovery; inactive records never enter plugin sync.
			if err := tx.Model(&TaskPlugin{}).Where(&TaskPlugin{Key: RetiredRequestRedactionPlugin, Active: true}).Update("active", false).Error; err != nil {
				return err
			}
			if err := bumpSyncTopic(tx, SyncTopicPlugins); err != nil {
				return err
			}
		}
		if channelsChanged {
			if err := bumpSyncTopic(tx, SyncTopicChannels); err != nil {
				return err
			}
		}
		if len(redaction) > 0 || factoryDisabled || upgraded {
			return bumpSyncTopic(tx, SyncTopicOptions)
		}
		return nil
	})
}

// Channel settings may contain keys this version does not know. Change just
// the binding list, preserving their data and the order of other processors.
func migrateRedactionChannelBindings(tx *gorm.DB, policy *operation_setting.ConversationAuditPolicy, indexes map[string]int) error {
	var channels []Channel
	return tx.Select("id", "setting").Where("setting IS NOT NULL AND setting <> ?", "").FindInBatches(&channels, 200, func(_ *gorm.DB, _ int) error {
		for _, channel := range channels {
			raw := *channel.Setting
			bindings := gjson.Get(raw, "request_plugins")
			if !bindings.IsArray() {
				continue
			}
			var moved, keep []string
			nextInstance := "$end"
			for _, item := range slices.Backward(bindings.Array()) {
				id := item.String()
				i, ok := indexes[id]
				if !ok {
					keep = append(keep, id)
					nextInstance = id
					continue
				}
				moved = append(moved, id)
				profile := &policy.Profiles[i]
				profile.Channels = append(profile.Channels, channel.Id)
				if profile.ChannelBeforeInstance == nil {
					profile.ChannelBeforeInstance = make(map[int]string)
				}
				profile.ChannelBeforeInstance[channel.Id] = nextInstance
			}
			if len(moved) == 0 {
				continue
			}
			slices.Reverse(moved)
			slices.Reverse(keep)
			if len(moved) > 1 {
				if policy.ChannelProfileOrder == nil {
					policy.ChannelProfileOrder = map[int][]string{}
				}
				policy.ChannelProfileOrder[channel.Id] = moved
			}
			var next string
			var err error
			if len(keep) == 0 {
				next, err = sjson.Delete(raw, "request_plugins")
			} else {
				next, err = sjson.Set(raw, "request_plugins", keep)
			}
			if err != nil {
				return err
			}
			if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).Update("setting", next).Error; err != nil {
				return err
			}
		}
		return nil
	}).Error
}

// A single standalone detector with one expressible scope can become the
// site's rule set. Keep compound scopes, ordered processors and scoped replies
// intact until an administrator explicitly chooses new unified settings.
func unifiedRedactionPolicy(old *operation_setting.ConversationAuditPolicy, keepProcessorOrder bool) *operation_setting.ConversationAuditPolicy {
	profile := old.Profiles[0]
	if !profile.Enabled || old.DefaultMode != "off" || len(old.Groups) > 0 || len(old.Rules) > 0 ||
		(keepProcessorOrder && (profile.BeforeInstance != "" || len(profile.ChannelBeforeInstance) > 0)) ||
		(!profile.Global && (len(profile.Models) > 0 || len(profile.Groups)+len(profile.Channels) == 0)) {
		return nil
	}
	var config struct {
		Categories  []string                                    `json:"categories"`
		Rules       []struct{ ID, Pattern, Replacement string } `json:"rules"`
		Replacement string                                      `json:"replacement"`
		FinalCheck  string                                      `json:"finalCheck"`
		Replies     bool                                        `json:"replies"`
	}
	if err := common.Unmarshal(profile.Config, &config); err != nil {
		return nil
	}
	// Legacy rules inspect the previous rule's output. With more than one
	// detector, a custom expression can consume a marker or overlap a built-in
	// match. Unified rules all inspect the original text.
	if len(config.Rules) > 0 && len(config.Categories)+len(config.Rules) > 1 {
		return nil
	}
	global := profile.Global && len(profile.Models) == 0
	if (config.Replies && !global) || slices.Contains(config.Categories, "ipv4") {
		return nil
	}
	policy := operation_setting.ConversationAuditPolicy{Version: 2, DefaultMode: "off", Categories: config.Categories,
		Replacement: config.Replacement, FinalCheck: config.FinalCheck, MaskReplies: config.Replies,
		Exceptions: []operation_setting.ConversationAuditException{}, Rules: []operation_setting.ConversationAuditRule{}}
	if global {
		policy.DefaultMode = "replace"
	} else if profile.Global {
		for _, modelName := range profile.Models {
			policy.Exceptions = append(policy.Exceptions, operation_setting.ConversationAuditException{Scope: "model", Value: modelName, Mode: "replace"})
		}
	} else {
		for _, group := range profile.Groups {
			policy.Exceptions = append(policy.Exceptions, operation_setting.ConversationAuditException{Scope: "route_group", Value: group, Mode: "replace"})
		}
		for _, id := range profile.Channels {
			policy.Exceptions = append(policy.Exceptions, operation_setting.ConversationAuditException{Scope: "channel", Value: strconv.Itoa(id), Mode: "replace"})
		}
	}
	for i, rule := range config.Rules {
		name := rule.ID
		if name == "" {
			name = fmt.Sprintf("rule-%d", i+1)
		}
		policy.Rules = append(policy.Rules, operation_setting.ConversationAuditRule{Name: name, Category: "custom", Pattern: rule.Pattern, Replacement: rule.Replacement})
	}
	// Older profiles allowed duplicate names and scopes that the new editor
	// rejects. Validate before replacing any of their settings.
	raw, err := common.Marshal(policy)
	if err != nil {
		return nil
	}
	unified, err := operation_setting.ParseConversationAuditPolicy(string(raw))
	if err != nil {
		return nil
	}
	return unified
}
