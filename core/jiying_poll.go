// jiying_poll.go: 即应轮询、会话状态、重连退避与 Run 生命周期。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const eventLedgerMax = 512

func parseCursors(raw string) []int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]int64, 0, len(parts))
	for _, p := range parts {
		var v int64
		if _, err := fmt.Sscan(strings.TrimSpace(p), &v); err == nil && v > 0 {
			out = append(out, v)
		}
	}
	return out
}

func formatCursors(list []int64) string {
	parts := make([]string, len(list))
	for i, v := range list {
		parts[i] = fmt.Sprintf("%d", v)
	}
	return strings.Join(parts, ",")
}

func (c *JiyingClient) seenCursor(cursor int64) bool {
	if cursor <= 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.acks[cursor] {
		return true
	}
	return cursor <= c.ackWatermark
}

func (c *JiyingClient) HandleInbound(ctx context.Context, env jiyingEnvelope) error {
	switch env.Kind {
	case "response":
		c.mu.Lock()
		p, ok := c.pending[env.ReplyTo]
		if ok {
			delete(c.pending, env.ReplyTo)
		}
		c.mu.Unlock()
		if ok {
			p.ch <- env
		}
		return nil
	case "event":
		c.noteAckBase(env.Cursor)
		if env.Event == "conversation.status" {
			// 瞬态事件不做业务处理，但仍要参与确认水位；
			// 跳过后不确认会在连续水位语义下留下永久缺口，堵住后续事件。
			if env.Cursor > 0 {
				return c.Ack(ctx, env.Cursor)
			}
			return nil
		}
		if env.Cursor > 0 && c.seenCursor(env.Cursor) {
			// 已处理过的事件补一次确认：业务成功但确认失败时，避免服务端无限重放。
			return c.Ack(ctx, env.Cursor)
		}
		deferred, err := c.dispatchEvent(ctx, env)
		if err != nil {
			return err
		}
		// 消息类事件在业务处理结束后由 sender 触发确认；其余事件处理完即确认。
		if !deferred && env.Cursor > 0 {
			return c.Ack(ctx, env.Cursor)
		}
	}
	return nil
}

// jiyingMessageBody 对应即应消息体的联合结构，覆盖 text/markdown/link/card/
// entity_card/file/image/video/voice/choice 等类型；未出现的字段保持零值。
type jiyingMessageBody struct {
	Type        string `json:"type"`
	Content     string `json:"content"`
	Caption     string `json:"caption"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	EntityID    string `json:"entity_id"`
	EntityType  string `json:"entity_type"`
	FileID      string `json:"file_id"`
	Name        string `json:"name"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentType string `json:"content_type"`
	Transcript  string `json:"transcript"`
	DurationMS  int    `json:"duration_ms"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
}

// plainText 返回可作为命令文本的纯文本：优先正文，其次摘要性字段，最后退化为类型占位。
func (b jiyingMessageBody) plainText() string {
	switch b.Type {
	case "", "text", "markdown", "choice":
		return b.Content
	case "image":
		if b.Caption != "" {
			return b.Caption
		}
		return "[图片]"
	case "video":
		if b.Caption != "" {
			return b.Caption
		}
		return "[视频]"
	case "voice":
		if b.Transcript != "" {
			return b.Transcript
		}
		return "[语音]"
	case "file":
		if b.Name != "" {
			return b.Name
		}
		return "[文件]"
	case "link":
		if b.Title != "" {
			return b.Title
		}
		return b.URL
	case "card":
		if b.Title != "" {
			return b.Title
		}
		return b.Description
	case "entity_card":
		return "[名片]"
	case "forward_bundle":
		return "[合并转发]"
	}
	return b.Content
}

// isMedia 报告消息体是否携带可读取的临时文件（图片/文件/视频/语音）。
func (b jiyingMessageBody) isMedia() bool {
	switch b.Type {
	case "image", "file", "video", "voice":
		return b.FileID != ""
	}
	return false
}

// dispatchEvent 处理事件并返回是否将确认延后到业务完成之后。
func (c *JiyingClient) dispatchEvent(ctx context.Context, env jiyingEnvelope) (bool, error) {
	switch env.Event {
	case "message.created":
		var p struct {
			Conversation struct {
				ID             string `json:"id"`
				Type           string `json:"type"`
				Name           string `json:"name"`
				CreatedByAppID string `json:"created_by_app_id"`
				Parent         struct {
					ID   string `json:"id"`
					Type string `json:"type"`
					Name string `json:"name"`
				} `json:"parent"`
				SourceMessage struct {
					ID  string `json:"id"`
					Seq int64  `json:"seq"`
				} `json:"source_message"`
			} `json:"conversation"`
			Sender struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Nickname string `json:"nickname"`
				Email    string `json:"email"`
				Type     string `json:"type"`
			} `json:"sender"`
			Message struct {
				ID               string            `json:"id"`
				Seq              int64             `json:"seq"`
				Summary          string            `json:"summary"`
				ReplyToMessageID string            `json:"reply_to_message_id"`
				Body             jiyingMessageBody `json:"body"`
			} `json:"message"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return false, err
		}
		if c.duplicateMessage(p.Message.ID) {
			return false, nil
		}
		text := p.Message.Body.plainText()
		if text == "" {
			text = p.Message.Summary
		}
		rememberConvApp(p.Conversation.ID, c.cfg.AppID)
		if p.Conversation.Parent.ID != "" {
			rememberConvApp(p.Conversation.Parent.ID, c.cfg.AppID)
		}
		if p.Message.Body.isMedia() && p.Message.Body.FileID != "" {
			recordMediaCtx(p.Conversation.ID, p.Message.ID, []string{p.Message.Body.FileID})
		}
		s := &JiyingSender{
			client: c, UserID: p.Sender.ID, ChatID: p.Conversation.ID,
			MsgID: p.Message.ID, Seq: p.Message.Seq, ConvType: p.Conversation.Type, Text: text,
			SenderName: p.Sender.Name, SenderNickname: p.Sender.Nickname,
			SenderEmail: p.Sender.Email, SenderType: p.Sender.Type,
			ConvName: p.Conversation.Name, ReplyToMsgID: p.Message.ReplyToMessageID,
			Body:            p.Message.Body,
			ParentConvID:    p.Conversation.Parent.ID,
			ParentConvType:  p.Conversation.Parent.Type,
			ParentConvName:  p.Conversation.Parent.Name,
			SourceMessageID: p.Conversation.SourceMessage.ID,
			CreatedByAppID:  p.Conversation.CreatedByAppID,
			ackCursor:       env.Cursor,
		}
		if err := enqueueSender(ctx, s); err != nil {
			return false, err
		}
		return true, nil
	case "choice.response_created":
		var p struct {
			Conversation struct {
				ID string `json:"id"`
			} `json:"conversation"`
			Sender struct {
				ID string `json:"id"`
			} `json:"sender"`
			ChoiceMessage struct {
				ID string `json:"id"`
			} `json:"choice_message"`
			Response struct {
				OptionIDs []string `json:"option_ids"`
			} `json:"response"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return false, err
		}
		rememberConvApp(p.Conversation.ID, c.cfg.AppID)
		return false, resumeChoice(ctx, p.ChoiceMessage.ID, p.Sender.ID, p.Conversation.ID, p.Response.OptionIDs)
	case "topic.closed":
		var p struct {
			ConversationID string `json:"conversation_id"`
		}
		_ = json.Unmarshal(env.Payload, &p)
		rememberConvApp(p.ConversationID, c.cfg.AppID)
		markTopicClosed(p.ConversationID)
		failTasksForConversation(p.ConversationID)
		return false, nil
	default:
		return false, nil
	}
}

func enqueueSender(ctx context.Context, s Sender) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case Senders <- s:
		return nil
	}
}

func (c *JiyingClient) processEvent(ctx context.Context, env jiyingEnvelope) {
	defer func() { <-c.eventSem }()
	c.serial <- struct{}{}
	defer func() { <-c.serial }()
	if err := c.HandleInbound(ctx, env); err != nil {
		GetMyLog().Warn("即应事件处理失败 cursor=%d", env.Cursor)
	}
}

// pollInbound 轮询群内其他应用发来的 @ 消息。
// 即应只把人类消息推给应用连接，应用间消息不会触发 WS 事件，
// 因此用轻量轮询补齐这条链路，让应用之间的 @ 也能被唤醒与回执。
// 轮询以应用自身可见的会话列表为准，不再依赖单值归属映射，
// 因此同一个群里的多个应用都能各自看到发给自己的 @。
func (c *JiyingClient) pollInbound(ctx context.Context) {
	interval := inboundPollInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	states := map[string]*pollConvState{}
	since := time.Now().Add(-interval)
	lastFull := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		force := time.Since(lastFull) >= time.Minute
		if force {
			lastFull = time.Now()
		}
		c.pollInboundOnce(ctx, states, since, force)
	}
}

// inboundPollInterval 读取轮询间隔；默认 12 秒，限制在 5~120 秒，
// 便于会话量大或上游限流严格的环境通过环境变量调大。
func inboundPollInterval() time.Duration {
	const def = 12 * time.Second
	raw := strings.TrimSpace(os.Getenv("JIYING_POLL_INTERVAL_SECONDS"))
	if raw == "" {
		return def
	}
	var sec int
	if _, err := fmt.Sscan(raw, &sec); err != nil {
		return def
	}
	if sec < 5 {
		sec = 5
	}
	if sec > 120 {
		sec = 120
	}
	return time.Duration(sec) * time.Second
}

type pollConvState struct {
	lastActive string
	lastSeq    int64
	// followup 在检测到活跃变化后多读一轮，兜住同一时间粒度内的后续消息。
	followup bool
}

// pollInboundOnce 刷新会话列表，优先读取活跃时间变化的会话；
// force 为 true 时补扫全部会话，兜住未更新 last_active_at 的应用间消息。
func (c *JiyingClient) pollInboundOnce(ctx context.Context, states map[string]*pollConvState, since time.Time, force bool) {
	if !c.Connected() {
		return
	}
	listCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	convs, err := c.ListConversations(listCtx, "", 100)
	cancel()
	if err != nil {
		GetMyLog().Warn("轮询会话列表失败: %v", err)
		return
	}
	type pollJob struct {
		conv  JiyingConversation
		state *pollConvState
	}
	var jobs []pollJob
	for _, conv := range convs {
		convID := strings.TrimSpace(conv.ID)
		if convID == "" {
			continue
		}
		conv.ID = convID
		st := states[convID]
		if st == nil {
			st = &pollConvState{lastActive: conv.LastActiveAt}
			states[convID] = st
			if !force {
				// 首次只记会话活跃水位，不回放历史消息。
				continue
			}
		}
		if !force && !st.followup && st.lastActive != "" && st.lastActive == conv.LastActiveAt {
			continue
		}
		st.followup = true
		jobs = append(jobs, pollJob{conv: conv, state: st})
	}
	if len(jobs) == 0 {
		return
	}
	// 多个活跃会话并行读取，避免一个慢会话拖住整轮轮询。
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Add(1)
		go func(job pollJob) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c.pollConversation(ctx, job.conv, job.state, since)
		}(job)
	}
	wg.Wait()
}

// pollConversation 读取单个会话的最近消息，只入队本应用被显式 @ 的新消息。
func (c *JiyingClient) pollConversation(ctx context.Context, conv JiyingConversation, st *pollConvState, since time.Time) {
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	msgs, err := c.RecentMessages(callCtx, conv.ID, 50)
	if err != nil {
		GetMyLog().Warn("轮询会话失败 conv=%s: %v", conv.ID, err)
		return
	}
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].Seq < msgs[j].Seq })
	mention := "{(@app/" + c.cfg.AppID + ")}"
	for _, m := range msgs {
		if m.Seq <= st.lastSeq {
			continue
		}
		st.lastSeq = m.Seq
		if m.Sender.Type != "app" || m.Sender.ID == c.cfg.AppID {
			continue
		}
		text := m.plainText()
		if !strings.Contains(text, mention) {
			continue
		}
		if created, err := time.Parse(time.RFC3339, m.CreatedAt); err == nil && created.Before(since) {
			continue
		}
		if c.duplicateMessage(m.ID) {
			continue
		}
		convType := strings.TrimSpace(conv.Type)
		if convType == "" {
			convType = "group"
		}
		s := &JiyingSender{
			client: c, UserID: m.Sender.ID, ChatID: conv.ID,
			MsgID: m.ID, Seq: m.Seq, ConvType: convType, Text: text,
			SenderName: m.Sender.Name, SenderNickname: m.Sender.Nickname,
			SenderEmail: m.Sender.Email, SenderType: m.Sender.Type, ConvName: conv.Name,
		}
		if err := enqueueSender(ctx, s); err != nil {
			GetMyLog().Warn("轮询入队失败 conv=%s: %v", conv.ID, err)
		}
	}
	st.lastActive = conv.LastActiveAt
	st.followup = false
}

func (c *JiyingClient) Run(ctx context.Context) error {
	c.loadAcks()
	go c.pollInbound(ctx)
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		sock, err := c.dial(ctx)
		if err != nil {
			c.setLastError(err.Error())
			GetMyLog().Warn("即应连接失败: %v", err)
			wait := reconnectBackoff(backoff)
			c.setRetryAt(time.Now().Add(wait))
			if !sleepCtx(ctx, wait) {
				return ctx.Err()
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		c.setLastError("")
		c.setRetryAt(time.Time{})
		c.mu.Lock()
		c.conn = sock
		c.mu.Unlock()
		configureJiyingSocket(sock)
		GetMyLog().Info("即应应用通道已连接")
		err = c.readLoop(ctx, sock)
		c.mu.Lock()
		c.conn = nil
		c.mu.Unlock()
		c.failPending()
		_ = sock.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		GetMyLog().Warn("即应连接断开: %v", err)
		wait := reconnectBackoff(backoff)
		c.setRetryAt(time.Now().Add(wait))
		if !sleepCtx(ctx, wait) {
			return ctx.Err()
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (c *JiyingClient) readLoop(ctx context.Context, sock jiyingSocket) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var env jiyingEnvelope
		if err := sock.ReadJSON(&env); err != nil {
			return err
		}
		c.noteAckBase(env.Cursor)
		if env.Kind == "response" {
			_ = c.HandleInbound(ctx, env)
			continue
		}
		select {
		case c.eventSem <- struct{}{}:
			go c.processEvent(ctx, env)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// reconnectBackoff 在指数退避基础上加入 50%~100% 抖动，避免多实例同时重连形成尖峰。
func reconnectBackoff(base time.Duration) time.Duration {
	if base <= 0 {
		return 0
	}
	half := base / 2
	if half <= 0 {
		return base
	}
	return half + time.Duration(rand.Int64N(int64(half)+1))
}
