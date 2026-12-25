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
)

func TestAccountAIIsIndependentFromAppAgent(t *testing.T) {
	setupAccountAITest(t, "account-ai-independent")
	saveTestAccountAIConfig(t, AccountAIConfig{
		Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID},
		AllowAppConversations: true, Prompt: "ACCOUNT_SYSTEM_SENTINEL",
	})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	rememberAccountConv(testDirectConvID)

	var requestBody map[string]any
	var modelCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&modelCalls, 1)
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"独立回复"}}]}`))
	}))
	defer srv.Close()
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	SaveAgentConfig(AgentConfig{
		Enabled: true, BaseURL: srv.URL, APIKey: "test-key", Model: "global-model",
		System:       "GLOBAL_SYSTEM_SENTINEL",
		AppSystems:   map[string]string{"app-a": "APP_SYSTEM_SENTINEL"},
		AppOverrides: map[string]AppAgentOverride{"app-a": {Model: "app-override-model"}},
	})
	accountAIUserCall = func(_ context.Context, _ string, path string, _ any) ([]byte, error) {
		switch path {
		case "/api/client/me":
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		case "/api/client/conversations":
			return []byte(`{"data":{"conversations":[{"id":"` + testDirectConvID + `","type":"direct","last_message_seq":2}]}}`), nil
		case "/api/client/conversations/" + testDirectConvID + "/messages":
			return []byte(`{"data":{"messages":[{"id":"msg-2","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"ping"}}],"page":{"newest_seq":2}}}`), nil
		}
		t.Fatalf("unexpected account call %s", path)
		return nil, nil
	}
	var sent string
	accountAISendMessage = func(_ context.Context, _ string, _ string, body map[string]any) (string, error) {
		sent, _ = body["content"].(string)
		return "sent", nil
	}
	accountAIAgentRunner = runAccountAIAgent
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 1 || atomic.LoadInt32(&modelCalls) != 1 || sent != "独立回复" {
		t.Fatalf("unexpected result: %+v calls=%d sent=%q", result, modelCalls, sent)
	}
	if requestBody["model"] != "global-model" {
		t.Fatalf("account agent must use global model, got %v", requestBody["model"])
	}
	rawSystem, _ := json.Marshal(requestBody["messages"])
	system := string(rawSystem)
	if !strings.Contains(system, "ACCOUNT_SYSTEM_SENTINEL") || !strings.Contains(system, accountAIFixedSafetyPrompt) {
		t.Fatalf("account prompt/safety missing: %s", system)
	}
	if strings.Contains(system, "GLOBAL_SYSTEM_SENTINEL") || strings.Contains(system, "APP_SYSTEM_SENTINEL") {
		t.Fatalf("global or app prompt leaked into account agent: %s", system)
	}
	if tools, ok := requestBody["tools"]; ok && tools != nil {
		t.Fatalf("account agent must not expose tools: %+v", tools)
	}
	if _, ok := requestBody["tool_choice"]; ok {
		t.Fatalf("account agent must not send tool_choice: %+v", requestBody["tool_choice"])
	}
	if got := accountAIStatusSnapshot().Model; got != "global-model" {
		t.Fatalf("status model = %q, want global-model", got)
	}
}

func TestAccountAIPollerIndependentSwitchLifecycle(t *testing.T) {
	setupAccountAITest(t, "account-ai-lifecycle")
	oldInterval := accountAIPollIntervalFn
	accountAIPollIntervalFn = func() time.Duration { return 30 * time.Millisecond }
	t.Cleanup(func() { accountAIPollIntervalFn = oldInterval })

	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: false, Mode: accountAIModeWhitelist})
	var calls int32
	accountAIUserCall = func(context.Context, string, string, any) ([]byte, error) {
		atomic.AddInt32(&calls, 1)
		return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
	}
	StartAccountAIPoller()
	status := accountAIStatusSnapshot()
	if status.Running || status.Active || status.LastPollAt != "" || status.LastError != "" || atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("disabled switch must not start polling: status=%+v calls=%d", status, calls)
	}

	saved, err := saveAccountAIConfig(AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	if err != nil {
		t.Fatal(err)
	}
	SyncAccountAIPoller(saved.Enabled)
	deadline := time.Now().Add(2 * time.Second)
	for atomic.LoadInt32(&calls) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if atomic.LoadInt32(&calls) == 0 || !accountAIStatusSnapshot().Running {
		t.Fatalf("enabled switch must start poller: status=%+v calls=%d", accountAIStatusSnapshot(), calls)
	}
	before := atomic.LoadInt32(&calls)
	StartAccountAIPoller()
	time.Sleep(80 * time.Millisecond)
	if got := atomic.LoadInt32(&calls); got <= before {
		t.Fatalf("running poller should keep ticking, got %d", got)
	}

	saved, err = saveAccountAIConfig(AccountAIConfig{Enabled: false, Mode: accountAIModeWhitelist})
	if err != nil {
		t.Fatal(err)
	}
	SyncAccountAIPoller(saved.Enabled)
	stoppedAt := atomic.LoadInt32(&calls)
	time.Sleep(150 * time.Millisecond)
	status = accountAIStatusSnapshot()
	if status.Running || status.Active || status.LastError != "" || atomic.LoadInt32(&calls) != stoppedAt {
		t.Fatalf("disabled switch must stop poller cleanly: status=%+v before=%d after=%d", status, stoppedAt, calls)
	}

	saved, err = saveAccountAIConfig(AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	if err != nil {
		t.Fatal(err)
	}
	SyncAccountAIPoller(saved.Enabled)
	deadline = time.Now().Add(2 * time.Second)
	for atomic.LoadInt32(&calls) <= stoppedAt && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if atomic.LoadInt32(&calls) <= stoppedAt || !accountAIStatusSnapshot().Running {
		t.Fatalf("re-enable must restart poller: status=%+v calls=%d", accountAIStatusSnapshot(), calls)
	}
	StopAccountAIPoller()
}

func TestAccountAIPollCancelSkipsSendAfterAgent(t *testing.T) {
	setupAccountAITest(t, "account-ai-cancel")
	saveTestAccountAIConfig(t, AccountAIConfig{
		Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID},
	})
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
			return []byte(`{"data":{"messages":[{"id":"m2","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"hi"}}],"page":{"newest_seq":2}}}`), nil
		}
		return nil, context.Canceled
	}
	ctx, cancel := context.WithCancel(context.Background())
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		cancel()
		return "must-not-send", nil
	}
	var sends int32
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) {
		atomic.AddInt32(&sends, 1)
		return "sent", nil
	}
	_, _ = runAccountAIPollOnce(ctx)
	if atomic.LoadInt32(&sends) != 0 {
		t.Fatalf("cancelled poll must not send, sends=%d", sends)
	}
}
