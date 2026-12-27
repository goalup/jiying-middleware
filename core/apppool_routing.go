// apppool_routing.go: 会话到应用/账号的路由解析与客户端匹配。
package core

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// 只有归属变化时才落盘，避免每条入站消息都重写整份映射。
func rememberConvApp(conversationID, appID string) {
	conversationID = strings.TrimSpace(conversationID)
	appID = strings.TrimSpace(appID)
	if conversationID == "" || appID == "" {
		return
	}
	scope := accountConversationScope()
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	appConnPool.ensureConvAppsLocked()
	appConnPool.ensureAccountConvsLocked(scope)
	accountChanged := false
	if appConnPool.accountConv[conversationID] {
		delete(appConnPool.accountConv, conversationID)
		accountChanged = true
	}
	if accountChanged {
		kept := appConnPool.accountOrder[:0]
		for _, id := range appConnPool.accountOrder {
			if id != conversationID && appConnPool.accountConv[id] {
				kept = append(kept, id)
			}
		}
		appConnPool.accountOrder = kept
		appConnPool.persistAccountConvsLocked()
	}
	if old, ok := appConnPool.convApp[conversationID]; ok && old == appID {
		return
	}
	appConnPool.convApp[conversationID] = appID
	kept := appConnPool.convOrder[:0]
	for _, id := range appConnPool.convOrder {
		if id != conversationID {
			kept = append(kept, id)
		}
	}
	appConnPool.convOrder = append(kept, conversationID)
	for len(appConnPool.convOrder) > convAppsLimit {
		oldest := appConnPool.convOrder[0]
		appConnPool.convOrder = appConnPool.convOrder[1:]
		delete(appConnPool.convApp, oldest)
	}
	appConnPool.persistConvAppsLocked()
}

// rememberAccountConvs 批量记录账号可见但没有创建应用的会话，只落盘一次。
// 这类会话允许回退默认应用执行工具，未知来源的跨应用会话仍然失败关闭。
func rememberAccountConvs(conversationIDs []string) {
	scope := accountConversationScope()
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	appConnPool.ensureConvAppsLocked()
	appConnPool.ensureAccountConvsLocked(scope)
	changed := false
	for _, conversationID := range conversationIDs {
		conversationID = strings.TrimSpace(conversationID)
		if conversationID == "" || appConnPool.accountConv[conversationID] {
			continue
		}
		if _, owned := appConnPool.convApp[conversationID]; owned {
			continue
		}
		appConnPool.accountConv[conversationID] = true
		appConnPool.accountOrder = append(appConnPool.accountOrder, conversationID)
		changed = true
	}
	for len(appConnPool.accountOrder) > convAppsLimit {
		oldest := appConnPool.accountOrder[0]
		appConnPool.accountOrder = appConnPool.accountOrder[1:]
		delete(appConnPool.accountConv, oldest)
		changed = true
	}
	if changed {
		appConnPool.persistAccountConvsLocked()
	}
}

// rememberAccountConv 记录单个账号会话，供单条补登记路径使用。
func rememberAccountConv(conversationID string) {
	rememberAccountConvs([]string{conversationID})
}

// IsAccountConversation 报告会话是否来自账号可见列表且没有创建应用。
func IsAccountConversation(conversationID string) bool {
	return ResolveConversationRoute(conversationID).Channel == conversationChannelAccount
}

// ResolveConversationRoute 解析会话唯一归属：已知应用归属永远优先于账号标记，
// 其次才是账号会话；两者都不存在时为未知归属并失败关闭。
func ResolveConversationRoute(conversationID string) ConversationRoute {
	conversationID = strings.TrimSpace(conversationID)
	route := ConversationRoute{ConversationID: conversationID, Channel: conversationChannelUnknown}
	if conversationID == "" {
		return route
	}
	scope := accountConversationScope()
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	appConnPool.ensureConvAppsLocked()
	appConnPool.ensureAccountConvsLocked(scope)
	if appID, ok := appConnPool.convApp[conversationID]; ok && appID != "" {
		route.Channel = conversationChannelApp
		route.AppID = appID
		route.AppKnown = true
		if rt, exists := appConnPool.items[appID]; exists && rt != nil {
			route.AppName = rt.profile.Name
			route.AppOnline = rt.client != nil && rt.client.Connected()
		}
		return route
	}
	if appConnPool.accountConv[conversationID] {
		route.Channel = conversationChannelAccount
		route.Account = true
	}
	return route
}

// KnownConvApps 返回会话到所属应用的快照，供轮询等只读场景使用。
func KnownConvApps() map[string]string {
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	appConnPool.ensureConvAppsLocked()
	out := make(map[string]string, len(appConnPool.convApp))
	for k, v := range appConnPool.convApp {
		out[k] = v
	}
	return out
}

// ConvAppOwner 返回会话归属的应用资料。known 为 false 表示尚未记录归属。
func ConvAppOwner(conversationID string) (appID, name string, online, known bool) {
	route := ResolveConversationRoute(conversationID)
	if route.Channel != conversationChannelApp {
		return "", "", false, false
	}
	return route.AppID, route.AppName, route.AppOnline, route.AppKnown
}

// KnownConversationRoute 返回当前线程安全的会话路由快照。
func KnownConversationRoute(conversationID string) ConversationRoute {
	return ResolveConversationRoute(conversationID)
}

// appIDForConversation 返回会话所属应用；未记录归属时返回空字符串。
// 只有账号可见且没有创建应用的会话才回退默认应用；跨应用未知会话仍失败关闭。
func appIDForConversation(conversationID string) string {
	if conversationID == "" {
		return strings.TrimSpace(CurrentAppConfig().AppID)
	}
	route := ResolveConversationRoute(conversationID)
	if route.Channel == conversationChannelApp && route.AppID != "" {
		return route.AppID
	}
	if route.Channel != conversationChannelAccount {
		return ""
	}
	if appID := strings.TrimSpace(CurrentAppConfig().AppID); appID != "" {
		return appID
	}
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	return strings.TrimSpace(appConnPool.defaultID)
}

// clientForConv 返回应用通道客户端。只有已证实归属应用的会话才可能返回客户端；
// 账号会话与未归属会话均失败关闭，发送身份不得回退到默认应用。
func clientForConv(conversationID string) *JiyingClient {
	route := ResolveConversationRoute(conversationID)
	if route.Channel != conversationChannelApp || route.AppID == "" {
		return nil
	}
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	if rt, ok := appConnPool.items[route.AppID]; ok && rt != nil {
		return rt.client
	}
	return nil
}

// resolveClient 解析应用归属会话的发送客户端；账号会话与未知会话都返回明确错误。
func resolveClient(conversationID string) (*JiyingClient, ConversationRoute, error) {
	route := ResolveConversationRoute(conversationID)
	switch route.Channel {
	case conversationChannelApp:
		client := clientForConv(conversationID)
		if client == nil {
			return nil, route, errJiyingNotConnected
		}
		return client, route, nil
	case conversationChannelAccount:
		return nil, route, errConversationAccountOnlyUser
	default:
		return nil, route, errConversationUnknown
	}
}

// appClientForConversation 返回指定应用在会话归属允许时的客户端。
// 已知账号归属或跨应用指定一律拒绝；未知归属只有显式提供合法应用时放行。
func appClientForConversation(appID, conversationID string) (*JiyingClient, error) {
	appID = strings.TrimSpace(appID)
	route := ResolveConversationRoute(conversationID)
	switch route.Channel {
	case conversationChannelAccount:
		return nil, errConversationAccountOnlyUser
	case conversationChannelApp:
		if appID == "" {
			appID = route.AppID
		} else if !strings.EqualFold(route.AppID, appID) {
			return nil, fmt.Errorf("会话归属应用与指定应用不一致")
		}
	default:
		if appID == "" {
			return nil, errConversationUnknown
		}
	}
	if appID == "" || !appConnExists(appID) {
		return nil, fmt.Errorf("指定的应用不存在")
	}
	if !appOnline(appID) {
		return nil, fmt.Errorf("指定的应用通道离线")
	}
	client := clientForApp(appID)
	if client == nil {
		return nil, errJiyingNotConnected
	}
	return client, nil
}

// clientMatchesConversationOwner 报告发送上下文持有的客户端是否与会话归属一致。
func clientMatchesConversationOwner(client *JiyingClient, conversationID string) bool {
	if client == nil {
		return false
	}
	route := ResolveConversationRoute(conversationID)
	if route.Channel != conversationChannelApp {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(client.cfg.AppID), strings.TrimSpace(route.AppID)) && route.AppOnline
}

// defaultClientLocked 返回默认应用客户端；调用方必须持有 appConnPool.mu。
func (p *appPool) defaultClientLocked() *JiyingClient {
	if rt, ok := p.items[p.defaultID]; ok && rt != nil {
		return rt.client
	}
	return activeJiying
}

// clientForApp 返回指定应用的客户端；appID 为空时使用默认应用。
func clientForApp(appID string) *JiyingClient {
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	if appID == "" {
		appID = appConnPool.defaultID
	}
	if rt, ok := appConnPool.items[appID]; ok {
		return rt.client
	}
	if appID == "" {
		return activeJiying
	}
	return nil
}

// refreshAppProfile 在连接可用后拉取应用资料并缓存，失败按短间隔重试，成功后每 10 分钟刷新。
func refreshAppProfile(ctx context.Context, client *JiyingClient, appID string) {
	delay := 3 * time.Second
	for {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if !client.Connected() {
			delay = 5 * time.Second
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		app, err := client.AppsGet(callCtx, appID)
		cancel()
		if err != nil || app.ID == "" {
			delay = 10 * time.Second
			continue
		}
		appConnPool.mu.Lock()
		if rt, ok := appConnPool.items[appID]; ok {
			rt.profile = app
			rt.profileAt = time.Now()
		}
		appConnPool.mu.Unlock()
		delay = 10 * time.Minute
	}
}
