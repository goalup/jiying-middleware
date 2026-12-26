package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestHTTPFeatureAuthModes(t *testing.T) {
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var lastTimestamp string
	oldNow, oldClient := httpFeatureNow, httpFeatureClient
	httpFeatureNow = func() time.Time { return time.Unix(1700000000, 0) }
	httpFeatureClient = func(timeout time.Duration) *http.Client {
		return &http.Client{Timeout: timeout, Transport: http.DefaultTransport}
	}
	t.Cleanup(func() {
		httpFeatureNow, httpFeatureClient = oldNow, oldClient
		resetHTTPFeatureStateForTest()
	})
	type seen struct {
		auth, custom, timestamp, signature string
		body                               []byte
	}
	got := make(chan seen, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- seen{auth: r.Header.Get("Authorization"), custom: r.Header.Get("X-Custom-Auth"),
			timestamp: r.Header.Get("X-Relay-Timestamp"), signature: r.Header.Get("X-Relay-Signature"), body: body}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	cases := []Feature{
		{Name: "none", Kind: "http", Target: srv.URL, AuthType: "none"},
		{Name: "bearer", Kind: "http", Target: srv.URL, AuthType: "bearer", AuthSecret: "bearer-secret"},
		{Name: "header", Kind: "http", Target: srv.URL, AuthType: "header", AuthHeader: "X-Custom-Auth", AuthSecret: "custom-secret"},
		{Name: "hmac", Kind: "http", Target: srv.URL, AuthType: "hmac_sha256", AuthSecret: "hmac-secret"},
	}
	for i := range cases {
		normalizeFeatureHTTPOptions(&cases[i])
		if _, err := executeHTTPFeature(context.Background(), &cases[i], map[string]any{"hello": "world"}); err != nil {
			t.Fatalf("%s 请求失败: %v", cases[i].AuthType, err)
		}
		s := <-got
		switch cases[i].AuthType {
		case "none":
			if s.auth != "" || s.custom != "" || s.timestamp != "" || s.signature != "" {
				t.Fatalf("none 不应带鉴权头: %+v", s)
			}
		case "bearer":
			if s.auth != "Bearer bearer-secret" {
				t.Fatalf("bearer 头错误: %q", s.auth)
			}
		case "header":
			if s.custom != "custom-secret" {
				t.Fatalf("自定义头错误: %q", s.custom)
			}
		case "hmac_sha256":
			mac := hmac.New(sha256.New, []byte("hmac-secret"))
			_, _ = mac.Write([]byte(s.timestamp))
			_, _ = mac.Write([]byte("."))
			_, _ = mac.Write(s.body)
			want := hex.EncodeToString(mac.Sum(nil))
			if s.signature != want || s.timestamp != "1700000000" {
				t.Fatalf("HMAC 签名错误 want=%s got=%s ts=%s", want, s.signature, s.timestamp)
			}
			lastTimestamp = s.timestamp
		}
	}
	if lastTimestamp == "" {
		t.Fatal("HMAC 未运行")
	}
}

func resetRelaySecretKeyForTest(t *testing.T) {
	t.Helper()
	relayKeyOnce = sync.Once{}
	relayKey, relayKeyErr = nil, nil
	t.Cleanup(func() {
		relayKeyOnce = sync.Once{}
		relayKey, relayKeyErr = nil, nil
	})
}

func TestHTTPFeatureSecretAtRestAndNotReturned(t *testing.T) {
	setupAgentBucket(t, "feature-secret-at-rest")
	t.Setenv("JIYING_RES", t.TempDir())
	t.Setenv("JIYING_SECRET_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	resetRelaySecretKeyForTest(t)
	if err := UpsertFeature(Feature{Name: "secret-http", Kind: "http", Target: "https://example.com/api", AuthType: "bearer", AuthSecret: "plain-text-secret", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	raw := BucketApp.GetString("jiying_features")
	if strings.Contains(raw, "plain-text-secret") || !strings.Contains(raw, secretEncPrefix) {
		t.Fatalf("密钥应加密落盘: %s", raw)
	}
	var found *Feature
	for _, f := range ListFeatureItems() {
		if f.Name == "secret-http" {
			found = f
			break
		}
	}
	if found == nil || found.AuthSecret != "" || !found.AuthSecretSet {
		t.Fatalf("列表不应回显密钥，只报告已设置: %+v", found)
	}
	data, _ := json.Marshal(found)
	if strings.Contains(string(data), "plain-text-secret") || !strings.Contains(string(data), `"auth_secret_set":true`) {
		t.Fatalf("API 响应泄露密钥或缺少已设置标记: %s", data)
	}
	rawFeature, _ := getFeatureRaw("secret-http")
	if openSecret(rawFeature.AuthSecret) != "plain-text-secret" {
		t.Fatal("存储密钥应可解密")
	}
}

func TestHTTPFeatureUpdateKeepsSecretWhenBlank(t *testing.T) {
	setupAgentBucket(t, "feature-secret-keep")
	t.Setenv("JIYING_RES", t.TempDir())
	t.Setenv("JIYING_SECRET_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	resetRelaySecretKeyForTest(t)
	if err := UpsertFeature(Feature{Name: "keep-secret", Kind: "http", Target: "https://example.com/api", AuthType: "header", AuthHeader: "X-Key", AuthSecret: "keep-me", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	before, _ := getFeatureRaw("keep-secret")
	blank, typ, header := "", "header", "X-Key"
	if err := UpdateFeatureSettings("keep-secret", featurePatch{AuthSecret: &blank, AuthType: &typ, AuthHeader: &header}); err != nil {
		t.Fatal(err)
	}
	after, _ := getFeatureRaw("keep-secret")
	if after.AuthSecret != before.AuthSecret || openSecret(after.AuthSecret) != "keep-me" {
		t.Fatalf("留空保存应保持原密钥: before=%q after=%q", before.AuthSecret, after.AuthSecret)
	}
}

func TestHTTPFeatureAPIInstallUpdateSecretMaskedAndAudited(t *testing.T) {
	setupAgentBucket(t, "feature-api-secret")
	resetRelaySecretKeyForTest(t)
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	const secret = "api-plaintext-secret"

	install := url.Values{
		"name": {"api-http"}, "url": {"https://example.com/hook?token=query-secret"},
		"auth_type": {"bearer"}, "auth_secret": {secret},
		"timeout_seconds": {"30"}, "max_retries": {"2"},
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/jiying/api/feature/install", strings.NewReader(install.Encode()))
	c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Set(ctxAPIKeyUser, "test-admin")
	jiyingAPIFeatureInstall(c)
	if !strings.Contains(rec.Body.String(), `"code":200`) {
		t.Fatalf("安装失败: %s", rec.Body.String())
	}
	raw, _ := getFeatureRaw("api-http")
	if raw.AuthType != "bearer" || raw.TimeoutSeconds != 30 || raw.MaxRetries != 2 || !strings.HasPrefix(raw.AuthSecret, secretEncPrefix) || strings.Contains(raw.AuthSecret, secret) {
		t.Fatalf("安装字段或密钥落盘错误: %+v", raw)
	}

	update := url.Values{
		"name": {"api-http"}, "auth_type": {"hmac_sha256"}, "auth_header": {"X-Signature"},
		"auth_secret": {""}, "timeout_seconds": {"45"}, "max_retries": {"3"},
	}
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/jiying/api/feature/update", strings.NewReader(update.Encode()))
	c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Set(ctxAPIKeyUser, "test-admin")
	jiyingAPIFeatureUpdate(c)
	if !strings.Contains(rec.Body.String(), `"code":200`) {
		t.Fatalf("更新失败: %s", rec.Body.String())
	}
	raw, _ = getFeatureRaw("api-http")
	if raw.AuthType != "hmac_sha256" || raw.AuthHeader != "X-Signature" || raw.TimeoutSeconds != 45 || raw.MaxRetries != 3 || openSecret(raw.AuthSecret) != secret {
		t.Fatalf("更新字段或留空保持密钥错误: %+v", raw)
	}
	listBody, _ := json.Marshal(ListFeatureItems())
	if strings.Contains(string(listBody), secret) || !strings.Contains(string(listBody), `"auth_secret_set":true`) {
		t.Fatalf("列表泄露密钥或缺少已设置标记: %s", listBody)
	}
	auditBody, _ := json.Marshal(ListAudit(20))
	if strings.Contains(string(auditBody), secret) || strings.Contains(string(auditBody), "query-secret") {
		t.Fatalf("审计泄露密钥或查询串: %s", auditBody)
	}
	blank := ""
	if got := auditFeaturePatch(featurePatch{AuthSecret: &blank}); got != "" {
		t.Fatalf("留空密钥不应记入审计变更字段: %q", got)
	}
}

func TestHTTPFeatureRetryAndNonRetry(t *testing.T) {
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	oldSleep, oldRand, oldClient := httpFeatureSleep, httpFeatureRand, httpFeatureClient
	httpFeatureSleep = func(ctx context.Context, _ time.Duration) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return nil
	}
	httpFeatureRand = func() float64 { return 1 }
	httpFeatureClient = func(timeout time.Duration) *http.Client {
		return &http.Client{Timeout: timeout, Transport: http.DefaultTransport}
	}
	t.Cleanup(func() {
		httpFeatureSleep, httpFeatureRand, httpFeatureClient = oldSleep, oldRand, oldClient
		resetHTTPFeatureStateForTest()
	})
	t.Run("503 twice then 200", func(t *testing.T) {
		resetHTTPFeatureStateForTest()
		var n atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if n.Add(1) <= 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte("success"))
		}))
		defer srv.Close()
		f := &Feature{Name: "retry-ok", Kind: "http", Target: srv.URL, TimeoutSeconds: 5, MaxRetries: 2}
		out, err := executeHTTPFeature(context.Background(), f, map[string]any{"x": 1})
		if err != nil || string(out) != "success" || n.Load() != 3 {
			t.Fatalf("应重试两次后成功 out=%q err=%v calls=%d", out, err, n.Load())
		}
	})
	for _, status := range []int{http.StatusBadRequest, http.StatusTooManyRequests, http.StatusGatewayTimeout} {
		t.Run(fmt.Sprintf("status-%d", status), func(t *testing.T) {
			resetHTTPFeatureStateForTest()
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n.Add(1)
				w.WriteHeader(status)
			}))
			defer srv.Close()
			f := &Feature{Name: "retry-status", Kind: "http", Target: srv.URL, TimeoutSeconds: 5, MaxRetries: 2}
			if _, err := executeHTTPFeature(context.Background(), f, map[string]any{"x": 1}); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%d", status)) {
				t.Fatalf("应返回状态错误: %v", err)
			}
			want := int32(3)
			if status == http.StatusBadRequest {
				want = 1
			}
			if n.Load() != want {
				t.Fatalf("status=%d 调用次数 want=%d got=%d", status, want, n.Load())
			}
		})
	}
}

func TestHTTPFeatureRetryCancelsOnContext(t *testing.T) {
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &Feature{Name: "retry-cancel", Kind: "http", Target: srv.URL, TimeoutSeconds: 5, MaxRetries: 3}
	if _, err := executeHTTPFeature(ctx, f, map[string]any{}); err == nil {
		t.Fatal("ctx 已取消应立即失败")
	}
}

func TestHTTPFeatureRetryNetworkErrorLimit(t *testing.T) {
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	target := srv.URL
	srv.Close()
	oldClient, oldSleep, oldRand := httpFeatureClient, httpFeatureSleep, httpFeatureRand
	var attempts atomic.Int32
	httpFeatureClient = func(timeout time.Duration) *http.Client {
		return &http.Client{Timeout: timeout, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts.Add(1)
			return nil, fmt.Errorf("dial refused")
		})}
	}
	httpFeatureSleep = func(ctx context.Context, _ time.Duration) error { return nil }
	httpFeatureRand = func() float64 { return 1 }
	t.Cleanup(func() {
		httpFeatureClient, httpFeatureSleep, httpFeatureRand = oldClient, oldSleep, oldRand
		resetHTTPFeatureStateForTest()
	})
	f := &Feature{Name: "retry-net", Kind: "http", Target: target, TimeoutSeconds: 5, MaxRetries: 2}
	if _, err := executeHTTPFeature(context.Background(), f, map[string]any{}); err == nil || !strings.Contains(err.Error(), "已尝试 3 次") {
		t.Fatalf("网络错误应重试到上限: %v", err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("网络错误尝试次数应为 3，实际 %d", attempts.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHTTPFeatureCircuitBreakerOpenHalfOpenAndIsolation(t *testing.T) {
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	t.Setenv("JIYING_HTTP_BREAKER_THRESHOLD", "2")
	t.Setenv("JIYING_HTTP_BREAKER_OPEN_SEC", "10")
	oldSleep := httpFeatureSleep
	httpFeatureSleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	oldClient := httpFeatureClient
	httpFeatureClient = func(timeout time.Duration) *http.Client {
		return &http.Client{Timeout: timeout, Transport: http.DefaultTransport}
	}
	oldRand := httpFeatureRand
	httpFeatureRand = func() float64 { return 1 }
	now := time.Unix(1700000000, 0)
	oldNow := httpFeatureNow
	httpFeatureNow = func() time.Time { return now }
	t.Cleanup(func() {
		httpFeatureSleep, httpFeatureNow, httpFeatureClient, httpFeatureRand = oldSleep, oldNow, oldClient, oldRand
		resetHTTPFeatureStateForTest()
	})
	var status atomic.Int32
	status.Store(500)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(int(status.Load()))
		if status.Load() == 200 {
			_, _ = w.Write([]byte("recovered"))
		}
	}))
	defer srv.Close()
	f := &Feature{Name: "breaker", Kind: "http", Target: srv.URL + "/a", TimeoutSeconds: 5}
	for i := 0; i < 2; i++ {
		if _, err := executeHTTPFeature(context.Background(), f, map[string]any{}); err == nil {
			t.Fatal("500 应失败")
		}
	}
	before := calls.Load()
	if _, err := executeHTTPFeature(context.Background(), f, map[string]any{}); err == nil || !strings.Contains(err.Error(), "熔断中") {
		t.Fatalf("达到阈值后应快速失败: %v", err)
	}
	if calls.Load() != before {
		t.Fatal("熔断打开期间不应发请求")
	}
	now = now.Add(11 * time.Second)
	status.Store(200)
	out, err := executeHTTPFeature(context.Background(), f, map[string]any{})
	if err != nil || string(out) != "recovered" {
		t.Fatalf("半开探测成功应恢复: out=%q err=%v", out, err)
	}
	status.Store(500)
	f2 := &Feature{Name: "breaker-other", Kind: "http", Target: srv.URL + "/b", TimeoutSeconds: 5}
	if _, err := executeHTTPFeature(context.Background(), f2, map[string]any{}); err == nil {
		t.Fatal("另一路径 500 应失败")
	}
	if got := calls.Load(); got != before+2 {
		t.Fatalf("不同 URL 不应被前一熔断影响, calls=%d", got)
	}
}
