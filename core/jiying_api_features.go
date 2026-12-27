// jiying_api_features.go: 功能与脚本管理 API、审计摘要和试运行处理。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func jiyingAPIOverview(c *gin.Context) {
	in, out := jiyingMsgCounts()
	plugins := 0
	for _, f := range FunctionsSnapshot() {
		if f != nil && !f.Origin {
			plugins++
		}
	}
	convs := overviewConversationCount(c.Request.Context())
	appID := CurrentAppConfig().AppID
	jiyingJSON(c, gin.H{
		"ws":             JiyingState(),
		"account":        JiyingAccountStatus(),
		"uptime":         JiyingUptime(),
		"uptime_seconds": JiyingUptimeSeconds(),
		"app_id":         appID,
		"features":       len(ListFeatureItems()),
		"crons":          len(CronCmdsSnapshot()),
		"tasks":          len(ListTaskItems(200)),
		"plugins":        plugins,
		"conv_cnt":       convs,
		"msg_in":         in,
		"msg_out":        out,
		"readiness":      connectionReadiness(),
		"time":           time.Now().Format("2006-01-02 15:04:05"),
	})
}

func jiyingAPIFeatures(c *gin.Context) {
	jiyingJSON(c, ListFeatureItems())
}

func jiyingAPIFeatureToggle(c *gin.Context) {
	name := c.PostForm("name")
	enabled := c.PostForm("enabled") == "true" || c.PostForm("enabled") == "1"
	if err := SetFeatureEnabled(name, enabled); err != nil {
		RecordAudit(consoleUser(c), "feature.toggle", name, fmt.Sprintf("enabled=%v", enabled), "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "feature.toggle", name, fmt.Sprintf("enabled=%v", enabled), "成功")
	jiyingJSON(c, "ok")
}

func jiyingAPIFeatureInstall(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	url := strings.TrimSpace(c.PostForm("url"))
	if name == "" || url == "" {
		jiyingErr(c, "缺少功能名或地址")
		return
	}
	if err := validateOutboundURL(url, false); err != nil {
		RecordAudit(consoleUser(c), "feature.install", name, auditURL(url), "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	feature := Feature{Name: name, Kind: "http", Target: url, Scope: "master", Identity: "app", Enabled: true, Confirm: true}
	if raw := strings.TrimSpace(c.PostForm("auth_type")); raw != "" {
		feature.AuthType = raw
	}
	if raw, ok := c.GetPostForm("auth_header"); ok {
		feature.AuthHeader = strings.TrimSpace(raw)
	}
	if raw, ok := c.GetPostForm("auth_secret"); ok {
		feature.AuthSecret = strings.TrimSpace(raw)
	}
	if raw := strings.TrimSpace(c.PostForm("timeout_seconds")); raw != "" {
		v, parseErr := strconv.Atoi(raw)
		if parseErr != nil {
			jiyingErr(c, "超时秒数需为整数")
			return
		}
		feature.TimeoutSeconds = v
	}
	if raw := strings.TrimSpace(c.PostForm("max_retries")); raw != "" {
		v, parseErr := strconv.Atoi(raw)
		if parseErr != nil {
			jiyingErr(c, "重试次数需为整数")
			return
		}
		feature.MaxRetries = v
	}
	if err := UpsertFeature(feature); err != nil {
		RecordAudit(consoleUser(c), "feature.install", name, auditURL(url), "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "feature.install", name, auditFeatureChanges(feature), "成功")
	jiyingJSON(c, "已安装功能 "+name)
}

// jiyingAPIFeatureUpdate 修改功能的应用范围与元数据；插件应用范围保存后锁定，重启不再被清单覆盖。
func jiyingAPIFeatureUpdate(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	if name == "" {
		jiyingErr(c, "缺少功能名")
		return
	}
	if c.PostForm("reset_apps") == "true" {
		if err := ResetFeatureApps(name); err != nil {
			jiyingErr(c, err.Error())
			return
		}
		RecordAudit(consoleUser(c), "feature.update", name, "恢复应用范围", "成功")
		jiyingJSON(c, "ok")
		return
	}
	patch := featurePatch{}
	if _, ok := c.GetPostForm("target"); ok {
		v := strings.TrimSpace(c.PostForm("target"))
		patch.Target = &v
	}
	if _, ok := c.GetPostForm("scope"); ok {
		v := strings.TrimSpace(c.PostForm("scope"))
		patch.Scope = &v
	}
	if _, ok := c.GetPostForm("identity"); ok {
		v := strings.TrimSpace(c.PostForm("identity"))
		patch.Identity = &v
	}
	if _, ok := c.GetPostForm("confirm"); ok {
		v := c.PostForm("confirm") == "true" || c.PostForm("confirm") == "1"
		patch.Confirm = &v
	}
	if _, ok := c.GetPostForm("auth_type"); ok {
		v := strings.ToLower(strings.TrimSpace(c.PostForm("auth_type")))
		patch.AuthType = &v
	}
	if _, ok := c.GetPostForm("auth_header"); ok {
		v := strings.TrimSpace(c.PostForm("auth_header"))
		patch.AuthHeader = &v
	}
	if _, ok := c.GetPostForm("auth_secret"); ok {
		v := strings.TrimSpace(c.PostForm("auth_secret"))
		patch.AuthSecret = &v
	}
	if _, ok := c.GetPostForm("timeout_seconds"); ok {
		v, parseErr := strconv.Atoi(strings.TrimSpace(c.PostForm("timeout_seconds")))
		if parseErr != nil {
			jiyingErr(c, "超时秒数需为整数")
			return
		}
		patch.TimeoutSeconds = &v
	}
	if _, ok := c.GetPostForm("max_retries"); ok {
		v, parseErr := strconv.Atoi(strings.TrimSpace(c.PostForm("max_retries")))
		if parseErr != nil {
			jiyingErr(c, "重试次数需为整数")
			return
		}
		patch.MaxRetries = &v
	}
	if raw, ok := c.GetPostForm("apps"); ok {
		raw = strings.TrimSpace(raw)
		var apps []string
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &apps); err != nil {
				apps = strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' })
			}
		}
		patch.Apps = apps
		patch.SetApps = true
	}
	if raw, ok := c.GetPostForm("user_apps"); ok {
		raw = strings.TrimSpace(raw)
		var apps []string
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &apps); err != nil {
				apps = strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' })
			}
		}
		patch.UserApps = apps
		patch.SetUserApps = true
	}
	if err := UpdateFeatureSettings(name, patch); err != nil {
		RecordAudit(consoleUser(c), "feature.update", name, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "feature.update", name, auditFeaturePatch(patch), "成功")
	jiyingJSON(c, "ok")
}

// auditFeatureChanges 只记录配置字段名与目标地址，绝不把鉴权密钥带入审计。
func auditFeatureChanges(f Feature) string {
	fields := []string{"target=" + auditURL(f.Target)}
	if f.AuthType != "" {
		fields = append(fields, "auth_type="+featureAuthType(f.AuthType))
	}
	if f.AuthHeader != "" {
		fields = append(fields, "auth_header")
	}
	if f.AuthSecret != "" {
		fields = append(fields, "auth_secret")
	}
	if f.TimeoutSeconds > 0 {
		fields = append(fields, "timeout_seconds")
	}
	if f.MaxRetries > 0 {
		fields = append(fields, "max_retries")
	}
	return strings.Join(fields, " ")
}

func auditFeaturePatch(patch featurePatch) string {
	fields := make([]string, 0, 12)
	if patch.Target != nil {
		fields = append(fields, "target="+auditURL(*patch.Target))
	}
	if patch.Scope != nil {
		fields = append(fields, "scope")
	}
	if patch.Identity != nil {
		fields = append(fields, "identity")
	}
	if patch.Confirm != nil {
		fields = append(fields, "confirm")
	}
	if patch.SetApps {
		fields = append(fields, fmt.Sprintf("apps=%v", patch.Apps))
	}
	if patch.SetUserApps {
		fields = append(fields, fmt.Sprintf("user_apps=%v", patch.UserApps))
	}
	if patch.AuthType != nil {
		fields = append(fields, "auth_type")
	}
	if patch.AuthHeader != nil {
		fields = append(fields, "auth_header")
	}
	if patch.AuthSecret != nil && *patch.AuthSecret != "" {
		fields = append(fields, "auth_secret")
	}
	if patch.TimeoutSeconds != nil {
		fields = append(fields, "timeout_seconds")
	}
	if patch.MaxRetries != nil {
		fields = append(fields, "max_retries")
	}
	return strings.Join(fields, " ")
}

func jiyingAPIFeatureDelete(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	if err := deleteFeatureWithPlugin(name); err != nil {
		RecordAudit(consoleUser(c), "feature.delete", name, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "feature.delete", name, "", "成功")
	jiyingJSON(c, "ok")
}

// deleteFeatureWithPlugin 删除功能；插件型功能与脚本文件一一对应，同步移除插件文件，避免残留。
// 若仍有其他功能引用同一脚本文件，则保留文件。
func deleteFeatureWithPlugin(name string) error {
	f, has := getFeatureRaw(name)
	if err := DeleteFeature(name); err != nil {
		return err
	}
	if has && f != nil && f.Kind == "script" && strings.TrimSpace(f.Target) != "" {
		if !featureTargetInUse(f.Target) {
			if full := safeScriptPath(f.Target); full != "" {
				_ = os.Remove(full)
			}
			// 文件删除后同步卸载内存中的插件，避免命令表继续暴露已删除的脚本。
			UnloadScript(f.Target)
		}
	}
	return nil
}

func jiyingAPIFeatureRun(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	args := c.PostForm("args")
	if name == "" {
		jiyingErr(c, "缺少功能名")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	out, err := executeFeature(ctx, name, args, "system", "")
	if err != nil {
		RecordAudit(consoleUser(c), "feature.run", name, auditArgsSummary(args), "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "feature.run", name, auditArgsSummary(args), "成功")
	jiyingJSON(c, out)
}

func jiyingAPIScripts(c *gin.Context) {
	type item struct {
		Name        string              `json:"name"`
		Size        int64               `json:"size"`
		Lang        string              `json:"lang"`
		Title       string              `json:"title"`
		Version     string              `json:"version,omitempty"`
		Author      string              `json:"author,omitempty"`
		Class       string              `json:"class,omitempty"`
		Service     string              `json:"service,omitempty"`
		Apps        []string            `json:"apps,omitempty"`
		Description string              `json:"description,omitempty"`
		Rules       []string            `json:"rules,omitempty"`
		Cron        []string            `json:"cron,omitempty"`
		Platform    []string            `json:"platform,omitempty"`
		Priority    *int                `json:"priority,omitempty"`
		Admin       bool                `json:"admin"`
		Icon        string              `json:"icon,omitempty"`
		Config      []PluginConfigField `json:"config_schema,omitempty"`
		HasManifest bool                `json:"has_manifest"`
	}
	out := []item{}
	entries, err := os.ReadDir(scriptsDir())
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			lang := scriptLangOf(e.Name())
			if lang == "" {
				continue
			}
			fi, _ := e.Info()
			size := int64(0)
			if fi != nil {
				size = fi.Size()
			}
			data, _ := os.ReadFile(filepath.Join(scriptsDir(), e.Name()))
			content := string(data)
			m := ParsePluginManifest(content)
			out = append(out, item{
				Name:        e.Name(),
				Size:        size,
				Lang:        lang,
				Title:       pluginTitle(e.Name(), content),
				Version:     m.Version,
				Author:      m.Author,
				Class:       m.Class,
				Service:     m.Service,
				Apps:        m.Apps,
				Description: m.Description,
				Rules:       m.Rules,
				Cron:        m.Cron,
				Platform:    m.Platform,
				Priority:    m.Priority,
				Admin:       m.Admin != nil && *m.Admin,
				Icon:        m.Icon,
				Config:      redactConfigSchema(m.Config),
				HasManifest: m.HasManifest,
			})
		}
	}
	jiyingJSON(c, out)
}

func jiyingAPIScriptGet(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	full := safeScriptPath(name)
	if full == "" {
		jiyingErr(c, "非法脚本名")
		return
	}
	data, err := os.ReadFile(full)
	if err != nil {
		jiyingErr(c, "读取失败: "+err.Error())
		return
	}
	jiyingJSON(c, gin.H{"name": filepathBase(name), "lang": scriptLangOf(name), "content": string(data)})
}

func jiyingAPIScriptInstall(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	code := c.PostForm("code")
	if name == "" || code == "" {
		jiyingErr(c, "缺少文件名或代码")
		return
	}
	if msg := scriptRiskMessage(name, code); msg != "" && c.PostForm("confirm") != "true" {
		RecordAudit(consoleUser(c), "script.install", name, "", "待确认: "+msg)
		jiyingErr(c, msg)
		return
	}
	if err := InstallScript(name, code); err != nil {
		RecordAudit(consoleUser(c), "script.install", name, "", "失败: "+err.Error())
		jiyingErr(c, "安装失败: "+err.Error())
		return
	}
	base := filepathBase(name)
	title, scope := scriptFeatureNameScope(base, code)
	m := ParsePluginManifest(code)
	feature := Feature{Name: title, Kind: "script", Target: base, Scope: scope, Identity: "app", Enabled: true, Class: m.Class, Apps: m.Apps}
	// 控制台手动设置过的应用范围优先保留，避免更新插件代码后丢失按应用分发配置。
	if prev, ok := getFeatureRaw(title); ok && prev.AppsLocked {
		feature.Apps = prev.Apps
		feature.AppsLocked = true
	}
	_ = UpsertFeature(feature)
	RecordAudit(consoleUser(c), "script.install", base, fmt.Sprintf("%d 字节", len(code)), "成功")
	jiyingJSON(c, "脚本已安装 "+base)
}

func jiyingAPIScriptDelete(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	full := safeScriptPath(name)
	if full == "" {
		jiyingErr(c, "非法脚本名")
		return
	}
	data, _ := os.ReadFile(full)
	title, _ := scriptFeatureNameScope(name, string(data))
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		RecordAudit(consoleUser(c), "script.delete", name, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	// 文件可能已被移除，仍需清理内存插件与功能记录，保证删除幂等。
	UnloadScript(name)
	if BucketApp != nil {
		BucketApp.Delete(pluginConfigBucketKey(name))
	}
	if title != "" {
		_ = DeleteFeature(title)
	}
	RecordAudit(consoleUser(c), "script.delete", name, "", "成功")
	jiyingJSON(c, "ok")
}

func jiyingAPIScriptRun(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	args := c.PostForm("args")
	out, err := runScriptFile(name, args)
	if err != nil {
		RecordAudit(consoleUser(c), "script.run", name, auditArgsSummary(args), "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "script.run", name, auditArgsSummary(args), "成功")
	jiyingJSON(c, out)
}

// jiyingAPIScriptConfigGet 返回插件配置 schema 与当前值；secret 字段只回传是否已设置。
func jiyingAPIScriptConfigGet(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	full := safeScriptPath(name)
	if full == "" {
		jiyingErr(c, "非法脚本名")
		return
	}
	data, err := os.ReadFile(full)
	if err != nil {
		jiyingErr(c, "读取失败: "+err.Error())
		return
	}
	schema := ParsePluginManifest(string(data)).Config
	values, set := pluginConfigForAPI(schema, LoadPluginConfig(name))
	jiyingJSON(c, gin.H{"schema": redactConfigSchema(schema), "values": values, "set": set})
}

// jiyingAPIScriptConfigSave 按 schema 校验后保存插件配置；密钥值不写入审计。
func jiyingAPIScriptConfigSave(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	full := safeScriptPath(name)
	if full == "" {
		jiyingErr(c, "非法脚本名")
		return
	}
	data, err := os.ReadFile(full)
	if err != nil {
		jiyingErr(c, "读取失败: "+err.Error())
		return
	}
	schema := ParsePluginManifest(string(data)).Config
	if len(schema) == 0 {
		jiyingErr(c, "该插件未声明可配置项")
		return
	}
	in := map[string]string{}
	if raw := c.PostForm("values"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			jiyingErr(c, "配置格式错误")
			return
		}
	}
	merged, err := mergePluginConfig(schema, LoadPluginConfig(name), in)
	if err != nil {
		RecordAudit(consoleUser(c), "script.config", name, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	if err := savePluginConfig(name, merged, schema); err != nil {
		RecordAudit(consoleUser(c), "script.config", name, "", "失败: "+err.Error())
		jiyingErr(c, "保存失败: "+err.Error())
		return
	}
	RecordAudit(consoleUser(c), "script.config", name, strings.Join(configKeys(schema), ","), "成功")
	jiyingJSON(c, "配置已保存")
}
