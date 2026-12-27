// jiying_user.go: 即应账号登录、会话快照与账号通道状态管理。
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type UserLogin struct {
	BaseURL   string
	Email     string
	Password  string
	CodeLogin bool
}

func UserLoginFromEnv() UserLogin {
	return UserLogin{
		BaseURL:  strings.TrimRight(strings.TrimSpace(os.Getenv("JIYING_HTTP_URL")), "/"),
		Email:    strings.TrimSpace(os.Getenv("JIYING_USER_EMAIL")),
		Password: os.Getenv("JIYING_USER_PASSWORD"),
	}
}

func (u UserLogin) configured() bool {
	return u.BaseURL != "" && u.Email != "" && (u.Password != "" || u.CodeLogin)
}

type userSessionSnapshot struct {
	Email           string
	BaseURL         string
	Token           string
	Client          *http.Client
	CodeLogin       bool
	invalidateOn401 bool
}

var userSession = struct {
	sync.Mutex
	snapshot userSessionSnapshot
}{}

func sessionSnapshot() userSessionSnapshot {
	userSession.Lock()
	defer userSession.Unlock()
	return userSession.snapshot
}

func setSessionSnapshot(snapshot userSessionSnapshot) {
	userSession.Lock()
	userSession.snapshot = snapshot
	userSession.Unlock()
	invalidateAccountProfileCache()
}

func clearSessionSnapshot(email string) {
	userSession.Lock()
	if email == "" || accountEmailEqual(userSession.snapshot.Email, email) {
		userSession.snapshot = userSessionSnapshot{}
	}
	userSession.Unlock()
	invalidateAccountProfileCache()
}

func accountSessionFor(cfg UserLogin, token string) userSessionSnapshot {
	return userSessionSnapshot{
		Email:           strings.TrimSpace(cfg.Email),
		BaseURL:         strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		Token:           token,
		Client:          newAccountHTTPClient(30 * time.Second),
		CodeLogin:       cfg.CodeLogin,
		invalidateOn401: true,
	}
}

func SetUserSession(email, token string) {
	email = strings.TrimSpace(email)
	token = strings.TrimSpace(token)
	if email == "" || token == "" {
		clearSessionSnapshot("")
		return
	}
	cfg := UserLogin{BaseURL: strings.TrimRight(strings.TrimSpace(CurrentAccountConfig().BaseURL), "/"), Email: email}
	if account, ok := FindAccountConn(email); ok {
		cfg = UserLogin{BaseURL: account.BaseURL, Email: account.Email, Password: account.Secret, CodeLogin: account.CodeLogin}
	}
	setSessionSnapshot(accountSessionFor(cfg, token))
}

func UserSessionStatus() string {
	snapshot := sessionSnapshot()
	if snapshot.Token == "" {
		return "账号未登录"
	}
	return "账号已登录 " + snapshot.Email
}

func UserSessionEmail() string {
	return sessionSnapshot().Email
}

func userLoggedIn() bool {
	return sessionSnapshot().Token != ""
}

func loginUser(ctx context.Context, cfg UserLogin) error {
	return loginAccount(ctx, cfg, false)
}

func loginAccount(ctx context.Context, cfg UserLogin, code bool) error {
	token, err := loginAccountToken(ctx, cfg, code)
	if err != nil {
		return err
	}
	if err := upsertAccountConnConfig(AccountConn{
		BaseURL:   cfg.BaseURL,
		Email:     cfg.Email,
		Secret:    cfg.Password,
		CodeLogin: code || cfg.CodeLogin,
	}); err != nil {
		clearSessionSnapshot(cfg.Email)
		return err
	}
	setActiveAccountEmail(cfg.Email)
	setSessionSnapshot(accountSessionFor(cfg, token))
	saveUserToken(cfg.Email, token)
	return nil
}

func loginAccountToken(ctx context.Context, cfg UserLogin, code bool) (string, error) {
	if !cfg.configured() {
		return "", fmt.Errorf("账号通道未配置")
	}
	if err := validateOutboundURL(cfg.BaseURL, false); err != nil {
		return "", fmt.Errorf("服务地址不可用: %w", err)
	}
	client := newAccountHTTPClient(20 * time.Second)
	loginBody := map[string]string{"email": cfg.Email}
	path := cfg.BaseURL + "/api/client/auth/login"
	if code {
		loginBody["code"] = cfg.Password
		path = cfg.BaseURL + "/api/client/auth/email-code/login"
	} else {
		loginBody["password"] = cfg.Password
	}
	raw, cookies, err := postJSONClient(ctx, client, path, loginBody)
	if err != nil {
		return "", err
	}
	var parsed struct {
		Data struct {
			MobileSession string `json:"mobile_session"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &parsed)
	token := parsed.Data.MobileSession
	if token == "" {
		for _, c := range cookies {
			if c.Name == "user_session" && c.Value != "" {
				token = c.Value
			}
		}
	}
	if token == "" {
		return "", fmt.Errorf("登录未返回会话")
	}
	return token, nil
}

func postJSONClient(ctx context.Context, client *http.Client, url string, body map[string]string) ([]byte, []*http.Cookie, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Dianbao-Mobile-Session", "1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode >= 300 {
		var env struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(out, &env)
		if env.Error.Message != "" {
			return nil, nil, fmt.Errorf("%s", env.Error.Message)
		}
		return nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return out, resp.Cookies(), nil
}

func RequestLoginCode(ctx context.Context, base, email string) (int, int, error) {
	if err := validateOutboundURL(base, false); err != nil {
		return 0, 0, err
	}
	client := newAccountHTTPClient(20 * time.Second)
	raw, _, err := postJSONClient(ctx, client, strings.TrimRight(base, "/")+"/api/client/auth/email-code/request", map[string]string{"email": email})
	if err != nil {
		return 0, 0, err
	}
	var parsed struct {
		Data struct {
			ExpiresInSeconds  int `json:"expires_in_seconds"`
			RetryAfterSeconds int `json:"retry_after_seconds"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return 0, 0, fmt.Errorf("验证码请求响应解析失败")
	}
	return parsed.Data.ExpiresInSeconds, parsed.Data.RetryAfterSeconds, nil
}

func UserCall(ctx context.Context, method, path string, body any) ([]byte, error) {
	if !accountChannelEnabled() {
		return nil, errAccountChannelDisabled
	}
	if !userLoggedIn() {
		account := CurrentAccountConfig()
		if account.CodeLogin {
			return nil, errAccountNeedsCode
		}
		if err := loginUser(ctx, account); err != nil {
			return nil, err
		}
	}
	return userCallSnapshot(ctx, sessionSnapshot(), method, path, body)
}

func userCallSnapshot(ctx context.Context, snapshot userSessionSnapshot, method, path string, body any) ([]byte, error) {
	if snapshot.Token == "" {
		return nil, errAccountNotLoggedIn
	}
	if snapshot.Client == nil || snapshot.BaseURL == "" {
		return nil, fmt.Errorf("账号会话快照不完整，请重新登录")
	}
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, snapshot.BaseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+snapshot.Token)
	resp, err := snapshot.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		if snapshot.invalidateOn401 {
			invalidateUserSessionIfToken(snapshot.Email, snapshot.Token)
		}
		return out, fmt.Errorf("账号会话失效")
	}
	if resp.StatusCode >= 300 {
		return out, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return out, nil
}

// invalidateUserSessionIfToken 仅在会话 token 未变化时清理，防止旧请求的 401 清掉新登录态。
func invalidateUserSessionIfToken(email, token string) bool {
	email = strings.TrimSpace(email)
	token = strings.TrimSpace(token)
	if email == "" || token == "" {
		return false
	}
	userSession.Lock()
	if !accountEmailEqual(userSession.snapshot.Email, email) || userSession.snapshot.Token != token {
		userSession.Unlock()
		return false
	}
	userSession.snapshot = userSessionSnapshot{}
	userSession.Unlock()
	invalidateAccountProfileCache()
	clearUserToken(email)
	return true
}

func initUserChannel() {
	account := CurrentAccountConn()
	if !account.configured() {
		return
	}
	if userLoggedIn() {
		return
	}
	if account.CodeLogin {
		// 验证码账号不能在启动时自动登录，等待面板重新获取验证码。
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := loginUser(ctx, CurrentAccountConfig()); err != nil {
			GetMyLog().Warn("即应账号登录失败")
			return
		}
		GetMyLog().Info("即应账号通道已登录")
	}()
}
