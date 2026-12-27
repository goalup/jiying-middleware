// jiying_app_state.go: 即应运行时状态、话题关闭缓存与运行时间查询。
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

var activeJiying *JiyingClient

func initJiying() {
	initTaskQueue()
	initFeatures()
	registerJiyingCommands()
	initAppChannelFromConfig()
	if dingTalkChannelEnabled() {
		initDingTalkConnector()
	} else {
		GetMyLog().Info("钉钉连接器已按实例配置停用")
	}
}

func PostJSON(ctx context.Context, url string, body any) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := safeOutboundHTTPClient(60 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return out, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return out, nil
}

func jiyingState() string {
	c := currentJiying()
	if c == nil {
		return "即应未连接"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return "即应未连接"
	}
	return "即应已连接"
}

func JiyingState() string         { return jiyingState() }
func JiyingAccountStatus() string { return UserSessionStatus() }

// AppChannelConnected 报告应用通道当前是否持有活动连接。
func AppChannelConnected() bool {
	c := currentJiying()
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil
}

// setLastError 记录最近一次连接失败原因，连接成功时清空。
func (c *JiyingClient) setLastError(msg string) {
	c.mu.Lock()
	c.lastErr = msg
	c.mu.Unlock()
}

// setRetryAt 记录下一次重连时间。
func (c *JiyingClient) setRetryAt(t time.Time) {
	c.mu.Lock()
	c.retryAt = t
	c.mu.Unlock()
}

// RetryAt 返回下一次重连时间；无计划时返回零值。
func (c *JiyingClient) RetryAt() time.Time {
	if c == nil {
		return time.Time{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.retryAt
}

// LastError 返回最近一次连接失败原因；正常连接时为空串。
func (c *JiyingClient) LastError() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

// AppChannelLastError 返回默认应用通道最近一次连接失败原因，供就绪面板与排障展示。
func AppChannelLastError() string {
	return currentJiying().LastError()
}

var jiyingStartedAt = time.Now()

func JiyingUptime() string {
	d := time.Since(jiyingStartedAt).Round(time.Second)
	return d.String()
}

// JiyingUptimeSeconds 返回进程已运行的整秒数，供前端本地递增展示。
func JiyingUptimeSeconds() int64 {
	return int64(time.Since(jiyingStartedAt).Seconds())
}
