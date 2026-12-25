package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func setupWave6RPCClient(t *testing.T, appID string) *JiyingClient {
	t.Helper()
	client, _ := rpcTestClient(t, func(method string, _ json.RawMessage) (bool, string, json.RawMessage) {
		if method == "message.send" {
			return true, "", json.RawMessage(`{"message":{"id":"m-1"}}`)
		}
		return true, "", json.RawMessage(`{}`)
	})
	client.cfg.AppID = appID
	appConnPool.mu.Lock()
	appConnPool.items[appID] = &appRuntime{cfg: AppConn{AppID: appID}, client: client}
	if appConnPool.defaultID == "" {
		appConnPool.defaultID = appID
	}
	appConnPool.syncDefaultLocked()
	appConnPool.mu.Unlock()
	return client
}

func TestWave6ConversationRouteMatrix(t *testing.T) {
	setupAppPoolBucket(t, "wave6-route-matrix")
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	const (
		appConv  = "00000000-0000-0000-0000-000000000301"
		acctConv = "00000000-0000-0000-0000-000000000302"
		unkConv  = "00000000-0000-0000-0000-000000000303"
	)
	rememberConvApp(appConv, "app-a")
	rememberAccountConv(acctConv)

	if route := ResolveConversationRoute(appConv); route.Channel != conversationChannelApp || route.AppID != "app-a" || !route.AppKnown {
		t.Fatalf("应用归属路由错误: %+v", route)
	}
	if route := ResolveConversationRoute(acctConv); route.Channel != conversationChannelAccount || !route.Account {
		t.Fatalf("账号归属路由错误: %+v", route)
	}
	if route := ResolveConversationRoute(unkConv); route.Channel != conversationChannelUnknown || route.AppKnown || route.Account {
		t.Fatalf("未知归属必须失败关闭: %+v", route)
	}

	// 已知应用归属永远压过历史账号双标，并清理持久化双标。
	appConnPool.mu.Lock()
	appConnPool.ensureConvAppsLocked()
	appConnPool.accountLoaded = true
	appConnPool.accountBucket = BucketApp.String()
	appConnPool.accountScope = accountConversationScope()
	appConnPool.accountConv[appConv] = true
	appConnPool.accountOrder = append(appConnPool.accountOrder, appConv)
	appConnPool.removeAccountOverlapLocked()
	appConnPool.persistAccountConvsLocked()
	appConnPool.mu.Unlock()
	if route := ResolveConversationRoute(appConv); route.Channel != conversationChannelApp {
		t.Fatalf("应用归属必须压过账号标记: %+v", route)
	}
	appConnPool.mu.Lock()
	_, dual := appConnPool.accountConv[appConv]
	appConnPool.mu.Unlock()
	if dual {
		t.Fatal("双标记录必须在读取时清理")
	}
}

func TestWave6SendIdentityMatrix(t *testing.T) {
	setupAppPoolBucket(t, "wave6-identity-matrix")
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	const (
		appConv  = "00000000-0000-0000-0000-000000000311"
		acctConv = "00000000-0000-0000-0000-000000000312"
		unkConv  = "00000000-0000-0000-0000-000000000313"
	)
	setupWave6RPCClient(t, "app-a")
	rememberConvApp(appConv, "app-a")
	rememberAccountConv(acctConv)

	// 应用归属：仅应用身份可用，显式 user 拒绝。
	for _, identity := range []string{"", "auto", "app"} {
		got, err := resolveSendIdentity(appConv, identity, "")
		if err != nil || got != "app" {
			t.Fatalf("应用会话 identity=%q 应解析为 app: %q %v", identity, got, err)
		}
	}
	if _, err := resolveSendIdentity(appConv, "user", ""); !errors.Is(err, errConversationAppOnlyApp) {
		t.Fatalf("应用会话显式 user 必须拒绝, got %v", err)
	}
	if _, err := resolveSendIdentity(appConv, "", "app-other"); err == nil {
		t.Fatal("应用会话显式其他应用必须拒绝")
	}

	// 账号归属：仅账号身份可用，显式 app 拒绝。
	for _, identity := range []string{"", "auto", "user"} {
		got, err := resolveSendIdentity(acctConv, identity, "")
		if err != nil || got != "user" {
			t.Fatalf("账号会话 identity=%q 应解析为 user: %q %v", identity, got, err)
		}
	}
	if _, err := resolveSendIdentity(acctConv, "app", ""); !errors.Is(err, errConversationAccountOnlyUser) {
		t.Fatalf("账号会话显式 app 必须拒绝, got %v", err)
	}
	if _, err := resolveSendIdentity(acctConv, "", "app-a"); !errors.Is(err, errConversationAccountOnlyUser) {
		t.Fatalf("账号会话指定 app 必须拒绝, got %v", err)
	}

	// 未知归属：任何身份都拒绝。
	for _, identity := range []string{"", "auto", "app", "user"} {
		if _, err := resolveSendIdentity(unkConv, identity, ""); !errors.Is(err, errConversationUnknown) {
			t.Fatalf("未知会话 identity=%q 必须拒绝, got %v", identity, err)
		}
	}
}

func TestWave6CapabilitiesAndDryRunAgree(t *testing.T) {
	setupAppPoolBucket(t, "wave6-caps-dryrun")
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	const (
		appConv  = "00000000-0000-0000-0000-000000000321"
		acctConv = "00000000-0000-0000-0000-000000000322"
		unkConv  = "00000000-0000-0000-0000-000000000323"
	)
	rememberConvApp(appConv, "app-a")
	rememberAccountConv(acctConv)
	setupWave6RPCClient(t, "app-a")

	appCap := conversationCapabilities(appConv)
	if appCap.Channel != conversationChannelApp || !appCap.CanSendAsApp || appCap.CanSendAsUser {
		t.Fatalf("应用会话能力矩阵错误: %+v", appCap)
	}
	acctCap := conversationCapabilities(acctConv)
	if acctCap.Channel != conversationChannelAccount || !acctCap.CanSendAsUser || acctCap.CanSendAsApp {
		t.Fatalf("账号会话能力矩阵错误: %+v", acctCap)
	}
	unkCap := conversationCapabilities(unkConv)
	if unkCap.Channel != conversationChannelUnknown || unkCap.CanSendAsUser || unkCap.CanSendAsApp {
		t.Fatalf("未知会话能力矩阵错误: %+v", unkCap)
	}

	// dry-run 与真实校验一致：合法请求能预演，非法身份在预演阶段同样拒绝。
	out, err := SendMessage(context.Background(), SendOptions{ConversationID: acctConv, Text: "hi", Identity: "auto", DryRun: true})
	if err != nil || out.Identity != "user" || out.Channel != conversationChannelAccount || out.Sent {
		t.Fatalf("账号会话预演错误: %+v %v", out, err)
	}
	if _, err := SendMessage(context.Background(), SendOptions{ConversationID: acctConv, Text: "hi", Identity: "app", DryRun: true}); err == nil {
		t.Fatal("账号会话应用身份预演必须拒绝")
	}
	if _, err := SendMessage(context.Background(), SendOptions{ConversationID: appConv, Text: "hi", Identity: "user", DryRun: true}); err == nil {
		t.Fatal("应用会话账号身份预演必须拒绝")
	}
	if _, err := SendMessage(context.Background(), SendOptions{ConversationID: unkConv, Text: "hi", Identity: "user", DryRun: true}); err == nil {
		t.Fatal("未知会话预演必须拒绝")
	}
}

func TestWave6SendMessageAsUserRejectsAppOwned(t *testing.T) {
	setupAppPoolBucket(t, "wave6-last-line")
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	const (
		appConv  = "00000000-0000-0000-0000-000000000331"
		acctConv = "00000000-0000-0000-0000-000000000332"
		unkConv  = "00000000-0000-0000-0000-000000000333"
	)
	rememberConvApp(appConv, "app-a")
	rememberAccountConv(acctConv)
	old := sendUserCall
	defer func() { sendUserCall = old }()
	calls := 0
	sendUserCall = func(context.Context, string, string, any) ([]byte, error) {
		calls++
		return []byte(`{"data":{"message":{"id":"m-1"}}}`), nil
	}
	msg := map[string]any{"type": "text", "content": "hi"}
	if _, err := SendMessageAsUser(context.Background(), appConv, "", msg); !errors.Is(err, errConversationAppOnlyApp) {
		t.Fatalf("最后防线必须拒绝应用归属会话, got %v", err)
	}
	if _, err := SendMessageAsUser(context.Background(), unkConv, "", msg); !errors.Is(err, errConversationUnknown) {
		t.Fatalf("最后防线必须拒绝未知归属会话, got %v", err)
	}
	if calls != 0 {
		t.Fatalf("被拒绝的账号发送不得发起 HTTP 请求: calls=%d", calls)
	}
	if _, err := SendMessageAsUser(context.Background(), acctConv, "", msg); err != nil {
		t.Fatalf("纯账号会话应允许账号发送: %v", err)
	}
	if calls != 1 {
		t.Fatalf("合法账号发送应只请求一次: calls=%d", calls)
	}
}

func TestWave6AccountAIConfigRejectsAppOwnedWhitelist(t *testing.T) {
	setupAccountAITest(t, "wave6-account-ai-config")
	const appConv = "00000000-0000-0000-0000-000000000341"
	rememberConvApp(appConv, "app-a")
	_, err := saveAccountAIConfig(AccountAIConfig{
		Enabled: true, Mode: accountAIModeWhitelist,
		Whitelist: []string{appConv}, AllowAppConversations: true,
	})
	if err == nil {
		t.Fatal("白名单包含应用归属会话必须拒绝保存")
	}
}

func TestWave6AuditRecordsRouteFieldsOnly(t *testing.T) {
	setupAuditBucket(t, "wave6-audit-fields")
	setupAppPoolBucket(t, "wave6-audit-fields-pool")
	const (
		appConv  = "00000000-0000-0000-0000-000000000351"
		acctConv = "00000000-0000-0000-0000-000000000352"
	)
	rememberConvApp(appConv, "app-a")
	rememberAccountConv(acctConv)
	RecordAuditIdentity("app-a", "app", conversationChannelApp, "admin", "message.send", appConv, "", "成功")
	RecordAuditIdentity("", "user", conversationChannelAccount, "admin", "message.send", acctConv, "secret-token-should-not-appear", "成功")
	list := ListAudit(10)
	if len(list) != 2 {
		t.Fatalf("want 2 audit entries, got %d", len(list))
	}
	if list[0].Identity != "app" || list[0].Channel != conversationChannelApp || list[0].AppID != "app-a" {
		t.Fatalf("应用发送审计字段错误: %+v", list[0])
	}
	if list[1].Identity != "user" || list[1].Channel != conversationChannelAccount || list[1].AppID != "" {
		t.Fatalf("账号发送审计字段错误: %+v", list[1])
	}
}

func TestWave6RouteAuditMarksDryRunAndSendWithoutText(t *testing.T) {
	setupAuditBucket(t, "wave6-route-audit-status")
	setupAppPoolBucket(t, "wave6-route-audit-pool")
	setupWave6RPCClient(t, "app-a")
	const appConv = "00000000-0000-0000-0000-000000000361"
	rememberConvApp(appConv, "app-a")
	text := "TOP_SECRET_MESSAGE_BODY_SHOULD_NOT_BE_AUDITED"
	gin.SetMode(gin.TestMode)

	run := func(dryRun bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		form := url.Values{
			"conversation_id": {appConv},
			"text":            {text},
			"identity":        {"auto"},
			"dry_run":         {"false"},
		}
		if dryRun {
			form.Set("dry_run", "true")
		}
		req := httptest.NewRequest(http.MethodPost, "/jiying/api/send/unified", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		c.Request = req
		c.Set(ctxAPIKeyUser, "admin")
		c.Set(ctxAPIKeyScope, RoleOps)
		jiyingAPISendUnified(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("发送接口返回 %d: %s", rec.Code, rec.Body.String())
		}
	}

	run(true)
	run(false)
	list := ListAudit(10)
	if len(list) != 2 {
		t.Fatalf("want 2 audit entries, got %d", len(list))
	}
	if list[0].Action != "message.dry_run" || list[0].Result != "预演" {
		t.Fatalf("预演审计状态错误: %+v", list[0])
	}
	if list[1].Action != "message.send" || list[1].Result != "成功" {
		t.Fatalf("发送审计状态错误: %+v", list[1])
	}
	for _, entry := range list {
		if entry.Identity != "app" || entry.Channel != conversationChannelApp || entry.AppID != "app-a" {
			t.Fatalf("审计身份字段错误: %+v", entry)
		}
		raw, _ := json.Marshal(entry)
		if strings.Contains(string(raw), text) {
			t.Fatalf("审计不得包含消息正文: %s", raw)
		}
	}
}

func TestWave6AppEntryRoutes(t *testing.T) {
	setupAppPoolBucket(t, "wave6-app-entry-routes")
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	const (
		appConvA = "00000000-0000-0000-0000-000000000401"
		acctConv = "00000000-0000-0000-0000-000000000402"
		unkConv  = "00000000-0000-0000-0000-000000000403"
	)
	setupWave6RPCClient(t, "app-a")
	setupWave6RPCClient(t, "app-b")
	rememberConvApp(appConvA, "app-b")
	rememberAccountConv(acctConv)

	if _, err := appClientForConversation("", unkConv); !errors.Is(err, errConversationUnknown) {
		t.Fatalf("未知会话缺少显式应用必须拒绝, got %v", err)
	}
	if _, err := appClientForConversation("app-a", unkConv); err != nil {
		t.Fatalf("未知会话显式合法应用应允许, got %v", err)
	}
	if _, err := appClientForConversation("app-a", appConvA); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("跨应用发送必须拒绝, got %v", err)
	}
	if _, err := appClientForConversation("app-a", acctConv); !errors.Is(err, errConversationAccountOnlyUser) {
		t.Fatalf("账号会话应用身份必须拒绝, got %v", err)
	}
	if err := SendTextToConvVia(context.Background(), "", unkConv, "", "hi"); !errors.Is(err, errConversationUnknown) {
		t.Fatalf("SendTextToConvVia 未知会话无 app_id 必须拒绝, got %v", err)
	}
	if err := SendTextToConvVia(context.Background(), "app-a", unkConv, "", "hi"); err != nil {
		t.Fatalf("SendTextToConvVia 未知会话显式 app_id 应允许, got %v", err)
	}
	if err := SendTextToConvVia(context.Background(), "app-a", appConvA, "", "hi"); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("SendTextToConvVia 跨应用必须拒绝, got %v", err)
	}
	if err := SendTextToConvVia(context.Background(), "app-b", acctConv, "", "hi"); !errors.Is(err, errConversationAccountOnlyUser) {
		t.Fatalf("SendTextToConvVia 账号会话必须拒绝, got %v", err)
	}
}

func TestWave6AgentChoiceAndConfirmCard(t *testing.T) {
	setupAppPoolBucket(t, "wave6-agent-confirm")
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	resetTaskQueue()
	const (
		appConvA = "00000000-0000-0000-0000-000000000411"
		acctConv = "00000000-0000-0000-0000-000000000412"
		unkConv  = "00000000-0000-0000-0000-000000000413"
	)
	clientA := setupWave6RPCClient(t, "app-a")
	setupWave6RPCClient(t, "app-b")
	rememberConvApp(appConvA, "app-a")
	rememberAccountConv(acctConv)

	args := `{"question":"选一个?","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}`
	if out := runAgentAskChoice(context.Background(), unkConv, "u1", args); !strings.Contains(out, errConversationUnknown.Error()) {
		t.Fatalf("Agent 未知会话必须拒绝, got %q", out)
	}
	if out := runAgentAskChoice(context.Background(), acctConv, "u1", args); !strings.Contains(out, errConversationAccountOnlyUser.Error()) {
		t.Fatalf("Agent 账号会话必须拒绝, got %q", out)
	}
	opts := []map[string]string{{"id": "yes", "label": "确认"}, {"id": "no", "label": "取消"}}
	if _, err := clientA.SendChoice(context.Background(), acctConv, "确认?", opts); !errors.Is(err, errConversationAccountOnlyUser) {
		t.Fatalf("SendChoice 账号会话必须拒绝, got %v", err)
	}
	if _, err := clientA.SendChoice(context.Background(), appConvA, "确认?", opts); err != nil {
		t.Fatalf("SendChoice 本应用会话应允许, got %v", err)
	}

	name := "wave6-confirm-card"
	_ = DeleteFeature(name)
	if err := UpsertFeature(Feature{Name: name, Kind: "builtin", Target: "help", Scope: "public", Confirm: true, Identity: "app", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteFeature(name) })

	runConfirm := func(convID string) string {
		t.Helper()
		sender := &Faker{UserID: "system", ChatID: convID, BaseSender: BaseSender{FromGroupID: convID}}
		handled, ok := dispatchMiddleware(sender, "跑 "+name)
		if !handled || !ok {
			t.Fatalf("确认卡片路径应被处理 conv=%s handled=%v ok=%v msg=%q", convID, handled, ok, sender.Message)
		}
		return sender.Message
	}
	if got := runConfirm(unkConv); !strings.Contains(got, "需要确认，但即应未连接") {
		t.Fatalf("未知会话确认卡片必须拒绝发送, got %q", got)
	}
	if got := runConfirm(acctConv); !strings.Contains(got, "需要确认，但即应未连接") {
		t.Fatalf("账号会话确认卡片必须拒绝发送, got %q", got)
	}

	other, rec := rpcTestClient(t, func(method string, _ json.RawMessage) (bool, string, json.RawMessage) {
		if method == "message.send" {
			return true, "", json.RawMessage(`{"message":{"id":"m-choice"}}`)
		}
		return true, "", json.RawMessage(`{}`)
	})
	other.cfg.AppID = "app-b"
	appConnPool.mu.Lock()
	appConnPool.items["app-b"] = &appRuntime{cfg: AppConn{AppID: "app-b"}, client: other}
	appConnPool.mu.Unlock()
	js := &JiyingSender{client: other, ChatID: appConvA, UserID: "system"}
	handled, ok := dispatchMiddleware(js, "跑 "+name)
	if !handled || !ok {
		t.Fatalf("跨应用确认卡片应被处理 handled=%v ok=%v", handled, ok)
	}
	for _, method := range rec.methods() {
		if method == "message.send" {
			t.Fatal("跨应用确认卡片不得发出 message.send")
		}
	}
}

func TestWave6DingTalkTopicOwnership(t *testing.T) {
	setupAppPoolBucket(t, "wave6-dingtalk-owner")
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	const (
		acctParent = "00000000-0000-0000-0000-000000000421"
		appParentB = "00000000-0000-0000-0000-000000000422"
		acctTopic  = "00000000-0000-0000-0000-000000000423"
	)
	setupWave6RPCClient(t, "app-a")
	setupWave6RPCClient(t, "app-b")
	rememberAccountConv(acctParent)
	rememberConvApp(appParentB, "app-b")
	rememberAccountConv(acctTopic)

	ctx := context.Background()
	if _, err := dingTalk.ensureTopic(ctx, DingTalkConfig{PushAppID: "app-a", PushConversationID: acctParent}, DingTalkEvent{ConversationID: "ding-acct-1", Reason: "dm", Sender: "赵然"}); !errors.Is(err, errConversationAccountOnlyUser) {
		t.Fatalf("钉钉父会话为账号归属必须拒绝, got %v", err)
	}
	if _, err := dingTalk.ensureTopic(ctx, DingTalkConfig{PushAppID: "app-a", PushConversationID: appParentB}, DingTalkEvent{ConversationID: "ding-app-mismatch", Reason: "dm", Sender: "赵然"}); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("钉钉跨应用父会话必须拒绝, got %v", err)
	}

	if err := saveDingTalkTopic(dingTalkTopic{TopicID: acctTopic, ConversationID: "ding-existing", AppID: "app-a"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { forgetDingTalkTopic("ding-existing") })
	if err := dingTalk.pushEventToTopic(ctx, DingTalkConfig{PushAppID: "app-a"}, DingTalkEvent{ConversationID: "ding-existing", Reason: "dm", Sender: "赵然", Content: "hi"}); !errors.Is(err, errConversationAccountOnlyUser) {
		t.Fatalf("钉钉推送到账号话题必须拒绝, got %v", err)
	}
}
