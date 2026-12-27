// croncmds.go: 定时任务模型、容器、初始化、增删改与调度锚点。
package core

import (
	"encoding/json"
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
