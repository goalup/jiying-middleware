package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func setupWebhookTest(t *testing.T, name string) *webhookSource {
	t.Helper()
	setupAgentBucket(t, name)
	resetWebhooksForTest()
	webhookNow = time.Now
	if err := UpsertFeature(Feature{
		Name: "Webhook 测试功能", Kind: "builtin", Target: "help", Scope: "public",
		Enabled: true, Apps: []string{"*"},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		resetWebhooksForTest()
		webhookNow = time.Now
		_ = DeleteFeature("Webhook 测试功能")
	})
	src, secret, err := CreateWebhookSource(webhookSource{
		Name: "订单通知", TargetFeatureID: "Webhook 测试功能",
		MaxBodyBytes: 1024, RateLimitPerMin: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secret
	if err != nil {
		t.Fatal(err)
	}
	src.Secret = secret
	return src
}

func signedWebhookRequest(sourceID, secret, body string, ts time.Time, nonce string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/webhook/"+sourceID, strings.NewReader(body))
	tsRaw := fmt.Sprintf("%d", ts.Unix())
	req.Header.Set("X-Relay-Timestamp", tsRaw)
	req.Header.Set("X-Relay-Nonce", nonce)
	req.Header.Set("X-Relay-Signature", webhookSignature(secret, tsRaw, nonce, []byte(body)))
	req.RemoteAddr = "203.0.113.10:34567"
	return req
}

func serveWebhook(t *testing.T, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	Server.ServeHTTP(rec, req)
	return rec
}

func TestWebhookInboundSignatureAndTaskBody(t *testing.T) {
	setupAgentBucket(t, "webhook-ok")
	resetWebhooksForTest()
	t.Cleanup(resetWebhooksForTest)
	src, secret, err := CreateWebhookSource(webhookSource{Name: "订单", TargetFeatureID: "帮助", MaxBodyBytes: 1024, RateLimitPerMin: 10})
	if err != nil {
		t.Fatal(err)
	}
	var gotName, gotArgs, gotBody string
	oldExecute := taskExecute
	taskExecute = func(_ context.Context, name, args, _ string, _ string, _ string, body string) (string, error) {
		gotName, gotArgs, gotBody = name, args, body
		return "ok", nil
	}
	t.Cleanup(func() { taskExecute = oldExecute })
	src.Secret = secret
	now := time.Now()
	body := `{"order":42,"note":"中文"}`
	rec := serveWebhook(t, signedWebhookRequest(src.ID, secret, body, now, "nonce-12345678"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("正确签名应返回 202，实际 %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		TaskID string `json:"task_id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.TaskID == "" || resp.Status != "queued" {
		t.Fatalf("响应字段异常: %+v", resp)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && gotName == "" {
		time.Sleep(10 * time.Millisecond)
	}
	if gotName != "帮助" || gotArgs != body || gotBody != body {
		t.Fatalf("任务未携带 Webhook body: name=%q args=%q body=%q", gotName, gotArgs, gotBody)
	}
	audit := findAuditAction(t, "webhook.trigger")
	if audit.Target != src.ID || !strings.Contains(audit.Detail, "status=202") || !strings.Contains(audit.Detail, fmt.Sprintf("size=%d", len(body))) {
		t.Fatalf("webhook 审计字段异常: %+v", audit)
	}
	if strings.Contains(audit.Detail, body) {
		t.Fatal("审计不应记录敏感 body")
	}
}

func waitForWebhookTask(t *testing.T, id string) *Task {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tasks.mu.Lock()
		item := tasks.items[id]
		if item != nil {
			cp := *item
			tasks.mu.Unlock()
			if normalizeTaskStatus(cp.Status) == taskSucceeded {
				return &cp
			}
		} else {
			tasks.mu.Unlock()
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("任务 %s 未完成", id)
	return nil
}

func findAuditAction(t *testing.T, action string) AuditEntry {
	t.Helper()
	for _, item := range ListAudit(auditKeep) {
		if item.Action == action {
			return item
		}
	}
	t.Fatalf("未找到审计 action=%s", action)
	return AuditEntry{}
}

func TestWebhookInboundRejectsBadRequests(t *testing.T) {
	src := setupWebhookTest(t, "webhook-reject")
	secret := src.Secret
	now := time.Now()

	tests := []struct {
		name   string
		mutate func(*http.Request)
		want   int
	}{
		{"错签", func(r *http.Request) { r.Header.Set("X-Relay-Signature", strings.Repeat("0", 64)) }, http.StatusUnauthorized},
		{"过期", func(r *http.Request) {
			r.Header.Set("X-Relay-Timestamp", fmt.Sprintf("%d", now.Add(-301*time.Second).Unix()))
		}, http.StatusUnauthorized},
		{"缺头", func(r *http.Request) { r.Header.Del("X-Relay-Nonce") }, http.StatusUnauthorized},
		{"非法nonce", func(r *http.Request) { r.Header.Set("X-Relay-Nonce", "bad nonce!") }, http.StatusUnauthorized},
	}
	for _, tc := range tests {
		req := signedWebhookRequest(src.ID, secret, "{}", now, "nonce-"+strings.ReplaceAll(tc.name, " ", "-"))
		tc.mutate(req)
		rec := serveWebhook(t, req)
		if rec.Code != tc.want {
			t.Fatalf("%s: want %d got %d body=%s", tc.name, tc.want, rec.Code, rec.Body.String())
		}
	}

	req := signedWebhookRequest(src.ID, secret, "{}", now, "nonce-12345678")
	rec := serveWebhook(t, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("首次合法请求应成功: %d %s", rec.Code, rec.Body.String())
	}
	replay := signedWebhookRequest(src.ID, secret, "{}", now, "nonce-12345678")
	rec = serveWebhook(t, replay)
	if rec.Code != http.StatusConflict && rec.Code != http.StatusUnauthorized {
		t.Fatalf("重放 nonce 应被拒绝，实际 %d", rec.Code)
	}

	tooBig := strings.Repeat("x", src.MaxBodyBytes+1)
	rec = serveWebhook(t, signedWebhookRequest(src.ID, secret, tooBig, now, "nonce-too-big-123"))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限 body 应返回 413，实际 %d", rec.Code)
	}

	rec = serveWebhook(t, signedWebhookRequest("missing", secret, "{}", now, "nonce-missing-123"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("不存在的 source 应返回 404，实际 %d", rec.Code)
	}
	get := httptest.NewRequest(http.MethodGet, "/webhook/"+src.ID, nil)
	rec = serveWebhook(t, get)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 应返回 405，实际 %d", rec.Code)
	}
}

func TestWebhookInboundDisabledAndIPAndRateLimit(t *testing.T) {
	src := setupWebhookTest(t, "webhook-policy")
	secret := src.Secret
	now := time.Now()
	if _, err := UpdateWebhookSource(src.ID, webhookSource{IPAllowlist: []string{"198.51.100.0/24"}}, ""); err != nil {
		t.Fatal(err)
	}
	req := signedWebhookRequest(src.ID, secret, "{}", now, "nonce-12345678")
	rec := serveWebhook(t, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("IP 白名单外应返回 403，实际 %d", rec.Code)
	}
	// 伪造 XFF 不能绕过直连对端校验。
	req = signedWebhookRequest(src.ID, secret, "{}", now, "nonce-12345679")
	req.Header.Set("X-Forwarded-For", "198.51.100.5")
	rec = serveWebhook(t, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("伪造 XFF 不应绕过白名单，实际 %d", rec.Code)
	}
	if _, err := UpdateWebhookSource(src.ID, webhookSource{IPAllowlist: []string{}}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := SetWebhookEnabled(src.ID, false); err != nil {
		t.Fatal(err)
	}
	rec = serveWebhook(t, signedWebhookRequest(src.ID, secret, "{}", now, "nonce-disabled-123"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("禁用 source 应拒绝，实际 %d", rec.Code)
	}
	if _, err := SetWebhookEnabled(src.ID, true); err != nil {
		t.Fatal(err)
	}
	// 本测试 source 配置 rate_limit=2，前两个成功，第三个 429。
	for i := 0; i < 2; i++ {
		req := signedWebhookRequest(src.ID, secret, "{}", now, fmt.Sprintf("nonce-rate-%d-123", i))
		rec = serveWebhook(t, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("第 %d 次请求应成功: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	req = signedWebhookRequest(src.ID, secret, "{}", now, "nonce-rate-3-123")
	rec = serveWebhook(t, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("限流应返回 429 且带 Retry-After，实际 %d hdr=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestWebhookSecretDecryptFailureFailsClosed(t *testing.T) {
	src := setupWebhookTest(t, "webhook-secret-fail-closed")
	webhooks.mu.Lock()
	stored := *webhooks.items[src.ID]
	stored.Secret = secretEncPrefix + "bm90LWEtZ2NtLXZhbHVl"
	webhooks.items[src.ID] = &stored
	webhooks.mu.Unlock()

	rec := serveWebhook(t, signedWebhookRequest(src.ID, "", "{}", time.Now(), "nonce-empty-key-123"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("密钥解密失败应 fail closed 并返回 503，实际 %d body=%s", rec.Code, rec.Body.String())
	}
	audits := ListAudit(auditKeep)
	found := false
	for _, item := range audits {
		if item.Action == "webhook.trigger" && item.Target == src.ID && strings.Contains(item.Detail, "status=503") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("密钥解密失败应记录 status=503 的审计: %+v", audits)
	}
}

func TestWebhookAPIsRejectEncryptedSecretInput(t *testing.T) {
	setupAgentBucket(t, "webhook-secret-input")
	resetWebhooksForTest()
	t.Cleanup(resetWebhooksForTest)
	if err := UpsertFeature(Feature{Name: "Webhook 密文输入功能", Kind: "builtin", Target: "help", Scope: "public", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteFeature("Webhook 密文输入功能") })

	createRec := httptest.NewRecorder()
	create, _ := gin.CreateTestContext(createRec)
	create.Request = httptest.NewRequest(http.MethodPost, "/jiying/api/webhooks", strings.NewReader(
		"name=密文输入&target_feature_id=Webhook+密文输入功能&secret="+secretEncPrefix+"bm90LWEtZ2NtLXZhbHVl"))
	create.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	webhookAPICreate(create)
	if strings.Contains(createRec.Body.String(), `"ok":true`) || !strings.Contains(createRec.Body.String(), "secret 不能以 enc:v1: 开头") {
		t.Fatalf("创建应拒绝 enc:v1: 原文输入: code=%d body=%s", createRec.Code, createRec.Body.String())
	}

	src, secret, err := CreateWebhookSource(webhookSource{Name: "正常源", TargetFeatureID: "Webhook 密文输入功能"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateWebhookSource(src.ID, webhookSource{}, secretEncPrefix+"bm90LWEtZ2NtLXZhbHVl"); err == nil || !strings.Contains(err.Error(), "secret 不能以 enc:v1: 开头") {
		t.Fatalf("更新应拒绝 enc:v1: 原文输入，实际 %v", err)
	}
	got, ok := getWebhookSource(src.ID)
	if !ok || openSecret(got.Secret) != secret {
		t.Fatal("更新被拒绝后原 secret 应保持不变")
	}
}

func TestWebhookManagementAPIAndSecretIsolation(t *testing.T) {
	setupAgentBucket(t, "webhook-api")
	resetWebhooksForTest()
	t.Cleanup(resetWebhooksForTest)
	if err := UpsertFeature(Feature{Name: "Webhook API 功能", Kind: "builtin", Target: "help", Scope: "public", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteFeature("Webhook API 功能") })

	masterRec := httptest.NewRecorder()
	master, _ := gin.CreateTestContext(masterRec)
	master.Set(ctxAPIKeyScope, RoleMaster)
	master.Request = httptest.NewRequest(http.MethodPost, "/jiying/api/webhooks",
		strings.NewReader("name=订单&target_feature_id=Webhook+API+功能&max_body_bytes=2048&rate_limit_per_min=3&ip_allowlist=127.0.0.1,+10.0.0.0/8"))
	master.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	webhookAPICreate(master)
	createBody := masterRec.Body.String()
	if masterRec.Code != http.StatusOK || !strings.Contains(createBody, `"secret"`) {
		t.Fatalf("创建应返回一次 secret: %d %s", masterRec.Code, createBody)
	}
	var created struct {
		Data struct {
			Webhook struct {
				ID string `json:"id"`
			} `json:"webhook"`
			Secret string `json:"secret"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(createBody), &created); err != nil {
		t.Fatal(err)
	}
	if created.Data.Secret == "" || created.Data.Webhook.ID == "" {
		t.Fatal("创建响应缺少 secret 或 id")
	}
	rawStored := BucketApp.GetString(webhookBucketKey)
	if strings.Contains(rawStored, created.Data.Secret) || !strings.Contains(rawStored, secretEncPrefix) {
		t.Fatalf("secret 必须加密落盘: %s", rawStored)
	}
	listRec := httptest.NewRecorder()
	list, _ := gin.CreateTestContext(listRec)
	list.Set(ctxAPIKeyScope, RoleMaster)
	list.Request = httptest.NewRequest(http.MethodGet, "/jiying/api/webhooks", nil)
	webhookAPIGetList(list)
	if strings.Contains(listRec.Body.String(), created.Data.Secret) {
		t.Fatal("列表不应回显 secret")
	}
	audits := ListAudit(auditKeep)
	if strings.Contains(fmt.Sprint(audits), created.Data.Secret) {
		t.Fatal("审计不应包含 secret")
	}
	// API Key 即使 scope=master 也不能操作控制台边界接口。
	deniedRec := httptest.NewRecorder()
	denied, _ := gin.CreateTestContext(deniedRec)
	denied.Set(ctxAPIKeyScope, RoleMaster)
	denied.Set(ctxAPIKeyID, "key-1")
	requireRole(RoleMaster)(denied)
	requireConsoleSession(denied)
	if !denied.IsAborted() || deniedRec.Code != http.StatusForbidden {
		t.Fatalf("API Key 应被 console session 边界拒绝，aborted=%v code=%d", denied.IsAborted(), deniedRec.Code)
	}
}

func webhookAPIGetList(c *gin.Context) {
	jiyingJSON(c, ListWebhookViews())
}

func TestWebhookQueueRetryAndCancel(t *testing.T) {
	setupAgentBucket(t, "webhook-queue")
	resetWebhooksForTest()
	t.Cleanup(resetWebhooksForTest)
	src, secret, err := CreateWebhookSource(webhookSource{Name: "队列", TargetFeatureID: "帮助", RateLimitPerMin: 10})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	oldExecute := taskExecute
	taskExecute = func(ctx context.Context, name, args, _ string, _ string, _ string, _ string) (string, error) {
		calls.Add(1)
		return "", errors.New("transient")
	}
	t.Cleanup(func() { taskExecute = oldExecute })
	// 将重试退避设为 0，验证失败会进入 retrying，随后可取消。
	t.Setenv("JIYING_TASK_MAX_RETRIES", "1")
	t.Setenv("JIYING_TASK_RETRY_BACKOFF_SEC", "5")
	rec := serveWebhook(t, signedWebhookRequest(src.ID, secret, `{"x":1}`, time.Now(), "nonce-retry-123"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("触发应成功: %d", rec.Code)
	}
	var resp struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tasks.mu.Lock()
		item := tasks.items[resp.TaskID]
		state := ""
		if item != nil {
			state = normalizeTaskStatus(item.Status)
		}
		tasks.mu.Unlock()
		if state == taskRetrying || state == taskFailed || state == taskDeadLetter || state == taskSucceeded {
			if state == taskRetrying {
				if err := CancelTaskAs(resp.TaskID, "system", true); err != nil {
					t.Fatalf("取消重试任务失败: %v", err)
				}
				tasks.mu.Lock()
				state = normalizeTaskStatus(tasks.items[resp.TaskID].Status)
				tasks.mu.Unlock()
				if state != taskCanceled {
					t.Fatalf("取消后状态应为 canceled，实际 %s", state)
				}
				return
			}
			if state != taskFailed && state != taskDeadLetter {
				return
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("任务未进入可观察状态")
}

func TestWebhookRouteRegistrationAllowsAllMethodsFor405(t *testing.T) {
	seenPost, seenGet := false, false
	for _, r := range Server.Routes() {
		if r.Path != "/webhook/:source_id" {
			continue
		}
		if r.Method == http.MethodPost {
			seenPost = true
		}
		if r.Method == http.MethodGet {
			seenGet = true
		}
	}
	if !seenPost || !seenGet {
		t.Fatalf("webhook 路由应同时支持 POST 与 GET 以统一返回 405: post=%v get=%v", seenPost, seenGet)
	}
}
