// account_ai.go: 账号 AI 自动回复配置、会话状态与持久化模型。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	accountAIConfigKey        = "relay_account_ai_config"
	accountAIStateKey         = "relay_account_ai_state"
	accountAIModeWhitelist    = "whitelist"
	accountAIModeAllDirect    = "all_direct"
	accountAIMaxWhitelist     = 200
	accountAIPromptLimit      = 4000
	accountAIDailyDefault     = 40
	accountAIBurstDefault     = 12
	accountAIMaxConvsState    = 1000
	accountAIPreviewTextLimit = 1000
)

// AccountAIConfig 描述个人账号 AI 自动回复的受控配置。
type AccountAIConfig struct {
	Enabled                   bool     `json:"enabled"`
	Mode                      string   `json:"mode"`
	Whitelist                 []string `json:"whitelist"`
	AllowAppConversations     bool     `json:"allow_app_conversations"`
	Prompt                    string   `json:"prompt,omitempty"`
	DailyLimitPerConversation int      `json:"daily_limit_per_conversation"`
	BurstLimitPerMinute       int      `json:"burst_limit_per_minute"`
}

func defaultAccountAIConfig() AccountAIConfig {
	return AccountAIConfig{
		Mode:                      accountAIModeWhitelist,
		Whitelist:                 []string{},
		DailyLimitPerConversation: accountAIDailyDefault,
		BurstLimitPerMinute:       accountAIBurstDefault,
	}
}

func normalizeAccountAIConfig(cfg AccountAIConfig) (AccountAIConfig, error) {
	cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
	if cfg.Mode == "" {
		cfg.Mode = accountAIModeWhitelist
	}
	if cfg.Mode != accountAIModeWhitelist && cfg.Mode != accountAIModeAllDirect {
		return cfg, fmt.Errorf("回复范围不合法")
	}
	if cfg.DailyLimitPerConversation == 0 {
		cfg.DailyLimitPerConversation = accountAIDailyDefault
	}
	if cfg.BurstLimitPerMinute == 0 {
		cfg.BurstLimitPerMinute = accountAIBurstDefault
	}
	if cfg.DailyLimitPerConversation < 1 || cfg.DailyLimitPerConversation > 200 {
		return cfg, fmt.Errorf("每日上限必须在 1 到 200 之间")
	}
	if cfg.BurstLimitPerMinute < 1 || cfg.BurstLimitPerMinute > 60 {
		return cfg, fmt.Errorf("每分钟上限必须在 1 到 60 之间")
	}
	cfg.Prompt = strings.TrimSpace(cfg.Prompt)
	if len([]rune(cfg.Prompt)) > accountAIPromptLimit {
		return cfg, fmt.Errorf("补充提示最多 %d 字符", accountAIPromptLimit)
	}
	seen := make(map[string]bool, len(cfg.Whitelist))
	cleaned := make([]string, 0, len(cfg.Whitelist))
	for _, id := range cfg.Whitelist {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if !validConversationID(id) {
			return cfg, fmt.Errorf("白名单会话 ID 不合法")
		}
		seen[id] = true
		cleaned = append(cleaned, id)
		if len(cleaned) > accountAIMaxWhitelist {
			return cfg, fmt.Errorf("白名单最多 %d 个会话", accountAIMaxWhitelist)
		}
	}
	cfg.Whitelist = cleaned
	if cfg.Enabled && cfg.Mode == accountAIModeWhitelist && len(cfg.Whitelist) == 0 {
		return cfg, fmt.Errorf("开启前请至少选择一个白名单会话")
	}
	return cfg, nil
}

func LoadAccountAIConfig() AccountAIConfig {
	cfg := defaultAccountAIConfig()
	if BucketApp != nil {
		if raw := BucketApp.GetString(accountAIConfigKey); raw != "" {
			var stored AccountAIConfig
			if json.Unmarshal([]byte(raw), &stored) == nil {
				cfg = stored
			}
		}
	}
	normalized, err := normalizeAccountAIConfig(cfg)
	if err != nil {
		GetMyLog().Warn("个人账号 AI 配置无效，已回退默认关闭: %v", err)
		return defaultAccountAIConfig()
	}
	return normalized
}

func saveAccountAIConfig(cfg AccountAIConfig) (AccountAIConfig, error) {
	normalized, err := normalizeAccountAIConfig(cfg)
	if err != nil {
		return AccountAIConfig{}, err
	}
	for _, id := range normalized.Whitelist {
		if route := ResolveConversationRoute(id); route.Channel == conversationChannelApp {
			return AccountAIConfig{}, fmt.Errorf("白名单包含应用归属会话，账号 AI 只能回复纯账号会话: %s", id)
		}
	}
	if BucketApp == nil {
		return normalized, nil
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return AccountAIConfig{}, err
	}
	BucketApp.Set(accountAIConfigKey, string(raw))
	return normalized, nil
}

type accountAIConvState struct {
	LastSeq        int64  `json:"last_seq"`
	LastReplyAt    string `json:"last_reply_at"`
	LastReplyMsgID string `json:"last_reply_msg_id"`
	Day            string `json:"day"`
	DayCount       int    `json:"day_count"`
	BurstMinute    string `json:"burst_minute"`
	BurstCount     int    `json:"burst_count"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

type accountAIState struct {
	Version  int                              `json:"version"`
	Accounts map[string]accountAIAccountState `json:"accounts"`
}

type accountAIAccountState struct {
	Convs                   map[string]accountAIConvState `json:"convs"`
	TotalReplies            int64                         `json:"total_replies"`
	TodayReplyCount         int                           `json:"today_reply_count"`
	TodayDate               string                        `json:"today_date"`
	LastReplyAt             string                        `json:"last_reply_at"`
	LastReplyConversationID string                        `json:"last_reply_conversation_id"`
}

type accountAIStateStore struct {
	mu     sync.Mutex
	bucket string
	loaded bool
	state  accountAIState
}

var accountAIStateCache accountAIStateStore

func (s *accountAIStateStore) ensureLoadedLocked() {
	key := ""
	if BucketApp != nil {
		key = BucketApp.String()
	}
	if s.loaded && s.bucket == key {
		return
	}
	s.loaded = true
	s.bucket = key
	s.state = accountAIState{Version: 1, Accounts: map[string]accountAIAccountState{}}
	if BucketApp == nil {
		return
	}
	raw := BucketApp.GetString(accountAIStateKey)
	if raw == "" {
		return
	}
	var stored accountAIState
	if json.Unmarshal([]byte(raw), &stored) != nil {
		return
	}
	if stored.Accounts == nil {
		stored.Accounts = map[string]accountAIAccountState{}
	}
	for email, account := range stored.Accounts {
		if account.Convs == nil {
			account.Convs = map[string]accountAIConvState{}
		}
		stored.Accounts[email] = account
	}
	s.state = stored
}

func (s *accountAIStateStore) convLocked(email, convID string) accountAIConvState {
	account := s.state.Accounts[email]
	if account.Convs == nil {
		return accountAIConvState{}
	}
	return account.Convs[convID]
}

func (s *accountAIStateStore) saveLocked() {
	if BucketApp == nil {
		return
	}
	raw, err := json.Marshal(s.state)
	if err == nil {
		BucketApp.Set(accountAIStateKey, string(raw))
	}
}

func loadAccountAIAccountState(email string) accountAIAccountState {
	email = strings.TrimSpace(email)
	accountAIStateCache.mu.Lock()
	defer accountAIStateCache.mu.Unlock()
	accountAIStateCache.ensureLoadedLocked()
	account := accountAIStateCache.state.Accounts[email]
	out := accountAIAccountState{Convs: map[string]accountAIConvState{}}
	for k, v := range account.Convs {
		out.Convs[k] = v
	}
	out.TotalReplies = account.TotalReplies
	out.TodayReplyCount = account.TodayReplyCount
	out.TodayDate = account.TodayDate
	out.LastReplyAt = account.LastReplyAt
	out.LastReplyConversationID = account.LastReplyConversationID
	return out
}

func saveAccountAIAccountState(email string, state accountAIAccountState) {
	email = strings.TrimSpace(email)
	if email == "" {
		return
	}
	if state.Convs == nil {
		state.Convs = map[string]accountAIConvState{}
	}
	accountAIStateCache.mu.Lock()
	defer accountAIStateCache.mu.Unlock()
	accountAIStateCache.ensureLoadedLocked()
	// 限制每账号最多保留 1000 个会话，按最近更新时间淘汰最旧记录。
	for len(state.Convs) > accountAIMaxConvsState {
		oldestID := ""
		oldestAt := ""
		for id, item := range state.Convs {
			at := item.UpdatedAt
			if oldestID == "" || at < oldestAt {
				oldestID = id
				oldestAt = at
			}
		}
		if oldestID == "" {
			break
		}
		delete(state.Convs, oldestID)
	}
	accountAIStateCache.state.Version = 1
	if accountAIStateCache.state.Accounts == nil {
		accountAIStateCache.state.Accounts = map[string]accountAIAccountState{}
	}
	accountAIStateCache.state.Accounts[email] = state
	accountAIStateCache.saveLocked()
}

func resetAccountAIStateCache() {
	accountAIStateCache.mu.Lock()
	accountAIStateCache.loaded = false
	accountAIStateCache.bucket = ""
	accountAIStateCache.state = accountAIState{Version: 1, Accounts: map[string]accountAIAccountState{}}
	accountAIStateCache.mu.Unlock()
}

type accountAgentContext struct {
	AccountEmail string
	SelfUserID   string
	TriggerSeq   int64
	TriggerID    string
}

const accountAIFixedSafetyPrompt = "你正在以账号主人的个人账号自动回复。不要冒充本人作出承诺、转账、授权、签署或泄露隐私信息；不确定时明确说明不确定，并建议对方直接联系本人确认。"

func accountAgentSystemPrompt(extra string) string {
	parts := make([]string, 0, 2)
	if extra = strings.TrimSpace(extra); extra != "" {
		parts = append(parts, extra)
	}
	parts = append(parts, accountAIFixedSafetyPrompt)
	return strings.Join(parts, "\n\n")
}

type accountAIConversation struct {
	ID                 string          `json:"id"`
	Type               string          `json:"type"`
	Name               string          `json:"name"`
	MemberCount        int             `json:"member_count"`
	LastActiveAt       string          `json:"last_active_at"`
	LastMessageAt      string          `json:"last_message_at"`
	LastMessageSeq     int64           `json:"last_message_seq"`
	LastReadSeq        int64           `json:"last_read_seq"`
	LastMentionedSeq   int64           `json:"last_mentioned_seq"`
	UnreadCount        int             `json:"unread_count"`
	LastMessageID      string          `json:"last_message_id"`
	LastMessageSender  json.RawMessage `json:"last_message_sender"`
	IsBuiltinAssistant bool            `json:"is_builtin_assistant"`
	CreatedByAppID     string          `json:"created_by_app_id"`
}

type accountAIMessage struct {
	ID     string `json:"id"`
	Seq    int64  `json:"seq"`
	Sender struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	} `json:"sender"`
	CreatedAt string `json:"created_at"`
	Body      struct {
		Type    string `json:"type"`
		Content string `json:"content"`
	} `json:"body"`
	ReplyToMessageID string `json:"reply_to_message_id"`
	RevokedAt        string `json:"revoked_at"`
}

type accountAIMessagePage struct {
	Messages []accountAIMessage `json:"messages"`
	Page     struct {
		NewestSeq     int64 `json:"newest_seq"`
		OldestSeq     int64 `json:"oldest_seq"`
		HasMoreAfter  bool  `json:"has_more_after"`
		HasMoreBefore bool  `json:"has_more_before"`
		Limit         int   `json:"limit"`
	} `json:"page"`
}

var (
	accountAIUserCall      = UserCall
	accountAISendMessage   = SendMessageAsUser
	accountAIAgentRunner   = runAccountAIAgent
	accountAINow           = time.Now
	accountAIPreviewRunner = runAccountAIPreview
)

func runAccountAIAgent(ctx context.Context, convID, senderUserID, prompt string, seq int64, info accountAgentContext) (string, error) {
	cfg := LoadAgentConfig()
	if !cfg.ready() {
		return "", fmt.Errorf("Agent 未配置：请设置 USER_LLM_BASE_URL / USER_LLM_API_KEY / USER_LLM_MODEL")
	}
	if utf8.RuneCountInString(prompt) > agentMaxPromptRunes {
		return "", fmt.Errorf("输入过长，最多 %d 字符", agentMaxPromptRunes)
	}
	accountCfg := LoadAccountAIConfig()
	msgs := make([]chatMessage, 0, cfg.MaxHistory+3)
	msgs = append(msgs, chatMessage{Role: "system", Content: accountAgentSystemPrompt(accountCfg.Prompt)})
	remaining := cfg.MaxContextBytes - agentMessagesBytes(msgs) - len(prompt)
	if remaining < 0 {
		return "", fmt.Errorf("上下文预算不足，请缩短系统提示或输入")
	}
	history := accountAgentContextMessages(ctx, convID, seq, info)
	msgs = append(msgs, trimAgentHistory(history, remaining)...)
	msgs = append(msgs, chatMessage{Role: "user", Content: prompt})
	if agentMessagesBytes(msgs) > cfg.MaxContextBytes {
		return "", fmt.Errorf("上下文超过预算，请缩短输入")
	}
	runtime := newAgentRuntime(cfg)
	resp, err := runtime.Complete(ctx, msgs, nil, "")
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("模型无响应")
	}
	return sanitizeAgentReply(resp.Choices[0].Message.Content), nil
}

func runAccountAIPreview(ctx context.Context, text, extraPrompt string) (string, error) {
	cfg := LoadAgentConfig()
	if !cfg.ready() {
		return "", fmt.Errorf("模型未配置")
	}
	msgs := []chatMessage{
		{Role: "system", Content: accountAgentSystemPrompt(extraPrompt)},
		{Role: "user", Content: text},
	}
	if agentMessagesBytes(msgs) > cfg.MaxContextBytes {
		return "", fmt.Errorf("上下文超过预算，请缩短输入")
	}
	runtime := newAgentRuntime(cfg)
	resp, err := runtime.Complete(ctx, msgs, nil, "")
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("模型无响应")
	}
	return sanitizeAgentReply(resp.Choices[0].Message.Content), nil
}

func accountAIPreviewError(err error) string {
	if err == nil {
		return "预览失败"
	}
	msg := redactSecretText(err.Error())
	if u := strings.TrimRight(strings.TrimSpace(LoadAgentConfig().BaseURL), "/"); len(u) >= 8 {
		msg = strings.ReplaceAll(msg, u, "***")
	}
	if msg == "" {
		return "预览失败"
	}
	return msg
}

var accountAIPollIntervalFn = func() time.Duration {
	sec := envInt("JIYING_ACCOUNT_AI_POLL_INTERVAL_SECONDS", 8)
	sec = clampInt(sec, 3, 120)
	return time.Duration(sec) * time.Second
}

func accountAIPollInterval() time.Duration {
	return accountAIPollIntervalFn()
}

func accountAIAppCooldown() time.Duration {
	sec := envInt("JIYING_ACCOUNT_AI_APP_COOLDOWN_SECONDS", 60)
	sec = clampInt(sec, 10, 600)
	return time.Duration(sec) * time.Second
}

func accountAISelfUserID(ctx context.Context) (string, error) {
	raw, err := accountAIUserCall(ctx, http.MethodGet, "/api/client/me", nil)
	if err != nil {
		return "", err
	}
	profile := parseAccountProfile(raw)
	if strings.TrimSpace(profile.ID) == "" {
		return "", fmt.Errorf("账号资料缺少用户 ID")
	}
	return strings.TrimSpace(profile.ID), nil
}

func accountAIListConversations(ctx context.Context) ([]accountAIConversation, error) {
	raw, err := accountAIUserCall(ctx, http.MethodGet, "/api/client/conversations", nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Data struct {
			Conversations []accountAIConversation `json:"conversations"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("会话列表解析失败")
	}
	return parsed.Data.Conversations, nil
}

func accountAIListMessages(ctx context.Context, convID string) (accountAIMessagePage, error) {
	raw, err := accountAIUserCall(ctx, http.MethodGet, "/api/client/conversations/"+convID+"/messages", nil)
	if err != nil {
		return accountAIMessagePage{}, err
	}
	var parsed struct {
		Data accountAIMessagePage `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return accountAIMessagePage{}, fmt.Errorf("会话消息解析失败")
	}
	return parsed.Data, nil
}

func accountAIMention(selfUserID string) string {
	return "{(@user/" + strings.TrimSpace(selfUserID) + ")}"
}

func stripAccountAIMention(text, selfUserID string) string {
	if strings.TrimSpace(selfUserID) == "" {
		return strings.TrimSpace(text)
	}
	return strings.TrimSpace(strings.ReplaceAll(text, accountAIMention(selfUserID), ""))
}

func accountAIMessageText(msg accountAIMessage, selfUserID string) (string, bool) {
	if strings.TrimSpace(msg.RevokedAt) != "" {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(msg.Body.Type)) {
	case "text", "markdown":
	default:
		return "", false
	}
	content := stripAccountAIMention(msg.Body.Content, selfUserID)
	if content == "" {
		return "", false
	}
	return content, true
}

func accountAIHistoryMessages(page accountAIMessagePage, selfUserID string, triggerSeq int64, triggerID string, maxHistory int) []chatMessage {
	if maxHistory <= 0 {
		maxHistory = 12
	}
	msgs := make([]chatMessage, 0, len(page.Messages))
	for _, item := range page.Messages {
		if item.Seq == triggerSeq || (triggerID != "" && item.ID == triggerID) {
			continue
		}
		if strings.TrimSpace(item.Sender.ID) == "" {
			continue
		}
		senderType := strings.ToLower(strings.TrimSpace(item.Sender.Type))
		if senderType == "system" || senderType == "system_event" {
			continue
		}
		text, ok := accountAIMessageText(item, selfUserID)
		if !ok {
			continue
		}
		role := "user"
		if strings.TrimSpace(item.Sender.ID) != "" && strings.TrimSpace(item.Sender.ID) == strings.TrimSpace(selfUserID) {
			role = "assistant"
		}
		msgs = append(msgs, chatMessage{Role: role, Content: text})
	}
	if len(msgs) > maxHistory {
		msgs = msgs[len(msgs)-maxHistory:]
	}
	return msgs
}

func accountAgentContextMessages(ctx context.Context, convID string, seq int64, info accountAgentContext) []chatMessage {
	if info.SelfUserID == "" {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	page, err := accountAIListMessages(callCtx, convID)
	if err != nil {
		GetMyLog().Warn("账号 Agent 历史读取失败 conv=%s: %v", convID, err)
		if h := getAgentHistory(convID); len(h) > 0 {
			return h
		}
		return nil
	}
	return accountAIHistoryMessages(page, info.SelfUserID, info.TriggerSeq, info.TriggerID, LoadAgentConfig().MaxHistory)
}

func accountAIConversationVisible(cfg AccountAIConfig, conv accountAIConversation) (bool, string) {
	if conv.IsBuiltinAssistant {
		return false, "内置助手不可用"
	}
	if !validConversationID(conv.ID) {
		return false, "会话 ID 无效"
	}
	if route := ResolveConversationRoute(conv.ID); route.Channel == conversationChannelApp {
		return false, "应用归属会话不能由账号 AI 回复"
	}
	kind := strings.ToLower(strings.TrimSpace(conv.Type))
	if kind != "direct" && kind != "group" && kind != "app" {
		return false, "会话类型不支持"
	}
	whitelisted := false
	for _, id := range cfg.Whitelist {
		if id == conv.ID {
			whitelisted = true
			break
		}
	}
	if kind == "app" {
		return false, "账号 AI 仅回复纯账号会话"
	}
	if kind == "group" {
		if cfg.Mode == accountAIModeWhitelist && !whitelisted {
			return false, "群聊未加入白名单"
		}
		return true, ""
	}
	if cfg.Mode == accountAIModeWhitelist && !whitelisted {
		return false, "私聊未加入白名单"
	}
	return true, ""
}
