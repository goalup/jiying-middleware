package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAccountAIEnableRequiresWhitelist(t *testing.T) {
	setupAccountAITest(t, "account-ai-w7-whitelist")
	_, err := saveAccountAIConfig(AccountAIConfig{
		Enabled: true, Mode: accountAIModeWhitelist, DailyLimitPerConversation: 1, BurstLimitPerMinute: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "开启前请至少选择一个白名单会话") {
		t.Fatalf("enabled whitelist without sessions must fail, got %v", err)
	}
	saved, err := saveAccountAIConfig(AccountAIConfig{
		Enabled: false, Mode: accountAIModeWhitelist, DailyLimitPerConversation: 1, BurstLimitPerMinute: 1,
	})
	if err != nil || saved.Enabled || len(saved.Whitelist) != 0 {
		t.Fatalf("disabled empty whitelist should save: %+v %v", saved, err)
	}
	saved, err = saveAccountAIConfig(AccountAIConfig{
		Enabled: true, Mode: accountAIModeAllDirect, DailyLimitPerConversation: 1, BurstLimitPerMinute: 1,
	})
	if err != nil || !saved.Enabled || saved.Mode != accountAIModeAllDirect {
		t.Fatalf("all_direct enabled without whitelist should save: %+v %v", saved, err)
	}
	saved, err = saveAccountAIConfig(AccountAIConfig{
		Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID},
		DailyLimitPerConversation: 1, BurstLimitPerMinute: 1,
	})
	if err != nil || !saved.Enabled || len(saved.Whitelist) != 1 {
		t.Fatalf("enabled whitelist with a session should save: %+v %v", saved, err)
	}
}

func TestAccountAIStatusReportsModelConfigured(t *testing.T) {
	setupAccountAITest(t, "account-ai-w7-model-flag")
	status := accountAIStatusSnapshot()
	if status.ModelConfigured {
		t.Fatalf("default agent config should not be ready: %+v", status)
	}
	SaveAgentConfig(AgentConfig{Enabled: true, BaseURL: "https://llm.example.invalid/v1", APIKey: "sk-wave7-secret-key", Model: "demo-model"})
	status = accountAIStatusSnapshot()
	if !status.ModelConfigured || status.Model != "demo-model" {
		t.Fatalf("configured model should set flag: %+v", status)
	}
	raw, _ := json.Marshal(status)
	body := string(raw)
	if strings.Contains(body, "sk-wave7-secret-key") || strings.Contains(body, "llm.example.invalid") {
		t.Fatalf("status leaked model config values: %s", body)
	}
}

func TestAccountAIPreviewUsesUnsavedPromptWithoutSendOrHistory(t *testing.T) {
	setupAccountAITest(t, "account-ai-w7-preview")
	saveTestAccountAIConfig(t, AccountAIConfig{
		Enabled: false, Mode: accountAIModeWhitelist, Prompt: "SAVED_PROMPT_SENTINEL",
		DailyLimitPerConversation: 1, BurstLimitPerMinute: 1,
	})
	SaveAgentConfig(AgentConfig{Enabled: true, BaseURL: "https://llm.example.invalid/v1", APIKey: "sk-wave7-secret-key", Model: "demo-model"})
	var userCalls, sends int32
	accountAIUserCall = func(context.Context, string, string, any) ([]byte, error) {
		atomic.AddInt32(&userCalls, 1)
		t.Fatal("preview must not call account HTTP")
		return nil, nil
	}
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) {
		atomic.AddInt32(&sends, 1)
		t.Fatal("preview must not send")
		return "", nil
	}
	before := loadAccountAIAccountState(testAccountEmail)
	var gotText, gotPrompt string
	accountAIPreviewRunner = func(_ context.Context, text, prompt string) (string, error) {
		gotText, gotPrompt = text, prompt
		return "预览回复正文", nil
	}
	c, rec := newFormContext(http.MethodPost, "/jiying/api/account-ai/preview", map[string]string{
		"text":   "  你好，在吗？  ",
		"prompt": "UNSAVED_PROMPT_SENTINEL",
	})
	c.Set(ctxAPIKeyUser, "admin")
	c.Set(ctxAPIKeyScope, RoleMaster)
	accountAIAPIPreview(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Reply string `json:"reply"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != 200 || resp.Data.Reply != "预览回复正文" {
		t.Fatalf("unexpected response: %s", rec.Body.String())
	}
	if gotText != "你好，在吗？" || gotPrompt != "UNSAVED_PROMPT_SENTINEL" {
		t.Fatalf("runner input mismatch text=%q prompt=%q", gotText, gotPrompt)
	}
	if atomic.LoadInt32(&userCalls) != 0 || atomic.LoadInt32(&sends) != 0 {
		t.Fatalf("preview leaked side effects: user=%d send=%d", userCalls, sends)
	}
	after := loadAccountAIAccountState(testAccountEmail)
	if len(after.Convs) != len(before.Convs) {
		t.Fatalf("preview must not write poller state: before=%+v after=%+v", before, after)
	}
	found := false
	for _, entry := range ListAudit(20) {
		if entry.Action != "account_ai.preview" {
			continue
		}
		found = true
		blob := entry.Detail + entry.Result + entry.Target
		for _, secret := range []string{"你好，在吗？", "UNSAVED_PROMPT_SENTINEL", "预览回复正文", "SAVED_PROMPT_SENTINEL", "sk-wave7-secret-key"} {
			if strings.Contains(blob, secret) {
				t.Fatalf("audit leaked preview content: %+v", entry)
			}
		}
		if entry.Result != "成功" {
			t.Fatalf("audit result = %q", entry.Result)
		}
	}
	if !found {
		t.Fatal("account_ai.preview audit entry missing")
	}
}

func TestAccountAIPreviewValidationAndRedaction(t *testing.T) {
	setupAccountAITest(t, "account-ai-w7-preview-validate")
	SaveAgentConfig(AgentConfig{Enabled: true, BaseURL: "https://llm.example.invalid/v1", APIKey: "sk-wave7-secret-key", Model: "demo-model"})
	accountAIPreviewRunner = func(context.Context, string, string) (string, error) {
		t.Fatal("invalid preview must not call runner")
		return "", nil
	}
	empty, emptyRec := newFormContext(http.MethodPost, "/jiying/api/account-ai/preview", map[string]string{"text": "   "})
	empty.Set(ctxAPIKeyUser, "admin")
	empty.Set(ctxAPIKeyScope, RoleMaster)
	accountAIAPIPreview(empty)
	if emptyRec.Code != http.StatusOK || !strings.Contains(emptyRec.Body.String(), "预览文本不能为空") {
		t.Fatalf("empty text: %s", emptyRec.Body.String())
	}
	long, longRec := newFormContext(http.MethodPost, "/jiying/api/account-ai/preview", map[string]string{
		"text": strings.Repeat("测", accountAIPreviewTextLimit+1),
	})
	long.Set(ctxAPIKeyUser, "admin")
	long.Set(ctxAPIKeyScope, RoleMaster)
	accountAIAPIPreview(long)
	if !strings.Contains(longRec.Body.String(), "预览文本最多") {
		t.Fatalf("long text: %s", longRec.Body.String())
	}
	prompt, promptRec := newFormContext(http.MethodPost, "/jiying/api/account-ai/preview", map[string]string{
		"text":   "ok",
		"prompt": strings.Repeat("提", accountAIPromptLimit+1),
	})
	prompt.Set(ctxAPIKeyUser, "admin")
	prompt.Set(ctxAPIKeyScope, RoleMaster)
	accountAIAPIPreview(prompt)
	if !strings.Contains(promptRec.Body.String(), "补充提示最多") {
		t.Fatalf("long prompt: %s", promptRec.Body.String())
	}

	accountAIPreviewRunner = func(context.Context, string, string) (string, error) {
		return "", fmt.Errorf("upstream https://llm.example.invalid/v1 key=sk-wave7-secret-key failed")
	}
	fail, failRec := newFormContext(http.MethodPost, "/jiying/api/account-ai/preview", map[string]string{"text": "hello"})
	fail.Set(ctxAPIKeyUser, "admin")
	fail.Set(ctxAPIKeyScope, RoleMaster)
	accountAIAPIPreview(fail)
	body := failRec.Body.String()
	if strings.Contains(body, "sk-wave7-secret-key") || strings.Contains(body, "llm.example.invalid") {
		t.Fatalf("preview error leaked secrets: %s", body)
	}
	if strings.Contains(body, `"ok":true`) {
		t.Fatalf("failed preview should not be success: %s", body)
	}
}

func TestAccountAIPreviewRequiresConfiguredModel(t *testing.T) {
	setupAccountAITest(t, "account-ai-w7-preview-model")
	accountAIPreviewRunner = func(context.Context, string, string) (string, error) {
		t.Fatal("unconfigured model must not call runner")
		return "", nil
	}
	c, rec := newFormContext(http.MethodPost, "/jiying/api/account-ai/preview", map[string]string{"text": "hello"})
	c.Set(ctxAPIKeyUser, "admin")
	c.Set(ctxAPIKeyScope, RoleMaster)
	accountAIAPIPreview(c)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "模型未配置") {
		t.Fatalf("unconfigured model: %s", rec.Body.String())
	}
}

func TestAccountAIPreviewRunnerUsesSafetyPromptWithoutToolsOrHistory(t *testing.T) {
	setupAccountAITest(t, "account-ai-w7-preview-runtime")
	var requestBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"试写结果"}}]}`))
	}))
	defer srv.Close()
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	SaveAgentConfig(AgentConfig{
		Enabled: true, BaseURL: srv.URL, APIKey: "sk-wave7-secret-key", Model: "preview-model",
		System: "GLOBAL_SYSTEM_SENTINEL", AppSystems: map[string]string{"app-a": "APP_SYSTEM_SENTINEL"},
	})
	accountAIPreviewRunner = runAccountAIPreview
	var userCalls int32
	accountAIUserCall = func(context.Context, string, string, any) ([]byte, error) {
		atomic.AddInt32(&userCalls, 1)
		return nil, fmt.Errorf("preview must not load history")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reply, err := runAccountAIPreview(ctx, "对方说了什么", "UNSAVED_STYLE")
	if err != nil {
		t.Fatal(err)
	}
	if reply != "试写结果" {
		t.Fatalf("reply=%q", reply)
	}
	if atomic.LoadInt32(&userCalls) != 0 {
		t.Fatalf("preview loaded history: %d", userCalls)
	}
	if requestBody["model"] != "preview-model" {
		t.Fatalf("model=%v", requestBody["model"])
	}
	if tools, ok := requestBody["tools"]; ok && tools != nil {
		t.Fatalf("preview must not send tools: %+v", tools)
	}
	raw, _ := json.Marshal(requestBody["messages"])
	msgs := string(raw)
	if !strings.Contains(msgs, "UNSAVED_STYLE") || !strings.Contains(msgs, accountAIFixedSafetyPrompt) || !strings.Contains(msgs, "对方说了什么") {
		t.Fatalf("preview messages missing prompt/safety/text: %s", msgs)
	}
	if strings.Contains(msgs, "GLOBAL_SYSTEM_SENTINEL") || strings.Contains(msgs, "APP_SYSTEM_SENTINEL") {
		t.Fatalf("preview leaked global/app prompt: %s", msgs)
	}
	if strings.Count(msgs, `"role":"user"`) != 1 {
		t.Fatalf("preview should have exactly one user message: %s", msgs)
	}
}

func TestAccountAIPreviewAPIRoles(t *testing.T) {
	setupAccountAITest(t, "account-ai-w7-preview-roles")
	SaveAgentConfig(AgentConfig{Enabled: true, BaseURL: "https://llm.example.invalid/v1", APIKey: "sk-wave7-secret-key", Model: "demo-model"})
	accountAIPreviewRunner = func(context.Context, string, string) (string, error) {
		return "ok", nil
	}
	run := func(scope string) *httptest.ResponseRecorder {
		c, rec := newFormContext(http.MethodPost, "/jiying/api/account-ai/preview", map[string]string{"text": "hi"})
		c.Set(ctxAPIKeyUser, "user-1")
		c.Set(ctxAPIKeyScope, scope)
		requireRole(RoleMaster)(c)
		if !c.IsAborted() {
			accountAIAPIPreview(c)
		}
		return rec
	}
	if rec := run(RoleReadonly); rec.Code != http.StatusForbidden {
		t.Fatalf("readonly preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := run(RoleOps); rec.Code != http.StatusForbidden {
		t.Fatalf("ops preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := run(RoleMaster); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"reply":"ok"`) {
		t.Fatalf("master preview: %s", rec.Body.String())
	}
}

func TestAccountAIConfigAPIRejectsEmptyWhitelistEnable(t *testing.T) {
	setupAccountAITest(t, "account-ai-w7-config-api")
	c, rec := newFormContext(http.MethodPost, "/jiying/api/account-ai/config", map[string]string{
		"enabled":                      "true",
		"mode":                         accountAIModeWhitelist,
		"whitelist":                    "",
		"daily_limit_per_conversation": "8",
		"burst_limit_per_minute":       "4",
	})
	c.Set(ctxAPIKeyUser, "admin")
	c.Set(ctxAPIKeyScope, RoleMaster)
	accountAIAPIConfigPost(c)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "开启前请至少选择一个白名单会话") {
		t.Fatalf("config API empty whitelist: %s", rec.Body.String())
	}
}
