package core

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	twoFABucketName       = "jiyingUser2FA"
	twoFAChallengesBucket = "jiying2FAChallenges"
	twoFACodeLen          = 6
	twoFAPeriod           = 30
	twoFAPendingTTL       = 15 * time.Minute
	twoFAChallengeTTL     = 300 * time.Second
	recoveryCodeCount     = 10
	recoveryCodeAlphabet  = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

const (
	twoFAChallengeCookie = "jiying_2fa_challenge"
	twoFAChallengeScope  = "totp_challenge"
)

// TOTP 测试可注入时间；生产路径始终使用系统时间。
var totpNow = time.Now

type twoFARecord struct {
	UserID           string   `json:"user_id"`
	Enabled          bool     `json:"enabled"`
	Secret           string   `json:"secret,omitempty"`
	PendingSecret    string   `json:"pending_secret,omitempty"`
	PendingExpiresAt int64    `json:"pending_expires_at,omitempty"`
	RecoveryHashes   []string `json:"recovery_hashes,omitempty"`
	EnabledAt        string   `json:"enabled_at,omitempty"`
	LastUsedAt       string   `json:"last_used_at,omitempty"`
	LastUsedStep     int64    `json:"last_used_step,omitempty"`
}

type twoFAChallengeRecord struct {
	UserID string `json:"user_id"`
	Exp    int64  `json:"exp"`
	Epoch  int64  `json:"epoch"`
}

const (
	twoFANoMatchStep int64 = math.MinInt64
)

var errTwoFANotEnabled = errors.New("尚未启用两步验证")

var (
	twoFAMu           sync.Mutex
	twoFABucket       Bucket
	twoFABucketKey    string
	twoFAChallengeBk  Bucket
	twoFAChallengeID  string
	consoleUserExists struct {
		sync.RWMutex
		fn func(userID string) bool
	}
	twoFAVerifier struct {
		sync.RWMutex
		fn func(userID, password string) bool
	}
)

// SetConsolePasswordVerifier 注入控制台口令校验，避免 core 反向依赖 users。
func SetConsolePasswordVerifier(fn func(userID, password string) bool) {
	twoFAVerifier.Lock()
	twoFAVerifier.fn = fn
	twoFAVerifier.Unlock()
}

func verifyConsolePassword(userID, password string) bool {
	twoFAVerifier.RLock()
	fn := twoFAVerifier.fn
	twoFAVerifier.RUnlock()
	return fn != nil && fn(userID, password)
}

// SetConsoleUserExists 注册用户存在性检查；传入 nil 可清除。
func SetConsoleUserExists(fn func(userID string) bool) {
	consoleUserExists.Lock()
	consoleUserExists.fn = fn
	consoleUserExists.Unlock()
}

func hasConsoleUser(userID string) (bool, bool) {
	consoleUserExists.RLock()
	fn := consoleUserExists.fn
	consoleUserExists.RUnlock()
	if fn == nil {
		return false, false
	}
	return fn(userID), true
}

// CurrentConsoleUserExists 返回当前注册的用户存在性检查，供测试保存和恢复全局注入。
func CurrentConsoleUserExists() func(userID string) bool {
	consoleUserExists.RLock()
	defer consoleUserExists.RUnlock()
	return consoleUserExists.fn
}

func twoFABucketHandle() Bucket {
	if BucketApp == nil {
		return nil
	}
	if twoFABucket != nil && twoFABucketKey == BucketApp.String() {
		return twoFABucket
	}
	b, err := MakeBucket(twoFABucketName, 6)
	if err != nil || b == nil {
		return nil
	}
	twoFABucket = b
	twoFABucketKey = BucketApp.String()
	return b
}

func twoFAChallengeBucketHandle() Bucket {
	if BucketApp == nil {
		return nil
	}
	if twoFAChallengeBk != nil && twoFAChallengeID == BucketApp.String() {
		return twoFAChallengeBk
	}
	b, err := MakeBucket(twoFAChallengesBucket, 6)
	if err != nil || b == nil {
		return nil
	}
	twoFAChallengeBk = b
	twoFAChallengeID = BucketApp.String()
	return b
}

func loadTwoFALocked(userID string) (*twoFARecord, error) {
	if BucketApp == nil {
		return nil, fmt.Errorf("2FA 存储不可用")
	}
	b := twoFABucketHandle()
	if b == nil {
		return nil, fmt.Errorf("2FA 存储不可用")
	}
	raw := b.GetString("user:" + userID)
	if raw == "" {
		return nil, nil
	}
	var rec twoFARecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, fmt.Errorf("2FA 记录解析失败")
	}
	if rec.UserID == "" {
		rec.UserID = userID
	}
	return &rec, nil
}

func saveTwoFALocked(rec *twoFARecord) error {
	if rec == nil || strings.TrimSpace(rec.UserID) == "" {
		return fmt.Errorf("2FA 记录无效")
	}
	b := twoFABucketHandle()
	if b == nil {
		return fmt.Errorf("2FA 存储不可用")
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("2FA 记录保存失败")
	}
	if !b.Set("user:"+rec.UserID, string(raw)) {
		return fmt.Errorf("2FA 记录保存失败")
	}
	return nil
}

func deleteTwoFALocked(userID string) error {
	b := twoFABucketHandle()
	if b == nil {
		return fmt.Errorf("2FA 存储不可用")
	}
	b.Delete("user:" + userID)
	return nil
}

func decryptTwoFASecretLocked(value string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("2FA 密钥缺失")
	}
	if !strings.HasPrefix(value, secretEncPrefix) {
		return "", fmt.Errorf("2FA 密钥未加密")
	}
	plain := openSecret(value)
	if plain == "" || strings.HasPrefix(plain, secretEncPrefix) {
		return "", fmt.Errorf("2FA 密钥解密失败")
	}
	return plain, nil
}

func generateTOTPSecret() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("生成密钥失败")
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw), nil
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	secret = strings.ToUpper(strings.TrimSpace(secret))
	if secret == "" {
		return nil, fmt.Errorf("密钥为空")
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil || len(raw) == 0 {
		return nil, fmt.Errorf("密钥格式无效")
	}
	return raw, nil
}

func totpAt(secret string, at time.Time) (string, int64, error) {
	raw, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", 0, err
	}
	unix := at.Unix()
	if unix < 0 && unix%twoFAPeriod != 0 {
		return "", 0, fmt.Errorf("时间步异常")
	}
	step := unix / twoFAPeriod
	if step <= 0 || step > math.MaxInt64/2 {
		return "", 0, fmt.Errorf("时间步异常")
	}
	return totpCodeStep(raw, step), step, nil
}

func totpCodeStep(key []byte, step int64) string {
	counter := make([]byte, 8)
	u := uint64(step)
	for i := 7; i >= 0; i-- {
		counter[i] = byte(u)
		u >>= 8
	}
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(counter)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 |
		uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 |
		uint32(sum[offset+3])
	return fmt.Sprintf("%06d", value%1000000)
}

func validTOTPInput(code string) bool {
	if len(code) != twoFACodeLen {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// verifyTOTPForRecordLocked 校验并原子推进 last_used_step；防重放包含同一步与更早步骤。
func matchTOTPStepLocked(rec *twoFARecord, secret, code string, step int64) (int64, error) {
	raw, err := decodeTOTPSecret(secret)
	if err != nil {
		return twoFANoMatchStep, err
	}
	if rec.LastUsedStep < -1 || step <= 0 || step > math.MaxInt64/2 {
		return twoFANoMatchStep, fmt.Errorf("时间步异常")
	}
	code = strings.TrimSpace(code)
	if !validTOTPInput(code) {
		return twoFANoMatchStep, nil
	}
	matchedStep := twoFANoMatchStep
	for delta := int64(-1); delta <= 1; delta++ {
		candidate := step + delta
		if candidate <= 0 || candidate > math.MaxInt64/2 {
			continue
		}
		expected := totpCodeStep(raw, step+delta)
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			matchedStep = step + delta
		}
	}
	if matchedStep <= rec.LastUsedStep {
		return twoFANoMatchStep, nil
	}
	return matchedStep, nil
}

func verifyTOTPForRecordLocked(rec *twoFARecord, secret, code string, step int64) (bool, error) {
	matchedStep, err := matchTOTPStepLocked(rec, secret, code, step)
	if err != nil || matchedStep == twoFANoMatchStep {
		return false, err
	}
	rec.LastUsedStep = matchedStep
	rec.LastUsedAt = totpNow().Format(time.RFC3339)
	if err := saveTwoFALocked(rec); err != nil {
		return false, err
	}
	return true, nil
}

func normalizeRecoveryCode(s string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(s)) {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		if strings.ContainsRune(recoveryCodeAlphabet, r) {
			b.WriteRune(r)
			continue
		}
		return "", false
	}
	return b.String(), true
}

func validRecoveryInput(code string) bool {
	if len(code) != 8 {
		return false
	}
	for _, r := range code {
		if !strings.ContainsRune(recoveryCodeAlphabet, r) {
			return false
		}
	}
	return true
}

func generateRecoveryCodes() ([]string, []string, error) {
	codes := make([]string, 0, recoveryCodeCount)
	hashes := make([]string, 0, recoveryCodeCount)
	for i := 0; i < recoveryCodeCount; i++ {
		raw := make([]byte, 8)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, fmt.Errorf("生成恢复码失败")
		}
		var normalized strings.Builder
		for _, v := range raw {
			normalized.WriteByte(recoveryCodeAlphabet[int(v)%len(recoveryCodeAlphabet)])
		}
		plain := normalized.String()
		codes = append(codes, plain[:4]+"-"+plain[4:])
		salt := make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return nil, nil, fmt.Errorf("生成恢复码失败")
		}
		hash := sha256.Sum256(append(salt, []byte(plain)...))
		hashes = append(hashes, hex.EncodeToString(salt)+":"+hex.EncodeToString(hash[:]))
	}
	return codes, hashes, nil
}

func hashRecoveryInput(code string, salt []byte) string {
	sum := sha256.Sum256(append(append([]byte(nil), salt...), []byte(code)...))
	return hex.EncodeToString(sum[:])
}

func consumeRecoveryCodeLocked(rec *twoFARecord, input string) (bool, error) {
	normalized, valid := normalizeRecoveryCode(input)
	if !valid || !validRecoveryInput(normalized) {
		return false, nil
	}
	matched := -1
	for i, stored := range rec.RecoveryHashes {
		parts := strings.Split(stored, ":")
		if len(parts) != 2 {
			return false, fmt.Errorf("恢复码记录损坏")
		}
		salt, err := hex.DecodeString(parts[0])
		if err != nil || len(salt) == 0 {
			return false, fmt.Errorf("恢复码记录损坏")
		}
		expectedHash, err := hex.DecodeString(parts[1])
		if err != nil || len(expectedHash) != sha256.Size {
			return false, fmt.Errorf("恢复码记录损坏")
		}
		computed, err := hex.DecodeString(hashRecoveryInput(normalized, salt))
		if err != nil {
			return false, fmt.Errorf("恢复码记录损坏")
		}
		if subtle.ConstantTimeCompare(computed, expectedHash) == 1 {
			matched = i
		}
	}
	if matched < 0 {
		return false, nil
	}
	rec.RecoveryHashes = append(rec.RecoveryHashes[:matched], rec.RecoveryHashes[matched+1:]...)
	rec.LastUsedAt = totpNow().Format(time.RFC3339)
	if err := saveTwoFALocked(rec); err != nil {
		return false, err
	}
	return true, nil
}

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

func BeginTOTPChallenge(c *gin.Context, userID string) error {
	userID = strings.TrimSpace(userID)
	if c == nil || userID == "" || SessionStore == nil {
		return fmt.Errorf("无法发起两步验证")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("无法发起两步验证")
	}
	nonce := hex.EncodeToString(raw)
	now := totpNow()
	twoFAMu.Lock()
	b := twoFAChallengeBucketHandle()
	if b == nil {
		twoFAMu.Unlock()
		return fmt.Errorf("2FA 挑战存储不可用")
	}
	rec := twoFAChallengeRecord{UserID: userID, Exp: now.Add(twoFAChallengeTTL).Unix(), Epoch: SessionEpoch(userID)}
	encoded, _ := json.Marshal(rec)
	if !b.Set(challengeKey(nonce), string(encoded)) {
		twoFAMu.Unlock()
		return fmt.Errorf("2FA 挑战保存失败")
	}
	// 清理最少有害的过期挑战，防止无界增长。
	if ks, ok := b.(interface{ Keys() []string }); ok {
		for _, k := range ks.Keys() {
			rawVal := b.GetString(k)
			var old twoFAChallengeRecord
			if json.Unmarshal([]byte(rawVal), &old) == nil && old.Exp < now.Unix() {
				b.Delete(k)
			}
		}
	}
	twoFAMu.Unlock()
	s, err := SessionStore.Get(c.Request, twoFAChallengeCookie)
	if err != nil {
		return fmt.Errorf("无法发起两步验证")
	}
	s.Values = map[interface{}]interface{}{"nonce": nonce, "scope": twoFAChallengeScope}
	s.Options.Path = "/"
	s.Options.HttpOnly = true
	s.Options.SameSite = http.SameSiteLaxMode
	s.Options.Secure = RequestIsHTTPS(c)
	s.Options.MaxAge = int(twoFAChallengeTTL / time.Second)
	if err := s.Save(c.Request, c.Writer); err != nil {
		twoFAMu.Lock()
		b.Delete(challengeKey(nonce))
		twoFAMu.Unlock()
		return fmt.Errorf("无法发起两步验证")
	}
	return nil
}

func challengeKey(nonce string) string {
	sum := sha256.Sum256([]byte(nonce))
	return hex.EncodeToString(sum[:])
}

func PendingTOTPChallenge(c *gin.Context) (string, string, bool) {
	if c == nil || SessionStore == nil {
		return "", "", false
	}
	s, err := SessionStore.Get(c.Request, twoFAChallengeCookie)
	if err != nil {
		return "", "", false
	}
	nonce, _ := s.Values["nonce"].(string)
	scope, _ := s.Values["scope"].(string)
	if nonce == "" || scope != twoFAChallengeScope {
		return "", "", false
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	b := twoFAChallengeBucketHandle()
	if b == nil {
		return "", "", false
	}
	raw := b.GetString(challengeKey(nonce))
	if raw == "" {
		return "", "", false
	}
	var rec twoFAChallengeRecord
	if json.Unmarshal([]byte(raw), &rec) != nil || rec.UserID == "" || rec.Exp <= totpNow().Unix() {
		b.Delete(challengeKey(nonce))
		return "", "", false
	}
	if rec.Epoch != SessionEpoch(rec.UserID) {
		b.Delete(challengeKey(nonce))
		return "", "", false
	}
	return rec.UserID, nonce, true
}

func ConsumeTOTPChallenge(c *gin.Context, nonce string) {
	nonce = strings.TrimSpace(nonce)
	if nonce != "" {
		twoFAMu.Lock()
		if b := twoFAChallengeBucketHandle(); b != nil {
			b.Delete(challengeKey(nonce))
		}
		twoFAMu.Unlock()
	}
	clearTwoFAChallengeCookie(c)
}

func ClearTOTPChallenge(c *gin.Context) {
	clearTwoFAChallengeCookie(c)
}

func clearTwoFAChallengeCookie(c *gin.Context) {
	if c == nil {
		return
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     twoFAChallengeCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   RequestIsHTTPS(c),
		SameSite: http.SameSiteLaxMode,
	})
}

func twoFAFail(c *gin.Context, msg, action, detail string) {
	RecordAudit(consoleUser(c), action, consoleUser(c), detail, "失败")
	jiyingErr(c, msg)
}

// ResetUserTOTP 删除指定账号的 2FA 记录（含已启用记录或待确认绑定）。
// wasEnabled 表示删除前是否处于已启用状态；existed 表示删除前是否存在任意 2FA 记录。
func ResetUserTOTP(userID string) (wasEnabled bool, existed bool, err error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false, false, nil
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		return false, false, err
	}
	if rec == nil {
		return false, false, nil
	}
	if err := deleteTwoFALocked(userID); err != nil {
		return false, false, err
	}
	return rec.Enabled, true, nil
}

// ResetUserTOTPOffline 直接通过本地桶删除指定账号的 2FA 记录，供停服后的 CLI 使用；
// 不初始化 HTTP、插件、定时任务或其他子系统。调用方需 FlushBucketWritesErr()。
func ResetUserTOTPOffline(userID string) (existed bool, err error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false, nil
	}
	b, err := MakeBucket(twoFABucketName, 6)
	if err != nil {
		return false, fmt.Errorf("打开两步验证存储失败（请先停止正在运行的 jymw 服务并确认数据目录正确）: %w", err)
	}
	if b == nil {
		return false, fmt.Errorf("打开两步验证存储失败（请先停止正在运行的 jymw 服务并确认数据目录正确）")
	}
	key := "user:" + userID
	if b.GetString(key) == "" {
		return false, nil
	}
	b.Delete(key)
	return true, nil
}

func registerTwoFAApi() {
	g := Server.Group("/jiying/api/security/2fa", requireLogin)
	g.GET("", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		status, err := TwoFAStatus(userID)
		if err != nil {
			twoFAFail(c, "读取两步验证状态失败", "2fa.status", "读取失败")
			return
		}
		jiyingJSON(c, status)
	})
	g.POST("/setup", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		password := c.PostForm("password")
		key := "2fa-mgmt|" + userID
		if !ReserveLoginAttempt(key) {
			twoFAFail(c, "尝试次数过多，请稍后重试", "2fa.setup.fail", "触发限流")
			return
		}
		if !verifyConsolePassword(userID, password) {
			twoFAFail(c, "当前密码不正确", "2fa.setup.fail", "密码错误")
			return
		}
		ResetLoginFailures(key)
		twoFAMu.Lock()
		rec, err := loadTwoFALocked(userID)
		if err != nil {
			twoFAMu.Unlock()
			twoFAFail(c, "读取两步验证状态失败", "2fa.setup.fail", "读取失败")
			return
		}
		if rec == nil {
			rec = &twoFARecord{UserID: userID}
		}
		secret, err := beginTOTPSetupLocked(rec)
		twoFAMu.Unlock()
		if err != nil {
			if strings.Contains(err.Error(), "已启用") {
				twoFAFail(c, err.Error(), "2fa.setup.fail", "已启用")
			} else {
				twoFAFail(c, "生成绑定密钥失败，请稍后重试", "2fa.setup.fail", "保存失败")
			}
			return
		}
		RecordAudit(userID, "2fa.setup", userID, "已生成绑定密钥", "成功")
		jiyingJSON(c, gin.H{
			"secret":      secret,
			"otpauth_uri": otpauthURI(userID, secret),
			"expires_in":  int(twoFAPendingTTL / time.Second),
		})
	})
	g.POST("/enable", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		code := strings.TrimSpace(c.PostForm("code"))
		key := "2fa-mgmt|" + userID
		if !ReserveLoginAttempt(key) {
			twoFAFail(c, "尝试次数过多，请稍后重试", "2fa.enable.fail", "触发限流")
			return
		}
		codes, alreadyEnabled, err := enableUserTOTPAtomic(userID, code)
		if err != nil {
			twoFAFail(c, "验证码错误或已过期", "2fa.enable.fail", "验证失败")
			return
		}
		if alreadyEnabled {
			twoFAFail(c, "已启用两步验证，请先停用后再重新绑定", "2fa.enable.fail", "已启用或状态异常")
			return
		}
		ResetLoginFailures(key)
		RecordAudit(userID, "2fa.enable", userID, "两步验证已启用", "成功")
		jiyingJSON(c, gin.H{"enabled": true, "recovery_codes": codes})
	})
	g.POST("/disable", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		password := c.PostForm("password")
		code := strings.TrimSpace(c.PostForm("code"))
		key := "2fa-mgmt|" + userID
		if !ReserveLoginAttempt(key) {
			twoFAFail(c, "尝试次数过多，请稍后重试", "2fa.disable.fail", "触发限流")
			return
		}
		if !verifyConsolePassword(userID, password) {
			twoFAFail(c, "当前密码不正确", "2fa.disable.fail", "密码错误")
			return
		}
		ok, _, err := DisableUserTOTP(userID, code)
		if err != nil {
			if errors.Is(err, errTwoFANotEnabled) {
				twoFAFail(c, errTwoFANotEnabled.Error(), "2fa.disable.fail", "未启用")
				return
			}
			logTwoFAInternalError("disable", err)
			twoFAFail(c, "验证码错误或已过期", "2fa.disable.fail", "状态异常")
			return
		}
		if !ok {
			twoFAFail(c, "验证码错误或已过期", "2fa.disable.fail", "验证失败")
			return
		}
		ResetLoginFailures(key)
		RecordAudit(userID, "2fa.disable", userID, "两步验证已停用", "成功")
		jiyingJSON(c, gin.H{"enabled": false})
	})
	g.POST("/recovery-codes", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		password := c.PostForm("password")
		code := strings.TrimSpace(c.PostForm("code"))
		key := "2fa-mgmt|" + userID
		if !ReserveLoginAttempt(key) {
			twoFAFail(c, "尝试次数过多，请稍后重试", "2fa.recovery.regenerate.fail", "触发限流")
			return
		}
		if !verifyConsolePassword(userID, password) {
			twoFAFail(c, "当前密码不正确", "2fa.recovery.regenerate.fail", "密码错误")
			return
		}
		codes, _, err := replaceRecoveryCodesAtomic(userID, code)
		if err != nil {
			if strings.Contains(err.Error(), "尚未启用") {
				twoFAFail(c, err.Error(), "2fa.recovery.regenerate.fail", "未启用")
				return
			}
			logTwoFAInternalError("recovery-codes", err)
			twoFAFail(c, "验证码错误或已过期", "2fa.recovery.regenerate.fail", "状态异常")
			return
		}
		if codes == nil {
			twoFAFail(c, "验证码错误或已过期", "2fa.recovery.regenerate.fail", "验证失败")
			return
		}
		ResetLoginFailures(key)
		RecordAudit(userID, "2fa.recovery.regenerate", userID, "恢复码已重新生成", "成功")
		jiyingJSON(c, gin.H{"recovery_codes": codes})
	})
	g.POST("/reset", requireRole(RoleMaster), requireConsoleSession, func(c *gin.Context) {
		username := strings.TrimSpace(c.PostForm("username"))
		password := c.PostForm("password")
		confirm := strings.TrimSpace(c.PostForm("confirm"))
		actor := consoleUser(c)
		if username == "" {
			jiyingErr(c, "用户名不能为空")
			return
		}
		if username == actor {
			jiyingErr(c, "不能通过管理员接口重置当前登录账号；请使用账号安全面板或离线重置")
			return
		}
		if confirm != username {
			jiyingErr(c, "请输入要重置的用户名以确认")
			return
		}
		guardKey := "2fa-admin-reset|" + actor
		if !ReserveLoginAttempt(guardKey) {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "触发限流", "失败")
			jiyingErr(c, "尝试次数过多，请稍后重试")
			return
		}
		if !verifyConsolePassword(actor, password) {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "密码错误", "失败")
			jiyingErr(c, "当前管理员密码不正确")
			return
		}
		matches, available := hasConsoleUser(username)
		if !available {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "用户校验不可用", "失败")
			jiyingErr(c, "用户校验暂不可用，请稍后重试")
			return
		}
		if !matches {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "目标用户不存在", "失败")
			jiyingErr(c, "目标用户不存在")
			return
		}
		wasEnabled, existed, err := ResetUserTOTP(username)
		if err != nil {
			logTwoFAInternalError("admin-reset", err)
			RecordAudit(actor, "2fa.admin.reset.fail", username, "状态异常", "失败")
			jiyingErr(c, "重置失败，请稍后重试")
			return
		}
		if !existed {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "未启用两步验证", "失败")
			jiyingErr(c, "该账号未启用两步验证")
			return
		}
		BumpSessionEpoch(username)
		ResetLoginFailures(guardKey)
		RecordAudit(actor, "2fa.admin.reset", username, "已清除两步验证并失效会话", "成功")
		jiyingJSON(c, gin.H{"username": username, "reset": true, "was_enabled": wasEnabled})
	})
}

// twoFAStatusForTests 暴露内部状态给同包测试，避免测试直接依赖磁盘格式。
func twoFAStatusForTests(userID string) map[string]any {
	status, _ := TwoFAStatus(userID)
	return status
}

func logTwoFAInternalError(action string, err error) {
	if err == nil {
		return
	}
	var redacted error = errors.New("2FA 存储或加解密异常")
	GetMyLog().Warn("2FA 操作失败 %s: %v", action, redacted)
}
