// feature_scripts.go: 脚本功能扫描、安装、试运行、求值与路径回滚安全。
package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dop251/goja"
	"github.com/dop251/goja_nodejs/console"
	"github.com/dop251/goja_nodejs/require"
)

func runScriptFile(rel, args string) (string, error) {
	return runScriptFileCtx(rel, args, "", "", "app")
}

// runScriptFileCtx 在带会话上下文的运行时里执行脚本，便于脚本回发消息。
func runScriptFileCtx(rel, args, convID, replyTo, identity string) (string, error) {
	return runScriptFileContext(rel, args, convID, replyTo, identity, "")
}

func runScriptFileContext(rel, args, convID, replyTo, identity, webhookBody string) (string, error) {
	full := safeScriptPath(rel)
	if full == "" {
		return "", fmt.Errorf("非法脚本路径")
	}
	cfgObj, cfgEnv := pluginRuntimeConfig(filepath.Base(rel))
	if scriptLangOf(full) == "python" {
		return runPythonScriptContext(full, args, convID, replyTo, identity, cfgEnv, webhookBody)
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	return evalScriptCtxFull(string(data), args, convID, replyTo, cfgObj, webhookBody)
}

// evalScriptCtx 在独立 goja 运行时执行脚本，并暴露可选的会话级发送 API。
func evalScriptCtx(code, args, convID, replyTo string, cfg map[string]any) (string, error) {
	return evalScriptCtxFull(code, args, convID, replyTo, cfg, "")
}

func evalScriptCtxFull(code, args, convID, replyTo string, cfg map[string]any, webhookBody string) (string, error) {
	rt := goja.New()
	reg := require.NewRegistry(require.WithGlobalFolders(scriptFolders()...))
	reg.Enable(rt)
	console.Enable(rt)
	registerBasicApis(rt)
	registerSendApis(rt, convID, replyTo)
	setupCommonJS(rt)
	_ = rt.Set("args", args)
	_ = rt.Set("webhookBody", webhookBody)
	_ = rt.Set("result", "")
	if cfg == nil {
		cfg = map[string]any{}
	}
	_ = rt.Set("config", cfg)
	if _, err := runWithTimeout(rt, code, scriptTimeout); err != nil {
		return "", err
	}
	v := rt.Get("result")
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return "ok", nil
	}
	return v.String(), nil
}

// setupCommonJS 为 goja 运行时提供 CommonJS 的 module/exports 全局，
// 让脚本与技能可以自然地用 module.exports 导出，返回 module 以便取回导出值。
func setupCommonJS(rt *goja.Runtime) *goja.Object {
	module := rt.NewObject()
	exports := rt.NewObject()
	_ = module.Set("exports", exports)
	_ = rt.Set("module", module)
	_ = rt.Set("exports", exports)
	return module
}

func safeScriptPath(name string) string {
	base := filepath.Base(name)
	if base != name || base == "." || base == ".." || strings.Contains(name, "..") {
		return ""
	}
	if scriptLangOf(base) == "" {
		return ""
	}
	return filepath.Join(scriptsDir(), base)
}

func InstallScript(name, content string) error {
	full := safeScriptPath(name)
	if full == "" {
		return fmt.Errorf("只接受 scripts 目录下的 .js 或 .py 文件名")
	}
	lang := scriptLangOf(full)
	if lang == "js" && strings.Contains(content, "..") && strings.Contains(content, "readFile") {
		return fmt.Errorf("脚本含禁止路径")
	}
	if err := os.MkdirAll(scriptsDir(), 0o755); err != nil {
		return err
	}
	// 第一步：先写临时文件，在临时文件上按语言试跑，失败直接返回，线上目录保持原样。
	tmp, err := os.CreateTemp(scriptsDir(), ".install-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if lang == "python" {
		if err := validatePythonScript(tmpName); err != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("试跑失败: %w", err)
		}
		if _, err := runPythonScript(tmpName, "", "", "", "app", configEnvFor(configDefaults(ParsePluginManifest(content).Config))); err != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("试跑失败: %w", err)
		}
	} else {
		if _, err := trialRunScript(content, ""); err != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("试跑失败: %w", err)
		}
	}
	// 第二步：原子改名落到 scripts 目录，避免中途崩溃留下半个脚本。
	prev, hadPrev := readFileIfExists(full)
	if hadPrev {
		saveRevisionQuiet("script", filepath.Base(name), string(prev))
	}
	if err := os.Rename(tmpName, full); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	// 第三步：热加载进线上引擎；失败则回滚到安装前的状态。
	if ScriptEngine != nil {
		if err := ReloadScript(filepath.Base(name)); err != nil {
			rollbackScript(full, prev, hadPrev)
			return err
		}
	}
	title, scope := scriptFeatureNameScope(name, content)
	features.ensure(title, "script", filepath.Base(name), scope, false, "app")
	return nil
}

// trialRunScript 在独立 goja 运行时里试跑脚本，不接触线上引擎与命令表。
func trialRunScript(content, args string) (string, error) {
	rt := goja.New()
	reg := require.NewRegistry(require.WithGlobalFolders(scriptFolders()...))
	reg.Enable(rt)
	console.Enable(rt)
	registerBasicApis(rt)
	registerSendApis(rt, "", "")
	setupCommonJS(rt)
	fields := ParsePluginManifest(content).Config
	_ = rt.Set("args", args)
	_ = rt.Set("result", "")
	_ = rt.Set("config", configRuntimeValues(configDefaults(fields), fields))
	if _, err := runWithTimeout(rt, content, scriptTimeout); err != nil {
		return "", err
	}
	v := rt.Get("result")
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return "", nil
	}
	return v.String(), nil
}

func readFileIfExists(path string) ([]byte, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return data, true
}

// rollbackScript 恢复安装前的脚本内容；此前不存在则删除，并同步命令表。
func rollbackScript(full string, prev []byte, hadPrev bool) {
	base := filepath.Base(full)
	if hadPrev {
		_ = os.WriteFile(full, prev, 0o644)
		if ScriptEngine != nil {
			_ = ReloadScript(base)
		}
		return
	}
	_ = os.Remove(full)
	UnloadScript(base)
}
