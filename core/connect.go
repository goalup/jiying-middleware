// connect.go: 应用与账号基础连接配置、有效配置解析和通道初始化。
package core

import (
	"encoding/json"
	"sync"
)

type AppConn struct {
	WSURL     string `json:"ws_url"`
	AppID     string `json:"app_id"`
	AppSecret string `json:"app_secret"`
}

type AccountConn struct {
	BaseURL   string `json:"base_url"`
	Email     string `json:"email"`
	Secret    string `json:"secret"`
	CodeLogin bool   `json:"code_login"`
}

func (a AccountConn) configured() bool {
	return a.BaseURL != "" && a.Email != "" && (a.Secret != "" || a.CodeLogin)
}

type RelayConn struct {
	App     AppConn     `json:"app"`
	Account AccountConn `json:"account"`
}

func loadRelayConn() RelayConn {
	var cfg RelayConn
	if BucketApp == nil {
		return cfg
	}
	raw := BucketApp.GetString("relay_conn")
	bucket := bucketName()
	if cached, ok := relayConnCache.lookup(bucket, raw); ok {
		return cached
	}
	_ = json.Unmarshal([]byte(raw), &cfg)
	cfg.App.AppSecret = openSecret(cfg.App.AppSecret)
	cfg.Account.Secret = openSecret(cfg.Account.Secret)
	relayConnCache.store(bucket, raw, cfg)
	return cfg
}

func saveRelayConn(cfg RelayConn) error {
	if BucketApp == nil {
		return nil
	}
	// 调用方传入的始终是明文（load 时已解密），落库前统一加密。
	appSecret, err := sealSecret(cfg.App.AppSecret)
	if err != nil {
		GetMyLog().Error("应用密钥加密失败，已取消保存: %v", err)
		return err
	}
	accountSecret, err := sealSecret(cfg.Account.Secret)
	if err != nil {
		GetMyLog().Error("账号密钥加密失败，已取消保存: %v", err)
		return err
	}
	cfg.App.AppSecret = appSecret
	cfg.Account.Secret = accountSecret
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	BucketApp.Set("relay_conn", string(raw))
	return nil
}

func (c RelayConn) effectiveApp() JiyingConfig {
	if c.App.WSURL != "" && c.App.AppID != "" && c.App.AppSecret != "" {
		return JiyingConfig{WSURL: c.App.WSURL, AppID: c.App.AppID, Secret: c.App.AppSecret}
	}
	return JiyingConfigFromEnv()
}

func (c RelayConn) effectiveAccount() UserLogin {
	if c.Account.configured() {
		return accountUserLogin(c.Account)
	}
	return UserLoginFromEnv()
}

func CurrentAppConfig() JiyingConfig {
	if a := DefaultAppConn(); a.AppID != "" {
		return JiyingConfig{WSURL: a.WSURL, AppID: a.AppID, Secret: a.AppSecret}
	}
	return loadRelayConn().effectiveApp()
}
func CurrentAccountConfig() UserLogin {
	account := CurrentAccountConn()
	if account.configured() {
		return accountUserLogin(account)
	}
	return UserLoginFromEnv()
}

func initAppChannelFromConfig() {
	if err := applyAppConns(loadAppConns()); err != nil {
		GetMyLog().Error("应用连接配置恢复失败: %v", err)
	}
	if accountChannelEnabled() {
		initUserSessionHealth()
		initUserChannel()
	} else {
		// 停用账号通道时只恢复落盘登录态供控制台展示，不自动登录、不启动健康检查。
		loadSavedSessions()
		restoreUserSessionFromStore()
		GetMyLog().Info("个人账号通道已按实例配置停用")
	}
	StartAccountAIPoller()
}

var connMu sync.Mutex

func SyncAppConn(cfg AppConn) error {
	connMu.Lock()
	defer connMu.Unlock()
	poolMu.Lock()
	defer poolMu.Unlock()
	// 兼容旧的单应用接入：写入连接池并作为首个应用。
	list := loadAppConns()
	for i := range list {
		if list[i].AppID == cfg.AppID {
			list[i] = cfg
			return applyAppConns(list)
		}
	}
	list = append([]AppConn{cfg}, list...)
	return applyAppConns(list)
}

func SyncAccountConn(cfg AccountConn) error {
	connMu.Lock()
	defer connMu.Unlock()
	return UpsertAccountConn(cfg)
}
