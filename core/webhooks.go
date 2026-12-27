// webhooks.go: Webhook 源配置、签名校验、管理 API 与入站处理。
package core

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	webhookBucketKey          = "jiying_webhooks"
	webhookDefaultBodyBytes   = 65536
	webhookMaxBodyBytesLimit  = 1 << 20
	webhookDefaultRatePerMin  = 60
	webhookMaxBodyContextArgs = 16384
	webhookNonceTTL           = 10 * time.Minute
	webhookMaxClockSkew       = 5 * time.Minute
)

// webhookSource 是入站 Webhook 的持久化配置。Secret 只以密文存储；
// JSON 标签不参与列表输出，管理 API 另行构造脱敏视图。
type webhookSource struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Enabled         bool     `json:"enabled"`
	Secret          string   `json:"secret,omitempty"`
	TargetFeatureID string   `json:"target_feature_id"`
	MaxBodyBytes    int      `json:"max_body_bytes"`
	RateLimitPerMin int      `json:"rate_limit_per_min"`
	IPAllowlist     []string `json:"ip_allowlist,omitempty"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
}

// webhookView 是管理 API 的安全视图，永不包含 secret。
type webhookView struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Enabled         bool     `json:"enabled"`
	TargetFeatureID string   `json:"target_feature_id"`
	MaxBodyBytes    int      `json:"max_body_bytes"`
	RateLimitPerMin int      `json:"rate_limit_per_min"`
	IPAllowlist     []string `json:"ip_allowlist,omitempty"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
}

func (w *webhookSource) view() webhookView {
	if w == nil {
		return webhookView{}
	}
	return webhookView{
		ID: w.ID, Name: w.Name, Enabled: w.Enabled,
		TargetFeatureID: w.TargetFeatureID, MaxBodyBytes: w.MaxBodyBytes,
		RateLimitPerMin: w.RateLimitPerMin, IPAllowlist: append([]string(nil), w.IPAllowlist...),
		CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
	}
}

type webhookStore struct {
	mu     sync.RWMutex
	bucket Bucket
	items  map[string]*webhookSource
	loaded bool
	nonces map[string]time.Time
	rate   map[string]*webhookRateWindow
}

type webhookRateWindow struct {
	Start time.Time
	Count int
}

var webhooks = &webhookStore{
	items:  map[string]*webhookSource{},
	nonces: map[string]time.Time{},
	rate:   map[string]*webhookRateWindow{},
}

// webhookNow 可在测试中注入，避免依赖真实时间等待窗口过期。
var webhookNow = time.Now

func (s *webhookStore) ensureLoadedLocked() {
	if s.loaded && s.bucket == BucketApp {
		return
	}
	s.bucket = BucketApp
	s.loaded = true
	s.items = map[string]*webhookSource{}
	if BucketApp == nil {
		return
	}
	raw := BucketApp.GetString(webhookBucketKey)
	if raw == "" {
		return
	}
	var list []webhookSource
	if json.Unmarshal([]byte(raw), &list) != nil {
		return
	}
	for i := range list {
		item := list[i]
		if normalizeWebhookSource(&item) == nil && item.ID != "" {
			cp := item
			s.items[item.ID] = &cp
		}
	}
}

func normalizeWebhookSource(w *webhookSource) error {
	if w == nil {
		return fmt.Errorf("webhook 配置为空")
	}
	w.ID = strings.TrimSpace(w.ID)
	w.Name = strings.TrimSpace(w.Name)
	w.TargetFeatureID = strings.TrimSpace(w.TargetFeatureID)
	if w.Name == "" {
		return fmt.Errorf("缺少 Webhook 名称")
	}
	if w.TargetFeatureID == "" {
		return fmt.Errorf("缺少目标功能")
	}
	if w.MaxBodyBytes == 0 {
		w.MaxBodyBytes = webhookDefaultBodyBytes
	}
	if w.MaxBodyBytes < 1 || w.MaxBodyBytes > webhookMaxBodyBytesLimit {
		return fmt.Errorf("max_body_bytes 需在 1-%d 之间", webhookMaxBodyBytesLimit)
	}
	if w.RateLimitPerMin == 0 {
		w.RateLimitPerMin = webhookDefaultRatePerMin
	}
	if w.RateLimitPerMin < 1 || w.RateLimitPerMin > 100000 {
		return fmt.Errorf("rate_limit_per_min 需在 1-100000 之间")
	}
	clean := make([]string, 0, len(w.IPAllowlist))
	for _, raw := range w.IPAllowlist {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if _, _, err := net.ParseCIDR(part); err != nil {
				if net.ParseIP(part) == nil {
					return fmt.Errorf("IP 白名单项无效: %s", part)
				}
			}
			clean = append(clean, part)
		}
	}
	sort.Strings(clean)
	w.IPAllowlist = clean
	return nil
}

func (s *webhookStore) saveLocked() error {
	if BucketApp == nil {
		return fmt.Errorf("存储未初始化")
	}
	list := make([]webhookSource, 0, len(s.items))
	for _, item := range s.items {
		if item != nil {
			list = append(list, *item)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt < list[j].CreatedAt })
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if !BucketApp.Set(webhookBucketKey, string(raw)) {
		return fmt.Errorf("Webhook 配置保存失败")
	}
	return nil
}

func webhookFeatureExists(id string) bool {
	_, ok := getFeatureRaw(strings.TrimSpace(id))
	return ok
}

func ListWebhookViews() []webhookView {
	webhooks.mu.Lock()
	defer webhooks.mu.Unlock()
	webhooks.ensureLoadedLocked()
	list := make([]webhookView, 0, len(webhooks.items))
	for _, item := range webhooks.items {
		if item != nil {
			list = append(list, item.view())
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt < list[j].CreatedAt })
	return list
}

func getWebhookSource(id string) (*webhookSource, bool) {
	id = strings.TrimSpace(id)
	webhooks.mu.Lock()
	defer webhooks.mu.Unlock()
	webhooks.ensureLoadedLocked()
	item, ok := webhooks.items[id]
	if !ok || item == nil {
		return nil, false
	}
	cp := *item
	cp.IPAllowlist = append([]string(nil), item.IPAllowlist...)
	return &cp, true
}

func generateWebhookSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "whsec_" + base64.RawURLEncoding.EncodeToString(buf), nil
}

func generateWebhookID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "wh_" + hex.EncodeToString(buf), nil
}

// openWebhookSecret 只在能明确区分历史明文与可解密密文时返回 secret；
// 任何 enc:v1: 解密失败都必须让调用方失败关闭。
func openWebhookSecret(stored string) (string, bool) {
	if stored == "" {
		return "", false
	}
	if !strings.HasPrefix(stored, secretEncPrefix) {
		return stored, true
	}
	key, err := relaySecretKey()
	if err != nil {
		GetMyLog().Error("Webhook 密钥解密不可用，拒绝请求: %v", err)
		return "", false
	}
	plain, ok := openWithKeyQuiet(key, stored)
	if !ok || plain == "" {
		GetMyLog().Error("Webhook 密钥解密失败，拒绝请求")
		return "", false
	}
	return plain, true
}

func validateWebhookSecret(secret string) error {
	if strings.HasPrefix(strings.TrimSpace(secret), secretEncPrefix) {
		return fmt.Errorf("secret 不能以 enc:v1: 开头，请输入明文密钥")
	}
	if len(secret) < 16 {
		return fmt.Errorf("secret 至少需要 16 个字符")
	}
	return nil
}

func CreateWebhookSource(input webhookSource) (*webhookSource, string, error) {
	if _, ok := getFeatureRaw(strings.TrimSpace(input.TargetFeatureID)); !ok {
		return nil, "", fmt.Errorf("目标功能不存在: %s", input.TargetFeatureID)
	}
	if err := normalizeWebhookSource(&input); err != nil {
		return nil, "", err
	}
	secret := strings.TrimSpace(input.Secret)
	if secret == "" {
		var err error
		secret, err = generateWebhookSecret()
		if err != nil {
			return nil, "", err
		}
	}
	if err := validateWebhookSecret(secret); err != nil {
		return nil, "", err
	}
	sealed, err := sealSecret(secret)
	if err != nil {
		return nil, "", err
	}
	id, err := generateWebhookID()
	if err != nil {
		return nil, "", err
	}
	now := webhookNow().UTC().Format(time.RFC3339)
	input.ID = id
	input.Secret = sealed
	input.CreatedAt = now
	input.UpdatedAt = now
	input.Enabled = true
	webhooks.mu.Lock()
	defer webhooks.mu.Unlock()
	webhooks.ensureLoadedLocked()
	webhooks.items[id] = &input
	if err := webhooks.saveLocked(); err != nil {
		delete(webhooks.items, id)
		return nil, "", err
	}
	cp := input
	cp.Secret = ""
	return &cp, secret, nil
}

// UpdateWebhookSource 更新配置；secret 留空表示保持原值，传入新值则重新加密。
func UpdateWebhookSource(id string, patch webhookSource, secret string) (*webhookSource, error) {
	id = strings.TrimSpace(id)
	webhooks.mu.Lock()
	defer webhooks.mu.Unlock()
	webhooks.ensureLoadedLocked()
	cur := webhooks.items[id]
	if cur == nil {
		return nil, fmt.Errorf("Webhook 不存在")
	}
	next := *cur
	if strings.TrimSpace(patch.Name) != "" {
		next.Name = strings.TrimSpace(patch.Name)
	}
	if strings.TrimSpace(patch.TargetFeatureID) != "" {
		if _, ok := getFeatureRaw(strings.TrimSpace(patch.TargetFeatureID)); !ok {
			return nil, fmt.Errorf("目标功能不存在: %s", patch.TargetFeatureID)
		}
		next.TargetFeatureID = strings.TrimSpace(patch.TargetFeatureID)
	}
	if patch.MaxBodyBytes != 0 {
		next.MaxBodyBytes = patch.MaxBodyBytes
	}
	if patch.RateLimitPerMin != 0 {
		next.RateLimitPerMin = patch.RateLimitPerMin
	}
	if patch.IPAllowlist != nil {
		next.IPAllowlist = append([]string(nil), patch.IPAllowlist...)
	}
	if err := normalizeWebhookSource(&next); err != nil {
		return nil, err
	}
	if s := strings.TrimSpace(secret); s != "" && s != "****" {
		if err := validateWebhookSecret(s); err != nil {
			return nil, err
		}
		sealed, err := sealSecret(s)
		if err != nil {
			return nil, err
		}
		next.Secret = sealed
	}
	next.UpdatedAt = webhookNow().UTC().Format(time.RFC3339)
	webhooks.items[id] = &next
	if err := webhooks.saveLocked(); err != nil {
		webhooks.items[id] = cur
		return nil, err
	}
	cp := next
	cp.Secret = ""
	return &cp, nil
}

func DeleteWebhookSource(id string) error {
	id = strings.TrimSpace(id)
	webhooks.mu.Lock()
	defer webhooks.mu.Unlock()
	webhooks.ensureLoadedLocked()
	cur := webhooks.items[id]
	if cur == nil {
		return fmt.Errorf("Webhook 不存在")
	}
	delete(webhooks.items, id)
	if err := webhooks.saveLocked(); err != nil {
		webhooks.items[id] = cur
		return err
	}
	return nil
}

func SetWebhookEnabled(id string, enabled bool) (*webhookSource, error) {
	id = strings.TrimSpace(id)
	webhooks.mu.Lock()
	defer webhooks.mu.Unlock()
	webhooks.ensureLoadedLocked()
	cur := webhooks.items[id]
	if cur == nil {
		return nil, fmt.Errorf("Webhook 不存在")
	}
	cur.Enabled = enabled
	cur.UpdatedAt = webhookNow().UTC().Format(time.RFC3339)
	if err := webhooks.saveLocked(); err != nil {
		return nil, err
	}
	cp := *cur
	cp.Secret = ""
	return &cp, nil
}

func webhookIPAllowed(allowlist []string, remoteAddr string) bool {
	if len(allowlist) == 0 {
		return true
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, rule := range allowlist {
		rule = strings.TrimSpace(rule)
		if _, network, err := net.ParseCIDR(rule); err == nil {
			if network.Contains(ip) {
				return true
			}
			continue
		}
		if other := net.ParseIP(rule); other != nil && other.Equal(ip) {
			return true
		}
	}
	return false
}

func webhookBodyForFeature(body []byte) string {
	if len(body) <= webhookMaxBodyContextArgs {
		return string(body)
	}
	return string(body[:webhookMaxBodyContextArgs])
}

func truncateWebhookBody(body string) string {
	if len(body) <= webhookMaxBodyContextArgs {
		return body
	}
	return body[:webhookMaxBodyContextArgs]
}

// webhookConsumeRate 使用固定一分钟窗口，只按 source 维度计数。
func webhookConsumeRate(sourceID string, limit int, now time.Time) (bool, int) {
	if limit <= 0 {
		return true, 0
	}
	webhooks.mu.Lock()
	defer webhooks.mu.Unlock()
	if webhooks.rate == nil {
		webhooks.rate = map[string]*webhookRateWindow{}
	}
	win := webhooks.rate[sourceID]
	if win == nil || now.Sub(win.Start) >= time.Minute {
		win = &webhookRateWindow{Start: now, Count: 0}
		webhooks.rate[sourceID] = win
	}
	if win.Count >= limit {
		retry := int(time.Until(win.Start.Add(time.Minute)).Seconds())
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	win.Count++
	return true, 0
}

func webhookRecordNonce(sourceID, nonce string, now time.Time) bool {
	key := sourceID + "\x00" + nonce
	webhooks.mu.Lock()
	defer webhooks.mu.Unlock()
	if webhooks.nonces == nil {
		webhooks.nonces = map[string]time.Time{}
	}
	for k, exp := range webhooks.nonces {
		if !now.Before(exp) {
			delete(webhooks.nonces, k)
		}
	}
	if exp, ok := webhooks.nonces[key]; ok && now.Before(exp) {
		return false
	}
	webhooks.nonces[key] = now.Add(webhookNonceTTL)
	return true
}

func resetWebhooksForTest() {
	webhooks.mu.Lock()
	webhooks.items = map[string]*webhookSource{}
	webhooks.loaded = false
	webhooks.bucket = nil
	webhooks.nonces = map[string]time.Time{}
	webhooks.rate = map[string]*webhookRateWindow{}
	webhooks.mu.Unlock()
}

func webhookSignature(secret, timestamp, nonce string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write([]byte(nonce))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func webhookValidNonce(nonce string) bool {
	if len(nonce) < 8 || len(nonce) > 128 {
		return false
	}
	for _, r := range nonce {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func webhookReject(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"code": status, "message": msg})
}

// registerWebhookAPI 将管理接口放入登录组，仅主控浏览器会话可操作。
func registerWebhookAPI() {
	g := Server.Group("/jiying/api", requireLogin)
	g.GET("/webhooks", requireRole(RoleMaster), requireConsoleSession, func(c *gin.Context) {
		jiyingJSON(c, ListWebhookViews())
	})
	g.POST("/webhooks", requireRole(RoleMaster), requireConsoleSession, webhookAPICreate)
	g.POST("/webhooks/update", requireRole(RoleMaster), requireConsoleSession, webhookAPIUpdate)
	g.POST("/webhooks/delete", requireRole(RoleMaster), requireConsoleSession, webhookAPIDelete)
	g.POST("/webhooks/toggle", requireRole(RoleMaster), requireConsoleSession, webhookAPIToggle)
	Server.Any("/webhook/:source_id", handleWebhookInbound)
}

func webhookFormList(c *gin.Context, field string) []string {
	var values []string
	raw, ok := c.GetPostForm(field)
	if !ok {
		// 非幂等表单解析会读取请求体，这里仅在尚未解析时兜底调用一次。
		_ = c.Request.ParseForm()
		vals, exists := c.Request.PostForm[field]
		if exists && len(vals) > 0 {
			raw, ok = vals[0], true
		}
	}
	if !ok {
		return nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	if strings.HasPrefix(raw, "[") && json.Unmarshal([]byte(raw), &values) == nil {
		return values
	}
	return strings.Split(raw, ",")
}

func webhookAPICreate(c *gin.Context) {
	input := webhookSource{
		Name:            strings.TrimSpace(c.PostForm("name")),
		TargetFeatureID: strings.TrimSpace(c.PostForm("target_feature_id")),
		Secret:          strings.TrimSpace(c.PostForm("secret")),
		IPAllowlist:     webhookFormList(c, "ip_allowlist"),
	}
	if v := strings.TrimSpace(c.PostForm("max_body_bytes")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			jiyingErr(c, "max_body_bytes 必须是整数")
			return
		}
		input.MaxBodyBytes = n
	}
	if v := strings.TrimSpace(c.PostForm("rate_limit_per_min")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			jiyingErr(c, "rate_limit_per_min 必须是整数")
			return
		}
		input.RateLimitPerMin = n
	}
	item, secret, err := CreateWebhookSource(input)
	if err != nil {
		RecordAudit(consoleUser(c), "webhook.create", input.Name, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	// 创建响应是唯一返回明文 secret 的位置；之后只提供签名示例所需格式。
	payload := gin.H{"webhook": item.view(), "secret": secret, "signing_example": webhookSigningExample(item.ID, secret)}
	RecordAudit(consoleUser(c), "webhook.create", item.ID, item.Name, "成功")
	jiyingJSON(c, payload)
}

func webhookAPIUpdate(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	patch := webhookSource{ID: id}
	if v, ok := c.GetPostForm("name"); ok {
		patch.Name = v
	}
	if v, ok := c.GetPostForm("target_feature_id"); ok {
		patch.TargetFeatureID = v
	}
	if v, ok := c.GetPostForm("max_body_bytes"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			jiyingErr(c, "max_body_bytes 必须是整数")
			return
		}
		patch.MaxBodyBytes = n
	}
	if v, ok := c.GetPostForm("rate_limit_per_min"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			jiyingErr(c, "rate_limit_per_min 必须是整数")
			return
		}
		patch.RateLimitPerMin = n
	}
	if _, ok := c.GetPostForm("ip_allowlist"); ok {
		patch.IPAllowlist = webhookFormList(c, "ip_allowlist")
		if patch.IPAllowlist == nil {
			patch.IPAllowlist = []string{}
		}
	}
	item, err := UpdateWebhookSource(id, patch, c.PostForm("secret"))
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "webhook.update", id, item.Name, "成功")
	jiyingJSON(c, item.view())
}

func webhookAPIDelete(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	if err := DeleteWebhookSource(id); err != nil {
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "webhook.delete", id, "", "成功")
	jiyingJSON(c, "已删除")
}

func webhookAPIToggle(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	enabled := strings.EqualFold(strings.TrimSpace(c.PostForm("enabled")), "true")
	item, err := SetWebhookEnabled(id, enabled)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "webhook.toggle", id, fmt.Sprintf("enabled=%t", enabled), "成功")
	jiyingJSON(c, item.view())
}

func handleWebhookInbound(c *gin.Context) {
	if c.Request.Method != http.MethodPost {
		webhookReject(c, http.StatusMethodNotAllowed, "只接受 POST")
		return
	}
	id := strings.TrimSpace(c.Param("source_id"))
	source, ok := getWebhookSource(id)
	if !ok {
		webhookReject(c, http.StatusNotFound, "Webhook 不存在")
		return
	}
	status := http.StatusUnauthorized
	size := 0
	taskID := ""
	defer func() {
		RecordAudit("system", "webhook.trigger", id,
			fmt.Sprintf("task_id=%s status=%d size=%d", taskID, status, size), "触发")
	}()
	if !source.Enabled {
		status = http.StatusNotFound
		webhookReject(c, status, "Webhook 未启用")
		return
	}
	if !webhookIPAllowed(source.IPAllowlist, c.Request.RemoteAddr) {
		status = http.StatusForbidden
		webhookReject(c, status, "来源 IP 不允许")
		return
	}
	// 原始对端地址只来自 TCP 连接，不能用 X-Forwarded-For 绕过白名单。
	limit := source.MaxBodyBytes
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, int64(limit)+1))
	if err != nil {
		status = http.StatusBadRequest
		webhookReject(c, status, "读取请求体失败")
		return
	}
	size = len(body)
	if size > limit {
		status = http.StatusRequestEntityTooLarge
		webhookReject(c, status, "请求体超过限制")
		return
	}
	tsRaw := strings.TrimSpace(c.GetHeader("X-Relay-Timestamp"))
	nonce := strings.TrimSpace(c.GetHeader("X-Relay-Nonce"))
	sig := strings.TrimSpace(c.GetHeader("X-Relay-Signature"))
	if tsRaw == "" || nonce == "" || sig == "" {
		status = http.StatusUnauthorized
		webhookReject(c, status, "缺少签名请求头")
		return
	}
	ts, err := strconv.ParseInt(tsRaw, 10, 64)
	if err != nil {
		status = http.StatusUnauthorized
		webhookReject(c, status, "时间戳无效")
		return
	}
	skew := webhookNow().Sub(time.Unix(ts, 0))
	if skew < -webhookMaxClockSkew || skew > webhookMaxClockSkew {
		status = http.StatusUnauthorized
		webhookReject(c, status, "请求已过期")
		return
	}
	if !webhookValidNonce(nonce) {
		status = http.StatusUnauthorized
		webhookReject(c, status, "Nonce 格式无效")
		return
	}
	secret, ok := openWebhookSecret(source.Secret)
	if !ok {
		status = http.StatusServiceUnavailable
		webhookReject(c, status, "Webhook 密钥不可用")
		return
	}
	expected := webhookSignature(secret, tsRaw, nonce, body)
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(sig)), []byte(expected)) != 1 {
		status = http.StatusUnauthorized
		webhookReject(c, status, "签名错误")
		return
	}
	if allowed, retryAfter := webhookConsumeRate(id, source.RateLimitPerMin, webhookNow()); !allowed {
		status = http.StatusTooManyRequests
		c.Header("Retry-After", strconv.Itoa(retryAfter))
		webhookReject(c, status, "请求过于频繁")
		return
	}
	if !webhookRecordNonce(id, nonce, webhookNow()) {
		status = http.StatusConflict
		webhookReject(c, status, "Nonce 已使用")
		return
	}
	feature := webhookBodyForFeature(body)
	task, err := EnqueueTask(Task{
		Feature:     source.TargetFeatureID,
		Args:        feature,
		UserID:      "system",
		Source:      "webhook:" + id,
		WebhookBody: feature,
		Silent:      true,
		TimeoutSec:  120,
	})
	if err != nil {
		status = http.StatusInternalServerError
		webhookReject(c, status, "任务入队失败: "+err.Error())
		return
	}
	status = http.StatusAccepted
	taskID = task.ID
	c.JSON(status, gin.H{"task_id": task.ID, "status": "queued"})
}

func webhookSigningExample(sourceID, secret string) string {
	ts := strconv.FormatInt(webhookNow().Unix(), 10)
	nonce := "exampleNonce1234"
	body := `{"event":"demo"}`
	sig := webhookSignature(secret, ts, nonce, []byte(body))
	return fmt.Sprintf(`curl -X POST https://relay.example/webhook/%s \
  -H 'X-Relay-Timestamp: %s' \
  -H 'X-Relay-Nonce: %s' \
  -H 'X-Relay-Signature: %s' \
  --data-raw '%s'`, sourceID, ts, nonce, sig, body)
}
