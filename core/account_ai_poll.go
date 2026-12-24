package core

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type accountAIPollResult struct {
	Polled      int    `json:"polled"`
	Initialized int    `json:"initialized"`
	Checked     int    `json:"checked"`
	Fetched     int    `json:"fetched"`
	Matched     int    `json:"matched"`
	Replied     int    `json:"replied"`
	Skipped     int    `json:"skipped"`
	LastError   string `json:"last_error,omitempty"`
}

type accountAIStatus struct {
	Running                 bool                `json:"running"`
	Active                  bool                `json:"active"`
	AccountEmail            string              `json:"account_email"`
	LastPollAt              string              `json:"last_poll_at"`
	LastPollResult          accountAIPollResult `json:"last_poll_result"`
	LastError               string              `json:"last_error"`
	LastReplyAt             string              `json:"last_reply_at"`
	LastReplyConversationID string              `json:"last_reply_conversation_id"`
	TodayReplyCount         int                 `json:"today_reply_count"`
	TotalReplies            int64               `json:"total_replies"`
	PollIntervalSeconds     int                 `json:"poll_interval_seconds"`
	AppCooldownSeconds      int                 `json:"app_cooldown_seconds"`
	Enabled                 bool                `json:"enabled"`
	AccountChannelEnabled   bool                `json:"account_channel_enabled"`
	LoggedIn                bool                `json:"logged_in"`
}

var accountAIPoller = struct {
	mu           sync.Mutex
	roundMu      sync.Mutex
	started      bool
	stop         chan struct{}
	statusMu     sync.Mutex
	status       accountAIStatus
	lastLogError string
}{}

func accountAIPollResultError(err error) string {
	if err == nil {
		return ""
	}
	// 状态接口只暴露可读错误，不写入上游响应或消息正文。
	return redactSecretText(err.Error())
}

func accountAIStatusSnapshot() accountAIStatus {
	cfg := LoadAccountAIConfig()
	accountAIPoller.statusMu.Lock()
	status := accountAIPoller.status
	accountAIPoller.statusMu.Unlock()
	status.Running = accountAIPollerRunning()
	status.Active = accountChannelEnabled() && cfg.Enabled && userLoggedIn()
	status.Enabled = cfg.Enabled
	status.AccountChannelEnabled = accountChannelEnabled()
	status.LoggedIn = userLoggedIn()
	status.AccountEmail = UserSessionEmail()
	status.PollIntervalSeconds = int(accountAIPollInterval() / time.Second)
	status.AppCooldownSeconds = int(accountAIAppCooldown() / time.Second)
	return status
}

func accountAIPollerRunning() bool {
	accountAIPoller.mu.Lock()
	defer accountAIPoller.mu.Unlock()
	return accountAIPoller.started
}

func StartAccountAIPoller() {
	accountAIPoller.mu.Lock()
	if accountAIPoller.started {
		accountAIPoller.mu.Unlock()
		return
	}
	accountAIPoller.started = true
	accountAIPoller.stop = make(chan struct{})
	stop := accountAIPoller.stop
	accountAIPoller.mu.Unlock()
	go func() {
		ticker := time.NewTicker(accountAIPollInterval())
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				_, _ = runAccountAIPollOnce(context.Background())
			}
		}
	}()
}

func ResetAccountAIPollerForTest() {
	accountAIPoller.mu.Lock()
	if accountAIPoller.stop != nil {
		close(accountAIPoller.stop)
	}
	accountAIPoller.started = false
	accountAIPoller.stop = nil
	accountAIPoller.mu.Unlock()
	accountAIPoller.statusMu.Lock()
	accountAIPoller.status = accountAIStatus{}
	accountAIPoller.lastLogError = ""
	accountAIPoller.statusMu.Unlock()
	resetAccountAIStateCache()
}

// accountAIPollIdleState 记录预期的轮询跳过，不把关闭/未登录状态当成错误。
func accountAIPollIdleState(reason string) accountAIPollResult {
	accountAIPoller.statusMu.Lock()
	accountAIPoller.status.LastError = ""
	accountAIPoller.status.LastPollResult = accountAIPollResult{LastError: reason}
	accountAIPoller.statusMu.Unlock()
	return accountAIPollResult{LastError: reason}
}

func accountAIPollSkipState(reason string) accountAIPollResult {
	accountAIPoller.statusMu.Lock()
	accountAIPoller.status.LastPollAt = accountAINow().Format(time.RFC3339)
	accountAIPoller.status.LastError = reason
	accountAIPoller.status.LastPollResult = accountAIPollResult{LastError: reason}
	accountAIPoller.statusMu.Unlock()
	return accountAIPollResult{LastError: reason}
}

func runAccountAIPollOnce(ctx context.Context) (accountAIPollResult, error) {
	accountAIPoller.roundMu.Lock()
	defer accountAIPoller.roundMu.Unlock()
	cfg := LoadAccountAIConfig()
	if !accountChannelEnabled() {
		return accountAIPollIdleState("账号通道已停用"), fmt.Errorf("账号通道已停用")
	}
	if !cfg.Enabled {
		return accountAIPollIdleState("自动回复未启用"), fmt.Errorf("自动回复未启用")
	}
	email := strings.TrimSpace(UserSessionEmail())
	if !userLoggedIn() || email == "" {
		return accountAIPollIdleState("账号未登录"), fmt.Errorf("账号未登录")
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	selfID, err := accountAISelfUserID(callCtx)
	cancel()
	if err != nil {
		msg := accountAIPollResultError(err)
		return accountAIPollSkipState(msg), err
	}
	accountSessionValid := func() bool {
		return userLoggedIn() && accountEmailEqual(UserSessionEmail(), email)
	}
	callCtx, cancel = context.WithTimeout(ctx, 15*time.Second)
	convs, err := accountAIListConversations(callCtx)
	cancel()
	if err != nil {
		msg := accountAIPollResultError(err)
		accountAIPoller.statusMu.Lock()
		accountAIPoller.status.LastPollAt = accountAINow().Format(time.RFC3339)
		accountAIPoller.status.LastError = msg
		accountAIPoller.statusMu.Unlock()
		return accountAIPollResult{LastError: msg}, err
	}
	result := accountAIPollResult{Polled: 1}
	state := loadAccountAIAccountState(email)
	changed := false
	polledConvs := 0
	rememberIDs := make([]string, 0, len(convs))
	for _, conv := range convs {
		if validConversationID(conv.ID) {
			rememberIDs = append(rememberIDs, conv.ID)
		}
	}
	if len(rememberIDs) > 0 {
		rememberAccountConvs(rememberIDs)
	}
	for _, conv := range convs {
		if !accountSessionValid() {
			result.LastError = "账号会话已变化，已中止本轮"
			break
		}
		if !validConversationID(conv.ID) {
			result.Skipped++
			continue
		}
		ws, _ := accountAIConversationVisible(cfg, conv)
		if !ws {
			result.Skipped++
			continue
		}
		st := state.Convs[conv.ID]
		if _, ok := state.Convs[conv.ID]; !ok {
			st.LastSeq = conv.LastMessageSeq
			if st.LastSeq < 0 {
				st.LastSeq = 0
			}
			st.UpdatedAt = accountAINow().Format(time.RFC3339Nano)
			state.Convs[conv.ID] = st
			changed = true
			result.Initialized++
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(conv.Type))
		triggerSeq := conv.LastMessageSeq
		if kind == "group" {
			triggerSeq = conv.LastMentionedSeq
		}
		if triggerSeq <= st.LastSeq {
			result.Skipped++
			continue
		}
		polledConvs++
		msgCtx, msgCancel := context.WithTimeout(ctx, 15*time.Second)
		page, err := accountAIListMessages(msgCtx, conv.ID)
		msgCancel()
		if err != nil {
			msg := accountAIPollResultError(err)
			result.LastError = msg
			accountAIPoller.statusMu.Lock()
			accountAIPoller.status.LastError = msg
			accountAIPoller.statusMu.Unlock()
			continue
		}
		result.Fetched += len(page.Messages)
		if !accountSessionValid() {
			result.LastError = "账号会话已变化，已中止本轮"
			break
		}
		maxSeq := int64(0)
		for _, m := range page.Messages {
			if m.Seq > maxSeq {
				maxSeq = m.Seq
			}
		}
		if page.Page.NewestSeq > maxSeq {
			maxSeq = page.Page.NewestSeq
		}
		if page.Page.OldestSeq > 0 && st.LastSeq > 0 && page.Page.OldestSeq > st.LastSeq+1 {
			GetMyLog().Warn("账号 AI 消息窗口存在缺口 conv=%s last=%d oldest=%d", conv.ID, st.LastSeq, page.Page.OldestSeq)
		}
		if maxSeq < triggerSeq {
			maxSeq = triggerSeq
		}
		if !accountSessionValid() {
			result.LastError = "账号会话已变化，已中止本轮"
			break
		}
		ordered := append([]accountAIMessage(nil), page.Messages...)
		sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Seq < ordered[j].Seq })
		for _, msg := range ordered {
			if msg.Seq <= st.LastSeq || msg.Seq > maxSeq {
				continue
			}
			result.Checked++
			if !accountSessionValid() {
				result.LastError = "账号会话已变化，已中止本轮"
				break
			}
			prompt, ok := accountAIMatchingPrompt(cfg, conv, st, msg, selfID)
			if !ok {
				result.Skipped++
				st.LastSeq = msg.Seq
				changed = true
				continue
			}
			if kind == "app" {
				if st.LastReplyAt != "" {
					if at, err := time.Parse(time.RFC3339, st.LastReplyAt); err == nil && accountAINow().Sub(at) < accountAIAppCooldown() {
						result.Skipped++
						st.LastSeq = msg.Seq
						changed = true
						continue
					}
				}
				if st.LastReplyMsgID != "" && msg.ReplyToMessageID == st.LastReplyMsgID {
					result.Skipped++
					st.LastSeq = msg.Seq
					changed = true
					continue
				}
			}
			if !allowAccountAIReply(&st) {
				result.Skipped++
				st.LastSeq = msg.Seq
				changed = true
				continue
			}
			if !tryAcquireMsgExec() {
				GetMyLog().Warn("账号 AI 自动回复并发已满，跳过 conv=%s", conv.ID)
				result.Skipped++
				st.LastSeq = msg.Seq
				changed = true
				continue
			}
			runCtx, runCancel := context.WithTimeout(ctx, 3*time.Minute)
			out, err := accountAIAgentRunner(runCtx, conv.ID, msg.Sender.ID, prompt, msg.Seq, accountAgentContext{
				AccountEmail: email,
				SelfUserID:   selfID,
				TriggerSeq:   msg.Seq,
				TriggerID:    msg.ID,
			})
			runCancel()
			releaseMsgExec()
			if err != nil {
				result.LastError = accountAIPollResultError(err)
				accountAIPoller.statusMu.Lock()
				accountAIPoller.status.LastError = result.LastError
				accountAIPoller.statusMu.Unlock()
				st.LastSeq = msg.Seq
				changed = true
				continue
			}
			out = clampOutboundText(strings.TrimSpace(sanitizeAgentReply(out)))
			if out == "" {
				result.Skipped++
				st.LastSeq = msg.Seq
				changed = true
				continue
			}
			result.Matched++
			if !accountSessionValid() {
				result.LastError = "账号会话已变化，已中止本轮"
				st.LastSeq = msg.Seq
				changed = true
				break
			}
			sentID, sendErr := accountAISendMessage(ctx, conv.ID, msg.ID, map[string]any{"type": "markdown", "content": out})
			if sendErr != nil {
				sentID, sendErr = accountAISendMessage(ctx, conv.ID, msg.ID, map[string]any{"type": "text", "content": out})
			}
			if sendErr != nil {
				result.LastError = accountAIPollResultError(sendErr)
				accountAIPoller.statusMu.Lock()
				accountAIPoller.status.LastError = result.LastError
				accountAIPoller.statusMu.Unlock()
				st.LastSeq = msg.Seq
				changed = true
				continue
			}
			result.Replied++
			st.LastSeq = msg.Seq
			st.LastReplyAt = accountAINow().Format(time.RFC3339)
			st.LastReplyMsgID = sentID
			st.UpdatedAt = accountAINow().Format(time.RFC3339Nano)
			changed = true
			accountAIPoller.statusMu.Lock()
			accountAIPoller.status.LastReplyAt = st.LastReplyAt
			accountAIPoller.status.LastReplyConversationID = conv.ID
			accountAIPoller.status.TodayReplyCount++
			accountAIPoller.status.TotalReplies++
			accountAIPoller.statusMu.Unlock()
		}
		if !accountSessionValid() {
			result.LastError = "账号会话已变化，已中止本轮"
			break
		}
		if st.LastSeq < maxSeq {
			st.LastSeq = maxSeq
		}
		st.UpdatedAt = accountAINow().Format(time.RFC3339Nano)
		state.Convs[conv.ID] = st
		changed = true
	}
	if changed {
		if !accountSessionValid() {
			result.LastError = "账号会话已变化，已中止本轮"
		} else {
			result.Polled = polledConvs
			saveAccountAIAccountState(email, state)
		}
	} else {
		result.Polled = polledConvs
	}
	if result.LastError != "" && accountAIPoller.lastLogError != result.LastError {
		GetMyLog().Warn("账号 AI 轮询存在错误: %s", result.LastError)
		accountAIPoller.lastLogError = result.LastError
	} else if result.LastError == "" {
		accountAIPoller.lastLogError = ""
	}
	accountAIPoller.statusMu.Lock()
	accountAIPoller.status.LastPollAt = accountAINow().Format(time.RFC3339)
	accountAIPoller.status.LastError = result.LastError
	accountAIPoller.status.LastPollResult = result
	accountAIPoller.statusMu.Unlock()
	return result, nil
}

func accountAIMatchingPrompt(cfg AccountAIConfig, conv accountAIConversation, st accountAIConvState, msg accountAIMessage, selfID string) (string, bool) {
	if strings.TrimSpace(msg.RevokedAt) != "" || strings.TrimSpace(msg.Sender.ID) == "" {
		return "", false
	}
	if strings.TrimSpace(msg.Sender.ID) == strings.TrimSpace(selfID) {
		return "", false
	}
	kind := strings.ToLower(strings.TrimSpace(conv.Type))
	senderType := strings.ToLower(strings.TrimSpace(msg.Sender.Type))
	if kind == "app" {
		if senderType != "app" {
			return "", false
		}
	} else {
		if senderType != "user" {
			return "", false
		}
	}
	if kind != "group" {
		prompt, ok := accountAIMessageText(msg, selfID)
		return prompt, ok
	}
	if !strings.Contains(msg.Body.Content, accountAIMention(selfID)) {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(msg.Body.Type)) {
	case "text", "markdown":
	default:
		return "", false
	}
	prompt := stripAccountAIMention(msg.Body.Content, selfID)
	if prompt == "" {
		prompt = "有人@了你，请简短回应"
	}
	return prompt, true
}

func allowAccountAIReply(st *accountAIConvState) bool {
	cfg := LoadAccountAIConfig()
	now := accountAINow()
	today := now.Format("2006-01-02")
	minute := now.Format("2006-01-02T15:04")
	if st.Day != today {
		st.Day = today
		st.DayCount = 0
	}
	if st.BurstMinute != minute {
		st.BurstMinute = minute
		st.BurstCount = 0
	}
	if st.DayCount >= cfg.DailyLimitPerConversation || st.BurstCount >= cfg.BurstLimitPerMinute {
		return false
	}
	st.DayCount++
	st.BurstCount++
	return true
}
