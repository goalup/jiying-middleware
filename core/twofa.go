// twofa.go: 2FA 记录、存储、状态、启用禁用与恢复码锚点。
package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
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
