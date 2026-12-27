package gin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/securecookie"
	"github.com/gorilla/sessions"
	"jiying/middleware/core"
	"jiying/middleware/develop/users"
	"jiying/middleware/utils"
)

func setupSysBucket(t *testing.T, name string) core.Bucket {
	t.Helper()
	t.Setenv("JIYING_DATA", t.TempDir())
	t.Setenv("JIYING_SECRET_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	b, err := core.MakeBucket(name, 6)
	if err != nil {
		t.Fatal(err)
	}
	old := core.BucketApp
	core.BucketApp = b
	t.Cleanup(func() { core.BucketApp = old })
	return b
}

func setupLoginTest(t *testing.T, name string) {
	t.Helper()
	setupRouteTest(t, name, false)
}

func setupUserLoginTest(t *testing.T, name string) {
	t.Helper()
	setupRouteTest(t, name, true)
}

func setupRouteTest(t *testing.T, name string, withUsers bool) {
	t.Helper()
	setupSysBucket(t, name)
	oldStore, oldServer := core.SessionStore, core.Server
	oldUsers := append([]*users.User(nil), users.GetAll()...)
	oldExists := core.CurrentConsoleUserExists()
	users.SetUsers(nil)
	u := users.NewUser()
	u.ID = "admin"
	u.Disable = false
	u.NickName = "管理员"
	users.SetUsers([]*users.User{u})
	core.SetConsolePasswordVerifier(func(userID, password string) bool {
		u := users.VerifyPassword(userID, password)
		return u != nil && u.ID == userID && !u.Disable
	})
	core.SetConsoleUserExists(func(userID string) bool {
		return users.GetUser(userID) != nil
	})
	core.SessionStore = sessions.NewCookieStore(securecookie.GenerateRandomKey(32))
	core.Server = gin.New()
	initLogin()
	if withUsers {
		initUsers()
	}
	t.Cleanup(func() {
		core.SessionStore, core.Server = oldStore, oldServer
		for _, key := range []string{
			"twofa-login-legacy",
			"twofa-login-required",
			"twofa-login-recovery",
			"twofa-login-cancel",
			"twofa-login-expired",
			"twofa-login-epoch",
			"twofa-login-limit",
			"twofa-login-api-key",
			"twofa-login-origin",
		} {
			core.ResetLoginFailures("127.0.0.1|" + key)
			core.ResetLoginFailures("127.0.0.1|twofa-ip")
			core.ResetLoginFailures("2fa|127.0.0.1|" + key)
			core.ResetLoginFailures("2fa-mgmt|" + key)
		}
		core.SetConsolePasswordVerifier(nil)
		core.SetConsoleUserExists(oldExists)
		users.SetUsers(oldUsers)
	})
}

func createLoginUser(t *testing.T, username, password string) {
	t.Helper()
	oldUsers := append([]*users.User(nil), users.GetAll()...)
	u := users.NewUser()
	if err := u.Register(username, password, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		users.SetUsers(oldUsers)
	})
}

func directSessionCookies(t *testing.T, userID string) []*http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "console.example"
	sess, err := core.SessionStore.Get(req, "jiying_session")
	if err != nil {
		t.Fatal(err)
	}
	sess.Values["user"] = userID
	sess.Values["epoch"] = core.SessionEpoch(userID)
	if err := sess.Save(req, rec); err != nil {
		t.Fatal(err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("未签发测试会话 Cookie")
	}
	return cookies
}

func loginRequest(t *testing.T, method, path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "console.example"
	req.RemoteAddr = "127.0.0.1:12345"
	if body != "" || method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	core.Server.ServeHTTP(rec, req)
	return rec
}

func currentLoginCookies(t *testing.T, rec *httptest.ResponseRecorder) []*http.Cookie {
	t.Helper()
	return rec.Result().Cookies()
}

func loginClientIP() string {
	return utils.GetClientIP(nil)
}

func TestSensitiveBucketKey(t *testing.T) {
	for _, k := range []string{"session_key", "SESSION_KEY", "plugincfg:demo", "api_key"} {
		if !sensitiveBucketKey(k) {
			t.Fatalf("%q 应判定为敏感键", k)
		}
	}
	for _, k := range []string{"appName", "icp", "masters", ""} {
		if sensitiveBucketKey(k) {
			t.Fatalf("%q 不应判定为敏感键", k)
		}
	}
}

func TestRequireConsoleMasterDeniesAnonymous(t *testing.T) {
	old := core.SessionStore
	core.SessionStore = sessions.NewCookieStore(securecookie.GenerateRandomKey(32))
	t.Cleanup(func() { core.SessionStore = old })

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/buckets", nil)

	requireConsoleMaster()(c)

	if !c.IsAborted() || w.Code != http.StatusForbidden {
		t.Fatalf("匿名访问应被拒绝, aborted=%v code=%d", c.IsAborted(), w.Code)
	}
}

func TestRequireConsoleRoleDeniesAnonymous(t *testing.T) {
	old := core.SessionStore
	core.SessionStore = sessions.NewCookieStore(securecookie.GenerateRandomKey(32))
	t.Cleanup(func() { core.SessionStore = old })

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/dependencies", nil)

	requireConsoleRole(core.RoleOps)(c)

	if !c.IsAborted() || w.Code != http.StatusForbidden {
		t.Fatalf("匿名访问应被拒绝, aborted=%v code=%d", c.IsAborted(), w.Code)
	}
}

func TestGetSystemKeyBlocksSessionKey(t *testing.T) {
	b := setupSysBucket(t, "sys-key-test")
	b.Set("session_key", "super-secret-signing-key")

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/system/session_key", nil)
	c.Params = gin.Params{{Key: "key", Value: "session_key"}}
	getSystemKey(c)

	if w.Code != http.StatusForbidden {
		t.Fatalf("读取 session_key 应返回 403, got %d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "super-secret-signing-key") {
		t.Fatal("响应不应包含会话签名密钥")
	}
}

func TestBucketSummaryHidesSensitive(t *testing.T) {
	b := setupSysBucket(t, "sys-summary-test")
	b.Set("session_key", "super-secret-signing-key")
	b.Set("appName", "demo")

	got := bucketSummary(b)
	if strings.Contains(got, "session_key") || strings.Contains(got, "super-secret-signing-key") {
		t.Fatalf("摘要不应包含敏感键: %q", got)
	}
	if !strings.Contains(got, "appName = demo") {
		t.Fatalf("摘要应保留普通键: %q", got)
	}
}

func TestSaveSystemParamsRejectsProtectedKeys(t *testing.T) {
	b := setupSysBucket(t, "sys-params-test")
	b.Set("masters", "boss")

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body := "masters=hacker&jiying_roles=x&session_key=leak&appName=demo"
	c.Request = httptest.NewRequest(http.MethodPost, "/system/params", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	saveSystemParams(c)

	if got := b.GetString("masters"); got != "boss" {
		t.Fatalf("masters 不应被改写, got %q", got)
	}
	if got := b.GetString("session_key"); got != "" {
		t.Fatalf("session_key 不应被写入, got %q", got)
	}
	if got := b.GetString("appName"); got != "demo" {
		t.Fatalf("普通参数应写入, got %q", got)
	}
}
