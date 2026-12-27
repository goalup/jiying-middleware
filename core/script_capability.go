// script_capability.go: 脚本发送凭据、能力消费与控制台脚本发送接口。
package core

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	scriptSendTokenTTL = 30 * time.Second
	scriptSendMaxBody  = 1 << 20
)

// scriptSendCapability 绑定一次 Python 执行与唯一目标会话，令牌用完即失效。
type scriptSendCapability struct {
	convID    string
	replyTo   string
	expiresAt time.Time
	used      bool
}

var scriptSendCaps = struct {
	sync.Mutex
	items map[string]*scriptSendCapability
}{items: map[string]*scriptSendCapability{}}

var scriptSendNow = time.Now

func newScriptSendToken(convID, replyTo string) (string, time.Time, error) {
	if strings.TrimSpace(convID) == "" {
		return "", time.Time{}, nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	now := scriptSendNow()
	exp := now.Add(scriptSendTokenTTL)
	scriptSendCaps.Lock()
	scriptSendCaps.items[token] = &scriptSendCapability{convID: convID, replyTo: replyTo, expiresAt: exp}
	// 顺手清理过期项，避免异常退出脚本长期占用内存。
	for key, item := range scriptSendCaps.items {
		if item == nil || now.After(item.expiresAt) {
			delete(scriptSendCaps.items, key)
		}
	}
	scriptSendCaps.Unlock()
	return token, exp, nil
}

func revokeScriptSendToken(token string) {
	if token == "" {
		return
	}
	scriptSendCaps.Lock()
	delete(scriptSendCaps.items, token)
	scriptSendCaps.Unlock()
}

// takeScriptSendCapability 校验并消费令牌；错误信息不区分无效与已使用，避免探测。
func takeScriptSendCapability(token string) (*scriptSendCapability, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("缺少脚本令牌")
	}
	now := scriptSendNow()
	scriptSendCaps.Lock()
	defer scriptSendCaps.Unlock()
	var found *scriptSendCapability
	var matchedKey string
	for key, item := range scriptSendCaps.items {
		if item == nil {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(key)) == 1 {
			found = item
			matchedKey = key
		}
	}
	if found == nil || found.used || now.After(found.expiresAt) {
		if matchedKey != "" {
			delete(scriptSendCaps.items, matchedKey)
		}
		return nil, fmt.Errorf("脚本令牌无效、已使用或已过期")
	}
	found.used = true
	delete(scriptSendCaps.items, matchedKey)
	return found, nil
}

func resetScriptSendCapsForTest() {
	scriptSendCaps.Lock()
	scriptSendCaps.items = map[string]*scriptSendCapability{}
	scriptSendCaps.Unlock()
}

func registerScriptCapabilityAPI() {
	Server.POST("/internal/script/send", localOnly(), rejectBrowserContext(), scriptSendHandler)
}

// scriptSendOnce 供测试注入发送结果，避免依赖外部网络。
var scriptSendOnce func(ctx context.Context, conversationID, replyTo string, message map[string]any) (string, error)

func dispatchScriptMessage(ctx context.Context, conversationID, replyTo string, message map[string]any) (string, error) {
	if scriptSendOnce != nil {
		return scriptSendOnce(ctx, conversationID, replyTo, message)
	}
	return SendMediaToConv(ctx, conversationID, replyTo, message)
}

// rejectBrowserContext 阻止浏览器借用户会话从回环地址调用脚本能力端点。
func rejectBrowserContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader("Origin") != "" || c.GetHeader("Referer") != "" ||
			c.GetHeader("Sec-Fetch-Site") != "" || c.GetHeader("Sec-Fetch-Mode") != "" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 403, "message": "拒绝浏览器上下文请求"})
			return
		}
		c.Next()
	}
}

func scriptSendHandler(c *gin.Context) {
	if !strings.HasPrefix(c.GetHeader("Content-Type"), "application/json") {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"code": 415, "message": "Content-Type 必须为 application/json"})
		return
	}
	if c.Request.ContentLength > scriptSendMaxBody {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"code": 413, "message": "请求体过大"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, scriptSendMaxBody))
	if err != nil {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"code": 413, "message": "请求体过大"})
		return
	}
	capability, err := takeScriptSendCapability(c.GetHeader("X-Jiying-Script-Token"))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": 401, "message": err.Error()})
		return
	}
	var req struct {
		Type        string `json:"type"`
		Content     string `json:"content"`
		Text        string `json:"text"`
		URL         string `json:"url"`
		FileID      string `json:"file_id"`
		Name        string `json:"name"`
		Size        int64  `json:"size"`
		Caption     string `json:"caption"`
		CaptionType string `json:"caption_type"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求体不是合法 JSON"})
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Type))
	if kind == "" {
		kind = "text"
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	var message map[string]any
	switch kind {
	case "text":
		text := firstNonEmpty(req.Text, req.Content)
		if strings.TrimSpace(text) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "缺少文本内容"})
			return
		}
		message = map[string]any{"type": "text", "content": text}
	case "markdown":
		content := firstNonEmpty(req.Content, req.Text)
		if strings.TrimSpace(content) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "缺少 Markdown 内容"})
			return
		}
		message = MarkdownMessage(content)
	case "image":
		src := firstNonEmpty(req.URL, req.FileID)
		if src == "" {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "缺少 url 或 file_id"})
			return
		}
		message, err = buildImageMessage(ctx, capability.convID, src, req.Caption, req.CaptionType)
	case "file":
		src := firstNonEmpty(req.URL, req.FileID)
		if src == "" {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "缺少 url 或 file_id"})
			return
		}
		message, err = buildFileMessage(ctx, capability.convID, src, req.Name, req.Size)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "不支持的消息类型"})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if _, err := dispatchScriptMessage(ctx, capability.convID, capability.replyTo, message); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"code": 502, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
