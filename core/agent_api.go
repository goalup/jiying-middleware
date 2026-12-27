// agent_api.go: Agent 配置管理 API 与工具结果截断辅助。
package core

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

func registerAgentAPI() {
	g := Server.Group("/jiying/api", requireLogin)
	g.GET("/agent/config", requireRole(RoleMaster), func(c *gin.Context) {
		cfg := LoadAgentConfig()
		jiyingJSON(c, gin.H{
			"enabled":           cfg.Enabled,
			"base_url":          maskURL(cfg.BaseURL),
			"model":             cfg.Model,
			"fallback_models":   cfg.Fallback,
			"system":            cfg.System,
			"app_systems":       cfg.AppSystems,
			"temperature":       cfg.Temperature,
			"app_overrides":     cfg.AppOverrides,
			"max_turns":         cfg.MaxTurns,
			"max_history":       cfg.MaxHistory,
			"max_context_bytes": cfg.MaxContextBytes,
			"max_context_kb":    cfg.MaxContextBytes / 1024,
			"max_tools":         cfg.MaxTools,
			"timeout_seconds":   cfg.TimeoutSeconds,
			"has_key":           cfg.APIKey != "",
		})
	})
	g.POST("/agent/config", requireRole(RoleMaster), requireConsoleSession, func(c *gin.Context) {
		cfg := LoadAgentConfig()
		cfg.Enabled = c.PostForm("enabled") == "true" || c.PostForm("enabled") == "1"
		// 掩码值（如 http://********）表示前端未修改，不能当作真实地址落库。
		if v := strings.TrimRight(strings.TrimSpace(c.PostForm("base_url")), "/"); v != "" && !maskedSentinel(v) {
			if err := validateOutboundURL(v, false); err != nil {
				jiyingErr(c, err.Error())
				return
			}
			cfg.BaseURL = v
		}
		if v := strings.TrimSpace(c.PostForm("model")); v != "" {
			cfg.Model = v
		}
		if raw, ok := c.GetPostForm("fallback_models"); ok {
			cfg.Fallback = parseModelList(raw)
		}
		cfg.System = c.PostForm("system")
		if v := strings.TrimSpace(c.PostForm("temperature")); v != "" {
			var temp float64
			if _, err := fmt.Sscan(v, &temp); err == nil {
				cfg.Temperature = normalizeTemperature(temp)
			}
		}
		if v := strings.TrimSpace(c.PostForm("api_key")); v != "" && v != "****" {
			cfg.APIKey = v
		}
		if v := c.PostForm("max_turns"); v != "" {
			fmt.Sscan(v, &cfg.MaxTurns)
		}
		if v := c.PostForm("max_history"); v != "" {
			fmt.Sscan(v, &cfg.MaxHistory)
		}
		if v := strings.TrimSpace(c.PostForm("max_context_kb")); v != "" {
			var kb int
			if _, err := fmt.Sscan(v, &kb); err == nil {
				cfg.MaxContextBytes = kb * 1024
			}
		}
		if v := strings.TrimSpace(c.PostForm("max_context_bytes")); v != "" {
			var raw int
			if _, err := fmt.Sscan(v, &raw); err == nil {
				cfg.MaxContextBytes = raw
			}
		}
		if v := c.PostForm("max_tools"); v != "" {
			fmt.Sscan(v, &cfg.MaxTools)
		}
		if v := strings.TrimSpace(c.PostForm("timeout_seconds")); v != "" {
			var timeout int
			if _, err := fmt.Sscan(v, &timeout); err == nil {
				cfg.TimeoutSeconds = timeout
			}
		}
		normalizeAgentLimits(&cfg)
		if cfg.BaseURL != "" {
			if err := validateOutboundURL(cfg.BaseURL, false); err != nil {
				jiyingErr(c, err.Error())
				return
			}
		}
		SaveAgentConfig(cfg)
		RecordAudit(consoleUser(c), "agent.config", cfg.Model, fmt.Sprintf("enabled=%v", cfg.Enabled), "成功")
		jiyingJSON(c, "ok")
	})
	g.POST("/agent/app-system", requireRole(RoleMaster), requireConsoleSession, func(c *gin.Context) {
		appID := strings.TrimSpace(c.PostForm("app_id"))
		prompt := c.PostForm("system")
		if err := SetAppSystem(appID, prompt); err != nil {
			jiyingErr(c, err.Error())
			return
		}
		RecordAudit(consoleUser(c), "agent.app_system", appID, fmt.Sprintf("%d 字符", len([]rune(strings.TrimSpace(prompt)))), "成功")
		jiyingJSON(c, "ok")
	})
	g.POST("/agent/app-override", requireRole(RoleMaster), requireConsoleSession, func(c *gin.Context) {
		appID := strings.TrimSpace(c.PostForm("app_id"))
		var ov AppAgentOverride
		ov.Model = c.PostForm("model")
		if v := strings.TrimSpace(c.PostForm("max_turns")); v != "" {
			fmt.Sscan(v, &ov.MaxTurns)
		}
		if v := strings.TrimSpace(c.PostForm("temperature")); v != "" {
			fmt.Sscan(v, &ov.Temperature)
		}
		if err := SetAppOverride(appID, ov); err != nil {
			jiyingErr(c, err.Error())
			return
		}
		RecordAudit(consoleUser(c), "agent.app_override", appID, fmt.Sprintf("model=%s", ov.Model), "成功")
		jiyingJSON(c, "ok")
	})
	g.GET("/agent/tools", requireRole(RoleOps), func(c *gin.Context) {
		jiyingJSON(c, BuildToolContracts(consoleUser(c)))
	})
	g.POST("/agent/run", requireRole(RoleOps), func(c *gin.Context) {
		convID := strings.TrimSpace(c.PostForm("conversation_id"))
		prompt := strings.TrimSpace(c.PostForm("prompt"))
		if prompt == "" {
			jiyingErr(c, "缺少内容")
			return
		}
		if c.PostForm("reset") == "true" {
			resetAgentHistory(convID)
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 120*time.Second)
		defer cancel()
		out, err := RunAgent(ctx, convID, consoleUser(c), prompt, 0)
		if err != nil {
			RecordAudit(consoleUser(c), "agent.run", convID, auditArgsSummary(prompt), "失败: "+err.Error())
			jiyingErr(c, err.Error())
			return
		}
		RecordAudit(consoleUser(c), "agent.run", convID, auditArgsSummary(prompt), "成功")
		jiyingJSON(c, out)
	})
}

// truncateAgentToolResult 限制回灌给模型的工具结果大小，避免超长输出挤占上下文。
func truncateAgentToolResult(s string) string {
	if len(s) <= agentToolResultCap {
		return s
	}
	cut := agentToolResultCap
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n...[结果已截断]"
}
