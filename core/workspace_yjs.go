// workspace_yjs.go: 通过即应协作文档服务（Hocuspocus/Yjs）为新建 Markdown 文档写入正文。
package core

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// 以下函数构造 lib0 编码的 Yjs 文本更新：向空文档的 root type "markdown"
// 插入一段 ContentString，不涉及 title root，因此不会覆盖文档标题。
func appendWorkspaceVarUint(dst []byte, value uint64) []byte {
	for {
		b := byte(value & 0x7f)
		value >>= 7
		if value > 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if value == 0 {
			return dst
		}
	}
}

func appendWorkspaceVarString(dst []byte, value string) []byte {
	dst = appendWorkspaceVarUint(dst, uint64(len(value)))
	return append(dst, value...)
}

func appendWorkspaceVarBytes(dst []byte, value []byte) []byte {
	dst = appendWorkspaceVarUint(dst, uint64(len(value)))
	return append(dst, value...)
}

// workspaceMarkdownUpdateYjs 生成 Yjs V1 更新：clientCount=1，1 个 Item，
// info=4（ContentString），parentInfo=1（root type 名 "markdown"），DeleteSet 为空。
func workspaceMarkdownUpdateYjs(text string, clientID uint32) []byte {
	out := make([]byte, 0, len(text)+32)
	out = appendWorkspaceVarUint(out, 1)
	out = appendWorkspaceVarUint(out, 1)
	out = appendWorkspaceVarUint(out, uint64(clientID))
	out = appendWorkspaceVarUint(out, 0)
	out = appendWorkspaceVarUint(out, 4)
	out = appendWorkspaceVarUint(out, 1)
	out = appendWorkspaceVarString(out, "markdown")
	out = appendWorkspaceVarString(out, text)
	out = appendWorkspaceVarUint(out, 0)
	return out
}

func workspaceRandomClientID() uint32 {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return uint32(time.Now().UnixNano())
	}
	id := binary.LittleEndian.Uint32(buf[:])
	if id == 0 {
		id = 1
	}
	return id
}

type workspaceYReader struct {
	data []byte
	pos  int
}

func (r *workspaceYReader) varUint() (uint64, bool) {
	var result uint64
	var shift uint
	for i := 0; i < 10 && r.pos < len(r.data); i++ {
		b := r.data[r.pos]
		r.pos++
		result |= uint64(b&0x7f) << shift
		if b < 0x80 {
			return result, true
		}
		shift += 7
	}
	return 0, false
}

func (r *workspaceYReader) varString() (string, bool) {
	n, ok := r.varUint()
	if !ok || n > uint64(len(r.data)-r.pos) {
		return "", false
	}
	s := string(r.data[r.pos : r.pos+int(n)])
	r.pos += int(n)
	return s, true
}

// workspaceStoreWait 读取账号文档队列的持久化等待时间（MagicChat 默认 2 秒 debounce）。
func workspaceStoreWait() time.Duration {
	ms := 2600
	if raw := strings.TrimSpace(os.Getenv("JIYING_WORKSPACE_STORE_WAIT_MS")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			ms = v
		}
	}
	if ms > 10000 {
		ms = 10000
	}
	return time.Duration(ms) * time.Millisecond
}

// workspaceCollaborationEndpoints 把账号 HTTP 地址转成协作文档 WebSocket 地址与 Origin。
func workspaceCollaborationEndpoints(base string) (string, string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return "", "", fmt.Errorf("账号服务地址无效")
	}
	scheme := strings.ToLower(u.Scheme)
	var wsScheme, originScheme string
	switch scheme {
	case "https", "wss":
		wsScheme, originScheme = "wss", "https"
	case "http", "ws":
		wsScheme, originScheme = "ws", "http"
	default:
		return "", "", fmt.Errorf("账号服务地址协议不支持")
	}
	u.Scheme = wsScheme
	u.Path = strings.TrimRight(u.Path, "/") + "/api/client/document/collaboration"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), originScheme + "://" + u.Host, nil
}

func workspaceEncodeFrame(build func([]byte) []byte) []byte {
	return build(make([]byte, 0, 64))
}

// writeWorkspaceMarkdown 通过 Hocuspocus 协议向新建 Markdown 文档写入正文。
// 仅用于空文档首次写入；已有正文的文档不会被覆盖。
func writeWorkspaceMarkdown(ctx context.Context, documentID, content string) error {
	if !validWorkspaceToken(documentID) {
		return fmt.Errorf("文档 ID 不合法")
	}
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("正文不能为空")
	}
	snapshot, err := workspaceEnsureSession(ctx)
	if err != nil {
		return err
	}
	wsURL, origin, err := workspaceCollaborationEndpoints(snapshot.BaseURL)
	if err != nil {
		return err
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: 8 * time.Second,
		NetDialContext:   safeOutboundDialContext(&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}),
	}
	headers := http.Header{}
	headers.Set("Cookie", (&http.Cookie{Name: "user_session", Value: snapshot.Token}).String())
	headers.Set("Origin", origin)
	conn, resp, err := dialer.DialContext(ctx, wsURL, headers)
	if err != nil {
		if resp != nil {
			return fmt.Errorf("连接即应文档服务失败（HTTP %d）", resp.StatusCode)
		}
		return fmt.Errorf("连接即应文档服务失败：%w", err)
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(8 * time.Second))

	authFrame := workspaceEncodeFrame(func(out []byte) []byte {
		out = appendWorkspaceVarString(out, documentID)
		out = appendWorkspaceVarUint(out, 2) // MessageType.Auth
		out = appendWorkspaceVarUint(out, 0) // AuthMessageType.Token
		out = appendWorkspaceVarString(out, "session-cookie")
		out = appendWorkspaceVarString(out, "4.4.0")
		return out
	})
	if err := conn.WriteMessage(websocket.BinaryMessage, authFrame); err != nil {
		return fmt.Errorf("发送文档鉴权失败：%w", err)
	}
	syncStepOne := workspaceEncodeFrame(func(out []byte) []byte {
		out = appendWorkspaceVarString(out, documentID)
		out = appendWorkspaceVarUint(out, 0) // MessageType.Sync
		out = appendWorkspaceVarUint(out, 0) // messageYjsSyncStep1
		out = appendWorkspaceVarBytes(out, []byte{0})
		return out
	})
	if err := conn.WriteMessage(websocket.BinaryMessage, syncStepOne); err != nil {
		return fmt.Errorf("发送文档同步请求失败：%w", err)
	}

	update := workspaceMarkdownUpdateYjs(content, workspaceRandomClientID())
	updateFrame := workspaceEncodeFrame(func(out []byte) []byte {
		out = appendWorkspaceVarString(out, documentID)
		out = appendWorkspaceVarUint(out, 0) // MessageType.Sync
		out = appendWorkspaceVarUint(out, 1) // messageYjsSyncStep2 / update
		out = appendWorkspaceVarBytes(out, update)
		return out
	})
	authed, synced, sent, acked := false, false, false, false
	_ = conn.SetReadDeadline(time.Now().Add(12 * time.Second))
	for !acked {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsCloseError(err, 4401, 4403, 1008) {
				return fmt.Errorf("文档服务拒绝访问，请确认当前账号有权编辑该文档且登录未失效")
			}
			return fmt.Errorf("等待文档服务响应失败：%w", err)
		}
		r := workspaceYReader{data: data}
		name, ok := r.varString()
		if !ok {
			continue
		}
		msgType, ok := r.varUint()
		if !ok {
			continue
		}
		if name != documentID && !strings.HasPrefix(name, documentID+"\x00") {
			continue
		}
		switch msgType {
		case 2: // Auth
			sub, _ := r.varUint()
			if sub == 1 {
				reason, _ := r.varString()
				if strings.TrimSpace(reason) == "" {
					reason = "permission-denied"
				}
				return fmt.Errorf("写入文档被拒绝：%s", reason)
			}
			if sub == 2 {
				_, _ = r.varString() // readonly / read-write
				authed = true
			}
		case 0: // Sync
			sub, _ := r.varUint()
			if sub == 1 {
				synced = true
			}
		case 7: // CLOSE
			reason, _ := r.varString()
			return fmt.Errorf("文档服务关闭连接：%s", reason)
		case 8: // SyncStatus
			applied, ok := r.varUint()
			if !ok {
				return fmt.Errorf("文档服务返回了无法解析的确认")
			}
			if applied != 1 {
				return fmt.Errorf("文档服务拒绝写入（只读或无权限）")
			}
			acked = true
		}
		if authed && synced && !sent {
			if err := conn.WriteMessage(websocket.BinaryMessage, updateFrame); err != nil {
				return fmt.Errorf("写入文档正文失败：%w", err)
			}
			sent = true
		}
	}
	// 保持连接覆盖即应 document-server 的 2 秒 debounce 落盘窗口，再正常关闭。
	timer := time.NewTimer(workspaceStoreWait())
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return fmt.Errorf("等待文档保存超时")
	}
	return nil
}
