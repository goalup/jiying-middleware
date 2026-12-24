package core

import (
	"encoding/json"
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

func TestConnectTestAccountRejectsStoredTokenOnDifferentBaseWithoutPassword(t *testing.T) {
	setupAccountPoolBucket(t, "acct-test-other-base")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var hits int
	srvS2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"data":{"email":"same@example.com"}}`))
	}))
	defer srvS2.Close()
	if err := saveAccountConns([]AccountConn{{
		BaseURL: "https://s1.example.com", Email: "same@example.com", Secret: "old-secret",
	}}); err != nil {
		t.Fatal(err)
	}
	SetUserSession("same@example.com", "tok-stored")
	saveUserToken("same@example.com", "tok-stored")
	before := sessionSnapshot()
	c, rec := newFormContext(http.MethodPost, "/jiying/api/connect/test-account", map[string]string{
		"email": "same@example.com", "base_url": srvS2.URL,
	})
	connectTestAccount(c)
	if hits != 0 {
		t.Fatalf("更换地址且未填密码时不得访问目标服务，hits=%d", hits)
	}
	if !strings.Contains(rec.Body.String(), "测试其他地址时请填写密码") {
		t.Fatalf("应要求填写密码，body=%s", rec.Body.String())
	}
	after := sessionSnapshot()
	if after.Email != before.Email || after.Token != before.Token || after.BaseURL != before.BaseURL {
		t.Fatalf("测试失败不得改变全局会话: before=%+v after=%+v", before, after)
	}
}

func TestConnectTestAccountNewBaseNeverSendsStoredCredentials(t *testing.T) {
	setupAccountPoolBucket(t, "acct-test-new-base-creds")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var loginAuth, loginPassword, meAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/client/auth/login":
			loginAuth = r.Header.Get("Authorization")
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			loginPassword = body["password"]
			_, _ = w.Write([]byte(`{"data":{"mobile_session":"tok-new-base"}}`))
		case "/api/client/me":
			meAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"data":{"email":"same@example.com"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	if err := saveAccountConns([]AccountConn{{
		BaseURL: "https://s1.example.com", Email: "same@example.com", Secret: "old-secret",
	}}); err != nil {
		t.Fatal(err)
	}
	SetUserSession("same@example.com", "tok-stored")
	saveUserToken("same@example.com", "tok-stored")
	c, rec := newFormContext(http.MethodPost, "/jiying/api/connect/test-account", map[string]string{
		"email": "same@example.com", "base_url": srv.URL, "password": "form-secret",
	})
	connectTestAccount(c)
	if !strings.Contains(rec.Body.String(), `"tested":true`) {
		t.Fatalf("显式密码测试应成功，body=%s", rec.Body.String())
	}
	if loginAuth != "" || meAuth != "Bearer tok-new-base" || loginPassword != "form-secret" {
		t.Fatalf("新地址只可用表单凭据做临时登录: loginAuth=%q loginPassword=%q meAuth=%q", loginAuth, loginPassword, meAuth)
	}
	if strings.Contains(loginPassword, "old-secret") || meAuth == "Bearer tok-stored" {
		t.Fatal("新地址测试不得外发已存密码或 token")
	}
}

func TestConnectTestAccountCodeLoginOnDifferentBaseRequiresNewCode(t *testing.T) {
	setupAccountPoolBucket(t, "acct-test-code-other-base")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"data":{"email":"code@example.com"}}`))
	}))
	defer srv.Close()
	if err := saveAccountConns([]AccountConn{{
		BaseURL: "https://s1.example.com", Email: "code@example.com", CodeLogin: true,
	}}); err != nil {
		t.Fatal(err)
	}
	SetUserSession("code@example.com", "tok-code")
	saveUserToken("code@example.com", "tok-code")
	c, rec := newFormContext(http.MethodPost, "/jiying/api/connect/test-account", map[string]string{
		"email": "code@example.com", "base_url": srv.URL,
	})
	connectTestAccount(c)
	if hits != 0 {
		t.Fatalf("验证码账号更换地址且未填密码时不得发起请求，hits=%d", hits)
	}
	if !strings.Contains(rec.Body.String(), "重新获取验证码") {
		t.Fatalf("应提示重新获取验证码，body=%s", rec.Body.String())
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
