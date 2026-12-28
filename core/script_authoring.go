// script_authoring.go: 插件/Agent 工具在线试跑、安装并同步功能记录的共用逻辑。
package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dop251/goja"
	"github.com/dop251/goja_nodejs/console"
	"github.com/dop251/goja_nodejs/require"
	"github.com/gin-gonic/gin"
)

const (
	scriptDryRunMaxCode = 256 * 1024
	scriptDryRunMaxArgs = 4096
)

// installScriptAndSyncFeature 安装插件并登记/更新对应的可调用功能；保留控制台手动设过的应用范围。
func installScriptAndSyncFeature(name, code string) (string, error) {
	if err := InstallScript(name, code); err != nil {
		return "", err
	}
	base := filepath.Base(name)
	title, scope := scriptFeatureNameScope(base, code)
	m := ParsePluginManifest(code)
	feature := Feature{Name: title, Kind: "script", Target: base, Scope: scope, Identity: "app", Enabled: true, Class: m.Class, Service: m.Service, Apps: m.Apps}
	if prev, ok := getFeatureRaw(title); ok && prev.AppsLocked {
		feature.Apps = prev.Apps
		feature.AppsLocked = true
	}
	if err := UpsertFeature(feature); err != nil {
		GetMyLog().Warn("登记脚本功能失败 %s: %v", title, err)
	}
	return base, nil
}

// DryRunScript 在当前表单代码上做隔离试跑，不写 scripts 目录、不注册功能、不向真实会话发消息。
func DryRunScript(name, code, args string) (string, error) {
	base := filepath.Base(name)
	if base == "" || base != name || base == "." || base == ".." || strings.Contains(name, "..") {
		return "", fmt.Errorf("非法脚本名")
	}
	lang := scriptLangOf(base)
	if lang == "" {
		return "", fmt.Errorf("只支持 .js 或 .py 插件")
	}
	if strings.TrimSpace(code) == "" {
		return "", fmt.Errorf("插件代码不能为空")
	}
	if len(code) > scriptDryRunMaxCode {
		return "", fmt.Errorf("插件代码不能超过 256 KB")
	}
	if len(args) > scriptDryRunMaxArgs {
		return "", fmt.Errorf("试跑参数不能超过 4096 字节")
	}
	fields := ParsePluginManifest(code).Config
	if lang == "python" {
		return dryRunPython(base, code, args, fields)
	}
	return dryRunJavaScript(code, args, fields)
}

func dryRunJavaScript(code, args string, fields []PluginConfigField) (string, error) {
	rt := goja.New()
	reg := require.NewRegistry(require.WithGlobalFolders(scriptFolders()...))
	reg.Enable(rt)
	console.Enable(rt)
	registerBasicApis(rt)
	registerSendApis(rt, "", "")
	setupCommonJS(rt)
	var logs strings.Builder
	_ = rt.Set("log", func(callArgs ...goja.Value) {
		logs.WriteString(formatGojaArgs(callArgs) + "\n")
	})
	_ = rt.Set("args", args)
	_ = rt.Set("result", "")
	_ = rt.Set("config", configRuntimeValues(configDefaults(fields), fields))
	if _, err := runWithTimeout(rt, code, scriptTimeout); err != nil {
		return "", fmt.Errorf("运行失败: %w", err)
	}
	result := ""
	if v := rt.Get("result"); v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
		result = strings.TrimSpace(v.String())
	}
	logText := strings.TrimSpace(logs.String())
	switch {
	case logText != "" && result != "":
		return "日志:\n" + logText + "\n返回值:\n" + result, nil
	case result != "":
		return result, nil
	default:
		return logText, nil
	}
}

func dryRunPython(name, code, args string, fields []PluginConfigField) (string, error) {
	tmp, err := os.CreateTemp("", "jiying-test-*.py")
	if err != nil {
		return "", fmt.Errorf("创建试跑文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.WriteString(code); err != nil {
		tmp.Close()
		return "", fmt.Errorf("写入试跑文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("写入试跑文件失败: %w", err)
	}
	if err := validatePythonScript(tmpName); err != nil {
		return "", err
	}
	out, err := runPythonScriptContext(tmpName, args, "", "", "app", configEnvFor(configDefaults(fields)), "")
	if err != nil {
		return "", fmt.Errorf("%s", strings.ReplaceAll(err.Error(), tmpName, name))
	}
	return strings.ReplaceAll(out, tmpName, name), nil
}

func registerScriptAuthoringAPI() {
	g := Server.Group("/jiying/api", requireLogin)
	g.POST("/script/test", requireRole(RoleMaster), requireConsoleSession, func(c *gin.Context) {
		name := strings.TrimSpace(c.PostForm("name"))
		code := c.PostForm("code")
		args := c.PostForm("args")
		out, err := DryRunScript(name, code, args)
		if err != nil {
			RecordAudit(consoleUser(c), "script.test", name, auditArgsSummary(args), "失败: "+err.Error())
			jiyingErr(c, "试跑失败: "+err.Error())
			return
		}
		RecordAudit(consoleUser(c), "script.test", name, auditArgsSummary(args), "成功")
		jiyingJSON(c, out)
	})
}
