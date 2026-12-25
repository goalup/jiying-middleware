package core

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func metricsAuthGET(t *testing.T, path, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	Server.ServeHTTP(rec, req)
	return rec
}

func isolateMetricsAuth(t *testing.T) {
	t.Helper()
	prevBucket := BucketApp
	BucketApp = nil
	t.Cleanup(func() { BucketApp = prevBucket })
	t.Setenv("JIYING_METRICS_ALLOW_ANONYMOUS", "")
}

func TestMetricsPrimaryTokenOnly(t *testing.T) {
	isolateMetricsAuth(t)
	t.Setenv("JIYING_METRICS_TOKEN", "primary-token")
	t.Setenv("JIYING_METRICS_TOKEN_PREVIOUS", "")
	if rec := metricsAuthGET(t, "/metrics", "primary-token"); rec.Code != http.StatusOK {
		t.Fatalf("primary metrics want 200, got %d", rec.Code)
	}
	if rec := metricsAuthGET(t, "/readyz", "primary-token"); rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("primary readyz want 200/503, got %d", rec.Code)
	}
	if rec := metricsAuthGET(t, "/metrics", "wrong-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong metrics token want 401, got %d", rec.Code)
	}
	if rec := metricsAuthGET(t, "/readyz", "wrong-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong readyz token want 401, got %d", rec.Code)
	}
}

func TestMetricsPreviousTokensDuringRotation(t *testing.T) {
	isolateMetricsAuth(t)
	t.Setenv("JIYING_METRICS_TOKEN", "new-token")
	t.Setenv("JIYING_METRICS_TOKEN_PREVIOUS", " old-token-a , , old-token-b ")
	for _, token := range []string{"new-token", "old-token-a", "old-token-b"} {
		if rec := metricsAuthGET(t, "/metrics", token); rec.Code != http.StatusOK {
			t.Fatalf("metrics token %q want 200, got %d", token, rec.Code)
		}
		if rec := metricsAuthGET(t, "/readyz", token); rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("readyz token %q want 200/503, got %d", token, rec.Code)
		}
	}
	if rec := metricsAuthGET(t, "/metrics", "wrong-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong metrics token during rotation want 401, got %d", rec.Code)
	}
}

func TestMetricsPreviousOnlyWhenPrimaryEmpty(t *testing.T) {
	isolateMetricsAuth(t)
	t.Setenv("JIYING_METRICS_TOKEN", "")
	t.Setenv("JIYING_METRICS_TOKEN_PREVIOUS", "legacy-token")
	if rec := metricsAuthGET(t, "/metrics", "legacy-token"); rec.Code != http.StatusOK {
		t.Fatalf("previous-only metrics want 200, got %d", rec.Code)
	}
	if rec := metricsAuthGET(t, "/readyz", "legacy-token"); rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("previous-only readyz want 200/503, got %d", rec.Code)
	}
	if rec := metricsAuthGET(t, "/metrics", "wrong-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("previous-only wrong token want 401, got %d", rec.Code)
	}
}

func TestMetricsBothTokensEmptyUnauthorized(t *testing.T) {
	isolateMetricsAuth(t)
	t.Setenv("JIYING_METRICS_TOKEN", "")
	t.Setenv("JIYING_METRICS_TOKEN_PREVIOUS", " , , ")
	if rec := metricsAuthGET(t, "/metrics", "any-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("empty tokens metrics want 401, got %d", rec.Code)
	}
	if rec := metricsAuthGET(t, "/readyz", "any-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("empty tokens readyz want 401, got %d", rec.Code)
	}
}

func TestMetricsAnonymousStillBypassesRotation(t *testing.T) {
	isolateMetricsAuth(t)
	t.Setenv("JIYING_METRICS_ALLOW_ANONYMOUS", "true")
	t.Setenv("JIYING_METRICS_TOKEN", "")
	t.Setenv("JIYING_METRICS_TOKEN_PREVIOUS", "")
	if rec := metricsAuthGET(t, "/metrics", ""); rec.Code != http.StatusOK {
		t.Fatalf("anonymous metrics want 200, got %d", rec.Code)
	}
	if rec := metricsAuthGET(t, "/readyz", ""); rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("anonymous readyz want 200/503, got %d", rec.Code)
	}
}
