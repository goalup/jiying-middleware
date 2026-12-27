// mcp_client.go: 外部 MCP Server 配置、校验、密文存储与生命周期锚点。
package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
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
