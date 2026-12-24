package core

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func proxyTestContext(t *testing.T, remoteAddr string, headers map[string]string) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/submit", nil)
	c.Request.RemoteAddr = remoteAddr
	for k, v := range headers {
		c.Request.Header.Set(k, v)
	}
	return c
}

func TestClientIPIgnoresForwardedForFromUntrustedSource(t *testing.T) {
	t.Setenv("JIYING_TRUSTED_PROXIES", "127.0.0.1,::1")
	engine := gin.New()
	if err := engine.SetTrustedProxies(TrustedProxies()); err != nil {
		t.Fatal(err)
	}
	var got string
	engine.GET("/ip", func(c *gin.Context) { got = c.ClientIP() })
	req := httptest.NewRequest(http.MethodGet, "/ip", nil)
	req.RemoteAddr = "192.0.2.10:4000"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	engine.ServeHTTP(httptest.NewRecorder(), req)
	if got != "192.0.2.10" {
		t.Fatalf("untrusted forwarded for accepted: got %q", got)
	}
}

func TestClientIPTakesForwardedForFromTrustedProxy(t *testing.T) {
	t.Setenv("JIYING_TRUSTED_PROXIES", "127.0.0.1,::1")
	engine := gin.New()
	if err := engine.SetTrustedProxies(TrustedProxies()); err != nil {
		t.Fatal(err)
	}
	var got string
	engine.GET("/ip", func(c *gin.Context) { got = c.ClientIP() })
	req := httptest.NewRequest(http.MethodGet, "/ip", nil)
	req.RemoteAddr = "127.0.0.1:4000"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	engine.ServeHTTP(httptest.NewRecorder(), req)
	if got != "203.0.113.9" {
		t.Fatalf("trusted forwarded for rejected: got %q", got)
	}
}

func TestRequestIsHTTPSRequiresTrustedProxy(t *testing.T) {
	t.Setenv("JIYING_TRUSTED_PROXIES", "127.0.0.1,::1")
	if RequestIsHTTPS(proxyTestContext(t, "192.0.2.10:4000", map[string]string{"X-Forwarded-Proto": "https"})) {
		t.Fatal("不可信来源的 X-Forwarded-Proto 不应生效")
	}
	if !RequestIsHTTPS(proxyTestContext(t, "127.0.0.1:4000", map[string]string{"X-Forwarded-Proto": "https"})) {
		t.Fatal("可信代理的 X-Forwarded-Proto 应生效")
	}
}
