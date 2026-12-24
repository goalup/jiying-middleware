package core

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestMaskedSentinel(t *testing.T) {
	cases := map[string]bool{
		"":                       true,
		"wss://********":         true,
		"https://********":       true,
		"wss://********/ws":      true,
		"wss://relay.example/ws": false,
		"not-a-url":              false,
	}
	for in, want := range cases {
		if got := maskedSentinel(in); got != want {
			t.Fatalf("maskedSentinel(%q)=%v want %v", in, got, want)
		}
	}
}

func TestResolveAppWSURLFallsBackOnMask(t *testing.T) {
	setupAccountPoolBucket(t, "app-wsurl-mask")
	saveAppConns([]AppConn{{WSURL: "wss://relay.example/api/app/ws", AppID: "app-1", AppSecret: "s1"}})

	if got := resolveAppWSURL("wss://********", "app-1"); got != "wss://relay.example/api/app/ws" {
		t.Fatalf("掩码应回退到已存地址, got %q", got)
	}
	if got := resolveAppWSURL("", "app-1"); got != "wss://relay.example/api/app/ws" {
		t.Fatalf("空值应回退到已存地址, got %q", got)
	}
	if got := resolveAppWSURL("wss://new.example/ws", "app-1"); got != "wss://new.example/ws" {
		t.Fatalf("真实地址应原样保留, got %q", got)
	}
	if got := resolveAppWSURL("wss://********", "unknown"); got != "" {
		t.Fatalf("未存应用不应编造地址, got %q", got)
	}
}

func TestResolveAccountBaseURLFallsBackOnMask(t *testing.T) {
	setupAccountPoolBucket(t, "acct-baseurl-mask")
	if err := SyncAccountConn(AccountConn{BaseURL: "https://chat.example", Email: "a@example.com", Secret: "s"}); err != nil {
		t.Fatal(err)
	}
	if got := resolveAccountBaseURL("https://********", "a@example.com"); got != "https://chat.example" {
		t.Fatalf("掩码应回退到已存地址, got %q", got)
	}
	if got := resolveAccountBaseURL("", "a@example.com"); got != "https://chat.example" {
		t.Fatalf("空值应回退到已存地址, got %q", got)
	}
	if got := resolveAccountBaseURL("https://new.example/", "a@example.com"); got != "https://new.example" {
		t.Fatalf("真实地址应去掉尾斜杠, got %q", got)
	}
	if got := resolveAccountBaseURL("", "other@example.com"); got != "" {
		t.Fatalf("未保存邮箱不应借用其他账号地址, got %q", got)
	}
}

func TestStripURLCredentials(t *testing.T) {
	cases := map[string]string{
		"":                                 "",
		"https://chat.example":             "https://chat.example",
		"https://u:p@chat.example:8443/v1": "https://chat.example:8443/v1",
		"http://token@127.0.0.1:20080":     "http://127.0.0.1:20080",
		"not-a-url":                        "not-a-url",
	}
	for in, want := range cases {
		if got := stripURLCredentials(in); got != want {
			t.Fatalf("stripURLCredentials(%q)=%q want %q", in, got, want)
		}
	}
}

func TestResolveAccountBaseURLUsesSubmittedEmail(t *testing.T) {
	setupAccountPoolBucket(t, "acct-baseurl-email")
	if err := saveAccountConns([]AccountConn{
		{BaseURL: "https://a.example", Email: "a@example.com", Secret: "pa"},
		{BaseURL: "https://b.example", Email: "b@example.com", Secret: "pb"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := resolveAccountBaseURL("https://********", " B@example.com "); got != "https://b.example" {
		t.Fatalf("应按提交邮箱解析地址, got %q", got)
	}
}

func TestConnectTestAccountTargetsRequestedAccountWithoutChangingSession(t *testing.T) {
	setupAccountPoolBucket(t, "acct-test-target")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	// 该测试需要一个在线账号会话，但目标是另一个账号；诊断不得切换 active/logged-in。
	old := sendUserCall
	defer func() { sendUserCall = old }()
	if err := saveAccountConns([]AccountConn{
		{BaseURL: "https://active.example", Email: "active@example.com", Secret: "pa"},
		{BaseURL: "https://target.example", Email: "target@example.com", Secret: "pb", CodeLogin: true},
	}); err != nil {
		t.Fatal(err)
	}
	setActiveAccountEmail("active@example.com")
	SetUserSession("active@example.com", "tok-active")
	saveUserToken("active@example.com", "tok-active")
	before := sessionSnapshot()
	if got := UserSessionEmail(); got != "active@example.com" {
		t.Fatalf("前置会话错误: %q", got)
	}
	// 验证码账号没有 token 时，测试请求应明确报错，且不改变当前会话。
	c, rec := newFormContext(http.MethodPost, "/jiying/api/connect/test-account", map[string]string{"email": "target@example.com", "base_url": "https://********"})
	connectTestAccount(c)
	if !strings.Contains(rec.Body.String(), "验证码") {
		t.Fatalf("验证码账号无 token 应明确提示, body=%s", rec.Body.String())
	}
	after := sessionSnapshot()
	if after.Email != before.Email || after.Token != before.Token || after.BaseURL != before.BaseURL || after.Client != before.Client {
		t.Fatalf("诊断不应改变当前会话: before=%+v after=%+v", before, after)
	}
}

func TestConnectTestAccountProbesTargetURL(t *testing.T) {
	setupAccountPoolBucket(t, "acct-test-target-url")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":{"email":"target@example.com"}}`))
	}))
	defer srv.Close()
	if err := saveAccountConns([]AccountConn{{BaseURL: srv.URL, Email: "target@example.com", Secret: "pw"}}); err != nil {
		t.Fatal(err)
	}
	SetUserSession("target@example.com", "tok-target")
	saveUserToken("target@example.com", "tok-target")
	before := sessionSnapshot()
	c, _ := newFormContext(http.MethodPost, "/jiying/api/connect/test-account", map[string]string{"email": "target@example.com", "base_url": "https://********"})
	connectTestAccount(c)
	if gotPath != "/api/client/me" || gotAuth != "Bearer tok-target" {
		t.Fatalf("测试应走目标账号快照: path=%q auth=%q", gotPath, gotAuth)
	}
	after := sessionSnapshot()
	if after.Email != before.Email || after.Token != before.Token || after.Client != before.Client {
		t.Fatalf("测试不得改变全局会话: before=%+v after=%+v", before, after)
	}
}

func newFormContext(method, target string, form map[string]string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	values := url.Values{}
	for k, v := range form {
		values.Set(k, v)
	}
	req := httptest.NewRequest(method, target, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Request = req
	_ = req.ParseForm()
	return c, rec
}
