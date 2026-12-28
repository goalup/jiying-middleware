package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestResolveUpstreamAssetURL(t *testing.T) {
	cases := []struct {
		base, raw, want string
	}{
		{"https://jiying.example", "/assets/avatars/a.png", "https://jiying.example/assets/avatars/a.png"},
		{"https://jiying.example/console", "assets/a.png", "https://jiying.example/assets/a.png"},
		{"wss://ws.example/api/app/ws", "/assets/apps/a.webp", "https://ws.example/assets/apps/a.webp"},
		{"ws://localhost:8080/ws", "//cdn.example/a.png", "http://cdn.example/a.png"},
		{"https://jiying.example", "https://cdn.example/a.png", "https://cdn.example/a.png"},
		{"https://jiying.example", "data:image/png;base64,AAAA", "data:image/png;base64,AAAA"},
		{"https://jiying.example", "javascript:alert(1)", ""},
		{"", "/assets/avatars/a.png", ""},
	}
	for _, tc := range cases {
		if got := resolveUpstreamAssetURL(tc.base, tc.raw); got != tc.want {
			t.Fatalf("resolveUpstreamAssetURL(%q, %q) = %q, want %q", tc.base, tc.raw, got, tc.want)
		}
	}
}

func TestParseAccountProfileForBaseResolvesRelativeAvatar(t *testing.T) {
	raw := []byte(`{"data":{"user":{"id":"u-1","email":"a@b.c","nickname":"Alice","avatar":"/assets/avatars/a.png"}}}`)
	got := parseAccountProfileForBase(raw, "https://jiying.example")
	if got.AvatarURL != "https://jiying.example/assets/avatars/a.png" {
		t.Fatalf("relative avatar must resolve against account origin, got %q", got.AvatarURL)
	}
}

func TestAppsGetResolvesRelativeAvatar(t *testing.T) {
	client, _ := rpcTestClient(t, func(method string, _ json.RawMessage) (bool, string, json.RawMessage) {
		if method == "apps.get" {
			return true, "", json.RawMessage(`{"app":{"id":"app-a","name":"助手","avatar":"/assets/apps/a.webp"}}`)
		}
		return false, "unexpected", nil
	})
	app, err := client.AppsGet(rpcCtx(t), "app-a")
	if err != nil {
		t.Fatal(err)
	}
	if app.Avatar != "http://example/assets/apps/a.webp" {
		t.Fatalf("app avatar must resolve against ws origin, got %q", app.Avatar)
	}
}

func TestMergedConversationListNormalizesAssetsAndAttachesProfile(t *testing.T) {
	setupAppPoolBucket(t, "wave23-merged-conv")
	saveRelayConn(RelayConn{Account: AccountConn{BaseURL: "https://jiying.example", Email: "u@example.com", Secret: "pw"}})
	SetUserSession("u@example.com", "tok")
	defer SetUserSession("", "")
	oldFetch, oldList := testFetchAccountConversations, testListAppConversations
	defer func() { testFetchAccountConversations, testListAppConversations = oldFetch, oldList }()
	testFetchAccountConversations = func(context.Context) ([]byte, error) {
		return []byte(`{"data":{"conversations":[{"id":"conv-account","name":"账号会话","type":"direct","avatar":"/assets/avatars/conv.png","members":[{"id":"u-1","type":"user","nickname":"对方","avatar":"/assets/avatars/u1.png"},{"id":"self","type":"user","nickname":"我","avatar":"/assets/avatars/self.png"}]}]}}`), nil
	}
	testListAppConversations = func(context.Context, string) ([]JiyingConversation, error) {
		return []JiyingConversation{
			{ID: "conv-account", Name: "账号会话", Type: "direct", MemberCount: 2},
			{ID: "conv-app", Name: "应用会话", Type: "direct", MemberCount: 2},
		}, nil
	}
	setupWave6RPCClient(t, "app-a")
	peer := &conversationPerson{ID: "u-2", Type: "user", Nickname: "应用侧用户", Avatar: "https://cdn.example/u2.png"}
	storeConversationProfile(conversationProfile{ConversationID: "conv-app", Channel: conversationChannelApp, AppID: "app-a", Peer: peer, Members: []conversationPerson{*peer}})
	raw, err := mergedConversationList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		Conversations []map[string]any `json:"conversations"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	byID := map[string]map[string]any{}
	for _, row := range root.Conversations {
		byID[row["id"].(string)] = row
	}
	acct := byID["conv-account"]
	if acct["avatar"] != "https://jiying.example/assets/avatars/conv.png" {
		t.Fatalf("account conversation avatar not normalized: %v", acct["avatar"])
	}
	members, _ := acct["members"].([]any)
	if len(members) != 2 || members[0].(map[string]any)["avatar"] != "https://jiying.example/assets/avatars/u1.png" {
		t.Fatalf("member avatars not normalized: %+v", members)
	}
	appRow := byID["conv-app"]
	if appRow["avatar"] != "https://cdn.example/u2.png" {
		t.Fatalf("cached app peer avatar should attach to conversation row: %+v", appRow)
	}
	if _, ok := appRow["peer"].(map[string]any); !ok {
		t.Fatalf("cached peer should attach to app conversation row: %+v", appRow)
	}
}

func TestEnrichAppMessagesFillsSenderAvatarAndCachesUser(t *testing.T) {
	client, rec := rpcTestClient(t, func(method string, _ json.RawMessage) (bool, string, json.RawMessage) {
		if method == "users.get" {
			return true, "", json.RawMessage(`{"user":{"id":"u-1","name":"Alice","nickname":"小爱","email":"a@b.c","avatar":"/assets/avatars/u1.png"}}`)
		}
		return false, "unexpected", nil
	})
	msgs := []JiyingMessage{{ID: "m1", Sender: JiyingMessageSender{ID: "u-1", Type: "user", Name: "Alice", Nickname: "小爱"}}}
	enriched, persons := enrichAppMessages(context.Background(), "app-a", client, msgs)
	if len(enriched) != 1 || enriched[0].Sender.Avatar != "http://example/assets/avatars/u1.png" {
		t.Fatalf("sender avatar missing: %+v", enriched)
	}
	if len(persons) != 1 || persons[0].Nickname != "小爱" || persons[0].Avatar != "http://example/assets/avatars/u1.png" {
		t.Fatalf("person enrichment mismatch: %+v", persons)
	}
	_, _ = enrichAppMessages(context.Background(), "app-a", client, msgs)
	count := 0
	for _, m := range rec.methods() {
		if m == "users.get" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("users.get should be cached, got %d calls", count)
	}
}

func TestAppMessageFallbackIncludesEnrichedSenderAndPeer(t *testing.T) {
	setupAppPoolBucket(t, "wave23-app-msg-enrich")
	const conv = "00000000-0000-0000-0000-000000000701"
	client, _ := rpcTestClient(t, func(method string, _ json.RawMessage) (bool, string, json.RawMessage) {
		switch method {
		case "conversation.messages.list":
			return true, "", json.RawMessage(`{"messages":[{"id":"m1","seq":1,"summary":"你好","body":{"type":"text","content":"你好"},"sender":{"id":"u-9","type":"user","name":"Bob","nickname":"小博"}}]}`)
		case "users.get":
			return true, "", json.RawMessage(`{"user":{"id":"u-9","name":"Bob","nickname":"小博","email":"bob@example.com","avatar":"/assets/avatars/u9.png"}}`)
		}
		return false, "unexpected", nil
	})
	appConnPool.mu.Lock()
	appConnPool.items["app-a"] = &appRuntime{cfg: AppConn{AppID: "app-a"}, client: client}
	appConnPool.defaultID = "app-a"
	appConnPool.syncDefaultLocked()
	appConnPool.mu.Unlock()
	rememberConvApp(conv, "app-a")
	rememberConversationSummary("app-a", JiyingConversation{ID: conv, Name: "小博", Type: "direct", MemberCount: 2})
	profile, err := loadAppConversationProfile(context.Background(), client, "app-a", conv, true)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Peer == nil || profile.Peer.ID != "u-9" || profile.Peer.Nickname != "小博" || !strings.HasSuffix(profile.Peer.Avatar, "/assets/avatars/u9.png") {
		t.Fatalf("direct app conversation peer enrichment mismatch: %+v", profile.Peer)
	}
}

func TestMediaSendIdentityIsolationAndTemporaryApp(t *testing.T) {
	setupAppPoolBucket(t, "wave23-media-identity")
	const (
		appConv  = "00000000-0000-0000-0000-000000000711"
		acctConv = "00000000-0000-0000-0000-000000000712"
		unkConv  = "00000000-0000-0000-0000-000000000713"
	)
	setupWave6RPCClient(t, "app-a")
	rememberConvApp(appConv, "app-a")
	rememberAccountConv(acctConv)

	// 应用身份不能引用账号上传的临时文件，只接受公网 URL。
	if _, err := buildImageMessageForTarget(context.Background(), appConv, "fid-1", "", "", sendTarget{Identity: "app", Channel: conversationChannelApp, AppID: "app-a"}); err == nil || !strings.Contains(err.Error(), "应用身份不支持") {
		t.Fatalf("app identity must reject account temp file, got %v", err)
	}
	msg, err := buildImageMessageForTarget(context.Background(), appConv, "https://cdn.example/a.png", "hi", "", sendTarget{Identity: "app", Channel: conversationChannelApp, AppID: "app-a"})
	if err != nil || msg["content"] != "https://cdn.example/a.png" {
		t.Fatalf("app identity url image failed: %+v %v", msg, err)
	}
	out, err := SendMediaMessage(context.Background(), SendMediaOptions{ConversationID: appConv, Identity: "app", Message: msg, Text: "image: hi"})
	if err != nil || !out.Sent || out.Identity != "app" || out.MessageID != "m-1" || out.Channel != conversationChannelApp {
		t.Fatalf("app media send mismatch: %+v %v", out, err)
	}

	// 账号归属会话用应用身份媒体发送必须被拒绝。
	if _, err := SendMediaMessage(context.Background(), SendMediaOptions{ConversationID: acctConv, Identity: "app", Message: msg}); err == nil {
		t.Fatal("account conversation must reject app media send")
	}

	// 未知归属会话主控临时指定应用可发送 URL 媒体，且不会固化会话归属。
	out, err = SendMediaMessage(context.Background(), SendMediaOptions{ConversationID: unkConv, Identity: "app", AppID: "app-a", Message: msg})
	if err != nil || !out.Sent || out.AppID != "app-a" {
		t.Fatalf("unknown conversation temporary app media send failed: %+v %v", out, err)
	}
	if route := ResolveConversationRoute(unkConv); route.Channel != conversationChannelUnknown {
		t.Fatalf("temporary send must not persist conversation owner: %+v", route)
	}
}

func TestSendMediaHandlersIdentityAndUploadGuard(t *testing.T) {
	setupAppPoolBucket(t, "wave23-media-handler")
	gin.SetMode(gin.TestMode)
	const (
		appConv  = "00000000-0000-0000-0000-000000000721"
		acctConv = "00000000-0000-0000-0000-000000000722"
		unkConv  = "00000000-0000-0000-0000-000000000723"
	)
	SetUserSession("user@example.com", "tok")
	defer SetUserSession("", "")
	rememberConvApp(appConv, "app-a")
	rememberAccountConv(acctConv)
	oldUser := sendUserCall
	defer func() { sendUserCall = oldUser }()
	var gotUserBody map[string]any
	sendUserCall = func(_ context.Context, method, path string, body any) ([]byte, error) {
		raw, _ := json.Marshal(body)
		_ = json.Unmarshal(raw, &gotUserBody)
		return []byte(`{"data":{"message":{"id":"m-user"}}}`), nil
	}
	client, rec := rpcTestClient(t, func(method string, _ json.RawMessage) (bool, string, json.RawMessage) {
		if method == "message.send" {
			return true, "", json.RawMessage(`{"message":{"id":"m-app"}}`)
		}
		return false, "unexpected", nil
	})
	appConnPool.mu.Lock()
	appConnPool.items["app-a"] = &appRuntime{cfg: AppConn{AppID: "app-a"}, client: client}
	appConnPool.defaultID = "app-a"
	appConnPool.syncDefaultLocked()
	appConnPool.mu.Unlock()

	call := func(convID, identity, appID, mediaURL, fileID string, handler gin.HandlerFunc) map[string]any {
		form := url.Values{"conversation_id": {convID}, "identity": {identity}, "url": {mediaURL}, "file_id": {fileID}}
		if appID != "" {
			form.Set("app_id", appID)
		}
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/jiying/api/send/image", strings.NewReader(form.Encode()))
		c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		c.Set(ctxAPIKeyScope, RoleMaster)
		handler(c)
		var resp map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
			t.Fatalf("response parse: %v body=%s", err, recorder.Body.String())
		}
		return resp
	}

	// 账号会话：identity=user 正常走账号发送。
	resp := call(acctConv, "user", "", "https://cdn.example/a.png", "", jiyingAPISendImage)
	if resp["code"].(float64) != 200 {
		t.Fatalf("account media failed: %v", resp)
	}
	body, _ := gotUserBody["body"].(map[string]any)
	if body["type"] != "image" || body["content"] != "https://cdn.example/a.png" {
		t.Fatalf("account media payload mismatch: %+v", gotUserBody)
	}
	if data, _ := resp["data"].(map[string]any); data["identity"] != "user" {
		t.Fatalf("account media identity mismatch: %v", resp["data"])
	}

	// 应用会话：identity=app 正常走应用 RPC。
	resp = call(appConv, "app", "", "https://cdn.example/b.png", "", jiyingAPISendImage)
	if resp["code"].(float64) != 200 {
		t.Fatalf("app media failed: %v", resp)
	}
	var sendPayload struct {
		Message map[string]any `json:"message"`
	}
	if err := json.Unmarshal(rec.payload("message.send"), &sendPayload); err != nil || sendPayload.Message["type"] != "image" {
		t.Fatalf("app media send payload mismatch: %v %+v", err, sendPayload)
	}
	if data, _ := resp["data"].(map[string]any); data["identity"] != "app" || data["message_id"] != "m-app" {
		t.Fatalf("app media identity mismatch: %v", resp["data"])
	}

	// 应用身份引用账号临时文件必须在任何发送前被拒绝。
	resp = call(appConv, "app", "", "", "fid-1", jiyingAPISendImage)
	if resp["code"].(float64) == 200 || !strings.Contains(resp["msg"].(string), "应用身份不支持") {
		t.Fatalf("app temp file must be rejected: %v", resp)
	}

	// 未知归属会话：主控显式 app_id 可临时发送 URL 媒体，且不落归属。
	resp = call(unkConv, "app", "app-a", "https://cdn.example/c.png", "", jiyingAPISendImage)
	if resp["code"].(float64) != 200 {
		t.Fatalf("unknown temp app media failed: %v", resp)
	}
	if route := ResolveConversationRoute(unkConv); route.Channel != conversationChannelUnknown {
		t.Fatalf("temporary media send must not persist route: %+v", route)
	}

	// 上传接口对应用身份直接拒绝。
	form := url.Values{"identity": {"app"}, "name": {"a.txt"}, "data_base64": {"aGVsbG8="}}
	uploadRec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(uploadRec)
	c.Request = httptest.NewRequest(http.MethodPost, "/jiying/api/upload", strings.NewReader(form.Encode()))
	c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Set(ctxAPIKeyScope, RoleOps)
	jiyingAPIUpload(c)
	var upResp map[string]any
	_ = json.Unmarshal(uploadRec.Body.Bytes(), &upResp)
	if upResp["code"].(float64) == 200 || !strings.Contains(upResp["msg"].(string), "应用身份不支持") {
		t.Fatalf("app upload must be rejected: %v", upResp)
	}
}
