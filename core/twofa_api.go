// twofa_api.go: 2FA 管理 API、状态辅助与离线重置入口。
package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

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
