// jiying_protocol.go: 即应协议 envelope、消息/媒体解析、去重与 dispatch。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// 文本去首尾空白后不得为空；这里用于接收回执，失败只记日志、不影响业务。
func (c *JiyingClient) SendReaction(ctx context.Context, conversationID, messageID, text string, reacted bool) error {
	if conversationID == "" || messageID == "" || strings.TrimSpace(text) == "" {
		return fmt.Errorf("缺少会话 / 消息 / 表情内容")
	}
	_, err := c.Call(ctx, "message.reaction.set", map[string]any{
		"conversation_id": conversationID,
		"message_id":      messageID,
		"text":            text,
		"reacted":         reacted,
	})
	return err
}

// startStatusPing 在处理业务期间每 3 秒续发一次临时状态，返回停止函数。
func startStatusPing(convType, convID, status string) func() {
	client := clientForConv(convID)
	if convType != "app" || convID == "" || client == nil {
		return func() {}
	}
	stopped := make(chan struct{})
	go func() {
		send := func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = client.SendStatus(ctx, convID, status)
			cancel()
		}
		send()
		t := time.NewTicker(statusPingEvery)
		defer t.Stop()
		for {
			select {
			case <-stopped:
				return
			case <-t.C:
				send()
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(stopped) }) }
}

// startSenderStatus 为即应应用会话的发送方启动处理状态提示。
func startSenderStatus(s Sender) func() {
	js, ok := s.(*JiyingSender)
	if !ok || js == nil {
		return func() {}
	}
	return startStatusPing(js.ConvType, js.ChatID, "正在处理消息")
}

// choiceOptionIDRe 匹配选择项 ID 允许的字符集。
var choiceOptionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// validateChoice 校验选择消息参数，避免把必然触发 invalid_request 的内容发出去。
// 规则来自应用开发指南：正文去空白后 1~5000 字符；选项 2~20 个，ID 1~64 字符且限
// 字母/数字/连字符/下划线，展示文本 1~200 字符且不含换行或控制字符。
func validateChoice(content string, options []map[string]string) error {
	content = strings.TrimSpace(content)
	if content == "" {
		return fmt.Errorf("选择消息正文不能为空")
	}
	if n := len([]rune(content)); n > 5000 {
		return fmt.Errorf("选择消息正文过长（%d > 5000 字符）", n)
	}
	if len(options) < 2 || len(options) > 20 {
		return fmt.Errorf("选择项数量必须是 2~20 个，当前 %d 个", len(options))
	}
	seen := map[string]bool{}
	for _, opt := range options {
		id := strings.TrimSpace(opt["id"])
		if id == "" || len([]rune(id)) > 64 || !choiceOptionIDRe.MatchString(id) {
			return fmt.Errorf("选择项 ID 非法：%q（1~64 位字母/数字/-/_）", id)
		}
		if seen[id] {
			return fmt.Errorf("选择项 ID 重复：%q", id)
		}
		seen[id] = true
		label := opt["label"]
		if strings.TrimSpace(label) == "" {
			return fmt.Errorf("选择项 %q 缺少展示文本", id)
		}
		if len([]rune(label)) > 200 {
			return fmt.Errorf("选择项 %q 展示文本过长（最多 200 字符）", id)
		}
		if strings.ContainsAny(label, "\r\n") {
			return fmt.Errorf("选择项 %q 展示文本不能包含换行", id)
		}
	}
	return nil
}

func (c *JiyingClient) SendChoice(ctx context.Context, conversationID, content string, options []map[string]string) (string, error) {
	if _, err := appClientForConversation(c.cfg.AppID, conversationID); err != nil {
		return "", err
	}
	if err := validateChoice(content, options); err != nil {
		return "", err
	}
	raw, err := c.Call(ctx, "message.send", map[string]any{
		"target": map[string]any{"type": "conversation", "conversation_id": conversationID},
		"message": map[string]any{
			"type": "choice", "content_type": "text", "content": content,
			"selection": "single", "options": options,
		},
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &resp)
	jiyingCountOutbound()
	return resp.Message.ID, nil
}

func (c *JiyingClient) Ack(ctx context.Context, cursor int64) error {
	if cursor <= 0 {
		return nil
	}
	// 水位是累积语义：只有 cursor 之前的连续事件都完成，才能把水位推进到 cursor。
	// 业务完成顺序与事件到达顺序可能不同，因此不能在单个事件完成时直接确认它的 cursor。
	c.ackMu.Lock()
	defer c.ackMu.Unlock()
	c.mu.Lock()
	if cursor <= c.ackWatermark || c.acked[cursor] {
		c.mu.Unlock()
		return nil
	}
	if !c.ackBaseSet {
		c.ackBase = cursor - 1
		c.ackBaseSet = true
	}
	c.acks[cursor] = true
	next := c.ackWatermark
	if c.ackBase > next {
		next = c.ackBase
	}
	for c.acks[next+1] {
		next++
	}
	if next <= c.ackWatermark {
		// 业务已经完成，但前面仍有未完成事件；先落本地台账，等待缺口补齐。
		c.markProcessedLocked(cursor)
		c.mu.Unlock()
		return nil
	}
	// 先落台账再发确认：确认失败时重放只补确认，不重复执行业务。
	c.markProcessedLocked(cursor)
	c.mu.Unlock()
	if _, err := c.Call(ctx, "events.ack", map[string]any{"cursor": next}); err != nil {
		return err
	}
	c.mu.Lock()
	c.acked[next] = true
	if next > c.ackWatermark {
		c.ackWatermark = next
	}
	// 水位线以下的 cursor 已由 ackWatermark 覆盖，及时清理避免长连接内存只增不减。
	for v := range c.acks {
		if v <= c.ackWatermark {
			delete(c.acks, v)
		}
	}
	for v := range c.acked {
		if v <= c.ackWatermark {
			delete(c.acked, v)
		}
	}
	c.persistAck(next)
	c.mu.Unlock()
	return nil
}

func (c *JiyingClient) persistAck(cursor int64) {
	if BucketApp == nil || c.cfg.AppID == "" {
		return
	}
	key := "jiying_ack_" + c.cfg.AppID
	prev := BucketApp.GetString(key)
	var n int64
	fmt.Sscan(prev, &n)
	if cursor > n {
		BucketApp.Set(key, fmt.Sprintf("%d", cursor))
	}
}

func (c *JiyingClient) loadAcks() {
	var n int64
	var ledger []int64
	if BucketApp != nil && c.cfg.AppID != "" {
		fmt.Sscan(BucketApp.GetString("jiying_ack_"+c.cfg.AppID), &n)
		ledger = parseCursors(BucketApp.GetString("jiying_evt_" + c.cfg.AppID))
	}
	c.mu.Lock()
	if n > 0 {
		c.ackWatermark = n
		c.ackBase = n
		c.ackBaseSet = true
		c.acks[n] = true
		c.acked[n] = true
	}
	for _, cur := range ledger {
		c.acks[cur] = true
	}
	c.mu.Unlock()
}

// noteAckBase 在事件到达时记录连续水位起点。读取循环按到达顺序调用，
// 即使业务完成顺序错乱，也能保证不会把尚未到达的事件跨过去。
func (c *JiyingClient) noteAckBase(cursor int64) {
	if cursor <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ackBaseSet {
		c.ackBase = cursor - 1
		c.ackBaseSet = true
		return
	}
	// 重复连接或补发可能带来更小的 cursor；只把起点下移到水位以上，不能回退已确认水位。
	if base := cursor - 1; base < c.ackBase && base >= c.ackWatermark {
		c.ackBase = base
	}
}

// markProcessed 把已成功处理的 cursor 写入本地台账，重启后据此跳过重复执行业务。
func (c *JiyingClient) markProcessed(cursor int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.markProcessedLocked(cursor)
}

// markProcessedLocked 与 markProcessed 相同，但调用方必须持有 c.mu。
func (c *JiyingClient) markProcessedLocked(cursor int64) {
	if cursor <= 0 {
		return
	}
	c.acks[cursor] = true
	if BucketApp == nil || c.cfg.AppID == "" {
		return
	}
	key := "jiying_evt_" + c.cfg.AppID
	list := parseCursors(BucketApp.GetString(key))
	for _, v := range list {
		if v == cursor {
			return
		}
	}
	list = append(list, cursor)
	if len(list) > eventLedgerMax {
		list = list[len(list)-eventLedgerMax:]
	}
	BucketApp.Set(key, formatCursors(list))
}

// eventLedgerMax 是本地事件台账保留的最近 cursor 数量，用于限制存储增长。
