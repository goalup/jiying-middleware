package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

const (
	mcpClientBucketKey       = "jiying_mcp_servers"
	mcpClientDefaultTimeout  = 15
	mcpClientMaxTimeout      = 60
	mcpClientTestMaxTimeout  = 20
	mcpClientMaxResponse     = 2 << 20
	mcpClientMaxListPages    = 20
	mcpClientMaxTools        = 200
	mcpRemoteToolPrefix      = "mcp_remote:"
	mcpClientMaxSecretLength = 8192
)

// MCPServerConfig 是外部 MCP Server 的持久化配置；AuthSecret 只以密文落盘。
type MCPServerConfig struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	URL            string `json:"url"`
	AuthType       string `json:"auth_type"`
	AuthHeader     string `json:"auth_header,omitempty"`
	AuthSecret     string `json:"auth_secret,omitempty"`
	Enabled        bool   `json:"enabled"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type mcpServerPatch struct {
	Name           *string
	URL            *string
	AuthType       *string
	AuthHeader     *string
	Enabled        *bool
	TimeoutSeconds *int
}

// mcpServerView 是管理 API 的安全视图，只暴露是否已配置密钥。
type mcpServerView struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	URL            string `json:"url"`
	AuthType       string `json:"auth_type"`
	AuthHeader     string `json:"auth_header,omitempty"`
	HasSecret      bool   `json:"has_secret"`
	Enabled        bool   `json:"enabled"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

func (m *MCPServerConfig) view() mcpServerView {
	if m == nil {
		return mcpServerView{}
	}
	return mcpServerView{
		ID: m.ID, Name: m.Name, URL: m.URL, AuthType: m.AuthType,
		AuthHeader: m.AuthHeader, HasSecret: strings.TrimSpace(m.AuthSecret) != "",
		Enabled: m.Enabled, TimeoutSeconds: m.TimeoutSeconds,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

type mcpServerStore struct {
	mu     sync.RWMutex
	bucket Bucket
	items  map[string]*MCPServerConfig
	loaded bool
}

var mcpServers = &mcpServerStore{items: map[string]*MCPServerConfig{}}

// mcpClientNow 可在测试中注入，保证创建与更新时间可预测。
var mcpClientNow = time.Now

// mcpClientHTTPClient 统一保留 SSRF 防护；测试仅可注入底层 Transport，
// 不绕过 validateOutboundURL 与 safeOutboundHTTPClient 的拨号校验。
var mcpClientHTTPClient = func(timeout time.Duration) *http.Client {
	return safeOutboundHTTPClient(timeout)
}

func (s *mcpServerStore) ensureLoadedLocked() {
	if s.loaded && s.bucket == BucketApp {
		return
	}
	s.bucket = BucketApp
	s.loaded = true
	s.items = map[string]*MCPServerConfig{}
	if BucketApp == nil {
		return
	}
	raw := BucketApp.GetString(mcpClientBucketKey)
	if raw == "" {
		return
	}
	var list []MCPServerConfig
	if json.Unmarshal([]byte(raw), &list) != nil {
		return
	}
	for i := range list {
		item := list[i]
		if normalizeMCPServerConfig(&item) == nil && item.ID != "" {
			cp := item
			s.items[item.ID] = &cp
		}
	}
}

func generateMCPServerID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "mcp_" + hex.EncodeToString(buf), nil
}

func validMCPClientHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)) {
			continue
		}
		return false
	}
	return true
}

func validateMCPAuthHeader(name string) error {
	name = strings.TrimSpace(name)
	if !validMCPClientHeaderName(name) {
		return fmt.Errorf("鉴权 Header 名称无效")
	}
	switch strings.ToLower(name) {
	case "host", "content-length", "transfer-encoding", "connection",
		"upgrade", "proxy-authorization", "proxy-connection", "te", "trailer":
		return fmt.Errorf("鉴权 Header 不允许使用危险头: %s", name)
	}
	return nil
}

func validateMCPSecret(secret string) error {
	if strings.HasPrefix(secret, secretEncPrefix) {
		return fmt.Errorf("鉴权密钥不能以 enc:v1: 开头，请输入明文密钥")
	}
	if len(secret) > mcpClientMaxSecretLength {
		return fmt.Errorf("鉴权密钥不能超过 %d 字节", mcpClientMaxSecretLength)
	}
	for _, r := range secret {
		if r == '\r' || r == '\n' || r == 0 || r == 0x7f {
			return fmt.Errorf("鉴权密钥包含非法控制字符")
		}
	}
	return nil
}

func normalizeMCPServerConfig(m *MCPServerConfig) error {
	if m == nil {
		return fmt.Errorf("MCP 服务配置为空")
	}
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	m.URL = strings.TrimSpace(m.URL)
	if m.Name == "" {
		return fmt.Errorf("缺少 MCP 服务名称")
	}
	if utf8.RuneCountInString(m.Name) > 64 {
		return fmt.Errorf("MCP 服务名称不能超过 64 个字符")
	}
	if err := validateOutboundURL(m.URL, false); err != nil {
		return err
	}
	m.AuthType = strings.ToLower(strings.TrimSpace(m.AuthType))
	if m.AuthType == "" {
		m.AuthType = "none"
	}
	switch m.AuthType {
	case "none":
		m.AuthHeader = ""
		m.AuthSecret = ""
	case "bearer":
		m.AuthHeader = ""
	case "header":
		m.AuthHeader = strings.TrimSpace(m.AuthHeader)
		if m.AuthHeader == "" {
			m.AuthHeader = "Authorization"
		}
		if err := validateMCPAuthHeader(m.AuthHeader); err != nil {
			return err
		}
	default:
		return fmt.Errorf("auth_type 仅支持 none/bearer/header")
	}
	if m.TimeoutSeconds == 0 {
		m.TimeoutSeconds = mcpClientDefaultTimeout
	}
	if m.TimeoutSeconds < 1 || m.TimeoutSeconds > mcpClientMaxTimeout {
		return fmt.Errorf("timeout_seconds 需在 1-%d 之间", mcpClientMaxTimeout)
	}
	return nil
}

func (s *mcpServerStore) saveLocked() error {
	if BucketApp == nil {
		return fmt.Errorf("存储未初始化")
	}
	list := make([]MCPServerConfig, 0, len(s.items))
	for _, item := range s.items {
		if item != nil {
			list = append(list, *item)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAt == list[j].CreatedAt {
			return list[i].ID < list[j].ID
		}
		return list[i].CreatedAt < list[j].CreatedAt
	})
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if !BucketApp.Set(mcpClientBucketKey, string(raw)) {
		return fmt.Errorf("MCP 服务配置保存失败")
	}
	return nil
}

func ListMCPServerViews() []mcpServerView {
	mcpServers.mu.Lock()
	defer mcpServers.mu.Unlock()
	mcpServers.ensureLoadedLocked()
	out := make([]mcpServerView, 0, len(mcpServers.items))
	for _, item := range mcpServers.items {
		if item != nil {
			out = append(out, item.view())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt == out[j].CreatedAt {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func getMCPServerConfig(id string) (*MCPServerConfig, bool) {
	id = strings.TrimSpace(id)
	mcpServers.mu.Lock()
	defer mcpServers.mu.Unlock()
	mcpServers.ensureLoadedLocked()
	item := mcpServers.items[id]
	if item == nil {
		return nil, false
	}
	cp := *item
	return &cp, true
}

func listMCPServersInternal() []*MCPServerConfig {
	mcpServers.mu.Lock()
	defer mcpServers.mu.Unlock()
	mcpServers.ensureLoadedLocked()
	out := make([]*MCPServerConfig, 0, len(mcpServers.items))
	for _, item := range mcpServers.items {
		if item != nil {
			cp := *item
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt == out[j].CreatedAt {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func resetMCPServersForTest() {
	mcpServers.mu.Lock()
	mcpServers.items = map[string]*MCPServerConfig{}
	mcpServers.loaded = false
	mcpServers.bucket = nil
	mcpServers.mu.Unlock()
}

// openMCPServerSecret 仅在密钥可安全使用时返回明文；历史明文保持兼容，
// 密文解密失败时返回错误，调用方必须失败关闭。
func openMCPServerSecret(cfg *MCPServerConfig) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("MCP 服务不存在")
	}
	if cfg.AuthType == "none" {
		return "", nil
	}
	stored := strings.TrimSpace(cfg.AuthSecret)
	if stored == "" {
		return "", fmt.Errorf("MCP 服务未配置鉴权密钥")
	}
	if !strings.HasPrefix(stored, secretEncPrefix) {
		if err := validateMCPSecret(stored); err != nil {
			return "", err
		}
		return stored, nil
	}
	key, err := relaySecretKey()
	if err != nil {
		return "", fmt.Errorf("MCP 服务鉴权密钥解密不可用")
	}
	plain, ok := openWithKeyQuiet(key, stored)
	if !ok || plain == "" {
		return "", fmt.Errorf("MCP 服务鉴权密钥解密失败")
	}
	if err := validateMCPSecret(plain); err != nil {
		return "", err
	}
	return plain, nil
}

func sealMCPServerConfig(input MCPServerConfig) (MCPServerConfig, error) {
	if err := normalizeMCPServerConfig(&input); err != nil {
		return input, err
	}
	if input.AuthType == "none" {
		input.AuthHeader = ""
		input.AuthSecret = ""
		return input, nil
	}
	if strings.TrimSpace(input.AuthSecret) == "" {
		return input, fmt.Errorf("auth_type=%s 时必须配置鉴权密钥", input.AuthType)
	}
	secret := strings.TrimSpace(input.AuthSecret)
	if !strings.HasPrefix(secret, secretEncPrefix) {
		if err := validateMCPSecret(secret); err != nil {
			return input, err
		}
		sealed, err := sealSecret(secret)
		if err != nil {
			return input, err
		}
		input.AuthSecret = sealed
	}
	return input, nil
}

func CreateMCPServerConfig(input MCPServerConfig) (*MCPServerConfig, error) {
	if strings.TrimSpace(input.ID) != "" {
		return nil, fmt.Errorf("新配置不能指定 id")
	}
	if err := normalizeMCPServerConfig(&input); err != nil {
		return nil, err
	}
	if input.AuthType != "none" {
		if err := validateMCPSecret(strings.TrimSpace(input.AuthSecret)); err != nil {
			return nil, err
		}
	}
	sealed, err := sealMCPServerConfig(input)
	if err != nil {
		return nil, err
	}
	id, err := generateMCPServerID()
	if err != nil {
		return nil, err
	}
	now := mcpClientNow().UTC().Format(time.RFC3339Nano)
	sealed.ID = id
	sealed.CreatedAt = now
	sealed.UpdatedAt = now
	mcpServers.mu.Lock()
	defer mcpServers.mu.Unlock()
	mcpServers.ensureLoadedLocked()
	cp := sealed
	mcpServers.items[id] = &cp
	if err := mcpServers.saveLocked(); err != nil {
		delete(mcpServers.items, id)
		return nil, err
	}
	return &sealed, nil
}

// UpdateMCPServerConfig 更新已有服务；secret 为空或 **** 保持原值，
// clearSecret 或 secret="-" 清除。AuthType=none 时始终清除密钥。
func UpdateMCPServerConfig(id string, patch mcpServerPatch, secret string, clearSecret bool) (*MCPServerConfig, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("缺少 id")
	}
	mcpServers.mu.Lock()
	defer mcpServers.mu.Unlock()
	mcpServers.ensureLoadedLocked()
	cur := mcpServers.items[id]
	if cur == nil {
		return nil, fmt.Errorf("MCP 服务不存在")
	}
	next := *cur
	if patch.Name != nil {
		next.Name = *patch.Name
	}
	if patch.URL != nil {
		next.URL = *patch.URL
	}
	if patch.AuthType != nil {
		next.AuthType = *patch.AuthType
	}
	if patch.AuthHeader != nil {
		next.AuthHeader = *patch.AuthHeader
	}
	if patch.TimeoutSeconds != nil {
		next.TimeoutSeconds = *patch.TimeoutSeconds
	}
	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}
	secret = strings.TrimSpace(secret)
	newSecret := ""
	if clearSecret || secret == "-" {
		next.AuthSecret = ""
	} else if secret != "" && secret != "****" {
		if strings.HasPrefix(secret, secretEncPrefix) {
			return nil, fmt.Errorf("鉴权密钥不能以 enc:v1: 开头，请输入明文密钥")
		}
		if err := validateMCPSecret(secret); err != nil {
			return nil, err
		}
		newSecret = secret
	}
	if next.AuthType == "none" {
		next.AuthHeader = ""
		next.AuthSecret = ""
	} else if newSecret != "" {
		next.AuthSecret = newSecret
	} else {
		next.AuthSecret = cur.AuthSecret
	}
	sealed, err := sealMCPServerConfig(next)
	if err != nil {
		return nil, err
	}
	sealed.ID = id
	sealed.CreatedAt = cur.CreatedAt
	sealed.UpdatedAt = mcpClientNow().UTC().Format(time.RFC3339Nano)
	mcpServers.items[id] = &sealed
	if err := mcpServers.saveLocked(); err != nil {
		mcpServers.items[id] = cur
		return nil, err
	}
	return &sealed, nil
}

func DeleteMCPServerConfig(id string) error {
	id = strings.TrimSpace(id)
	mcpServers.mu.Lock()
	defer mcpServers.mu.Unlock()
	mcpServers.ensureLoadedLocked()
	cur := mcpServers.items[id]
	if cur == nil {
		return fmt.Errorf("MCP 服务不存在")
	}
	delete(mcpServers.items, id)
	if err := mcpServers.saveLocked(); err != nil {
		mcpServers.items[id] = cur
		return err
	}
	return nil
}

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
