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
