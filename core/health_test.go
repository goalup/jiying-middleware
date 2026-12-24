package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthzIsAnonymous(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	Server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz want 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("healthz body=%s", rec.Body.String())
	}
}

func TestMetricsIsAnonymousText(t *testing.T) {
	t.Setenv("JIYING_METRICS_TOKEN", "test-metrics-token")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer test-metrics-token")
	Server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics want 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"jiying_uptime_seconds", "jiying_tasks{status=", "jiying_channel_up{channel="} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics 缺少 %s:\n%s", want, body)
		}
	}
}

func TestReadyzReportsNotReadyWithoutStorage(t *testing.T) {
	t.Setenv("JIYING_METRICS_TOKEN", "test-metrics-token")
	prev := BucketApp
	BucketApp = nil
	defer func() { BucketApp = prev }()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	req.Header.Set("Authorization", "Bearer test-metrics-token")
	Server.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz without storage want 503, got %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestMetricsRequiresTokenByDefault(t *testing.T) {
	t.Setenv("JIYING_METRICS_TOKEN", "")
	prevBucket := BucketApp
	BucketApp = nil
	t.Cleanup(func() { BucketApp = prevBucket })

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	Server.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("metrics without token want 401, got %d", rec.Code)
	}
}

func TestMetricsRejectsWrongToken(t *testing.T) {
	t.Setenv("JIYING_METRICS_TOKEN", "expected-token")
	prevBucket := BucketApp
	BucketApp = nil
	t.Cleanup(func() { BucketApp = prevBucket })

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	Server.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("readyz wrong token want 401, got %d", rec.Code)
	}
}

func TestMetricsAllowAnonymousCompatibility(t *testing.T) {
	t.Setenv("JIYING_METRICS_ALLOW_ANONYMOUS", "true")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	Server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics allow anonymous want 200, got %d", rec.Code)
	}
}
