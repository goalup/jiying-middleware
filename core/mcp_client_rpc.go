// mcp_client_rpc.go: MCP Client JSON-RPC、握手、工具发现与测试请求。
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type mcpRemoteTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

type mcpHandshakeResult struct {
	ProtocolVersion string
	ServerInfo      map[string]any
	Tools           []mcpRemoteTool
}

func mcpSanitize(text, secret string, limit int) string {
	text = strings.TrimSpace(text)
	if secret != "" {
		text = strings.ReplaceAll(text, secret, "***")
	}
	text = redactSecretText(text)
	if limit > 0 {
		text = truncateRunes(text, limit)
	}
	return text
}

func mcpClientSetAuth(req *http.Request, cfg *MCPServerConfig, secret string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	switch cfg.AuthType {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+secret)
	case "header":
		req.Header.Set(cfg.AuthHeader, secret)
	}
}

func mcpClientPost(ctx context.Context, cfg *MCPServerConfig, secret string, payload []byte, parseResponse bool) (json.RawMessage, error) {
	if cfg == nil {
		return nil, fmt.Errorf("MCP 服务不存在")
	}
	if err := validateOutboundURL(cfg.URL, false); err != nil {
		return nil, err
	}
	timeout := time.Duration(clampInt(cfg.TimeoutSeconds, 1, mcpClientMaxTimeout)) * time.Second
	client := mcpClientHTTPClient(timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("构造 MCP 请求失败")
	}
	mcpClientSetAuth(req, cfg, secret)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("MCP 请求失败: %s", mcpSanitize(err.Error(), secret, 300))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, mcpClientMaxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("MCP 响应读取失败: %s", mcpSanitize(err.Error(), secret, 300))
	}
	if len(body) > mcpClientMaxResponse {
		return nil, fmt.Errorf("MCP 响应超过 %d 字节上限", mcpClientMaxResponse)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := mcpSanitize(string(body), secret, 300)
		if detail == "" {
			return nil, fmt.Errorf("MCP HTTP %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("MCP HTTP %d: %s", resp.StatusCode, detail)
	}
	if !parseResponse {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("MCP 返回空响应")
	}
	var rpc struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id,omitempty"`
		Result  json.RawMessage `json:"result,omitempty"`
		Error   *jsonRPCError   `json:"error,omitempty"`
	}
	if err := json.Unmarshal(trimmed, &rpc); err != nil {
		return nil, fmt.Errorf("MCP 返回非法 JSON")
	}
	if rpc.Error != nil {
		msg := mcpSanitize(rpc.Error.Message, secret, 300)
		if msg == "" {
			msg = "远端错误"
		}
		return nil, fmt.Errorf("MCP 错误 %d: %s", rpc.Error.Code, msg)
	}
	if len(bytes.TrimSpace(rpc.Result)) == 0 || bytes.Equal(bytes.TrimSpace(rpc.Result), []byte("null")) {
		return nil, fmt.Errorf("MCP 响应缺少 result")
	}
	return rpc.Result, nil
}

func mcpClientRPC(ctx context.Context, cfg *MCPServerConfig, secret, method string, params any) (json.RawMessage, error) {
	id := mcpClientNow().UnixNano()
	if id <= 0 {
		id = 1
	}
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		payload["params"] = params
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("MCP 请求编码失败")
	}
	return mcpClientPost(ctx, cfg, secret, raw, true)
}

func mcpClientNotify(ctx context.Context, cfg *MCPServerConfig, secret, method string) error {
	payload := map[string]any{"jsonrpc": "2.0", "method": method}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("MCP 通知编码失败")
	}
	_, err = mcpClientPost(ctx, cfg, secret, raw, false)
	return err
}

func mcpClientInitialize(ctx context.Context, cfg *MCPServerConfig, secret string) (string, map[string]any, error) {
	result, err := mcpClientRPC(ctx, cfg, secret, "initialize", map[string]any{
		"protocolVersion": mcpLatestVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "jiying-relay", "version": "1.0.0"},
	})
	if err != nil {
		return "", nil, err
	}
	var parsed struct {
		ProtocolVersion string         `json:"protocolVersion"`
		ServerInfo      map[string]any `json:"serverInfo"`
	}
	if err := json.Unmarshal(result, &parsed); err != nil {
		return "", nil, fmt.Errorf("MCP initialize result 格式无效")
	}
	if parsed.ServerInfo == nil {
		parsed.ServerInfo = map[string]any{}
	}
	if err := mcpClientNotify(ctx, cfg, secret, "notifications/initialized"); err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(parsed.ProtocolVersion), parsed.ServerInfo, nil
}

func mcpClientListTools(ctx context.Context, cfg *MCPServerConfig, secret string) ([]mcpRemoteTool, error) {
	tools := make([]mcpRemoteTool, 0)
	seen := map[string]bool{}
	seenCursors := map[string]bool{}
	cursor := ""
	for page := 0; page < mcpClientMaxListPages; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		result, err := mcpClientRPC(ctx, cfg, secret, "tools/list", params)
		if err != nil {
			return nil, err
		}
		var parsed struct {
			Tools []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				InputSchema json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(result, &parsed); err != nil {
			return nil, fmt.Errorf("MCP tools/list result 格式无效")
		}
		for _, item := range parsed.Tools {
			name := strings.TrimSpace(item.Name)
			if name == "" || seen[name] {
				continue
			}
			if len(tools) >= mcpClientMaxTools {
				return nil, fmt.Errorf("MCP 返回工具超过 %d 个上限", mcpClientMaxTools)
			}
			var schema map[string]any
			if len(bytes.TrimSpace(item.InputSchema)) > 0 {
				_ = json.Unmarshal(item.InputSchema, &schema)
			}
			seen[name] = true
			tools = append(tools, mcpRemoteTool{
				Name: name, Description: strings.TrimSpace(item.Description), InputSchema: schema,
			})
		}
		next := strings.TrimSpace(parsed.NextCursor)
		if next == "" {
			return tools, nil
		}
		if seenCursors[next] {
			return nil, fmt.Errorf("MCP tools/list nextCursor 重复")
		}
		seenCursors[next] = true
		cursor = next
	}
	return nil, fmt.Errorf("MCP tools/list 分页超过 %d 页上限", mcpClientMaxListPages)
}

func mcpClientHandshake(ctx context.Context, cfg *MCPServerConfig) (*mcpHandshakeResult, string, error) {
	if cfg == nil {
		return nil, "", fmt.Errorf("MCP 服务不存在")
	}
	secret, err := openMCPServerSecret(cfg)
	if err != nil {
		return nil, "", err
	}
	if err := validateOutboundURL(cfg.URL, false); err != nil {
		return nil, "", err
	}
	version, info, err := mcpClientInitialize(ctx, cfg, secret)
	if err != nil {
		return nil, secret, err
	}
	tools, err := mcpClientListTools(ctx, cfg, secret)
	if err != nil {
		return nil, secret, err
	}
	return &mcpHandshakeResult{ProtocolVersion: version, ServerInfo: info, Tools: tools}, secret, nil
}

func mcpResultText(raw json.RawMessage, secret string) (string, bool, error) {
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
			Name string `json:"name"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", false, fmt.Errorf("MCP tools/call result 格式无效")
	}
	parts := make([]string, 0, len(result.Content))
	for _, item := range result.Content {
		if item.Type == "text" {
			if item.Text != "" {
				parts = append(parts, item.Text)
			}
			continue
		}
		kind := strings.TrimSpace(item.Type)
		if kind == "" {
			kind = "unknown"
		}
		parts = append(parts, "["+kind+" 内容已省略]")
	}
	text := mcpSanitize(strings.Join(parts, "\n"), secret, 0)
	if text == "" && result.IsError {
		text = "远端工具返回错误"
	}
	return text, result.IsError, nil
}

func callMCPRemoteTool(ctx context.Context, cfg *MCPServerConfig, rawToolName, rawArgs string) string {
	if cfg == nil {
		return "FAILED: MCP 服务不存在"
	}
	if !cfg.Enabled {
		return "FAILED: MCP 服务未启用"
	}
	argsTrimmed := strings.TrimSpace(rawArgs)
	if argsTrimmed == "" {
		argsTrimmed = "{}"
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(argsTrimmed), &args); err != nil || args == nil {
		return "FAILED: 工具参数必须是 JSON 对象"
	}
	secret, err := openMCPServerSecret(cfg)
	if err != nil {
		return "FAILED: " + mcpSanitize(err.Error(), "", 300)
	}
	if err := validateOutboundURL(cfg.URL, false); err != nil {
		return "FAILED: " + mcpSanitize(err.Error(), secret, 300)
	}
	timeout := time.Duration(clampInt(cfg.TimeoutSeconds, 1, mcpClientMaxTimeout)) * time.Second
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if _, _, err := mcpClientInitialize(runCtx, cfg, secret); err != nil {
		return "FAILED: " + mcpSanitize(err.Error(), secret, 300)
	}
	tools, err := mcpClientListTools(runCtx, cfg, secret)
	if err != nil {
		return "FAILED: " + mcpSanitize(err.Error(), secret, 300)
	}
	found := false
	for _, tool := range tools {
		if tool.Name == rawToolName {
			found = true
			break
		}
	}
	if !found {
		return "FAILED: 远端工具不存在或已下线"
	}
	result, err := mcpClientRPC(runCtx, cfg, secret, "tools/call", map[string]any{
		"name": rawToolName, "arguments": args,
	})
	if err != nil {
		return "FAILED: " + mcpSanitize(err.Error(), secret, 300)
	}
	text, isError, err := mcpResultText(result, secret)
	if err != nil {
		return "FAILED: " + mcpSanitize(err.Error(), secret, 300)
	}
	if isError {
		if text == "" {
			text = "远端工具返回错误"
		}
		return truncateAgentToolResult("FAILED: " + redactSecretText(text))
	}
	return truncateAgentToolResult(redactSecretText(text))
}

func TestMCPServerConfig(id string) (map[string]any, error) {
	cfg, ok := getMCPServerConfig(id)
	if !ok {
		return nil, fmt.Errorf("MCP 服务不存在")
	}
	timeoutSeconds := clampInt(cfg.TimeoutSeconds, 1, mcpClientTestMaxTimeout)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	hs, secret, err := mcpClientHandshake(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("%s", mcpSanitize(err.Error(), secret, 500))
	}
	display := make([]gin.H, 0, len(hs.Tools))
	for i, tool := range hs.Tools {
		if i >= 20 {
			break
		}
		display = append(display, gin.H{
			"name":        tool.Name,
			"description": mcpSanitize(tool.Description, secret, 300),
		})
	}
	return map[string]any{
		"ok":               true,
		"protocol_version": hs.ProtocolVersion,
		"server_info":      hs.ServerInfo,
		"tool_count":       len(hs.Tools),
		"tools":            display,
	}, nil
}
