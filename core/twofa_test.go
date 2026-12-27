package core

import (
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

func seedEnabledTwoFA(t *testing.T, userID string) (string, []string) {
	t.Helper()
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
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
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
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
