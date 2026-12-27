// jiying_api_automation.go: 定时、执行记录、任务与日志控制台 API。
package core

import (
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func jiyingAPICrons(c *gin.Context) {
	actor, role := ConsoleActor(c)
	jiyingJSON(c, CronCmdsSnapshotFor(actor, role))
}

func jiyingAPICronAdd(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	spec := strings.TrimSpace(c.PostForm("cron"))
	command := strings.TrimSpace(c.PostForm("command"))
	chat := strings.TrimSpace(c.PostForm("chat_id"))
	if name == "" || spec == "" || command == "" {
		jiyingErr(c, "缺少名称/表达式/命令")
		return
	}
	if !isValidCronSpec(spec) {
		RecordAudit(consoleUser(c), "cron.add", name, spec+" "+command, "失败: 表达式无效")
		jiyingErr(c, "Cron 表达式无效，支持 5 段或 6 段（含秒）写法，如 0 */30 * * * *（每 30 分钟）")
		return
	}
	if parsed, isJSON, err := parseCronFeatureCommand(command); isJSON {
		if err != nil {
			jiyingErr(c, err.Error())
			return
		}
		if parsed.Type == "feature" {
			if _, ok := GetFeature(strings.TrimSpace(parsed.Feature)); !ok {
				jiyingErr(c, "功能不存在: "+parsed.Feature)
				return
			}
			if conv := strings.TrimSpace(parsed.ConversationID); conv != "" && !validConversationID(conv) {
				jiyingErr(c, "会话 ID 不合法")
				return
			}
		}
	}
	actor, role := ConsoleActor(c)
	fields := map[string]interface{}{
		"name": name, "cron": spec, "command": command, "group_manager": chat,
	}
	if v, ok := c.GetPostForm("timezone"); ok {
		fields["timezone"] = strings.TrimSpace(v)
	}
	if v, ok := c.GetPostForm("timeout_sec"); ok {
		fields["timeout_sec"] = strings.TrimSpace(v)
	}
	if v, ok := c.GetPostForm("max_retries"); ok {
		fields["max_retries"] = strings.TrimSpace(v)
	}
	if v, ok := c.GetPostForm("overlap"); ok {
		fields["overlap"] = strings.TrimSpace(v)
	}
	if v, ok := c.GetPostForm("catch_up"); ok {
		fields["catch_up"] = parseCronBool(v)
	}
	cmd := AddCronCmdFrom(fields, actor, role)
	if cmd == nil {
		RecordAudit(consoleUser(c), "cron.add", name, spec+" "+command, "失败: 选项无效")
		jiyingErr(c, "定时任务选项无效：请检查时区、timeout_sec(1-3600)、max_retries(0-5)、overlap(skip/allow)")
		return
	}
	id := cmd.ID
	RecordAudit(consoleUser(c), "cron.add", name, spec+" "+command, "成功")
	jiyingJSON(c, gin.H{"id": id, "next_run_at": nextCronRunFor(cmd, time.Now())})
}

func jiyingAPICronUpdate(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	if id == "" {
		jiyingErr(c, "缺少定时任务 ID")
		return
	}
	actor, role := ConsoleActor(c)
	if actor == "" {
		actor = "unknown"
	}
	ccs.RLock()
	cur := findCronByIDLocked(id)
	allowed := cur != nil && cronManageable(cur, actor, role)
	var current CronCmd
	if allowed {
		current = *cur
	}
	ccs.RUnlock()
	if !allowed {
		RecordAudit(actor, "cron.update", id, "", "拒绝: 定时任务不存在或无权操作")
		jiyingErr(c, "定时任务不存在或无权操作")
		return
	}

	name := strings.TrimSpace(c.PostForm("name"))
	spec := strings.TrimSpace(c.PostForm("cron"))
	command := strings.TrimSpace(c.PostForm("command"))
	chat, chatSet := c.GetPostForm("chat_id")
	chat = strings.TrimSpace(chat)
	if name == "" {
		name = current.Name
	}
	if spec == "" {
		spec = current.Cron
	}
	if command == "" {
		command = current.Command
	}
	if !isValidCronSpec(spec) {
		RecordAudit(actor, "cron.update", id, spec+" "+command, "失败: 表达式无效")
		jiyingErr(c, "Cron 表达式无效，支持 5 段或 6 段（含秒）写法，如 0 */30 * * * *（每 30 分钟）")
		return
	}
	if err := validateCronFeatureCommand(command); err != nil {
		RecordAudit(actor, "cron.update", id, spec+" "+command, "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	fields := map[string]interface{}{"name": name, "cron": spec, "command": command}
	if v, ok := c.GetPostForm("timezone"); ok {
		fields["timezone"] = strings.TrimSpace(v)
	}
	if v, ok := c.GetPostForm("timeout_sec"); ok {
		fields["timeout_sec"] = strings.TrimSpace(v)
	}
	if v, ok := c.GetPostForm("max_retries"); ok {
		fields["max_retries"] = strings.TrimSpace(v)
	}
	if v, ok := c.GetPostForm("overlap"); ok {
		fields["overlap"] = strings.TrimSpace(v)
	}
	if v, ok := c.GetPostForm("catch_up"); ok {
		fields["catch_up"] = parseCronBool(v)
	}
	cmd, err := UpdateCronCmd(id, fields, actor, role)
	if err != nil {
		RecordAudit(actor, "cron.update", id, spec+" "+command, "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	if chatSet {
		ccs.Lock()
		if cur := findCronByIDLocked(id); cur != nil {
			if chat == "" {
				cur.GroupManager = nil
			} else {
				cur.GroupManager = []string{chat}
			}
			ccs.save(cur)
		}
		ccs.Unlock()
	}
	RecordAudit(actor, "cron.update", id, spec+" "+command, "成功")
	next := ""
	if cmd.Status {
		next = nextCronRunFor(cmd, time.Now())
	}
	jiyingJSON(c, gin.H{"id": cmd.ID, "next_run_at": next})
}

func parseCronBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// findCronByIDLocked 在已持有 ccs 锁时按 ID 查找任务。
func findCronByIDLocked(id string) *CronCmd {
	for _, p := range ccs.Pts {
		if p != nil && p.ID == id {
			return p
		}
	}
	return nil
}

func jiyingAPICronToggle(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	on := c.PostForm("enabled") == "true" || c.PostForm("enabled") == "1"
	actor, role := ConsoleActor(c)
	if !SetCronCmdStatus(id, on, actor, role) {
		RecordAudit(consoleUser(c), "cron.toggle", id, fmt.Sprintf("enabled=%v", on), "失败: 定时不存在")
		jiyingErr(c, "定时不存在")
		return
	}
	RecordAudit(consoleUser(c), "cron.toggle", id, fmt.Sprintf("enabled=%v", on), "成功")
	jiyingJSON(c, "ok")
}

func jiyingAPICronRun(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	actor, role := ConsoleActor(c)
	if RunCronCmdsByIds([]string{id}, actor, role) == 0 {
		jiyingErr(c, "定时不存在")
		return
	}
	RecordAudit(consoleUser(c), "cron.run", id, "", "成功")
	jiyingJSON(c, "ok")
}

func jiyingAPIExecutions(c *gin.Context) {
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if _, err := fmt.Sscanf(raw, "%d", &limit); err != nil || limit <= 0 {
			limit = 100
		}
	}
	jiyingJSON(c, listExecutions(ExecutionFilter{
		Kind:   strings.TrimSpace(c.Query("kind")),
		Name:   strings.TrimSpace(c.Query("name")),
		Status: strings.TrimSpace(c.Query("status")),
		Limit:  limit,
	}))
}

func jiyingAPICronDelete(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	actor, role := ConsoleActor(c)
	if DeleteCronCmdsByIds([]string{id}, actor, role) == 0 {
		RecordAudit(consoleUser(c), "cron.delete", id, "", "失败: 定时不存在")
		jiyingErr(c, "定时不存在")
		return
	}
	RecordAudit(consoleUser(c), "cron.delete", id, "", "成功")
	jiyingJSON(c, "ok")
}

func jiyingAPITasks(c *gin.Context) {
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if _, err := fmt.Sscanf(raw, "%d", &limit); err != nil || limit <= 0 {
			limit = 100
		}
	}
	actor := consoleUser(c)
	master := requestRole(c) == RoleMaster
	// silent=1 返回 Agent 工具调用等静默任务的最近记录，便于排查未展示的调用。
	// 静默任务可能包含工具入参与结果，只对运维及以上开放，非主控仅能看到自己的记录。
	if v := strings.TrimSpace(c.Query("silent")); v == "1" || strings.EqualFold(v, "true") {
		if !requestHasRole(c, RoleOps) {
			jiyingErr(c, "权限不足")
			return
		}
		jiyingJSON(c, RecentSilentTasks(actor, master, limit))
		return
	}
	jiyingJSON(c, listTaskItems(TaskFilter{
		Status:  strings.TrimSpace(c.Query("status")),
		Feature: strings.TrimSpace(c.Query("feature")),
		UserID:  strings.TrimSpace(c.Query("user_id")),
		Viewer:  actor,
		All:     master,
		Limit:   limit,
	}))
}

func jiyingAPITaskRetry(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	actor := consoleUser(c)
	all := requestRole(c) == RoleMaster
	t := TaskForActor(id, actor, all)
	if t == nil {
		RecordAudit(actor, "task.retry", id, "", "拒绝: 任务不存在或无权操作")
		jiyingErr(c, "任务不存在或无权操作")
		return
	}
	if err := RetryTaskAs(id, actor, all); err != nil {
		RecordAudit(actor, "task.retry", id, taskAuditDetail(t), "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(actor, "task.retry", id, taskAuditDetail(t), "成功")
	jiyingJSON(c, "ok")
}

func jiyingAPITaskCancel(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	actor := consoleUser(c)
	all := requestRole(c) == RoleMaster
	t := TaskForActor(id, actor, all)
	if t == nil {
		RecordAudit(actor, "task.cancel", id, "", "拒绝: 任务不存在或无权操作")
		jiyingErr(c, "任务不存在或无权操作")
		return
	}
	if err := CancelTaskAs(id, actor, all); err != nil {
		RecordAudit(actor, "task.cancel", id, taskAuditDetail(t), "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(actor, "task.cancel", id, taskAuditDetail(t), "成功")
	jiyingJSON(c, "ok")
}

func jiyingAPITaskDelete(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	actor := consoleUser(c)
	all := requestRole(c) == RoleMaster
	t := TaskForActor(id, actor, all)
	if t == nil {
		RecordAudit(actor, "task.delete", id, "", "拒绝: 任务不存在或无权操作")
		jiyingErr(c, "任务不存在或无权操作")
		return
	}
	if !DeleteTaskAs(id, actor, all) {
		RecordAudit(actor, "task.delete", id, taskAuditDetail(t), "失败: 任务不存在")
		jiyingErr(c, "任务不存在")
		return
	}
	RecordAudit(actor, "task.delete", id, taskAuditDetail(t), "成功")
	jiyingJSON(c, "ok")
}

// taskAuditDetail 生成任务审计摘要，避免把结果正文写入审计。
func taskAuditDetail(t *Task) string {
	if t == nil {
		return ""
	}
	return fmt.Sprintf("feature=%s user=%s status=%s", t.Feature, t.UserID, t.Status)
}
