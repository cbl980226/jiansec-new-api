package controller

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

type conversationCleanupPayload struct {
	BeforeTimestamp int64 `json:"before_timestamp"`
}

type conversationCleanupHandler struct{}

func (conversationCleanupHandler) Type() string            { return model.SystemTaskTypeConversationCleanup }
func (conversationCleanupHandler) Enabled() bool           { return true }
func (conversationCleanupHandler) Interval() time.Duration { return 24 * time.Hour }
func (conversationCleanupHandler) NewPayload() any {
	days := max(1, min(operation_setting.GetConversationRetentionSetting().RetentionDays, 3650))
	return conversationCleanupPayload{BeforeTimestamp: common.GetTimestamp() - int64(days)*24*60*60}
}

func (conversationCleanupHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	var payload conversationCleanupPayload
	var runErr error
	var deleted int64
	defer func() {
		status := model.SystemTaskStatusSucceeded
		errorCode := ""
		if runErr != nil {
			status = model.SystemTaskStatusFailed
			errorCode = "conversation_cleanup_failed"
			service.NotifyConversationRetentionFailure(task.TaskID, "cleanup")
		}
		if err := model.FinishSystemTask(task.TaskID, runnerID, status, conversationCleanupResult{DeletedCount: deleted}, errorCode); err != nil {
			service.NotifyConversationRetentionFailure(task.TaskID, "cleanup")
		}
	}()
	if runErr = task.DecodePayload(&payload); runErr != nil {
		return
	}
	if payload.BeforeTimestamp <= 0 {
		runErr = common.NewMessage("A valid cleanup cutoff is required")
		return
	}
	var total int64
	total, runErr = model.CountExpiredConversations(ctx, payload.BeforeTimestamp)
	if runErr != nil {
		return
	}
	state := service.LogCleanupState{Total: total, Remaining: total}
	for {
		if runErr = ctx.Err(); runErr != nil {
			return
		}
		var batch int64
		batch, runErr = model.DeleteExpiredConversationsBatch(ctx, payload.BeforeTimestamp, 100)
		if runErr != nil {
			return
		}
		deleted += batch
		state.Processed = deleted
		state.Total = max(state.Total, deleted)
		state.Remaining = max(0, state.Total-deleted)
		state.Progress = 100
		if batch > 0 && state.Total > 0 {
			state.Progress = min(99, int(deleted*100/state.Total))
		}
		if runErr = model.UpdateSystemTaskState(task.TaskID, runnerID, state); runErr != nil {
			return
		}
		if batch == 0 {
			return
		}
	}
}

type conversationCleanupResult struct {
	DeletedCount int64 `json:"deleted_count"`
}
