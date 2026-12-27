package core

import (
	"encoding/base32"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/securecookie"
	"github.com/gorilla/sessions"
)

func setupTwoFATest(t *testing.T, name string) {
	t.Helper()
	t.Setenv("JIYING_DATA", t.TempDir())
	t.Setenv("JIYING_SECRET_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	stopMsgStatsFlush()
	stopAppPool()
	b, err := MakeBucket(name, 6)
	if err != nil {
		t.Fatal(err)
	}

	oldBucket, oldStore := BucketApp, SessionStore
	oldNow, oldVerifier := totpNow, func(userID, password string) bool { return false }
	twoFAVerifier.RLock()
	oldVerifier = twoFAVerifier.fn
	twoFAVerifier.RUnlock()
	BucketApp = b
	SessionStore = sessions.NewCookieStore(securecookie.GenerateRandomKey(32))
	clearTwoFATestBuckets()
	gin.SetMode(gin.TestMode)

	t.Cleanup(func() {
		clearTwoFATestBuckets()
		for _, key := range []string{"jiying_audit", rolesKey} {
			if BucketApp != nil {
				BucketApp.Delete(key)
			}
		}
		BucketApp, SessionStore = oldBucket, oldStore
		totpNow = oldNow
		SetConsolePasswordVerifier(oldVerifier)
		SetConsoleUserExists(nil)
		ResetLoginFailures("2fa-mgmt|twofa-user")
		ResetLoginFailures("2fa-mgmt|twofa-master")
	})
}

func clearTwoFATestBuckets() {
	for _, b := range []Bucket{twoFABucketHandle(), twoFAChallengeBucketHandle()} {
		if b == nil {
			continue
		}
		for _, key := range b.Keys() {
			b.Delete(key)
		}
	}
}

func fixedTwoFATime(t *testing.T) time.Time {
	t.Helper()
	now := time.Unix(1_700_000_000, 0).UTC()
	totpNow = func() time.Time { return now }
	return now
}

func mustTOTP(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, _, err := totpAt(secret, at)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func rfcTOTPSecret() string {
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
}

func seedEnabledTwoFA(t *testing.T, userID string) (string, []string) {
	t.Helper()
	secret := rfcTOTPSecret()
	now := fixedTwoFATime(t)
	rec := &twoFARecord{
		UserID:           userID,
		Enabled:          true,
		Secret:           mustSealTwoFA(t, secret),
		PendingSecret:    "",
		PendingExpiresAt: 0,
	}
	codes, hashes, err := generateRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	rec.RecoveryHashes = hashes
	rec.LastUsedStep = -1
	rec.EnabledAt = now.Format(time.RFC3339)
	if err := saveTwoFALocked(rec); err != nil {
		t.Fatal(err)
	}
	return secret, codes
}

func mustSealTwoFA(t *testing.T, secret string) string {
	t.Helper()
	sealed, err := sealSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func TestTOTPAlgorithmAndWindow(t *testing.T) {
	secret := rfcTOTPSecret()
	at := time.Unix(59, 0).UTC()
	code, step, err := totpAt(secret, at)
	if err != nil || code != "287082" || step != 1 {
		t.Fatalf("RFC 6238 vector mismatch: code=%q step=%d err=%v", code, step, err)
	}
	raw, err := decodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	next := totpCodeStep(raw, 2)
	prev := totpCodeStep(raw, 0)
	if next == code || prev == code {
		t.Fatal("相邻时间步应产生不同验证码")
	}
	if got := totpCodeStep(raw, step-1); got != prev {
		t.Fatalf("前一步错误: %q", got)
	}
}

func TestTwoFAAntiReplayAndInvalidInput(t *testing.T) {
	setupTwoFATest(t, "twofa-replay")
	secret, _ := seedEnabledTwoFA(t, "u-replay")
	now := totpNow()
	code := mustTOTP(t, secret, now)

	ok, method, err := VerifyUserTOTP("u-replay", code)
	if err != nil || !ok || method != "totp" {
		t.Fatalf("首次 TOTP 应通过: ok=%v method=%q err=%v", ok, method, err)
	}
	if ok, _, err := VerifyUserTOTP("u-replay", code); err != nil || ok {
		t.Fatalf("同一步重放应拒绝: ok=%v err=%v", ok, err)
	}
	if ok, _, err := VerifyUserTOTP("u-replay", mustTOTP(t, secret, now.Add(-30*time.Second))); err != nil || ok {
		t.Fatalf("更早时间步应拒绝: ok=%v err=%v", ok, err)
	}
	if ok, _, err := VerifyUserTOTP("u-replay", "12345"); err != nil || ok {
		t.Fatalf("非法长度应拒绝: ok=%v err=%v", ok, err)
	}
}

func TestTwoFARecoveryCodesOneTimeAndNormalization(t *testing.T) {
	setupTwoFATest(t, "twofa-recovery")
	_, codes := seedEnabledTwoFA(t, "u-recovery")
	found := false
	for _, code := range codes {
		if strings.Contains(code, "-") && len(code) == 9 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("恢复码格式不正确: %v", codes)
	}

	first := codes[0]
	normalized := strings.ToLower(strings.ReplaceAll(first, "-", " "))
	ok, method, err := VerifyUserTOTP("u-recovery", normalized)
	if err != nil || !ok || method != "recovery" {
		t.Fatalf("恢复码规范化后应通过: ok=%v method=%q err=%v", ok, method, err)
	}
	if ok, _, err := VerifyUserTOTP("u-recovery", first); err != nil || ok {
		t.Fatalf("已消费恢复码应拒绝: ok=%v err=%v", ok, err)
	}
	status, err := TwoFAStatus("u-recovery")
	if err != nil {
		t.Fatal(err)
	}
	if got := status["recovery_codes_remaining"]; got != recoveryCodeCount-1 {
		t.Fatalf("剩余恢复码=%v，want %d", got, recoveryCodeCount-1)
	}
}

func TestTwoFASetupPendingExpiryAndEnable(t *testing.T) {
	setupTwoFATest(t, "twofa-setup")
	now := fixedTwoFATime(t)
	SetConsolePasswordVerifier(func(userID, password string) bool {
		return userID == "u-setup" && password == "correct-password"
	})
	if err := BeginTOTPChallenge(nil, "u-setup"); err == nil {
		t.Fatal("nil context should be rejected")
	}
	twoFAMu.Lock()
	rec := &twoFARecord{UserID: "u-setup"}
	secret, err := beginTOTPSetupLocked(rec)
	twoFAMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	status, err := TwoFAStatus("u-setup")
	if err != nil || status["pending"] != true || status["enabled"] != false {
		t.Fatalf("pending 状态异常: %+v err=%v", status, err)
	}
	wrong := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/enable", "code=000000", "", consoleSessionCookies(t, consoleAdminID))
	if !strings.Contains(wrong.Body.String(), `"code":1`) {
		t.Fatalf("错误动态码应失败: %s", wrong.Body.String())
	}
	// 过期 pending 必须拒绝启用，并要求重新 setup。
	totpNow = func() time.Time { return now.Add(twoFAPendingTTL + time.Second) }
	if _, err := EnableUserTOTP("u-setup", mustTOTP(t, secret, now)); err == nil {
		t.Fatal("过期 pending 不应启用")
	}
	if status, _ := TwoFAStatus("u-setup"); status["pending"] == true {
		t.Fatal("过期 pending 应被清理")
	}

	totpNow = func() time.Time { return now }
	twoFAMu.Lock()
	rec = &twoFARecord{UserID: "u-setup"}
	secret, err = beginTOTPSetupLocked(rec)
	twoFAMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	codes, err := EnableUserTOTP("u-setup", mustTOTP(t, secret, now))
	if err != nil || len(codes) != recoveryCodeCount {
		t.Fatalf("启用失败: codes=%d err=%v", len(codes), err)
	}
	rec, err = loadTwoFALocked("u-setup")
	if err != nil || rec == nil || rec.LastUsedStep != -1 || rec.LastUsedAt != "" {
		t.Fatalf("启用不应消耗登录步长: rec=%+v err=%v", rec, err)
	}
	ok, method, err := VerifyUserTOTP("u-setup", mustTOTP(t, secret, now))
	if err != nil || !ok || method != "totp" {
		t.Fatalf("启用后同一步首次验证应通过: ok=%v method=%q err=%v", ok, method, err)
	}
	if ok, _, err := VerifyUserTOTP("u-setup", mustTOTP(t, secret, now)); err != nil || ok {
		t.Fatalf("启用后同一步重放仍应拒绝: ok=%v err=%v", ok, err)
	}
	if _, err := EnableUserTOTP("u-setup", mustTOTP(t, secret, now.Add(30*time.Second))); err == nil {
		t.Fatal("已启用后不应重复启用")
	}
	if ok, method, err := DisableUserTOTP("u-setup", codes[1]); err != nil || !ok || method != "recovery" {
		t.Fatalf("恢复码停用失败: ok=%v method=%q err=%v", ok, method, err)
	}
	if enabled, err := UserTOTPEnabled("u-setup"); err != nil || enabled {
		t.Fatalf("停用后应为未启用: enabled=%v err=%v", enabled, err)
	}
	if _, _, err := DisableUserTOTP("u-setup", codes[2]); !errors.Is(err, errTwoFANotEnabled) {
		t.Fatalf("未启用时停用应返回哨兵错误: %v", err)
	}
	notEnabled := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/disable",
		"password=correct-password&code=123456", "", consoleSessionCookies(t, "u-setup"))
	if !strings.Contains(notEnabled.Body.String(), "尚未启用两步验证") || strings.Contains(notEnabled.Body.String(), "验证码错误") {
		t.Fatalf("未启用时停用响应异常: %s", notEnabled.Body.String())
	}
}

func TestTwoFAStorageFailsClosedAndPreservesSecrets(t *testing.T) {
	setupTwoFATest(t, "twofa-storage")
	secret, _ := seedEnabledTwoFA(t, "u-storage")
	raw := twoFABucketHandle().GetString("user:u-storage")
	if strings.Contains(raw, secret) || !strings.Contains(raw, secretEncPrefix) {
		t.Fatalf("存储应只含密文: %s", raw)
	}
	rec, err := loadTwoFALocked("u-storage")
	if err != nil {
		t.Fatal(err)
	}
	rec.Secret = secretEncPrefix + "bm90LWEtdmFsaWQtY2lwaGVydGV4dA=="
	if err := saveTwoFALocked(rec); err != nil {
		t.Fatal(err)
	}
	if _, err := UserTOTPEnabled("u-storage"); err == nil || !strings.Contains(err.Error(), "2FA") {
		t.Fatalf("损坏密文应失败关闭: %v", err)
	}
	if !UserHasTOTP("u-storage") {
		t.Fatal("损坏记录登录时应按已启用处理")
	}
	if ok, _, err := VerifyUserTOTP("u-storage", "123456"); err == nil || ok {
		t.Fatalf("损坏记录验证应返回错误并拒绝: ok=%v err=%v", ok, err)
	}
}

func TestTwoFAChallengeOneTimeAndEpoch(t *testing.T) {
	setupTwoFATest(t, "twofa-challenge")
	now := fixedTwoFATime(t)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/login", nil)
	if err := BeginTOTPChallenge(c, "u-challenge"); err != nil {
		t.Fatal(err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("挑战 Cookie 未签发")
	}
	challengeCookie := cookies[0]
	req := httptest.NewRequest(http.MethodPost, "/login/2fa", nil)
	req.AddCookie(challengeCookie)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req
	userID, nonce, ok := PendingTOTPChallenge(ctx)
	if !ok || userID != "u-challenge" || nonce == "" {
		t.Fatalf("挑战应有效: user=%q nonce=%q ok=%v", userID, nonce, ok)
	}
	ConsumeTOTPChallenge(ctx, nonce)
	if _, _, ok := PendingTOTPChallenge(ctx); ok {
		t.Fatal("消费后挑战不应重放")
	}

	// 重新创建挑战并验证过期与代次失效。
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/login", nil)
	if err := BeginTOTPChallenge(c, "u-expired"); err != nil {
		t.Fatal(err)
	}
	expiredCookie := rec.Result().Cookies()[0]
	totpNow = func() time.Time { return now.Add(twoFAChallengeTTL + time.Second) }
	req = httptest.NewRequest(http.MethodPost, "/login/2fa", nil)
	req.AddCookie(expiredCookie)
	ctx, _ = gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req
	if _, _, ok := PendingTOTPChallenge(ctx); ok {
		t.Fatal("过期挑战应拒绝")
	}

	totpNow = func() time.Time { return now }
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/login", nil)
	if err := BeginTOTPChallenge(c, "u-bumped"); err != nil {
		t.Fatal(err)
	}
	epochCookie := rec.Result().Cookies()[0]
	BumpSessionEpoch("u-bumped")
	req = httptest.NewRequest(http.MethodPost, "/login/2fa", nil)
	req.AddCookie(epochCookie)
	ctx, _ = gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = req
	if _, _, ok := PendingTOTPChallenge(ctx); ok {
		t.Fatal("会话代次变化后挑战应失效")
	}
}

func TestTwoFAAPIRequiresConsoleSessionAndAuditsWithoutSecrets(t *testing.T) {
	setupTwoFATest(t, "twofa-api")
	SetConsolePasswordVerifier(func(userID, password string) bool {
		return userID == "u-api" && password == "correct-password"
	})
	secret, codes := seedEnabledTwoFA(t, "u-api")
	token, _, err := CreateAPIKey("twofa-api-key", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	userCookies := consoleSessionCookies(t, "u-api")

	anonymous := httptest.NewRecorder()
	Server.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/jiying/api/security/2fa", nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("匿名应 401: %d %s", anonymous.Code, anonymous.Body.String())
	}
	keyRec := consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/security/2fa", "", token, nil)
	if keyRec.Code != http.StatusForbidden {
		t.Fatalf("API Key 应 403: %d %s", keyRec.Code, keyRec.Body.String())
	}
	statusRec := consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/security/2fa", "", "", userCookies)
	if statusRec.Code != http.StatusOK || !strings.Contains(statusRec.Body.String(), `"enabled":true`) {
		t.Fatalf("会话状态读取失败: %d %s", statusRec.Code, statusRec.Body.String())
	}
	wrong := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/disable", "password=wrong&code=123456", "", userCookies)
	if wrong.Code != http.StatusOK || !strings.Contains(wrong.Body.String(), `"code":1`) {
		t.Fatalf("错误密码应失败: %d %s", wrong.Code, wrong.Body.String())
	}
	if strings.Contains(wrong.Body.String(), secret) || strings.Contains(wrong.Body.String(), codes[0]) {
		t.Fatal("失败响应泄露敏感信息")
	}
	for _, entry := range ListAudit(100) {
		if strings.Contains(entry.Detail, secret) || strings.Contains(entry.Detail, codes[0]) || strings.Contains(entry.Result, codes[0]) {
			t.Fatalf("审计泄露敏感信息: %+v", entry)
		}
	}
}

func TestTwoFAStatusDoesNotExposeSecrets(t *testing.T) {
	setupTwoFATest(t, "twofa-status")
	secret, _ := seedEnabledTwoFA(t, "u-status")
	status, err := TwoFAStatus("u-status")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(status)
	if strings.Contains(string(data), secret) || strings.Contains(string(data), "recovery_hashes") {
		t.Fatalf("状态泄露敏感字段: %s", data)
	}
}

func TestResetUserTOTPLifecycle(t *testing.T) {
	setupTwoFATest(t, "twofa-reset-lifecycle")
	seedEnabledTwoFA(t, "u-reset-enabled")
	wasEnabled, existed, err := ResetUserTOTP("u-reset-enabled")
	if err != nil || !wasEnabled || !existed {
		t.Fatalf("已启用记录重置结果异常: wasEnabled=%v existed=%v err=%v", wasEnabled, existed, err)
	}
	if UserHasTOTP("u-reset-enabled") {
		t.Fatal("重置后不应再有已启用 2FA")
	}

	twoFAMu.Lock()
	rec := &twoFARecord{UserID: "u-reset-pending"}
	if _, err := beginTOTPSetupLocked(rec); err != nil {
		twoFAMu.Unlock()
		t.Fatal(err)
	}
	twoFAMu.Unlock()
	wasEnabled, existed, err = ResetUserTOTP("u-reset-pending")
	if err != nil || wasEnabled || !existed {
		t.Fatalf("pending 记录重置结果异常: wasEnabled=%v existed=%v err=%v", wasEnabled, existed, err)
	}
	if status, err := TwoFAStatus("u-reset-pending"); err != nil || status["pending"] == true || status["enabled"] == true {
		t.Fatalf("pending 记录未清除: %+v err=%v", status, err)
	}

	wasEnabled, existed, err = ResetUserTOTP("u-reset-missing")
	if err != nil || wasEnabled || existed {
		t.Fatalf("不存在记录应返回 false,false,nil: %v %v %v", wasEnabled, existed, err)
	}
}

func TestResetUserTOTPOffline(t *testing.T) {
	setupTwoFATest(t, "twofa-offline")
	seedEnabledTwoFA(t, "u-offline")
	existed, err := ResetUserTOTPOffline("u-offline")
	if err != nil || !existed {
		t.Fatalf("离线重置应删除记录: existed=%v err=%v", existed, err)
	}
	if existed, err := ResetUserTOTPOffline("u-offline"); err != nil || existed {
		t.Fatalf("重复离线重置应返回不存在: existed=%v err=%v", existed, err)
	}
	if existed, err := ResetUserTOTPOffline("  "); err != nil || existed {
		t.Fatalf("空用户名应忽略: existed=%v err=%v", existed, err)
	}
}

func TestTwoFAAdminResetEndpoint(t *testing.T) {
	setupTwoFATest(t, "twofa-admin-reset")
	SetConsoleUserExists(func(userID string) bool {
		return userID == "target" || userID == "pending" || userID == "no-twofa"
	})
	SetConsolePasswordVerifier(func(userID, password string) bool {
		return userID == consoleAdminID && password == "Admin-Pass-19"
	})
	before := SessionEpoch("target")
	targetSecret, targetCodes := seedEnabledTwoFA(t, "target")
	twoFAMu.Lock()
	pending := &twoFARecord{UserID: "pending"}
	if _, err := beginTOTPSetupLocked(pending); err != nil {
		twoFAMu.Unlock()
		t.Fatal(err)
	}
	twoFAMu.Unlock()
	masterCookies := consoleSessionCookies(t, consoleAdminID)
	if err := SetUserRole("ops-user", RoleOps); err != nil {
		t.Fatal(err)
	}
	opsCookies := consoleSessionCookies(t, "ops-user")
	masterKey, _, err := CreateAPIKey("w19-master-key", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	body := "username=target&password=Admin-Pass-19&confirm=target"

	anonymous := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset", body, "", nil)
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("匿名应 401: %d %s", anonymous.Code, anonymous.Body.String())
	}
	apiKey := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset", body, masterKey, nil)
	if apiKey.Code != http.StatusForbidden {
		t.Fatalf("API Key 应 403: %d %s", apiKey.Code, apiKey.Body.String())
	}
	nonMaster := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset", body, "", opsCookies)
	if nonMaster.Code != http.StatusForbidden {
		t.Fatalf("非 master 会话应 403: %d %s", nonMaster.Code, nonMaster.Body.String())
	}

	self := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset",
		"username=admin&password=Admin-Pass-19&confirm=admin", "", masterCookies)
	if self.Code != http.StatusOK || !strings.Contains(self.Body.String(), "不能通过管理员接口重置当前登录账号") {
		t.Fatalf("不得重置当前账号: %d %s", self.Code, self.Body.String())
	}
	badConfirm := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset",
		"username=target&password=Admin-Pass-19&confirm=other", "", masterCookies)
	if !strings.Contains(badConfirm.Body.String(), "请输入要重置的用户名以确认") {
		t.Fatalf("确认不匹配应失败: %s", badConfirm.Body.String())
	}
	badPassword := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset",
		"username=target&password=wrong&confirm=target", "", masterCookies)
	if !strings.Contains(badPassword.Body.String(), "当前管理员密码不正确") {
		t.Fatalf("密码错误应失败: %s", badPassword.Body.String())
	}
	missing := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset",
		"username=missing&password=Admin-Pass-19&confirm=missing", "", masterCookies)
	if !strings.Contains(missing.Body.String(), "目标用户不存在") {
		t.Fatalf("不存在目标应失败: %s", missing.Body.String())
	}
	noTwoFA := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset",
		"username=no-twofa&password=Admin-Pass-19&confirm=no-twofa", "", masterCookies)
	if !strings.Contains(noTwoFA.Body.String(), "该账号未启用两步验证") {
		t.Fatalf("未启用目标应失败: %s", noTwoFA.Body.String())
	}

	crossSite := httptest.NewRequest(http.MethodPost, "/jiying/api/security/2fa/reset", strings.NewReader(body))
	crossSite.Host = "console.example"
	crossSite.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	crossSite.Header.Set("Origin", "https://attacker.example")
	for _, c := range masterCookies {
		crossSite.AddCookie(c)
	}
	crossSiteRec := httptest.NewRecorder()
	Server.ServeHTTP(crossSiteRec, crossSite)
	if crossSiteRec.Code != http.StatusForbidden || !strings.Contains(crossSiteRec.Body.String(), "跨站请求被拒绝") {
		t.Fatalf("应拒绝跨站请求: %d %s", crossSiteRec.Code, crossSiteRec.Body.String())
	}

	ok := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset", body, "", masterCookies)
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), `"reset":true`) || !strings.Contains(ok.Body.String(), `"was_enabled":true`) {
		t.Fatalf("管理员重置失败: %d %s", ok.Code, ok.Body.String())
	}
	if UserHasTOTP("target") {
		t.Fatal("管理员重置后目标 2FA 仍启用")
	}
	if SessionEpoch("target") <= before {
		t.Fatal("管理员重置后目标会话代次未失效")
	}

	pendingBody := "username=pending&password=Admin-Pass-19&confirm=pending"
	pendingRec := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset", pendingBody, "", masterCookies)
	if pendingRec.Code != http.StatusOK || !strings.Contains(pendingRec.Body.String(), `"was_enabled":false`) {
		t.Fatalf("pending 目标重置失败: %d %s", pendingRec.Code, pendingRec.Body.String())
	}
	again := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset", body, "", masterCookies)
	if !strings.Contains(again.Body.String(), "该账号未启用两步验证") {
		t.Fatalf("重复重置应提示未启用: %s", again.Body.String())
	}
	for i := 0; i < loginMaxFailures; i++ {
		rec := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset",
			"username=target&password=wrong&confirm=target", "", masterCookies)
		if rec.Code != http.StatusOK {
			t.Fatalf("限流前请求应保持 HTTP 200: %d %s", rec.Code, rec.Body.String())
		}
	}
	limited := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/security/2fa/reset",
		"username=target&password=Admin-Pass-19&confirm=target", "", masterCookies)
	if !strings.Contains(limited.Body.String(), "尝试次数过多") {
		t.Fatalf("达到阈值后应限流: %s", limited.Body.String())
	}

	sensitive := append([]string{"Admin-Pass-19", targetSecret}, targetCodes...)
	seenSuccess, seenFailure := false, false
	for _, entry := range ListAudit(500) {
		switch entry.Action {
		case "2fa.admin.reset":
			seenSuccess = true
		case "2fa.admin.reset.fail":
			seenFailure = true
		}
		for _, value := range sensitive {
			if strings.Contains(entry.Detail, value) || strings.Contains(entry.Result, value) {
				t.Fatalf("审计泄露敏感信息: %+v", entry)
			}
		}
	}
	if !seenSuccess || !seenFailure {
		t.Fatalf("审计缺少成功/失败记录: success=%v failure=%v", seenSuccess, seenFailure)
	}
	ResetLoginFailures("2fa-admin-reset|" + consoleAdminID)
}
