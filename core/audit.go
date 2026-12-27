// audit.go: 审计记录、内存缓冲、持久化与 CSV/JSON 导出 API。
package core

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// AuditEntry 记录主控敏感操作，便于事后追溯。
type AuditEntry struct {
	Time     string `json:"time"`
	Actor    string `json:"actor"`
	AppID    string `json:"app_id,omitempty"`
	Identity string `json:"identity,omitempty"`
	Channel  string `json:"channel,omitempty"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	Detail   string `json:"detail"`
	Result   string `json:"result"`
}

const auditKeep = 500

// auditFlushDelay 合并短时间内的多条审计写入，避免高频操作反复序列化 500 条记录。
const auditFlushDelay = time.Second

var auditMu sync.Mutex

var auditCache = struct {
	key    string
	loaded bool
	list   []AuditEntry
	dirty  bool
	timer  *time.Timer
}{}

// loadAuditLocked 按当前存储桶加载审计到内存；桶切换时自动重载，测试之间不串数据。
func loadAuditLocked() []AuditEntry {
	if BucketApp == nil {
		auditCache.key = ""
		auditCache.loaded = true
		auditCache.list = nil
		return nil
	}
	key := BucketApp.String()
	if auditCache.loaded && auditCache.key == key {
		return auditCache.list
	}
	auditCache.key = key
	auditCache.loaded = true
	auditCache.list = nil
	raw := BucketApp.GetString("jiying_audit")
	if raw == "" {
		return nil
	}
	var list []AuditEntry
	if json.Unmarshal([]byte(raw), &list) == nil {
		auditCache.list = list
	}
	return auditCache.list
}

// flushAudit 把内存中的审计列表写入桶；失败只记警告，下次写入会再次触发。
func flushAudit() { flushAuditTo(BucketApp) }

// flushAuditTo 将待写审计写入指定桶。定时器在调度时就固定目标桶，
// 避免回调触发时再次读取全局 BucketApp（测试替换桶时会构成数据竞争）。
func flushAuditTo(bucket Bucket) {
	auditMu.Lock()
	defer auditMu.Unlock()
	auditCache.timer = nil
	if !auditCache.dirty || bucket == nil {
		return
	}
	// 存储桶已切换（测试或热切换）时丢弃旧桶的待写数据，避免写到新桶。
	if !auditCache.loaded || auditCache.key != bucket.String() {
		auditCache.dirty = false
		return
	}
	raw, err := json.Marshal(auditCache.list)
	if err != nil {
		GetMyLog().Warn("审计日志序列化失败: %v", err)
		return
	}
	if bucket.Set("jiying_audit", string(raw)) {
		auditCache.dirty = false
	}
}

// FlushAudit 在进程退出前补写尚未落盘的审计记录。
func FlushAudit() { flushAudit() }

// auditURL 只保留协议、主机与路径，剥离 userinfo、查询串与片段，
// 避免把 URL 中可能携带的 token、密钥写入审计留痕。
func auditURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// auditArgsSummary 只记录参数长度，不写入 prompt/args 正文。
func auditArgsSummary(raw string) string {
	return fmt.Sprintf("%d 字符", len([]rune(strings.TrimSpace(raw))))
}

// RecordAudit 落审计日志；失败只记警告，不影响主流程。
func RecordAudit(actor, action, target, detail, result string) {
	RecordAuditApp("", actor, action, target, detail, result)
}

// RecordAuditApp 在审计记录中附带应用归属，便于按应用过滤与追溯越权尝试。
func RecordAuditApp(appID, actor, action, target, detail, result string) {
	recordAuditFields(appID, "", "", actor, action, target, detail, result)
}

// RecordAuditIdentity 记录消息发送使用的身份与通道，便于追溯跨身份路由与拒绝。
// 只记录 identity/channel/appID，不写入消息正文、token 或密钥。
func RecordAuditIdentity(appID, identity, channel, actor, action, target, detail, result string) {
	recordAuditFields(appID, identity, channel, actor, action, target, detail, result)
}

func recordAuditFields(appID, identity, channel, actor, action, target, detail, result string) {
	entry := AuditEntry{
		Time:     time.Now().Format(time.RFC3339),
		Actor:    sanitizeLogText(redactSecretText(strings.TrimSpace(actor))),
		AppID:    sanitizeLogText(redactSecretText(strings.TrimSpace(appID))),
		Identity: sanitizeLogText(redactSecretText(strings.TrimSpace(identity))),
		Channel:  sanitizeLogText(redactSecretText(strings.TrimSpace(channel))),
		Action:   sanitizeLogText(redactSecretText(strings.TrimSpace(action))),
		Target:   sanitizeLogText(redactSecretText(strings.TrimSpace(target))),
		Detail:   sanitizeLogText(redactSecretText(truncateRunes(strings.TrimSpace(detail), 200))),
		Result:   sanitizeLogText(redactSecretText(strings.TrimSpace(result))),
	}
	if entry.Actor == "" {
		entry.Actor = "unknown"
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	list := append(loadAuditLocked(), entry)
	if len(list) > auditKeep {
		list = list[len(list)-auditKeep:]
	}
	auditCache.list = list
	auditCache.dirty = true
	if auditCache.timer == nil {
		bucket := BucketApp
		auditCache.timer = time.AfterFunc(auditFlushDelay, func() { flushAuditTo(bucket) })
	}
}

// RouteAudit 按会话权威归属记录消息审计：只写入 identity、channel 与 appID。
func RouteAudit(c *gin.Context, action, conversationID, identity, result string) {
	route := ResolveConversationRoute(conversationID)
	channel := route.Channel
	if identity == "user" {
		channel = conversationChannelAccount
	}
	RecordAuditIdentity(route.AppID, identity, channel, consoleUser(c), action, conversationID, "", result)
}

// ListAudit 按时间顺序返回最近 limit 条审计记录。
func ListAudit(limit int) []AuditEntry {
	auditMu.Lock()
	defer auditMu.Unlock()
	list := append([]AuditEntry(nil), loadAuditLocked()...)
	if limit > 0 && len(list) > limit {
		list = list[len(list)-limit:]
	}
	return list
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// consoleUser 优先读取 API Key 身份，其次从控制台会话读取操作者。
func consoleUser(c *gin.Context) string {
	if v, ok := c.Get(ctxAPIKeyUser); ok {
		if user, ok := v.(string); ok && user != "" {
			return user
		}
	}
	if SessionStore == nil {
		return "unknown"
	}
	s, err := SessionStore.Get(c.Request, "jiying_session")
	if err != nil {
		return "unknown"
	}
	if id, ok := s.Values["user"].(string); ok && id != "" {
		return id
	}
	return "unknown"
}

// ConsoleActor 返回当前操作者及其有效角色：API Key 请求以 Key 作用域为准，
// 会话请求以用户角色为准。定时任务归属与权限判定统一使用该结果。
func ConsoleActor(c *gin.Context) (string, string) {
	actor := consoleUser(c)
	role := UserRole(actor)
	if v, ok := c.Get(ctxAPIKeyScope); ok {
		if scope, _ := v.(string); roleRank[scope] > 0 {
			role = scope
		}
	}
	return actor, role
}

func registerAuditAPI() {
	g := Server.Group("/jiying/api", requireLogin, requireRole(RoleOps))
	g.GET("/audit", func(c *gin.Context) {
		limit := 100
		if v, err := strconv.Atoi(c.Query("limit")); err == nil && v > 0 && v <= auditKeep {
			limit = v
		}
		jiyingJSON(c, ListAudit(limit))
	})
	g.GET("/audit/export", requireRole(RoleMaster), requireConsoleSession, auditExport)
}

type auditExportFilters struct {
	Format string `json:"format"`
	Since  string `json:"since,omitempty"`
	Until  string `json:"until,omitempty"`
	Actor  string `json:"actor,omitempty"`
	Action string `json:"action,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type auditExportJSON struct {
	ExportedAt string             `json:"exported_at"`
	Count      int                `json:"count"`
	Filters    auditExportFilters `json:"filters"`
	Entries    []AuditEntry       `json:"entries"`
}

func auditExport(c *gin.Context) {
	format := strings.ToLower(strings.TrimSpace(c.Query("format")))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" {
		jiyingErr(c, "format 仅支持 csv 或 json")
		return
	}
	since, err := parseAuditExportTime(c.Query("since"), false)
	if err != nil {
		jiyingErr(c, "since 时间格式无效")
		return
	}
	until, err := parseAuditExportTime(c.Query("until"), true)
	if err != nil {
		jiyingErr(c, "until 时间格式无效")
		return
	}
	if !since.IsZero() && !until.IsZero() && !since.Before(until) {
		jiyingErr(c, "since 必须早于 until")
		return
	}
	limit := 0
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		n, parseErr := strconv.Atoi(raw)
		if parseErr != nil || n < 1 || n > auditKeep {
			jiyingErr(c, fmt.Sprintf("limit 需在 1-%d 之间", auditKeep))
			return
		}
		limit = n
	}
	actor := strings.TrimSpace(c.Query("actor"))
	action := strings.TrimSpace(c.Query("action"))
	matching := make([]AuditEntry, 0, auditKeep)
	for _, entry := range ListAudit(auditKeep) {
		if !since.IsZero() || !until.IsZero() {
			ts, parseErr := parseAuditEntryTime(entry.Time)
			if parseErr != nil || (!since.IsZero() && ts.Before(since)) || (!until.IsZero() && !ts.Before(until)) {
				continue
			}
		}
		if actor != "" && !strings.Contains(strings.ToLower(entry.Actor), strings.ToLower(actor)) {
			continue
		}
		if action != "" && !strings.HasPrefix(strings.ToLower(entry.Action), strings.ToLower(action)) {
			continue
		}
		matching = append(matching, sanitizeAuditExportEntry(entry))
	}
	if limit > 0 && len(matching) > limit {
		matching = matching[len(matching)-limit:]
	}
	now := time.Now()
	filters := auditExportFilters{Format: format, Since: strings.TrimSpace(c.Query("since")), Until: strings.TrimSpace(c.Query("until")), Actor: actor, Action: action, Limit: limit}
	var body []byte
	if format == "json" {
		body, err = json.Marshal(auditExportJSON{ExportedAt: now.Format(time.RFC3339), Count: len(matching), Filters: filters, Entries: matching})
	} else {
		body, err = auditExportCSV(matching)
	}
	if err != nil {
		jiyingErr(c, "生成导出内容失败")
		return
	}
	filename := "jiying-audit-" + now.Format("20060102-150405") + "." + format
	filterSummary := "format=" + format + " count=" + strconv.Itoa(len(matching))
	if filters.Since != "" {
		filterSummary += " since=" + filters.Since
	}
	if filters.Until != "" {
		filterSummary += " until=" + filters.Until
	}
	if actor != "" {
		filterSummary += " actor=" + actor
	}
	if action != "" {
		filterSummary += " action=" + action
	}
	if limit > 0 {
		filterSummary += " limit=" + strconv.Itoa(limit)
	}
	RecordAudit(consoleUser(c), "audit.export", filename, truncateRunes(filterSummary, 200), "成功")
	contentType := "text/csv; charset=utf-8"
	if format == "json" {
		contentType = "application/json; charset=utf-8"
	}
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, contentType, body)
}

func parseAuditExportTime(raw string, endOfDay bool) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts, nil
	}
	day, err := time.ParseInLocation("2006-01-02", raw, time.Local)
	if err != nil {
		return time.Time{}, err
	}
	if endOfDay {
		return day.AddDate(0, 0, 1), nil
	}
	return day, nil
}

func parseAuditEntryTime(raw string) (time.Time, error) {
	if ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw)); err == nil {
		return ts, nil
	}
	return time.Parse(time.RFC3339, strings.TrimSpace(raw))
}

func sanitizeAuditExportEntry(entry AuditEntry) AuditEntry {
	clean := func(v string) string { return sanitizeLogText(redactSecretText(v)) }
	entry.Time = clean(entry.Time)
	entry.Actor = clean(entry.Actor)
	entry.AppID = clean(entry.AppID)
	entry.Identity = clean(entry.Identity)
	entry.Channel = clean(entry.Channel)
	entry.Action = clean(entry.Action)
	entry.Target = clean(entry.Target)
	entry.Detail = clean(entry.Detail)
	entry.Result = clean(entry.Result)
	return entry
}

func auditExportCSV(entries []AuditEntry) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	if err := w.Write([]string{"time", "actor", "app_id", "identity", "channel", "action", "target", "detail", "result"}); err != nil {
		return nil, err
	}
	for _, entry := range entries {
		row := []string{entry.Time, entry.Actor, entry.AppID, entry.Identity, entry.Channel, entry.Action, entry.Target, entry.Detail, entry.Result}
		for i, value := range row {
			if value != "" && strings.ContainsRune("=+-@\t\r", rune(value[0])) {
				row[i] = "'" + value
			}
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// AuditLogSummary 供功能与命令回显，避免调用方自己拼格式。
func AuditLogSummary(limit int) string {
	list := ListAudit(limit)
	if len(list) == 0 {
		return "没有审计记录"
	}
	var b strings.Builder
	for _, e := range list {
		fmt.Fprintf(&b, "%s %s %s %s %s\n", e.Time, e.Actor, e.Action, e.Target, e.Result)
	}
	return strings.TrimSpace(b.String())
}
