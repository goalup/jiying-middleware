// taskq_manage.go: 任务重试、删除、重置、kick、fail 与选择绑定。
package core

import (
	"context"
	"fmt"
	"time"
)

func RetryTaskAs(id, actor string, all bool) error {
	tasks.mu.Lock()
	t := tasks.items[id]
	if !taskAccessibleLocked(t, actor, all) {
		tasks.mu.Unlock()
		return fmt.Errorf("任务不存在或无权操作")
	}
	status := normalizeTaskStatus(t.Status)
	if status == taskRunning || status == taskQueued || status == taskRetrying {
		tasks.mu.Unlock()
		return fmt.Errorf("任务正在等待或执行中")
	}
	t.Status = taskQueued
	t.Confirm = false
	t.RetryCount++
	t.Attempt = 0
	t.ErrorCode = ""
	t.Error = ""
	t.NextRetryAt = ""
	t.CanceledAt = ""
	t.FinishedAt = ""
	t.enqueuedAt = taskNow()
	t.UpdatedAt = taskNow().UTC().Format(time.RFC3339)
	tasks.saveLocked()
	tasks.mu.Unlock()
	kickTaskLoop()
	return nil
}

// RetryTask 以系统身份重试任务，仅供内部命令与测试使用。
func RetryTask(id string) error {
	return RetryTaskAs(id, "", true)
}

// DeleteTaskAs 按操作者权限删除任务，非主控只能删除自己的任务。
func DeleteTaskAs(id, actor string, all bool) bool {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	if !taskAccessibleLocked(tasks.items[id], actor, all) {
		return false
	}
	delete(tasks.items, id)
	out := tasks.order[:0]
	for _, oid := range tasks.order {
		if oid != id {
			out = append(out, oid)
		}
	}
	tasks.order = out
	tasks.saveLocked()
	return true
}

// DeleteTask 以系统身份删除任务，仅供内部命令与测试使用。
func DeleteTask(id string) bool {
	return DeleteTaskAs(id, "", true)
}

func kickTaskLoop() {
	select {
	case tasks.wake <- struct{}{}:
	default:
	}
}

// resetTaskQueue 清空内存任务队列，供测试隔离使用；不会停止已启动的消费协程。
func resetTaskQueue() {
	tasks.mu.Lock()
	tasks.items = map[string]*Task{}
	tasks.order = nil
	tasks.waits = map[string]chan *Task{}
	tasks.runs = map[string]context.CancelFunc{}
	tasks.mu.Unlock()
}

// failTasksForConversation 结束某会话下等待执行或待确认的任务，用于话题关闭后的收尾。
func failTasksForConversation(convID string) {
	if convID == "" {
		return
	}
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	changed := false
	for _, id := range tasks.order {
		t := tasks.items[id]
		if t == nil || t.ConversationID != convID {
			continue
		}
		if normalizeTaskStatus(t.Status) == taskQueued || t.Confirm {
			t.Status = taskFailed
			t.Result = "话题已关闭"
			t.Error = t.Result
			t.Confirm = false
			now := taskNow().UTC().Format(time.RFC3339)
			t.FinishedAt = now
			t.UpdatedAt = now
			changed = true
		}
	}
	if changed {
		tasks.saveLocked()
	}
}

func bindChoice(choiceMessageID string, task *Task) {
	if choiceMessageID == "" || task == nil || task.ID == "" {
		return
	}
	pruneChoiceWaits()
	choiceWaits.Store(choiceMessageID, choiceWait{
		TaskID:         task.ID,
		UserID:         task.UserID,
		ConversationID: task.ConversationID,
		CreatedAt:      time.Now(),
	})
}
