// feature_http.go: HTTP 功能熔断、重试与请求辅助。
package core

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	httpFeatureDefaultTimeout = 60
	httpFeatureMaxBody        = 1 << 20
	httpFeatureMaxAttempts    = 4
	httpBreakerThreshold      = 5
	httpBreakerOpenInterval   = 30 * time.Second
)

var (
	httpFeatureNow    = time.Now
	httpFeatureSleep  = sleepContext
	httpFeatureRand   = rand.Float64
	httpFeatureRetry  = 200 * time.Millisecond
	httpFeatureClient = func(timeout time.Duration) *http.Client {
		return safeOutboundHTTPClient(timeout)
	}
	httpFeatureTimeout = func(f *Feature) time.Duration {
		timeout := time.Duration(f.TimeoutSeconds) * time.Second
		if timeout <= 0 {
			return httpFeatureDefaultTimeout * time.Second
		}
		return timeout
	}
	httpBreakerMu sync.Mutex
	httpBreakers  = map[string]*httpCircuitBreaker{}
)

type httpCircuitBreaker struct {
	failures int
	openedAt time.Time
	halfOpen bool
	probing  bool
}

func resetHTTPFeatureStateForTest() {
	httpBreakerMu.Lock()
	httpBreakers = map[string]*httpCircuitBreaker{}
	httpBreakerMu.Unlock()
}

func httpBreakerSettings() (int, time.Duration) {
	threshold := httpBreakerThreshold
	if raw := strings.TrimSpace(os.Getenv("JIYING_HTTP_BREAKER_THRESHOLD")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			threshold = v
		}
	}
	openFor := httpBreakerOpenInterval
	if raw := strings.TrimSpace(os.Getenv("JIYING_HTTP_BREAKER_OPEN_SEC")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			openFor = time.Duration(v) * time.Second
		}
	}
	return threshold, openFor
}

// httpBreakerKey 只按协议、主机与路径区分目标，忽略查询串，避免同一接
// 口的不同参数值绕开熔断状态。
func httpBreakerKey(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.TrimSpace(raw)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.EscapedPath()
}

func httpBreakerAllow(key string) (bool, bool, time.Duration) {
	now := httpFeatureNow()
	threshold, openFor := httpBreakerSettings()
	httpBreakerMu.Lock()
	defer httpBreakerMu.Unlock()
	b := httpBreakers[key]
	if b == nil {
		b = &httpCircuitBreaker{}
		httpBreakers[key] = b
	}
	if b.failures < threshold {
		return true, false, 0
	}
	if b.openedAt.IsZero() {
		b.openedAt = now
	}
	if now.Sub(b.openedAt) < openFor {
		return false, false, openFor - now.Sub(b.openedAt)
	}
	if b.probing {
		return false, false, openFor
	}
	b.halfOpen = true
	b.probing = true
	return true, true, 0
}

func httpBreakerRecord(key string, success, wasProbe bool) {
	threshold, _ := httpBreakerSettings()
	httpBreakerMu.Lock()
	defer httpBreakerMu.Unlock()
	b := httpBreakers[key]
	if b == nil {
		b = &httpCircuitBreaker{}
		httpBreakers[key] = b
	}
	if success {
		b.failures = 0
		b.openedAt = time.Time{}
		b.halfOpen = false
		b.probing = false
		return
	}
	if wasProbe {
		b.failures = threshold
		b.openedAt = httpFeatureNow()
		b.halfOpen = true
		b.probing = false
		return
	}
	b.failures++
	if b.failures >= threshold {
		b.openedAt = httpFeatureNow()
	}
}

func httpBreakerReleaseProbe(key string, wasProbe bool) {
	if !wasProbe {
		return
	}
	httpBreakerMu.Lock()
	if b := httpBreakers[key]; b != nil {
		b.probing = false
	}
	httpBreakerMu.Unlock()
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func isRetryableHTTPStatus(code int) bool {
	switch code {
	case http.StatusRequestTimeout, http.StatusTooManyRequests,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func httpRetryDelay(attempt int) time.Duration {
	base := httpFeatureRetry
	switch attempt {
	case 1:
		base = 200 * time.Millisecond
	case 2:
		base = 600 * time.Millisecond
	case 3:
		base = 1500 * time.Millisecond
	}
	jitter := 0.8 + httpFeatureRand()*0.4
	return time.Duration(float64(base) * jitter)
}

func sleepRetry(ctx context.Context, attempt int) error {
	delay := httpRetryDelay(attempt)
	GetMyLog().Info("HTTP 功能重试退避 wait=%.2fs", delay.Seconds())
	return httpFeatureSleep(ctx, delay)
}

func featureAuthType(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "none"
	}
	return value
}

func validateFeatureHTTPOptions(f *Feature) error {
	if f == nil || f.Kind != "http" {
		return nil
	}
	switch auth := featureAuthType(f.AuthType); auth {
	case "none", "bearer", "header", "hmac_sha256":
	default:
		return fmt.Errorf("HTTP 鉴权类型无效: %s", f.AuthType)
	}
	if f.TimeoutSeconds < 0 || f.TimeoutSeconds > 120 || (f.TimeoutSeconds > 0 && f.TimeoutSeconds < 5) {
		return fmt.Errorf("HTTP 超时需在 5-120 秒之间")
	}
	if f.MaxRetries < 0 || f.MaxRetries > 3 {
		return fmt.Errorf("HTTP 重试次数需在 0-3 之间")
	}
	return nil
}

func normalizeFeatureHTTPOptions(f *Feature) {
	if f == nil || f.Kind != "http" {
		return
	}
	f.AuthType = featureAuthType(f.AuthType)
	if f.TimeoutSeconds == 0 {
		f.TimeoutSeconds = httpFeatureDefaultTimeout
	}
	if strings.TrimSpace(f.AuthHeader) == "" {
		f.AuthHeader = "Authorization"
	} else {
		f.AuthHeader = strings.TrimSpace(f.AuthHeader)
	}
}

func httpFeatureSafeError(err error) string {
	if err == nil {
		return ""
	}
	return redactSecretText(err.Error())
}

func executeHTTPFeature(ctx context.Context, f *Feature, body map[string]any) ([]byte, error) {
	if f == nil {
		return nil, fmt.Errorf("HTTP 功能缺失")
	}
	if err := validateFeatureHTTPOptions(f); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	timeout := httpFeatureTimeout(f)
	secret := openSecret(f.AuthSecret)
	key := httpBreakerKey(f.Target)
	attempts := 1 + f.MaxRetries
	if attempts > httpFeatureMaxAttempts {
		attempts = httpFeatureMaxAttempts
	}
	var lastBody []byte
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return lastBody, err
		}
		allowed, probe, wait := httpBreakerAllow(key)
		if !allowed {
			msg := fmt.Sprintf("目标熔断中，%.0f 秒后重试", wait.Seconds())
			GetMyLog().Warn("HTTP 功能熔断 url=%s attempt=%d wait=%.1fs", auditURL(f.Target), attempt, wait.Seconds())
			if lastErr != nil {
				return lastBody, fmt.Errorf("%w（%s）", lastErr, msg)
			}
			return lastBody, errors.New(msg)
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, f.Target, bytes.NewReader(raw))
		if reqErr != nil {
			httpBreakerReleaseProbe(key, probe)
			return lastBody, reqErr
		}
		req.Header.Set("Content-Type", "application/json")
		applyHTTPFeatureAuth(req, f, secret, raw)
		resp, doErr := httpFeatureClient(timeout).Do(req)
		if doErr != nil {
			httpBreakerRecord(key, false, probe)
			lastErr = errors.New(httpFeatureSafeError(doErr))
			GetMyLog().Warn("HTTP 功能请求失败 url=%s attempt=%d/%d err=%s", auditURL(f.Target), attempt, attempts, lastErr.Error())
			if ctx.Err() != nil {
				return lastBody, ctx.Err()
			}
			if attempt < attempts {
				if err := sleepRetry(ctx, attempt); err != nil {
					return lastBody, err
				}
				continue
			}
			return lastBody, fmt.Errorf("HTTP 请求失败（已尝试 %d 次）: %w", attempts, lastErr)
		}
		bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, httpFeatureMaxBody))
		resp.Body.Close()
		lastBody = bodyBytes
		if readErr != nil {
			httpBreakerRecord(key, false, probe)
			lastErr = errors.New(httpFeatureSafeError(readErr))
			GetMyLog().Warn("HTTP 功能响应读取失败 url=%s attempt=%d/%d err=%s", auditURL(f.Target), attempt, attempts, lastErr.Error())
			if ctx.Err() != nil {
				return lastBody, ctx.Err()
			}
			if attempt < attempts {
				if err := sleepRetry(ctx, attempt); err != nil {
					return lastBody, err
				}
				continue
			}
			return lastBody, fmt.Errorf("HTTP 响应读取失败（已尝试 %d 次）: %w", attempts, lastErr)
		}
		if ctx.Err() != nil {
			httpBreakerRecord(key, false, probe)
			return lastBody, ctx.Err()
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			httpBreakerRecord(key, true, probe)
			GetMyLog().Info("HTTP 功能完成 url=%s attempt=%d/%d status=%d", auditURL(f.Target), attempt, attempts, resp.StatusCode)
			return bodyBytes, nil
		}
		breakerBreak := resp.StatusCode >= 500 || isRetryableHTTPStatus(resp.StatusCode)
		if breakerBreak {
			httpBreakerRecord(key, false, probe)
		} else {
			httpBreakerRecord(key, true, probe)
		}
		lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
		GetMyLog().Warn("HTTP 功能返回错误 url=%s attempt=%d/%d status=%d", auditURL(f.Target), attempt, attempts, resp.StatusCode)
		if isRetryableHTTPStatus(resp.StatusCode) && attempt < attempts {
			if err := sleepRetry(ctx, attempt); err != nil {
				return lastBody, err
			}
			continue
		}
		if breakerBreak && probe {
			httpBreakerRecord(key, false, true)
		}
		return bodyBytes, lastErr
	}
	if lastErr == nil {
		lastErr = errors.New("HTTP 请求失败")
	}
	return lastBody, lastErr
}

func applyHTTPFeatureAuth(req *http.Request, f *Feature, secret string, rawBody []byte) {
	auth := featureAuthType(f.AuthType)
	if auth == "none" || strings.TrimSpace(secret) == "" {
		return
	}
	secret = strings.TrimSpace(secret)
	switch auth {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+secret)
	case "header":
		header := strings.TrimSpace(f.AuthHeader)
		if header == "" {
			header = "Authorization"
		}
		req.Header.Set(header, secret)
	case "hmac_sha256":
		timestamp := strconv.FormatInt(httpFeatureNow().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(timestamp))
		_, _ = mac.Write([]byte("."))
		_, _ = mac.Write(rawBody)
		req.Header.Set("X-Relay-Timestamp", timestamp)
		req.Header.Set("X-Relay-Signature", hex.EncodeToString(mac.Sum(nil)))
	}
}
