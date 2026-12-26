package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func setupScriptCapabilityRoutes(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	old := Server
	Server = gin.New()
	registerScriptCapabilityAPI()
	resetScriptSendCapsForTest()
	t.Cleanup(func() {
		Server = old
		resetScriptSendCapsForTest()
	})
}

func scriptSendRequest(t *testing.T, token, body, contentType, remote string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/internal/script/send", strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("X-Jiying-Script-Token", token)
	}
	for key, val := range headers {
		req.Header.Set(key, val)
	}
	if remote == "" {
		remote = "127.0.0.1:43210"
	}
	req.RemoteAddr = remote
	Server.ServeHTTP(rec, req)
	return rec
}

func TestScriptSendTokenIsSingleUseAndBoundToConversation(t *testing.T) {
	setupScriptCapabilityRoutes(t)
	oldSend := scriptSendOnce
	scriptSendOnce = func(_ context.Context, conversationID, replyTo string, message map[string]any) (string, error) {
		if conversationID != "conv-bound" || replyTo != "reply-bound" {
			t.Fatalf("发送目标被篡改: conv=%q reply=%q", conversationID, replyTo)
		}
		if message["type"] != "text" || message["content"] != "hello" {
			t.Fatalf("消息体错误: %+v", message)
		}
		return "m-1", nil
	}
	t.Cleanup(func() { scriptSendOnce = oldSend })

	token, expires, err := newScriptSendToken("conv-bound", "reply-bound")
	if err != nil || token == "" || time.Until(expires) > scriptSendTokenTTL+time.Second {
		t.Fatalf("token generation failed: token=%q expires=%v err=%v", token, expires, err)
	}
	t.Cleanup(func() { revokeScriptSendToken(token) })

	body := `{"type":"text","text":"hello"}`
	rec := scriptSendRequest(t, token, body, "application/json", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("首次发送应成功: %d %s", rec.Code, rec.Body.String())
	}
	rec = scriptSendRequest(t, token, body, "application/json", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("一次性令牌重放应拒绝: %d %s", rec.Code, rec.Body.String())
	}
}

func TestScriptSendRejectsInvalidExpiredAndNonLoopback(t *testing.T) {
	setupScriptCapabilityRoutes(t)
	body := `{"type":"text","text":"hello"}`

	rec := scriptSendRequest(t, "bad-token", body, "application/json", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("无效令牌应 401: %d", rec.Code)
	}

	token, _, err := newScriptSendToken("conv-expired", "")
	if err != nil {
		t.Fatal(err)
	}
	scriptSendCaps.Lock()
	if item := scriptSendCaps.items[token]; item != nil {
		item.expiresAt = time.Now().Add(-time.Second)
	}
	scriptSendCaps.Unlock()
	rec = scriptSendRequest(t, token, body, "application/json", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("过期令牌应 401: %d", rec.Code)
	}

	valid, _, err := newScriptSendToken("conv-remote", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { revokeScriptSendToken(valid) })
	rec = scriptSendRequest(t, valid, body, "application/json", "8.8.8.8:9999", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("非回环来源应 403: %d %s", rec.Code, rec.Body.String())
	}
}

func TestScriptSendRejectsBrowserAndOversizeBody(t *testing.T) {
	setupScriptCapabilityRoutes(t)
	newToken := func() string {
		token, _, err := newScriptSendToken("conv-browser", "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { revokeScriptSendToken(token) })
		return token
	}
	token := newToken()
	rec := scriptSendRequest(t, token, `{"type":"text","text":"hello"}`, "application/json", "", map[string]string{"Origin": "https://evil.example"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("浏览器上下文应 403: %d", rec.Code)
	}

	rec = scriptSendRequest(t, newToken(), `{"type":"text","text":"hello"}`, "text/plain", "", nil)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("非 JSON Content-Type 应 415: %d", rec.Code)
	}

	oversize := `{"type":"text","text":"` + strings.Repeat("x", scriptSendMaxBody) + `"}`
	rec = scriptSendRequest(t, newToken(), oversize, "application/json", "", nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限请求体应 413: %d %s", rec.Code, rec.Body.String())
	}
}

func TestScriptSendSupportsMarkdownImageFile(t *testing.T) {
	setupScriptCapabilityRoutes(t)
	oldSend := scriptSendOnce
	var calls int32
	scriptSendOnce = func(_ context.Context, conversationID, replyTo string, message map[string]any) (string, error) {
		atomic.AddInt32(&calls, 1)
		switch atomic.LoadInt32(&calls) {
		case 1:
			if message["type"] != "markdown" || message["content"] != "**hi**" {
				t.Fatalf("markdown 消息体错误: %+v", message)
			}
		case 2:
			if message["type"] != "image" || message["content"] != "https://cdn.example.com/a.png" {
				t.Fatalf("图片消息体错误: %+v", message)
			}
		case 3:
			if message["type"] != "file" || message["url"] != "https://cdn.example.com/a.pdf" {
				t.Fatalf("文件消息体错误: %+v", message)
			}
		}
		return "m-ok", nil
	}
	t.Cleanup(func() { scriptSendOnce = oldSend })

	for _, payload := range []string{
		`{"type":"markdown","content":"**hi**"}`,
		`{"type":"image","url":"https://cdn.example.com/a.png"}`,
		`{"type":"file","url":"https://cdn.example.com/a.pdf","name":"a.pdf","size":123}`,
	} {
		token, _, err := newScriptSendToken("conv-media", "")
		if err != nil {
			t.Fatal(err)
		}
		rec := scriptSendRequest(t, token, payload, "application/json", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("媒体发送失败 %s: %d %s", payload, rec.Code, rec.Body.String())
		}
	}
	if atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("期望 3 次发送，实际 %d", calls)
	}
}

func TestScriptSendResponseIsJSON(t *testing.T) {
	setupScriptCapabilityRoutes(t)
	token, _, err := newScriptSendToken("conv-json", "")
	if err != nil {
		t.Fatal(err)
	}
	oldSend := scriptSendOnce
	scriptSendOnce = func(context.Context, string, string, map[string]any) (string, error) { return "m", nil }
	t.Cleanup(func() { scriptSendOnce = oldSend })
	rec := scriptSendRequest(t, token, `{"type":"text","text":"ok"}`, "application/json; charset=utf-8", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("JSON 响应失败: %d %s", rec.Code, rec.Body.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil || parsed["ok"] != true {
		t.Fatalf("响应不是 {ok:true}: %s", rec.Body.String())
	}
}
