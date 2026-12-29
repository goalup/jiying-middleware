// jiying_api.go: 即应控制台 API 路由注册、通用响应与基础接口锚点。
package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

var jiyingMsgStats = struct {
	sync.Mutex
	day     string
	inbound int
	out     int
}{}

// jiyingMsgStatsKey 持久化今日收发计数；进程重启后从桶中恢复，面板不再归零。
const jiyingMsgStatsKey = "jiying_msg_stats"

// loadJiyingMsgStatsLocked 在持有 jiyingMsgStats 锁时按需恢复计数，只读一次盘。
func loadJiyingMsgStatsLocked() {
	if jiyingMsgStats.day != "" || BucketApp == nil {
		return
	}
	raw := BucketApp.GetString(jiyingMsgStatsKey)
	if raw == "" {
		return
	}
	var saved struct {
		Day     string `json:"day"`
		Inbound int    `json:"inbound"`
		Out     int    `json:"out"`
	}
	if json.Unmarshal([]byte(raw), &saved) == nil {
		jiyingMsgStats.day = saved.Day
		jiyingMsgStats.inbound = saved.Inbound
		jiyingMsgStats.out = saved.Out
	}
}

// saveJiyingMsgStatsLocked 把当天计数写入桶；调用方需持有锁，避免并发覆盖。
func saveJiyingMsgStatsLocked() {
	if BucketApp == nil || jiyingMsgStats.day == "" {
		return
	}
	raw, err := json.Marshal(map[string]any{
		"day":     jiyingMsgStats.day,
		"inbound": jiyingMsgStats.inbound,
		"out":     jiyingMsgStats.out,
	})
	if err != nil {
		return
	}
	BucketApp.Set(jiyingMsgStatsKey, string(raw))
}

// msgStatsFlushDelay 是消息计数批量落盘间隔；高频收发时避免每条消息都写一次桶。
const msgStatsFlushDelay = 2 * time.Second

var msgStatsFlush = struct {
	sync.Mutex
	timer *time.Timer
}{}

var msgStatsDirty atomic.Bool

// msgStatsFlushWG 跟踪在途定时器回调，测试替换 BucketApp 前可等待其结束。
var msgStatsFlushWG sync.WaitGroup

func scheduleMsgStatsFlush() {
	msgStatsDirty.Store(true)
	msgStatsFlush.Lock()
	defer msgStatsFlush.Unlock()
	if msgStatsFlush.timer == nil {
		msgStatsFlushWG.Add(1)
		msgStatsFlush.timer = time.AfterFunc(msgStatsFlushDelay, func() {
			defer msgStatsFlushWG.Done()
			flushMsgStats()
		})
	}
}

// flushMsgStats 把脏计数写入桶；写盘失败不阻塞消息处理，下次计数会再次触发。
func flushMsgStats() {
	msgStatsFlush.Lock()
	stopped := false
	if msgStatsFlush.timer != nil {
		stopped = msgStatsFlush.timer.Stop()
		msgStatsFlush.timer = nil
	}
	msgStatsFlush.Unlock()
	if stopped {
		msgStatsFlushWG.Done()
	}
	if !msgStatsDirty.Swap(false) {
		return
	}
	jiyingMsgStats.Lock()
	loadJiyingMsgStatsLocked()
	if jiyingMsgStats.day != "" {
		saveJiyingMsgStatsLocked()
	}
	jiyingMsgStats.Unlock()
	if msgStatsDirty.Load() {
		scheduleMsgStatsFlush()
	}
}

func countJiyingMsg(inbound bool) {
	jiyingMsgStats.Lock()
	loadJiyingMsgStatsLocked()
	day := time.Now().Format("2006-01-02")
	if jiyingMsgStats.day != day {
		jiyingMsgStats.day = day
		jiyingMsgStats.inbound = 0
		jiyingMsgStats.out = 0
	}
	if inbound {
		jiyingMsgStats.inbound++
	} else {
		jiyingMsgStats.out++
	}
	jiyingMsgStats.Unlock()
	scheduleMsgStatsFlush()
}

func jiyingCountInbound()  { countJiyingMsg(true) }
func jiyingCountOutbound() { countJiyingMsg(false) }

// FlushMsgStats 在进程退出前把内存中的消息计数补写到桶。
func FlushMsgStats() { flushMsgStats() }

// stopMsgStatsFlush 取消待触发的定时器并等待在途回调结束，供测试替换 BucketApp 前调用。
func stopMsgStatsFlush() {
	msgStatsDirty.Store(false)
	msgStatsFlush.Lock()
	if msgStatsFlush.timer != nil {
		if msgStatsFlush.timer.Stop() {
			msgStatsFlushWG.Done()
		}
		msgStatsFlush.timer = nil
	}
	msgStatsFlush.Unlock()
	msgStatsFlushWG.Wait()
}

func jiyingMsgCounts() (int, int) {
	jiyingMsgStats.Lock()
	defer jiyingMsgStats.Unlock()
	loadJiyingMsgStatsLocked()
	if jiyingMsgStats.day != time.Now().Format("2006-01-02") {
		return 0, 0
	}
	return jiyingMsgStats.inbound, jiyingMsgStats.out
}

// traceIDContextKey 在请求上下文中缓存追踪 ID，供响应体与访问日志共用同一值。
const traceIDContextKey = "jiying_trace_id"

// jiyingRateLimitedTotal 累计应用通道被服务端限流（rate_limited）的调用次数。
var jiyingRateLimitedTotal atomic.Int64

func jiyingCountRateLimited() { jiyingRateLimitedTotal.Add(1) }

// JiyingRateLimitedTotal 返回累计被限流次数，供指标与排障读取。
func JiyingRateLimitedTotal() int64 { return jiyingRateLimitedTotal.Load() }

// jiyingCallStat 按 RPC 方法聚合调用结果，用于 /metrics 输出与运行观测。
type jiyingCallStat struct {
	OK          int64
	Failed      int64
	TotalMicros int64
	LastCode    string
	LastAt      time.Time
	Codes       map[string]int64
}

var jiyingCallStats = struct {
	sync.Mutex
	m map[string]*jiyingCallStat
}{m: map[string]*jiyingCallStat{}}

// JiyingCallSnapshot 是某个 RPC 方法的只读统计快照。
type JiyingCallSnapshot struct {
	Method   string
	OK       int64
	Failed   int64
	AvgMs    float64
	LastCode string
	LastAt   time.Time
	Codes    map[string]int64
}

// jiyingCallErrorCode 把调用错误归一成稳定标签，避免指标因错误文本变化而发散。
func jiyingCallErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var ce *jiyingCallError
	if errors.As(err, &ce) && ce.Code != "" {
		return ce.Code
	}
	if errors.Is(err, errJiyingNotConnected) {
		return "not_connected"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	return "transport_error"
}

// jiyingObserveCall 记录一次 RPC 调用的耗时与结果。
func jiyingObserveCall(method string, d time.Duration, err error) {
	if method == "" {
		return
	}
	jiyingCallStats.Lock()
	defer jiyingCallStats.Unlock()
	st := jiyingCallStats.m[method]
	if st == nil {
		st = &jiyingCallStat{Codes: map[string]int64{}}
		jiyingCallStats.m[method] = st
	}
	st.TotalMicros += d.Microseconds()
	st.LastAt = time.Now()
	if err == nil {
		st.OK++
		return
	}
	code := jiyingCallErrorCode(err)
	st.Failed++
	st.LastCode = code
	st.Codes[code]++
}

// JiyingCallStats 返回按方法名排序的调用统计快照。
func JiyingCallStats() []JiyingCallSnapshot {
	jiyingCallStats.Lock()
	defer jiyingCallStats.Unlock()
	out := make([]JiyingCallSnapshot, 0, len(jiyingCallStats.m))
	for method, st := range jiyingCallStats.m {
		total := st.OK + st.Failed
		avg := float64(0)
		if total > 0 {
			avg = float64(st.TotalMicros) / float64(total) / 1000
		}
		codes := make(map[string]int64, len(st.Codes))
		for code, n := range st.Codes {
			codes[code] = n
		}
		out = append(out, JiyingCallSnapshot{
			Method: method, OK: st.OK, Failed: st.Failed,
			AvgMs: avg, LastCode: st.LastCode, LastAt: st.LastAt,
			Codes: codes,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Method < out[j].Method })
	return out
}

func jiyingJSON(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{
		"ok":       true,
		"code":     200,
		"message":  "",
		"trace_id": requestTraceID(c),
		"data":     data,
	})
}

func jiyingErr(c *gin.Context, msg string) {
	c.JSON(http.StatusOK, gin.H{
		"ok":         false,
		"code":       1,
		"error_code": "REQUEST_FAILED",
		"msg":        msg,
		"message":    msg,
		"trace_id":   requestTraceID(c),
	})
}

func requestTraceID(c *gin.Context) string {
	if v, ok := c.Get(traceIDContextKey); ok {
		if s, _ := v.(string); s != "" {
			return s
		}
	}
	id := strings.TrimSpace(c.GetHeader("X-Trace-ID"))
	if !validTraceID(id) {
		id = newTraceID()
	}
	c.Set(traceIDContextKey, id)
	return id
}

// validTraceID 限制调用方传入的追踪 ID 只含安全字符：该值会回写响应头并进入访问日志，
// 放任控制字符会污染日志行。非法时由服务端重新生成。
func validTraceID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// requireLogin 校验控制台会话或 API Key；未认证直接以 401 中止，前端据此跳转登录页。
func requireLogin(c *gin.Context) {
	if authenticateAPIKey(c) {
		if c.IsAborted() {
			return
		}
		c.Next()
		return
	}
	if !CheckCookie(c) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": 401, "message": "请先登录"})
		return
	}
	c.Next()
}

func registerJiyingAPI() {
	g := Server.Group("/jiying/api", requireLogin)
	g.GET("/overview", jiyingAPIOverview)
	g.GET("/features", jiyingAPIFeatures)
	g.POST("/feature/toggle", requireRole(RoleOps), jiyingAPIFeatureToggle)
	g.POST("/feature/install", requireRole(RoleMaster), requireConsoleSession, jiyingAPIFeatureInstall)
	g.POST("/feature/update", requireRole(RoleMaster), requireConsoleSession, jiyingAPIFeatureUpdate)
	g.POST("/feature/delete", requireRole(RoleMaster), requireConsoleSession, jiyingAPIFeatureDelete)
	g.POST("/feature/run", requireRole(RoleOps), jiyingAPIFeatureRun)
	g.GET("/scripts", jiyingAPIScripts)
	g.POST("/script/get", requireRole(RoleOps), jiyingAPIScriptGet)
	g.POST("/script/install", requireRole(RoleMaster), requireConsoleSession, jiyingAPIScriptInstall)
	g.POST("/script/delete", requireRole(RoleMaster), requireConsoleSession, jiyingAPIScriptDelete)
	g.POST("/script/run", requireRole(RoleOps), jiyingAPIScriptRun)
	g.POST("/script/config", requireRole(RoleOps), jiyingAPIScriptConfigGet)
	g.POST("/script/config/save", requireRole(RoleOps), jiyingAPIScriptConfigSave)
	g.GET("/crons", jiyingAPICrons)
	g.POST("/cron/add", requireRole(RoleOps), jiyingAPICronAdd)
	g.POST("/cron/update", requireRole(RoleOps), jiyingAPICronUpdate)
	g.POST("/cron/toggle", requireRole(RoleOps), jiyingAPICronToggle)
	g.POST("/cron/delete", requireRole(RoleOps), jiyingAPICronDelete)
	g.POST("/cron/run", requireRole(RoleOps), jiyingAPICronRun)
	g.GET("/executions", jiyingAPIExecutions)
	g.GET("/tasks", jiyingAPITasks)
	g.POST("/tasks/cancel", requireRole(RoleOps), jiyingAPITaskCancel)
	g.POST("/task/retry", requireRole(RoleOps), jiyingAPITaskRetry)
	g.POST("/task/delete", requireRole(RoleOps), jiyingAPITaskDelete)
	g.GET("/conversations", jiyingAPIConversations)
	g.GET("/messages", jiyingAPIMessages)
	g.POST("/send", requireRole(RoleOps), jiyingAPISend)
	g.POST("/send/unified", requireRole(RoleOps), jiyingAPISendUnified)
	g.GET("/conversation/capabilities", jiyingAPIConversationCapabilities)
	g.GET("/conversation/profile", jiyingAPIConversationProfile)
	g.POST("/send/image", requireRole(RoleOps), jiyingAPISendImage)
	g.POST("/send/file", requireRole(RoleOps), jiyingAPISendFile)
	g.POST("/upload", requireRole(RoleOps), jiyingAPIUpload)
	g.POST("/send/card", requireRole(RoleOps), jiyingAPISendCard)
	g.POST("/send/markdown", requireRole(RoleOps), jiyingAPISendMarkdown)
	g.POST("/send/link", requireRole(RoleOps), jiyingAPISendLink)
	g.POST("/send/chart", requireRole(RoleOps), jiyingAPISendChart)
	g.GET("/logs", requireRole(RoleOps), jiyingAPILogs)
	registerJiyingWorkspaceAPI(g)
	Server.GET("/jiying", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/")
	})
}

// overviewConvTTL 是总览会话数的缓存时长；会话数变化不频繁，避免每次刷新都打远端接口。
const overviewConvTTL = 30 * time.Second

// overviewConvErrTTL 是失败后的短暂负缓存，避免远端故障时每次刷新都打满超时。
const overviewConvErrTTL = 8 * time.Second

var overviewConvCache = struct {
	sync.Mutex
	key    string
	count  int
	at     time.Time
	errKey string
	errAt  time.Time
}{}

// overviewConversationCount 返回当前账号的会话数：30 秒内复用缓存，
// 远端失败时回退到该账号的上次结果，切号后按账号隔离。
func overviewConversationCount(parent context.Context) int {
	cfg := CurrentAccountConfig()
	key := cfg.BaseURL + "|" + cfg.Email
	now := time.Now()
	overviewConvCache.Lock()
	if overviewConvCache.key == key && now.Sub(overviewConvCache.at) < overviewConvTTL {
		n := overviewConvCache.count
		overviewConvCache.Unlock()
		return n
	}
	stale := overviewConvCache.count
	staleKey := overviewConvCache.key
	errKey := overviewConvCache.errKey
	errAt := overviewConvCache.errAt
	overviewConvCache.Unlock()
	if errKey == key && now.Sub(errAt) < overviewConvErrTTL {
		if staleKey == key {
			return stale
		}
		return 0
	}

	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	raw, err := UserCall(ctx, http.MethodGet, "/api/client/conversations", nil)
	if err != nil {
		overviewConvCache.Lock()
		overviewConvCache.errKey = key
		overviewConvCache.errAt = now
		overviewConvCache.Unlock()
		if staleKey == key {
			return stale
		}
		return 0
	}
	var parsed struct {
		Data struct {
			Conversations []json.RawMessage `json:"conversations"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		overviewConvCache.Lock()
		overviewConvCache.errKey = key
		overviewConvCache.errAt = now
		overviewConvCache.Unlock()
		if staleKey == key {
			return stale
		}
		return 0
	}
	n := len(parsed.Data.Conversations)
	overviewConvCache.Lock()
	overviewConvCache.key = key
	overviewConvCache.count = n
	overviewConvCache.at = now
	overviewConvCache.errKey = ""
	overviewConvCache.errAt = time.Time{}
	overviewConvCache.Unlock()
	return n
}
