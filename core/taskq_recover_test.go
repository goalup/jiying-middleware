package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSafeExecuteRecoversPanic(t *testing.T) {
	_, err := safeExecute(func() (string, error) { panic("boom") })
	if err == nil || !strings.Contains(err.Error(), "功能执行异常") {
		t.Fatalf("panic 应转换为错误, got %v", err)
	}
}

func TestSafeExecutePassesThrough(t *testing.T) {
	got, err := safeExecute(func() (string, error) { return "ok", nil })
	if err != nil || got != "ok" {
		t.Fatalf("正常路径应透传, got %q err=%v", got, err)
	}

	sentinel := errors.New("exec failed")
	if _, err := safeExecute(func() (string, error) { return "", sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("业务错误应透传, got %v", err)
	}
}

func TestWaitForTaskDoneReturnsTerminalStatus(t *testing.T) {
	resetTaskQueue()
	defer resetTaskQueue()
	tasks.mu.Lock()
	tasks.items["timeout-task"] = &Task{ID: "timeout-task", Status: taskTimeout, Result: "执行超时"}
	tasks.mu.Unlock()
	got := WaitForTaskDone("timeout-task", 10*time.Millisecond)
	if got == nil || got.Status != taskTimeout {
		t.Fatalf("terminal timeout should return immediately, got %+v", got)
	}
}

func TestWaitForTaskDoneContextKeepsRunningSnapshot(t *testing.T) {
	resetTaskQueue()
	defer resetTaskQueue()
	tasks.mu.Lock()
	tasks.items["running-task"] = &Task{ID: "running-task", Status: taskRunning}
	tasks.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	got := WaitForTaskDoneContext(ctx, "running-task", time.Second)
	if got == nil || got.Status != taskRunning {
		t.Fatalf("context cancel should return running snapshot, got %+v", got)
	}
}

func TestTaskReloadDoesNotReplayRunningTask(t *testing.T) {
	t.Setenv("JIYING_TASK_MAX_RETRIES", "1")
	setupAgentBucket(t, "task-recover-running")
	raw, err := json.Marshal([]*Task{{ID: "running-task", Status: taskRunning, Feature: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	BucketApp.Set("jiying_tasks", string(raw))
	tasks.bucket.Store(BucketApp)
	resetTaskQueue()
	tasks.load()
	tasks.mu.Lock()
	got := tasks.items["running-task"]
	tasks.mu.Unlock()
	if got == nil {
		t.Fatal("task should be restored")
	}
	if got.Status != taskRetrying || got.ErrorCode != "PROCESS_RESTARTED" || got.Attempt != 2 {
		t.Fatalf("running task should recover to retrying with incremented attempt: %+v", got)
	}
	if got.NextRetryAt == "" {
		t.Fatalf("recovered retrying task should have next_retry_at: %+v", got)
	}
}

func TestTaskReloadRunningWithRetriesDisabledFails(t *testing.T) {
	t.Setenv("JIYING_TASK_MAX_RETRIES", "0")
	setupAgentBucket(t, "task-recover-no-retry")
	raw, err := json.Marshal([]*Task{{ID: "running-task", Status: taskRunning, Feature: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	BucketApp.Set("jiying_tasks", string(raw))
	tasks.bucket.Store(BucketApp)
	resetTaskQueue()
	tasks.load()
	tasks.mu.Lock()
	got := tasks.items["running-task"]
	tasks.mu.Unlock()
	if got == nil || got.Status != taskFailed || got.ErrorCode != "PROCESS_RESTARTED" {
		t.Fatalf("running task with retries disabled should fail: %+v", got)
	}
}

func TestTaskReloadRunningExhaustedGoesDeadLetter(t *testing.T) {
	t.Setenv("JIYING_TASK_MAX_RETRIES", "1")
	setupAgentBucket(t, "task-recover-dead-letter")
	raw, err := json.Marshal([]*Task{{ID: "running-task", Status: taskRunning, Feature: "demo", Attempt: 2, MaxRetries: 1}})
	if err != nil {
		t.Fatal(err)
	}
	BucketApp.Set("jiying_tasks", string(raw))
	tasks.bucket.Store(BucketApp)
	resetTaskQueue()
	tasks.load()
	tasks.mu.Lock()
	got := tasks.items["running-task"]
	tasks.mu.Unlock()
	if got == nil || got.Status != taskDeadLetter || got.ErrorCode != "PROCESS_RESTARTED" {
		t.Fatalf("running task that exhausted retries should be dead_letter: %+v", got)
	}
}

func TestTaskReloadQueuedKeptAndContinue(t *testing.T) {
	setupAgentBucket(t, "task-recover-queued")
	raw, err := json.Marshal([]*Task{
		{ID: "queued-task", Status: taskPending, Feature: "demo"},
		{ID: "confirm-task", Status: taskPending, Feature: "demo", Confirm: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	BucketApp.Set("jiying_tasks", string(raw))
	tasks.bucket.Store(BucketApp)
	resetTaskQueue()
	tasks.load()
	tasks.mu.Lock()
	queued := tasks.items["queued-task"]
	confirm := tasks.items["confirm-task"]
	tasks.mu.Unlock()
	if queued == nil || queued.Status != taskQueued {
		t.Fatalf("queued task should be kept normalized as queued: %+v", queued)
	}
	if confirm == nil || confirm.Status != taskWaitingConfirmation {
		t.Fatalf("confirm task should stay waiting_confirmation: %+v", confirm)
	}
}

func TestTaskReloadRestoresWebhookBodyFromPersistedArgs(t *testing.T) {
	setupAgentBucket(t, "task-recover-webhook-body")
	oldExecute := taskExecute
	gotBody := make(chan string, 1)
	taskExecute = func(_ context.Context, _ string, _ string, _ string, _ string, _ string, body string) (string, error) {
		gotBody <- body
		return "ok", nil
	}
	t.Cleanup(func() { taskExecute = oldExecute })

	body := `{"event":"restored","payload":"` + strings.Repeat("x", webhookMaxBodyContextArgs) + `"}`
	task := Task{
		ID: "webhook-restored", Feature: "帮助", Status: taskWaitingConfirmation, Confirm: true,
		Source: "webhook:" + "wh_restore", Args: webhookBodyForFeature([]byte(body)),
		WebhookBody: webhookBodyForFeature([]byte(body)), UserID: "system",
	}
	marshaled, err := json.Marshal([]*Task{&task})
	if err != nil {
		t.Fatal(err)
	}
	BucketApp.Set("jiying_tasks", string(marshaled))
	raw := BucketApp.GetString("jiying_tasks")
	if strings.Contains(raw, `"webhook_body"`) {
		t.Fatalf("WebhookBody 不应持久化到任务 JSON: %s", raw)
	}
	// 模拟完整进程重启：不启动 worker，只从持久化快照重新加载。
	tasks.bucket.Store(BucketApp)
	resetTaskQueue()
	tasks.load()
	tasks.mu.Lock()
	loaded := tasks.items[task.ID]
	if loaded == nil {
		tasks.mu.Unlock()
		t.Fatal("恢复后任务应存在")
	}
	recovered := *loaded
	tasks.mu.Unlock()
	want := webhookBodyForFeature([]byte(body))
	if len([]byte(want)) > webhookMaxBodyContextArgs {
		t.Fatalf("回填内容超过 16KB 上限: %d", len([]byte(want)))
	}
	if recovered.WebhookBody != want || !utf8.ValidString(recovered.WebhookBody) {
		t.Fatalf("恢复后应回填并截断 WebhookBody: got %d bytes want %d bytes", len(recovered.WebhookBody), len(want))
	}
	recovered.Status = taskQueued
	recovered.Confirm = false
	runner := &taskQueue{
		items: map[string]*Task{recovered.ID: &recovered}, order: []string{recovered.ID},
		wake: make(chan struct{}, 1), waits: map[string]chan *Task{}, runs: map[string]context.CancelFunc{},
	}
	picked := runner.next()
	if picked == nil {
		t.Fatal("恢复后的 Webhook 任务应可被消费")
	}
	runner.run(picked)
	select {
	case got := <-gotBody:
		if got != want || got != recovered.WebhookBody {
			t.Fatalf("执行时应收到恢复的 webhook body，got %d bytes", len(got))
		}
	case <-time.After(time.Second):
		t.Fatal("恢复后的 Webhook 任务未执行")
	}
}

func TestTaskReloadRestoresTruncatedWebhookBodyFromPersistedArgs(t *testing.T) {
	setupAgentBucket(t, "task-recover-webhook-truncated")
	body := strings.Repeat("a", webhookMaxBodyContextArgs+123)
	raw, err := json.Marshal([]*Task{{
		ID: "webhook-truncated", Feature: "帮助", Status: taskWaitingConfirmation, Confirm: true,
		Source: "webhook:" + "wh_truncated", Args: webhookBodyForFeature([]byte(body)),
		UserID: "system", Silent: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	BucketApp.Set("jiying_tasks", string(raw))
	tasks.load()
	tasks.mu.Lock()
	loaded := tasks.items["webhook-truncated"]
	tasks.mu.Unlock()
	if loaded == nil {
		t.Fatal("恢复后任务应存在")
	}
	want := webhookBodyForFeature([]byte(body))
	if loaded.WebhookBody != want || len([]byte(loaded.WebhookBody)) != webhookMaxBodyContextArgs {
		t.Fatalf("从持久化 Args 回填时应保持 16KB 截断: got %d want %d", len([]byte(loaded.WebhookBody)), len([]byte(want)))
	}
}
