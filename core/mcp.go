// mcp.go: MCP Server 入口、授权工具列表与工具调用分发。
package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	mcpMaxBodyBytes     = 1 << 20
	mcpLatestVersion    = "2025-03-26"
	mcpLegacyVersion    = "2024-11-05"
	mcpServerName       = "jiying-relay"
	mcpServerVersion    = "1.0.0"
	mcpErrorInvalidJSON = -32700
	mcpErrorInvalidReq  = -32600
	mcpErrorNoMethod    = -32601
	mcpErrorBadParams   = -32602
	mcpErrorForbidden   = -32003
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

func registerMCPAPI() {
	// 接入方法统一落到同一处理器，非 POST 返回 405 + Allow: POST。
	Server.Any("/mcp", mcpHandler)
}

func mcpHandler(c *gin.Context) {
	if c.Request.Method != http.MethodPost {
		c.Header("Allow", http.MethodPost)
		c.JSON(http.StatusMethodNotAllowed, gin.H{"code": http.StatusMethodNotAllowed, "message": "仅支持 POST"})
		return
	}
	// 先完成鉴权，未登录请求即使格式有误也不返回协议细节。
	if authenticateAPIKey(c) {
		if c.IsAborted() {
			return
		}
	} else if !CheckCookie(c) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": http.StatusUnauthorized, "message": "请先登录"})
		return
	}
	if mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type")); err != nil || mediaType != "application/json" {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"code": http.StatusUnsupportedMediaType, "message": "Content-Type 必须为 application/json"})
		return
	}
	if c.Request.ContentLength > mcpMaxBodyBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"code": http.StatusRequestEntityTooLarge, "message": "请求体过大"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, mcpMaxBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"code": http.StatusRequestEntityTooLarge, "message": "请求体过大"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "message": "请求体读取失败"})
		return
	}

	writeRPCError := func(status int, id json.RawMessage, code int, message string) {
		c.JSON(status, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &jsonRPCError{Code: code, Message: message},
		})
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] == '[' {
		writeRPCError(http.StatusOK, nil, mcpErrorInvalidReq, "仅支持单个 JSON-RPC 请求对象")
		return
	}
	var req jsonRPCRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		writeRPCError(http.StatusOK, nil, mcpErrorInvalidJSON, "JSON 解析失败")
		return
	}
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		writeRPCError(http.StatusOK, req.ID, mcpErrorInvalidReq, "无效的 JSON-RPC 请求")
		return
	}

	// 通知没有 id（字段缺省）：处理完成后返回 202 空体，不写 JSON-RPC 响应。
	// 显式 id:null 仍视为请求，响应保留 null id。
	if len(bytes.TrimSpace(req.ID)) == 0 {
		c.Status(http.StatusAccepted)
		return
	}

	switch req.Method {
	case "initialize":
		version := mcpLatestVersion
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if err := json.Unmarshal(req.Params, &params); err == nil {
			if params.ProtocolVersion == mcpLatestVersion || params.ProtocolVersion == mcpLegacyVersion {
				version = params.ProtocolVersion
			}
		}
		mcpWriteResult(c, req.ID, gin.H{
			"protocolVersion": version,
			"capabilities":    gin.H{"tools": gin.H{}},
			"serverInfo":      gin.H{"name": mcpServerName, "version": mcpServerVersion},
			"instructions":    "执行走 Relay 队列，工具调用需要 ops/master 权限。",
		})
	case "ping":
		mcpWriteResult(c, req.ID, gin.H{})
	case "tools/list":
		mcpWriteResult(c, req.ID, mcpListTools(c))
	case "tools/call":
		mcpHandleToolCall(c, req, writeRPCError)
	default:
		writeRPCError(http.StatusOK, req.ID, mcpErrorNoMethod, "未知方法")
	}
}

func mcpWriteResult(c *gin.Context, id json.RawMessage, result any) {
	c.JSON(http.StatusOK, jsonRPCResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func mcpListTools(c *gin.Context) gin.H {
	contracts := mcpToolContracts(c)
	sort.SliceStable(contracts, func(i, j int) bool { return contracts[i].Tool < contracts[j].Tool })
	tools := make([]gin.H, 0, len(contracts))
	for _, contract := range contracts {
		desc := contract.Description
		if !strings.Contains(desc, contract.Feature) || !strings.Contains(desc, "类型") {
			desc = "执行中间件功能「" + contract.Feature + "」（类型 " + mcpFeatureKind(contract.Feature) + "）"
		}
		tools = append(tools, gin.H{
			"name":        contract.Tool,
			"description": desc,
			"inputSchema": contract.Schema,
		})
	}
	return gin.H{"tools": tools}
}

// mcpToolContracts 复用 Agent 工具契约，列表与调用统一使用 consoleUser 身份。
func mcpToolContracts(c *gin.Context) []ToolContract {
	return BuildToolContractsForApp(consoleUser(c), CurrentAppConfig().AppID)
}

func mcpFeatureKind(feature string) string {
	for _, item := range ListFeatureItems() {
		if item != nil && item.Name == feature {
			return item.Kind
		}
	}
	return "unknown"
}

func mcpHandleToolCall(c *gin.Context, req jsonRPCRequest, writeError func(int, json.RawMessage, int, string)) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if len(bytes.TrimSpace(req.Params)) == 0 {
		writeError(http.StatusOK, req.ID, mcpErrorBadParams, "tools/call 需要 name 与 arguments")
		return
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" || strings.TrimSpace(params.Name) == "" {
		writeError(http.StatusOK, req.ID, mcpErrorBadParams, "tools/call 需要 name 与 arguments")
		return
	}
	if !requestHasRole(c, RoleOps) {
		writeError(http.StatusOK, req.ID, mcpErrorForbidden, "只读身份不能调用工具")
		return
	}
	contract, ok := mcpFindToolContract(c, params.Name)
	if !ok {
		writeError(http.StatusOK, req.ID, mcpErrorBadParams, "未知工具")
		return
	}

	arguments := bytes.TrimSpace(params.Arguments)
	if len(arguments) == 0 {
		arguments = []byte("{}")
	}
	var argObj map[string]any
	if err := json.Unmarshal(arguments, &argObj); err != nil || argObj == nil {
		writeError(http.StatusOK, req.ID, mcpErrorBadParams, "arguments 必须为对象")
		return
	}
	paramsList := contract.Params
	args := buildArgsForTool(string(arguments), paramsList)
	userID := consoleUser(c)
	appID := CurrentAppConfig().AppID
	task, err := EnqueueTask(Task{
		Feature: contract.Feature,
		Args:    args,
		UserID:  userID,
		AppID:   appID,
		Source:  "mcp",
		Silent:  true,
	})
	if err != nil {
		reason := redactSecretText(err.Error())
		RecordAudit(userID, "mcp.tool", contract.Feature, auditArgsSummary(string(arguments)), "失败: "+reason)
		mcpWriteResult(c, req.ID, mcpToolResult("执行被拒绝: "+reason, true))
		return
	}

	done := WaitForTaskDoneContext(c.Request.Context(), task.ID, taskRunTimeout+10*time.Second)
	if done == nil {
		RecordAudit(userID, "mcp.tool", contract.Feature, auditArgsSummary(string(arguments)), "失败: 执行超时")
		mcpWriteResult(c, req.ID, mcpToolResult("执行超时", true))
		return
	}
	if done.Status != taskDone {
		if done.Status == taskCanceled {
			RecordAudit(userID, "mcp.tool", contract.Feature, auditArgsSummary(string(arguments)), "失败: 已取消")
			mcpWriteResult(c, req.ID, mcpToolResult("已取消", true))
			return
		}
		reason := done.Result
		if reason == "" {
			reason = done.Error
		}
		if done.ErrorCode == "EXECUTION_TIMEOUT" || strings.Contains(strings.ToLower(reason), "deadline exceeded") {
			reason = "执行超时"
		}
		if reason == "" {
			reason = done.Status
		}
		reason = redactSecretText(reason)
		RecordAudit(userID, "mcp.tool", contract.Feature, auditArgsSummary(string(arguments)), "失败: "+reason)
		mcpWriteResult(c, req.ID, mcpToolResult(reason, true))
		return
	}
	RecordAudit(userID, "mcp.tool", contract.Feature, auditArgsSummary(string(arguments)), "成功")
	mcpWriteResult(c, req.ID, mcpToolResult(truncateAgentToolResult(redactSecretText(done.Result)), false))
}

func mcpFindToolContract(c *gin.Context, name string) (ToolContract, bool) {
	contracts := mcpToolContracts(c)
	sort.SliceStable(contracts, func(i, j int) bool { return contracts[i].Feature < contracts[j].Feature })
	for _, contract := range contracts {
		if contract.Tool == name {
			return contract, true
		}
	}
	return ToolContract{}, false
}

func mcpToolResult(text string, isError bool) gin.H {
	return gin.H{
		"content": []gin.H{{"type": "text", "text": text}},
		"isError": isError,
	}
}
