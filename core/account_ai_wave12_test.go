package core

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
)

func TestAccountAISendFailureDoesNotConsumeQuota(t *testing.T) {
	setupAccountAITest(t, "account-ai-w12-send-fail")
	saveTestAccountAIConfig(t, AccountAIConfig{
		Enabled: true, Mode: accountAIModeWhitelist, Whitelist: []string{testDirectConvID},
		DailyLimitPerConversation: 1, BurstLimitPerMinute: 1,
	})
	writeTestAccountAIState(t, testAccountEmail, accountAIAccountState{Convs: map[string]accountAIConvState{
		testDirectConvID: {LastSeq: 1},
	}})
	stubAccountAIDirectMessages(t, 3, `[
		{"id":"m2","seq":2,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"one"}},
		{"id":"m3","seq":3,"sender":{"id":"u","type":"user"},"body":{"type":"text","content":"two"}}
	]`, `{"newest_seq":3}`)
	var agentCalls, sendCalls int32
	accountAIAgentRunner = func(context.Context, string, string, string, int64, accountAgentContext) (string, error) {
		atomic.AddInt32(&agentCalls, 1)
		return "ok", nil
	}
	accountAISendMessage = func(_ context.Context, _ string, _ string, body map[string]any) (string, error) {
		n := atomic.AddInt32(&sendCalls, 1)
		if n <= 2 {
			return "", fmt.Errorf("send failed")
		}
		return "sent", nil
	}
	result, err := runAccountAIPollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Replied != 1 {
		t.Fatalf("want Replied=1 after send-fail then success, got %+v", result)
	}
	if atomic.LoadInt32(&agentCalls) != 2 {
		t.Fatalf("second message must still call model, agent=%d", agentCalls)
	}
	if atomic.LoadInt32(&sendCalls) != 3 {
		t.Fatalf("want markdown+text fail then one success, send=%d", sendCalls)
	}
	state := loadAccountAIAccountState(testAccountEmail)
	conv := state.Convs[testDirectConvID]
	if conv.LastSeq != 3 {
		t.Fatalf("failed send must still advance watermark then succeed seq=3, got %d", conv.LastSeq)
	}
	if conv.DayCount != 1 || conv.BurstCount != 1 {
		t.Fatalf("quota must count only successful send: %+v", conv)
	}
	if state.TotalReplies != 1 || state.TodayReplyCount != 1 {
		t.Fatalf("account stats must count only successful send: %+v", state)
	}
}
