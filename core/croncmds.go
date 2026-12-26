package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"jiying/middleware/develop/a_boltdb"
	"jiying/middleware/utils"
)

type CronCmd struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Command      string   `json:"command"`
	Cron         string   `json:"cron"`
	Owner        string   `json:"owner"`
	AppID        string   `json:"app_id,omitempty"`
	Type         []string `json:"type"`
	Log          string   `json:"log"`
	Status       bool     `json:"status"`
	UseVersion   string   `json:"use_version"`
	CreateOn     string   `json:"create_on"`
	UpdateOn     string   `json:"update_on"`
	LastRun      string   `json:"last_run"`
	LastSuccess  string   `json:"last_success"`
	Start        string   `json:"start"`
	End          string   `json:"end"`
	Operator     string   `json:"operator"`
	Report       bool     `json:"report"`
	GroupManager []string `json:"group_manager"`
	UserManager  []string `json:"user_manager"`
	GroupIdWhite []string `json:"group_id_white"`
	GroupIdBlack []string `json:"group_id_black"`
	UserIdWhite  []string `json:"user_id_white"`
	UserIdBlack  []string `json:"user_id_black"`

	IsOnce          bool   `json:"is_once,omitempty"`
	LastRunningTime string `json:"last_running_time,omitempty"`
	LastStatus      string `json:"last_status,omitempty"`
	LastError       string `json:"last_error,omitempty"`
	NextRunAt       string `json:"next_run_at,omitempty"`
	OwnerRole       string `json:"owner_role,omitempty"`
	RunCount        int    `json:"run_count"`
	FailCount       int    `json:"fail_count"`
	Timezone        string `json:"timezone,omitempty"`
	TimeoutSec      int    `json:"timeout_sec,omitempty"`
	MaxRetries      int    `json:"max_retries,omitempty"`
	Overlap         string `json:"overlap,omitempty"`
	CatchUp         bool   `json:"catch_up,omitempty"`
	LastRunAt       string `json:"last_run_at,omitempty"`
	CronEntityId    cron.EntryID
}

const (
	cronDefaultTimeoutSec = 120
	cronMaxTimeoutSec     = 3600
	cronMaxRetriesUpper   = 5
	cronOverlapSkip       = "skip"
	cronOverlapAllow      = "allow"
)

type cronCmdContainer struct {
	sync.RWMutex
	Bucket      *a_boltdb.Store
	MaxId       *utils.IDGenerator
	Position    *utils.PositionGenerator
	Pts         []*CronCmd
	cronSched   *cron.Cron
	cronRunning sync.Map
}

var ccs = &cronCmdContainer{}

// cronSpecParser 同时接受 5 段（标准）与 6 段（含秒）表达式，
// 校验与挂载共用同一解析器，避免“校验通过但挂载失败”。
var cronSpecParser = cron.NewParser(
	cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
)

func initCronCmds() {
	bkt, err := a_boltdb.NewBucket("cronCmds", 8)
	if err != nil {
		GetMyLog().Warn("定时任务桶创建失败: %v", err)
		bkt = nil
	}
	ccs.Bucket = bkt
	ccs.MaxId = utils.NewIDGenerator(0)
	ccs.Position = utils.NewPositionGenerator()
	ccs.cronSched = cron.New(cron.WithParser(cronSpecParser))
	// 多实例部署时只让一个实例运行调度器，避免同一任务在每个副本各触发一次。
	// 未启用调度的实例仍保留配置读写与手动执行能力。
	if cronSchedulerEnabled() {
		ccs.cronSched.Start()
	} else {
		GetMyLog().Info("定时调度已按实例配置停用（仍可查看和执行定时任务）")
	}
	ccs.afterLoad()
	if cronSchedulerEnabled() {
		ccs.Lock()
		for _, c := range ccs.Pts {
			ccs.scheduleLocked(c)
		}
		ccs.Unlock()
		ccs.catchUpAll()
	}
	registerSysCommand("定时任务管理", "cron_manage", 5, func() {
		ccs.reportAll()
	})
	if ccs.cronSched != nil {
		if cronSchedulerEnabled() {
			_, _ = ccs.cronSched.AddFunc("0 */10 * * * *", ccs.cleanOnceTasks)
		}
	}
}

func (c *cronCmdContainer) each(fn func(*CronCmd)) {
	c.RLock()
	defer c.RUnlock()
	for _, p := range c.Pts {
		if p != nil {
			fn(p)
		}
	}
}

func (c *cronCmdContainer) add(cmd *CronCmd) string {
	c.Lock()
	defer c.Unlock()
	if cmd.ID == "" {
		if c.MaxId == nil {
			c.MaxId = utils.NewIDGenerator(0)
		}
		cmd.ID = fmt.Sprintf("%d", c.MaxId.NewID())
	}
	if cmd.CreateOn == "" {
		cmd.CreateOn = time.Now().Format("2006-01-02 15:04:05")
	}
	normalizeCronCmd(cmd)
	c.Pts = append(c.Pts, cmd)
	c.save(cmd)
	if c.cronSched != nil {
		c.scheduleLocked(cmd)
	}
	return cmd.ID
}

func (c *cronCmdContainer) save(cmd *CronCmd) {
	if c.Bucket == nil || cmd == nil {
		return
	}
	c.Bucket.Set(cmd.ID, cmd)
}

// schedule 挂载定时任务并记录调度 ID。
func (c *cronCmdContainer) schedule(cmd *CronCmd) {
	c.Lock()
	defer c.Unlock()
	c.scheduleLocked(cmd)
}

// scheduleLocked 挂载定时任务；调用方必须持有 ccs 写锁。
func (c *cronCmdContainer) scheduleLocked(cmd *CronCmd) {
	if cmd == nil || !cmd.Status || cmd.Cron == "" || !cronSchedulerEnabled() {
		return
	}
	if c.cronSched == nil {
		return
	}
	normalizeCronCmd(cmd)
	spec := cronSpecWithTimezone(cmd.Cron, cmd.Timezone)
	if !isValidCronSpec(spec) {
		GetMyLog().Warn("定时任务 %s 表达式无效: %s", cmd.Name, spec)
		return
	}
	sched, err := cronSpecParser.Parse(spec)
	if err != nil {
		GetMyLog().Warn("定时任务 %s 挂载失败: %v", cmd.Name, err)
		return
	}
	eid := c.cronSched.Schedule(sched, cron.FuncJob(func() { triggerCronCmd(cmd) }))
	cmd.CronEntityId = eid
}

// rescheduleLocked 移除旧调度并按当前状态重新挂载。调用方必须持有 ccs 写锁。
func (c *cronCmdContainer) rescheduleLocked(cmd *CronCmd) {
	if cmd == nil {
		return
	}
	if c.cronSched != nil && cmd.CronEntityId > 0 {
		c.cronSched.Remove(cmd.CronEntityId)
		cmd.CronEntityId = 0
	}
	c.scheduleLocked(cmd)
}

func (c *cronCmdContainer) cleanOnceTasks() {
	c.Lock()
	defer c.Unlock()
	out := c.Pts[:0]
	for _, p := range c.Pts {
		if p != nil && p.IsOnce && (p.LastRun != "" || p.LastStatus != "" || p.LastRunningTime != "") {
			if c.cronSched != nil && p.CronEntityId > 0 {
				c.cronSched.Remove(p.CronEntityId)
			}
			if c.Bucket != nil {
				c.Bucket.Delete(p.ID)
			}
			GetMyLog().Info("一次性定时任务已完成清理 %s", p.ID)
			continue
		}
		out = append(out, p)
	}
	c.Pts = out
}

func (c *cronCmdContainer) delete(id string) {
	c.Lock()
	defer c.Unlock()
	out := c.Pts[:0]
	for _, p := range c.Pts {
		if p != nil && p.ID == id {
			if c.Bucket != nil {
				c.Bucket.Delete(id)
			}
			continue
		}
		out = append(out, p)
	}
	c.Pts = out
}

func (c *cronCmdContainer) toggle(id string) {
	c.Lock()
	defer c.Unlock()
	for _, p := range c.Pts {
		if p != nil && p.ID == id {
			p.Status = !p.Status
			c.rescheduleLocked(p)
			c.save(p)
			return
		}
	}
}

func (c *cronCmdContainer) afterLoad() {
	if c.Bucket == nil {
		return
	}
	for _, k := range c.Bucket.Keys() {
		data := c.Bucket.GetBytes(k)
		if len(data) == 0 {
			continue
		}
		var cmd CronCmd
		if err := json.Unmarshal(data, &cmd); err != nil {
			continue
		}
		cmd.ID = k
		normalizeCronCmd(&cmd)
		c.Pts = append(c.Pts, &cmd)
		if c.MaxId != nil {
			var n int64
			if _, err := fmt.Sscanf(k, "%d", &n); err == nil {
				c.MaxId.SetMaxId(n)
			}
		}
	}
	if cronSchedulerEnabled() {
		c.Lock()
		for _, cmd := range c.Pts {
			if cmd != nil {
				normalizeCronCmd(cmd)
			}
		}
		c.Unlock()
	}
}

func normalizeCronCmd(cmd *CronCmd) {
	if cmd == nil {
		return
	}
	cmd.Timezone = strings.TrimSpace(cmd.Timezone)
	if cmd.TimeoutSec <= 0 {
		cmd.TimeoutSec = cronDefaultTimeoutSec
	}
	if cmd.Overlap == "" {
		cmd.Overlap = cronOverlapSkip
	}
	cmd.Overlap = strings.ToLower(strings.TrimSpace(cmd.Overlap))
	if cmd.TimeoutSec > cronMaxTimeoutSec {
		cmd.TimeoutSec = cronMaxTimeoutSec
	}
	if cmd.MaxRetries < 0 {
		cmd.MaxRetries = 0
	}
	if cmd.MaxRetries > cronMaxRetriesUpper {
		cmd.MaxRetries = cronMaxRetriesUpper
	}
	if cmd.Overlap != cronOverlapSkip && cmd.Overlap != cronOverlapAllow {
		cmd.Overlap = cronOverlapSkip
	}
	if cmd.LastRunAt == "" && cmd.LastRun != "" {
		cmd.LastRunAt = cmd.LastRun
	}
}

func validateCronOptions(timezone, overlap string, timeoutSec, maxRetries int) error {
	timezone = strings.TrimSpace(timezone)
	if timezone != "" {
		if _, err := time.LoadLocation(timezone); err != nil {
			return fmt.Errorf("时区无效，请填写 IANA 时区名称（如 Asia/Shanghai）")
		}
	}
	if timeoutSec <= 0 || timeoutSec > cronMaxTimeoutSec {
		return fmt.Errorf("timeout_sec 必须在 1-3600 之间")
	}
	if maxRetries < 0 || maxRetries > cronMaxRetriesUpper {
		return fmt.Errorf("max_retries 必须在 0-5 之间")
	}
	overlap = strings.ToLower(strings.TrimSpace(overlap))
	if overlap != "" && overlap != cronOverlapSkip && overlap != cronOverlapAllow {
		return fmt.Errorf("overlap 仅支持 skip 或 allow")
	}
	return nil
}

func applyCronOptions(cmd *CronCmd, fields map[string]interface{}) error {
	if cmd == nil {
		return nil
	}
	tz := cmd.Timezone
	if v, ok := fields["timezone"].(string); ok {
		tz = strings.TrimSpace(v)
	}
	timeoutSec := cmd.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = cronDefaultTimeoutSec
	}
	if v, ok := fields["timeout_sec"]; ok {
		n, err := parseCronInt(v)
		if err != nil {
			return fmt.Errorf("timeout_sec 必须是整数")
		}
		timeoutSec = n
	}
	maxRetries := cmd.MaxRetries
	if v, ok := fields["max_retries"]; ok {
		n, err := parseCronInt(v)
		if err != nil {
			return fmt.Errorf("max_retries 必须是整数")
		}
		maxRetries = n
	}
	overlap := cmd.Overlap
	if overlap == "" {
		overlap = cronOverlapSkip
	}
	if v, ok := fields["overlap"].(string); ok {
		overlap = strings.ToLower(strings.TrimSpace(v))
	}
	if err := validateCronOptions(tz, overlap, timeoutSec, maxRetries); err != nil {
		return err
	}
	cmd.Timezone = tz
	cmd.TimeoutSec = timeoutSec
	cmd.MaxRetries = maxRetries
	cmd.Overlap = overlap
	if v, ok := fields["catch_up"].(bool); ok {
		cmd.CatchUp = v
	}
	return nil
}

func parseCronInt(v interface{}) (int, error) {
	switch x := v.(type) {
	case int:
		return x, nil
	case int64:
		return int(x), nil
	case float64:
		if x != float64(int(x)) {
			return 0, fmt.Errorf("not int")
		}
		return int(x), nil
	case string:
		return strconv.Atoi(strings.TrimSpace(x))
	default:
		return 0, fmt.Errorf("not int")
	}
}

func (c *cronCmdContainer) reportAll() {
	c.RLock()
	defer c.RUnlock()
	for _, p := range c.Pts {
		if p == nil {
			continue
		}
		st := "停用"
		if p.Status {
			st = "启用"
		}
		GetMyLog().Info("定时任务 [%s] %s %s → %s", p.ID, p.Name, st, p.Cron)
	}
}

// catchUpAll 对已加载任务执行一次补偿检查，供测试与启动路径复用。
func (c *cronCmdContainer) catchUpAll() {
	now := time.Now()
	c.RLock()
	due := make([]*CronCmd, 0, len(c.Pts))
	for _, cmd := range c.Pts {
		if cmd == nil || !cmd.Status || !cmd.CatchUp || cmd.LastRunningTime != "" {
			continue
		}
		if cronCatchUpDue(cmd, now) {
			due = append(due, cmd)
		}
	}
	c.RUnlock()
	for _, cmd := range due {
		_ = startCronCmdAt(cmd, now)
	}
}

// cronCatchUpDue 判断最近一次执行之后是否已有计划时间到期；只补一次，避免补历史。
func cronCatchUpDue(cmd *CronCmd, now time.Time) bool {
	if cmd == nil || strings.TrimSpace(cmd.Cron) == "" {
		return false
	}
	cp := *cmd
	normalizeCronCmd(&cp)
	last := parseCronLastRun(&cp)
	if last.IsZero() {
		last = parseCronTime(cp.CreateOn)
	}
	if last.IsZero() || last.After(now) {
		return false
	}
	sched, err := cronSpecParser.Parse(cronSpecWithTimezone(cp.Cron, cp.Timezone))
	if err != nil {
		return false
	}
	next := sched.Next(last)
	return !next.IsZero() && !next.After(now)
}

func cronSpecWithTimezone(spec, timezone string) string {
	spec = strings.TrimSpace(spec)
	tz := strings.TrimSpace(timezone)
	if tz == "" || strings.HasPrefix(spec, "CRON_TZ=") || strings.HasPrefix(spec, "TZ=") {
		return spec
	}
	return "CRON_TZ=" + tz + " " + spec
}

func cronLocation(timezone string) (*time.Location, error) {
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		return time.Local, nil
	}
	return time.LoadLocation(tz)
}

func parseCronLastRun(cmd *CronCmd) time.Time {
	if cmd == nil {
		return time.Time{}
	}
	for _, raw := range []string{cmd.LastRunAt, cmd.LastRun} {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t
		}
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", raw, time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

func parseCronTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", raw, time.Local); err == nil {
		return t
	}
	return time.Time{}
}

func runCronCmd(cmd *CronCmd) {
	_ = startCronCmd(cmd)
}

func triggerCronCmd(cmd *CronCmd) {
	if cmd == nil || !cronSchedulerEnabled() {
		return
	}
	ccs.RLock()
	enabled := cmd.Status
	ccs.RUnlock()
	if !enabled {
		return
	}
	_ = startCronCmdAt(cmd, time.Now())
}

// startCronCmd 把定时任务交给统一任务队列执行。
func startCronCmd(cmd *CronCmd) bool {
	return startCronCmdAt(cmd, time.Now())
}

func startCronCmdAt(cmd *CronCmd, scheduledAt time.Time) bool {
	if cmd == nil {
		return false
	}
	now := time.Now()
	ccs.RLock()
	if ccs.cronSched == nil {
		ccs.RUnlock()
		return false
	}
	stored := ccs.findLocked(cmd.ID)
	if stored == nil {
		ccs.RUnlock()
		return false
	}
	cmd = stored
	cp := *cmd
	normalizeCronCmd(&cp)
	overlap := cp.Overlap
	timeout := time.Duration(cp.TimeoutSec) * time.Second
	maxRetries := cp.MaxRetries
	ccs.RUnlock()
	if overlap == cronOverlapSkip && cronHasActiveTask(cp.ID) {
		GetMyLog().Warn("定时任务 %s 已有排队或执行中的任务，跳过本次触发", cp.Name)
		RecordAudit("system", "cron.overlap_skip", cp.ID, cp.Name, "跳过: 已有 queued/running/retrying 任务")
		return false
	}
	source := "cron:" + cp.ID
	t := &Task{
		ID:             fmt.Sprintf("cron-%s-%d", cp.ID, now.UnixNano()),
		Feature:        cronTaskFeature(cp.Name),
		Args:           cp.Command,
		ConversationID: cronTaskConversation(&cp),
		UserID:         cronIdentity(&cp),
		ReplyTo:        cronTaskReply(&cp),
		AppID:          cp.AppID,
		Source:         source,
		TimeoutSec:     int(timeout / time.Second),
		MaxRetries:     maxRetries,
		MaxRetriesSet:  true,
		Status:         taskQueued,
	}
	if scheduledAt.IsZero() {
		scheduledAt = now
	}
	t.ScheduledAt = scheduledAt.UTC().Format(time.RFC3339)
	var err error
	if overlap == cronOverlapSkip {
		_, err = EnqueueCronTask(*t)
	} else {
		_, err = EnqueueTask(*t)
	}
	if err != nil {
		if overlap == cronOverlapSkip && errors.Is(err, errCronOverlapSkipped) {
			GetMyLog().Warn("定时任务 %s 已有排队或执行中的任务，跳过本次触发", cp.Name)
			RecordAudit("system", "cron.overlap_skip", cp.ID, cp.Name, "跳过: 已有 queued/running/retrying 任务")
			return false
		}
		GetMyLog().Warn("定时任务 %s 入队失败: %v", cp.Name, err)
		return false
	}
	ccs.Lock()
	cmd.LastRunningTime = now.Format("2006-01-02 15:04:05")
	cmd.LastRunAt = now.UTC().Format(time.RFC3339)
	ccs.save(cmd)
	ccs.Unlock()
	GetMyLog().Info("定时任务 %s 已入队: %s", cp.Name, t.ID)
	return true
}

func (c *cronCmdContainer) findLocked(id string) *CronCmd {
	id = strings.TrimSpace(id)
	for _, p := range c.Pts {
		if p != nil && p.ID == id {
			return p
		}
	}
	return nil
}

func cronTaskFeature(name string) string {
	return "cron:" + strings.TrimSpace(name)
}

func cronTaskConversation(cmd *CronCmd) string {
	if cmd == nil {
		return ""
	}
	if len(cmd.GroupManager) > 0 {
		return strings.TrimSpace(cmd.GroupManager[0])
	}
	return ""
}

func cronTaskReply(cmd *CronCmd) string {
	return ""
}

func cronTaskSourceID(source string) string {
	source = strings.TrimSpace(source)
	if !strings.HasPrefix(source, "cron:") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(source, "cron:"))
}

func cronHasActiveTask(cronID string) bool {
	cronID = strings.TrimSpace(cronID)
	if cronID == "" {
		return false
	}
	source := "cron:" + cronID
	tasks.mu.Lock()
	defer tasks.mu.Unlock()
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

func runCronQueuedTask(ctx context.Context, t *Task, cronID string) (out string, err error) {
	if t == nil {
		return "", fmt.Errorf("缺少任务")
	}
	ccs.RLock()
	cmd := ccs.findLocked(cronID)
	if cmd == nil {
		ccs.RUnlock()
		return "", fmt.Errorf("定时任务不存在: %s", cronID)
	}
	owner := strings.TrimSpace(cmd.Owner)
	execUser := cronIdentity(cmd)
	name := cmd.Name
	command := cmd.Command
	chat := ""
	if len(cmd.GroupManager) > 0 {
		chat = strings.TrimSpace(cmd.GroupManager[0])
	}
	ccs.RUnlock()

	execID := beginExecution(executionKindCron, name, command, owner)
	status, detail, errText := executionSuccess, "", ""
	defer func() {
		if r := recover(); r != nil {
			status = executionFailed
			errText = fmt.Sprintf("执行异常: %v", r)
			out = ""
			err = fmt.Errorf("定时任务执行异常: %v", r)
		}
		finishExecution(execID, status, detail, errText)
	}()
	if ctx != nil && ctx.Err() != nil {
		status = executionFailed
		errText = ctx.Err().Error()
		return "", ctx.Err()
	}
	if strings.TrimSpace(command) == "" {
		status = executionSkipped
		errText = "定时命令为空"
		return "", nil
	}
	GetMyLog().Info("定时任务 %s 执行: %s", name, command)
	_, structured, _ := parseCronFeatureCommand(command)
	if chat != "" && !structured {
		out = dispatchChatCommand(chat, command, execUser)
	} else {
		out, err = dispatchLocalCommandFor(command, execUser)
	}
	detail = out
	if err != nil {
		status = executionFailed
		errText = err.Error()
		return out, err
	}
	return out, nil
}

func recordCronTaskOutcome(cronID, taskID, status, result string, runErr error) {
	if strings.TrimSpace(cronID) == "" {
		return
	}
	execStatus := status
	if status == taskSucceeded {
		execStatus = executionSuccess
	} else if status == taskRetrying {
		execStatus = executionFailed
	}
	errText := ""
	if runErr != nil {
		errText = runErr.Error()
	} else if status != taskSucceeded {
		errText = result
	}
	recordCronRunResult(cronID, execStatus, errText)
	if status == taskSucceeded || status == taskFailed || status == taskDeadLetter || status == taskCanceled || status == taskTimeout {
		ccs.RLock()
		cmd := ccs.findLocked(cronID)
		isOnce := cmd != nil && cmd.IsOnce
		ccs.RUnlock()
		if isOnce {
			ccs.cleanOnceTasks()
		}
	}
	if status == taskRetrying {
		GetMyLog().Warn("定时任务任务 %s 执行失败，将由队列自动重试: %s", taskID, errText)
	}
}

func recordCronRunResult(cronID, status, errText string) {
	cronID = strings.TrimSpace(cronID)
	if cronID == "" {
		return
	}
	ccs.Lock()
	defer ccs.Unlock()
	var target *CronCmd
	for _, p := range ccs.Pts {
		if p != nil && p.ID == cronID {
			target = p
			break
		}
	}
	if target == nil {
		return
	}
	now := time.Now()
	target.LastRun = now.Format("2006-01-02 15:04:05")
	target.LastRunAt = now.UTC().Format(time.RFC3339)
	target.RunCount++
	if status == executionSuccess {
		target.LastSuccess = target.LastRun
		target.LastStatus = executionSuccess
		target.LastError = ""
		target.FailCount = 0
	} else if status == executionSkipped {
		target.LastStatus = executionSkipped
		target.LastError = truncateText(errText, 300)
	} else {
		target.FailCount++
		target.LastStatus = executionFailed
		target.LastError = truncateText(errText, 300)
		if target.FailCount >= 3 {
			target.Status = false
			target.LastError = "连续失败 3 次，已暂停: " + target.LastError
			if target.CronEntityId > 0 && ccs.cronSched != nil {
				ccs.cronSched.Remove(target.CronEntityId)
				target.CronEntityId = 0
			}
		}
	}
	ccs.save(target)
	if status != executionSuccess {
		GetMyLog().Warn("定时任务 %s 执行失败: %s", target.Name, errText)
	}
}

func addCronCmd(label, cronSpec, command string) {
	ccs.add(&CronCmd{
		Name:      label,
		Cron:      cronSpec,
		Command:   command,
		Status:    true,
		Type:      []string{"system"},
		OwnerRole: RoleMaster,
	})
}

func isValidCronSpec(spec string) bool {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return false
	}
	_, err := cronSpecParser.Parse(spec)
	return err == nil
}

// CronCmdsSnapshot 返回全部定时任务快照，供内部与主控视图使用。
func CronCmdsSnapshot() []*CronCmd {
	return CronCmdsSnapshotFor("", RoleMaster)
}

// CronCmdsSnapshotFor 按操作者权限返回定时任务快照：
// 主控可见全部，其他角色只能看到自己创建的任务，避免泄露命令与会话参数。
func CronCmdsSnapshotFor(actor, role string) []*CronCmd {
	ccs.RLock()
	defer ccs.RUnlock()
	now := time.Now()
	out := make([]*CronCmd, 0, len(ccs.Pts))
	for _, p := range ccs.Pts {
		if p == nil || !cronManageable(p, actor, role) {
			continue
		}
		cp := *p
		normalizeCronCmd(&cp)
		if cp.Status {
			cp.NextRunAt = nextCronRunFor(&cp, now)
		} else {
			cp.NextRunAt = ""
		}
		out = append(out, &cp)
	}
	return out
}

// nextCronRun 计算下一次触发时间；表达式无效或已无后续时返回空串。
func nextCronRun(spec string, now time.Time) string {
	return nextCronRunFor(&CronCmd{Cron: spec}, now)
}

func nextCronRunFor(cmd *CronCmd, now time.Time) string {
	if cmd == nil {
		return ""
	}
	spec := cronSpecWithTimezone(cmd.Cron, cmd.Timezone)
	sched, err := cronSpecParser.Parse(strings.TrimSpace(spec))
	if err != nil {
		return ""
	}
	next := sched.Next(now)
	if next.IsZero() {
		return ""
	}
	loc, err := cronLocation(cmd.Timezone)
	if err != nil {
		loc = next.Location()
	}
	return next.In(loc).Format("2006-01-02 15:04:05")
}

// cronIdentity 返回定时任务执行时采用的身份。
// 只有主控任务以 system 运行，其余任务必须绑定创建者本人，避免普通任务获得系统权限。
func cronIdentity(cmd *CronCmd) string {
	if cmd == nil {
		return "system"
	}
	owner := strings.TrimSpace(cmd.Owner)
	switch cmd.OwnerRole {
	case RoleMaster:
		return "system"
	case RoleOps, RoleReadonly:
		if owner != "" && owner != "system" {
			return owner
		}
		return "system"
	}
	if owner == "" || owner == "system" {
		return "system"
	}
	return owner
}

// cronManageable 判断操作者能否管理某条定时任务：主控可管理全部，其他人仅限自己创建的。
func cronManageable(cmd *CronCmd, actor, role string) bool {
	if cmd == nil {
		return false
	}
	actor = strings.TrimSpace(actor)
	if role == RoleMaster {
		return true
	}
	return actor != "" && cmd.Owner == actor
}

// cronTaskAllows 判断用户是否有权触发名为 label 的定时任务。
func cronTaskAllows(label, userID string) bool {
	label = strings.TrimSpace(label)
	if label == "" {
		return false
	}
	if privilegedUser(userID) {
		return true
	}
	ccs.RLock()
	defer ccs.RUnlock()
	for _, p := range ccs.Pts {
		if p != nil && p.Name == label && cronIdentity(p) == userID {
			return true
		}
	}
	return false
}

func RunCronCmdsByIds(ids []string, actor, role string) int {
	ccs.RLock()
	selected := make([]*CronCmd, 0, len(ids))
	for _, id := range ids {
		for _, p := range ccs.Pts {
			if p == nil || p.ID != id {
				continue
			}
			if !cronManageable(p, actor, role) {
				break
			}
			selected = append(selected, p)
			break
		}
	}
	ccs.RUnlock()
	ran := 0
	for _, p := range selected {
		if startCronCmd(p) {
			ran++
		}
	}
	return ran
}

// AddCronCmdFrom 创建定时任务，归属与角色由服务端会话决定，客户端传入的 owner 一律忽略。
func AddCronCmdFrom(fields map[string]interface{}, actor, role string) *CronCmd {
	actor = strings.TrimSpace(actor)
	role = strings.TrimSpace(role)
	if actor == "" || actor == "unknown" || roleRank[role] == 0 {
		return nil
	}
	cmd := &CronCmd{
		Name:      strField(fields, "name"),
		Command:   strField(fields, "command"),
		Cron:      strField(fields, "cron"),
		Status:    true,
		Type:      []string{"web"},
		Owner:     actor,
		OwnerRole: role,
		AppID:     strings.TrimSpace(strField(fields, "app_id")),
	}
	if v, ok := fields["status"].(bool); ok {
		cmd.Status = v
	}
	if v, ok := fields["type"].([]interface{}); ok {
		cmd.Type = strSlice(v)
	}
	if v, ok := fields["group_manager"].(string); ok {
		if chat := strings.TrimSpace(v); chat != "" {
			cmd.GroupManager = []string{chat}
		}
	}
	normalizeCronCmd(cmd)
	if err := applyCronOptions(cmd, fields); err != nil {
		return nil
	}
	if !isValidCronSpec(cronSpecWithTimezone(cmd.Cron, cmd.Timezone)) {
		return nil
	}
	if err := validateCronFeatureCommand(cmd.Command); err != nil {
		return nil
	}
	id := ccs.add(cmd)
	cmd.ID = id
	GetMyLog().Info("新增定时任务 %s %s", id, cmd.Name)
	return cmd
}

// UpdateCronCmdFrom 兼容旧控制台调用：忽略错误并返回更新后的任务。
func UpdateCronCmdFrom(id string, fields map[string]interface{}, actor, role string) *CronCmd {
	cmd, _ := UpdateCronCmd(id, fields, actor, role)
	return cmd
}

// UpdateCronCmd 更新定时任务并立即重排调度；仅创建者或主控可改，归属与角色保持原值。
// 表达式或命令非法时返回错误且不修改原任务，避免出现“保存成功但不再触发”。
func UpdateCronCmd(id string, fields map[string]interface{}, actor, role string) (*CronCmd, error) {
	ccs.Lock()
	defer ccs.Unlock()
	for _, p := range ccs.Pts {
		if p == nil || p.ID != id {
			continue
		}
		if !cronManageable(p, actor, role) {
			return nil, fmt.Errorf("定时任务不存在或无权操作")
		}
		name := p.Name
		if v, ok := fields["name"].(string); ok && strings.TrimSpace(v) != "" {
			name = strings.TrimSpace(v)
		}
		command := p.Command
		if v, ok := fields["command"].(string); ok {
			command = strings.TrimSpace(v)
		}
		spec := p.Cron
		if v, ok := fields["cron"].(string); ok {
			spec = strings.TrimSpace(v)
		}
		if name == "" || command == "" {
			return nil, fmt.Errorf("缺少名称/命令")
		}
		if !isValidCronSpec(spec) {
			return nil, fmt.Errorf("Cron 表达式无效，支持 5 段或 6 段（含秒）写法")
		}
		if err := validateCronFeatureCommand(command); err != nil {
			return nil, err
		}
		next := *p
		if err := applyCronOptions(&next, fields); err != nil {
			return nil, err
		}
		if !isValidCronSpec(cronSpecWithTimezone(spec, next.Timezone)) {
			return nil, fmt.Errorf("Cron 表达式无效，支持 5 段或 6 段（含秒）写法")
		}
		next.Name = name
		next.Command = command
		next.Cron = spec
		if v, ok := fields["status"].(bool); ok {
			next.Status = v
		}
		if v, ok := fields["type"].([]interface{}); ok {
			next.Type = strSlice(v)
		}
		if v := strings.TrimSpace(strField(fields, "app_id")); v != "" {
			next.AppID = v
		}
		next.UpdateOn = time.Now().Format("2006-01-02 15:04:05")
		normalizeCronCmd(&next)
		*p = next
		ccs.rescheduleLocked(p)
		ccs.save(p)
		cp := *p
		return &cp, nil
	}
	return nil, fmt.Errorf("定时任务不存在")
}

func DeleteCronCmdsByIds(ids []string, actor, role string) int {
	ccs.Lock()
	defer ccs.Unlock()
	deleted := 0
	for _, id := range ids {
		out := ccs.Pts[:0]
		for _, p := range ccs.Pts {
			if p != nil && p.ID == id && cronManageable(p, actor, role) {
				if ccs.cronSched != nil && p.CronEntityId > 0 {
					ccs.cronSched.Remove(p.CronEntityId)
				}
				if ccs.Bucket != nil {
					ccs.Bucket.Delete(id)
				}
				deleted++
				continue
			}
			out = append(out, p)
		}
		ccs.Pts = out
	}
	if deleted > 0 {
		GetMyLog().Info("删除 %d 个定时任务", deleted)
	}
	return deleted
}

func SetCronCmdStatus(id string, on bool, actor, role string) bool {
	ccs.Lock()
	defer ccs.Unlock()
	for _, p := range ccs.Pts {
		if p == nil || p.ID != id {
			continue
		}
		if !cronManageable(p, actor, role) {
			return false
		}
		p.Status = on
		p.UpdateOn = time.Now().Format("2006-01-02 15:04:05")
		if ccs.cronSched != nil {
			if p.CronEntityId > 0 {
				ccs.cronSched.Remove(p.CronEntityId)
				p.CronEntityId = 0
			}
			if on {
				ccs.scheduleLocked(p)
			}
		}
		ccs.save(p)
		return true
	}
	return false
}

func strField(fields map[string]interface{}, key string) string {
	if v, ok := fields[key].(string); ok {
		return v
	}
	return ""
}

func strSlice(v []interface{}) []string {
	out := make([]string, 0, len(v))
	for _, item := range v {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
