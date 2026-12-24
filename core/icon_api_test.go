package core

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestIconProxyRejectsPrivateDestination(t *testing.T) {
	resetIconCache()
	t.Cleanup(resetIconCache)
	prev := iconServiceBase
	iconServiceBase = "http://127.0.0.1:9/icon"
	t.Cleanup(func() { iconServiceBase = prev })
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/jiying/api/icon?msg=test&n=1", nil)
	iconProxy(c)
	if !strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Fatalf("private target should be rejected: %s", rec.Body.String())
	}
}

func TestIconProxyUsesSafeOutboundClient(t *testing.T) {
	resetIconCache()
	t.Cleanup(resetIconCache)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "Relay/1.0" {
			t.Errorf("unexpected user agent: %q", r.Header.Get("User-Agent"))
		}
		_, _ = io.WriteString(w, "icon-bytes")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	prevBase, prevClient := iconServiceBase, iconServiceHTTPClient
	iconServiceBase = srv.URL + "/icon"
	iconServiceHTTPClient = safeOutboundHTTPClient(5 * time.Second)
	t.Cleanup(func() {
		iconServiceBase = prevBase
		iconServiceHTTPClient = prevClient
	})

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/jiying/api/icon?msg=test", nil)
	iconProxy(c)
	if rec.Code != http.StatusOK || rec.Body.String() != "icon-bytes" {
		t.Fatalf("unexpected icon response: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("unexpected content type: %q", ct)
	}
}

func TestIconProxyDefaultClientAvoidsEnvironmentProxy(t *testing.T) {
	// 该客户端不应继承 http.DefaultTransport 的环境代理解析。
	if iconServiceHTTPClient.Transport == http.DefaultTransport {
		t.Fatal("icon proxy must use dedicated transport")
	}
	if os.Getenv("JIYING_ALLOW_PRIVATE_HOSTS") == "1" {
		t.Log("private outbound access is explicitly enabled")
	}
}
