package core

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func newCSRFTestServer() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(csrfProtection())
	r.POST("/write", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	return r
}

func TestCSRFRejectsCrossOriginBrowserWrite(t *testing.T) {
	r := newCSRFTestServer()
	req := httptest.NewRequest(http.MethodPost, "/write", strings.NewReader("x=1"))
	req.Host = "console.example"
	req.Header.Set("Origin", "https://attacker.example")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("跨站 Origin 应返回 403, got %d", rec.Code)
	}
}

func TestCSRFRejectsUntrustedHTTPOriginForHTTPSHost(t *testing.T) {
	r := newCSRFTestServer()
	req := httptest.NewRequest(http.MethodPost, "/write", strings.NewReader("x=1"))
	req.Host = "console.example"
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Origin", "http://console.example")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("HTTP Origin 不应与 HTTPS 请求视为同源, got %d", rec.Code)
	}
}

func TestCSRFAcceptsSameOriginBrowserWrite(t *testing.T) {
	r := newCSRFTestServer()
	req := httptest.NewRequest(http.MethodPost, "/write", strings.NewReader("x=1"))
	req.Host = "console.example"
	req.Header.Set("Origin", "http://console.example")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("同源 Origin 应放行, got %d", rec.Code)
	}
}

func TestCSRFAcceptsHeaderlessNonBrowserWrite(t *testing.T) {
	r := newCSRFTestServer()
	req := httptest.NewRequest(http.MethodPost, "/write", strings.NewReader("x=1"))
	req.Host = "console.example"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("无 Origin/Referer 应放行, got %d", rec.Code)
	}
}

func TestCSRFAcceptsAPIKeyWriteRegardlessOfOrigin(t *testing.T) {
	r := newCSRFTestServer()
	req := httptest.NewRequest(http.MethodPost, "/write", strings.NewReader("x=1"))
	req.Host = "console.example"
	req.Header.Set("Origin", "https://attacker.example")
	req.Header.Set("Authorization", "Bearer test-token")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("API Key 请求应放行, got %d", rec.Code)
	}
}
