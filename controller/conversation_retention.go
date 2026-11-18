package controller

import (
	"errors"
	"net/http"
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

func GetConversationRetentionSettings(c *gin.Context) {
	common.ApiSuccess(c, operation_setting.GetConversationRetentionSetting())
}

func UpdateConversationRetentionSettings(c *gin.Context) {
	var setting operation_setting.ConversationRetentionSetting
	if err := c.ShouldBindJSON(&setting); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Conversation retention must be between 1 and 3650 days"))
		return
	}
	value := strconv.Itoa(setting.RetentionDays)
	if err := operation_setting.ValidateConversationRetentionDays(value); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if err := model.UpdateOptionsBulk(map[string]string{operation_setting.ConversationRetentionDaysOptionKey: value}); err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to update conversation retention settings"))
		return
	}
	common.ApiSuccess(c, operation_setting.GetConversationRetentionSetting())
}

func CreateConversationCleanup(c *gin.Context) {
	var payload conversationCleanupPayload
	if err := c.ShouldBindJSON(&payload); err != nil || payload.BeforeTimestamp <= 0 || payload.BeforeTimestamp > common.GetTimestamp() {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("A valid cleanup cutoff is required"))
		return
	}
	task, _, err := service.EnqueueSystemTask(model.SystemTaskTypeConversationCleanup, payload)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to start conversation cleanup"))
		return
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
