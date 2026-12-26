package core

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
)

func cronTestContainer(t *testing.T) {
	t.Helper()
	backup := ccs
	testContainer := &cronCmdContainer{cronSched: cron.New(cron.WithParser(cronSpecParser))}
	ccs = testContainer
	setupAgentBucket(t, "cron-scheduler")
	t.Cleanup(func() {
		if testContainer.cronSched != nil {
			testContainer.cronSched.Stop()
		}
		waitForCron(t, 5*time.Second, func() bool {
			idle := true
			testContainer.cronRunning.Range(func(_, _ any) bool {
				idle = false
				return false
			})
			return idle
		})
		resetTaskQueue()
		if ccs == testContainer {
			ccs = backup
		}
	})
}

func cronCmdSnapshot(cmd *CronCmd) CronCmd {
	ccs.RLock()
	defer ccs.RUnlock()
	return *cmd
}

func waitForCron(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等待定时任务结果超时")
}

func TestCronSchedulerRunsFeatureAndUpdatesStats(t *testing.T) {
	cronTestContainer(t)
	name := "定时功能-真实调度"
	_ = DeleteFeature(name)
	if err := UpsertFeature(Feature{
		Name: name, Kind: "builtin", Target: "help", Scope: "public",
		Enabled: true, Apps: []string{"*"},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteFeature(name) })
	raw, _ := json.Marshal(cronFeatureCommand{Type: "feature", Feature: name})
	cmd := &CronCmd{
		ID: "scheduler-feature", Name: name, Command: string(raw),
		Cron: "@every 1s", Status: false, Owner: "admin", OwnerRole: RoleMaster,
	}
	ccs.Pts = append(ccs.Pts, cmd)
	ccs.cronSched.Start()
	if !SetCronCmdStatus(cmd.ID, true, "admin", RoleMaster) {
		t.Fatal("启用定时任务失败")
	}
	if cmd.CronEntityId == 0 || len(ccs.cronSched.Entries()) != 1 {
		t.Fatalf("调度未挂载: entry=%d", cmd.CronEntityId)
	}
	waitForCron(t, 5*time.Second, func() bool {
		snap := cronCmdSnapshot(cmd)
		return snap.RunCount >= 1 && snap.LastStatus == executionSuccess
	})
	ccs.cronSched.Stop()

	snap := cronCmdSnapshot(cmd)
	if snap.LastRun == "" || snap.LastSuccess == "" || snap.FailCount != 0 {
		t.Fatalf("运行统计未回写: %+v", snap)
	}
	waitForCron(t, time.Second, func() bool {
		for _, e := range listExecutions(ExecutionFilter{Kind: executionKindCron, Limit: executionRetention}) {
			if e.Name == name && e.Status == executionSuccess && strings.Contains(e.Detail, "所有人") {
				return true
			}
		}
		return false
	})
}

func TestCronSchedulerFeatureWithConversation(t *testing.T) {
	cronTestContainer(t)
	const appID = "cron-app"
	appConnPool.mu.Lock()
	oldItems, oldDefault := appConnPool.items, appConnPool.defaultID
	appConnPool.items = map[string]*appRuntime{appID: {cfg: AppConn{AppID: appID}}}
	appConnPool.defaultID = appID
	appConnPool.mu.Unlock()
	t.Cleanup(func() {
		appConnPool.mu.Lock()
		appConnPool.items, appConnPool.defaultID = oldItems, oldDefault
		appConnPool.mu.Unlock()
	})
	rememberConvApp("conv-cron", appID)

	name := "定时功能-会话"
	_ = DeleteFeature(name)
	if err := UpsertFeature(Feature{
		Name: name, Kind: "builtin", Target: "help", Scope: "public",
		Enabled: true, Apps: []string{"*"},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteFeature(name) })
	raw, _ := json.Marshal(cronFeatureCommand{
		Type: "feature", Feature: name, ConversationID: "conv-cron",
	})
	cmd := &CronCmd{
		ID: "scheduler-feature-chat", Name: name, Command: string(raw),
		Status: true, Owner: "admin", OwnerRole: RoleMaster,
	}
	ccs.Pts = append(ccs.Pts, cmd)
	runCronCmd(cmd)
	waitForCron(t, 5*time.Second, func() bool {
		snap := cronCmdSnapshot(cmd)
		return snap.RunCount == 1 && snap.LastStatus != ""
	})
	snap := cronCmdSnapshot(cmd)
	if snap.RunCount != 1 || snap.LastStatus != executionSuccess || snap.LastError != "" {
		t.Fatalf("带会话功能执行失败: %+v", snap)
	}
	execs := listExecutions(ExecutionFilter{Kind: executionKindCron, Name: name, Limit: 1})
	if len(execs) != 1 || execs[0].Status != executionSuccess || !strings.Contains(execs[0].Detail, "所有人") {
		t.Fatalf("带会话功能执行记录错误: %+v", execs)
	}
}

func TestCronSchedulerFailurePausesAndRemovesEntry(t *testing.T) {
	cronTestContainer(t)
	cmd := &CronCmd{
		ID: "scheduler-fail", Name: "失败熔断", Command: "__missing_cron_command__",
		Cron: "0 * * * *", Status: true, Owner: "ops1", OwnerRole: RoleOps,
	}
	ccs.Pts = append(ccs.Pts, cmd)
	ccs.schedule(cmd)
	if cmd.CronEntityId == 0 || len(ccs.cronSched.Entries()) != 1 {
		t.Fatal("初始调度未挂载")
	}
	runCronCmd(cmd)
	waitForCron(t, 5*time.Second, func() bool {
		snap := cronCmdSnapshot(cmd)
		return snap.RunCount == 1 && snap.LastStatus != ""
	})
	runCronCmd(cmd)
	waitForCron(t, 5*time.Second, func() bool {
		snap := cronCmdSnapshot(cmd)
		return snap.RunCount == 2 && snap.LastStatus != ""
	})
	runCronCmd(cmd)
	waitForCron(t, 5*time.Second, func() bool {
		snap := cronCmdSnapshot(cmd)
		return snap.RunCount == 3 && snap.LastStatus != ""
	})

	snap := cronCmdSnapshot(cmd)
	if snap.Status || snap.FailCount != 3 || snap.RunCount != 3 ||
		snap.LastStatus != executionFailed || !strings.Contains(snap.LastError, "已暂停") {
		t.Fatalf("失败熔断状态错误: %+v", snap)
	}
	if snap.CronEntityId != 0 || len(ccs.cronSched.Entries()) != 0 {
		t.Fatalf("熔断后调度应移除: entry=%d remaining=%d", snap.CronEntityId, len(ccs.cronSched.Entries()))
	}
	triggerCronCmd(cmd)
	if got := cronCmdSnapshot(cmd).RunCount; got != 3 {
		t.Fatalf("暂停后不应再次触发，RunCount=%d", got)
	}
}

func TestCronSchedulerDispatchesChatText(t *testing.T) {
	cronTestContainer(t)
	const handle = "__cron_chat_dispatch__"
	got := make(chan *Faker, 1)
	cmdRouter.Store(handle, func() {
		if s, ok := CurrentSender().(*Faker); ok {
			got <- s
		}
	})
	t.Cleanup(func() { cmdRouter.Delete(handle) })
	snapshot := Functions
	Functions = append([]*Function(nil), snapshot...)
	Functions = append(Functions, &Function{Title: "定时聊天命令", Handle: handle, Origin: true})
	t.Cleanup(func() { Functions = snapshot })

	cmd := &CronCmd{
		ID: "scheduler-chat", Name: "聊天派发", Command: handle,
		GroupManager: []string{"conv-chat"}, Owner: "ops1", OwnerRole: RoleOps,
	}
	ccs.Pts = append(ccs.Pts, cmd)
	runCronCmd(cmd)
	select {
	case sender := <-got:
		if sender.ChatID != "conv-chat" || sender.UserID != "ops1" {
			t.Fatalf("会话派发上下文错误: %+v", sender)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("纯文本命令未派发进绑定会话")
	}
	waitForCron(t, 5*time.Second, func() bool {
		snap := cronCmdSnapshot(cmd)
		return snap.RunCount == 1 && snap.LastStatus != ""
	})
	snap := cronCmdSnapshot(cmd)
	if snap.RunCount != 1 || snap.LastStatus != executionSuccess {
		t.Fatalf("会话派发统计错误: %+v", snap)
	}
}

func TestCronSchedulerOnceCommandAndCleanup(t *testing.T) {
	cronTestContainer(t)
	const handle = "__cron_once_command__"
	var called atomic.Bool
	cmdRouter.Store(handle, func() { called.Store(true) })
	t.Cleanup(func() { cmdRouter.Delete(handle) })
	raw, _ := json.Marshal(cronFeatureCommand{Type: "command", Command: handle})
	cmd := &CronCmd{
		ID: "scheduler-once", Name: "一次性", Command: string(raw), IsOnce: true,
		Status: true, Owner: "ops1", OwnerRole: RoleOps,
	}
	ccs.Pts = append(ccs.Pts, cmd)
	runCronCmd(cmd)
	waitForCron(t, 5*time.Second, func() bool {
		ccs.RLock()
		defer ccs.RUnlock()
		return len(ccs.Pts) == 0
	})
	if !called.Load() {
		t.Fatal("type=command 未执行")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && cronCmdSnapshot(cmd).LastStatus == "" {
		time.Sleep(10 * time.Millisecond)
	}
	snap := cronCmdSnapshot(cmd)
	if snap.LastRunningTime == "" || snap.RunCount != 1 || snap.LastStatus != executionSuccess {
		t.Fatalf("一次性任务统计错误: %+v", snap)
	}
}

func TestCronSchedulerSkipsReentry(t *testing.T) {
	cronTestContainer(t)
	const handle = "__cron_blocking_command__"
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	cmdRouter.Store(handle, func() {
		calls.Add(1)
		close(entered)
		<-release
	})
	t.Cleanup(func() { cmdRouter.Delete(handle) })
	cmd := &CronCmd{
		ID: "scheduler-reentry", Name: "防重入", Command: handle,
		Status: true, Owner: "admin", OwnerRole: RoleMaster,
	}
	ccs.Pts = append(ccs.Pts, cmd)
	runCronCmd(cmd)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("首次执行未启动")
	}
	if startCronCmd(cmd) {
		t.Fatal("执行中再次触发应被跳过")
	}
	if ran := RunCronCmdsByIds([]string{cmd.ID}, "admin", RoleMaster); ran != 0 {
		t.Fatalf("执行中手动触发应跳过，ran=%d", ran)
	}
	close(release)
	waitForCron(t, 5*time.Second, func() bool {
		snap := cronCmdSnapshot(cmd)
		return snap.RunCount == 1 && snap.LastStatus == executionSuccess
	})
	snap := cronCmdSnapshot(cmd)
	if calls.Load() != 1 || snap.RunCount != 1 {
		t.Fatalf("重入未跳过: calls=%d run_count=%d", calls.Load(), snap.RunCount)
	}
}

func TestCronSchedulerDisabled(t *testing.T) {
	t.Setenv("JIYING_CRON_ENABLED", "0")
	cronTestContainer(t)
	var called atomic.Bool
	const handle = "__cron_disabled_command__"
	cmdRouter.Store(handle, func() { called.Store(true) })
	t.Cleanup(func() { cmdRouter.Delete(handle) })
	cmd := &CronCmd{
		ID: "scheduler-disabled", Name: "调度关闭", Command: handle,
		Cron: "* * * * *", Status: true, Owner: "admin", OwnerRole: RoleMaster,
	}
	ccs.Pts = append(ccs.Pts, cmd)
	ccs.schedule(cmd)
	if cmd.CronEntityId != 0 || len(ccs.cronSched.Entries()) != 0 {
		t.Fatal("调度关闭时不应挂载任务")
	}
	triggerCronCmd(cmd)
	if called.Load() || cronCmdSnapshot(cmd).RunCount != 0 {
		t.Fatal("调度关闭时不应触发任务")
	}
}

func TestCronSchedulerTimezoneNextRun(t *testing.T) {
	cronTestContainer(t)
	cmd := &CronCmd{
		ID: "scheduler-tz", Name: "时区", Command: "status", Cron: "0 0 9 * * *",
		Status: true, Owner: "ops1", OwnerRole: RoleOps, Timezone: "Asia/Shanghai",
	}
	ccs.Pts = append(ccs.Pts, cmd)
	ccs.schedule(cmd)
	if cmd.CronEntityId == 0 {
		t.Fatal("时区任务未挂载")
	}
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	got := nextCronRunFor(cmd, now)
	if got != "2026-12-26 09:00:00" {
		t.Fatalf("next_run_at 应按任务时区计算，got %q", got)
	}
	ny := &CronCmd{Cron: "0 0 9 * * *", Timezone: "America/New_York", TimeoutSec: 120, Overlap: cronOverlapSkip}
	gotNY := nextCronRunFor(ny, now)
	if gotNY != "2026-12-26 09:00:00" {
		t.Fatalf("纽约时区下次运行错误: %q", gotNY)
	}
	if got := nextCronRun("0 0 9 * * *", now); got == "" {
		t.Fatal("空时区应回退服务本地时区")
	}
}

func TestCronCatchUpOnlyOnce(t *testing.T) {
	cronTestContainer(t)
	const handle = "__cron_catch_up__"
	var calls atomic.Int32
	cmdRouter.Store(handle, func() { calls.Add(1) })
	t.Cleanup(func() { cmdRouter.Delete(handle) })
	cmd := &CronCmd{
		ID: "catch-up-once", Name: "补跑", Command: handle, Cron: "0 * * * *",
		Status: true, Owner: "ops1", OwnerRole: RoleOps, CatchUp: true,
		CreateOn: "2026-01-01 00:00:00", LastRun: "2026-01-01 00:00:00",
	}
	ccs.Pts = append(ccs.Pts, cmd)
	ccs.catchUpAll()
	waitForCron(t, 5*time.Second, func() bool {
		snap := cronCmdSnapshot(cmd)
		return snap.RunCount == 1 && snap.LastStatus != ""
	})
	ccs.catchUpAll()
	time.Sleep(150 * time.Millisecond)
	snap := cronCmdSnapshot(cmd)
	if calls.Load() != 1 || snap.RunCount != 1 {
		t.Fatalf("catch_up 只应补跑一次: calls=%d run_count=%d", calls.Load(), snap.RunCount)
	}
	recent := &CronCmd{
		ID: "catch-up-fresh", Name: "无需补跑", Command: handle, Cron: "0 * * * *",
		Status: true, Owner: "ops1", OwnerRole: RoleOps, CatchUp: true,
		CreateOn: time.Now().Format("2006-01-02 15:04:05"), LastRun: time.Now().Format("2006-01-02 15:04:05"),
	}
	if cronCatchUpDue(recent, time.Now()) {
		t.Fatal("最近计划未过期的任务不应补跑")
	}
}

func TestCronOverlapSkip(t *testing.T) {
	cronTestContainer(t)
	const handle = "__cron_overlap_real__"
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	var once atomic.Bool
	cmdRouter.Store(handle, func() {
		calls.Add(1)
		if once.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
	})
	t.Cleanup(func() { cmdRouter.Delete(handle) })
	cmd := &CronCmd{
		ID: "overlap-real", Name: "真实抢占", Command: handle, Cron: "* * * * *",
		Status: true, Owner: "ops1", OwnerRole: RoleOps,
	}
	ccs.Pts = append(ccs.Pts, cmd)
	if !startCronCmd(cmd) {
		t.Fatal("首次入队失败")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("首次任务未开始执行")
	}
	if startCronCmd(cmd) {
		t.Fatal("已有 running 任务时应跳过")
	}
	if ran := RunCronCmdsByIds([]string{cmd.ID}, "ops1", RoleOps); ran != 0 {
		t.Fatalf("手动触发也应受 overlap=skip 约束: ran=%d", ran)
	}
	close(release)
	waitForCron(t, 5*time.Second, func() bool {
		snap := cronCmdSnapshot(cmd)
		return snap.RunCount == 1 && snap.LastStatus == executionSuccess
	})
	if calls.Load() != 1 {
		t.Fatalf("重复任务不应执行: calls=%d", calls.Load())
	}

	const allowHandle = "__cron_overlap_allow__"
	cmdRouter.Store(allowHandle, func() { calls.Add(1) })
	t.Cleanup(func() { cmdRouter.Delete(allowHandle) })
	allow := &CronCmd{
		ID: "overlap-allow", Name: "允许重叠", Command: allowHandle, Cron: "* * * * *",
		Status: true, Owner: "ops1", OwnerRole: RoleOps, Overlap: cronOverlapAllow,
	}
	ccs.Pts = append(ccs.Pts, allow)
	if !startCronCmd(allow) {
		t.Fatal("允许重叠任务首次入队失败")
	}
	waitForCron(t, 5*time.Second, func() bool {
		_, ok := recentCronTask("overlap-allow", taskQueued, taskRunning, taskSucceeded)
		return ok
	})
	if !startCronCmd(allow) {
		t.Fatal("overlap=allow 时重复触发不应跳过")
	}
}

func TestCronRetryThroughQueue(t *testing.T) {
	cronTestContainer(t)
	t.Setenv("JIYING_TASK_RETRY_BACKOFF_SEC", "0")
	const handle = "__cron_retry_queue__"
	var attempts atomic.Int32
	cmdRouter.Store(handle, func() {
		if attempts.Add(1) < 2 {
			panic("retry once")
		}
	})
	t.Cleanup(func() { cmdRouter.Delete(handle) })
	cmd := &CronCmd{
		ID: "retry-queue", Name: "队列重试", Command: handle, Cron: "0 * * * *",
		Status: true, Owner: "ops1", OwnerRole: RoleOps, MaxRetries: 1,
	}
	ccs.Pts = append(ccs.Pts, cmd)
	if !startCronCmd(cmd) {
		t.Fatal("重试任务入队失败")
	}
	waitForCron(t, 5*time.Second, func() bool {
		task, ok := recentCronTask("retry-queue", taskSucceeded)
		return ok && task.Attempt == 2 && task.MaxRetries == 1 && task.Source == "cron:retry-queue"
	})
	snap := cronCmdSnapshot(cmd)
	if attempts.Load() != 2 || snap.RunCount != 2 || snap.LastStatus != executionSuccess {
		t.Fatalf("队列重试结果错误: attempts=%d snap=%+v", attempts.Load(), snap)
	}
}

func TestCronLegacyJSONAndOptionValidation(t *testing.T) {
	var legacy CronCmd
	if err := json.Unmarshal([]byte(`{"id":"1","name":"旧任务","command":"status","cron":"0 * * * *","status":true,"owner":"ops1","owner_role":"ops"}`), &legacy); err != nil {
		t.Fatal(err)
	}
	normalizeCronCmd(&legacy)
	if legacy.TimeoutSec != cronDefaultTimeoutSec || legacy.Overlap != cronOverlapSkip ||
		legacy.Timezone != "" || legacy.MaxRetries != 0 || legacy.CatchUp || legacy.LastRunAt != "" {
		t.Fatalf("旧 JSON 默认值错误: %+v", legacy)
	}
	if err := validateCronOptions("Not/AZone", cronOverlapSkip, 120, 0); err == nil {
		t.Fatal("非法时区应被拒绝")
	}
	if err := validateCronOptions("Asia/Shanghai", "wat", 120, 0); err == nil {
		t.Fatal("非法 overlap 应被拒绝")
	}
	if err := validateCronOptions("", cronOverlapSkip, 0, 0); err == nil {
		t.Fatal("timeout_sec=0 应被拒绝")
	}
	if err := validateCronOptions("", cronOverlapSkip, 120, 6); err == nil {
		t.Fatal("max_retries>5 应被拒绝")
	}
}

func recentCronTask(cronID string, statuses ...string) (*Task, bool) {
	source := "cron:" + cronID
	allow := make(map[string]bool, len(statuses))
	for _, status := range statuses {
		allow[normalizeTaskStatus(status)] = true
	}
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
	for i := len(tasks.order) - 1; i >= 0; i-- {
		t := tasks.items[tasks.order[i]]
		if t == nil || t.Source != source {
			continue
		}
		if len(allow) > 0 && !allow[normalizeTaskStatus(t.Status)] {
			continue
		}
		cp := *t
		return &cp, true
	}
	return nil, false
}
