// apppool_conns.go: 应用连接 CRUD、默认出口切换、快照与清理。
package core

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// SendTextToConv 按会话归属选择应用通道发送文本。
func SendTextToConv(ctx context.Context, conversationID, replyTo, text string) error {
	c, _, err := resolveClient(conversationID)
	if err != nil {
		return err
	}
	return c.SendText(ctx, conversationID, replyTo, text)
}

// AppPoolItem 是连接池对外展示的只读快照。
type AppPoolItem struct {
	AppID       string `json:"app_id"`
	WSURL       string `json:"ws_url"`
	Online      bool   `json:"online"`
	IsDefault   bool   `json:"is_default"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	// Conversations 是该应用当前记录的会话归属数量，便于控制台区分活跃应用。
	Conversations int `json:"conversation_count"`
	// LastError 是最近一次连接失败原因；在线时为空。
	LastError string `json:"last_error,omitempty"`
	// RetryAt 是下一次重连时间；在线或未计划时为空。
	RetryAt string `json:"retry_at,omitempty"`
}

// AppPoolSnapshot 返回当前所有应用通道状态，密钥仅以掩码呈现。
func AppPoolSnapshot() []AppPoolItem {
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	appConnPool.ensureConvAppsLocked()
	convCount := make(map[string]int, len(appConnPool.items))
	for _, appID := range appConnPool.convApp {
		convCount[appID]++
	}
	out := make([]AppPoolItem, 0, len(appConnPool.items))
	for id, rt := range appConnPool.items {
		item := AppPoolItem{
			AppID:         id,
			WSURL:         maskURL(rt.cfg.WSURL),
			Online:        rt.client.Connected(),
			IsDefault:     id == appConnPool.defaultID,
			Name:          rt.profile.Name,
			Description:   rt.profile.Description,
			AvatarURL:     rt.profile.Avatar,
			Conversations: convCount[id],
		}
		if !item.Online {
			item.LastError = truncateText(rt.client.LastError(), 200)
			if at := rt.client.RetryAt(); !at.IsZero() {
				item.RetryAt = at.Format(time.RFC3339)
			}
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDefault != out[j].IsDefault {
			return out[i].IsDefault
		}
		return out[i].AppID < out[j].AppID
	})
	return out
}

// appConnExists 报告连接池中是否存在指定应用。
func appConnExists(appID string) bool {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return false
	}
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	_, ok := appConnPool.items[appID]
	return ok
}

// DefaultAppConn 返回默认应用连接配置；连接池为空时返回零值。
func DefaultAppConn() AppConn {
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	if rt, ok := appConnPool.items[appConnPool.defaultID]; ok {
		return rt.cfg
	}
	return AppConn{}
}

// UpsertAppConn 新增或更新一个应用连接，并立即同步到连接池。
func UpsertAppConn(cfg AppConn) error {
	if strings.TrimSpace(cfg.WSURL) == "" || strings.TrimSpace(cfg.AppID) == "" || strings.TrimSpace(cfg.AppSecret) == "" {
		return fmt.Errorf("缺少应用地址 / ID / 密钥")
	}
	poolMu.Lock()
	defer poolMu.Unlock()
	list := loadAppConns()
	replaced := false
	for i := range list {
		if list[i].AppID == cfg.AppID {
			list[i] = cfg
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, cfg)
	}
	return applyAppConns(list)
}

// RemoveAppConn 从连接池移除指定应用并停止其连接。
func RemoveAppConn(appID string) error {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return fmt.Errorf("缺少应用 ID")
	}
	poolMu.Lock()
	list := loadAppConns()
	kept := list[:0]
	found := false
	for _, c := range list {
		if c.AppID == appID {
			found = true
			continue
		}
		kept = append(kept, c)
	}
	if !found {
		poolMu.Unlock()
		return fmt.Errorf("应用不存在")
	}
	if err := saveAppConns(kept); err != nil {
		poolMu.Unlock()
		return err
	}
	removedConvs := appConnPool.removeConvAppsForApp(appID)
	applyAppConnsRuntime(kept)
	poolMu.Unlock()
	cleanupRemovedApp(appID, removedConvs)
	return nil
}

// cleanupRemovedApp 清理被删除应用的残留引用，避免配置、历史与任务继续指向失效应用。
func cleanupRemovedApp(appID string, convIDs []string) {
	if strings.TrimSpace(appID) == "" {
		return
	}
	for _, convID := range convIDs {
		deleteAgentHistory(convID)
	}
	cfg := LoadAgentConfig()
	changed := false
	if _, ok := cfg.AppSystems[appID]; ok {
		delete(cfg.AppSystems, appID)
		changed = true
	}
	if _, ok := cfg.AppOverrides[appID]; ok {
		delete(cfg.AppOverrides, appID)
		changed = true
	}
	if changed {
		SaveAgentConfig(cfg)
	}
	rolesMu.Lock()
	appRoles := loadAppRoles()
	if _, ok := appRoles[appID]; ok {
		delete(appRoles, appID)
		saveAppRoles(appRoles)
	}
	rolesMu.Unlock()
	features.mu.Lock()
	for _, f := range features.items {
		if f == nil || len(f.Apps) == 0 {
			continue
		}
		kept := make([]string, 0, len(f.Apps))
		for _, id := range f.Apps {
			if !strings.EqualFold(id, appID) {
				kept = append(kept, id)
			}
		}
		if len(kept) == len(f.Apps) {
			continue
		}
		f.Apps = kept
		f.AppsLocked = true
		if len(kept) == 0 {
			f.Enabled = false
		}
	}
	features.saveLocked()
	features.mu.Unlock()
	ccs.Lock()
	for _, cmd := range ccs.Pts {
		if cmd == nil || !strings.EqualFold(cmd.AppID, appID) || !cmd.Status {
			continue
		}
		cmd.Status = false
		cmd.LastError = "所属应用已删除，任务已暂停"
		if ccs.cronSched != nil && cmd.CronEntityId > 0 {
			ccs.cronSched.Remove(cmd.CronEntityId)
			cmd.CronEntityId = 0
		}
		ccs.save(cmd)
	}
	ccs.Unlock()
	removeDingTalkTopicsForApp(appID)
}

// SetDefaultAppConn 将指定应用排到连接池首位并作为新会话默认出口。
func SetDefaultAppConn(appID string) error {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return fmt.Errorf("缺少应用 ID")
	}
	poolMu.Lock()
	defer poolMu.Unlock()
	list := loadAppConns()
	var selected AppConn
	found := false
	kept := make([]AppConn, 0, len(list))
	for _, cfg := range list {
		if cfg.AppID == appID {
			selected = cfg
			found = true
			continue
		}
		kept = append(kept, cfg)
	}
	if !found {
		return fmt.Errorf("应用不存在")
	}
	return applyAppConns(append([]AppConn{selected}, kept...))
}

// Connected 报告该客户端当前是否持有活动连接。
func (c *JiyingClient) Connected() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil
}
