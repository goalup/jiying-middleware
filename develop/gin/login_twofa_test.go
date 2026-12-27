package gin

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"jiying/middleware/core"
	"jiying/middleware/develop/users"
)

const loginTwoFAPassword = "TwoFA-Login-9"

func setupLoginTwoFAServer(t *testing.T, name string) *gin.Engine {
	t.Helper()
	fullServer := core.Server
	setupLoginTest(t, name)
	return fullServer
}

func loginForm(username, password string) string {
	return url.Values{"username": {username}, "password": {password}}.Encode()
}

func decodeLoginJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("响应不是 JSON: %v body=%s", err, rec.Body.String())
	}
	return payload
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func serverFormRequest(t *testing.T, engine *gin.Engine, method, path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "console.example"
	req.RemoteAddr = "127.0.0.1:12345"
	if body != "" || method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func testTOTPCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil || len(raw) == 0 {
		t.Fatalf("TOTP 密钥无效: %v", err)
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(at.Unix()/30))
	mac := hmac.New(sha1.New, raw)
	_, _ = mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 |
		uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 |
		uint32(sum[offset+3])
	return fmt.Sprintf("%06d", value%1000000)
}

func enableLoginTwoFA(t *testing.T, fullServer *gin.Engine, username, password string) (string, []string, []*http.Cookie) {
	t.Helper()
	legacy := loginRequest(t, http.MethodPost, "/login", loginForm(username, password), nil)
	payload := decodeLoginJSON(t, legacy)
	if payload["code"] != float64(200) || payload["data"] != nil {
		t.Fatalf("启用前单因素登录失败: %s", legacy.Body.String())
	}
	sessionCookies := legacy.Result().Cookies()
	if findCookie(sessionCookies, "jiying_session") == nil {
		t.Fatal("单因素登录未签发会话")
	}

	setupRec := serverFormRequest(t, fullServer, http.MethodPost, "/jiying/api/security/2fa/setup",
		url.Values{"password": {password}}.Encode(), sessionCookies)
	setupPayload := decodeLoginJSON(t, setupRec)
	if setupPayload["code"] != float64(200) {
		t.Fatalf("2FA setup 失败: %s", setupRec.Body.String())
	}
	data, _ := setupPayload["data"].(map[string]any)
	secret, _ := data["secret"].(string)
	if secret == "" {
		t.Fatalf("2FA setup 未返回密钥: %s", setupRec.Body.String())
	}

	code := testTOTPCode(t, secret, time.Now())
	enableRec := serverFormRequest(t, fullServer, http.MethodPost, "/jiying/api/security/2fa/enable",
		url.Values{"code": {code}}.Encode(), sessionCookies)
	enablePayload := decodeLoginJSON(t, enableRec)
	if enablePayload["code"] != float64(200) {
		t.Fatalf("2FA enable 失败: %s", enableRec.Body.String())
	}
	enableData, _ := enablePayload["data"].(map[string]any)
	rawCodes, _ := enableData["recovery_codes"].([]any)
	if len(rawCodes) != 10 {
		t.Fatalf("恢复码数量异常: %s", enableRec.Body.String())
	}
	codes := make([]string, 0, len(rawCodes))
	for _, raw := range rawCodes {
		code, _ := raw.(string)
		if code == "" {
			t.Fatalf("恢复码为空: %s", enableRec.Body.String())
		}
		codes = append(codes, code)
	}
	_ = fullServer
	return secret, codes, sessionCookies
}

func startTwoFALogin(t *testing.T, username, password string) *http.Cookie {
	t.Helper()
	rec := loginRequest(t, http.MethodPost, "/login", loginForm(username, password), nil)
	payload := decodeLoginJSON(t, rec)
	if payload["code"] != float64(200) {
		t.Fatalf("密码登录失败: %s", rec.Body.String())
	}
	data, _ := payload["data"].(map[string]any)
	if required, _ := data["two_factor_required"].(bool); !required {
		t.Fatalf("应返回两步验证挑战: %s", rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if findCookie(cookies, "jiying_session") != nil {
		t.Fatal("未完成两步验证前不得签发会话")
	}
	challenge := findCookie(cookies, "jiying_2fa_challenge")
	if challenge == nil {
		t.Fatal("未签发两步验证挑战 Cookie")
	}
	return challenge
}

func completeTwoFALogin(t *testing.T, challenge *http.Cookie, code string) *httptest.ResponseRecorder {
	t.Helper()
	return loginRequest(t, http.MethodPost, "/login/2fa",
		url.Values{"code": {code}}.Encode(), []*http.Cookie{challenge})
}

func TestLoginLegacySingleFactorReturnsNullAndSession(t *testing.T) {
	setupLoginTest(t, "twofa-login-legacy")
	createLoginUser(t, "twofa-login-legacy", loginTwoFAPassword)

	rec := loginRequest(t, http.MethodPost, "/login", loginForm("twofa-login-legacy", loginTwoFAPassword), nil)
	payload := decodeLoginJSON(t, rec)
	if rec.Code != http.StatusOK || payload["code"] != float64(200) || payload["data"] != nil {
		t.Fatalf("单因素登录响应异常: status=%d body=%s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if findCookie(cookies, "jiying_session") == nil {
		t.Fatal("单因素登录必须签发会话")
	}
	check := loginRequest(t, http.MethodGet, "/login", "", cookies)
	if check.Code != http.StatusOK || !strings.Contains(check.Body.String(), `"user":"twofa-login-legacy"`) {
		t.Fatalf("会话未生效: status=%d body=%s", check.Code, check.Body.String())
	}
}

func TestLoginTwoFARequiredThenTOTPAndAntiReplay(t *testing.T) {
	const username = "twofa-login-required"
	fullServer := setupLoginTwoFAServer(t, username)
	createLoginUser(t, username, loginTwoFAPassword)
	secret, recoveryCodes, _ := enableLoginTwoFA(t, fullServer, username, loginTwoFAPassword)

	// 启用后同一时间步应立即允许首次验证，并阻止立即重放。
	firstCode := testTOTPCode(t, secret, time.Now())
	firstChallenge := startTwoFALogin(t, username, loginTwoFAPassword)
	first := completeTwoFALogin(t, firstChallenge, firstCode)
	if decodeLoginJSON(t, first)["code"] != float64(200) {
		t.Fatalf("启用后首次动态码验证失败: %s", first.Body.String())
	}
	if findCookie(first.Result().Cookies(), "jiying_session") == nil {
		t.Fatal("启用后首次动态码验证应签发会话")
	}
	replayChallenge := startTwoFALogin(t, username, loginTwoFAPassword)
	immediateReplay := completeTwoFALogin(t, replayChallenge, firstCode)
	if decodeLoginJSON(t, immediateReplay)["code"] == float64(200) {
		t.Fatalf("同一时间步重放不应成功: %s", immediateReplay.Body.String())
	}
	if findCookie(immediateReplay.Result().Cookies(), "jiying_session") != nil {
		t.Fatal("重放失败不应签发会话")
	}

	challenge := startTwoFALogin(t, username, loginTwoFAPassword)
	// 当前时间步已被首次验证消耗，后续登录改用下一步验证码。
	code := testTOTPCode(t, secret, time.Now().Add(30*time.Second))
	rec := completeTwoFALogin(t, challenge, code)
	payload := decodeLoginJSON(t, rec)
	if payload["code"] != float64(200) || payload["data"] != nil {
		t.Fatalf("TOTP 登录失败: %s", rec.Body.String())
	}
	if findCookie(rec.Result().Cookies(), "jiying_session") == nil {
		t.Fatal("TOTP 通过后应签发会话")
	}

	// 同一时间步的验证码不得再次登录。
	challenge2 := startTwoFALogin(t, username, loginTwoFAPassword)
	replay := completeTwoFALogin(t, challenge2, code)
	if decodeLoginJSON(t, replay)["code"] == float64(200) {
		t.Fatalf("重放 TOTP 不应成功: %s", replay.Body.String())
	}
	if findCookie(replay.Result().Cookies(), "jiying_session") != nil {
		t.Fatal("重放失败不应签发会话")
	}

	for _, entry := range core.ListAudit(500) {
		for _, sensitive := range append([]string{secret, loginTwoFAPassword}, recoveryCodes...) {
			if sensitive != "" && (strings.Contains(entry.Detail, sensitive) || strings.Contains(entry.Result, sensitive)) {
				t.Fatalf("审计记录泄露敏感信息: %+v", entry)
			}
		}
	}
}

func TestLoginTwoFARecoveryCodeIsOneTime(t *testing.T) {
	const username = "twofa-login-recovery"
	fullServer := setupLoginTwoFAServer(t, username)
	createLoginUser(t, username, loginTwoFAPassword)
	_, recoveryCodes, _ := enableLoginTwoFA(t, fullServer, username, loginTwoFAPassword)
	recovery := recoveryCodes[0]
	normalized := strings.ToLower(strings.ReplaceAll(recovery, "-", " "))

	challenge := startTwoFALogin(t, username, loginTwoFAPassword)
	rec := completeTwoFALogin(t, challenge, normalized)
	if decodeLoginJSON(t, rec)["code"] != float64(200) {
		t.Fatalf("恢复码登录失败: %s", rec.Body.String())
	}
	if findCookie(rec.Result().Cookies(), "jiying_session") == nil {
		t.Fatal("恢复码通过后应签发会话")
	}

	challenge2 := startTwoFALogin(t, username, loginTwoFAPassword)
	reuse := completeTwoFALogin(t, challenge2, recovery)
	if decodeLoginJSON(t, reuse)["code"] == float64(200) {
		t.Fatalf("恢复码不得重复使用: %s", reuse.Body.String())
	}
	if findCookie(reuse.Result().Cookies(), "jiying_session") != nil {
		t.Fatal("复用恢复码失败不应签发会话")
	}
}

func TestLoginTwoFACancelConsumesChallengeAndEpochInvalidates(t *testing.T) {
	const username = "twofa-login-cancel"
	fullServer := setupLoginTwoFAServer(t, username)
	createLoginUser(t, username, loginTwoFAPassword)
	secret, _, _ := enableLoginTwoFA(t, fullServer, username, loginTwoFAPassword)

	challenge := startTwoFALogin(t, username, loginTwoFAPassword)
	cancel := loginRequest(t, http.MethodPost, "/login/2fa/cancel", "", []*http.Cookie{challenge})
	if decodeLoginJSON(t, cancel)["code"] != float64(200) {
		t.Fatalf("取消两步验证失败: %s", cancel.Body.String())
	}
	afterCancel := completeTwoFALogin(t, challenge, testTOTPCode(t, secret, time.Now()))
	if decodeLoginJSON(t, afterCancel)["code"] == float64(200) {
		t.Fatalf("取消后旧挑战必须失效: %s", afterCancel.Body.String())
	}

	challenge2 := startTwoFALogin(t, username, loginTwoFAPassword)
	core.BumpSessionEpoch(username)
	afterEpoch := completeTwoFALogin(t, challenge2, testTOTPCode(t, secret, time.Now()))
	if decodeLoginJSON(t, afterEpoch)["code"] == float64(200) || !strings.Contains(afterEpoch.Body.String(), "登录验证已过期") {
		t.Fatalf("会话代次变化后挑战必须失效: %s", afterEpoch.Body.String())
	}
}

func TestLoginTwoFAGuardKeyRateLimit(t *testing.T) {
	const username = "twofa-login-limit"
	fullServer := setupLoginTwoFAServer(t, username)
	createLoginUser(t, username, loginTwoFAPassword)
	_, _, _ = enableLoginTwoFA(t, fullServer, username, loginTwoFAPassword)

	challenge := startTwoFALogin(t, username, loginTwoFAPassword)
	for i := 0; i < 5; i++ {
		rec := completeTwoFALogin(t, challenge, "not-a-code")
		if decodeLoginJSON(t, rec)["code"] == float64(200) {
			t.Fatalf("错误验证码不应通过: %s", rec.Body.String())
		}
	}
	blocked := completeTwoFALogin(t, challenge, "not-a-code")
	blockedJSON := decodeLoginJSON(t, blocked)
	if blockedJSON["code"] == float64(200) || !strings.Contains(fmt.Sprint(blockedJSON["message"]), "次数过多") {
		t.Fatalf("超过阈值后应限流: %s", blocked.Body.String())
	}
}

func TestLoginTwoFAManagementRequiresConsoleSessionAndSameOrigin(t *testing.T) {
	const username = "twofa-login-api-key"
	fullServer := setupLoginTwoFAServer(t, username)
	createLoginUser(t, username, loginTwoFAPassword)

	token, _, err := core.CreateAPIKey("twofa-login-api-key", core.RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	apiReq := httptest.NewRequest(http.MethodGet, "/jiying/api/security/2fa", nil)
	apiReq.Host = "console.example"
	apiReq.Header.Set("Authorization", "Bearer "+token)
	apiRec := httptest.NewRecorder()
	fullServer.ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusForbidden || !strings.Contains(apiRec.Body.String(), "需要在控制台登录后执行") {
		t.Fatalf("API Key 管理 2FA 应被拒绝: status=%d body=%s", apiRec.Code, apiRec.Body.String())
	}

	const originUser = "twofa-login-origin"
	createLoginUser(t, originUser, loginTwoFAPassword)
	loginRec := loginRequest(t, http.MethodPost, "/login", loginForm(originUser, loginTwoFAPassword), nil)
	cookies := loginRec.Result().Cookies()
	if findCookie(cookies, "jiying_session") == nil {
		t.Fatalf("准备会话失败: %s", loginRec.Body.String())
	}

	csrfReq := httptest.NewRequest(http.MethodPost, "/jiying/api/security/2fa/setup",
		strings.NewReader(url.Values{"password": {loginTwoFAPassword}}.Encode()))
	csrfReq.Host = "console.example"
	csrfReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	csrfReq.Header.Set("Origin", "https://attacker.example")
	for _, c := range cookies {
		csrfReq.AddCookie(c)
	}
	csrfRec := httptest.NewRecorder()
	fullServer.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden || !strings.Contains(csrfRec.Body.String(), "跨站请求被拒绝") {
		t.Fatalf("管理接口应拒绝跨站请求: status=%d body=%s", csrfRec.Code, csrfRec.Body.String())
	}

	loginOriginReq := httptest.NewRequest(http.MethodPost, "/login",
		strings.NewReader(loginForm(originUser, loginTwoFAPassword)))
	loginOriginReq.Host = "console.example"
	loginOriginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginOriginReq.Header.Set("Origin", "https://attacker.example")
	loginOriginRec := httptest.NewRecorder()
	core.Server.ServeHTTP(loginOriginRec, loginOriginReq)
	if loginOriginRec.Code != http.StatusForbidden || !strings.Contains(loginOriginRec.Body.String(), "跨站请求被拒绝") {
		t.Fatalf("登录接口应拒绝跨站请求: status=%d body=%s", loginOriginRec.Code, loginOriginRec.Body.String())
	}
}

func TestSaveUserPasswordClearsTwoFAAndInvalidatesSessions(t *testing.T) {
	const username = "wave19-save-password"
	const oldPassword = "Wave19-Old-Pass"
	const newPassword = "Wave19-New-Pass"
	fullServer := setupLoginTwoFAServer(t, username)
	setupUserLoginTest(t, "wave19-save-password-routes")
	createLoginUser(t, username, oldPassword)
	enableLoginTwoFA(t, fullServer, username, oldPassword)
	if !core.UserHasTOTP(username) {
		t.Fatal("启用后应存在 2FA")
	}

	adminCookies := directSessionCookies(t, "admin")
	targetCookies := directSessionCookies(t, username)
	rec := serverFormRequest(t, core.Server, http.MethodPost, "/users/save",
		url.Values{"username": {username}, "password": {newPassword}}.Encode(), adminCookies)
	if decodeLoginJSON(t, rec)["code"] != float64(200) {
		t.Fatalf("/users/save 失败: %s", rec.Body.String())
	}

	// 改密完成后 2FA 已清除，旧密码失效、新密码可直接单因素登录。
	if core.UserHasTOTP(username) {
		t.Fatal("修改密码后应清除 2FA")
	}
	if core.UserHasTOTP("wave19-orphan") {
		t.Fatal("不存在用户误报 2FA")
	}
	relogin := loginRequest(t, http.MethodPost, "/login", loginForm(username, newPassword), nil)
	reloginPayload := decodeLoginJSON(t, relogin)
	if reloginPayload["code"] != float64(200) || reloginPayload["data"] != nil {
		t.Fatalf("改密后应单因素登录: %s", relogin.Body.String())
	}
	if findCookie(relogin.Result().Cookies(), "jiying_session") == nil {
		t.Fatal("改密后单因素登录应签发会话")
	}
	if core.SessionEpoch(username) == 0 {
		t.Fatal("改密后会话代次未递增")
	}
	oldCheck := loginRequest(t, http.MethodGet, "/login", "", targetCookies)
	if oldCheck.Code != http.StatusUnauthorized {
		t.Fatalf("改密后旧会话应失效: %d %s", oldCheck.Code, oldCheck.Body.String())
	}
}

func TestSaveUserPasswordClearAuditAndDeleteUserLifecycle(t *testing.T) {
	const username = "wave19-delete-lifecycle"
	const password = "Wave19-Delete-Pass"
	const newPassword = "Wave19-Delete-NewPass"
	fullServer := setupLoginTwoFAServer(t, username)
	setupUserLoginTest(t, "wave19-delete-lifecycle-routes")
	createLoginUser(t, username, password)
	enableLoginTwoFA(t, fullServer, username, password)
	adminCookies := directSessionCookies(t, "admin")
	if rec := serverFormRequest(t, core.Server, http.MethodPost, "/users/save",
		url.Values{"username": {username}, "password": {newPassword}}.Encode(), adminCookies); decodeLoginJSON(t, rec)["code"] != float64(200) {
		t.Fatalf("改密清理失败: %s", rec.Body.String())
	}
	sawReset := false
	for _, entry := range core.ListAudit(500) {
		if entry.Action == "2fa.reset" && entry.Target == username && strings.Contains(entry.Detail, "管理员重置密码清理") {
			sawReset = true
		}
	}
	if !sawReset {
		t.Fatal("改密清理缺少 2fa.reset 审计")
	}
	if core.UserHasTOTP(username) {
		t.Fatal("改密后 2FA 未清除")
	}

	enableLoginTwoFA(t, fullServer, username, newPassword)
	if !core.UserHasTOTP(username) {
		t.Fatal("删除前应重新启用 2FA")
	}
	deleteRec := serverFormRequest(t, core.Server, http.MethodPost, "/users/delete",
		url.Values{"username": {username}}.Encode(), adminCookies)
	if decodeLoginJSON(t, deleteRec)["code"] != float64(200) {
		t.Fatalf("删除用户失败: %s", deleteRec.Body.String())
	}
	if core.UserHasTOTP(username) {
		t.Fatal("删除用户后应清除 2FA")
	}
	if after := loginRequest(t, http.MethodPost, "/login", loginForm(username, newPassword), nil); decodeLoginJSON(t, after)["code"] == float64(200) {
		t.Fatalf("删除后不应登录成功: %s", after.Body.String())
	}
	// 不存在的账号再次删除应保持幂等成功。
	again := serverFormRequest(t, core.Server, http.MethodPost, "/users/delete",
		url.Values{"username": {username}}.Encode(), adminCookies)
	if decodeLoginJSON(t, again)["code"] != float64(200) {
		t.Fatalf("删除不存在账号应保持幂等: %s", again.Body.String())
	}
	// 同名重新创建后不应残留旧 2FA 记录。
	recreated := users.NewUser()
	if err := recreated.Register(username, newPassword, ""); err != nil {
		t.Fatal(err)
	}
	relogin := loginRequest(t, http.MethodPost, "/login", loginForm(username, newPassword), nil)
	if payload := decodeLoginJSON(t, relogin); payload["code"] != float64(200) || payload["data"] != nil {
		t.Fatalf("重建同名账号后应单因素登录: %s", relogin.Body.String())
	}
}

func TestDeleteUserCleansOrphanTwoFAWithAudit(t *testing.T) {
	const username = "wave19-delete-orphan"
	const password = "Wave19-Orphan-Pass"
	fullServer := setupLoginTwoFAServer(t, username)
	setupUserLoginTest(t, "wave19-delete-orphan-routes")
	createLoginUser(t, username, password)
	enableLoginTwoFA(t, fullServer, username, password)
	if !core.UserHasTOTP(username) {
		t.Fatal("孤儿场景删除前应存在 2FA")
	}
	if err := users.DeleteUser(username); err != nil {
		t.Fatal(err)
	}
	dropUserFromMemory(username)
	if users.GetUser(username) != nil {
		t.Fatal("孤儿场景用户不应留在内存列表")
	}

	adminCookies := directSessionCookies(t, "admin")
	rec := serverFormRequest(t, core.Server, http.MethodPost, "/users/delete",
		url.Values{"username": {username}}.Encode(), adminCookies)
	if decodeLoginJSON(t, rec)["code"] != float64(200) {
		t.Fatalf("删除孤儿用户失败: %s", rec.Body.String())
	}
	if core.UserHasTOTP(username) {
		t.Fatal("删除孤儿用户后应清除残留 2FA")
	}
	sawOrphanReset := false
	for _, entry := range core.ListAudit(500) {
		if entry.Action == "2fa.reset" && entry.Target == username &&
			entry.Detail == "删除用户清理" && entry.Result == "已清除" {
			sawOrphanReset = true
		}
	}
	if !sawOrphanReset {
		t.Fatal("删除孤儿用户缺少 2fa.reset 已清除审计")
	}
}

func TestSaveUserNonPasswordEditPreservesTwoFA(t *testing.T) {
	const username = "wave19-save-nickname"
	const password = "Wave19-Nick-Pass"
	fullServer := setupLoginTwoFAServer(t, username)
	setupUserLoginTest(t, "wave19-save-nickname-routes")
	createLoginUser(t, username, password)
	secret, _, _ := enableLoginTwoFA(t, fullServer, username, password)
	adminCookies := directSessionCookies(t, "admin")
	rec := serverFormRequest(t, core.Server, http.MethodPost, "/users/save",
		url.Values{"username": {username}, "nickname": {"仅修改昵称"}}.Encode(), adminCookies)
	if decodeLoginJSON(t, rec)["code"] != float64(200) {
		t.Fatalf("仅改昵称失败: %s", rec.Body.String())
	}
	if !core.UserHasTOTP(username) {
		t.Fatal("未提交密码时不得清除 2FA")
	}
	challenge := startTwoFALogin(t, username, password)
	loginRec := completeTwoFALogin(t, challenge, testTOTPCode(t, secret, time.Now()))
	if decodeLoginJSON(t, loginRec)["code"] != float64(200) {
		t.Fatalf("仅改昵称后仍应能完成 2FA 登录: %s", loginRec.Body.String())
	}
}

func TestForgetPasswordResetPreservesTwoFA(t *testing.T) {
	const username = "wave19-forget-password"
	const oldPassword = "Wave19-Forget-Old"
	const newPassword = "Wave19-Forget-New"
	fullServer := setupLoginTwoFAServer(t, username)
	createLoginUser(t, username, oldPassword)
	secret, _, _ := enableLoginTwoFA(t, fullServer, username, oldPassword)

	token, code := issueResetTicket(username)
	if token == "" || code == "" {
		t.Fatal("生成重置票据失败")
	}
	resetReq := httptest.NewRequest(http.MethodPost, "/forgetPassword",
		strings.NewReader(url.Values{"code": {code}, "password": {newPassword}}.Encode()))
	resetReq.Host = "console.example"
	resetReq.RemoteAddr = "127.0.0.1:12345"
	resetReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resetReq.AddCookie(&http.Cookie{Name: resetCookieName, Value: token})
	resetRec := httptest.NewRecorder()
	core.Server.ServeHTTP(resetRec, resetReq)
	if !strings.Contains(resetRec.Body.String(), `"success":true`) {
		t.Fatalf("邮箱重置密码失败: %s", resetRec.Body.String())
	}
	if !core.UserHasTOTP(username) {
		t.Fatal("邮箱自助重置密码不得清除 2FA")
	}
	challenge := startTwoFALogin(t, username, newPassword)
	loginRec := completeTwoFALogin(t, challenge, testTOTPCode(t, secret, time.Now()))
	if decodeLoginJSON(t, loginRec)["code"] != float64(200) {
		t.Fatalf("邮箱重置密码后仍应能完成 2FA 登录: %s", loginRec.Body.String())
	}
	if rec := loginRequest(t, http.MethodPost, "/login", loginForm(username, oldPassword), nil); decodeLoginJSON(t, rec)["code"] == float64(200) {
		t.Fatalf("旧密码不应再登录成功: %s", rec.Body.String())
	}
}
