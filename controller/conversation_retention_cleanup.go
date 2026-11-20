package controller

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

type conversationCleanupHandler struct{}

func (conversationCleanupHandler) Type() string  { return model.SystemTaskTypeConversationCleanup }
func (conversationCleanupHandler) Enabled() bool { return true }
func (conversationCleanupHandler) Interval() time.Duration {
	return model.ConversationRetentionScanInterval
}
func (conversationCleanupHandler) NewPayload() any {
	settings := operation_setting.ConversationRetentionSnapshot()
	recordDays := max(1, min(settings.RetentionDays, 3650))
	bodyDays := max(1, min(settings.BodyRetentionDays, recordDays))
	now := common.GetTimestamp()
	return model.ConversationCleanup{
		BeforeTimestamp:     now - int64(recordDays)*86400,
		BodyBeforeTimestamp: now - int64(bodyDays)*86400,
	}
}

func (conversationCleanupHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	var payload model.ConversationCleanup
	var runErr error
	var deleted, expiredBodies int64
	defer func() {
		status := model.SystemTaskStatusSucceeded
		errorCode := ""
		if runErr != nil {
			status = model.SystemTaskStatusFailed
			errorCode = "conversation_cleanup_failed"
			service.NotifyConversationRetentionFailure(task.TaskID, "cleanup")
		}
		if err := model.FinishSystemTask(task.TaskID, runnerID, status, conversationCleanupResult{DeletedCount: deleted, ExpiredBodyCount: expiredBodies}, errorCode); err != nil {
			service.NotifyConversationRetentionFailure(task.TaskID, "cleanup")
		}
	}()
	if runErr = task.DecodePayload(&payload); runErr != nil {
		return
	}
	if (payload.Scope == "" || payload.Scope == model.CleanupConversationsBefore) && payload.BeforeTimestamp <= 0 {
		runErr = common.NewMessage("A valid cleanup cutoff is required")
		return
	}
	var total int64
	total, runErr = payload.Count(ctx)
	if runErr != nil {
		return
	}
	state := service.LogCleanupState{Total: total, Remaining: total}
	recordsDone := false
	for {
		if runErr = ctx.Err(); runErr != nil {
			return
		}
		var batch int64
		if !recordsDone {
			batch, runErr = payload.DeleteBatch(ctx, 100)
			if runErr != nil {
				return
			}
			recordsDone = batch == 0
			deleted += batch
		}
		if recordsDone && payload.Scope == "" && payload.BodyBeforeTimestamp > payload.BeforeTimestamp {
			batch, runErr = model.ExpireConversationBodiesBatch(ctx, payload.BodyBeforeTimestamp, 100)
			if runErr != nil {
				return
			}
			expiredBodies += batch
		}
		state.Processed = deleted + expiredBodies
		state.Total = max(state.Total, state.Processed)
		state.Remaining = max(0, state.Total-state.Processed)
		state.Progress = 100
		if batch > 0 && state.Total > 0 {
			state.Progress = min(99, int(state.Processed*100/state.Total))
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
	DeletedCount     int64 `json:"deleted_count"`
	ExpiredBodyCount int64 `json:"expired_body_count,omitempty"`
}
