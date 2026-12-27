// croncmds_runtime.go: 定时任务执行、补跑、上报与结果记录。
package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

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
