// taskq.go: 任务模型、配置、队列容器、初始化、存储与取消锚点。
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
