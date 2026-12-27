// account_ai_api.go: 账号 AI 控制台 API：配置、白名单、会话与预览接口。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

func registerAccountAIAPI() {
	g := Server.Group("/jiying/api", requireLogin)
	g.GET("/account-ai/config", requireRole(RoleReadonly), accountAIAPIConfigGet)
	g.POST("/account-ai/config", requireRole(RoleMaster), requireConsoleSession, accountAIAPIConfigPost)
	g.GET("/account-ai/conversations", requireRole(RoleReadonly), accountAIAPIConversations)
	g.POST("/account-ai/poll", requireRole(RoleOps), accountAIAPollHandler)
	g.POST("/account-ai/preview", requireRole(RoleMaster), requireConsoleSession, accountAIAPIPreview)
}

func accountAIAPIConfigGet(c *gin.Context) {
	jiyingJSON(c, gin.H{
		"config": LoadAccountAIConfig(),
		"status": accountAIStatusSnapshot(),
	})
}

func accountAIAPIConfigPost(c *gin.Context) {
	base := LoadAccountAIConfig()
	cfg := base
	_ = c.Request.ParseForm()
	if c.Request.PostForm != nil {
		cfg.Enabled = accountAIFormBool(c, "enabled", base.Enabled)
		cfg.AllowAppConversations = accountAIFormBool(c, "allow_app_conversations", base.AllowAppConversations)
	}
	if raw, ok := c.GetPostForm("mode"); ok {
		cfg.Mode = strings.TrimSpace(raw)
	}
	if raw, ok := c.GetPostForm("prompt"); ok {
		cfg.Prompt = raw
	}
	if raw, ok := c.GetPostForm("whitelist"); ok {
		ids, err := parseAccountAIWhitelist(raw)
		if err != nil {
			jiyingErr(c, err.Error())
			return
		}
		cfg.Whitelist = ids
	}
	if raw, ok := c.GetPostForm("daily_limit_per_conversation"); ok && strings.TrimSpace(raw) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			jiyingErr(c, "每日上限必须是数字")
			return
		}
		cfg.DailyLimitPerConversation = n
	}
	if raw, ok := c.GetPostForm("burst_limit_per_minute"); ok && strings.TrimSpace(raw) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			jiyingErr(c, "每分钟上限必须是数字")
			return
		}
		cfg.BurstLimitPerMinute = n
	}
	saved, err := saveAccountAIConfig(cfg)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	SyncAccountAIPoller(saved.Enabled)
	detail := fmt.Sprintf("enabled=%v mode=%s whitelist=%d prompt_set=%v", saved.Enabled, saved.Mode, len(saved.Whitelist), saved.Prompt != "")
	RecordAudit(consoleUser(c), "account_ai.config", "config", detail, "成功")
	jiyingJSON(c, gin.H{
		"config": saved,
		"status": accountAIStatusSnapshot(),
	})
}

func accountAIFormBool(c *gin.Context, key string, fallback bool) bool {
	raw, ok := c.GetPostForm(key)
	if !ok {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off", "":
		return false
	default:
		return false
	}
}

func parseAccountAIWhitelist(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}, nil
	}
	var ids []string
	if strings.HasPrefix(raw, "[") {
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			return nil, fmt.Errorf("白名单格式不合法")
		}
	} else {
		ids = strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
		})
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if !validConversationID(id) {
			return nil, fmt.Errorf("白名单会话 ID 不合法")
		}
		seen[id] = true
		out = append(out, id)
		if len(out) > accountAIMaxWhitelist {
			return nil, fmt.Errorf("白名单最多 %d 个会话", accountAIMaxWhitelist)
		}
	}
	return out, nil
}

type accountAIConversationItem struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Type               string `json:"type"`
	MemberCount        int    `json:"member_count"`
	LastActiveAt       string `json:"last_active_at"`
	LastMessageAt      string `json:"last_message_at"`
	IsBuiltinAssistant bool   `json:"is_builtin_assistant"`
	Whitelisted        bool   `json:"whitelisted"`
	Eligible           bool   `json:"eligible"`
	Channel            string `json:"channel"`
	AppKnown           bool   `json:"app_known"`
	Note               string `json:"note"`
}

func accountAIAPIConversations(c *gin.Context) {
	if !accountChannelEnabled() {
		jiyingErr(c, "账号通道已停用")
		return
	}
	if !userLoggedIn() {
		jiyingErr(c, "账号未登录")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	convs, err := accountAIListConversations(ctx)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	cfg := LoadAccountAIConfig()
	white := make(map[string]bool, len(cfg.Whitelist))
	for _, id := range cfg.Whitelist {
		white[id] = true
	}
	items := make([]accountAIConversationItem, 0, len(convs))
	for _, conv := range convs {
		ok, note := accountAIConversationVisible(cfg, conv)
		route := ResolveConversationRoute(conv.ID)
		appOwned := route.Channel == conversationChannelApp
		if conv.IsBuiltinAssistant {
			ok, note = false, "内置助手不可用"
		}
		if ok && white[conv.ID] {
			note = ""
		}
		items = append(items, accountAIConversationItem{
			ID:                 conv.ID,
			Name:               conv.Name,
			Type:               conv.Type,
			MemberCount:        conv.MemberCount,
			LastActiveAt:       conv.LastActiveAt,
			LastMessageAt:      conv.LastMessageAt,
			IsBuiltinAssistant: conv.IsBuiltinAssistant,
			Whitelisted:        white[conv.ID] && !conv.IsBuiltinAssistant && !appOwned,
			Eligible:           ok,
			Channel:            route.Channel,
			AppKnown:           route.AppKnown,
			Note:               note,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].LastActiveAt > items[j].LastActiveAt
	})
	jiyingJSON(c, gin.H{"conversations": items})
}

func accountAIAPollHandler(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Minute)
	defer cancel()
	result, err := runAccountAIPollOnce(ctx)
	if err != nil {
		RecordAudit(consoleUser(c), "account_ai.poll", "config", result.LastError, "失败")
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "account_ai.poll", "config", "", "成功")
	jiyingJSON(c, result)
}

func accountAIAPIPreview(c *gin.Context) {
	_ = c.Request.ParseForm()
	text := strings.TrimSpace(c.PostForm("text"))
	if text == "" {
		jiyingErr(c, "预览文本不能为空")
		return
	}
	if utf8.RuneCountInString(text) > accountAIPreviewTextLimit {
		jiyingErr(c, fmt.Sprintf("预览文本最多 %d 字符", accountAIPreviewTextLimit))
		return
	}
	extra := LoadAccountAIConfig().Prompt
	if raw, ok := c.GetPostForm("prompt"); ok {
		extra = strings.TrimSpace(raw)
	}
	if utf8.RuneCountInString(extra) > accountAIPromptLimit {
		jiyingErr(c, fmt.Sprintf("补充提示最多 %d 字符", accountAIPromptLimit))
		return
	}
	if !LoadAgentConfig().ready() {
		RecordAudit(consoleUser(c), "account_ai.preview", "preview", "model_configured=false", "失败")
		jiyingErr(c, "模型未配置")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	reply, err := accountAIPreviewRunner(ctx, text, extra)
	if err != nil {
		RecordAudit(consoleUser(c), "account_ai.preview", "preview", "model_configured=true", "失败")
		jiyingErr(c, accountAIPreviewError(err))
		return
	}
	RecordAudit(consoleUser(c), "account_ai.preview", "preview", "model_configured=true", "成功")
	jiyingJSON(c, gin.H{"reply": reply})
}
