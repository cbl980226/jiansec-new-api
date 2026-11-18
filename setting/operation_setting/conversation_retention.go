package operation_setting

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const ConversationRetentionDaysOptionKey = "conversation_retention_setting.retention_days"

type ConversationRetentionSetting struct {
	RetentionDays int `json:"retention_days"`
}

var conversationRetentionSetting = ConversationRetentionSetting{RetentionDays: 90}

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
