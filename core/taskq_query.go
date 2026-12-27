// taskq_query.go: 任务列表、计数、过滤与访问控制查询。
package core

import (
	"fmt"
	"strings"
)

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
