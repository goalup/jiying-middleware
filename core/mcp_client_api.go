// mcp_client_api.go: MCP Client 控制台 API：注册、表单、保存、删除与测试。
package core

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

func registerMCPClientAPI() {
	g := Server.Group("/jiying/api/mcp", requireLogin)
	g.GET("/servers", requireRole(RoleMaster), requireConsoleSession, func(c *gin.Context) {
		jiyingJSON(c, gin.H{"servers": ListMCPServerViews()})
	})
	g.POST("/servers", requireRole(RoleMaster), requireConsoleSession, mcpClientAPISave)
	g.POST("/servers/delete", requireRole(RoleMaster), requireConsoleSession, mcpClientAPIDelete)
	g.POST("/servers/test", requireRole(RoleMaster), requireConsoleSession, mcpClientAPITest)
}

func parseMCPBoolForm(c *gin.Context, field string, def bool) (bool, error) {
	raw, ok := c.GetPostForm(field)
	if !ok {
		return def, nil
	}
	raw = strings.ToLower(strings.TrimSpace(raw))
	switch raw {
	case "1", "true", "on", "yes":
		return true, nil
	case "0", "false", "off", "no", "":
		return false, nil
	default:
		return false, fmt.Errorf("%s 必须是布尔值", field)
	}
}

func mcpClientAPIFormSeconds(c *gin.Context, requiredForCreate bool) (*int, error) {
	raw, ok := c.GetPostForm("timeout_seconds")
	if !ok || strings.TrimSpace(raw) == "" {
		if requiredForCreate {
			v := mcpClientDefaultTimeout
			return &v, nil
		}
		return nil, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("timeout_seconds 必须是整数")
	}
	return &n, nil
}

func mcpClientAPISave(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	enabled, err := parseMCPBoolForm(c, "enabled", true)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	secret := c.PostForm("auth_secret")
	clearSecret := strings.EqualFold(strings.TrimSpace(c.PostForm("clear_secret")), "true") ||
		strings.EqualFold(strings.TrimSpace(c.PostForm("clear_secret")), "1") ||
		strings.TrimSpace(secret) == "-"
	if id == "" {
		timeout, err := mcpClientAPIFormSeconds(c, true)
		if err != nil {
			jiyingErr(c, err.Error())
			return
		}
		input := MCPServerConfig{
			Name:           c.PostForm("name"),
			URL:            c.PostForm("url"),
			AuthType:       c.PostForm("auth_type"),
			AuthHeader:     c.PostForm("auth_header"),
			AuthSecret:     secret,
			Enabled:        enabled,
			TimeoutSeconds: *timeout,
		}
		if clearSecret {
			input.AuthSecret = ""
		}
		item, err := CreateMCPServerConfig(input)
		if err != nil {
			RecordAudit(consoleUser(c), "mcp.server.save", "", input.Name, "失败: "+redactSecretText(err.Error()))
			jiyingErr(c, redactSecretText(err.Error()))
			return
		}
		RecordAudit(consoleUser(c), "mcp.server.save", item.ID,
			fmt.Sprintf("创建 %s auth_type=%s enabled=%t", item.Name, item.AuthType, item.Enabled), "成功")
		jiyingJSON(c, gin.H{"server": item.view()})
		return
	}
	patch := mcpServerPatch{}
	if v, ok := c.GetPostForm("name"); ok {
		patch.Name = &v
	}
	if v, ok := c.GetPostForm("url"); ok {
		patch.URL = &v
	}
	if v, ok := c.GetPostForm("auth_type"); ok {
		patch.AuthType = &v
	}
	if v, ok := c.GetPostForm("auth_header"); ok {
		patch.AuthHeader = &v
	}
	if v, ok := c.GetPostForm("enabled"); ok {
		parsed, err := parseMCPBoolForm(c, "enabled", true)
		if err != nil {
			jiyingErr(c, err.Error())
			return
		}
		_ = v
		patch.Enabled = &parsed
	}
	timeout, err := mcpClientAPIFormSeconds(c, false)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	patch.TimeoutSeconds = timeout
	item, err := UpdateMCPServerConfig(id, patch, secret, clearSecret)
	if err != nil {
		RecordAudit(consoleUser(c), "mcp.server.save", id, "", "失败: "+redactSecretText(err.Error()))
		jiyingErr(c, redactSecretText(err.Error()))
		return
	}
	RecordAudit(consoleUser(c), "mcp.server.save", item.ID,
		fmt.Sprintf("更新 %s auth_type=%s enabled=%t", item.Name, item.AuthType, item.Enabled), "成功")
	jiyingJSON(c, gin.H{"server": item.view()})
}

func mcpClientAPIDelete(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	if err := DeleteMCPServerConfig(id); err != nil {
		RecordAudit(consoleUser(c), "mcp.server.delete", id, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "mcp.server.delete", id, "", "成功")
	jiyingJSON(c, "ok")
}

func mcpClientAPITest(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	result, err := TestMCPServerConfig(id)
	if err != nil {
		RecordAudit(consoleUser(c), "mcp.server.test", id, "", "失败: "+redactSecretText(err.Error()))
		jiyingErr(c, redactSecretText(err.Error()))
		return
	}
	RecordAudit(consoleUser(c), "mcp.server.test", id, fmt.Sprintf("tools=%d", result["tool_count"]), "成功")
	jiyingJSON(c, result)
}

// mcpAgentServerPrefix 返回工具名中的服务短标识；ID 由服务端生成且安全，
// 这里仍归一化为小写字母数字，避免任何异常值进入 function name。
