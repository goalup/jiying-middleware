// twofa_crypto.go: TOTP 生成校验、恢复码哈希与密钥加解密。
package core

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"time"
)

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
