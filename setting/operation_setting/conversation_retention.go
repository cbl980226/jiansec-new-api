package operation_setting

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	ConversationRetentionDaysOptionKey     = "conversation_retention_setting.retention_days"
	ConversationBodyRetentionDaysOptionKey = "conversation_retention_setting.body_retention_days"
	DefaultConversationRetentionDays       = 30
	DefaultConversationBodyRetentionDays   = 7
)

type ConversationRetentionSetting struct {
	RetentionDays     int `json:"retention_days"`
	BodyRetentionDays int `json:"body_retention_days"`
}

var conversationRetentionSetting = ConversationRetentionSetting{RetentionDays: DefaultConversationRetentionDays, BodyRetentionDays: DefaultConversationBodyRetentionDays}

func init() {
	config.GlobalConfig.Register("conversation_retention_setting", &conversationRetentionSetting)
}

func GetConversationRetentionSetting() *ConversationRetentionSetting {
	return &conversationRetentionSetting
}

func ValidateConversationRetentionDays(value string) error {
	days, err := strconv.Atoi(value)
	if err != nil || days < 1 || days > 3650 {
		return common.NewMessage("Conversation retention must be between 1 and 3650 days")
	}
	return nil
}

// ConversationRetentionSnapshot reads both periods under the option registry's lock.
func ConversationRetentionSnapshot() ConversationRetentionSetting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return conversationRetentionSetting
}

func (s ConversationRetentionSetting) Validate() error {
	if s.RetentionDays < 1 || s.RetentionDays > 3650 || s.BodyRetentionDays < 1 || s.BodyRetentionDays > 3650 {
		return common.NewMessage("Conversation retention must be between 1 and 3650 days")
	}
	if s.BodyRetentionDays > s.RetentionDays {
		return common.NewMessage("Body retention cannot exceed record retention.")
	}
	return nil
}

func (s ConversationRetentionSetting) Options() map[string]string {
	return map[string]string{
		ConversationRetentionDaysOptionKey:     strconv.Itoa(s.RetentionDays),
		ConversationBodyRetentionDaysOptionKey: strconv.Itoa(s.BodyRetentionDays),
	}
}
