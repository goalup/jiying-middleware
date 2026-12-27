// croncmds_api.go: 定时任务快照、权限、批量运行与状态对外方法。
package core

import (
	"fmt"
	"strings"
	"time"
)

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
