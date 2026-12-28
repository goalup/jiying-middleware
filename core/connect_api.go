// connect_api.go: 接入配置管理 API、状态探测与敏感值脱敏。
package core

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func registerConnectAPI() {
	g := Server.Group("/jiying/api/connect", requireLogin)
	g.GET("/status", connectStatus)
	g.GET("/readiness", connectReadiness)
	g.POST("/app", requireRole(RoleOps), requireConsoleSession, connectApp)
	g.POST("/test-app", requireRole(RoleOps), requireConsoleSession, connectTestApp)
	g.POST("/account", requireRole(RoleOps), requireConsoleSession, connectAccount)
	g.POST("/test-account", requireRole(RoleOps), requireConsoleSession, connectTestAccount)
	g.POST("/account/logout", requireRole(RoleOps), requireConsoleSession, connectAccountLogout)
	g.GET("/account/health", connectAccountHealth)
	g.POST("/account/health/check", requireRole(RoleOps), requireConsoleSession, connectAccountHealthCheck)
	g.POST("/request-code", requireRole(RoleOps), requireConsoleSession, connectRequestCode)
	g.POST("/login-code", requireRole(RoleOps), requireConsoleSession, connectLoginCode)
}

func maskSecret(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	// 只表示“已配置”，不暴露密钥的任何字符。
	return "****"
}

func connectStatus(c *gin.Context) {
	apps := AppPoolSnapshot()
	configured := len(loadAppConns())
	acctConn := CurrentAccountConn()
	acctCfg := UserLogin{BaseURL: acctConn.BaseURL, Email: acctConn.Email, Password: acctConn.Secret}
	profile := cachedAccountProfile(c.Request.Context())
	var def AppPoolItem
	for _, a := range apps {
		if a.IsDefault {
			def = a
			break
		}
	}
	jiyingJSON(c, gin.H{
		"app": gin.H{
			"configured":  def.AppID != "",
			"ws_url":      def.WSURL,
			"app_id":      def.AppID,
			"name":        def.Name,
			"avatar_url":  def.AvatarURL,
			"description": def.Description,
			"connected":   def.Online,
			"count":       len(apps),
			"assigned":    len(apps),
			"total":       configured,
		},
		"apps":     apps,
		"accounts": AccountPoolSnapshot(),
		"account": gin.H{
			"configured":    acctConn.configured(),
			"enabled":       accountChannelEnabled(),
			"code_login":    acctConn.CodeLogin,
			"base_url":      maskURL(acctCfg.BaseURL),
			"id":            profile.ID,
			"email":         firstNonEmpty(profile.Email, acctCfg.Email),
			"nickname":      profile.Nickname,
			"avatar_url":    profile.AvatarURL,
			"secret_masked": maskSecret(acctCfg.Password),
			"logged_in":     userLoggedIn(),
			"status":        UserSessionStatus(),
			"health":        accountHealthSnapshot(),
		},
		"runtime": gin.H{
			"uptime":   JiyingUptime(),
			"time":     time.Now().Format("2006-01-02 15:04:05"),
			"instance": instanceSnapshot(),
		},
		"readiness": connectionReadiness(),
	})
}

func connectReadiness(c *gin.Context) {
	jiyingJSON(c, connectionReadiness())
}

func maskURL(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	i := strings.Index(s, "://")
	if i < 0 {
		return s
	}
	return s[:i+3] + strings.Repeat("*", 8)
}

// stripURLCredentials 去掉地址中的 userinfo（user:password@），
// 只读展示账号地址时避免把嵌在 URL 里的凭据一并回显。
func stripURLCredentials(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User == nil {
		return s
	}
	u.User = nil
	return u.String()
}

// maskedSentinel 判断前端回传的值是否为掩码占位（形如 wss://********）或空值。
// 控制台表单会用掩码值回填地址字段，提交时若原样回传，必须按“未修改”处理，
// 否则会把掩码当成真实地址落库，导致连接失效。
func maskedSentinel(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	i := strings.Index(s, "://")
	if i < 0 {
		return false
	}
	host := s[i+3:]
	if j := strings.IndexAny(host, "/?#"); j >= 0 {
		host = host[:j]
	}
	return host != "" && strings.Trim(host, "*") == ""
}

// resolveAppWSURL 在提交值为空或掩码时回退到已存的同应用地址。
func resolveAppWSURL(submitted, appID string) string {
	if !maskedSentinel(submitted) {
		return strings.TrimSpace(submitted)
	}
	for _, a := range loadAppConns() {
		if a.AppID == appID && strings.TrimSpace(a.WSURL) != "" {
			return a.WSURL
		}
	}
	return ""
}

// resolveAccountBaseURL 在提交值为空或掩码时回退到提交邮箱对应的已存地址。
func resolveAccountBaseURL(submitted, email string) string {
	submitted = strings.TrimRight(strings.TrimSpace(submitted), "/")
	if !maskedSentinel(submitted) {
		return submitted
	}
	if stored, ok := FindAccountConn(email); ok {
		return strings.TrimRight(stored.BaseURL, "/")
	}
	return ""
}

// findAppConn 按应用 ID 查询已保存的连接配置。
func findAppConn(appID string) (AppConn, bool) {
	for _, a := range loadAppConns() {
		if a.AppID == appID {
			return a, true
		}
	}
	return AppConn{}, false
}

func connectApp(c *gin.Context) {
	appID := strings.TrimSpace(c.PostForm("app_id"))
	submittedWS := strings.TrimSpace(c.PostForm("ws_url"))
	wsURL := resolveAppWSURL(submittedWS, appID)
	secret := c.PostForm("app_secret")
	if wsURL == "" || appID == "" || secret == "" {
		RecordAudit(consoleUser(c), "connect.app", appID, "", "失败: 缺少参数")
		jiyingErr(c, "缺少应用地址 / ID / 密钥")
		return
	}
	if !isUUID(appID) {
		RecordAudit(consoleUser(c), "connect.app", appID, "", "失败: 应用 ID 不是 UUID")
		jiyingErr(c, "应用 ID 必须是 UUID（8-4-4-4-12），请从 MagicChat 应用详情复制")
		return
	}
	if secret == "****" || secret == "" {
		stored, ok := findAppConn(appID)
		if !ok || strings.TrimSpace(stored.AppSecret) == "" {
			RecordAudit(consoleUser(c), "connect.app", appID, "", "失败: 已保存密钥不存在")
			jiyingErr(c, "应用尚未保存密钥，请填写完整密钥")
			return
		}
		if !maskedSentinel(submittedWS) && !endpointsEqual(submittedWS, stored.WSURL) {
			RecordAudit(consoleUser(c), "connect.app", appID, "", "失败: 密钥占位时更换地址")
			jiyingErr(c, "使用已保存密钥时不能更换应用地址")
			return
		}
		secret = stored.AppSecret
		wsURL = stored.WSURL
	}
	if err := validateOutboundURL(wsURL, true); err != nil {
		RecordAudit(consoleUser(c), "connect.app", appID, "", "失败: "+err.Error())
		jiyingErr(c, "应用地址不可用: "+err.Error())
		return
	}
	if err := SyncAppConn(AppConn{WSURL: wsURL, AppID: appID, AppSecret: secret}); err != nil {
		RecordAudit(consoleUser(c), "connect.app", appID, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	connected := "即应未连接"
	for i := 0; i < 30; i++ {
		if JiyingState() == "即应已连接" {
			connected = "即应已连接"
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	RecordAudit(consoleUser(c), "connect.app", appID, connected, "成功")
	jiyingJSON(c, gin.H{"connected": connected})
}

func connectTestApp(c *gin.Context) {
	appID := strings.TrimSpace(c.PostForm("app_id"))
	submittedWS := strings.TrimSpace(c.PostForm("ws_url"))
	cfg := AppConn{AppID: appID, AppSecret: c.PostForm("app_secret")}
	cfg.WSURL = resolveAppWSURL(submittedWS, appID)
	if cfg.AppSecret == "****" || cfg.AppSecret == "" {
		stored, ok := findAppConn(appID)
		if !ok || strings.TrimSpace(stored.AppSecret) == "" {
			jiyingErr(c, "应用尚未保存密钥，请填写完整密钥")
			return
		}
		if !maskedSentinel(submittedWS) && !endpointsEqual(submittedWS, stored.WSURL) {
			jiyingErr(c, "使用已保存密钥时不能更换应用地址")
			return
		}
		cfg.AppSecret = stored.AppSecret
		cfg.WSURL = stored.WSURL
	}
	if err := validateOutboundURL(cfg.WSURL, true); err != nil {
		jiyingErr(c, "应用地址不可用: "+err.Error())
		return
	}
	if err := testAppConnection(c.Request.Context(), cfg); err != nil {
		jiyingErr(c, "应用连接测试失败: "+err.Error())
		return
	}
	jiyingJSON(c, gin.H{"tested": true, "status": "connected"})
}

func connectAccount(c *gin.Context) {
	if !accountChannelEnabled() {
		jiyingErr(c, errAccountChannelDisabled.Error())
		return
	}
	email := strings.TrimSpace(c.PostForm("email"))
	secret := c.PostForm("password")
	submittedBase := c.PostForm("base_url")
	base := resolveAccountBaseURL(submittedBase, email)
	if base == "" || email == "" || secret == "" {
		RecordAudit(consoleUser(c), "connect.account", email, "", "失败: 缺少参数")
		jiyingErr(c, "缺少服务地址 / 邮箱 / 密码")
		return
	}
	if secret == "****" {
		stored, ok := FindAccountConn(email)
		if !ok || strings.TrimSpace(stored.Secret) == "" || stored.CodeLogin {
			RecordAudit(consoleUser(c), "connect.account", email, "", "失败: 已保存密码不存在")
			jiyingErr(c, "账号尚未保存密码，请填写完整密码")
			return
		}
		if !maskedSentinel(submittedBase) && !endpointsEqual(submittedBase, stored.BaseURL) {
			RecordAudit(consoleUser(c), "connect.account", email, "", "失败: 密码占位时更换地址")
			jiyingErr(c, "使用已保存密码时不能更换服务地址")
			return
		}
		base = stored.BaseURL
		secret = stored.Secret
	}
	if err := validateOutboundURL(base, false); err != nil {
		RecordAudit(consoleUser(c), "connect.account", email, "", "失败: "+err.Error())
		jiyingErr(c, "服务地址不可用: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	cfg := UserLogin{BaseURL: base, Email: email, Password: secret}
	token, err := loginAccountToken(ctx, cfg, false)
	if err != nil {
		RecordAudit(consoleUser(c), "connect.account", email, "", "失败: 登录失败")
		jiyingErr(c, "登录失败: "+err.Error())
		return
	}
	if err := upsertAccountConnConfig(AccountConn{BaseURL: base, Email: email, Secret: secret, CodeLogin: false}); err != nil {
		clearSessionSnapshot(email)
		RecordAudit(consoleUser(c), "connect.account", email, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	setActiveAccountEmail(email)
	setSessionSnapshot(accountSessionFor(cfg, token))
	saveUserToken(email, token)
	RecordAudit(consoleUser(c), "connect.account", email, "", "成功")
	jiyingJSON(c, gin.H{"logged_in": true, "status": UserSessionStatus()})
}

func connectTestAccount(c *gin.Context) {
	email := strings.TrimSpace(c.PostForm("email"))
	submittedBase := strings.TrimRight(strings.TrimSpace(c.PostForm("base_url")), "/")
	submittedPassword := c.PostForm("password")
	explicitPassword := submittedPassword != "" && submittedPassword != "****"
	cfg := UserLogin{}
	stored, hasStored := FindAccountConn(email)
	sameTarget := false
	if hasStored {
		sameTarget = maskedSentinel(submittedBase) || endpointsEqual(submittedBase, stored.BaseURL)
		if sameTarget {
			cfg = accountUserLogin(stored)
			if !maskedSentinel(submittedBase) {
				cfg.BaseURL = submittedBase
			}
		} else {
			cfg = UserLogin{BaseURL: submittedBase, Email: stored.Email, CodeLogin: stored.CodeLogin}
		}
	} else {
		cfg = UserLogin{BaseURL: submittedBase, Email: email}
	}
	reuseStored := hasStored && sameTarget
	if explicitPassword && !cfg.CodeLogin {
		cfg.Password = submittedPassword
	}
	token := ""
	if reuseStored {
		if saved, _, ok := loadUserToken(stored.Email); ok {
			token = saved
		} else if snapshot := sessionSnapshot(); snapshot.Token != "" && accountEmailEqual(snapshot.Email, stored.Email) {
			token = snapshot.Token
		}
	}
	// 验证码账号在任何地址测试前都必须重新获取验证码；显式密码只适用于密码账号。
	if token == "" && cfg.CodeLogin {
		jiyingErr(c, errAccountNeedsCode.Error())
		return
	}
	if token == "" {
		if strings.TrimSpace(cfg.Password) == "" || cfg.Password == "****" {
			if hasStored && !sameTarget {
				jiyingErr(c, "测试其他地址时请填写密码")
			} else {
				jiyingErr(c, "账号尚未保存密码，请填写完整密码")
			}
			return
		}
	}
	if err := validateOutboundURL(cfg.BaseURL, false); err != nil {
		jiyingErr(c, "服务地址不可用: "+err.Error())
		return
	}
	check := accountReadiness(cfg)
	if check.Status != "configured" {
		jiyingErr(c, "账号配置无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	if token == "" {
		loginCtx, loginCancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer loginCancel()
		value, err := loginAccountToken(loginCtx, cfg, false)
		if err != nil {
			jiyingErr(c, "账号连接测试失败: "+err.Error())
			return
		}
		token = value
	}
	testSnapshot := accountSessionFor(cfg, token)
	testSnapshot.invalidateOn401 = false
	if _, err := userCallSnapshot(ctx, testSnapshot, http.MethodGet, "/api/client/me", nil); err != nil {
		jiyingErr(c, "账号连接测试失败: "+err.Error())
		return
	}
	jiyingJSON(c, gin.H{"tested": true, "status": "connected", "account": cfg.Email})
}

func connectAccountLogout(c *gin.Context) {
	email := firstNonEmpty(UserSessionEmail(), CurrentAccountConn().Email)
	RecordAudit(consoleUser(c), "connect.account.logout", email, "", "成功")
	logoutCurrentAccount(email)
	jiyingJSON(c, "ok")
}

func connectAccountHealth(c *gin.Context) {
	jiyingJSON(c, accountHealthSnapshot())
}

func connectAccountHealthCheck(c *gin.Context) {
	if !accountChannelEnabled() {
		jiyingErr(c, errAccountChannelDisabled.Error())
		return
	}
	health := checkAccountHealth(c.Request.Context())
	RecordAudit(consoleUser(c), "account.health", health.Email, health.Status, health.Message)
	jiyingJSON(c, health)
}

func connectRequestCode(c *gin.Context) {
	if !accountChannelEnabled() {
		jiyingErr(c, errAccountChannelDisabled.Error())
		return
	}
	email := strings.TrimSpace(c.PostForm("email"))
	base := resolveAccountBaseURL(c.PostForm("base_url"), email)
	if base == "" || email == "" {
		jiyingErr(c, "缺少服务地址 / 邮箱")
		return
	}
	if err := validateOutboundURL(base, false); err != nil {
		jiyingErr(c, "服务地址不可用: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	expires, retry, err := RequestLoginCode(ctx, base, email)
	if err != nil {
		GetMyLog().Warn("验证码请求失败 %s: %v", base, err)
		jiyingErr(c, "验证码发送失败: "+err.Error())
		return
	}
	jiyingJSON(c, gin.H{"expires_in_seconds": expires, "retry_after_seconds": retry})
}

func connectLoginCode(c *gin.Context) {
	if !accountChannelEnabled() {
		jiyingErr(c, errAccountChannelDisabled.Error())
		return
	}
	email := strings.TrimSpace(c.PostForm("email"))
	code := strings.TrimSpace(c.PostForm("code"))
	base := resolveAccountBaseURL(c.PostForm("base_url"), email)
	if base == "" || email == "" || code == "" {
		jiyingErr(c, "缺少服务地址 / 邮箱 / 验证码")
		return
	}
	if err := validateOutboundURL(base, false); err != nil {
		jiyingErr(c, "服务地址不可用: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	cfg := UserLogin{BaseURL: base, Email: email, Password: code, CodeLogin: true}
	token, err := loginAccountToken(ctx, cfg, true)
	if err != nil {
		RecordAudit(consoleUser(c), "connect.account.code", email, "", "失败: 登录失败")
		jiyingErr(c, "登录失败: "+err.Error())
		return
	}
	if err := upsertAccountConnConfig(AccountConn{BaseURL: base, Email: email, Secret: "", CodeLogin: true}); err != nil {
		clearSessionSnapshot(email)
		RecordAudit(consoleUser(c), "connect.account.code", email, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	cfg.Password = ""
	setActiveAccountEmail(email)
	setSessionSnapshot(accountSessionFor(cfg, token))
	saveUserToken(email, token)
	RecordAudit(consoleUser(c), "connect.account.code", email, "", "成功")
	jiyingJSON(c, gin.H{"logged_in": true, "status": UserSessionStatus()})
}
