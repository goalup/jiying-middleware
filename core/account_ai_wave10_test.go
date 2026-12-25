package core

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func stubAccountAIDirectMessages(t *testing.T, lastMessageSeq int64, messagesJSON, pageJSON string) {
	t.Helper()
	accountAIUserCall = func(_ context.Context, _ string, path string, _ any) ([]byte, error) {
		switch path {
		case "/api/client/me":
			return []byte(`{"data":{"user":{"id":"` + testAccountID + `"}}}`), nil
		case "/api/client/conversations":
			return []byte(fmt.Sprintf(`{"data":{"conversations":[{"id":"%s","type":"direct","last_message_seq":%d}]}}`, testDirectConvID, lastMessageSeq)), nil
		case "/api/client/conversations/" + testDirectConvID + "/messages":
			return []byte(`{"data":{"messages":` + messagesJSON + `,"page":` + pageJSON + `}}`), nil
		}
		t.Fatalf("unexpected path %s", path)
		return nil, nil
	}
}

func TestAccountAIStatusPersistsAcrossRestartAndDay(t *testing.T) {
	setupAccountAITest(t, "account-ai-w10-stats")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	stubAccountAIDirectMessages(t, 2,
		`[{"id":"m2","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"hi"}}]`,
		`{"newest_seq":2}`,
	)
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) { return "sent-w10", nil }
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 1 {
		t.Fatalf("want 1 reply, got %+v", result)
	}
	status := accountAIStatusSnapshot()
	if status.TodayReplyCount != 1 || status.TotalReplies != 1 || status.LastReplyConversationID != testDirectConvID || status.LastReplyAt == "" {
		t.Fatalf("snapshot after reply: %+v", status)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	if state.TodayReplyCount != 1 || state.TotalReplies != 1 || state.TodayDate != "2026-12-24" || state.LastReplyConversationID != testDirectConvID {
		t.Fatalf("persisted stats: %+v", state)
	}

	accountAIPoller.statusMu.Lock()
	accountAIPoller.status = accountAIStatus{}
	accountAIPoller.statusMu.Unlock()
	resetAccountAIStateCache()
	status = accountAIStatusSnapshot()
	if status.TodayReplyCount != 1 || status.TotalReplies != 1 || status.LastReplyConversationID != testDirectConvID || status.LastReplyAt == "" {
		t.Fatalf("snapshot after restart: %+v", status)
	}

	accountAINow = func() time.Time { return time.Date(2026, 12, 25, 10, 0, 0, 0, time.Local) }
	status = accountAIStatusSnapshot()
	if status.TodayReplyCount != 0 || status.TotalReplies != 1 || status.LastReplyConversationID != testDirectConvID {
		t.Fatalf("next-day snapshot: %+v", status)
	}
	state = loadAccountAIAccountState(testAccountEmail)
	if state.TodayReplyCount != 1 || state.TotalReplies != 1 || state.TodayDate != "2026-12-24" {
		t.Fatalf("persisted stats must keep yesterday count: %+v", state)
	}

	clearSessionSnapshot("")
	status = accountAIStatusSnapshot()
	if status.TodayReplyCount != 0 || status.TotalReplies != 0 || status.LastReplyAt != "" || status.LastReplyConversationID != "" {
		t.Fatalf("logged-out snapshot must zero counters: %+v", status)
	}
}

func TestAccountAIQuotaCountsSuccessfulSendOnly(t *testing.T) {
	setupAccountAITest(t, "account-ai-w10-quota")
	saveTestAccountAIConfig(t, AccountAIConfig{
		Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID},
		DailyLimitPerConversation: 1, BurstLimitPerMinute: 1,
	})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	stubAccountAIDirectMessages(t, 4, `[
		{"id":"m2","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"one"}},
		{"id":"m3","seq":3,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"two"}},
		{"id":"m4","seq":4,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"three"}}
	]`, `{"newest_seq":4}`)
	var agentCalls, sendCalls int32
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		n := atomic.AddInt32(&agentCalls, 1)
		if n == 1 {
			return "", fmt.Errorf("model failed")
		}
		return "ok", nil
	}
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) {
		atomic.AddInt32(&sendCalls, 1)
		return "sent", nil
	}
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 1 || atomic.LoadInt32(&agentCalls) != 2 || atomic.LoadInt32(&sendCalls) != 1 {
		t.Fatalf("quota path mismatch: result=%+v agent=%d send=%d", result, agentCalls, sendCalls)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	conv := state.Convs[testDirectConvID]
	if conv.LastSeq != 4 || conv.DayCount != 1 || conv.BurstCount != 1 {
		t.Fatalf("want LastSeq=4 DayCount=1 BurstCount=1, got %+v", conv)
	}
	if state.TodayReplyCount != 1 || state.TotalReplies != 1 {
		t.Fatalf("account stats: %+v", state)
	}
}

func TestAccountAIConcurrencyFullDoesNotAdvanceWatermark(t *testing.T) {
	setupAccountAITest(t, "account-ai-w10-sem")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	stubAccountAIDirectMessages(t, 2,
		`[{"id":"m2","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"hi"}}]`,
		`{"newest_seq":5}`,
	)
	filled := 0
	for tryAcquireMsgExec() {
		filled++
		if filled > cap(msgExecSem)+1 {
			t.Fatalf("semaphore overflow cap=%d", cap(msgExecSem))
		}
	}
	t.Cleanup(func() {
		for i := 0; i < filled; i++ {
			releaseMsgExec()
		}
	})
	var sendCalls int32
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) {
		atomic.AddInt32(&sendCalls, 1)
		return "sent", nil
	}
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 0 || atomic.LoadInt32(&sendCalls) != 0 {
		t.Fatalf("full semaphore must not send: %+v sends=%d", result, sendCalls)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 1 {
		t.Fatalf("concurrency full must keep LastSeq=1, got %d", state.Convs[testDirectConvID].LastSeq)
	}

	releaseMsgExec()
	filled--
	result, err = runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 1 || atomic.LoadInt32(&sendCalls) != 1 {
		t.Fatalf("after release should reply: %+v sends=%d", result, sendCalls)
	}
	state = loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 5 {
		t.Fatalf("completed window LastSeq=%d want 5", state.Convs[testDirectConvID].LastSeq)
	}
}

func TestAccountAICancelDoesNotDropUnsentMessage(t *testing.T) {
	setupAccountAITest(t, "account-ai-w10-cancel")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	stubAccountAIDirectMessages(t, 5,
		`[{"id":"m2","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"hi"}}]`,
		`{"newest_seq":5}`,
	)
	ctx, cancel := context.WithCancel(context.Background())
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		cancel()
		return "must-not-send", nil
	}
	var sendCalls int32
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) {
		atomic.AddInt32(&sendCalls, 1)
		return "sent", nil
	}
	_, _ = runAccountAIPollOnce(ctx)
	if atomic.LoadInt32(&sendCalls) != 0 {
		t.Fatalf("cancelled poll must not send, sends=%d", sendCalls)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 1 {
		t.Fatalf("cancel must keep LastSeq=1, got %d", state.Convs[testDirectConvID].LastSeq)
	}

	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		return "ok", nil
	}
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 1 || atomic.LoadInt32(&sendCalls) != 1 {
		t.Fatalf("retry after cancel should send: %+v sends=%d", result, sendCalls)
	}
}

func TestAccountAISessionChangeDoesNotCatchUpWatermark(t *testing.T) {
	setupAccountAITest(t, "account-ai-w10-session")
	saveTestAccountAIConfig(t, AccountAIConfig{Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID}})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	stubAccountAIDirectMessages(t, 5,
		`[{"id":"m2","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"hi"}}]`,
		`{"newest_seq":5}`,
	)
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		SetUserSession("other@example.com", "other-token")
		return "must-not-send", nil
	}
	var sendCalls int32
	accountAISendMessage = func(context.Context, string, string, map[string]any) (string, error) {
		atomic.AddInt32(&sendCalls, 1)
		return "sent", nil
	}
	_, _ = runAccountAIPollOnce(context.Background())
	if atomic.LoadInt32(&sendCalls) != 0 {
		t.Fatalf("session change must not send, sends=%d", sendCalls)
	}
	SetUserSession(testAccountEmail, "test-token")
	resetAccountAIStateCache()
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 1 {
		t.Fatalf("session change must keep LastSeq=1, got %d", state.Convs[testDirectConvID].LastSeq)
	}
}

func TestAccountAILegacyStateMissingStatsIsZero(t *testing.T) {
	setupAccountAITest(t, "account-ai-w10-legacy")
	raw := `{"version":1,"accounts":{"user@example.com":{"convs":{"00000000-0000-0000-0000-000000000101":{"last_seq":7}}}}}`
	BucketApp.Set(accountAIStateKey, raw)
	resetAccountAIStateCache()
	state := loadAccountAIAccountState(testAccountEmail)
	if state.Convs[testDirectConvID].LastSeq != 7 {
		t.Fatalf("legacy last_seq = %d, want 7", state.Convs[testDirectConvID].LastSeq)
	}
	if state.TotalReplies != 0 || state.TodayReplyCount != 0 || state.TodayDate != "" || state.LastReplyAt != "" || state.LastReplyConversationID != "" {
		t.Fatalf("legacy missing stats must be zero: %+v", state)
	}
	status := accountAIStatusSnapshot()
	if status.TotalReplies != 0 || status.TodayReplyCount != 0 || status.LastReplyAt != "" || status.LastReplyConversationID != "" {
		t.Fatalf("legacy snapshot must be zero: %+v", status)
	}
}

func TestStopAccountAIPollerWhenNotStartedIsImmediateAndIdempotent(t *testing.T) {
	setupAccountAITest(t, "account-ai-w11-stop")
	done := make(chan struct{})
	go func() {
		StopAccountAIPoller()
		StopAccountAIPoller()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("StopAccountAIPoller blocked when poller was not started")
	}
}
