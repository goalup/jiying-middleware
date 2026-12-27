// taskq_runtime.go: 任务 worker、调度、路由、执行、等待与安全执行。
package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func cronSourceActiveLocked(source string) bool {
	source = strings.TrimSpace(source)
	if source == "" {
		return false
	}
	for _, id := range tasks.order {
		t := tasks.items[id]
		if t == nil || t.Source != source {
			continue
		}
		status := normalizeTaskStatus(t.Status)
		if status == taskQueued || status == taskRunning || status == taskRetrying {
			return true
		}
	}
	return false
}

func (q *taskQueue) loop() {
	for {
		t := q.next()
		if t == nil {
			q.mu.Lock()
			wait := taskNextWaitLocked(q, taskNow())
			q.mu.Unlock()
			select {
			case <-q.wake:
			case <-time.After(wait):
			}
			continue
		}
		// 还有待执行任务时唤醒其他 worker，避免一个 worker 串行吞掉整批任务。
		if q.hasRunnable() {
			select {
			case q.wake <- struct{}{}:
			default:
			}
		}
		q.run(t)
	}
}

// hasRunnable 报告是否存在待执行任务；调用方不得持有 tasks.mu。
func (q *taskQueue) hasRunnable() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, id := range q.order {
		if t := q.items[id]; t != nil && taskRunnableLocked(t, taskNow()) {
			return true
		}
	}
	return false
}

func taskRunnableLocked(t *Task, now time.Time) bool {
	if t == nil || t.Confirm {
		return false
	}
	status := normalizeTaskStatus(t.Status)
	if status == taskQueued {
		return true
	}
	if status != taskRetrying {
		return false
	}
	if strings.TrimSpace(t.NextRetryAt) == "" {
		return true
	}
	at, err := time.Parse(time.RFC3339, t.NextRetryAt)
	return err != nil || !at.After(now)
}

func taskNextWaitLocked(q *taskQueue, now time.Time) time.Duration {
	wait := 30 * time.Second
	for _, id := range q.order {
		t := q.items[id]
		if t == nil || normalizeTaskStatus(t.Status) != taskRetrying || t.Confirm || strings.TrimSpace(t.NextRetryAt) == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, t.NextRetryAt)
		if err != nil {
			return 0
		}
		d := at.Sub(now)
		if d <= 0 {
			return 0
		}
		if d < wait {
			wait = d
		}
	}
	return wait
}

func (q *taskQueue) next() *Task {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := taskNow()
	for _, id := range q.order {
		t := q.items[id]
		if t != nil && taskRunnableLocked(t, now) {
			t.Status = taskRunning
			if t.Attempt < 1 {
				t.Attempt = 1
			}
			t.StartedAt = now.UTC().Format(time.RFC3339)
			t.UpdatedAt = t.StartedAt
			t.NextRetryAt = ""
			t.Error = ""
			t.CanceledAt = ""
			t.ErrorCode = ""
			q.saveLocked()
			cp := *t
			observeTaskPicked(t)
			return &cp
		}
	}
	return nil
}

// taskRoute 解析任务执行所需的应用，并报告是否需要把归属写回会话映射。
// 账号会话可以回退默认应用执行，但不能因此被改写成应用归属。
func taskRoute(t *Task) (appID string, remember bool) {
	if t == nil {
		return "", false
	}
	appID = strings.TrimSpace(t.AppID)
	if appID == "" {
		appID = appIDForConversation(t.ConversationID)
	}
	if appID == "" || t.ConversationID == "" {
		return appID, false
	}
	return appID, !IsAccountConversation(t.ConversationID)
}

func (q *taskQueue) run(t *Task) {
	started := taskNow()
	appID, remember := taskRoute(t)
	if remember {
		rememberConvApp(t.ConversationID, appID)
	}
	parent, cancelRun := context.WithCancel(context.Background())
	timeout := taskRunTimeoutFn()
	if t.timeout > 0 {
		timeout = t.timeout
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	q.mu.Lock()
	q.runs[t.ID] = func() {
		cancel()
		cancelRun()
	}
	q.mu.Unlock()
	result, err := safeExecute(func() (string, error) {
		if cronCmdID := cronTaskSourceID(t.Source); cronCmdID != "" {
			return runCronQueuedTask(ctx, t, cronCmdID)
		}
		return taskExecute(ctx, t.Feature, t.Args, t.UserID, t.ConversationID, appID, t.WebhookBody)
	})
	cancel()
	cancelRun()
	// 功能输出可能包含脚本回显的凭据；任务详情与审计统一使用脱敏后的文本。
	result = redactSecretText(result)
	q.mu.Lock()
	cur := q.items[t.ID]
	q.removeRunLocked(t.ID)
	text := result
	finishedStatus := taskFailed
	wasRetrying := false
	if cur != nil {
		if normalizeTaskStatus(cur.Status) == taskCanceled {
			waiter := q.waits[t.ID]
			q.mu.Unlock()
			observeTaskFinished(taskCanceled, taskNow().Sub(started))
			q.notifyWaiter(t.ID, waiter, true)
			return
		}
		finished := taskNow().UTC()
		cur.FinishedAt = finished.Format(time.RFC3339)
		cur.UpdatedAt = cur.FinishedAt
		cur.DurationMS = taskNow().Sub(started).Milliseconds()
		if err != nil {
			cur.Status = taskFailed
			cur.Result = redactSecretText(err.Error())
			cur.Error = cur.Result
			cur.ErrorCode = "EXECUTION_FAILED"
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				cur.ErrorCode = "EXECUTION_TIMEOUT"
			}
			text = "失败: " + redactSecretText(err.Error())
			if cur.Attempt <= cur.MaxRetries {
				backoffAttempt := cur.Attempt - 1
				cur.Attempt++
				cur.Status = taskRetrying
				cur.NextRetryAt = finished.Add(taskRetryBackoff(backoffAttempt)).Format(time.RFC3339)
				cur.FinishedAt = ""
				text = ""
				wasRetrying = true
			} else if cur.MaxRetries > 0 {
				cur.Status = taskDeadLetter
			}
		} else {
			cur.Status = taskSucceeded
			cur.Result = result
			cur.Error = ""
			cur.ErrorCode = ""
		}
		finishedStatus = cur.Status
		q.saveLocked()
	}
	if cronCmdID := cronTaskSourceID(t.Source); cronCmdID != "" {
		recordCronTaskOutcome(cronCmdID, t.ID, finishedStatus, result, err)
	}
	conv := t.ConversationID
	reply := t.ReplyTo
	waiter := q.waits[t.ID]
	q.mu.Unlock()
	observeTaskFinished(finishedStatus, taskNow().Sub(started))
	if t.Silent {
		if wasRetrying {
			kickTaskLoop()
			return
		}
		q.notifyWaiter(t.ID, waiter, true)
		// 静默任务报完结果即从队列清除，只保留在内存环形缓冲中供排查。
		DeleteTask(t.ID)
		return
	}
	if wasRetrying {
		return
	}
	if conv != "" && clientForConv(conv) != nil && text != "" && !topicClosed(conv) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = SendTextToConv(ctx, conv, reply, text)
		cancel()
	}
}

// safeExecute 兜底 recover：任务消费是单条长驻协程，单个功能 panic
// 若放任上抛会终止整个队列，后续任务将永远不再被消费。
func safeExecute(run func() (string, error)) (result string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("功能执行异常: %v", r)
		}
	}()
	return run()
}

// waitableTaskStatus 判断任务是否已进入终态。调用方必须持有 tasks.mu。
func waitableTaskStatus(status string) bool {
	switch status {
	case taskSucceeded, taskFailed, taskTimeout, taskCanceled, taskDeadLetter:
		return true
	}
	return false
}

// WaitForTaskDone 等待任务进入终态并返回最终副本；仅用于静默（Agent 工具）任务。
// 任务已完成则立即返回，否则注册完成通知；超时或调用方上下文取消后返回当前快照。
func WaitForTaskDone(id string, timeout time.Duration) *Task {
	return WaitForTaskDoneContext(context.Background(), id, timeout)
}

// WaitForTaskDoneContext 与 WaitForTaskDone 相同，但会响应调用方上下文取消，
// 避免 Agent 请求已经结束时仍在后台阻塞等待任务。
func WaitForTaskDoneContext(ctx context.Context, id string, timeout time.Duration) *Task {
	ch := make(chan *Task, 1)
	tasks.mu.Lock()
	t := tasks.items[id]
	if t != nil && waitableTaskStatus(t.Status) {
		cp := *t
		tasks.mu.Unlock()
		return &cp
	}
	if ctx.Err() != nil {
		if t != nil {
			cp := *t
			tasks.mu.Unlock()
			return &cp
		}
		tasks.mu.Unlock()
		return nil
	}
	tasks.waits[id] = ch
	tasks.mu.Unlock()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case cp := <-ch:
		return cp
	case <-ctx.Done():
	case <-timer.C:
	}
	tasks.mu.Lock()
	delete(tasks.waits, id)
	t = tasks.items[id]
	var cp *Task
	if t != nil {
		c := *t
		cp = &c
	}
	tasks.mu.Unlock()
	return cp
}

func ConfirmTask(id string, ok bool) error {
	tasks.mu.Lock()
	t := tasks.items[id]
	if t == nil {
		tasks.mu.Unlock()
		return fmt.Errorf("任务不存在")
	}
	conv := t.ConversationID
	reply := t.ReplyTo
	if !ok {
		t.Status = taskCanceled
		t.Result = "已取消"
		t.Confirm = false
		t.ErrorCode = "TASK_CANCELED"
		t.CanceledAt = taskNow().UTC().Format(time.RFC3339)
		t.UpdatedAt = t.CanceledAt
		tasks.saveLocked()
		tasks.mu.Unlock()
		if conv != "" && clientForConv(conv) != nil && !topicClosed(conv) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = SendTextToConv(ctx, conv, reply, "已取消")
			cancel()
		}
		return nil
	}
	t.Confirm = false
	t.Status = taskQueued
	t.UpdatedAt = taskNow().UTC().Format(time.RFC3339)
	tasks.saveLocked()
	tasks.mu.Unlock()
	kickTaskLoop()
	return nil
}
