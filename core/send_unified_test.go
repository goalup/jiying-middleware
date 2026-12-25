package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSendMessageDryRunAndIdentity(t *testing.T) {
	setupAppPoolBucket(t, "send-unified-identity")
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	conv := "47f5c179-5d06-42fd-8a06-736866d190e0"
	rememberAccountConv(conv)
	old := sendUserCall
	defer func() { sendUserCall = old }()
	sendUserCall = func(ctx context.Context, method, path string, body any) ([]byte, error) {
		return []byte(`{"data":{"message":{"id":"m-1"}}}`), nil
	}
	out, err := SendMessage(context.Background(), SendOptions{ConversationID: conv, Text: "重置", Identity: "auto", DryRun: true})
	if err != nil || out.Identity != "user" || out.Channel != conversationChannelAccount || out.Sent {
		t.Fatalf("纯账号会话 auto 应解析为账号身份: %+v %v", out, err)
	}
	if _, err := SendMessage(context.Background(), SendOptions{ConversationID: conv, Text: "重置", Identity: "app", DryRun: true}); err == nil {
		t.Fatal("纯账号会话不应允许应用身份")
	}
	out, err = SendMessage(context.Background(), SendOptions{ConversationID: conv, Text: "重置", Identity: "user", DryRun: true})
	if err != nil || out.Identity != "user" || out.Sent {
		t.Fatalf("显式 user 预演失败: %+v %v", out, err)
	}
	unknown := "00000000-0000-0000-0000-000000000199"
	if _, err := SendMessage(context.Background(), SendOptions{ConversationID: unknown, Text: "重置", Identity: "user", DryRun: true}); err == nil {
		t.Fatal("未知归属会话必须失败关闭")
	}
	if _, err := SendMessage(context.Background(), SendOptions{ConversationID: conv, Text: "重置", Identity: "user"}); err != nil {
		t.Fatalf("显式 user 发送不应失败: %v", err)
	}
}

func TestSendTextAsUserPayload(t *testing.T) {
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	conv := "47f5c179-5d06-42fd-8a06-736866d190e0"
	rememberAccountConv(conv)
	old := sendUserCall
	defer func() { sendUserCall = old }()
	var gotPath string
	var gotBody map[string]any
	sendUserCall = func(ctx context.Context, method, path string, body any) ([]byte, error) {
		gotPath = path
		raw, _ := json.Marshal(body)
		_ = json.Unmarshal(raw, &gotBody)
		return []byte(`{"data":{"message":{"id":"m-1"}}}`), nil
	}
	id, err := SendTextAsUser(context.Background(), conv, "", "重置")
	if err != nil || id != "m-1" {
		t.Fatalf("发送失败: %q %v", id, err)
	}
	if !strings.HasSuffix(gotPath, "/messages") {
		t.Fatalf("请求路径错误: %s", gotPath)
	}
	body, _ := gotBody["body"].(map[string]any)
	if body["type"] != "text" || body["content"] != "重置" {
		t.Fatalf("消息体错误: %+v", gotBody)
	}
	if cid, _ := gotBody["client_message_id"].(string); len(cid) != 36 {
		t.Fatalf("client_message_id 非法: %q", cid)
	}
}

func TestSendMessageExplicitAppRoute(t *testing.T) {
	setupAppPoolBucket(t, "send-unified-explicit-app")
	const (
		unkConv = "00000000-0000-0000-0000-000000000501"
		appConv = "00000000-0000-0000-0000-000000000502"
	)
	setupWave6RPCClient(t, "app-a")
	setupWave6RPCClient(t, "app-b")
	rememberConvApp(appConv, "app-a")

	if _, err := SendMessage(context.Background(), SendOptions{ConversationID: unkConv, Text: "hi"}); !errors.Is(err, errConversationUnknown) {
		t.Fatalf("未知会话无 app_id 必须拒绝, got %v", err)
	}
	out, err := SendMessage(context.Background(), SendOptions{ConversationID: unkConv, Text: "hi", AppID: "app-a"})
	if err != nil || !out.Sent || out.Identity != "app" || out.AppID != "app-a" || out.Channel != conversationChannelApp {
		t.Fatalf("未知会话显式 app_id 应允许: %+v %v", out, err)
	}
	if _, err := SendMessage(context.Background(), SendOptions{ConversationID: appConv, Text: "hi", AppID: "app-b"}); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("app 会话跨应用 app_id 必须拒绝, got %v", err)
	}
}
