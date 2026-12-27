// twofa_login.go: 2FA 登录挑战、校验、消费与 Cookie 清理。
package core

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// UserHasTOTP 返回账户是否启用了 2FA；存储或解密异常返回 true，避免登录流程跳过挑战。
func UserHasTOTP(userID string) bool {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		GetMyLog().Warn("读取 2FA 状态失败，按已启用处理: %s", userID)
		return true
	}
	if rec == nil || !rec.Enabled {
		return false
	}
	if _, err := decryptTwoFASecretLocked(rec.Secret); err != nil {
		GetMyLog().Warn("读取 2FA 密钥失败，按已启用处理: %s", userID)
		return true
	}
	return true
}

// UserTOTPEnabled 区分未启用与损坏记录的失败关闭状态。
func UserTOTPEnabled(userID string) (bool, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false, fmt.Errorf("用户无效")
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	return userTOTPEnabledLocked(userID)
}

func userTOTPEnabledLocked(userID string) (bool, error) {
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		return false, err
	}
	if rec == nil || !rec.Enabled {
		return false, nil
	}
	if _, err := decryptTwoFASecretLocked(rec.Secret); err != nil {
		return true, err
	}
	return true, nil
}

// twoFAStatus 返回面板可见状态，不暴露任何密钥或恢复码哈希。
func TwoFAStatus(userID string) (map[string]any, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("用户无效")
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		rec = &twoFARecord{UserID: userID}
	}
	pending := rec.PendingSecret != "" && rec.PendingExpiresAt > totpNow().Unix()
	if rec.PendingSecret != "" && !pending {
		rec.PendingSecret = ""
		rec.PendingExpiresAt = 0
		_ = saveTwoFALocked(rec)
	}
	return map[string]any{
		"enabled":                  rec.Enabled,
		"pending":                  pending,
		"recovery_codes_remaining": len(rec.RecoveryHashes),
		"enabled_at":               rec.EnabledAt,
		"last_used_at":             rec.LastUsedAt,
	}, nil
}

func beginTOTPSetupLocked(rec *twoFARecord) (string, error) {
	if rec.Enabled {
		return "", fmt.Errorf("已启用两步验证，请先停用后再重新绑定")
	}
	secret, err := generateTOTPSecret()
	if err != nil {
		return "", err
	}
	sealed, err := sealSecret(secret)
	if err != nil || !strings.HasPrefix(sealed, secretEncPrefix) {
		return "", fmt.Errorf("2FA 密钥保存失败")
	}
	rec.PendingSecret = sealed
	rec.PendingExpiresAt = totpNow().Add(twoFAPendingTTL).Unix()
	if err := saveTwoFALocked(rec); err != nil {
		return "", err
	}
	return secret, nil
}

func otpauthURI(userID, secret string) string {
	return "otpauth://totp/Relay:" + url.PathEscape(userID) + "?secret=" + secret +
		"&issuer=Relay&algorithm=SHA1&digits=6&period=30"
}

func enableUserTOTPLocked(rec *twoFARecord, code string) ([]string, error) {
	if rec.Enabled {
		return nil, fmt.Errorf("已启用两步验证，请先停用后再重新绑定")
	}
	if rec.PendingSecret == "" || rec.PendingExpiresAt <= totpNow().Unix() {
		rec.PendingSecret = ""
		rec.PendingExpiresAt = 0
		if err := saveTwoFALocked(rec); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("验证码错误或已过期")
	}
	pendingPlain, err := decryptTwoFASecretLocked(rec.PendingSecret)
	if err != nil {
		return nil, fmt.Errorf("验证码错误或已过期")
	}
	now := totpNow()
	_, step, err := totpAt(pendingPlain, now)
	if err != nil {
		return nil, err
	}
	matchedStep, err := matchTOTPStepLocked(&twoFARecord{LastUsedStep: -1}, pendingPlain, code, step)
	if err != nil {
		return nil, err
	}
	if matchedStep == twoFANoMatchStep {
		return nil, fmt.Errorf("验证码错误或已过期")
	}
	codes, hashes, err := generateRecoveryCodes()
	if err != nil {
		return nil, err
	}
	plainSecret, err := sealSecret(pendingPlain)
	if err != nil {
		return nil, err
	}
	rec.Secret = plainSecret
	rec.Enabled = true
	rec.EnabledAt = now.Format(time.RFC3339)
	// 启用确认不代表完成一次登录/敏感操作，不占用当前时间步。
	rec.LastUsedStep = -1
	rec.LastUsedAt = ""
	rec.RecoveryHashes = hashes
	rec.PendingSecret = ""
	rec.PendingExpiresAt = 0
	if err := saveTwoFALocked(rec); err != nil {
		return nil, err
	}
	return codes, nil
}

func EnableUserTOTP(userID, code string) ([]string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("用户无效")
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		rec = &twoFARecord{UserID: userID}
	}
	return enableUserTOTPLocked(rec, code)
}

// enableUserTOTPAtomic 在同一把锁内完成读取、状态检查与启用，避免并发启用覆盖已有配置。
func enableUserTOTPAtomic(userID, code string) ([]string, bool, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, false, fmt.Errorf("用户无效")
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		return nil, false, err
	}
	if rec == nil {
		rec = &twoFARecord{UserID: userID}
	}
	if rec.Enabled {
		return nil, true, nil
	}
	codes, err := enableUserTOTPLocked(rec, code)
	if err != nil {
		return nil, false, err
	}
	return codes, false, nil
}

func verifyUserTOTPLocked(rec *twoFARecord, code string) (bool, string, error) {
	if rec == nil || !rec.Enabled {
		return false, "", nil
	}
	secret, err := decryptTwoFASecretLocked(rec.Secret)
	if err != nil {
		return false, "", err
	}
	_, step, err := totpAt(secret, totpNow())
	if err != nil {
		return false, "", err
	}
	ok, err := verifyTOTPForRecordLocked(rec, secret, code, step)
	if err != nil {
		return false, "", err
	}
	if ok {
		return true, "totp", nil
	}
	ok, err = consumeRecoveryCodeLocked(rec, code)
	if err != nil {
		return false, "", err
	}
	if ok {
		return true, "recovery", nil
	}
	return false, "", nil
}

func disableUserTOTPLocked(userID, code string) (bool, string, error) {
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		return false, "", err
	}
	if rec == nil || !rec.Enabled {
		return false, "", nil
	}
	ok, method, err := verifyUserTOTPLocked(rec, code)
	if err != nil || !ok {
		return ok, method, err
	}
	if err := deleteTwoFALocked(userID); err != nil {
		return false, "", err
	}
	return true, method, nil
}

func replaceRecoveryCodesLocked(userID, code string) ([]string, string, error) {
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		return nil, "", err
	}
	if rec == nil || !rec.Enabled {
		return nil, "", fmt.Errorf("尚未启用两步验证")
	}
	ok, method, err := verifyUserTOTPLocked(rec, code)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", nil
	}
	codes, hashes, err := generateRecoveryCodes()
	if err != nil {
		return nil, "", err
	}
	rec.RecoveryHashes = hashes
	if err := saveTwoFALocked(rec); err != nil {
		return nil, "", err
	}
	return codes, method, nil
}

// DisableUserTOTP 原子校验并停用 2FA；验证码校验和删除共享同一把锁。
func DisableUserTOTP(userID, code string) (bool, string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false, "", fmt.Errorf("用户无效")
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	enabled, err := userTOTPEnabledLocked(userID)
	if err != nil {
		return false, "", err
	}
	if !enabled {
		return false, "", errTwoFANotEnabled
	}
	return disableUserTOTPLocked(userID, code)
}

// ReplaceRecoveryCodes 原子校验并替换全部恢复码，旧恢复码立即失效。
func ReplaceRecoveryCodes(userID, code string) ([]string, string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, "", fmt.Errorf("用户无效")
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	enabled, err := userTOTPEnabledLocked(userID)
	if err != nil {
		return nil, "", err
	}
	if !enabled {
		return nil, "", fmt.Errorf("尚未启用两步验证")
	}
	return replaceRecoveryCodesLocked(userID, code)
}

// replaceRecoveryCodesAtomic 在同一把锁内校验已启用状态、验证码并替换恢复码。
func replaceRecoveryCodesAtomic(userID, code string) ([]string, string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, "", fmt.Errorf("用户无效")
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	enabled, err := userTOTPEnabledLocked(userID)
	if err != nil {
		return nil, "", err
	}
	if !enabled {
		return nil, "", fmt.Errorf("尚未启用两步验证")
	}
	return replaceRecoveryCodesLocked(userID, code)
}

// VerifyUserTOTP 原子验证 TOTP 或恢复码；任何存储异常均失败关闭。
func VerifyUserTOTP(userID, code string) (bool, string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false, "", nil
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		return false, "", err
	}
	return verifyUserTOTPLocked(rec, code)
}
