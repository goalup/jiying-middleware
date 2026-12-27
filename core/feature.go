// feature.go: 功能模型、存储、CRUD、权限与主控基础入口。
package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Feature struct {
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`
	Target         string   `json:"target"`
	Scope          string   `json:"scope"`
	Confirm        bool     `json:"confirm"`
	Identity       string   `json:"identity"`
	Enabled        bool     `json:"enabled"`
	Class          string   `json:"class,omitempty"`
	Service        string   `json:"service,omitempty"`
	Apps           []string `json:"apps,omitempty"`
	UserApps       []string `json:"user_apps,omitempty"`
	AuthType       string   `json:"auth_type,omitempty"`
	AuthHeader     string   `json:"auth_header,omitempty"`
	AuthSecret     string   `json:"-"`
	AuthSecretSet  bool     `json:"auth_secret_set,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
	MaxRetries     int      `json:"max_retries,omitempty"`
	// AppsLocked 表示应用范围由控制台手动设置，插件重启扫描时不再用清单覆盖。
	AppsLocked bool `json:"apps_locked,omitempty"`
}

type featureTable struct {
	mu    sync.RWMutex
	items map[string]*Feature
}

// featureStored 是落盘结构，包含加密后的密钥而不受 API 脱敏标签影响。
type featureStored struct {
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`
	Target         string   `json:"target"`
	Scope          string   `json:"scope"`
	Confirm        bool     `json:"confirm"`
	Identity       string   `json:"identity"`
	Enabled        bool     `json:"enabled"`
	Class          string   `json:"class,omitempty"`
	Service        string   `json:"service,omitempty"`
	Apps           []string `json:"apps,omitempty"`
	UserApps       []string `json:"user_apps,omitempty"`
	AppsLocked     bool     `json:"apps_locked,omitempty"`
	AuthType       string   `json:"auth_type,omitempty"`
	AuthHeader     string   `json:"auth_header,omitempty"`
	AuthSecret     string   `json:"auth_secret,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
	MaxRetries     int      `json:"max_retries,omitempty"`
}

func featureToStored(f *Feature) featureStored {
	if f == nil {
		return featureStored{}
	}
	return featureStored{
		Name: f.Name, Kind: f.Kind, Target: f.Target, Scope: f.Scope,
		Confirm: f.Confirm, Identity: f.Identity, Enabled: f.Enabled,
		Class: f.Class, Service: f.Service, Apps: f.Apps, UserApps: f.UserApps,
		AppsLocked: f.AppsLocked, AuthType: f.AuthType, AuthHeader: f.AuthHeader,
		AuthSecret: f.AuthSecret, TimeoutSeconds: f.TimeoutSeconds, MaxRetries: f.MaxRetries,
	}
}

func featureFromStored(s featureStored) *Feature {
	return &Feature{
		Name: s.Name, Kind: s.Kind, Target: s.Target, Scope: s.Scope,
		Confirm: s.Confirm, Identity: s.Identity, Enabled: s.Enabled,
		Class: s.Class, Service: s.Service, Apps: s.Apps, UserApps: s.UserApps,
		AppsLocked: s.AppsLocked, AuthType: s.AuthType, AuthHeader: s.AuthHeader,
		AuthSecret: s.AuthSecret, AuthSecretSet: s.AuthSecret != "",
		TimeoutSeconds: s.TimeoutSeconds, MaxRetries: s.MaxRetries,
	}
}

var features = &featureTable{items: map[string]*Feature{}}

func initFeatures() {
	features.load()
	features.ensure("状态", "builtin", "status", "public", false, "app")
	features.ensure("日志", "builtin", "logs", "master", false, "app")
	features.ensure("帮助", "builtin", "help", "public", false, "app")
	features.ensure("插件列表", "builtin", "plugins", "master", false, "app")
	features.ensure("定时列表", "builtin", "cron", "master", false, "app")
	features.ensure("任务列表", "builtin", "tasks", "master", false, "app")
	features.scanScripts()
}

func (t *featureTable) scanScripts() {
	entries, err := os.ReadDir(scriptsDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || scriptLangOf(e.Name()) == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(scriptsDir(), e.Name()))
		if err != nil {
			continue
		}
		name, scope := scriptFeatureNameScope(e.Name(), string(data))
		if name == "" {
			continue
		}
		t.ensure(name, "script", e.Name(), scope, false, "app")
		m := ParsePluginManifest(string(data))
		t.setScriptMeta(name, m.Class, m.Service, m.Apps)
	}
}

// setScriptMeta 把插件清单元数据同步到功能记录；插件文件更新后重启即可生效。
func (t *featureTable) setScriptMeta(name, class, service string, apps []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, ok := t.items[name]
	if !ok || f == nil {
		return
	}
	if f.AppsLocked {
		apps = f.Apps
	}
	if f.Class == class && f.Service == service && sameStringSet(f.Apps, apps) {
		return
	}
	f.Class = class
	f.Service = service
	f.Apps = append([]string(nil), apps...)
	t.saveLocked()
}

// sameStringSet 对比两个应用白名单，忽略顺序与重复项，避免轮询时反复写盘。
func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, v := range a {
		seen[v]++
	}
	for _, v := range b {
		seen[v]--
		if seen[v] < 0 {
			return false
		}
	}
	return true
}

func (t *featureTable) ensure(name, kind, target, scope string, confirm bool, identity string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.items[name]; ok {
		return
	}
	t.items[name] = &Feature{Name: name, Kind: kind, Target: target, Scope: scope, Confirm: confirm, Identity: identity, Enabled: true}
	t.saveLocked()
}

func (t *featureTable) load() {
	if BucketApp == nil {
		return
	}
	raw := BucketApp.GetString("jiying_features")
	if raw == "" {
		return
	}
	var list []featureStored
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range list {
		if f := featureFromStored(list[i]); f.Name != "" {
			if f.Kind == "http" {
				normalizeFeatureHTTPOptions(f)
			}
			t.items[f.Name] = f
		}
	}
}

func (t *featureTable) saveLocked() {
	if BucketApp == nil {
		return
	}
	list := make([]featureStored, 0, len(t.items))
	for _, f := range t.items {
		if f != nil {
			list = append(list, featureToStored(f))
		}
	}
	raw, _ := json.Marshal(list)
	BucketApp.Set("jiying_features", string(raw))
}

func UpsertFeature(f Feature) error {
	if f.Name == "" || f.Kind == "" {
		return fmt.Errorf("功能名和类型不能为空")
	}
	if f.Kind != "builtin" && f.Kind != "http" && f.Kind != "script" {
		return fmt.Errorf("未知功能类型")
	}
	if f.Kind == "http" && !strings.HasPrefix(f.Target, "http://") && !strings.HasPrefix(f.Target, "https://") {
		return fmt.Errorf("HTTP 功能需要 http(s) 地址")
	}
	if f.Kind == "http" {
		f.AuthSecret = strings.TrimSpace(f.AuthSecret)
		normalizeFeatureHTTPOptions(&f)
		if err := validateFeatureHTTPOptions(&f); err != nil {
			return err
		}
		if err := validateOutboundURL(f.Target, false); err != nil {
			return err
		}
		if f.AuthSecret != "" {
			sealed, err := sealSecret(f.AuthSecret)
			if err != nil {
				return err
			}
			f.AuthSecret = sealed
		}
		f.AuthSecretSet = f.AuthSecret != ""
	}
	if f.Scope == "" {
		f.Scope = "master"
	}
	if f.Scope != "public" && f.Scope != "master" {
		return fmt.Errorf("范围只能是 public 或 master")
	}
	if f.Identity == "" {
		f.Identity = "app"
	}
	if f.Identity != "app" && f.Identity != "user" {
		return fmt.Errorf("身份只能是 app 或 user")
	}
	features.mu.Lock()
	features.items[f.Name] = &f
	features.saveLocked()
	features.mu.Unlock()
	return nil
}

func SetFeatureEnabled(name string, enabled bool) error {
	features.mu.Lock()
	defer features.mu.Unlock()
	f, ok := features.items[name]
	if !ok {
		return fmt.Errorf("没有功能 %s", name)
	}
	f.Enabled = enabled
	features.saveLocked()
	return nil
}

// featurePatch 描述控制台可修改的功能字段；指针为空表示保持原值。
type featurePatch struct {
	Target         *string
	Scope          *string
	Identity       *string
	Confirm        *bool
	Apps           []string
	SetApps        bool
	UserApps       []string
	SetUserApps    bool
	AuthType       *string
	AuthHeader     *string
	AuthSecret     *string
	TimeoutSeconds *int
	MaxRetries     *int
}

// normalizeFeatureApps 清洗应用白名单：去空、去重、忽略大小写重复；包含 * 时统一为全部应用。
func normalizeFeatureApps(apps []string) []string {
	out := make([]string, 0, len(apps))
	seen := map[string]bool{}
	for _, raw := range apps {
		app := strings.TrimSpace(raw)
		if app == "" {
			continue
		}
		if app == "*" {
			return []string{"*"}
		}
		key := strings.ToLower(app)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, app)
	}
	return out
}

// UpdateFeatureSettings 更新功能的目标、权限范围、调用身份、确认策略与应用白名单。
// 应用白名单一经控制台保存即锁定，插件重启扫描不会再覆盖。
func UpdateFeatureSettings(name string, patch featurePatch) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("缺少功能名")
	}
	features.mu.Lock()
	defer features.mu.Unlock()
	f, ok := features.items[name]
	if !ok || f == nil {
		return fmt.Errorf("没有功能 %s", name)
	}
	if patch.Target != nil {
		target := strings.TrimSpace(*patch.Target)
		if f.Kind != "http" {
			return fmt.Errorf("只有 HTTP 功能可以修改地址")
		}
		if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
			return fmt.Errorf("HTTP 功能需要 http(s) 地址")
		}
		if err := validateOutboundURL(target, false); err != nil {
			return err
		}
		f.Target = target
	}
	if patch.Scope != nil {
		scope := strings.TrimSpace(*patch.Scope)
		if scope != "public" && scope != "master" {
			return fmt.Errorf("范围只能是 public 或 master")
		}
		f.Scope = scope
	}
	if patch.Identity != nil {
		identity := strings.TrimSpace(*patch.Identity)
		if identity != "app" && identity != "user" {
			return fmt.Errorf("身份只能是 app 或 user")
		}
		f.Identity = identity
	}
	if patch.Confirm != nil {
		f.Confirm = *patch.Confirm
	}
	if patch.AuthType != nil {
		if f.Kind != "http" {
			return fmt.Errorf("只有 HTTP 功能可以修改鉴权配置")
		}
		authType := featureAuthType(*patch.AuthType)
		switch authType {
		case "none", "bearer", "header", "hmac_sha256":
		default:
			return fmt.Errorf("HTTP 鉴权类型无效: %s", *patch.AuthType)
		}
		f.AuthType = authType
	}
	if patch.AuthHeader != nil {
		if f.Kind != "http" {
			return fmt.Errorf("只有 HTTP 功能可以修改鉴权头")
		}
		f.AuthHeader = strings.TrimSpace(*patch.AuthHeader)
	}
	if patch.AuthSecret != nil {
		if f.Kind != "http" {
			return fmt.Errorf("只有 HTTP 功能可以修改鉴权密钥")
		}
		if secret := strings.TrimSpace(*patch.AuthSecret); secret != "" && secret != "****" {
			sealed, err := sealSecret(secret)
			if err != nil {
				return err
			}
			f.AuthSecret = sealed
		}
	}
	if patch.TimeoutSeconds != nil {
		if f.Kind != "http" {
			return fmt.Errorf("只有 HTTP 功能可以修改超时")
		}
		if *patch.TimeoutSeconds < 5 || *patch.TimeoutSeconds > 120 {
			return fmt.Errorf("HTTP 超时需在 5-120 秒之间")
		}
		f.TimeoutSeconds = *patch.TimeoutSeconds
	}
	if patch.MaxRetries != nil {
		if f.Kind != "http" {
			return fmt.Errorf("只有 HTTP 功能可以修改重试次数")
		}
		if *patch.MaxRetries < 0 || *patch.MaxRetries > 3 {
			return fmt.Errorf("HTTP 重试次数需在 0-3 之间")
		}
		f.MaxRetries = *patch.MaxRetries
	}
	if patch.SetApps {
		f.Apps = normalizeFeatureApps(patch.Apps)
		f.AppsLocked = true
	}
	if patch.SetUserApps {
		f.UserApps = normalizeFeatureApps(patch.UserApps)
	}
	if f.Kind == "http" {
		normalizeFeatureHTTPOptions(f)
		if err := validateFeatureHTTPOptions(f); err != nil {
			return err
		}
		f.AuthSecretSet = f.AuthSecret != ""
	}
	features.saveLocked()
	return nil
}

// ResetFeatureApps 恢复插件清单声明的应用范围；非插件功能恢复为全部应用。
func ResetFeatureApps(name string) error {
	name = strings.TrimSpace(name)
	features.mu.Lock()
	defer features.mu.Unlock()
	f, ok := features.items[name]
	if !ok || f == nil {
		return fmt.Errorf("没有功能 %s", name)
	}
	f.AppsLocked = false
	f.Apps = nil
	if f.Kind == "script" && strings.TrimSpace(f.Target) != "" {
		if full := safeScriptPath(f.Target); full != "" {
			if data, err := os.ReadFile(full); err == nil {
				f.Apps = normalizeFeatureApps(ParsePluginManifest(string(data)).Apps)
			}
		}
	}
	features.saveLocked()
	return nil
}

func GetFeature(name string) (*Feature, bool) {
	features.mu.RLock()
	defer features.mu.RUnlock()
	if f, ok := features.items[name]; ok && f != nil && f.Enabled {
		cp := *f
		return &cp, true
	}
	// 允许用内部 target 作为别名调用（例如 status 指向「状态」）。
	// 仅当该 target 唯一时才接受，避免歧义。
	var hit *Feature
	for _, f := range features.items {
		if f == nil || !f.Enabled || f.Target != name {
			continue
		}
		if hit != nil {
			return nil, false
		}
		hit = f
	}
	if hit == nil {
		return nil, false
	}
	cp := *hit
	return &cp, true
}

// getFeatureRaw 返回功能记录，不区分是否启用；用于删除等需要完整信息的场景。
func getFeatureRaw(name string) (*Feature, bool) {
	features.mu.RLock()
	defer features.mu.RUnlock()
	f, ok := features.items[name]
	if !ok || f == nil {
		return nil, false
	}
	cp := *f
	return &cp, true
}

// featureTargetInUse reports whether any remaining script feature still points at target.
func featureTargetInUse(target string) bool {
	features.mu.RLock()
	defer features.mu.RUnlock()
	for _, f := range features.items {
		if f != nil && f.Kind == "script" && f.Target == target {
			return true
		}
	}
	return false
}

func ListFeatureItems() []*Feature {
	features.mu.RLock()
	defer features.mu.RUnlock()
	out := make([]*Feature, 0, len(features.items))
	for _, f := range features.items {
		if f != nil {
			cp := *f
			if cp.Kind == "http" {
				normalizeFeatureHTTPOptions(&cp)
				cp.AuthSecretSet = cp.AuthSecret != ""
				cp.AuthSecret = ""
			}
			out = append(out, &cp)
		}
	}
	return out
}

func DeleteFeature(name string) error {
	features.mu.Lock()
	defer features.mu.Unlock()
	if _, ok := features.items[name]; !ok {
		return fmt.Errorf("没有功能 %s", name)
	}
	delete(features.items, name)
	features.saveLocked()
	return nil
}

func ListFeatures() string {
	features.mu.RLock()
	defer features.mu.RUnlock()
	if len(features.items) == 0 {
		return "没有功能"
	}
	var b strings.Builder
	for _, f := range features.items {
		if !f.Enabled {
			continue
		}
		fmt.Fprintf(&b, "%s [%s/%s]\n", f.Name, f.Kind, f.Scope)
	}
	if b.Len() == 0 {
		return "没有功能"
	}
	return strings.TrimSpace(b.String())
}

// featureAllowedFor 判断用户是否有权执行功能：主控专属与清单 Admin 标记都要求主控或控制台管理员身份。
// 执行前校验与 Agent 工具裁剪共用同一套规则，避免模型调用后才被拒绝。
func featureAllowedFor(userID string, f *Feature, appID string) bool {
	if f == nil {
		return false
	}
	if privilegedUser(userID) {
		return true
	}
	if strings.EqualFold(UserRoleForApp(userID, appID), RoleMaster) {
		return true
	}
	if f.Scope == "master" {
		return false
	}
	if fn := functionByTitle(f.Name); fn != nil && fn.Manifest.Admin != nil && *fn.Manifest.Admin {
		return false
	}
	return true
}

// featureAllowedForApp 判断插件是否服务于当前应用。
// 应用白名单来自插件头部 [apps: app-id-1, app-id-2]，* 表示全部应用。
// 未声明白名单时默认仅对默认应用可见，避免新装插件自动扩散到所有应用。
func featureAllowedForApp(f *Feature, appID string) bool {
	if f == nil {
		return false
	}
	appID = strings.TrimSpace(appID)
	if len(f.Apps) == 0 {
		def := strings.TrimSpace(CurrentAppConfig().AppID)
		if def == "" {
			return appID == ""
		}
		return appID == "" || strings.EqualFold(appID, def)
	}
	for _, want := range f.Apps {
		if want == "*" || strings.EqualFold(want, appID) {
			return true
		}
	}
	return false
}

// featureAllowedForAccount 判断账号身份功能是否授权当前应用。
// 未配置时仅允许默认应用，* 表示全部应用，其余按应用 ID 精确匹配。
func featureAllowedForAccount(f *Feature, appID string) bool {
	if f == nil {
		return false
	}
	if f.Identity != "user" {
		return true
	}
	appID = strings.TrimSpace(appID)
	if len(f.UserApps) == 0 {
		def := strings.TrimSpace(CurrentAppConfig().AppID)
		if def == "" {
			return appID == ""
		}
		return appID == "" || strings.EqualFold(appID, def)
	}
	for _, want := range f.UserApps {
		if want == "*" || strings.EqualFold(want, appID) {
			return true
		}
	}
	return false
}
