package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Task struct {
	ID             string `json:"id"`
	Feature        string `json:"feature"`
	Args           string `json:"args"`
	ConversationID string `json:"conversation_id"`
	// AppID 记录任务所属应用，重启或归属表淘汰后仍能把回复送回原通道。
	AppID         string `json:"app_id,omitempty"`
	UserID        string `json:"user_id"`
	ReplyTo       string `json:"reply_to"`
	Status        string `json:"status"`
	Result        string `json:"result"`
	Confirm       bool   `json:"confirm"`
	Silent        bool   `json:"silent"`
	Source        string `json:"source,omitempty"`
	WebhookBody   string `json:"-"`
	ScheduledAt   string `json:"scheduled_at,omitempty"`
	TimeoutSec    int    `json:"timeout_sec,omitempty"`
	MaxRetriesSet bool   `json:"max_retries_set,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at,omitempty"`
	StartedAt     string `json:"started_at,omitempty"`
	FinishedAt    string `json:"finished_at,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	RetryCount    int    `json:"retry_count,omitempty"`
	ErrorCode     string `json:"error_code,omitempty"`
	Attempt       int    `json:"attempt,omitempty"`
	MaxRetries    int    `json:"max_retries,omitempty"`
	NextRetryAt   string `json:"next_retry_at,omitempty"`
	CanceledAt    string `json:"canceled_at,omitempty"`
	Error         string `json:"error,omitempty"`
	// enqueuedAt 仅用于排队等待指标，不参与序列化。
	enqueuedAt time.Time
	// maxRetriesSet 区分显式配置的 0 次重试与未配置时的全局默认值。
	maxRetriesSet bool
	timeout       time.Duration
}

const (
	taskQueued              = "queued"
	taskPending             = "pending" // 兼容旧测试与旧记录；运行时统一归一化为 queued
	taskWaitingConfirmation = "waiting_confirmation"
	taskRunning             = "running"
	taskSucceeded           = "succeeded"
	taskDone                = taskSucceeded
	taskFailed              = "failed"
	taskCanceled            = "canceled"
	taskTimeout             = "timeout" // 兼容旧测试与旧记录
	taskRetrying            = "retrying"
	taskDeadLetter          = "dead_letter"
)

const (
	taskRunTimeout          = 2 * time.Minute
	taskHistoryLimit        = 200
	taskDefaultWorkers      = 2
	taskDefaultMaxRetries   = 1
	taskMaxRetriesUpper     = 5
	taskDefaultRetryBackoff = 2 * time.Second
)

type taskQueue struct {
	mu sync.Mutex
	// bucket 在初始化时固定为当前存储；后台循环通过原子值读取，避免测试或热切换时与全局变量竞态。
	bucket atomic.Value
	items  map[string]*Task
	order  []string
	wake   chan struct{}
	// waits 保存静默任务（如 Agent 工具调用）的完成通知；值 chan 容量 1，非阻塞发送。
	waits map[string]chan *Task
	// silentRecent 保留最近的静默任务，供控制台排查 Agent 工具调用，不进入持久层。
	silentRecent []*Task
	// runs 保存运行中任务的取消函数，供 API 取消真正中断执行。
	runs map[string]context.CancelFunc
}

// silentTaskHistory 是静默任务环形缓冲的容量上限。
const silentTaskHistory = 50

var tasks = &taskQueue{items: map[string]*Task{}, wake: make(chan struct{}, 1), waits: map[string]chan *Task{}, runs: map[string]context.CancelFunc{}}

var taskLoopStarted atomic.Bool
var taskLoopsMu sync.Mutex
var taskLoopCount int
var taskLoopTarget int

var taskWorkers = taskWorkerCount()

var (
	taskNow                                                                                                = time.Now
	taskExecute      func(context.Context, string, string, string, string, string, string) (string, error) = executeFeatureWithContext
	taskRunTimeoutFn                                                                                       = taskTimeoutDuration
)

func taskWorkerCount() int {
	v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("JIYING_TASK_WORKERS")))
	if err != nil || v <= 0 {
		return taskDefaultWorkers
	}
	if v > 64 {
		return 64
	}
	return v
}

func taskTimeoutDuration() time.Duration {
	v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("JIYING_TASK_TIMEOUT_SEC")))
	if err != nil || v <= 0 {
		return taskRunTimeout
	}
	return time.Duration(v) * time.Second
}

func taskConfigMaxRetries() int {
	raw := strings.TrimSpace(os.Getenv("JIYING_TASK_MAX_RETRIES"))
	if raw == "" {
		return taskDefaultMaxRetries
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return taskDefaultMaxRetries
	}
	if v < 0 {
		return 0
	}
	if v > taskMaxRetriesUpper {
		return taskMaxRetriesUpper
	}
	return v
}

func taskRetryBackoff(attempt int) time.Duration {
	raw := strings.TrimSpace(os.Getenv("JIYING_TASK_RETRY_BACKOFF_SEC"))
	if raw == "" {
		return taskDefaultRetryBackoff
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 1 {
		idx := attempt
		if idx < 0 {
			idx = 0
		}
		if idx >= len(parts) {
			idx = len(parts) - 1
		}
		if sec, err := strconv.ParseFloat(strings.TrimSpace(parts[idx]), 64); err == nil && sec >= 0 {
			return time.Duration(sec * float64(time.Second))
		}
	}
	if sec, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err == nil && sec >= 0 {
		if attempt <= 0 {
			return time.Duration(sec * float64(time.Second))
		}
		return time.Duration(sec*float64(time.Second)) * time.Duration(1<<attempt)
	}
	return taskDefaultRetryBackoff
}

// normalizeTaskStatus 兼容历史 JSON 中的 pending/done/timeout 状态。
func normalizeTaskStatus(status string) string {
	switch status {
	case "", taskPending:
		return taskQueued
	case "done":
		return taskSucceeded
	case taskTimeout:
		return taskTimeout
	default:
		return status
	}
}

func isTaskActiveStatus(status string) bool {
	switch normalizeTaskStatus(status) {
	case taskQueued, taskRunning, taskRetrying:
		return true
	default:
		return false
	}
}

func isTaskKeepingStatus(status string) bool {
	switch normalizeTaskStatus(status) {
	case taskQueued, taskWaitingConfirmation, taskRunning, taskRetrying:
		return true
	default:
		return false
	}
}

func isTaskTerminalStatus(status string) bool {
	switch normalizeTaskStatus(status) {
	case taskSucceeded, taskFailed, taskCanceled, taskTimeout, taskDeadLetter:
		return true
	default:
		return false
	}
}

func taskMaxRetriesFor(t *Task) int {
	if t != nil && t.maxRetriesSet {
		if t.MaxRetries < 0 {
			return 0
		}
		if t.MaxRetries > taskMaxRetriesUpper {
			return taskMaxRetriesUpper
		}
		return t.MaxRetries
	}
	if t != nil && (t.MaxRetries > 0 || t.Attempt > 0 || t.RetryCount > 0 || strings.TrimSpace(t.NextRetryAt) != "") {
		return t.MaxRetries
	}
	return taskConfigMaxRetries()
}

func (t *Task) applyConfiguredRetries() {
	if t == nil {
		return
	}
	if t.MaxRetriesSet {
		t.maxRetriesSet = true
	}
}

func taskTerminalAt(t *Task) time.Time {
	if t == nil {
		return time.Time{}
	}
	for _, raw := range []string{t.FinishedAt, t.CanceledAt, t.UpdatedAt, t.CreatedAt} {
		if raw == "" {
			continue
		}
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func initTaskQueue() {
	if BucketApp != nil {
		tasks.bucket.Store(BucketApp)
	}
	taskWorkers = taskWorkerCount()
	if !taskLoopStarted.Load() {
		tasks.load()
	}
	tasks.startLoops(taskWorkers)
	kickTaskLoop()
}

func (q *taskQueue) startLoops(n int) {
	if n <= 0 {
		n = taskDefaultWorkers
	}
	taskLoopsMu.Lock()
	started := taskLoopCount
	shouldStart := n > taskLoopTarget
	if shouldStart {
		taskLoopTarget = n
		if started > n {
			started = n
		}
	}
	taskLoopsMu.Unlock()
	taskLoopStarted.Store(true)
	if !shouldStart {
		return
	}
	for i := started; i < n; i++ {
		go q.loop()
	}
	taskLoopsMu.Lock()
	if taskLoopCount < n {
		taskLoopCount = n
	}
	taskLoopsMu.Unlock()
}

func (q *taskQueue) load() {
	if q.bucket.Load() == nil {
		return
	}
	bucket := q.bucket.Load().(Bucket)
	raw := bucket.GetString("jiying_tasks")
	if raw == "" {
		return
	}
	var list []*Task
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		GetMyLog().Warn("任务队列解析失败")
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = map[string]*Task{}
	q.order = nil
	now := time.Now().UTC()
	for _, t := range list {
		if t == nil {
			continue
		}
		if t.ID == "" {
			continue
		}
		t.Status = normalizeTaskStatus(t.Status)
		t.MaxRetries = taskMaxRetriesFor(t)
		if t.Status == taskRunning {
			t.ErrorCode = "PROCESS_RESTARTED"
			t.Error = "服务重启，任务执行已中断"
			t.Result = t.Error
			if t.Attempt < 1 {
				t.Attempt = 1
			}
			if t.Attempt <= t.MaxRetries {
				t.Attempt++
				t.Status = taskRetrying
				t.NextRetryAt = now.Format(time.RFC3339)
				t.FinishedAt = ""
			} else if t.MaxRetries > 0 {
				t.Status = taskDeadLetter
				t.FinishedAt = now.Format(time.RFC3339)
			} else {
				t.Status = taskFailed
				t.FinishedAt = now.Format(time.RFC3339)
			}
			t.UpdatedAt = now.Format(time.RFC3339)
		}
		if t.Confirm && (t.Status == "" || t.Status == taskQueued) {
			t.Status = taskWaitingConfirmation
		}
		if strings.HasPrefix(t.Source, "webhook:") && t.WebhookBody == "" {
			t.WebhookBody = truncateWebhookBody(t.Args)
		}
		q.items[t.ID] = t
		q.order = append(q.order, t.ID)
	}
	// 重启恢复后立即保留所有活跃任务，再触发调度。
	q.saveLockedLocked()
}

func (q *taskQueue) saveLocked() {
	q.saveLockedLocked()
}

// SaveTaskSnapshot 持久化当前队列快照，供测试验证裁剪与恢复行为。
func SaveTaskSnapshot() {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	tasks.saveLockedLocked()
}

// StartTaskWorkers 启动消费协程，供测试验证配置化 worker 数量。
func StartTaskWorkers() {
	q := tasks
	q.startLoops(taskWorkerCount())
}

// CancelTaskAs 按操作者权限取消任务；运行中任务通过上下文中断执行。
func CancelTaskAs(id, actor string, all bool) error {
	tasks.mu.Lock()
	t := tasks.items[id]
	if !taskAccessibleLocked(t, actor, all) {
		tasks.mu.Unlock()
		return fmt.Errorf("任务不存在或无权操作")
	}
	status := normalizeTaskStatus(t.Status)
	switch status {
	case taskQueued, taskRetrying:
		t.Status = taskCanceled
		t.Result = "已取消"
		t.Error = ""
		t.ErrorCode = "TASK_CANCELED"
		t.Confirm = false
		t.NextRetryAt = ""
		now := taskNow().UTC().Format(time.RFC3339)
		t.CanceledAt = now
		t.FinishedAt = now
		t.UpdatedAt = now
		waiter := tasks.waits[id]
		tasks.saveLocked()
		tasks.mu.Unlock()
		tasks.notifyWaiter(id, waiter, true)
		return nil
	case taskRunning:
		t.Status = taskCanceled
		t.Result = "已取消"
		t.Error = ""
		t.ErrorCode = "TASK_CANCELED"
		t.Confirm = false
		t.NextRetryAt = ""
		now := taskNow().UTC().Format(time.RFC3339)
		t.CanceledAt = now
		t.FinishedAt = now
		t.UpdatedAt = now
		cancel := tasks.runs[id]
		waiter := tasks.waits[id]
		tasks.saveLocked()
		tasks.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		tasks.notifyWaiter(id, waiter, true)
		return nil
	default:
		tasks.mu.Unlock()
		return fmt.Errorf("仅可取消排队或执行中的任务")
	}
}

func (q *taskQueue) saveLockedLocked() {
	if q.bucket.Load() == nil {
		return
	}
	bucket := q.bucket.Load().(Bucket)
	// 保留全部活跃任务与最近 200 条终态任务；不能因为旧终态过多截断活跃任务。
	kept := make([]string, 0, len(q.order))
	var active, terminal []string
	for _, id := range q.order {
		t := q.items[id]
		if t == nil {
			continue
		}
		if isTaskKeepingStatus(t.Status) || !isTaskTerminalStatus(t.Status) {
			active = append(active, id)
		} else {
			terminal = append(terminal, id)
		}
	}
	if len(terminal) > taskHistoryLimit {
		terminal = terminal[len(terminal)-taskHistoryLimit:]
	}
	kept = append(kept, active...)
	kept = append(kept, terminal...)
	// 内存顺序保持原 order 的相对顺序，只移除被上限淘汰的终态任务。
	keepSet := make(map[string]struct{}, len(kept))
	for _, id := range kept {
		keepSet[id] = struct{}{}
	}
	for _, id := range q.order {
		if _, ok := keepSet[id]; ok {
			continue
		}
		delete(q.items, id)
	}
	ordered := make([]string, 0, len(kept))
	for _, id := range q.order {
		if _, ok := keepSet[id]; ok {
			ordered = append(ordered, id)
		}
	}
	for _, id := range kept {
		if _, ok := q.items[id]; ok && !containsString(ordered, id) {
			ordered = append(ordered, id)
		}
	}
	q.order = ordered
	list := make([]*Task, 0, len(q.order))
	for _, id := range q.order {
		if t := q.items[id]; t != nil && !t.Silent {
			list = append(list, t)
		}
	}
	raw, _ := json.Marshal(list)
	bucket.Set("jiying_tasks", string(raw))
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func EnqueueTask(t Task) (*Task, error) {
	return enqueueTask(t, false)
}

// EnqueueCronTask 在队列锁内原子检查同名 cron 是否已有活跃任务，避免并发触发绕过 overlap=skip。
func EnqueueCronTask(t Task) (*Task, error) {
	return enqueueTask(t, true)
}

func enqueueTask(t Task, cronSkipOverlap bool) (*Task, error) {
	if strings.TrimSpace(t.Feature) == "" {
		return nil, fmt.Errorf("缺少功能名")
	}
	if err := checkQuota(t); err != nil {
		rateLimitRejected.Add(1)
		return nil, err
	}
	if t.ID == "" {
		t.ID = fmt.Sprintf("task-%d", time.Now().UnixNano())
	}
	if t.Status == "" {
		if t.Confirm {
			t.Status = taskWaitingConfirmation
		} else {
			t.Status = taskQueued
		}
	} else {
		t.Status = normalizeTaskStatus(t.Status)
	}
	t.applyConfiguredRetries()
	if t.TimeoutSec > 0 {
		t.timeout = time.Duration(t.TimeoutSec) * time.Second
	}
	t.MaxRetries = taskMaxRetriesFor(&t)
	now := time.Now().UTC()
	t.enqueuedAt = time.Now()
	if t.CreatedAt == "" {
		t.CreatedAt = now.Format(time.RFC3339)
	}
	if t.AppID == "" && t.ConversationID != "" {
		if appID, _, _, known := ConvAppOwner(t.ConversationID); known {
			t.AppID = appID
		}
	}
	t.UpdatedAt = now.Format(time.RFC3339)
	tasks.mu.Lock()
	if cronSkipOverlap && cronSourceActiveLocked(t.Source) {
		tasks.mu.Unlock()
		return nil, errCronOverlapSkipped
	}
	cp := t
	tasks.items[t.ID] = &cp
	tasks.order = append(tasks.order, t.ID)
	tasks.saveLocked()
	tasks.mu.Unlock()
	if !t.Confirm {
		kickTaskLoop()
	}
	return &cp, nil
}

var errCronOverlapSkipped = errors.New("cron overlap skipped")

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

func ListTasks(limit int) string {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	if limit <= 0 || limit > len(tasks.order) {
		limit = len(tasks.order)
	}
	start := len(tasks.order) - limit
	if start < 0 {
		start = 0
	}
	var b strings.Builder
	for _, id := range tasks.order[start:] {
		t := tasks.items[id]
		if t == nil || t.Silent {
			continue
		}
		fmt.Fprintf(&b, "%s %s %s\n", t.ID, t.Feature, normalizeTaskStatus(t.Status))
	}
	if b.Len() == 0 {
		return "没有任务"
	}
	return strings.TrimSpace(b.String())
}

// TaskCounts 按状态统计任务数量，供指标与就绪探针使用。
func TaskCounts() (pending, running, done, failed int) {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	for _, id := range tasks.order {
		t := tasks.items[id]
		if t == nil {
			continue
		}
		switch normalizeTaskStatus(t.Status) {
		case taskPending, taskQueued, taskRetrying:
			pending++
		case taskRunning:
			running++
		case taskSucceeded:
			done++
		case taskFailed, taskDeadLetter:
			failed++
		}
	}
	return
}

// TaskStatusCounts 返回所有任务状态，供观测端点保持与任务列表一致。
func TaskStatusCounts() map[string]int {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	counts := map[string]int{}
	for _, id := range tasks.order {
		t := tasks.items[id]
		if t != nil {
			counts[normalizeTaskStatus(t.Status)]++
		}
	}
	return counts
}

// ActiveTaskCount 返回排队中与执行中的任务总数。
func ActiveTaskCount() int {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	return countActiveLocked("", "")
}

// ActiveCountByUser 返回某用户排队中与执行中的任务数。
func ActiveCountByUser(userID string) int {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	return countActiveLocked("user", userID)
}

// ActiveCountByFeature 返回某功能排队中与执行中的任务数。
func ActiveCountByFeature(feature string) int {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	return countActiveLocked("feature", feature)
}

// countActiveLocked 在已持有锁的前提下统计活动任务；field 为空表示全部。
func countActiveLocked(field, value string) int {
	n := 0
	for _, id := range tasks.order {
		t := tasks.items[id]
		if t == nil || !isTaskKeepingStatus(t.Status) {
			continue
		}
		switch field {
		case "user":
			if t.UserID != value {
				continue
			}
		case "feature":
			if t.Feature != value {
				continue
			}
		}
		n++
	}
	return n
}

// taskLoopReady 表示任务队列已初始化并开始消费。
func taskLoopReady() bool {
	return taskLoopStarted.Load()
}

func ListTaskItems(limit int) []*Task {
	return listTaskItems(TaskFilter{Limit: limit})
}

func (q *taskQueue) removeRunLocked(id string) {
	if q.runs != nil {
		delete(q.runs, id)
	}
}

func (q *taskQueue) notifyWaiter(id string, waiter chan *Task, remove bool) {
	q.mu.Lock()
	if waiter == nil {
		waiter = q.waits[id]
	}
	var cp *Task
	if fin := q.items[id]; fin != nil {
		c := *fin
		cp = &c
		if fin.Silent {
			q.appendSilentLocked(&c)
		}
	}
	if remove {
		delete(q.waits, id)
	}
	q.mu.Unlock()
	if waiter != nil {
		select {
		case waiter <- cp:
		default:
		}
	}
}

// appendSilentLocked 在持有锁时写入静默任务环形缓冲。
func (q *taskQueue) appendSilentLocked(t *Task) {
	q.silentRecent = append(q.silentRecent, t)
	if len(q.silentRecent) > silentTaskHistory {
		q.silentRecent = q.silentRecent[len(q.silentRecent)-silentTaskHistory:]
	}
}

// RecentSilentTasks 返回最近的静默任务（Agent 工具调用），按时间正序。
// 静默任务结束后会从任务队列删除，这里返回的是内存中的副本。
// userID 非空时只返回该用户发起的任务；all 为真时忽略用户过滤（主控查看全量）。
func RecentSilentTasks(userID string, all bool, limit int) []*Task {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	n := len(tasks.silentRecent)
	if limit <= 0 || limit > n {
		limit = n
	}
	start := n - limit
	if start < 0 {
		start = 0
	}
	out := make([]*Task, 0, limit)
	for _, t := range tasks.silentRecent[start:] {
		if !all && userID != "" && t.UserID != userID {
			continue
		}
		cp := *t
		out = append(out, &cp)
	}
	return out
}

// TaskFilter 控制任务列表的筛选条件，空字段表示不过滤。
// Viewer 非空时只返回该发起人的任务；All 为 true 时忽略 Viewer（主控视角）。
type TaskFilter struct {
	Status  string
	Feature string
	UserID  string
	Viewer  string
	All     bool
	Limit   int
}

func listTaskItems(filter TaskFilter) []*Task {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	limit := filter.Limit
	if limit <= 0 || limit > len(tasks.order) {
		limit = len(tasks.order)
	}
	out := make([]*Task, 0, limit)
	for i := len(tasks.order) - 1; i >= 0 && len(out) < limit; i-- {
		t := tasks.items[tasks.order[i]]
		if t == nil || t.Silent {
			continue
		}
		if filter.Status != "" && normalizeTaskStatus(t.Status) != normalizeTaskStatus(filter.Status) {
			continue
		}
		if filter.Feature != "" && t.Feature != filter.Feature {
			continue
		}
		if filter.UserID != "" && t.UserID != filter.UserID {
			continue
		}
		if !filter.All && strings.TrimSpace(filter.Viewer) != "" && t.UserID != filter.Viewer {
			continue
		}
		cp := *t
		out = append(out, &cp)
	}
	for left, right := 0, len(out)-1; left < right; left, right = left+1, right-1 {
		out[left], out[right] = out[right], out[left]
	}
	return out
}

// taskAccessibleLocked 判断操作者能否管理指定任务。调用方必须持有 tasks.mu。
// 主控可管理全部；其他身份只能管理自己发起的任务，避免跨用户读取或删除结果。
func taskAccessibleLocked(t *Task, actor string, all bool) bool {
	if t == nil {
		return false
	}
	if all {
		return true
	}
	actor = strings.TrimSpace(actor)
	return actor != "" && t.UserID == actor
}

// TaskForActor 返回任务快照，仅当操作者有权管理该任务时。用于审计与前置校验。
func TaskForActor(id, actor string, all bool) *Task {
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	t := tasks.items[id]
	if !taskAccessibleLocked(t, actor, all) {
		return nil
	}
	cp := *t
	return &cp
}

// RetryTaskAs 按操作者权限重试任务，非主控只能重试自己的任务。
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
