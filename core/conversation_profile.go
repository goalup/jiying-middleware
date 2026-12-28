// conversation_profile.go: 按会话归属补全对方用户/群成员资料与头像，并缓存到内存。
package core

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// conversationPerson 是控制台展示用的用户/应用资料，兼容 pickDisplayName 与 pickAvatarURL。
type conversationPerson struct {
	ID       string `json:"id"`
	Type     string `json:"type,omitempty"`
	Name     string `json:"name,omitempty"`
	Nickname string `json:"nickname,omitempty"`
	Email    string `json:"email,omitempty"`
	Avatar   string `json:"avatar,omitempty"`
	Role     string `json:"role,omitempty"`
}

// conversationProfile 描述应用归属会话的对方资料、成员与群头像。
type conversationProfile struct {
	ConversationID string               `json:"conversation_id"`
	Channel        string               `json:"channel"`
	AppID          string               `json:"app_id,omitempty"`
	AppName        string               `json:"app_name,omitempty"`
	Type           string               `json:"type,omitempty"`
	Name           string               `json:"name,omitempty"`
	Avatar         string               `json:"avatar,omitempty"`
	Peer           *conversationPerson  `json:"peer,omitempty"`
	Members        []conversationPerson `json:"members,omitempty"`
}

type convSummary struct {
	appID string
	typ   string
	name  string
	at    time.Time
}

var conversationSummaryCache = struct {
	sync.Mutex
	items map[string]convSummary
}{items: map[string]convSummary{}}

// rememberConversationSummary 记录应用会话摘要，供资料接口判断群聊/单聊类型与名称。
func rememberConversationSummary(appID string, conv JiyingConversation) {
	if strings.TrimSpace(conv.ID) == "" {
		return
	}
	conversationSummaryCache.Lock()
	defer conversationSummaryCache.Unlock()
	if len(conversationSummaryCache.items) >= 3000 {
		conversationSummaryCache.items = map[string]convSummary{}
	}
	conversationSummaryCache.items[conv.ID] = convSummary{
		appID: strings.TrimSpace(appID), typ: strings.ToLower(strings.TrimSpace(conv.Type)),
		name: strings.TrimSpace(conv.Name), at: time.Now(),
	}
}

func conversationSummaryFor(convID string) convSummary {
	conversationSummaryCache.Lock()
	defer conversationSummaryCache.Unlock()
	return conversationSummaryCache.items[convID]
}

type convProfileEntry struct {
	profile conversationProfile
	at      time.Time
}

const convProfileTTL = 2 * time.Minute

var convProfileCache = struct {
	sync.Mutex
	items map[string]convProfileEntry
}{items: map[string]convProfileEntry{}}

func convProfileKey(appID, convID string) string { return appID + "|" + convID }

func cachedConversationProfile(appID, convID string, allowStale bool) (conversationProfile, bool) {
	convProfileCache.Lock()
	defer convProfileCache.Unlock()
	entry, ok := convProfileCache.items[convProfileKey(appID, convID)]
	if !ok {
		return conversationProfile{}, false
	}
	if !allowStale && time.Since(entry.at) > convProfileTTL {
		return conversationProfile{}, false
	}
	return cloneConversationProfile(entry.profile), true
}

func storeConversationProfile(profile conversationProfile) {
	if profile.ConversationID == "" || profile.AppID == "" {
		return
	}
	convProfileCache.Lock()
	defer convProfileCache.Unlock()
	if len(convProfileCache.items) >= 800 {
		convProfileCache.items = map[string]convProfileEntry{}
	}
	convProfileCache.items[convProfileKey(profile.AppID, profile.ConversationID)] = convProfileEntry{profile: cloneConversationProfile(profile), at: time.Now()}
}

func cloneConversationProfile(p conversationProfile) conversationProfile {
	out := p
	if p.Peer != nil {
		peer := *p.Peer
		out.Peer = &peer
	}
	if len(p.Members) > 0 {
		out.Members = append([]conversationPerson(nil), p.Members...)
	}
	return out
}

// attachConversationProfile 把缓存到的对方头像/成员合并到会话列表行，仅补齐缺失字段。
func attachConversationProfile(row map[string]any, profile conversationProfile) {
	if row == nil {
		return
	}
	if _, exists := row["peer"]; !exists && profile.Peer != nil {
		row["peer"] = profile.Peer
	}
	if _, exists := row["members"]; !exists && len(profile.Members) > 0 {
		row["members"] = profile.Members
	}
	if existing, _ := row["avatar"].(string); strings.TrimSpace(existing) == "" {
		if profile.Avatar != "" {
			row["avatar"] = profile.Avatar
		} else if profile.Peer != nil && profile.Peer.Avatar != "" {
			row["avatar"] = profile.Peer.Avatar
		}
	}
}

type userProfileEntry struct {
	user JiyingUser
	at   time.Time
}

var appUserProfileCache = struct {
	sync.Mutex
	items map[string]userProfileEntry
}{items: map[string]userProfileEntry{}}

func userProfileKey(appID, userID string) string {
	return strings.TrimSpace(appID) + "|" + strings.TrimSpace(userID)
}

func cachedAppUser(appID, userID string) (JiyingUser, bool) {
	appUserProfileCache.Lock()
	defer appUserProfileCache.Unlock()
	entry, ok := appUserProfileCache.items[userProfileKey(appID, userID)]
	if !ok {
		return JiyingUser{}, false
	}
	ttl := 10 * time.Minute
	if entry.user.ID == "" {
		ttl = 30 * time.Second
	}
	if time.Since(entry.at) > ttl {
		return JiyingUser{}, false
	}
	return entry.user, true
}

func storeAppUser(appID, userID string, user JiyingUser) {
	appUserProfileCache.Lock()
	defer appUserProfileCache.Unlock()
	if len(appUserProfileCache.items) >= 2000 {
		appUserProfileCache.items = map[string]userProfileEntry{}
	}
	if user.ID == "" {
		user.ID = strings.TrimSpace(userID)
	}
	appUserProfileCache.items[userProfileKey(appID, userID)] = userProfileEntry{user: user, at: time.Now()}
}

// appUserProfile 读取用户资料并缓存；无效/失败结果做 30 秒负缓存，避免重复打远端。
func appUserProfile(ctx context.Context, appID string, client *JiyingClient, userID string) JiyingUser {
	userID = strings.TrimSpace(userID)
	if userID == "" || client == nil {
		return JiyingUser{}
	}
	if user, ok := cachedAppUser(appID, userID); ok {
		return user
	}
	callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	user, err := client.UsersGet(callCtx, userID)
	cancel()
	if err != nil || strings.TrimSpace(user.ID) == "" {
		storeAppUser(appID, userID, JiyingUser{})
		return JiyingUser{}
	}
	storeAppUser(appID, userID, user)
	return user
}

func personFromUser(user JiyingUser) conversationPerson {
	return conversationPerson{
		ID: user.ID, Type: "user", Name: user.Name, Nickname: user.Nickname,
		Email: user.Email, Avatar: resolveUpstreamAssetURL("", user.Avatar),
	}
}

func personFromMember(member JiyingGroupMember) conversationPerson {
	return conversationPerson{
		ID: member.ID, Type: member.Type, Name: member.Name, Nickname: member.Nickname,
		Email: member.Email, Avatar: member.Avatar, Role: member.Role,
	}
}

// enrichAppMessages 为应用历史消息补全发送者昵称/邮箱/头像，并返回去重后的用户成员列表。
// 最多并发补全 16 个用户，避免大群历史一次触发过多 RPC。
func enrichAppMessages(ctx context.Context, appID string, client *JiyingClient, msgs []JiyingMessage) ([]JiyingMessage, []conversationPerson) {
	ids := make([]string, 0, 8)
	seen := map[string]bool{}
	for _, msg := range msgs {
		if msg.Sender.Type != "user" {
			continue
		}
		id := strings.TrimSpace(msg.Sender.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= 16 {
			break
		}
	}
	resolved := make(map[string]JiyingUser, len(ids))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 5)
	for _, id := range ids {
		id := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			user := appUserProfile(ctx, appID, client, id)
			<-sem
			mu.Lock()
			resolved[id] = user
			mu.Unlock()
		}()
	}
	wg.Wait()
	persons := make([]conversationPerson, 0, len(ids))
	index := make(map[string]conversationPerson, len(ids))
	for _, id := range ids {
		user := resolved[id]
		person := personFromUser(user)
		person.ID = id
		if person.Avatar == "" {
			person.Avatar = ""
		}
		persons = append(persons, person)
		index[id] = person
	}
	out := make([]JiyingMessage, len(msgs))
	for i, msg := range msgs {
		cp := msg
		if msg.Sender.Type == "user" {
			if person, ok := index[strings.TrimSpace(msg.Sender.ID)]; ok {
				if cp.Sender.Nickname == "" {
					cp.Sender.Nickname = person.Nickname
				}
				if cp.Sender.Name == "" {
					cp.Sender.Name = person.Name
				}
				if cp.Sender.Email == "" {
					cp.Sender.Email = person.Email
				}
				if cp.Sender.Avatar == "" {
					cp.Sender.Avatar = person.Avatar
				}
			}
		}
		out[i] = cp
	}
	return out, persons
}

func mergePersons(base []conversationPerson, extra []conversationPerson) []conversationPerson {
	seen := make(map[string]int, len(base))
	out := make([]conversationPerson, 0, len(base)+len(extra))
	for _, p := range base {
		if p.ID == "" {
			continue
		}
		seen[p.ID] = len(out)
		out = append(out, p)
	}
	for _, p := range extra {
		if p.ID == "" {
			continue
		}
		if idx, ok := seen[p.ID]; ok {
			if out[idx].Avatar == "" {
				out[idx].Avatar = p.Avatar
			}
			if out[idx].Nickname == "" {
				out[idx].Nickname = p.Nickname
			}
			if out[idx].Name == "" {
				out[idx].Name = p.Name
			}
			continue
		}
		seen[p.ID] = len(out)
		out = append(out, p)
	}
	return out
}

func groupAvatar(ctx context.Context, client *JiyingClient, convID string) (string, string) {
	raw, err := client.GroupGet(ctx, convID)
	if err != nil {
		return "", ""
	}
	var parsed struct {
		Conversation struct {
			Name   string `json:"name"`
			Avatar string `json:"avatar"`
		} `json:"conversation"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return "", ""
	}
	return strings.TrimSpace(parsed.Conversation.Name), resolveUpstreamAssetURL(client.cfg.WSURL, parsed.Conversation.Avatar)
}

// loadAppConversationProfile 读取应用归属会话的对方/成员资料。
// 群聊优先 group_conversations.members.list，单聊/回退路径从最近消息发送者补全 users.get。
func loadAppConversationProfile(ctx context.Context, client *JiyingClient, appID, convID string, force bool) (conversationProfile, error) {
	if !force {
		if p, ok := cachedConversationProfile(appID, convID, false); ok {
			return p, nil
		}
	}
	route := ResolveConversationRoute(convID)
	summary := conversationSummaryFor(convID)
	profile := conversationProfile{
		ConversationID: convID, Channel: conversationChannelApp, AppID: appID,
		AppName: route.AppName, Type: summary.typ, Name: summary.name,
	}
	if profile.AppName == "" {
		if _, name, _, _ := ConvAppOwner(convID); name != "" {
			profile.AppName = name
		}
	}
	isGroup := profile.Type == "group" || profile.Type == "topic"
	if isGroup {
		members, _, err := client.GroupMembers(ctx, convID, 1, 500)
		if err == nil && len(members) > 0 {
			for _, m := range members {
				profile.Members = append(profile.Members, personFromMember(m))
			}
			if profile.Type == "group" {
				name, avatar := groupAvatar(ctx, client, convID)
				if profile.Name == "" {
					profile.Name = name
				}
				profile.Avatar = avatar
			}
		}
	}
	if len(profile.Members) == 0 {
		msgs, err := client.RecentMessages(ctx, convID, 50)
		if err != nil {
			if cached, ok := cachedConversationProfile(appID, convID, true); ok {
				return cached, nil
			}
			return profile, err
		}
		enriched, persons := enrichAppMessages(ctx, appID, client, msgs)
		profile.Members = mergePersons(profile.Members, persons)
		if !isGroup && profile.Type == "" {
			// 无法确定类型时以用户发送者数量保守判断：仅 1 位用户才认为有明确对方。
			userCount := 0
			for _, p := range profile.Members {
				if p.Type == "" || p.Type == "user" {
					userCount++
				}
			}
			if userCount > 1 {
				profile.Type = "group"
			}
		}
		if profile.Type == "" || profile.Type == "direct" || profile.Type == "app" {
			for i := len(enriched) - 1; i >= 0; i-- {
				sender := enriched[i].Sender
				if sender.Type != "user" {
					continue
				}
				for j := range profile.Members {
					if profile.Members[j].ID == strings.TrimSpace(sender.ID) {
						peer := profile.Members[j]
						profile.Peer = &peer
						break
					}
				}
				if profile.Peer != nil {
					break
				}
			}
		}
	}
	if profile.Peer != nil && profile.Avatar == "" {
		profile.Avatar = profile.Peer.Avatar
	}
	storeConversationProfile(profile)
	return profile, nil
}

// rememberProfileFromMessages 在消息接口回退读取后顺手写入基础资料缓存，供会话列表复用。
func rememberProfileFromMessages(appID, convID string, msgs []JiyingMessage, persons []conversationPerson) conversationProfile {
	route := ResolveConversationRoute(convID)
	summary := conversationSummaryFor(convID)
	profile := conversationProfile{
		ConversationID: convID, Channel: conversationChannelApp, AppID: appID,
		AppName: route.AppName, Type: summary.typ, Name: summary.name,
		Members: persons,
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		sender := msgs[i].Sender
		if sender.Type != "user" {
			continue
		}
		for j := range persons {
			if persons[j].ID == strings.TrimSpace(sender.ID) {
				peer := persons[j]
				profile.Peer = &peer
				break
			}
		}
		if profile.Peer != nil {
			break
		}
	}
	if profile.Type == "" || profile.Type == "direct" || profile.Type == "app" {
		if profile.Peer != nil {
			profile.Avatar = profile.Peer.Avatar
		}
	}
	storeConversationProfile(profile)
	return profile
}

func jiyingAPIConversationProfile(c *gin.Context) {
	convID := strings.TrimSpace(c.Query("conversation_id"))
	if !validConversationID(convID) {
		jiyingErr(c, "会话 ID 不合法")
		return
	}
	if !requireConversationRole(c, convID, RoleReadonly) {
		return
	}
	route := ResolveConversationRoute(convID)
	switch route.Channel {
	case conversationChannelAccount:
		jiyingJSON(c, conversationProfile{ConversationID: convID, Channel: conversationChannelAccount})
		return
	case conversationChannelApp:
	default:
		jiyingErr(c, errConversationUnknown.Error())
		return
	}
	client := clientForConv(convID)
	if client == nil || !route.AppOnline {
		jiyingErr(c, "应用通道离线")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	profile, err := loadAppConversationProfile(ctx, client, route.AppID, convID, false)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	jiyingJSON(c, profile)
}
