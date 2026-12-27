// apppool.go: 应用连接池、会话归属映射、持久化与连接运行时锚点。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// apppoolKey 是应用连接池在本地桶中的持久化键。
const apppoolKey = "relay_apps"

// convAppsKey 持久化会话到应用的归属映射，重启后仍能把出站消息送回原通道。
const convAppsKey = "relay_conv_apps"

// convAccountsKey 持久化账号可见会话；这类会话没有创建应用，可回退默认应用。
const convAccountsKey = "relay_conv_accounts"

// convAppsLimit 限制归属映射规模，超出后按最近使用顺序淘汰最旧记录。
const convAppsLimit = 2000

const (
	conversationChannelApp     = "app"
	conversationChannelAccount = "account"
	conversationChannelUnknown = "unknown"
)

var (
	errConversationUnknown         = fmt.Errorf("无法确定会话归属，默认拒绝发送")
	errConversationAccountOnlyUser = fmt.Errorf("账号会话只能由账号身份发送")
	errConversationAppOnlyApp      = fmt.Errorf("应用归属会话只能由应用身份发送")
)

// ConversationRoute 是会话归属与发送通道的唯一权威解析结果。
type ConversationRoute struct {
	ConversationID string
	Channel        string
	AppID          string
	AppName        string
	AppOnline      bool
	AppKnown       bool
	Account        bool
}

type appRuntime struct {
	cfg    AppConn
	client *JiyingClient
	cancel context.CancelFunc
	// profile 是应用资料缓存，由后台循环在连接可用后刷新；读取时需持有 appConnPool.mu。
	profile   JiyingApp
	profileAt time.Time
}

// appPool 管理多个应用通道连接，按 app_id 隔离租户。
type appPool struct {
	mu        sync.Mutex
	items     map[string]*appRuntime
	defaultID string
	// convApp 记录会话归属的应用，用于把出站消息路由回正确通道。
	convApp map[string]string
	// convOrder 按最近使用顺序保存会话 ID，用于有界淘汰。
	convOrder []string
	// convBucket 标记当前归属映射来自哪个存储桶，测试或热切换时自动重载。
	convBucket string
	convLoaded bool
	// accountConv 记录账号可见但没有创建应用的会话，仅用于区分「账号会话」与未知归属。
	accountConv   map[string]bool
	accountOrder  []string
	accountScope  string
	accountBucket string
	accountLoaded bool
	// runWG 跟踪连接与资料刷新 goroutine，测试替换 BucketApp 前必须等它们退出。
	runWG sync.WaitGroup
}

var appConnPool = &appPool{items: map[string]*appRuntime{}, convApp: map[string]string{}, accountConv: map[string]bool{}}

// ensureConvAppsLocked 在持有 appConnPool.mu 时按需加载归属映射；存储桶变化会清空旧缓存。
func (p *appPool) ensureConvAppsLocked() {
	key := ""
	if BucketApp != nil {
		key = BucketApp.String()
	}
	if p.convLoaded && p.convBucket == key {
		return
	}
	p.convLoaded = true
	p.convBucket = key
	p.convApp = map[string]string{}
	p.convOrder = nil
	if BucketApp == nil {
		return
	}
	raw := BucketApp.GetString(convAppsKey)
	if raw == "" {
		return
	}
	var stored struct {
		Items map[string]string `json:"items"`
		Order []string          `json:"order"`
	}
	if json.Unmarshal([]byte(raw), &stored) != nil {
		return
	}
	seen := make(map[string]bool, len(stored.Order))
	for _, id := range stored.Order {
		id = strings.TrimSpace(id)
		appID := strings.TrimSpace(stored.Items[id])
		if id == "" || appID == "" || seen[id] {
			continue
		}
		seen[id] = true
		p.convApp[id] = appID
		p.convOrder = append(p.convOrder, id)
	}
	for id, appID := range stored.Items {
		if id == "" || appID == "" || seen[id] || len(p.convApp) >= convAppsLimit {
			continue
		}
		p.convApp[id] = appID
		p.convOrder = append(p.convOrder, id)
	}
}

// persistConvAppsLocked 把当前归属映射写回存储；调用方必须持有 appConnPool.mu。
func (p *appPool) persistConvAppsLocked() {
	if BucketApp == nil {
		return
	}
	raw, err := json.Marshal(struct {
		Items map[string]string `json:"items"`
		Order []string          `json:"order"`
	}{Items: p.convApp, Order: p.convOrder})
	if err != nil {
		return
	}
	BucketApp.Set(convAppsKey, string(raw))
}

// accountConversationScope 是账号会话标记的归属范围。
// 标记必须随活动账号切换而失效，避免旧账号可见的会话在新账号下回退默认应用。
func accountConversationScope() string {
	if !userLoggedIn() {
		return ""
	}
	return strings.TrimSpace(UserSessionEmail())
}

// ensureAccountConvsLocked 按需加载账号会话标记；存储桶或活动账号变化时清空旧缓存。
// 旧版无账号范围的标记直接丢弃，宁可暂时失败关闭，也不跨账号沿用。
func (p *appPool) ensureAccountConvsLocked(scope string) {
	key := ""
	if BucketApp != nil {
		key = BucketApp.String()
	}
	if p.accountLoaded && p.accountBucket == key && p.accountScope == scope {
		return
	}
	p.accountLoaded = true
	p.accountBucket = key
	p.accountScope = scope
	p.accountConv = map[string]bool{}
	p.accountOrder = nil
	if BucketApp == nil {
		return
	}
	raw := BucketApp.GetString(convAccountsKey)
	if raw == "" {
		return
	}
	var stored struct {
		Scope string   `json:"scope"`
		Order []string `json:"order"`
	}
	if json.Unmarshal([]byte(raw), &stored) != nil || strings.TrimSpace(stored.Scope) != scope {
		return
	}
	for _, id := range stored.Order {
		id = strings.TrimSpace(id)
		if id == "" || p.accountConv[id] {
			continue
		}
		p.accountConv[id] = true
		p.accountOrder = append(p.accountOrder, id)
	}
	p.removeAccountOverlapLocked()
	for len(p.accountOrder) > convAppsLimit {
		oldest := p.accountOrder[0]
		p.accountOrder = p.accountOrder[1:]
		delete(p.accountConv, oldest)
	}
}

// removeAccountOverlapLocked 清理旧版本遗留的应用/账号双标记录。
// 应用归属永远优先于账号标记；调用方必须持有 appConnPool.mu。
func (p *appPool) removeAccountOverlapLocked() int {
	p.ensureConvAppsLocked()
	removed := 0
	for id := range p.accountConv {
		if _, owned := p.convApp[id]; owned {
			delete(p.accountConv, id)
			removed++
		}
	}
	if removed == 0 {
		return 0
	}
	kept := p.accountOrder[:0]
	for _, id := range p.accountOrder {
		if p.accountConv[id] {
			kept = append(kept, id)
		}
	}
	p.accountOrder = kept
	p.persistAccountConvsLocked()
	return removed
}

// persistAccountConvsLocked 把账号会话标记写回存储；调用方必须持有 appConnPool.mu。
func (p *appPool) persistAccountConvsLocked() {
	if BucketApp == nil {
		return
	}
	raw, err := json.Marshal(struct {
		Scope string   `json:"scope"`
		Order []string `json:"order"`
	}{Scope: p.accountScope, Order: p.accountOrder})
	if err != nil {
		return
	}
	BucketApp.Set(convAccountsKey, string(raw))
}

// forgetConvAppsLocked 清理已移除应用的归属记录；调用方必须持有 appConnPool.mu。
func (p *appPool) forgetConvAppsLocked(alive map[string]bool) bool {
	changed := false
	for convID, appID := range p.convApp {
		if alive[appID] {
			continue
		}
		delete(p.convApp, convID)
		changed = true
	}
	if !changed {
		return false
	}
	kept := p.convOrder[:0]
	for _, convID := range p.convOrder {
		if _, ok := p.convApp[convID]; ok {
			kept = append(kept, convID)
		}
	}
	p.convOrder = kept
	p.persistConvAppsLocked()
	return true
}

// removeConvAppsForApp 在锁内移除某个应用的全部会话归属并返回受影响的会话 ID。
// 调用方无需再遍历 convApp，避免与 rememberConvApp 并发读写 map。
func (p *appPool) removeConvAppsForApp(appID string) []string {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureConvAppsLocked()
	removed := make([]string, 0)
	for convID, owner := range p.convApp {
		if owner == appID {
			removed = append(removed, convID)
			delete(p.convApp, convID)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	kept := p.convOrder[:0]
	for _, convID := range p.convOrder {
		if _, ok := p.convApp[convID]; ok {
			kept = append(kept, convID)
		}
	}
	p.convOrder = kept
	p.persistConvAppsLocked()
	return removed
}

// poolMu 串行化连接池配置的「读-改-写」：loadAppConns / loadAccountConns 都基于
// 整份列表覆写，若两个请求并发修改会发生丢失更新。所有会写配置的入口都要持有它。
var poolMu sync.Mutex

// currentJiying 在连接池锁内读取默认客户端指针，避免与 applyAppConns 的写并发。
func currentJiying() *JiyingClient {
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	return activeJiying
}

// loadAppConns 读取连接池配置；池为空时回退到旧的单应用配置。
func loadAppConns() []AppConn {
	if BucketApp == nil {
		return nil
	}
	raw := BucketApp.GetString(apppoolKey)
	bucket := bucketName()
	var list []AppConn
	if cached, ok := appConnsCache.lookup(bucket, raw); ok {
		list = cloneAppConns(cached)
	} else {
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &list)
		}
		for i := range list {
			list[i].AppSecret = openSecret(list[i].AppSecret)
		}
		appConnsCache.store(bucket, raw, cloneAppConns(list))
	}
	if len(list) == 0 {
		legacy := loadRelayConn().App
		if legacy.WSURL != "" && legacy.AppID != "" && legacy.AppSecret != "" {
			list = []AppConn{legacy}
		}
	}
	return list
}

func saveAppConns(list []AppConn) error {
	if BucketApp == nil {
		return nil
	}
	sealed := make([]AppConn, 0, len(list))
	for _, c := range list {
		value, err := sealSecret(c.AppSecret)
		if err != nil {
			GetMyLog().Error("应用密钥加密失败，已取消保存: %v", err)
			return err
		}
		c.AppSecret = value
		sealed = append(sealed, c)
	}
	raw, err := json.Marshal(sealed)
	if err != nil {
		return err
	}
	BucketApp.Set(apppoolKey, string(raw))
	return nil
}

// applyAppConns 用给定配置同步运行中的连接池：保留未变的连接，重启有变化的，停止已删除的。
func applyAppConns(list []AppConn) error {
	if err := saveAppConns(list); err != nil {
		return err
	}
	applyAppConnsRuntime(list)
	return nil
}

// applyAppConnsRuntime 把已持久化的应用配置同步到运行态，调用方需先完成落库。
func applyAppConnsRuntime(list []AppConn) {
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	want := map[string]AppConn{}
	order := make([]string, 0, len(list))
	for _, c := range list {
		if c.AppID == "" || c.WSURL == "" || c.AppSecret == "" {
			continue
		}
		// 多实例按应用分片：未分配到本实例的应用不建立连接，
		// 避免同一 appID 在多个副本各自消费事件、各自执行业务。
		if !appShardAllowed(c.AppID) {
			continue
		}
		want[c.AppID] = c
		order = append(order, c.AppID)
	}
	// 停止已删除或配置变更的连接。
	for id, rt := range appConnPool.items {
		next, ok := want[id]
		if ok && rt.cfg == next {
			continue
		}
		if rt.cancel != nil {
			rt.cancel()
		}
		delete(appConnPool.items, id)
	}
	// 启动新增或变更的连接。
	for id, cfg := range want {
		if _, ok := appConnPool.items[id]; ok {
			continue
		}
		client := NewJiyingClient(JiyingConfig{WSURL: cfg.WSURL, AppID: cfg.AppID, Secret: cfg.AppSecret}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		appConnPool.items[id] = &appRuntime{cfg: cfg, client: client, cancel: cancel}
		appConnPool.runWG.Add(2)
		go func(c *JiyingClient, cancel context.CancelFunc) {
			defer appConnPool.runWG.Done()
			if err := c.Run(ctx); err != nil && ctx.Err() == nil {
				GetMyLog().Warn("即应应用通道退出: %v", err)
			}
			cancel()
		}(client, cancel)
		go func(c *JiyingClient, appID string) {
			defer appConnPool.runWG.Done()
			refreshAppProfile(ctx, c, appID)
		}(client, id)
	}
	if len(order) > 0 {
		appConnPool.defaultID = order[0]
	} else {
		appConnPool.defaultID = ""
	}
	alive := make(map[string]bool, len(want))
	for id := range want {
		alive[id] = true
	}
	appConnPool.ensureConvAppsLocked()
	appConnPool.forgetConvAppsLocked(alive)
	appConnPool.syncDefaultLocked()
}

// syncDefaultLocked 把默认应用镜像到 activeJiying，供既有单连接代码路径使用。
func (p *appPool) syncDefaultLocked() {
	if rt, ok := p.items[p.defaultID]; ok {
		activeJiying = rt.client
		return
	}
	activeJiying = nil
}

func stopAppPool() {
	appConnPool.mu.Lock()
	for id, rt := range appConnPool.items {
		if rt.cancel != nil {
			rt.cancel()
		}
		delete(appConnPool.items, id)
	}
	activeJiying = nil
	appConnPool.mu.Unlock()
	// 先放锁再等退出，避免 Run/refreshAppProfile 在收尾时抢同一把锁。
	appConnPool.runWG.Wait()
}

// rememberConvApp 记录某会话所属应用，用于出站消息路由。
