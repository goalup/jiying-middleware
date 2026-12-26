package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func withTaskC1TestEnv(t *testing.T, name string) {
	t.Helper()
	setupAgentBucket(t, name)
	t.Cleanup(func() {
		taskNow = time.Now
		taskExecute = executeFeatureWithContext
		taskRunTimeoutFn = taskTimeoutDuration
		resetTaskQueue()
	})
}

func TestTaskQueueConfigurableWorkerCount(t *testing.T) {
	t.Setenv("JIYING_TASK_WORKERS", "3")
	withTaskC1TestEnv(t, "task-workers")
	if got := taskWorkerCount(); got != 3 {
		t.Fatalf("worker count should follow JIYING_TASK_WORKERS, got %d", got)
	}
	t.Setenv("JIYING_TASK_WORKERS", "999")
	if got := taskWorkerCount(); got != 64 {
		t.Fatalf("worker count should be capped at 64, got %d", got)
	}
	t.Setenv("JIYING_TASK_WORKERS", "bad")
	if got := taskWorkerCount(); got != taskDefaultWorkers {
		t.Fatalf("invalid worker count should use default, got %d", got)
	}
	t.Setenv("JIYING_TASK_WORKERS", "3")
	t.Cleanup(func() {
		taskLoopsMu.Lock()
		taskLoopTarget = taskLoopCount
		taskLoopsMu.Unlock()
	})
	initTaskQueue()
	started := make(chan struct{}, 3)
	release := make(chan struct{})
	released := false
	t.Cleanup(func() {
		if !released {
			close(release)
		}
	})
	oldExecute := taskExecute
	taskExecute = func(context.Context, string, string, string, string, string, string) (string, error) {
		started <- struct{}{}
		<-release
		return "ok", nil
	}
	t.Cleanup(func() { taskExecute = oldExecute })
	items := make([]*Task, 0, 3)
	for i := 0; i < 3; i++ {
		item, err := EnqueueTask(Task{Feature: "帮助", UserID: fmt.Sprintf("u%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("only %d tasks started concurrently, configured workers should run 3", i)
		}
	}
	released = true
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		allDone := true
		tasks.mu.Lock()
		for _, item := range items {
			if t := tasks.items[item.ID]; t == nil || normalizeTaskStatus(t.Status) != taskSucceeded {
				allDone = false
				break
			}
		}
		tasks.mu.Unlock()
		if allDone {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("tasks did not finish after releasing workers")
}

func TestTaskRetryBackoffUsesInjectedClock(t *testing.T) {
	withTaskC1TestEnv(t, "task-retry-backoff")
	t.Setenv("JIYING_TASK_MAX_RETRIES", "1")
	t.Setenv("JIYING_TASK_RETRY_BACKOFF_SEC", "7")
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	taskNow = func() time.Time { return now }
	oldExecute := taskExecute
	taskExecute = func(_ context.Context, name, _ string, _ string, _ string, _ string, _ string) (string, error) {
		return "", errors.New("transient failure: " + name)
	}
	t.Cleanup(func() { taskExecute = oldExecute })

	item, err := EnqueueTask(Task{ID: "retry-backoff", Feature: "帮助", UserID: "u1", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	tasks.mu.Lock()
	got := tasks.items[item.ID]
	got.Confirm = false
	got.Status = taskQueued
	tasks.mu.Unlock()
	runner := &taskQueue{items: tasks.items, order: tasks.order, wake: tasks.wake, waits: tasks.waits, runs: tasks.runs}
	gotTask := runner.next()
	if gotTask == nil || gotTask.ID != item.ID {
		t.Fatalf("queued task should be runnable: %+v", gotTask)
	}
	runner.run(gotTask)
	tasks.mu.Lock()
	after := cloneTaskLocked(tasks.items[item.ID])
	tasks.mu.Unlock()
	if after == nil {
		t.Fatal("retrying task disappeared")
	}
	if after.Status != taskRetrying || after.Attempt != 2 || after.ErrorCode != "EXECUTION_FAILED" {
		t.Fatalf("failed task should enter retrying with attempt=2: %+v", after)
	}
	wantAt := now.Add(7 * time.Second).Format(time.RFC3339)
	if after.NextRetryAt != wantAt {
		t.Fatalf("next retry should use injected clock/backoff: got %q want %q", after.NextRetryAt, wantAt)
	}
	if !strings.Contains(after.Error, "transient failure") {
		t.Fatalf("error detail should be retained: %+v", after)
	}
}

func TestTaskRetryExhaustionMovesToDeadLetter(t *testing.T) {
	withTaskC1TestEnv(t, "task-dead-letter")
	t.Setenv("JIYING_TASK_MAX_RETRIES", "1")
	t.Setenv("JIYING_TASK_RETRY_BACKOFF_SEC", "0")
	now := time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC)
	taskNow = func() time.Time { return now }
	oldExecute := taskExecute
	taskExecute = func(context.Context, string, string, string, string, string, string) (string, error) {
		return "", errors.New("always fails")
	}
	t.Cleanup(func() { taskExecute = oldExecute })

	item, err := EnqueueTask(Task{ID: "exhausted", Feature: "帮助", UserID: "u1", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	tasks.mu.Lock()
	tasks.items[item.ID].Confirm = false
	tasks.items[item.ID].Status = taskQueued
	tasks.mu.Unlock()
	runner := &taskQueue{items: tasks.items, order: tasks.order, wake: tasks.wake, waits: tasks.waits, runs: tasks.runs}
	first := runner.next()
	if first == nil {
		t.Fatal("first attempt should be picked")
	}
	runner.run(first)
	tasks.mu.Lock()
	retrying := cloneTaskLocked(tasks.items[item.ID])
	tasks.mu.Unlock()
	if retrying == nil || retrying.Status != taskRetrying {
		t.Fatalf("first failure should schedule retry: %+v", retrying)
	}
	now = now.Add(time.Second)
	second := runner.next()
	if second == nil || second.ID != item.ID {
		t.Fatalf("retry should become runnable after backoff: %+v", second)
	}
	runner.run(second)
	tasks.mu.Lock()
	final := cloneTaskLocked(tasks.items[item.ID])
	tasks.mu.Unlock()
	if final == nil || final.Status != taskDeadLetter || final.Attempt != 2 || final.Error == "" {
		t.Fatalf("exhausted task should become dead_letter: %+v", final)
	}
}

func TestTaskCancelQueuedAndRetrying(t *testing.T) {
	withTaskC1TestEnv(t, "task-cancel-queued")
	queued, err := EnqueueTask(Task{ID: "queued-cancel", Feature: "帮助", UserID: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	tasks.mu.Lock()
	tasks.items["retrying-cancel"] = &Task{ID: "retrying-cancel", Feature: "帮助", UserID: "u1", Status: taskRetrying, Attempt: 2, MaxRetries: 3}
	tasks.order = append(tasks.order, "retrying-cancel")
	tasks.mu.Unlock()
	if err := CancelTaskAs(queued.ID, "u1", false); err != nil {
		t.Fatalf("owner should cancel queued task: %v", err)
	}
	if err := CancelTaskAs("retrying-cancel", "u1", false); err != nil {
		t.Fatalf("owner should cancel retrying task: %v", err)
	}
	tasks.mu.Lock()
	q := cloneTaskLocked(tasks.items[queued.ID])
	r := cloneTaskLocked(tasks.items["retrying-cancel"])
	tasks.mu.Unlock()
	if q == nil || q.Status != taskCanceled || q.CanceledAt == "" || q.ErrorCode != "TASK_CANCELED" {
		t.Fatalf("queued cancellation state wrong: %+v", q)
	}
	if r == nil || r.Status != taskCanceled || r.CanceledAt == "" {
		t.Fatalf("retrying cancellation state wrong: %+v", r)
	}
}

func TestTaskCancelRunningInterruptsContext(t *testing.T) {
	withTaskC1TestEnv(t, "task-cancel-running")
	started := make(chan struct{})
	interrupted := make(chan struct{})
	oldExecute := taskExecute
	taskExecute = func(ctx context.Context, _ string, _ string, _ string, _ string, _ string, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		close(interrupted)
		return "", ctx.Err()
	}
	t.Cleanup(func() { taskExecute = oldExecute })
	item, err := EnqueueTask(Task{ID: "running-cancel", Feature: "帮助", UserID: "u1", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	tasks.mu.Lock()
	tasks.items[item.ID].Confirm = false
	tasks.items[item.ID].Status = taskQueued
	tasks.mu.Unlock()
	runner := &taskQueue{items: tasks.items, order: tasks.order, wake: tasks.wake, waits: tasks.waits, runs: tasks.runs}
	picked := runner.next()
	if picked == nil {
		t.Fatal("queued task should be picked")
	}
	done := make(chan struct{})
	go func() {
		runner.run(picked)
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("task did not start")
	}
	if err := CancelTaskAs(item.ID, "u1", false); err != nil {
		t.Fatalf("owner should cancel running task: %v", err)
	}
	select {
	case <-interrupted:
	case <-time.After(2 * time.Second):
		t.Fatal("running task context was not canceled")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not exit after cancellation")
	}
	tasks.mu.Lock()
	got := cloneTaskLocked(tasks.items[item.ID])
	tasks.mu.Unlock()
	if got == nil || got.Status != taskCanceled || got.Attempt != 1 || got.NextRetryAt != "" {
		t.Fatalf("canceled running task must not retry: %+v", got)
	}
}

func TestTaskSnapshotRetainsAllActiveAndRecentTerminal(t *testing.T) {
	withTaskC1TestEnv(t, "task-snapshot-cap")
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	tasks.mu.Lock()
	tasks.items = map[string]*Task{}
	tasks.order = nil
	for i := 0; i < taskHistoryLimit+50; i++ {
		id := fmt.Sprintf("terminal-%03d", i)
		status := taskSucceeded
		if i%2 == 1 {
			status = taskFailed
		}
		tasks.items[id] = &Task{ID: id, Feature: "帮助", UserID: "u1", Status: status, FinishedAt: now.Add(time.Duration(i) * time.Second).Format(time.RFC3339)}
		tasks.order = append(tasks.order, id)
	}
	for i := 0; i < 250; i++ {
		id := fmt.Sprintf("active-%03d", i)
		status := taskQueued
		if i%3 == 0 {
			status = taskRunning
		} else if i%3 == 1 {
			status = taskRetrying
		}
		tasks.items[id] = &Task{ID: id, Feature: "帮助", UserID: "u1", Status: status, Confirm: true}
		tasks.order = append(tasks.order, id)
	}
	tasks.mu.Unlock()
	tasks.mu.Lock()
	tasks.saveLocked()
	tasks.mu.Unlock()
	raw := BucketApp.GetString("jiying_tasks")
	var saved []*Task
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 250+taskHistoryLimit {
		t.Fatalf("snapshot should keep all 250 active and %d terminal tasks, got %d", taskHistoryLimit, len(saved))
	}
	active, terminal := 0, 0
	for _, t := range saved {
		if isTaskActiveStatus(t.Status) {
			active++
		} else if isTaskTerminalStatus(t.Status) {
			terminal++
		}
	}
	if active != 250 || terminal != taskHistoryLimit {
		t.Fatalf("snapshot composition wrong: active=%d terminal=%d", active, terminal)
	}
	tasks.mu.Lock()
	memory := len(tasks.items)
	tasks.mu.Unlock()
	if memory != 250+taskHistoryLimit {
		t.Fatalf("in-memory snapshot should prune old terminal tasks too, got %d", memory)
	}
}

func TestTaskCancelAPIRequiresOwnershipAndAudits(t *testing.T) {
	withTaskC1TestEnv(t, "task-cancel-api")
	BucketApp.Delete("jiying_audit")
	item, err := EnqueueTask(Task{ID: "cancel-api", Feature: "帮助", UserID: "alice", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	tasks.mu.Lock()
	tasks.items[item.ID].Confirm = false
	tasks.items[item.ID].Status = taskRunning
	tasks.mu.Unlock()
	postCancel := func(actor, scope string) *struct {
		Code int `json:"code"`
	} {
		c, rec := newFormContext(http.MethodPost, "/jiying/api/tasks/cancel", map[string]string{"id": item.ID})
		c.Set(ctxAPIKeyUser, actor)
		c.Set(ctxAPIKeyScope, scope)
		jiyingAPITaskCancel(c)
		var body struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("bad response: %s", rec.Body.String())
		}
		return &body
	}
	if denied := postCancel("bob", RoleOps); denied.Code == 200 {
		t.Fatal("non-owner should not cancel task")
	}
	if ok := postCancel("alice", RoleOps); ok.Code != 200 {
		t.Fatalf("owner should cancel task: %+v", ok)
	}
	found := false
	for _, entry := range ListAudit(20) {
		if entry.Action == "task.cancel" && entry.Actor == "alice" && entry.Target == item.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("task.cancel audit entry missing")
	}
}

func TestTaskTimeoutConfigBounds(t *testing.T) {
	t.Setenv("JIYING_TASK_TIMEOUT_SEC", "15")
	if got := taskTimeoutDuration(); got != 15*time.Second {
		t.Fatalf("timeout should come from env, got %v", got)
	}
	t.Setenv("JIYING_TASK_TIMEOUT_SEC", "bad")
	if got := taskTimeoutDuration(); got != taskRunTimeout {
		t.Fatalf("invalid timeout should use default, got %v", got)
	}
}

func TestTaskConfigRetriesClamp(t *testing.T) {
	t.Setenv("JIYING_TASK_MAX_RETRIES", "8")
	if got := taskConfigMaxRetries(); got != taskMaxRetriesUpper {
		t.Fatalf("retries should clamp to %d, got %d", taskMaxRetriesUpper, got)
	}
	t.Setenv("JIYING_TASK_MAX_RETRIES", "-1")
	if got := taskConfigMaxRetries(); got != 0 {
		t.Fatalf("negative retries should clamp to 0, got %d", got)
	}
	t.Setenv("JIYING_TASK_MAX_RETRIES", "")
	if got := taskConfigMaxRetries(); got != taskDefaultMaxRetries {
		t.Fatalf("empty retries should use default %d, got %d", taskDefaultMaxRetries, got)
	}
}

func TestTaskRetryBackoffSequence(t *testing.T) {
	t.Setenv("JIYING_TASK_RETRY_BACKOFF_SEC", "2,5")
	if got := taskRetryBackoff(0); got != 2*time.Second {
		t.Fatalf("first backoff mismatch: %v", got)
	}
	if got := taskRetryBackoff(1); got != 5*time.Second {
		t.Fatalf("second backoff mismatch: %v", got)
	}
	if got := taskRetryBackoff(5); got != 5*time.Second {
		t.Fatalf("backoff sequence should clamp to last value: %v", got)
	}
}

func cloneTaskLocked(t *Task) *Task {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}
