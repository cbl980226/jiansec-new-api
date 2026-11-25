package controller

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type conversationPageQuery struct {
	model.ConversationFilter
	Page     int `form:"p" binding:"min=1,max=1000000"`
	PageSize int `form:"page_size" binding:"min=1,max=100"`
}

func ListConversationRecords(c *gin.Context) {
	query := conversationPageQuery{Page: 1, PageSize: 20}
	if err := c.ShouldBindQuery(&query); err != nil ||
		(query.StartTimestamp > 0 && query.EndTimestamp > 0 && query.StartTimestamp > query.EndTimestamp) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid conversation filters"))
		return
	}
	items, total, err := model.ListConversationRecords(c.Request.Context(), query.ConversationFilter, (query.Page-1)*query.PageSize, query.PageSize)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load conversation records"))
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total, "p": query.Page, "page_size": query.PageSize})
}

func ListConversationPrivacyHits(c *gin.Context) {
	query := struct {
		model.ConversationPrivacyFilter
		Page     int `form:"p" binding:"min=1,max=1000000"`
		PageSize int `form:"page_size" binding:"min=1,max=100"`
	}{Page: 1, PageSize: 20}
	if err := c.ShouldBindQuery(&query); err != nil || (query.EndTimestamp > 0 && query.StartTimestamp > query.EndTimestamp) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid conversation filters"))
		return
	}
	items, total, err := model.ListConversationPrivacyHits(c.Request.Context(), query.ConversationPrivacyFilter, (query.Page-1)*query.PageSize, query.PageSize)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load conversation records"))
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total, "p": query.Page, "page_size": query.PageSize})
}

func ListConversationModels(c *gin.Context) {
	models, err := model.ListConversationModels(c.Request.Context())
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load conversation records"))
		return
	}
	common.ApiSuccess(c, models)
}

func GetConversationRecord(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Conversation record not found"))
		return
	}
	item, err := model.GetConversationRecord(c.Request.Context(), id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Conversation record not found"))
		return
	}
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load conversation record"))
		return
	}
	common.ApiSuccess(c, item)
}

func ListConversationSession(c *gin.Context) {
	query := conversationPageQuery{Page: 1, PageSize: 20}
	if err := c.ShouldBindQuery(&query); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid conversation filters"))
		return
	}
	key := c.Param("key")
	if len(key) != 64 {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Conversation record not found"))
		return
	}
	items, total, err := model.ListConversationSession(c.Request.Context(), key, (query.Page-1)*query.PageSize, query.PageSize)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Conversation record not found"))
		return
	}
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load conversation session"))
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total, "p": query.Page, "page_size": query.PageSize})
}

func ListSessionPrivacyHits(c *gin.Context) {
	key := c.Param("key")
	if len(key) != 64 {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Conversation record not found"))
		return
	}
	items, err := model.ListSessionPrivacyHits(c.Request.Context(), key)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Conversation record not found"))
		return
	}
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load conversation session"))
		return
	}
	common.ApiSuccess(c, items)
}

func GetConversationRetentionSettings(c *gin.Context) {
	common.ApiSuccess(c, operation_setting.ConversationRetentionSnapshot())
}

// The previous dashboard round-trips fields it does not edit. Give it a group
// map to render alongside the unified form's exceptions without persisting two
// sources of truth.
type dashboardAuditPolicy struct {
	*operation_setting.ConversationAuditPolicy
	Groups map[string]string `json:"groups"`
}

func currentDashboardAuditPolicy() dashboardAuditPolicy {
	policy := operation_setting.GetConversationAuditPolicy()
	return dashboardAuditPolicy{ConversationAuditPolicy: policy, Groups: policy.AccountGroupModes()}
}

func GetConversationAuditPolicy(c *gin.Context) {
	common.ApiSuccess(c, currentDashboardAuditPolicy())
}

func UpdateConversationAuditPolicy(c *gin.Context) {
	var policy operation_setting.ConversationAuditPolicy
	if err := c.ShouldBindJSON(&policy); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid conversation audit policy"))
		return
	}
	if saveConversationAuditPolicy(c, &policy, map[string]string{}) {
		GetConversationAuditPolicy(c)
	}
}

type conversationAuditSettings struct {
	Policy    *operation_setting.ConversationAuditPolicy     `json:"policy"`
	Retention operation_setting.ConversationRetentionSetting `json:"retention"`
}

func GetConversationAuditSettings(c *gin.Context) {
	common.ApiSuccess(c, gin.H{"policy": currentDashboardAuditPolicy(), "retention": operation_setting.ConversationRetentionSnapshot()})
}

func UpdateConversationAuditSettings(c *gin.Context) {
	var settings conversationAuditSettings
	if err := c.ShouldBindJSON(&settings); err != nil || settings.Policy == nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid conversation audit policy"))
		return
	}
	if err := settings.Retention.Validate(); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if saveConversationAuditPolicy(c, settings.Policy, settings.Retention.Options()) {
		GetConversationAuditSettings(c)
	}
}

func saveConversationAuditPolicy(c *gin.Context, policy *operation_setting.ConversationAuditPolicy, options map[string]string) bool {
	current := operation_setting.GetConversationAuditPolicy()
	if policy.Version == 2 && policy.Groups != nil {
		// Old clients change groups and echo exceptions. Unified clients change
		// exceptions and may echo groups. Compare both with the current map.
		before := current.AccountGroupModes()
		after := policy.AccountGroupModes()
		if !maps.Equal(policy.Groups, before) && !maps.Equal(policy.Groups, after) {
			if !maps.Equal(after, before) {
				common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Audit settings have changed. Reload the page and try again."))
				return false
			}
			policy.SetAccountGroupModes(policy.Groups)
		}
		policy.Groups = nil
	}
	if policy.Version == 0 || policy.Version == 1 {
		if current.Version == 2 {
			// Pre-upgrade forms post the entire old policy even for a retention
			// change. A differing snapshot could overwrite migrated protection.
			if len(policy.Profiles) != 0 || len(options) > 0 && (policy.DefaultMode != current.DefaultMode ||
				!slices.Equal(policy.Rules, current.Rules) || !maps.Equal(policy.Groups, current.AccountGroupModes())) {
				common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Audit settings have changed. Reload the page and try again."))
				return false
			}
			merged := *current
			merged.DefaultMode = policy.DefaultMode
			merged.Rules = slices.Clone(policy.Rules)
			for i := range merged.Rules {
				for _, previous := range current.Rules {
					if previous.Name == merged.Rules[i].Name {
						merged.Rules[i].Replacement = previous.Replacement
						break
					}
				}
			}
			if policy.Groups != nil {
				merged.SetAccountGroupModes(policy.Groups)
			}
			policy = &merged
		} else {
			policy.Profiles, policy.ChannelProfileOrder = current.Profiles, current.ChannelProfileOrder
		}
	}
	encoded, err := common.Marshal(policy)
	if err == nil {
		options[operation_setting.ConversationAuditPolicyOption] = string(encoded)
		err = model.UpdateOptionsBulk(options)
	}
	if err == nil {
		return true
	}
	var message *common.Message
	if errors.As(err, &message) {
		common.ApiErrorStatus(c, http.StatusBadRequest, message)
	} else {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to save conversation audit policy"))
	}
	return false
}

func UpdateConversationRetentionSettings(c *gin.Context) {
	var input struct {
		RetentionDays     int  `json:"retention_days"`
		BodyRetentionDays *int `json:"body_retention_days"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Conversation retention must be between 1 and 3650 days"))
		return
	}
	// Legacy clients send one period which applies to both records and bodies.
	setting := operation_setting.ConversationRetentionSetting{RetentionDays: input.RetentionDays, BodyRetentionDays: input.RetentionDays}
	if input.BodyRetentionDays != nil {
		setting.BodyRetentionDays = *input.BodyRetentionDays
	}
	if err := setting.Validate(); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if err := model.UpdateOptionsBulk(setting.Options()); err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to update conversation retention settings"))
		return
	}
	GetConversationRetentionSettings(c)
}

func CreateConversationCleanup(c *gin.Context) {
	var input struct {
		Scope           string  `json:"scope"`
		BeforeTimestamp *int64  `json:"before_timestamp"`
		RecordIDs       []int64 `json:"record_ids"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	// Older dashboard clients send only the cutoff timestamp.
	payload := model.ConversationCleanup{Scope: input.Scope}
	if payload.Scope == "" {
		payload.Scope = model.CleanupConversationsBefore
	}
	switch payload.Scope {
	case model.CleanupConversationsBefore:
		if input.BeforeTimestamp == nil || *input.BeforeTimestamp <= 0 || *input.BeforeTimestamp > common.GetTimestamp() || input.RecordIDs != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("A valid cleanup cutoff is required"))
			return
		}
		payload.BeforeTimestamp = *input.BeforeTimestamp
	case model.CleanupSelectedConversations:
		if len(input.RecordIDs) > 1000 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Select up to 1000 conversations or standalone requests at a time."))
			return
		}
		if input.BeforeTimestamp != nil || len(input.RecordIDs) == 0 || slices.Min(input.RecordIDs) <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		slices.Sort(input.RecordIDs)
		payload.RecordIDs = slices.Compact(input.RecordIDs)
	case model.CleanupAllConversations:
		if input.BeforeTimestamp != nil || input.RecordIDs != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	var err error
	payload.MaxRecordID, err = model.LatestConversationRecordID(c.Request.Context())
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to start conversation cleanup"))
		return
	}
	task, created, err := service.EnqueueSystemTask(model.SystemTaskTypeConversationCleanup, payload)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to start conversation cleanup"))
		return
	}
	if !created {
		var active model.ConversationCleanup
		if err := task.DecodePayload(&active); err != nil {
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load conversation cleanup task"))
			return
		}
		// A retry follows the original task's snapshot even after new records arrive.
		if active.Scope != payload.Scope || active.BeforeTimestamp != payload.BeforeTimestamp ||
			!slices.Equal(active.RecordIDs, payload.RecordIDs) {
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("A conversation cleanup task is already running. Try again after it finishes."))
			return
		}
	}
	common.ApiSuccess(c, gin.H{"task_id": task.TaskID})
}

func GetConversationCleanup(c *gin.Context) {
	task, err := model.GetSystemTaskByTaskID(c.Param("id"))
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load conversation cleanup task"))
		return
	}
	if task == nil || task.Type != model.SystemTaskTypeConversationCleanup {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Conversation cleanup task not found"))
		return
	}
	common.ApiSuccess(c, task.ToResponse())
}
