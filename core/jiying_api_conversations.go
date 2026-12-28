// jiying_api_conversations.go: 会话合并、消息查询、能力探测与统一发送 API。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

func jiyingAPIConversations(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	data, err := mergedConversationList(ctx)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", wrapJiyingData(data))
}

type appConversationSource struct {
	appID  string
	client *JiyingClient
}

// appConversationSources 快照当前在线的应用通道，供会话列表合并使用。
func appConversationSources() []appConversationSource {
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	out := make([]appConversationSource, 0, len(appConnPool.items))
	for id, rt := range appConnPool.items {
		if rt == nil || rt.client == nil || !rt.client.Connected() {
			continue
		}
		out = append(out, appConversationSource{appID: id, client: rt.client})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].appID < out[j].appID })
	return out
}

// mergedConversationList 合并个人账号可见会话与各应用可见会话，按最近活跃时间排序。
// 账号未登录或查询失败时仍返回应用会话，保证多应用场景不因个人账号缺失而空白。
func mergedConversationList(ctx context.Context) (json.RawMessage, error) {
	sources := appConversationSources()
	type accountResult struct {
		root map[string]any
		err  error
	}
	type appResult struct {
		convs []JiyingConversation
		err   error
	}
	var account accountResult
	appOut := make([]appResult, len(sources))
	var wg sync.WaitGroup
	if userLoggedIn() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			callCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			raw, err := fetchAccountConversationRaw(callCtx)
			if err != nil {
				account.err = err
				return
			}
			root := map[string]any{"conversations": []any{}}
			var parsed struct {
				Data json.RawMessage `json:"data"`
			}
			switch {
			case json.Unmarshal(raw, &parsed) != nil || len(parsed.Data) == 0:
				account.err = fmt.Errorf("会话列表解析失败")
			case json.Unmarshal(parsed.Data, &root) != nil:
				account.err = fmt.Errorf("会话列表解析失败")
				root = map[string]any{"conversations": []any{}}
			default:
				account.root = root
			}
			if account.root == nil && account.err == nil {
				account.root = root
			}
		}()
	}
	for i, src := range sources {
		i, src := i, src
		wg.Add(1)
		go func() {
			defer wg.Done()
			callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			convs, err := listAppConversations(callCtx, src)
			appOut[i] = appResult{convs: convs, err: err}
		}()
	}
	wg.Wait()

	root := account.root
	if root == nil {
		root = map[string]any{"conversations": []any{}}
	}
	accountErr := account.err
	list, _ := root["conversations"].([]any)
	accountBase := ""
	if userLoggedIn() {
		accountBase = currentAccountBaseURL()
	}
	index := make(map[string]map[string]any, len(list))
	for _, item := range list {
		if conv, ok := item.(map[string]any); ok {
			if id, _ := conv["id"].(string); id != "" {
				if accountBase != "" {
					normalizeConversationAssets(conv, accountBase)
				}
				index[id] = conv
			}
		}
	}
	for i, src := range sources {
		res := appOut[i]
		if res.err != nil {
			GetMyLog().Warn("应用会话列表读取失败 %s: %v", src.appID, res.err)
			continue
		}
		for _, conv := range res.convs {
			if conv.ID == "" {
				continue
			}
			rememberConversationSummary(src.appID, conv)
			if _, _, _, known := ConvAppOwner(conv.ID); !known {
				rememberConvApp(conv.ID, src.appID)
			}
			row, exists := index[conv.ID]
			if !exists {
				row = map[string]any{
					"id":             conv.ID,
					"name":           conv.Name,
					"type":           conv.Type,
					"member_count":   conv.MemberCount,
					"last_active_at": conv.LastActiveAt,
				}
				index[conv.ID] = row
				list = append(list, row)
			}
			if _, ok := row["relay_app_online"]; !ok {
				row["relay_app_online"] = true
			}
			if profile, ok := cachedConversationProfile(src.appID, conv.ID, true); ok {
				attachConversationProfile(row, profile)
			}
		}
	}
	if accountErr != nil && len(list) == 0 && len(sources) == 0 {
		return nil, accountErr
	}
	accountIDs := make([]string, 0, len(index))
	for _, conv := range index {
		id, _ := conv["id"].(string)
		if id == "" {
			continue
		}
		if _, _, _, known := ConvAppOwner(id); known {
			continue
		}
		createdBy := ""
		if v, ok := conv["created_by_app_id"].(string); ok {
			createdBy = strings.TrimSpace(v)
		}
		if createdBy != "" {
			rememberConvApp(id, createdBy)
			continue
		}
		accountIDs = append(accountIDs, id)
	}
	rememberAccountConvs(accountIDs)
	if !userLoggedIn() && len(list) == 0 && len(sources) == 0 {
		return nil, fmt.Errorf("账号未登录且没有在线应用")
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, _ := list[i].(map[string]any)
		b, _ := list[j].(map[string]any)
		ta, _ := a["last_active_at"].(string)
		tb, _ := b["last_active_at"].(string)
		if ta == tb {
			return false
		}
		if ta == "" {
			return false
		}
		if tb == "" {
			return true
		}
		return ta > tb
	})
	root["conversations"] = list
	root["total"] = len(list)
	raw, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	return annotateConversations(raw), nil
}

var (
	testFetchAccountConversations func(ctx context.Context) ([]byte, error)
	testListAppConversations      func(ctx context.Context, appID string) ([]JiyingConversation, error)
)

func fetchAccountConversationRaw(ctx context.Context) ([]byte, error) {
	if testFetchAccountConversations != nil {
		return testFetchAccountConversations(ctx)
	}
	return UserCall(ctx, http.MethodGet, "/api/client/conversations", nil)
}

func listAppConversations(ctx context.Context, src appConversationSource) ([]JiyingConversation, error) {
	if testListAppConversations != nil {
		return testListAppConversations(ctx, src.appID)
	}
	return src.client.ListConversations(ctx, "", 100)
}

// annotateConversations 给上游会话列表补充本地应用归属，供控制台区分不同应用的会话。
// 上游字段保持不变，仅新增 relay_* 字段；无法识别的结构原样返回。
func annotateConversations(data json.RawMessage) json.RawMessage {
	var root map[string]any
	if json.Unmarshal(data, &root) != nil {
		return data
	}
	list, ok := root["conversations"].([]any)
	if !ok {
		return data
	}
	for _, item := range list {
		conv, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := conv["id"].(string)
		if id == "" {
			continue
		}
		appID, appName, online, known := ConvAppOwner(id)
		if !known {
			conv["relay_app_known"] = false
			if IsAccountConversation(id) {
				conv["relay_account"] = true
				conv["relay_channel"] = "account"
			} else {
				conv["relay_channel"] = "unknown"
			}
			continue
		}
		conv["relay_app_known"] = true
		conv["relay_channel"] = "app"
		conv["relay_app_id"] = appID
		conv["relay_app_online"] = online
		conv["relay_app_configured"] = appConnExists(appID)
		if appName != "" {
			conv["relay_app_name"] = appName
		}
	}
	out, err := json.Marshal(root)
	if err != nil {
		return data
	}
	return out
}

func wrapJiyingData(data json.RawMessage) []byte {
	out, _ := json.Marshal(gin.H{"code": 200, "data": json.RawMessage(data)})
	return out
}

// validConversationID 限制会话 ID 只含安全字符。该值会被拼进上游请求路径
// （/api/client/conversations/<id>/messages），若含 /、.、? 等字符可改变请求目标。
func validConversationID(id string) bool {
	if id == "" || id == "." || id == ".." || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

func jiyingAPIMessages(c *gin.Context) {
	convID := strings.TrimSpace(c.Query("conversation_id"))
	if convID == "" {
		jiyingErr(c, "缺少 conversation_id")
		return
	}
	if !validConversationID(convID) {
		jiyingErr(c, "会话 ID 不合法")
		return
	}
	if !requireConversationRole(c, convID, RoleReadonly) {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	var userErr error
	if userLoggedIn() {
		raw, err := UserCall(ctx, http.MethodGet, "/api/client/conversations/"+convID+"/messages", nil)
		if err == nil {
			var parsed struct {
				Data json.RawMessage `json:"data"`
			}
			if json.Unmarshal(raw, &parsed) == nil && len(parsed.Data) > 0 {
				c.Data(http.StatusOK, "application/json; charset=utf-8", wrapJiyingData(parsed.Data))
				return
			}
			userErr = fmt.Errorf("消息解析失败")
		} else {
			userErr = err
		}
	}
	// 账号看不到该会话时，按归属应用回退读取，避免多应用会话在控制台空白。
	if appID, _, online, known := ConvAppOwner(convID); known && online {
		if client := clientForApp(appID); client != nil {
			callCtx, callCancel := context.WithTimeout(ctx, 8*time.Second)
			msgs, err := client.RecentMessages(callCtx, convID, 50)
			callCancel()
			if err == nil {
				enriched, persons := enrichAppMessages(ctx, appID, client, msgs)
				profile := rememberProfileFromMessages(appID, convID, enriched, persons)
				payload := gin.H{"messages": enriched, "source": "app", "members": profile.Members}
				if profile.Peer != nil {
					payload["peer"] = profile.Peer
				}
				data, _ := json.Marshal(payload)
				c.Data(http.StatusOK, "application/json; charset=utf-8", wrapJiyingData(data))
				return
			}
			if userErr == nil {
				userErr = err
			}
		}
	}
	if userErr == nil {
		userErr = errAccountNotLoggedIn
	}
	jiyingErr(c, userErr.Error())
}

func jiyingAPIConversationCapabilities(c *gin.Context) {
	convID := strings.TrimSpace(c.Query("conversation_id"))
	if !validConversationID(convID) {
		jiyingErr(c, "会话 ID 不合法")
		return
	}
	if !requireConversationRole(c, convID, RoleReadonly) {
		return
	}
	jiyingJSON(c, conversationCapabilities(convID))
}

func jiyingAPISendUnified(c *gin.Context) {
	convID := strings.TrimSpace(c.PostForm("conversation_id"))
	text := strings.TrimSpace(c.PostForm("text"))
	identity := strings.TrimSpace(c.PostForm("identity"))
	dryRun := c.PostForm("dry_run") == "true" || c.PostForm("dry_run") == "1"
	appID := strings.TrimSpace(c.PostForm("app_id"))
	if appID != "" && !requestHasRole(c, RoleMaster) {
		jiyingErr(c, "指定应用发送需要主控权限")
		return
	}
	if appID != "" {
		if !requireAppRole(c, appID, RoleOps) {
			return
		}
	} else if !requireConversationRole(c, convID, RoleOps) {
		return
	}
	result, err := SendMessage(c.Request.Context(), SendOptions{
		ConversationID: convID,
		Text:           text,
		Identity:       identity,
		ReplyTo:        strings.TrimSpace(c.PostForm("reply_to")),
		DryRun:         dryRun,
		AppID:          appID,
	})
	if err != nil {
		RouteAudit(c, "message.send", convID, identity, "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	if dryRun {
		RouteAudit(c, "message.dry_run", convID, result.Identity, "预演")
	} else {
		RouteAudit(c, "message.send", convID, result.Identity, "成功")
	}
	jiyingJSON(c, result)
}

// conversationSendable 判断会话是否有可用发送通道：账号会话仅可用账号身份，
// 应用归属会话仅可用应用身份，未知归属失败关闭。
func conversationSendable(conversationID string) bool {
	route := ResolveConversationRoute(conversationID)
	switch route.Channel {
	case conversationChannelAccount:
		return accountChannelEnabled() && userLoggedIn()
	case conversationChannelApp:
		return clientForConv(conversationID) != nil
	default:
		return false
	}
}

// sendTextToConversation 按权威会话归属选择账号或应用通道发送文本。
func sendTextToConversation(ctx context.Context, conversationID, replyTo, text string) error {
	route := ResolveConversationRoute(conversationID)
	switch route.Channel {
	case conversationChannelAccount:
		_, err := SendTextAsUser(ctx, conversationID, replyTo, text)
		return err
	case conversationChannelApp:
		return SendTextToConv(ctx, conversationID, replyTo, text)
	default:
		return errConversationUnknown
	}
}

func jiyingAPISend(c *gin.Context) {
	convID := strings.TrimSpace(c.PostForm("conversation_id"))
	text := strings.TrimSpace(c.PostForm("text"))
	if convID == "" || text == "" {
		jiyingErr(c, "缺少会话或内容")
		return
	}
	if !requireConversationRole(c, convID, RoleOps) {
		return
	}
	if !conversationSendable(convID) {
		jiyingErr(c, "即应未连接")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	if err := sendTextToConversation(ctx, convID, "", text); err != nil {
		jiyingErr(c, err.Error())
		return
	}
	jiyingJSON(c, "ok")
}

// jiyingAPISendMedia 统一校验媒体发送所需会话并落审计。
