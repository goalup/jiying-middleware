// agent.go: Agent 配置、模型列表、工具定义与应用级覆盖设置。
package core

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// AgentConfig 是 OpenAI 兼容的对话模型配置；密钥单独加密存储。
type AgentConfig struct {
	Enabled    bool     `json:"enabled"`
	BaseURL    string   `json:"base_url"`
	APIKey     string   `json:"api_key,omitempty"`
	Model      string   `json:"model"`
	Fallback   []string `json:"fallback_models,omitempty"`
	System     string   `json:"system"`
	MaxTurns   int      `json:"max_turns"`
	MaxHistory int      `json:"max_history"`
	// MaxContextBytes 限制单次请求组装后的上下文总量（含系统提示与当前输入）。
	MaxContextBytes int `json:"max_context_bytes"`
	// MaxTools 限制单次运行实际执行的工具调用总数。
	MaxTools int `json:"max_tools"`
	// TimeoutSeconds 是单次模型请求的超时时间；0 表示使用默认值。
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
	// AppSystems 按应用覆盖系统提示；未配置或为空时使用全局 System。
	AppSystems map[string]string `json:"app_systems,omitempty"`
	// Temperature 是采样温度；0 表示不显式传给上游。
	Temperature float64 `json:"temperature,omitempty"`
	// AppOverrides 按应用覆盖模型、轮次与温度，未配置的字段继承全局值。
	AppOverrides map[string]AppAgentOverride `json:"app_overrides,omitempty"`
}

// AppAgentOverride 描述单个应用对 Agent 运行参数的覆盖。
type AppAgentOverride struct {
	Model       string  `json:"model,omitempty"`
	MaxTurns    int     `json:"max_turns,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
}

const agentConfigKey = "agent_config"

const (
	agentMinTurns        = 1
	agentMaxTurns        = 12
	agentMinHistory      = 1
	agentMaxHistory      = 50
	agentMinContextBytes = 32 * 1024
	agentMaxContextBytes = 1024 * 1024
	agentDefaultContext  = 128 * 1024
	agentMinTools        = 1
	agentMaxTools        = 32
	agentDefaultTools    = 8
	agentMinTimeout      = 30
	agentMaxTimeout      = 600
	agentDefaultTimeout  = 150
	agentToolResultCap   = 12 * 1024
	// agentToolResultTotalCap 限制单次运行回灌给模型的全部工具结果总量。
	agentToolResultTotalCap = 64 * 1024
	agentMaxPromptRunes     = 8000
)

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func normalizeAgentLimits(cfg *AgentConfig) {
	if cfg.MaxTurns == 0 {
		cfg.MaxTurns = 6
	}
	if cfg.MaxHistory == 0 {
		cfg.MaxHistory = 12
	}
	if cfg.MaxContextBytes == 0 {
		cfg.MaxContextBytes = agentDefaultContext
	}
	if cfg.MaxTools == 0 {
		cfg.MaxTools = agentDefaultTools
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = agentDefaultTimeout
	}
	cfg.MaxTurns = clampInt(cfg.MaxTurns, agentMinTurns, agentMaxTurns)
	cfg.MaxHistory = clampInt(cfg.MaxHistory, agentMinHistory, agentMaxHistory)
	cfg.MaxContextBytes = clampInt(cfg.MaxContextBytes, agentMinContextBytes, agentMaxContextBytes)
	cfg.MaxTools = clampInt(cfg.MaxTools, agentMinTools, agentMaxTools)
	cfg.TimeoutSeconds = clampInt(cfg.TimeoutSeconds, agentMinTimeout, agentMaxTimeout)
}

func LoadAgentConfig() AgentConfig {
	cfg := AgentConfig{Model: "gpt-4o-mini", MaxTurns: 6, MaxHistory: 12, MaxContextBytes: agentDefaultContext, MaxTools: agentDefaultTools, TimeoutSeconds: agentDefaultTimeout}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("USER_LLM_BASE_URL")), "/")
	cfg.APIKey = strings.TrimSpace(os.Getenv("USER_LLM_API_KEY"))
	if m := strings.TrimSpace(os.Getenv("USER_LLM_MODEL")); m != "" {
		cfg.Model = m
	}
	cfg.Fallback = parseModelList(os.Getenv("USER_LLM_FALLBACK_MODELS"))
	if stored, ok := cachedStoredAgentConfig(); ok {
		overlayStoredAgentConfig(&cfg, stored)
	}
	normalizeAgentLimits(&cfg)
	return cfg
}

func cachedStoredAgentConfig() (AgentConfig, bool) {
	if BucketApp == nil {
		return AgentConfig{}, false
	}
	raw := BucketApp.GetString(agentConfigKey)
	if raw == "" {
		return AgentConfig{}, false
	}
	bucket := bucketName()
	if stored, ok := agentStoredCache.lookup(bucket, raw); ok {
		return cloneAgentConfig(stored), true
	}
	var stored AgentConfig
	if json.Unmarshal([]byte(raw), &stored) != nil {
		return AgentConfig{}, false
	}
	stored.APIKey = openSecret(stored.APIKey)
	agentStoredCache.store(bucket, raw, cloneAgentConfig(stored))
	return cloneAgentConfig(stored), true
}

func overlayStoredAgentConfig(cfg *AgentConfig, stored AgentConfig) {
	if stored.BaseURL != "" {
		cfg.BaseURL = stored.BaseURL
	}
	if stored.Model != "" {
		cfg.Model = stored.Model
	}
	if stored.System != "" {
		cfg.System = stored.System
	}
	if len(stored.AppSystems) > 0 {
		cfg.AppSystems = make(map[string]string, len(stored.AppSystems))
		for id, prompt := range stored.AppSystems {
			if id = strings.TrimSpace(id); id != "" {
				cfg.AppSystems[id] = prompt
			}
		}
	}
	cfg.Temperature = normalizeTemperature(stored.Temperature)
	if len(stored.AppOverrides) > 0 {
		cfg.AppOverrides = make(map[string]AppAgentOverride, len(stored.AppOverrides))
		for id, ov := range stored.AppOverrides {
			if id = strings.TrimSpace(id); id != "" {
				ov.Model = strings.TrimSpace(ov.Model)
				ov.MaxTurns = clampInt(ov.MaxTurns, 0, agentMaxTurns)
				ov.Temperature = normalizeTemperature(ov.Temperature)
				cfg.AppOverrides[id] = ov
			}
		}
	}
	cfg.Fallback = stored.Fallback
	if stored.MaxTurns > 0 {
		cfg.MaxTurns = stored.MaxTurns
	}
	if stored.MaxHistory > 0 {
		cfg.MaxHistory = stored.MaxHistory
	}
	if stored.MaxContextBytes > 0 {
		cfg.MaxContextBytes = stored.MaxContextBytes
	}
	if stored.MaxTools > 0 {
		cfg.MaxTools = stored.MaxTools
	}
	if stored.TimeoutSeconds > 0 {
		cfg.TimeoutSeconds = stored.TimeoutSeconds
	}
	cfg.Enabled = stored.Enabled
	if stored.APIKey != "" {
		cfg.APIKey = stored.APIKey
	}
}

func SaveAgentConfig(cfg AgentConfig) {
	normalizeAgentLimits(&cfg)
	if BucketApp == nil {
		return
	}
	stored := cfg
	sealed, err := sealSecret(cfg.APIKey)
	if err != nil {
		GetMyLog().Error("模型密钥加密失败，已取消保存: %v", err)
		return
	}
	stored.APIKey = sealed
	raw, _ := json.Marshal(stored)
	BucketApp.Set(agentConfigKey, string(raw))
}

func (c AgentConfig) ready() bool {
	return c.Enabled && c.BaseURL != "" && c.APIKey != "" && c.Model != ""
}

// agentRunTimeout 为一次 Agent 运行预留总预算：至少覆盖单次模型请求的
// 配置超时并留出工具执行时间，同时保留原有 240 秒下限。
func agentRunTimeout(cfg AgentConfig) time.Duration {
	per := time.Duration(clampInt(cfg.TimeoutSeconds, agentMinTimeout, agentMaxTimeout)+60) * time.Second
	if per < 240*time.Second {
		return 240 * time.Second
	}
	return per
}

func normalizeTemperature(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 2 {
		return 2
	}
	return v
}

// ForApp 返回应用级运行参数：模型、轮次与温度按应用覆盖，其余字段继承全局。
func (c AgentConfig) ForApp(appID string) AgentConfig {
	appID = strings.TrimSpace(appID)
	if appID == "" || len(c.AppOverrides) == 0 {
		return c
	}
	ov, ok := c.AppOverrides[appID]
	if !ok {
		return c
	}
	if ov.Model != "" {
		c.Model = ov.Model
	}
	if ov.MaxTurns > 0 {
		c.MaxTurns = clampInt(ov.MaxTurns, agentMinTurns, agentMaxTurns)
	}
	if ov.Temperature > 0 {
		c.Temperature = ov.Temperature
	}
	return c
}

// SetAppOverride 写入或清除应用级运行参数；空值表示恢复继承全局配置。
func SetAppOverride(appID string, ov AppAgentOverride) error {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return fmt.Errorf("缺少应用 ID")
	}
	ov.Model = strings.TrimSpace(ov.Model)
	if len(ov.Model) > 200 {
		return fmt.Errorf("模型名过长")
	}
	ov.MaxTurns = clampInt(ov.MaxTurns, 0, agentMaxTurns)
	ov.Temperature = normalizeTemperature(ov.Temperature)
	cfg := LoadAgentConfig()
	if ov.Model == "" && ov.MaxTurns == 0 && ov.Temperature == 0 {
		if cfg.AppOverrides != nil {
			delete(cfg.AppOverrides, appID)
		}
	} else {
		if cfg.AppOverrides == nil {
			cfg.AppOverrides = map[string]AppAgentOverride{}
		}
		cfg.AppOverrides[appID] = ov
	}
	SaveAgentConfig(cfg)
	return nil
}

// SystemForApp 返回指定应用的系统提示；未配置应用级提示时回退全局提示。
func (c AgentConfig) SystemForApp(appID string) string {
	appID = strings.TrimSpace(appID)
	if appID != "" {
		if prompt, ok := c.AppSystems[appID]; ok && strings.TrimSpace(prompt) != "" {
			return prompt
		}
	}
	return c.System
}

// SetAppSystem 写入或清除应用级系统提示；空字符串表示恢复继承全局提示。
func SetAppSystem(appID, prompt string) error {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return fmt.Errorf("缺少应用 ID")
	}
	prompt = strings.TrimSpace(prompt)
	if len(prompt) > 20000 {
		return fmt.Errorf("系统提示过长，最多 20000 字符")
	}
	cfg := LoadAgentConfig()
	if cfg.AppSystems == nil {
		cfg.AppSystems = map[string]string{}
	}
	if prompt == "" {
		delete(cfg.AppSystems, appID)
	} else {
		cfg.AppSystems[appID] = prompt
	}
	SaveAgentConfig(cfg)
	return nil
}

// parseModelList 解析逗号、分号或换行分隔的模型列表，去空去重并保持顺序。
func parseModelList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case ',', ';', '\n', '\r', '，', '；', '、':
			return true
		}
		return false
	})
	out := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// candidateModels 返回主模型加后备模型的去重顺序列表，主模型始终优先。
func candidateModels(cfg AgentConfig) []string {
	out := make([]string, 0, len(cfg.Fallback)+1)
	seen := map[string]bool{}
	primary := strings.TrimSpace(cfg.Model)
	if primary != "" {
		seen[primary] = true
		out = append(out, primary)
	}
	for _, m := range cfg.Fallback {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

// agentTool 把功能映射成模型可调用的工具。
type agentTool struct {
	Name    string
	Feature string
}

// agentToolName 用功能名哈希生成稳定工具名，避免增删插件导致编号漂移。
func agentToolName(feature string) string {
	sum := sha1.Sum([]byte(strings.TrimSpace(feature)))
	return "tool_" + hex.EncodeToString(sum[:5])
}

// buildAgentTools 为已启用且当前用户有权执行的功能生成工具定义与反查表。
func buildAgentTools(userID string) ([]map[string]any, map[string]string, []agentTool) {
	return buildAgentToolsForApp(userID, CurrentAppConfig().AppID)
}

// buildAgentToolsForApp 按会话所属应用生成工具定义，避免把未授权插件暴露给模型。
func buildAgentToolsForApp(userID, appID string) ([]map[string]any, map[string]string, []agentTool) {
	defs := make([]map[string]any, 0)
	index := map[string]string{}
	names := make([]agentTool, 0)
	contracts := BuildToolContractsForApp(userID, appID)
	contracts = append(contracts, dingTalkToolContracts(userID, appID)...)
	for _, c := range contracts {
		index[c.Tool] = c.Feature
		names = append(names, agentTool{Name: c.Tool, Feature: c.Feature})
		defs = append(defs, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        c.Tool,
				"description": c.Description,
				"parameters":  c.Schema,
			},
		})
	}
	used := make(map[string]bool, len(index)+1)
	used[askChoiceTool] = true
	for name := range index {
		used[name] = true
	}
	remoteDefs, remoteIndex, remoteNames := buildMCPRemoteAgentTools(userID, used)
	defs = append(defs, remoteDefs...)
	for name, feature := range remoteIndex {
		index[name] = feature
	}
	names = append(names, remoteNames...)
	defs = append(defs, askChoiceToolDef())
	return defs, index, names
}

// askChoiceTool 是内置工具名，用于向用户发送单选集卡片并挂起后续回答。
const askChoiceTool = "ask_choice"

func askChoiceToolDef() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        askChoiceTool,
			"description": "向当前会话发送单选集卡片，请用户从 2~20 个选项中选一个。调用后直接结束本轮回复，用户的选择会作为新消息继续对话。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"question": map[string]any{"type": "string", "description": "卡片正文，1~5000 字符"},
					"options": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id":    map[string]any{"type": "string", "description": "选项 ID，1~64 位字母/数字/-/_"},
								"label": map[string]any{"type": "string", "description": "展示文本，1~200 字符且不含换行"},
							},
							"required": []string{"id", "label"},
						},
					},
				},
				"required": []string{"question", "options"},
			},
		},
	}
}
