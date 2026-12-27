// mcp_client_tools.go: MCP Client 远程工具到 Agent 工具契约的桥接。
package core

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func mcpAgentServerPrefix(serverID string) string {
	clean := strings.ToLower(strings.TrimSpace(serverID))
	var b strings.Builder
	for i := 0; i < len(clean) && b.Len() < 6; i++ {
		c := clean[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return "server"
	}
	return b.String()
}

func stableMCPRemoteToolName(serverID, remoteName string, used map[string]bool) string {
	base := "mcp_" + mcpAgentServerPrefix(serverID) + "_" + mcpToolNameHash(remoteName)
	if len(base) > 64 {
		base = base[:64]
	}
	if !used[base] {
		used[base] = true
		return base
	}
	for n := 2; n < 1000; n++ {
		suffix := "_" + strconv.Itoa(n)
		name := base
		if len(name)+len(suffix) > 64 {
			name = name[:64-len(suffix)]
		}
		name += suffix
		if !used[name] {
			used[name] = true
			return name
		}
	}
	return base
}

func mcpToolNameHash(remoteName string) string {
	sum := sha1.Sum([]byte(strings.TrimSpace(remoteName)))
	return hex.EncodeToString(sum[:4])
}

func mcpRemoteToolSchema(schema map[string]any) map[string]any {
	if schema == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	if strings.TrimSpace(asString(schema["type"])) != "object" {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	if props, ok := schema["properties"]; !ok || props == nil {
		cp := make(map[string]any, len(schema)+1)
		for k, v := range schema {
			cp[k] = v
		}
		cp["properties"] = map[string]any{}
		return cp
	}
	return schema
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func mcpRemoteToolDescription(serverName string, tool mcpRemoteTool) string {
	desc := strings.TrimSpace(tool.Description)
	if desc == "" {
		desc = "外部工具 " + tool.Name
	}
	return fmt.Sprintf("[外部 MCP: %s] %s", strings.TrimSpace(serverName), redactSecretText(desc))
}

func mcpRemoteToolIndexValue(serverID, remoteName string) string {
	return mcpRemoteToolPrefix + serverID + ":" + remoteName
}

func parseMCPRemoteToolFeature(feature string) (string, string, bool) {
	rest, ok := strings.CutPrefix(feature, mcpRemoteToolPrefix)
	if !ok {
		return "", "", false
	}
	serverID, remoteName, ok := strings.Cut(rest, ":")
	serverID = strings.TrimSpace(serverID)
	remoteName = strings.TrimSpace(remoteName)
	if !ok || serverID == "" || remoteName == "" {
		return "", "", false
	}
	return serverID, remoteName, true
}

// buildMCPRemoteAgentTools 只为主控用户/会话动态构造外部工具；
// 普通用户与只读身份零感知，且不会把外部工具转暴露到 Relay 的 /mcp。
func buildMCPRemoteAgentTools(userID string, used map[string]bool) ([]map[string]any, map[string]string, []agentTool) {
	if !privilegedUser(userID) {
		return nil, nil, nil
	}
	servers := listMCPServersInternal()
	defs := make([]map[string]any, 0)
	index := map[string]string{}
	names := make([]agentTool, 0)
	for _, cfg := range servers {
		if cfg == nil || !cfg.Enabled {
			continue
		}
		timeout := time.Duration(clampInt(cfg.TimeoutSeconds, 1, mcpClientMaxTimeout)) * time.Second
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		hs, _, err := mcpClientHandshake(ctx, cfg)
		cancel()
		if err != nil {
			GetMyLog().Warn("外部 MCP 服务 %s 工具发现失败: %s", cfg.ID, mcpSanitize(err.Error(), "", 300))
			continue
		}
		for _, tool := range hs.Tools {
			if strings.TrimSpace(tool.Name) == "" {
				continue
			}
			toolName := stableMCPRemoteToolName(cfg.ID, tool.Name, used)
			feature := mcpRemoteToolIndexValue(cfg.ID, tool.Name)
			defs = append(defs, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        toolName,
					"description": mcpRemoteToolDescription(cfg.Name, tool),
					"parameters":  mcpRemoteToolSchema(tool.InputSchema),
				},
			})
			index[toolName] = feature
			names = append(names, agentTool{Name: toolName, Feature: feature})
		}
	}
	return defs, index, names
}

func runMCPRemoteAgentTool(ctx context.Context, feature, rawArgs, userID, convID string) string {
	appID := appIDForConversation(convID)
	serverID, remoteName, ok := parseMCPRemoteToolFeature(feature)
	if !ok {
		return "FAILED: 外部 MCP 工具标识无效"
	}
	if !privilegedUser(userID) {
		RecordAuditApp(appID, userID, "mcp.client.call", serverID+":"+remoteName, auditArgsSummary(rawArgs), "拒绝: 无权限")
		return "FAILED: 无权限使用外部 MCP 工具"
	}
	cfg, found := getMCPServerConfig(serverID)
	if !found || cfg == nil {
		RecordAuditApp(appID, userID, "mcp.client.call", serverID+":"+remoteName, auditArgsSummary(rawArgs), "失败: 服务不存在")
		return "FAILED: MCP 服务不存在"
	}
	if !cfg.Enabled {
		RecordAuditApp(appID, userID, "mcp.client.call", serverID+":"+remoteName, auditArgsSummary(rawArgs), "失败: 服务未启用")
		return "FAILED: MCP 服务未启用"
	}
	out := callMCPRemoteTool(ctx, cfg, remoteName, rawArgs)
	result := "成功"
	if strings.HasPrefix(out, "FAILED:") {
		result = "失败: " + mcpSanitize(strings.TrimSpace(strings.TrimPrefix(out, "FAILED:")), "", 200)
	}
	RecordAuditApp(appID, userID, "mcp.client.call", serverID+":"+remoteName, auditArgsSummary(rawArgs), result)
	return out
}
