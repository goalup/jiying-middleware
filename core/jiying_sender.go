// jiying_sender.go: 即应发送器、回复、状态上报与连接状态查询。
package core

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

type JiyingSender struct {
	client         *JiyingClient
	UserID         string
	ChatID         string
	MsgID          string
	Seq            int64
	ConvType       string
	Text           string
	SenderName     string
	SenderNickname string
	SenderEmail    string
	SenderType     string
	ConvName       string
	ReplyToMsgID   string
	Body           jiyingMessageBody
	// 话题上下文：消息来自话题时记录父会话与来源消息，便于功能与 Agent 感知层级。
	ParentConvID    string
	ParentConvType  string
	ParentConvName  string
	SourceMessageID string
	CreatedByAppID  string
	ackCursor       int64
	ackOnce         sync.Once
	BaseSender
}

func (s *JiyingSender) GetMsg() string       { return s.Text }
func (s *JiyingSender) GetType() interface{} { return "jiying" }
func (s *JiyingSender) GetParentID() any     { return s.ChatID }
func (s *JiyingSender) SetMsg(msg string)    { s.Text = msg }
func (s *JiyingSender) SetParentID(id any)   { s.ChatID = fmt.Sprint(id) }

// GetImtype 供统计与下游按渠道归类消息。
func (s *JiyingSender) GetImtype() string { return "jiying" }

// DisplayName 返回发送者的展示名，优先昵称，其次用户名，最后回落到用户 ID。
func (s *JiyingSender) DisplayName() string {
	if s.SenderNickname != "" {
		return s.SenderNickname
	}
	if s.SenderName != "" {
		return s.SenderName
	}
	return s.UserID
}

// IsGroup 报告消息是否来自群聊会话。
func (s *JiyingSender) IsGroup() bool { return s.ConvType == "group" }

// IsMedia 报告本条消息是否携带可读取的临时文件。
func (s *JiyingSender) IsMedia() bool { return s.Body.isMedia() }

// IsReply 报告用户是否在回复某条更早的消息。
func (s *JiyingSender) IsReply() bool { return s.ReplyToMsgID != "" }

// IsTopic 报告消息是否来自话题会话。
func (s *JiyingSender) IsTopic() bool { return s.ConvType == "topic" }

// Receipt 在确认需要处理该消息后立即异步回接收回执；尽力投递，失败只记日志。
// 不阻塞消息处理，也不影响 events.ack。
func (s *JiyingSender) Receipt() {
	if s == nil || s.client == nil || s.ChatID == "" || s.MsgID == "" {
		return
	}
	client, convID, msgID := s.client, s.ChatID, s.MsgID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := client.SendReaction(ctx, convID, msgID, receiptReaction, true); err != nil {
			GetMyLog().Debug("接收回执发送失败 conv=%s msg=%s: %v", convID, msgID, err)
		}
	}()
}

// sendReceipt 触发 sender 自带的接收回执（非即应消息为 no-op）。
func sendReceipt(sender Sender) {
	if r, ok := sender.(interface{ Receipt() }); ok {
		r.Receipt()
	}
}

func (s *JiyingSender) Send(msg interface{}) bool {
	return s.send(fmt.Sprint(msg), "")
}

func (s *JiyingSender) Reply(msg interface{}) bool {
	return s.send(fmt.Sprint(msg), s.MsgID)
}

// ReplyMarkdown 以 markdown 富文本回复，客户端会渲染标题、列表与表格。
// 发送失败返回 false，调用方据此回退纯文本。
func (s *JiyingSender) ReplyMarkdown(msg interface{}) bool {
	text := clampOutboundText(strings.TrimSpace(fmt.Sprint(msg)))
	if s.client == nil || text == "" {
		return false
	}
	if !clientMatchesConversationOwner(s.client, s.ChatID) {
		GetMyLog().Warn("即应发送失败：会话归属与发送通道不一致")
		return false
	}
	if topicClosed(s.ChatID) {
		GetMyLog().Warn("话题已关闭，拒绝发送")
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// 直接复用当前发送者的客户端，避免多应用场景下按会话猜测到其他应用通道。
	if _, err := s.client.SendMessage(ctx, s.ChatID, s.MsgID, MarkdownMessage(text)); err != nil {
		GetMyLog().Warn("即应发送失败：%v", err)
		return false
	}
	return true
}

func (s *JiyingSender) send(text, replyTo string) bool {
	if s.client == nil || text == "" {
		return false
	}
	if !clientMatchesConversationOwner(s.client, s.ChatID) {
		GetMyLog().Warn("即应发送失败：会话归属与发送通道不一致")
		return false
	}
	if topicClosed(s.ChatID) {
		GetMyLog().Warn("话题已关闭，拒绝发送")
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := s.client.SendText(ctx, s.ChatID, replyTo, text); err != nil {
		GetMyLog().Warn("即应发送失败：%v", err)
		return false
	}
	return true
}

// FinishAck 在该条可靠事件处理完成后确认，重复调用只生效一次。
func (s *JiyingSender) FinishAck() {
	if s == nil || s.ackCursor <= 0 || s.client == nil {
		return
	}
	s.ackOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.client.Ack(ctx, s.ackCursor); err != nil {
			GetMyLog().Warn("即应事件确认失败 cursor=%d: %v", s.ackCursor, err)
		}
	})
}

// finishSender 触发 sender 自带的确认回调（非即应消息为 no-op）。
func finishSender(s Sender) {
	if f, ok := s.(interface{ FinishAck() }); ok {
		f.FinishAck()
	}
}

const closedTopicTTL = 24 * time.Hour

var (
	closedTopicsMu sync.Mutex
	closedTopics   = map[string]time.Time{}
)

func markTopicClosed(id string) {
	if id == "" {
		return
	}
	now := time.Now()
	closedTopicsMu.Lock()
	defer closedTopicsMu.Unlock()
	closedTopics[id] = now
	if len(closedTopics) > 1024 {
		for k, t := range closedTopics {
			if now.Sub(t) > closedTopicTTL {
				delete(closedTopics, k)
			}
		}
	}
}

func topicClosed(id string) bool {
	if id == "" {
		return false
	}
	closedTopicsMu.Lock()
	defer closedTopicsMu.Unlock()
	t, ok := closedTopics[id]
	if !ok {
		return false
	}
	if time.Since(t) > closedTopicTTL {
		delete(closedTopics, id)
		return false
	}
	return true
}
