// proxy.go: 可信代理、同源判断、CSRF 保护与 HTTPS 转发识别。
package core

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

// IsTrustedProxy 报告 TCP 对端是否属于配置的可信代理。
func IsTrustedProxy(c *gin.Context) bool {
	if c == nil {
		return false
	}
	remote := net.ParseIP(strings.TrimSpace(c.RemoteIP()))
	if remote == nil {
		return false
	}
	for _, item := range TrustedProxies() {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if ip := net.ParseIP(item); ip != nil {
			if ip.Equal(remote) {
				return true
			}
			continue
		}
		if _, network, err := net.ParseCIDR(item); err == nil && network.Contains(remote) {
			return true
		}
	}
	return false
}

// RequestIsHTTPS 只在请求本身启用 TLS，或可信代理声明 X-Forwarded-Proto=https 时成立。
func RequestIsHTTPS(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	if c.Request.TLS != nil {
		return true
	}
	if !IsTrustedProxy(c) {
		return false
	}
	proto := strings.TrimSpace(c.GetHeader("X-Forwarded-Proto"))
	proto = strings.TrimSpace(strings.Split(proto, ",")[0])
	return strings.EqualFold(proto, "https")
}

// ConfigureTrustedProxies 把配置应用到 Gin；配置非法时失败关闭为仅信任回环代理。
func ConfigureTrustedProxies() {
	if Server == nil {
		return
	}
	if err := Server.SetTrustedProxies(TrustedProxies()); err != nil {
		GetMyLog().Warn("可信代理配置无效，回退为仅信任本机回环: %v", err)
		_ = Server.SetTrustedProxies([]string{"127.0.0.1", "::1"})
	}
}

// IsSameOriginRequest 判断浏览器来源是否与请求 Host 同源。
func IsSameOriginRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	source := strings.TrimSpace(r.Header.Get("Origin"))
	if source == "" {
		source = strings.TrimSpace(r.Header.Get("Referer"))
	}
	if source == "" {
		return true
	}
	u, err := parseOriginURL(source)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Host, strings.TrimSpace(r.Host)) {
		return false
	}
	expected := "http"
	if r.TLS != nil || (IsTrustedProxyForRequest(r) && forwardedHTTPS(r)) {
		expected = "https"
	}
	return strings.EqualFold(u.Scheme, expected)
}

// csrfProtection 对浏览器发起的写请求做同源校验。
// 无 Origin/Referer 的非浏览器客户端与携带 API Key 的请求不依赖 Cookie，放行。
// 登录、找回密码、本地管理接口已有更严格的专用校验，由各自中间件处理。
func csrfProtection() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
			c.Next()
			return
		}
		if csrfExemptPath(c.Request.URL.Path) {
			c.Next()
			return
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.GetHeader("Authorization"))), "bearer ") {
			c.Next()
			return
		}
		if !IsSameOriginRequest(c.Request) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 403, "message": "跨站请求被拒绝"})
			return
		}
		c.Next()
	}
}

func csrfExemptPath(path string) bool {
	switch path {
	case "/login", "/login/2fa", "/login/2fa/cancel", "/sendCode2", "/forgetPassword", "/logout", "/local/msg":
		return true
	}
	return false
}

func parseOriginURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, fmt.Errorf("invalid origin")
	}
	if strings.HasPrefix(raw, "//") {
		raw = "http:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid origin")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("invalid origin scheme")
	}
	return u, nil
}

func forwardedHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	return strings.EqualFold(proto, "https")
}

// IsTrustedProxyForRequest 是 IsTrustedProxy 的原生 HTTP 请求版本。
func IsTrustedProxyForRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	remote := net.ParseIP(strings.Trim(host, "[]"))
	if remote == nil {
		return false
	}
	for _, item := range TrustedProxies() {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if ip := net.ParseIP(item); ip != nil {
			if ip.Equal(remote) {
				return true
			}
			continue
		}
		if _, network, err := net.ParseCIDR(item); err == nil && network.Contains(remote) {
			return true
		}
	}
	return false
}
