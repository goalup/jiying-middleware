// connections_api.go: 连接池控制台 API：连接快照、账号选择与资料管理。
package core

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// AccountProfile 是个人账号对外展示的必要信息，不含任何凭据。
type AccountProfile struct {
	ID        string `json:"id,omitempty"`
	Email     string `json:"email"`
	Nickname  string `json:"nickname,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

// registerConnectionsAPI 注册连接池与账号状态接口。
func registerConnectionsAPI() {
	g := Server.Group("/jiying/api", requireLogin)
	g.GET("/connections", connectionsSnapshot)
	g.POST("/connections/app", requireRole(RoleOps), requireConsoleSession, connectionsAppUpsert)
	g.POST("/connections/app/delete", requireRole(RoleOps), requireConsoleSession, connectionsAppDelete)
	g.POST("/connections/app/default", requireRole(RoleOps), requireConsoleSession, connectionsAppDefault)
	g.POST("/connections/account/select", requireRole(RoleOps), requireConsoleSession, connectionsAccountSelect)
	g.POST("/connections/account/delete", requireRole(RoleOps), requireConsoleSession, connectionsAccountDelete)
	g.POST("/connections/account/profile", connectionsAccountProfile)
	g.GET("/apps/profile", connectionsAppProfile)
	g.GET("/connections/app/matrix", requireRole(RoleOps), connectionsAppMatrix)
}

func connectionsSnapshot(c *gin.Context) {
	apps := AppPoolSnapshot()
	acct := CurrentAccountConfig()
	acctConn := CurrentAccountConn()
	profile := cachedAccountProfile(c.Request.Context())
	jiyingJSON(c, gin.H{
		"apps":     apps,
		"accounts": AccountPoolSnapshot(),
		"account": gin.H{
			"configured": acctConn.configured(),
			"code_login": acctConn.CodeLogin,
			"id":         profile.ID,
			"email":      firstNonEmpty(profile.Email, acct.Email),
			"nickname":   profile.Nickname,
			"avatar_url": profile.AvatarURL,
			"logged_in":  userLoggedIn(),
			"status":     UserSessionStatus(),
		},
	})
}

func connectionsAccountSelect(c *gin.Context) {
	account, err := SelectAccountConn(c.PostForm("email"))
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	if token, _, ok := loadUserToken(account.Email); ok {
		setActiveAccountEmail(account.Email)
		setSessionSnapshot(accountSessionFor(accountUserLogin(account), token))
		setAccountHealth("unknown", "", "", "账号已切换，待检查")
	} else if !accountChannelEnabled() {
		// 停用账号通道时允许切换展示账号，但不能在这里发起登录。
		jiyingErr(c, errAccountChannelDisabled.Error())
		return
	} else if account.CodeLogin {
		jiyingErr(c, errAccountNeedsCode.Error())
		return
	} else {
		cfg := accountUserLogin(account)
		token, err := loginAccountToken(ctx, cfg, false)
		if err != nil {
			jiyingErr(c, "账号切换登录失败: "+err.Error())
			return
		}
		setActiveAccountEmail(account.Email)
		setSessionSnapshot(accountSessionFor(cfg, token))
		saveUserToken(account.Email, token)
	}
	RecordAudit(consoleUser(c), "account.select", account.Email, "", "成功")
	jiyingJSON(c, gin.H{"email": account.Email})
}

func connectionsAccountDelete(c *gin.Context) {
	email := strings.TrimSpace(c.PostForm("email"))
	if err := RemoveAccountConnAndSession(email); err != nil {
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "account.delete", email, "", "成功")
	jiyingJSON(c, "ok")
}

func accountUserLogin(account AccountConn) UserLogin {
	return UserLogin{
		BaseURL:   account.BaseURL,
		Email:     account.Email,
		Password:  account.Secret,
		CodeLogin: account.CodeLogin,
	}
}

// connectionsAccountProfile 拉取个人账号资料以刷新头像与昵称。
func connectionsAccountProfile(c *gin.Context) {
	if !userLoggedIn() {
		jiyingErr(c, "账号通道未登录")
		return
	}
	profile := accountProfile(c.Request.Context())
	if profile.Email == "" {
		jiyingErr(c, "账号资料获取失败")
		return
	}
	storeAccountProfile(profile)
	jiyingJSON(c, profile)
}

// connectionsAppProfile 主动拉取应用资料（名称、头像与描述），并刷新缓存。
func connectionsAppProfile(c *gin.Context) {
	appID := strings.TrimSpace(c.Query("app_id"))
	client := clientForApp(appID)
	if client == nil {
		jiyingErr(c, "应用通道未接入")
		return
	}
	if !client.Connected() {
		jiyingErr(c, "应用通道未连接")
		return
	}
	if appID == "" {
		appID = CurrentAppConfig().AppID
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	app, err := client.AppsGet(ctx, appID)
	if err != nil {
		jiyingErr(c, "应用资料获取失败: "+err.Error())
		return
	}
	if app.ID != "" {
		appConnPool.mu.Lock()
		if rt, ok := appConnPool.items[appID]; ok {
			rt.profile = app
			rt.profileAt = time.Now()
		}
		appConnPool.mu.Unlock()
	}
	jiyingJSON(c, app)
}

func connectionsAppUpsert(c *gin.Context) {
	secret := c.PostForm("app_secret")
	appID := strings.TrimSpace(c.PostForm("app_id"))
	submittedWS := strings.TrimSpace(c.PostForm("ws_url"))
	if appID != "" && !isUUID(appID) {
		RecordAudit(consoleUser(c), "app.upsert", appID, "", "失败: 应用 ID 不是 UUID")
		jiyingErr(c, "应用 ID 必须是 UUID（8-4-4-4-12），请从 MagicChat 应用详情复制")
		return
	}
	wsURL := resolveAppWSURL(submittedWS, appID)
	if secret == "****" {
		stored, ok := findAppConn(appID)
		if !ok || strings.TrimSpace(stored.AppSecret) == "" {
			RecordAudit(consoleUser(c), "app.upsert", appID, "", "失败: 已保存密钥不存在")
			jiyingErr(c, "应用尚未保存密钥，请填写完整密钥")
			return
		}
		if !maskedSentinel(submittedWS) && !endpointsEqual(submittedWS, stored.WSURL) {
			RecordAudit(consoleUser(c), "app.upsert", appID, "", "失败: 密钥占位时更换地址")
			jiyingErr(c, "使用已保存密钥时不能更换应用地址")
			return
		}
		secret = stored.AppSecret
		wsURL = stored.WSURL
	}
	if err := validateOutboundURL(wsURL, true); err != nil {
		RecordAudit(consoleUser(c), "app.upsert", appID, "", "失败: "+err.Error())
		jiyingErr(c, "应用地址不可用: "+err.Error())
		return
	}
	cfg := AppConn{
		WSURL:     wsURL,
		AppID:     appID,
		AppSecret: secret,
	}
	if err := UpsertAppConn(cfg); err != nil {
		RecordAudit(consoleUser(c), "app.upsert", appID, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "app.upsert", appID, "", "成功")
	jiyingJSON(c, "ok")
}

// AppMatrixItem 汇总单个应用可见的功能、角色、会话与定时任务，供应用矩阵面板展示。
type AppMatrixItem struct {
	AppID         string            `json:"app_id"`
	Name          string            `json:"name,omitempty"`
	Online        bool              `json:"online"`
	IsDefault     bool              `json:"is_default"`
	Model         string            `json:"model,omitempty"`
	Conversations int               `json:"conversation_count"`
	Features      []string          `json:"features"`
	Schedules     int               `json:"schedules"`
	Roles         map[string]string `json:"roles,omitempty"`
	LastError     string            `json:"last_error,omitempty"`
	RetryAt       string            `json:"retry_at,omitempty"`
}

func connectionsAppMatrix(c *gin.Context) {
	apps := AppPoolSnapshot()
	cfg := LoadAgentConfig()
	cronByApp := map[string]int{}
	for _, cmd := range CronCmdsSnapshot() {
		if cmd != nil && cmd.Status && cmd.AppID != "" {
			cronByApp[cmd.AppID]++
		}
	}
	appRoles := map[string]map[string]string{}
	if requestHasRole(c, RoleMaster) {
		appRoles = ListAppRoles()
	}
	features := ListFeatureItems()
	out := make([]AppMatrixItem, 0, len(apps))
	for _, app := range apps {
		item := AppMatrixItem{
			AppID:         app.AppID,
			Name:          app.Name,
			Online:        app.Online,
			IsDefault:     app.IsDefault,
			Model:         cfg.ForApp(app.AppID).Model,
			Conversations: app.Conversations,
			Schedules:     cronByApp[app.AppID],
			LastError:     app.LastError,
			RetryAt:       app.RetryAt,
		}
		for _, f := range features {
			if f != nil && f.Enabled && featureAllowedForApp(f, app.AppID) && featureAllowedForAccount(f, app.AppID) {
				item.Features = append(item.Features, f.Name)
			}
		}
		sort.Strings(item.Features)
		if roles, ok := appRoles[app.AppID]; ok {
			item.Roles = roles
		}
		out = append(out, item)
	}
	jiyingJSON(c, gin.H{"apps": out, "generated_at": time.Now().Format(time.RFC3339)})
}

func connectionsAppDelete(c *gin.Context) {
	appID := strings.TrimSpace(c.PostForm("app_id"))
	if err := RemoveAppConn(appID); err != nil {
		RecordAudit(consoleUser(c), "app.delete", appID, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "app.delete", appID, "", "成功")
	jiyingJSON(c, "ok")
}

func connectionsAppDefault(c *gin.Context) {
	appID := strings.TrimSpace(c.PostForm("app_id"))
	if err := SetDefaultAppConn(appID); err != nil {
		RecordAudit(consoleUser(c), "app.default", appID, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "app.default", appID, "", "成功")
	jiyingJSON(c, gin.H{"default_app_id": appID})
}

// accountProfileCache 缓存最近一次账号资料，避免每次状态轮询都请求 /api/client/me。
var accountProfileCache = struct {
	sync.Mutex
	email   string
	profile AccountProfile
	at      time.Time
}{}

const accountProfileTTL = 5 * time.Minute

func storeAccountProfile(profile AccountProfile) {
	if profile.Email == "" {
		profile.Email = UserSessionEmail()
	}
	if profile.Email == "" {
		return
	}
	base := currentAccountBaseURL()
	if base == "" {
		if account, ok := FindAccountConn(profile.Email); ok {
			base = account.BaseURL
		}
	}
	profile.AvatarURL = resolveUpstreamAssetURL(base, profile.AvatarURL)
	SaveAccountProfile(profile)
	accountProfileCache.Lock()
	accountProfileCache.email = UserSessionEmail()
	accountProfileCache.profile = profile
	accountProfileCache.at = time.Now()
	accountProfileCache.Unlock()
}

// invalidateAccountProfileCache 在登录、切号或退出时清空资料缓存。
func invalidateAccountProfileCache() {
	accountProfileCache.Lock()
	accountProfileCache.email = ""
	accountProfileCache.profile = AccountProfile{}
	accountProfileCache.at = time.Time{}
	accountProfileCache.Unlock()
}

// cachedAccountProfile 优先返回 5 分钟内的缓存，未命中时请求上游并回填。
func cachedAccountProfile(ctx context.Context) AccountProfile {
	if !userLoggedIn() {
		return AccountProfile{}
	}
	email := UserSessionEmail()
	accountProfileCache.Lock()
	if accountProfileCache.email == email && time.Since(accountProfileCache.at) < accountProfileTTL {
		profile := accountProfileCache.profile
		accountProfileCache.Unlock()
		return profile
	}
	accountProfileCache.Unlock()
	profile := accountProfile(ctx)
	if profile.Email != "" {
		storeAccountProfile(profile)
		return profile
	}
	// 上游资料接口暂时失败时回落到本地缓存，避免顶栏与连接池头像闪回默认字母。
	saved := SavedAccountProfile(email)
	if saved.Email == "" {
		saved.Email = email
	}
	if account, ok := FindAccountConn(email); ok {
		saved.AvatarURL = resolveUpstreamAssetURL(account.BaseURL, saved.AvatarURL)
	}
	return saved
}

// accountProfile 尽力读取个人账号资料，失败时返回零值而非报错。
func accountProfile(ctx context.Context) AccountProfile {
	if !userLoggedIn() {
		return AccountProfile{}
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, err := UserCall(ctx, http.MethodGet, "/api/client/me", nil)
	if err != nil {
		return AccountProfile{}
	}
	return parseAccountProfileForBase(raw, currentAccountBaseURL())
}

// parseAccountProfile 解析 /api/client/me 响应；用户对象位于 data.user 一层。
func parseAccountProfile(raw []byte) AccountProfile {
	return parseAccountProfileForBase(raw, "")
}

// parseAccountProfileForBase 解析账号资料，并把上游相对头像解析为账号源下的绝对地址。
func parseAccountProfileForBase(raw []byte, base string) AccountProfile {
	var parsed struct {
		Data struct {
			User struct {
				ID        string `json:"id"`
				Email     string `json:"email"`
				Name      string `json:"name"`
				Nickname  string `json:"nickname"`
				Avatar    string `json:"avatar"`
				AvatarURL string `json:"avatar_url"`
			} `json:"user"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return AccountProfile{}
	}
	user := parsed.Data.User
	return AccountProfile{
		ID:        user.ID,
		Email:     user.Email,
		Nickname:  firstNonEmpty(user.Nickname, user.Name),
		AvatarURL: resolveUpstreamAssetURL(base, firstNonEmpty(user.Avatar, user.AvatarURL)),
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
