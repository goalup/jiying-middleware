// jiying_app.go: 即应客户端配置、连接调用、重试、游标与事件接入锚点。
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

const jiyingProtoVer = 1

const (
	jiyingReadLimit = 1 << 20
	jiyingPongWait  = 60 * time.Second
	jiyingRetryWait = 500 * time.Millisecond
	statusPingEvery = 3 * time.Second
	// maxCallAttempts 是单次调用（含首次）的最大尝试次数。
	maxCallAttempts = 2
	// maxRateLimitWait 限制为等待服务端限流恢复而在调用内阻塞的上限。
	maxRateLimitWait = 10 * time.Second
	// maxOutboundTextBytes 是单条文本消息的字面上限，避免 Envelope 触顶 1 MiB。
	maxOutboundTextBytes = 256 << 10
	// receiptReaction 是收到待处理消息后立即回发的接收回执表情。
	receiptReaction = "🔥"
)

type JiyingConfig struct {
	WSURL  string
	AppID  string
	Secret string
}

func JiyingConfigFromEnv() JiyingConfig {
	return JiyingConfig{
		WSURL:  strings.TrimSpace(os.Getenv("JIYING_WS_URL")),
		AppID:  strings.TrimSpace(os.Getenv("JIYING_APP_ID")),
		Secret: strings.TrimSpace(os.Getenv("JIYING_APP_SECRET")),
	}
}

func (c JiyingConfig) enabled() bool {
	return c.WSURL != "" && c.AppID != "" && c.Secret != ""
}

type jiyingEnvelope struct {
	V       int             `json:"v"`
	Kind    string          `json:"kind"`
	ID      string          `json:"id,omitempty"`
	ReplyTo string          `json:"reply_to,omitempty"`
	Method  string          `json:"method,omitempty"`
	Event   string          `json:"event,omitempty"`
	Cursor  int64           `json:"cursor,omitempty"`
	OK      bool            `json:"ok,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   *jiyingError    `json:"error,omitempty"`
}

type jiyingError struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"`
}

// jiyingDialError 承载应用通道握手失败时的 HTTP 状态码，供日志与就绪面板给出可读原因。
type jiyingDialError struct {
	Status int
}

func (e *jiyingDialError) Error() string {
	switch e.Status {
	case http.StatusBadRequest:
		return "应用 ID 格式错误（HTTP 400）"
	case http.StatusUnauthorized:
		return "应用不存在或连接密钥错误（HTTP 401）"
	case http.StatusForbidden:
		return "应用已停用（HTTP 403）"
	default:
		return fmt.Sprintf("应用握手失败 HTTP %d", e.Status)
	}
}

type jiyingPending struct {
	ch chan jiyingEnvelope
}

type JiyingClient struct {
	cfg     JiyingConfig
	dial    func(context.Context) (jiyingSocket, error)
	mu      sync.Mutex
	writeMu sync.Mutex
	conn    jiyingSocket
	pending map[string]jiyingPending
	seq     int64
	// acks 记录已处理（业务成功）的 cursor，来源包括本地台账与本次运行。
	acks map[int64]bool
	// acked 记录已成功向服务端确认的 cursor。
	acked map[int64]bool
	// ackWatermark 是已确认水位；ACK 某个 cursor 会同时确认不大于它的所有事件。
	ackWatermark int64
	// ackMu 串行化水位计算与 events.ack 调用，避免并发完成时重复确认或跳号。
	ackMu sync.Mutex
	// ackBase 是本轮连接中最早待处理 cursor 的前一个 cursor。
	// 首个事件可能不是 1，用它作为连续推进的起点；有持久化水位时直接复用水位。
	ackBase    int64
	ackBaseSet bool
	serial     chan struct{}
	// eventSem 限制事件处理 goroutine 的并发排队上限，避免突发流量无限堆积。
	eventSem chan struct{}
	// lastErr 记录最近一次连接失败的原因，供就绪面板与排障读取。
	lastErr string
	// retryAt 是下一次重连的计划时间；连接成功后清空。
	retryAt time.Time
	// seenMsg 记录已投递的消息 ID，避免本地即时唤醒与轮询/补发重复触发。
	seenMsg map[string]time.Time
}

type jiyingSocket interface {
	WriteJSON(v any) error
	ReadJSON(v any) error
	Close() error
}

func NewJiyingClient(cfg JiyingConfig, dial func(context.Context) (jiyingSocket, error)) *JiyingClient {
	if dial == nil {
		dial = func(ctx context.Context) (jiyingSocket, error) {
			h := http.Header{}
			h.Set("X-MagicChat-App-ID", cfg.AppID)
			h.Set("Authorization", "Bearer "+cfg.Secret)
			d := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
			c, resp, err := d.DialContext(ctx, cfg.WSURL, h)
			if err != nil {
				if resp != nil {
					return nil, &jiyingDialError{Status: resp.StatusCode}
				}
				return nil, err
			}
			return c, nil
		}
	}
	return &JiyingClient{
		cfg: cfg, dial: dial,
		pending:  map[string]jiyingPending{},
		acks:     map[int64]bool{},
		acked:    map[int64]bool{},
		serial:   make(chan struct{}, 1),
		eventSem: make(chan struct{}, 64),
		seenMsg:  map[string]time.Time{},
	}
}

func (c *JiyingClient) nextID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	return fmt.Sprintf("req-%d-%d", time.Now().UnixNano(), c.seq)
}

func (c *JiyingClient) Call(ctx context.Context, method string, payload any) (raw json.RawMessage, err error) {
	started := time.Now()
	defer func() { jiyingObserveCall(method, time.Since(started), err) }()
	raw, err = json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	// 同一次业务操作超时或瞬时失败时复用同一请求 ID 重试；
	// Server 按 (id, method, payload) 去重，重复请求返回首次结果。
	id := c.nextID()
	var lastErr error
	delay := time.Duration(0)
	for attempt := 0; attempt < maxCallAttempts; attempt++ {
		if attempt > 0 && !sleepCtx(ctx, delay) {
			return nil, ctx.Err()
		}
		resp, err := c.callOnce(ctx, id, method, raw)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
		wait, retry := callRetryDelay(err)
		if !retry {
			logCallFailure(method, err)
			break
		}
		delay = wait
		GetMyLog().Warn("即应调用 %s 失败，复用请求 ID 重试：%v", method, err)
	}
	return nil, lastErr
}

// callOnce 使用固定请求 ID 发起一次调用。
func (c *JiyingClient) callOnce(ctx context.Context, id, method string, raw json.RawMessage) (json.RawMessage, error) {
	ch := make(chan jiyingEnvelope, 1)
	c.mu.Lock()
	if c.conn == nil {
		c.mu.Unlock()
		return nil, errJiyingNotConnected
	}
	c.pending[id] = jiyingPending{ch: ch}
	conn := c.conn
	c.mu.Unlock()
	env := jiyingEnvelope{V: jiyingProtoVer, Kind: "request", ID: id, Method: method, Payload: raw}
	c.writeMu.Lock()
	err := conn.WriteJSON(env)
	c.writeMu.Unlock()
	if err != nil {
		c.dropPending(id)
		return nil, err
	}
	select {
	case <-ctx.Done():
		c.dropPending(id)
		return nil, ctx.Err()
	case resp := <-ch:
		if !resp.OK {
			if resp.Error != nil {
				return nil, &jiyingCallError{Code: resp.Error.Code, Message: resp.Error.Message, RetryAfterSeconds: resp.Error.RetryAfterSeconds}
			}
			return nil, fmt.Errorf("即应调用失败")
		}
		return resp.Payload, nil
	}
}

type jiyingCallError struct {
	Code              string
	Message           string
	RetryAfterSeconds int
}

func (e *jiyingCallError) Error() string { return e.Code + ": " + e.Message }

var errJiyingNotConnected = errors.New("即应未连接")

// rateLimitWait 把服务端给出的 retry_after_seconds 折算为阻塞时长，并收敛到上限。
func rateLimitWait(seconds int) time.Duration {
	if seconds <= 0 {
		return jiyingRetryWait
	}
	d := time.Duration(seconds) * time.Second
	if d > maxRateLimitWait {
		return maxRateLimitWait
	}
	return d
}

// callRetryDelay 判断错误是否适合复用原请求 ID 重试，并给出建议等待时长。
// 传输层失败与 Server internal_error 可重试；rate_limited 按 retry_after_seconds 退避；
// 其余确定性失败（版本、请求 ID 冲突、体积/目标/会话不合法等）不重试。
func callRetryDelay(err error) (time.Duration, bool) {
	if err == nil {
		return 0, false
	}
	var ce *jiyingCallError
	if errors.As(err, &ce) {
		switch ce.Code {
		case "internal_error":
			return jiyingRetryWait, true
		case "rate_limited":
			jiyingCountRateLimited()
			return rateLimitWait(ce.RetryAfterSeconds), true
		default:
			return 0, false
		}
	}
	if errors.Is(err, errJiyingNotConnected) {
		return 0, false
	}
	return jiyingRetryWait, true
}

// jiyingFailureHints 为确定性失败给出排查方向；命中后不重试，只记录一次告警。
var jiyingFailureHints = map[string]string{
	"unsupported_version":  "协议版本不受服务端支持，需升级中间件",
	"request_id_conflict":  "请求 ID 与既有请求冲突，检查是否复用了固定 ID",
	"response_too_large":   "响应体超过 1 MiB，改用分页、缩短查询范围或减少返回字段",
	"request_too_large":    "请求体或媒体超过服务端限额，压缩或拆分后重发",
	"invalid_conversation": "会话不存在或类型不支持，仅可向应用参与的一对一会话发送",
	"not_found":            "目标资源不存在，确认会话、消息或文件 ID 仍然有效",
	"invalid_request":      "请求参数不符合协议要求，检查字段名、类型与长度限制",
	"invalid_target":       "消息目标不合法，确认 target.type 与 conversation_id",
	"permission_denied":    "应用无权执行该操作，检查应用授权与可见范围",
}

// logCallFailure 对需要人工关注的确定性失败打一条告警，便于从运行日志定位。
func logCallFailure(method string, err error) {
	var ce *jiyingCallError
	if !errors.As(err, &ce) {
		return
	}
	if hint, ok := jiyingFailureHints[ce.Code]; ok {
		GetMyLog().Warn("即应调用 %s 失败 code=%s: %s（%s）", method, ce.Code, ce.Message, hint)
	}
}

func (c *JiyingClient) dropPending(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// failPending 在连接断开时唤醒所有等待响应的调用方，避免它们一直等到超时。
func (c *JiyingClient) failPending() {
	c.mu.Lock()
	pending := c.pending
	c.pending = map[string]jiyingPending{}
	c.mu.Unlock()
	for id, p := range pending {
		select {
		case p.ch <- jiyingEnvelope{
			Kind: "response", ID: id, OK: false,
			Error: &jiyingError{Code: "disconnected", Message: "即应连接已断开"},
		}:
		default:
		}
	}
}

// configureJiyingSocket 为客户端的读限制、心跳续期与 Pong 响应做统一设置。
func configureJiyingSocket(sock jiyingSocket) {
	ws, ok := sock.(*websocket.Conn)
	if !ok {
		return
	}
	ws.SetReadLimit(jiyingReadLimit)
	_ = ws.SetReadDeadline(time.Now().Add(jiyingPongWait))
	ws.SetPingHandler(func(msg string) error {
		_ = ws.SetReadDeadline(time.Now().Add(jiyingPongWait))
		return ws.WriteControl(websocket.PongMessage, []byte(msg), time.Now().Add(10*time.Second))
	})
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(jiyingPongWait))
	})
}

// clampOutboundText 限制单条文本消息体积，避免入站/出站 Envelope 触顶 1 MiB。
// 超限时按字节边界安全截断并追加提示，保证不会切断 UTF-8 字符。
func clampOutboundText(text string) string {
	if len(text) <= maxOutboundTextBytes {
		return text
	}
	const note = "\n\n（内容过长已截断）"
	limit := maxOutboundTextBytes - len(note)
	if limit < 0 {
		limit = 0
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + note
}

func (c *JiyingClient) SendText(ctx context.Context, conversationID, replyTo, text string) error {
	text = clampOutboundText(text)
	body := map[string]any{
		"target":  map[string]any{"type": "conversation", "conversation_id": conversationID},
		"message": map[string]any{"type": "text", "content": text},
	}
	if replyTo != "" {
		body["reply_to_message_id"] = replyTo
	}
	raw, err := c.Call(ctx, "message.send", body)
	if err != nil {
		return err
	}
	jiyingCountOutbound()
	var resp struct {
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &resp)
	// 即应不会把应用消息推给其他应用；发送成功后按 mention 在本地即时唤醒目标，
	// 避免只能依赖轮询导致最长 12 秒延迟。失败不影响发送结果，轮询仍会兜底。
	if resp.Message.ID != "" {
		c.notifyAppMentions(conversationID, resp.Message.ID, text)
	}
	return nil
}

// mentionedAppIDs 解析文本中的 {(@app/<id>)} 提法，按出现顺序去重。
func mentionedAppIDs(text string) []string {
	const prefix = "{(@app/"
	var out []string
	seen := map[string]bool{}
	for {
		idx := strings.Index(text, prefix)
		if idx < 0 {
			break
		}
		rest := text[idx+len(prefix):]
		end := strings.Index(rest, ")}")
		if end < 0 {
			break
		}
		id := strings.TrimSpace(rest[:end])
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
		text = rest[end+2:]
	}
	return out
}

// notifyAppMentions 把应用发送的 @ 消息即时投递给在线目标应用。
// 目标按 message.created 走同一套处理链路，因此权限、预算与回执行为保持一致。
func (c *JiyingClient) notifyAppMentions(conversationID, messageID, text string) {
	ids := mentionedAppIDs(text)
	if len(ids) == 0 {
		return
	}
	senderName := c.cfg.AppID
	appConnPool.mu.Lock()
	if rt := appConnPool.items[c.cfg.AppID]; rt != nil && rt.profile.Name != "" {
		senderName = rt.profile.Name
	}
	appConnPool.mu.Unlock()
	for _, id := range ids {
		if id == c.cfg.AppID {
			continue
		}
		target := clientForApp(id)
		if target == nil {
			continue
		}
		payload, err := json.Marshal(map[string]any{
			"conversation": map[string]any{"id": conversationID, "type": "group"},
			"sender":       map[string]any{"id": c.cfg.AppID, "name": senderName, "type": "app"},
			"message": map[string]any{
				"id": messageID, "body": map[string]any{"type": "text", "content": text},
			},
		})
		if err != nil {
			continue
		}
		go target.injectEvent(context.Background(), jiyingEnvelope{
			Kind: "event", Event: "message.created", Payload: payload,
		})
	}
}

// injectEvent 把本地生成的事件送入目标应用的串行处理链路。
func (c *JiyingClient) injectEvent(ctx context.Context, env jiyingEnvelope) {
	select {
	case <-ctx.Done():
		return
	case c.eventSem <- struct{}{}:
	}
	c.processEvent(ctx, env)
}

// duplicateMessage 标记消息 ID 是否已投递；空 ID 不参与去重。
func (c *JiyingClient) duplicateMessage(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seenMsg == nil {
		c.seenMsg = map[string]time.Time{}
	}
	now := time.Now()
	if len(c.seenMsg) > 1024 {
		for k, at := range c.seenMsg {
			if now.Sub(at) > 30*time.Minute {
				delete(c.seenMsg, k)
			}
		}
	}
	if _, ok := c.seenMsg[id]; ok {
		return true
	}
	c.seenMsg[id] = now
	return false
}

// SendStatus 向一对一会话中的在线用户同步临时状态；尽力投递，失败不影响业务。
func (c *JiyingClient) SendStatus(ctx context.Context, conversationID, status string) error {
	if conversationID == "" || strings.TrimSpace(status) == "" {
		return nil
	}
	_, err := c.Call(ctx, "conversation.status", map[string]any{
		"conversation_id": conversationID,
		"status":          status,
	})
	return err
}

// SendReaction 以应用身份给指定消息添加或移除文本表情（message.reaction.set）。
