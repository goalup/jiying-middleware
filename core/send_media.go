// send_media.go: 统一解析发送目标，并让图片/文件/卡片等媒体发送遵守身份隔离。
package core

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// sendTarget 是解析后的发送目标：账号会话只能走 user，应用/临时指定应用只能走 app。
type sendTarget struct {
	Identity string
	Channel  string
	AppID    string
}

// resolveSendTarget 复用文本发送的身份规则，返回实际通道与解析后的应用 ID。
func resolveSendTarget(conversationID, identity, explicitAppID string) (sendTarget, error) {
	resolved, err := resolveSendIdentity(conversationID, identity, explicitAppID)
	if err != nil {
		return sendTarget{}, err
	}
	route := ResolveConversationRoute(conversationID)
	target := sendTarget{Identity: resolved, Channel: route.Channel, AppID: route.AppID}
	if resolved == "user" {
		target.Channel = conversationChannelAccount
		target.AppID = ""
	} else if appID := strings.TrimSpace(explicitAppID); appID != "" {
		target.Channel = conversationChannelApp
		target.AppID = appID
	}
	return target, nil
}

// SendMediaOptions 描述一次媒体消息发送请求。
type SendMediaOptions struct {
	ConversationID string
	Identity       string
	AppID          string
	ReplyTo        string
	DryRun         bool
	Text           string
	Message        map[string]any
}

// SendMediaMessage 按解析后的身份发送任意媒体消息体；应用身份不会读取账号临时文件。
func SendMediaMessage(ctx context.Context, opts SendMediaOptions) (SendResult, error) {
	convID := strings.TrimSpace(opts.ConversationID)
	if !validConversationID(convID) {
		return SendResult{}, fmt.Errorf("会话 ID 不合法")
	}
	if len(opts.Message) == 0 {
		return SendResult{}, fmt.Errorf("消息体为空")
	}
	target, err := resolveSendTarget(convID, opts.Identity, opts.AppID)
	if err != nil {
		return SendResult{}, err
	}
	out := SendResult{
		ConversationID: convID,
		Identity:       target.Identity,
		Channel:        target.Channel,
		AppID:          target.AppID,
		Text:           strings.TrimSpace(opts.Text),
		ReplyTo:        strings.TrimSpace(opts.ReplyTo),
		DryRun:         opts.DryRun,
	}
	if opts.DryRun {
		out.Reason = "预演模式：未发起真实发送"
		return out, nil
	}
	if target.Identity == "user" {
		sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		id, err := SendMessageAsUser(sendCtx, convID, out.ReplyTo, opts.Message)
		if err != nil {
			return out, err
		}
		out.Sent = true
		out.MessageID = id
		return out, nil
	}
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client, err := appClientForConversation(target.AppID, convID)
	if err != nil {
		return out, err
	}
	id, err := client.SendMessage(sendCtx, convID, out.ReplyTo, opts.Message)
	if err != nil {
		return out, err
	}
	out.Sent = true
	out.MessageID = id
	return out, nil
}

// resolveMediaSourceForTarget 把 url 或 file_id 解析成可发送地址。
// 应用身份无法引用账号上传的临时文件，只接受公网 URL，避免跨身份读取临时文件。
func resolveMediaSourceForTarget(ctx context.Context, convID, msgID, src string, target sendTarget) (string, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return "", fmt.Errorf("缺少媒体来源")
	}
	if looksLikeURL(src) {
		return src, nil
	}
	if target.Identity == "app" {
		return "", fmt.Errorf("应用身份不支持使用账号上传的临时文件，请改用公网可访问的 URL")
	}
	return accountReadTemporaryURL(ctx, src)
}

// buildImageMessageForTarget 按发送身份解析图片来源并构造图片消息体。
func buildImageMessageForTarget(ctx context.Context, convID, src, caption, captionType string, target sendTarget) (map[string]any, error) {
	content, err := resolveMediaSourceForTarget(ctx, convID, mediaMessageContext(convID), src, target)
	if err != nil {
		return nil, err
	}
	return ImageMessage(content, caption, captionType), nil
}

// buildFileMessageForTarget 按发送身份解析文件来源并构造文件消息体。
func buildFileMessageForTarget(ctx context.Context, convID, src, name string, sizeBytes int64, target sendTarget) (map[string]any, error) {
	url, err := resolveMediaSourceForTarget(ctx, convID, mediaMessageContext(convID), src, target)
	if err != nil {
		return nil, err
	}
	return FileMessage(url, name, sizeBytes), nil
}

func mediaSummaryText(message map[string]any) string {
	if message == nil {
		return ""
	}
	typ, _ := message["type"].(string)
	for _, key := range []string{"caption", "content", "title", "name", "url"} {
		if v, ok := message[key].(string); ok && strings.TrimSpace(v) != "" {
			return typ + ": " + truncateText(strings.TrimSpace(v), 120)
		}
	}
	return typ
}
