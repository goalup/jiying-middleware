package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	testAccountEmail  = "user@example.com"
	testAccountID     = "00000000-0000-0000-0000-000000000001"
	testDirectConvID  = "00000000-0000-0000-0000-000000000101"
	testGroupConvID   = "00000000-0000-0000-0000-000000000102"
	testAppConvID     = "00000000-0000-0000-0000-000000000103"
	testBuiltinConvID = "00000000-0000-0000-0000-000000000104"
)

func setupAccountAITest(t *testing.T, name string) {
	t.Helper()
	setupAppPoolBucket(t, name)
	resetAccountAIPollerForTestForAccountAI()
	t.Setenv("JIYING_ACCOUNT_ENABLED", "true")
	t.Setenv("JIYING_ACCOUNT_AI_POLL_INTERVAL_SECONDS", "3")
	t.Setenv("JIYING_ACCOUNT_AI_APP_COOLDOWN_SECONDS", "10")
	oldUserCall := accountAIUserCall
	oldSend := accountAISendMessage
	oldAgent := accountAIAgentRunner
	oldNow := accountAINow
	SetUserSession(testAccountEmail, "test-token")
	accountAINow = func() time.Time { return time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local) }
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		return "好的，已收到。", nil
	}
	t.Cleanup(func() {
		accountAIUserCall = oldUserCall
		accountAISendMessage = oldSend
		accountAIAgentRunner = oldAgent
		accountAINow = oldNow
		clearSessionSnapshot("")
		resetAccountAIPollerForTestForAccountAI()
		BucketApp.Delete(accountAIConfigKey)
		BucketApp.Delete(accountAIStateKey)
	})
}

func resetAccountAIPollerForTestForAccountAI() {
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

func saveTestAccountAIConfig(t *testing.T, cfg AccountAIConfig) AccountAIConfig {
	t.Helper()
	saved, err := saveAccountAIConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func writeTestAccountAIState(t *testing.T, email string, state accountAIAccountState) {
	t.Helper()
	saveAccountAIAccountState(email, state)
}

func accountAIJSONResponse(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": data})
}

func TestAccountAIConfigDefaultsAndValidation(t *testing.T) {
	setupAccountAITest(t, "account-ai-config")
	cfg := LoadAccountAIConfig()
	if cfg.Enabled || cfg.Mode != accountAIModeWhitelist || cfg.DailyLimitPerConversation != 40 || cfg.BurstLimitPerMinute != 12 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	saved, err := saveAccountAIConfig(AccountAIConfig{
		Enabled:                   true,
		Mode:                      " ALL_DIRECT ",
		Whitelist:                 []string{" " + testDirectConvID + " ", testDirectConvID, ""},
		Prompt:                    strings.Repeat("提", 10),
		DailyLimitPerConversation: 40,
		BurstLimitPerMinute:       12,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Enabled || saved.Mode != accountAIModeAllDirect || len(saved.Whitelist) != 1 {
		t.Fatalf("normalize mismatch: %+v", saved)
	}
	reloaded := LoadAccountAIConfig()
	if !reloaded.Enabled || reloaded.Whitelist[0] != testDirectConvID {
		t.Fatalf("persisted config mismatch: %+v", reloaded)
	}
	bad := []AccountAIConfig{
		{Mode: "unknown", DailyLimitPerConversation: 1, BurstLimitPerMinute: 1},
		{Mode: accountAIModeWhitelist, Whitelist: []string{"../bad"}, DailyLimitPerConversation: 1, BurstLimitPerMinute: 1},
		{Mode: accountAIModeWhitelist, DailyLimitPerConversation: 201, BurstLimitPerMinute: 1},
		{Mode: accountAIModeWhitelist, DailyLimitPerConversation: 1, BurstLimitPerMinute: 61},
		{Mode: accountAIModeWhitelist, Prompt: strings.Repeat("x", accountAIPromptLimit+1), DailyLimitPerConversation: 1, BurstLimitPerMinute: 1},
	}
	for _, item := range bad {
		if _, err := saveAccountAIConfig(item); err == nil {
			t.Fatalf("invalid config accepted: %+v", item)
		}
	}
}

func TestAccountAIConfigAPIAndAuditDoNotExposePrompt(t *testing.T) {
	setupAccountAITest(t, "account-ai-api")
	c, rec := newFormContext(http.MethodPost, "/jiying/api/account-ai/config", map[string]string{
		"enabled":                      "true",
		"mode":                         accountAIModeWhitelist,
		"whitelist":                    testDirectConvID + "," + testDirectConvID,
		"allow_app_conversations":      "false",
		"prompt":                       "secret prompt body",
		"daily_limit_per_conversation": "8",
		"burst_limit_per_minute":       "4",
	})
	c.Request = c.Request.WithContext(context.Background())
	c.Set(ctxAPIKeyUser, "admin")
	c.Set(ctxAPIKeyScope, RoleMaster)
	accountAIAPIConfigPost(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Config AccountAIConfig `json:"config"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != 200 || !resp.Data.Config.Enabled || len(resp.Data.Config.Whitelist) != 1 {
		t.Fatalf("unexpected response: %s", rec.Body.String())
	}
	foundAudit := false
	for _, entry := range ListAudit(20) {
		if entry.Action == "account_ai.config" {
			foundAudit = true
			if strings.Contains(entry.Detail, "secret prompt body") {
				t.Fatal("audit log must not contain prompt body")
			}
		}
	}
	if !foundAudit {
		t.Fatal("account_ai.config audit entry missing")
	}

	readCtx, readRec := newFormContext(http.MethodGet, "/jiying/api/account-ai/config", nil)
	accountAIAPIConfigGet(readCtx)
	if strings.Contains(readRec.Body.String(), "test-token") {
		t.Fatal("config API must not expose account token")
	}
}

func TestAccountAIPollInitializesWatermarkWithoutFetchingHistory(t *testing.T) {
	setupAccountAITest(t, "account-ai-init")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	var chats, messages int32
	accountAIUserCall = func(_ context.Context, method, path string, _ any) ([]byte, error) {
		switch {
		case method == http.MethodGet && path == "/api/client/me":
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		case method == http.MethodGet && path == "/api/client/conversations":
			atomic.AddInt32(&chats, 1)
			return []byte(`{"data":{"conversations":[{"id":"` + testDirectConvID + `","type":"direct","name":"Alice","last_message_seq":10}]}}`), nil
		case strings.Contains(path, "/messages"):
			atomic.AddInt32(&messages, 1)
			return []byte(`{"data":{"messages":[],"page":{"newest_seq":10}}}`), nil
		}
		t.Fatalf("unexpected call %s %s", method, path)
		return nil, nil
	}
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Initialized != 1 || result.Replied != 0 || atomic.LoadInt32(&messages) != 0 {
		t.Fatalf("first poll must only initialize: result=%+v messages=%d", result, messages)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 10 {
		t.Fatalf("watermark = %d, want 10", state.Convs[testDirectConvID].LastSeq)
	}
}

func TestAccountAIPollDirectRepliesOnceAndAdvancesWatermark(t *testing.T) {
	setupAccountAITest(t, "account-ai-direct")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 10},
	}})
	var agentCalls, sendCalls int32
	var gotPrompt, gotSender string
	var gotSeq int64
	var gotBody map[string]any
	var gotReplyTo string
	accountAIUserCall = func(_ context.Context, method, path string, _ any) ([]byte, error) {
		switch path {
		case "/api/client/me":
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		case "/api/client/conversations":
			return []byte(`{"data":{"conversations":[{"id":"` + testDirectConvID + `","type":"direct","name":"Alice","last_message_seq":11}]}}`), nil
		case "/api/client/conversations/" + testDirectConvID + "/messages":
			return []byte(`{"data":{"messages":[{"id":"m1","seq":11,"sender":{"id":"other-user","type":"user"},"body":{"type":"text","content":"你好"}}],"page":{"newest_seq":11,"oldest_seq":11}}}`), nil
		}
		t.Fatalf("unexpected call %s %s", method, path)
		return nil, nil
	}
	accountAIAgentRunner = func(_ context.Context, convID, senderID, prompt string, seq int64, _ accountAgentContext) (string, error) {
		atomic.AddInt32(&agentCalls, 1)
		gotPrompt, gotSender, gotSeq = prompt, senderID, seq
		return "收到", nil
	}
	accountAISendMessage = func(_ context.Context, convID, replyTo string, message map[string]any) (string, error) {
		atomic.AddInt32(&sendCalls, 1)
		gotReplyTo, gotBody = replyTo, message
		return "sent-1", nil
	}
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 1 || result.Matched != 1 || atomic.LoadInt32(&agentCalls) != 1 || atomic.LoadInt32(&sendCalls) != 1 {
		t.Fatalf("unexpected result: %+v agent=%d send=%d", result, agentCalls, sendCalls)
	}
	if gotPrompt != "你好" || gotSender != "other-user" || gotSeq != 11 || gotReplyTo != "m1" {
		t.Fatalf("agent/send inputs mismatch: prompt=%q sender=%q seq=%d replyTo=%q", gotPrompt, gotSender, gotSeq, gotReplyTo)
	}
	if gotBody["type"] != "markdown" || gotBody["content"] != "收到" {
		t.Fatalf("unexpected outbound body: %+v", gotBody)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 11 || state.Convs[testDirectConvID].LastReplyMsgID != "sent-1" {
		t.Fatalf("state not advanced: %+v", state.Convs[testDirectConvID])
	}
	_, _ = runAccountAIPollOnce(context.Background())
	if atomic.LoadInt32(&sendCalls) != 1 {
		t.Fatal("same message must not be replied twice")
	}
}

func TestAccountAIPollFiltersMessages(t *testing.T) {
	setupAccountAITest(t, "account-ai-filter")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeAllDirect, AllowAppConversations: true, Whitelist: []string{testAppConvID}})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID:  {LastSeq: 1},
		testBuiltinConvID: {LastSeq: 1},
	}})
	convs := []map[string]any{
		{"id": testDirectConvID, "type": "direct", "last_message_seq": 8},
		{"id": testBuiltinConvID, "type": "direct", "is_builtin_assistant": true, "last_message_seq": 8},
		{"id": "00000000-0000-0000-0000-000000000199", "type": "direct", "last_message_seq": 8},
		{"id": testAppConvID, "type": "app", "last_message_seq": 2},
		{"id": "00000000-0000-0000-0000-000000000198", "type": "image", "last_message_seq": 2},
	}
	accountAIUserCall = func(_ context.Context, method, path string, _ any) ([]byte, error) {
		switch path {
		case "/api/client/me":
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		case "/api/client/conversations":
			raw, _ := json.Marshal(map[string]any{"data": map[string]any{"conversations": convs}})
			return raw, nil
		case "/api/client/conversations/" + testDirectConvID + "/messages":
			return []byte(`{"data":{"messages":[
				{"id":"self","seq":2,"sender":{"id":"` + testAccountID + `","type":"user"},"body":{"type":"text","content":"mine"}},
				{"id":"sys","seq":3,"sender":{"id":"s","type":"system"},"body":{"type":"text","content":"system"}},
				{"id":"app","seq":4,"sender":{"id":"a","type":"app"},"body":{"type":"text","content":"app"}},
				{"id":"rev","seq":5,"revoked_at":"2026-12-24T10:00:00Z","sender":{"id":"u","type":"user"},"body":{"type":"text","content":"revoked"}},
				{"id":"empty","seq":6,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"  "}},
				{"id":"img","seq":7,"sender":{"id":"u","type":"user"},"body":{"type":"image","content":"url"}},
				{"id":"ok","seq":8,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"valid"}}
			],"page":{"newest_seq":8,"oldest_seq":2}}}`), nil
		case "/api/client/conversations/" + testBuiltinConvID + "/messages", "/api/client/conversations/00000000-0000-0000-0000-000000000199/messages":
			return nil, context.Canceled
		case "/api/client/conversations/" + testAppConvID + "/messages":
			return []byte(`{"data":{"messages":[{"id":"app-user","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"user in app"}}],"page":{"newest_seq":2}}}`), nil
		case "/api/client/conversations/00000000-0000-0000-0000-000000000198/messages":
			return nil, context.Canceled
		}
		t.Fatalf("unexpected call %s %s", method, path)
		return nil, nil
	}
	var prompts []string
	accountAIAgentRunner = func(_ context.Context, _ string, _ string, prompt string, _ int64, _ accountAgentContext) (string, error) {
		prompts = append(prompts, prompt)
		return "reply", nil
	}
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) { return "out", nil }
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 1 || len(prompts) != 1 || prompts[0] != "valid" {
		t.Fatalf("filtering failed: result=%+v prompts=%v", result, prompts)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 8 {
		t.Fatalf("direct watermark = %d, want 8", state.Convs[testDirectConvID].LastSeq)
	}
}

func TestAccountAIPollGroupRequiresExactMention(t *testing.T) {
	setupAccountAITest(t, "account-ai-group")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testGroupConvID}})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testGroupConvID: {LastSeq: 1},
	}})
	mention := accountAIMention(testAccountID)
	accountAIUserCall = func(_ context.Context, method, path string, _ any) ([]byte, error) {
		switch path {
		case "/api/client/me":
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		case "/api/client/conversations":
			return []byte(`{"data":{"conversations":[{"id":"` + testGroupConvID + `","type":"group","last_message_seq":4,"last_mentioned_seq":4}]}}`), nil
		case "/api/client/conversations/" + testGroupConvID + "/messages":
			raw, _ := json.Marshal(map[string]any{"data": map[string]any{"messages": []map[string]any{
				{"id": "m2", "seq": 2, "sender": map[string]any{"id": "u1", "type": "user"}, "body": map[string]any{"type": "text", "content": "without mention"}},
				{"id": "m3", "seq": 3, "sender": map[string]any{"id": "u1", "type": "user"}, "body": map[string]any{"type": "text", "content": mention}},
				{"id": "m4", "seq": 4, "sender": map[string]any{"id": "u1", "type": "user"}, "body": map[string]any{"type": "text", "content": "你好 " + mention + " 请回复"}},
			}, "page": map[string]any{"newest_seq": 4, "oldest_seq": 2}}})
			return raw, nil
		}
		t.Fatalf("unexpected call %s %s", method, path)
		return nil, nil
	}
	var prompts []string
	accountAIAgentRunner = func(_ context.Context, _ string, _ string, prompt string, _ int64, _ accountAgentContext) (string, error) {
		prompts = append(prompts, prompt)
		return "ok", nil
	}
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) { return "out", nil }
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 2 || len(prompts) != 2 || prompts[0] != "有人@了你，请简短回应" || strings.Contains(prompts[1], "{(@user/") || prompts[1] != "你好  请回复" {
		t.Fatalf("mention handling mismatch: result=%+v prompts=%#v", result, prompts)
	}
}

func TestAccountAIPollAppCooldownAndWatermark(t *testing.T) {
	setupAccountAITest(t, "account-ai-app")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testAppConvID}, AllowAppConversations: true, BurstLimitPerMinute: 60})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testAppConvID: {LastSeq: 1},
	}})
	var agentCalls int32
	currentSeq := int64(2)
	accountAIUserCall = func(_ context.Context, method, path string, _ any) ([]byte, error) {
		switch path {
		case "/api/client/me":
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		case "/api/client/conversations":
			raw, _ := json.Marshal(map[string]any{"data": map[string]any{"conversations": []map[string]any{{
				"id": testAppConvID, "type": "app", "last_message_seq": currentSeq,
			}}}})
			return raw, nil
		case "/api/client/conversations/" + testAppConvID + "/messages":
			raw, _ := json.Marshal(map[string]any{"data": map[string]any{"messages": []map[string]any{{
				"id": "app-msg", "seq": currentSeq, "sender": map[string]any{"id": "bot", "type": "app"},
				"body": map[string]any{"type": "text", "content": "ping"},
			}}, "page": map[string]any{"newest_seq": currentSeq}}})
			return raw, nil
		}
		t.Fatalf("unexpected call %s %s", method, path)
		return nil, nil
	}
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		atomic.AddInt32(&agentCalls, 1)
		return "pong", nil
	}
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) { return "reply-1", nil }
	if _, err := runAccountAIPollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&agentCalls) != 1 {
		t.Fatal("first app message should trigger")
	}
	currentSeq = 3
	accountAINow = func() time.Time { return time.Date(2026, 12, 24, 10, 0, 5, 0, time.Local) }
	if _, err := runAccountAIPollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&agentCalls) != 1 {
		t.Fatal("app message inside cooldown must be skipped")
	}
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testAppConvID].LastSeq != 3 {
		t.Fatalf("cooldown must advance watermark: %+v", state.Convs[testAppConvID])
	}
	accountAINow = func() time.Time { return time.Date(2026, 12, 24, 10, 0, 20, 0, time.Local) }
	currentSeq = 4
	if _, err := runAccountAIPollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&agentCalls) != 2 {
		t.Fatal("app message after cooldown should trigger")
	}
}

func TestAccountAIRateLimitsAdvanceWatermarkAndReset(t *testing.T) {
	setupAccountAITest(t, "account-ai-rate")
	saveTestAccountAIConfig(t, AccountAIConfig{
		Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID},
		DailyLimitPerConversation: 2, BurstLimitPerMinute: 1,
	})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	currentSeq := int64(2)
	accountAIUserCall = func(_ context.Context, _ string, path string, _ any) ([]byte, error) {
		switch path {
		case "/api/client/me":
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		case "/api/client/conversations":
			raw, _ := json.Marshal(map[string]any{"data": map[string]any{"conversations": []map[string]any{{
				"id": testDirectConvID, "type": "direct", "last_message_seq": currentSeq,
			}}}})
			return raw, nil
		case "/api/client/conversations/" + testDirectConvID + "/messages":
			raw, _ := json.Marshal(map[string]any{"data": map[string]any{"messages": []map[string]any{{
				"id": "m", "seq": currentSeq, "sender": map[string]any{"id": "u", "type": "user"},
				"body": map[string]any{"type": "text", "content": "hi"},
			}}, "page": map[string]any{"newest_seq": currentSeq}}})
			return raw, nil
		}
		t.Fatalf("unexpected path %s", path)
		return nil, nil
	}
	var agentCalls int32
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		atomic.AddInt32(&agentCalls, 1)
		return "ok", nil
	}
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) { return "out", nil }
	if _, err := runAccountAIPollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	currentSeq = 3
	if _, err := runAccountAIPollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&agentCalls) != 1 {
		t.Fatalf("burst limit should allow one reply, got %d", agentCalls)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 3 {
		t.Fatalf("rate-limited message must still advance watermark: %+v", state.Convs[testDirectConvID])
	}
	accountAINow = func() time.Time { return time.Date(2026, 12, 24, 10, 1, 0, 0, time.Local) }
	currentSeq = 4
	if _, err := runAccountAIPollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&agentCalls) != 2 {
		t.Fatalf("post-minute reply should trigger, got %d", agentCalls)
	}
	accountAINow = func() time.Time { return time.Date(2026, 12, 25, 10, 0, 0, 0, time.Local) }
	currentSeq = 5
	state = loadAccountAIAccountState(testAccountEmail)
	conv := state.Convs[testDirectConvID]
	conv.Day = "2026-12-24"
	conv.DayCount = 2
	state.Convs[testDirectConvID] = conv
	saveAccountAIAccountState(testAccountEmail, state)
	if _, err := runAccountAIPollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&agentCalls) != 3 {
		t.Fatalf("next day should reset daily limit, got %d", agentCalls)
	}
}

func TestAccountAIFailureAdvancesWatermarkWithoutSendingError(t *testing.T) {
	setupAccountAITest(t, "account-ai-failure")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	accountAIUserCall = func(_ context.Context, _ string, path string, _ any) ([]byte, error) {
		switch path {
		case "/api/client/me":
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		case "/api/client/conversations":
			return []byte(`{"data":{"conversations":[{"id":"` + testDirectConvID + `","type":"direct","last_message_seq":2}]}}`), nil
		case "/api/client/conversations/" + testDirectConvID + "/messages":
			return []byte(`{"data":{"messages":[{"id":"m1","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"hi"}}],"page":{"newest_seq":2}}}`), nil
		}
		return nil, context.Canceled
	}
	var sendCalls int32
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) {
		atomic.AddInt32(&sendCalls, 1)
		return "", nil
	}
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		return "", context.DeadlineExceeded
	}
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.LastError == "" || atomic.LoadInt32(&sendCalls) != 0 {
		t.Fatalf("agent failure must not send: result=%+v sends=%d", result, sendCalls)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 2 {
		t.Fatalf("failure must advance watermark: %+v", state.Convs[testDirectConvID])
	}
}

func TestAccountAIHistoryContextFromAccountAPI(t *testing.T) {
	setupAccountAITest(t, "account-ai-history")
	accountAIUserCall = func(_ context.Context, _ string, path string, _ any) ([]byte, error) {
		if path != "/api/client/conversations/"+testDirectConvID+"/messages" {
			t.Fatalf("unexpected history path %s", path)
		}
		return []byte(`{"data":{"messages":[
			{"id":"m1","seq":1,"sender":{"id":"` + testAccountID + `","type":"user"},"body":{"type":"text","content":"mine"}},
			{"id":"m2","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"other"},"reply_to_message_id":"m1"},
			{"id":"m3","seq":3,"sender":{"id":"s","type":"system"},"body":{"type":"text","content":"system"}},
			{"id":"m4","seq":4,"revoked_at":"x","sender":{"id":"u","type":"user"},"body":{"type":"text","content":"revoked"}},
			{"id":"m5","seq":5,"sender":{"id":"u","type":"user"},"body":{"type":"image","content":"img"}},
			{"id":"m6","seq":6,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"current"}}
		],"page":{"newest_seq":6}}}`), nil
	}
	msgs := accountAgentContextMessages(context.Background(), testDirectConvID, 6, "", accountAgentContext{
		SelfUserID: testAccountID, TriggerSeq: 6, TriggerID: "m6",
	})
	if len(msgs) != 2 || msgs[0].Role != "assistant" || msgs[0].Content != "mine" || msgs[1].Role != "user" || msgs[1].Content != "other" {
		t.Fatalf("unexpected history: %+v", msgs)
	}
}

func TestAccountAIPollSingleFlight(t *testing.T) {
	setupAccountAITest(t, "account-ai-singleflight")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	var entered int32
	gate := make(chan struct{})
	accountAIUserCall = func(ctx context.Context, _ string, path string, _ any) ([]byte, error) {
		if path == "/api/client/me" {
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		}
		if path == "/api/client/conversations" {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []byte(`{"data":{"conversations":[{"id":"` + testDirectConvID + `","type":"direct","last_message_seq":2}]}}`), nil
		}
		if strings.Contains(path, "/messages") {
			return []byte(`{"data":{"messages":[{"id":"m1","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"hi"}}],"page":{"newest_seq":2}}}`), nil
		}
		return nil, context.Canceled
	}
	var sendCalls int32
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		atomic.AddInt32(&entered, 1)
		return "ok", nil
	}
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) {
		atomic.AddInt32(&sendCalls, 1)
		return "sent", nil
	}
	var wg sync.WaitGroup
	results := make(chan accountAIPollResult, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(first bool) {
			defer wg.Done()
			if !first {
				time.Sleep(20 * time.Millisecond)
			}
			result, _ := runAccountAIPollOnce(context.Background())
			results <- result
		}(i == 0)
	}
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	close(results)
	if atomic.LoadInt32(&sendCalls) != 1 || atomic.LoadInt32(&entered) != 1 {
		t.Fatalf("single-flight violated: entered=%d sends=%d", entered, sendCalls)
	}
}

func TestAccountAIPollSkipsWhenDisabledOrLoggedOut(t *testing.T) {
	setupAccountAITest(t, "account-ai-disabled")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: false, Mode: accountAIModeWhitelist})
	accountAIUserCall = func(context.Context, string, string, any) ([]byte, error) {
		t.Fatal("disabled poller must not call upstream")
		return nil, nil
	}
	accountAIPoller.statusMu.Lock()
	accountAIPoller.status.LastPollAt = "2026-12-24T09:59:00Z"
	accountAIPoller.status.LastError = "旧错误"
	accountAIPoller.statusMu.Unlock()
	if _, err := runAccountAIPollOnce(context.Background()); err == nil || !strings.Contains(err.Error(), "未启用") {
		t.Fatalf("want disabled error, got %v", err)
	}
	status := accountAIStatusSnapshot()
	if status.LastError != "" || status.LastPollAt != "2026-12-24T09:59:00Z" {
		t.Fatalf("disabled poll must stay idle: %+v", status)
	}
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist})
	clearSessionSnapshot("")
	if _, err := runAccountAIPollOnce(context.Background()); err == nil || !strings.Contains(err.Error(), "未登录") {
		t.Fatalf("want logged-out error, got %v", err)
	}
	status = accountAIStatusSnapshot()
	if status.LastError != "" || status.LastPollAt != "2026-12-24T09:59:00Z" {
		t.Fatalf("logged-out poll must stay idle: %+v", status)
	}
}

func TestAccountAINilBucketDoesNotPanic(t *testing.T) {
	oldBucket := BucketApp
	BucketApp = nil
	t.Cleanup(func() { BucketApp = oldBucket })
	resetAccountAIStateCache()
	cfg := LoadAccountAIConfig()
	if cfg.Enabled || cfg.Mode != accountAIModeWhitelist || cfg.DailyLimitPerConversation != accountAIDailyDefault || cfg.BurstLimitPerMinute != accountAIBurstDefault {
		t.Fatalf("unexpected nil-bucket defaults: %+v", cfg)
	}
	if _, err := saveAccountAIConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if state := loadAccountAIAccountState(testAccountEmail); len(state.Convs) != 0 {
		t.Fatalf("unexpected nil-bucket state: %+v", state)
	}
	saveAccountAIAccountState(testAccountEmail, accountAIAccountState{})
}

func TestAccountAIConfigAPIRoles(t *testing.T) {
	setupAccountAITest(t, "account-ai-roles")
	run := func(scope, method, path, min string, handler func(*gin.Context)) *httptest.ResponseRecorder {
		c, rec := newFormContext(method, path, map[string]string{
			"enabled":                      "true",
			"mode":                         accountAIModeWhitelist,
			"whitelist":                    testDirectConvID,
			"daily_limit_per_conversation": "8",
			"burst_limit_per_minute":       "4",
		})
		c.Set(ctxAPIKeyUser, "user-1")
		c.Set(ctxAPIKeyScope, scope)
		requireRole(min)(c)
		if !c.IsAborted() {
			handler(c)
		}
		return rec
	}

	if rec := run(RoleReadonly, http.MethodGet, "/jiying/api/account-ai/config", RoleReadonly, accountAIAPIConfigGet); rec.Code != http.StatusOK {
		t.Fatalf("readonly GET should pass, got %d", rec.Code)
	}
	for _, tc := range []struct {
		scope   string
		method  string
		path    string
		min     string
		handler func(*gin.Context)
		want    int
	}{
		{RoleReadonly, http.MethodPost, "/jiying/api/account-ai/config", RoleMaster, accountAIAPIConfigPost, http.StatusForbidden},
		{RoleOps, http.MethodPost, "/jiying/api/account-ai/config", RoleMaster, accountAIAPIConfigPost, http.StatusForbidden},
		{RoleReadonly, http.MethodPost, "/jiying/api/account-ai/poll", RoleOps, accountAIAPollHandler, http.StatusForbidden},
		{RoleOps, http.MethodPost, "/jiying/api/account-ai/poll", RoleOps, accountAIAPollHandler, http.StatusOK},
		{RoleMaster, http.MethodPost, "/jiying/api/account-ai/config", RoleMaster, accountAIAPIConfigPost, http.StatusOK},
	} {
		rec := run(tc.scope, tc.method, tc.path, tc.min, tc.handler)
		if rec.Code != tc.want {
			t.Fatalf("scope=%s %s %s: status=%d want=%d body=%s", tc.scope, tc.method, tc.path, rec.Code, tc.want, rec.Body.String())
		}
	}
}
