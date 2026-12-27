// feature_runtime.go: 功能执行分派、内置执行器与 HTTP 响应归一化。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"jiying/middleware/utils"
)

func executeFeature(ctx context.Context, name, args, userID, chatID string) (string, error) {
	return executeFeatureForApp(ctx, name, args, userID, chatID, appIDForConversation(chatID))
}

// executeFeatureForApp 在明确的会话与应用上下文下执行功能，供任务队列保留原始归属。
func executeFeatureForApp(ctx context.Context, name, args, userID, chatID, appID string) (string, error) {
	return executeFeatureWithContext(ctx, name, args, userID, chatID, appID, "")
}

// executeFeatureWithContext 允许任务队列把 Webhook 原始 body 作为脚本上下文传入。
func executeFeatureWithContext(ctx context.Context, name, args, userID, chatID, appID, webhookBody string) (string, error) {
	if strings.HasPrefix(name, "cron:") {
		label := strings.TrimPrefix(name, "cron:")
		if !cronTaskAllows(label, userID) {
			return "", fmt.Errorf("无权限")
		}
		return "", fmt.Errorf("定时任务请通过调度器或手动运行接口执行: %s", label)
	}
	f, ok := GetFeature(name)
	if !ok {
		return "", fmt.Errorf("功能不可用: %s", name)
	}
	appID = strings.TrimSpace(appID)
	if chatID != "" && appID == "" {
		return "", fmt.Errorf("会话归属未知，拒绝执行")
	}
	if !featureAllowedFor(userID, f, appID) {
		return "", fmt.Errorf("无权限")
	}
	if !featureAllowedForApp(f, appID) {
		return "", fmt.Errorf("该插件未授权当前应用")
	}
	if !featureAllowedForAccount(f, appID) {
		return "", fmt.Errorf("该账号身份功能未授权当前应用")
	}
	switch f.Kind {
	case "builtin":
		return runBuiltin(f.Target, args), nil
	case "http":
		traceID := newTraceID()
		body := map[string]any{"feature": name, "args": args, "user_id": userID, "trace_id": traceID}
		if f.Identity == "user" {
			if !accountChannelEnabled() {
				return "", errAccountChannelDisabled
			}
			if !userLoggedIn() {
				return "", fmt.Errorf("账号通道未登录")
			}
			body["identity"] = "user"
		}
		out, err := executeHTTPFeature(ctx, f, body)
		if err != nil {
			return normalizeFeatureResponse(out, traceID, err), err
		}
		return normalizeFeatureResponse(out, traceID, nil), nil
	case "script":
		return runScriptFileContext(f.Target, args, chatID, "", f.Identity, webhookBody)
	default:
		return "", fmt.Errorf("未知功能类型 %s", f.Kind)
	}
}

func runBuiltin(target, args string) string {
	switch target {
	case "status":
		return fmt.Sprintf("%s | %s | 任务队列就绪", jiyingState(), UserSessionStatus())
	case "logs":
		return "日志目录 " + filepath.Join(utils.GetDataHome(), "logs")
	case "help":
		return "所有人：帮助、状态、功能列表，以及已授权功能。主控：任务列表、定时列表、插件列表、安装功能、安装脚本、启用功能、停用功能、增加定时、删除定时。触发：跑 <功能名> <参数>"
	case "plugins":
		return listPluginTitles()
	case "cron":
		return listCronTitles()
	case "tasks":
		return ListTasks(20)
	default:
		return "未知内置功能 " + target + " " + args
	}
}

// normalizeFeatureResponse 把 HTTP 功能返回值统一成 {ok,code,message,data,trace_id}。
// 目标若已返回该结构则透传并补齐 trace_id；否则整体包进 data。
func normalizeFeatureResponse(raw []byte, traceID string, callErr error) string {
	envelope := map[string]any{
		"ok":       callErr == nil,
		"code":     0,
		"message":  "",
		"trace_id": traceID,
	}
	if callErr != nil {
		envelope["code"] = 1
		envelope["message"] = callErr.Error()
	}
	var parsed map[string]any
	if len(raw) > 0 && json.Unmarshal(raw, &parsed) == nil {
		if _, ok := parsed["ok"]; ok {
			if _, has := parsed["trace_id"]; !has {
				parsed["trace_id"] = traceID
			}
			out, err := json.Marshal(parsed)
			if err == nil {
				return string(out)
			}
		}
		envelope["data"] = parsed
	} else if len(raw) > 0 {
		envelope["data"] = string(raw)
	}
	out, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Sprintf("{\"ok\":false,\"code\":1,\"message\":\"响应序列化失败\",\"trace_id\":%q}", traceID)
	}
	return string(out)
}

func listPluginTitles() string {
	var names []string
	for _, f := range FunctionsSnapshot() {
		if f != nil && !f.Origin {
			st := "启用"
			if f.Disable {
				st = "停用"
			}
			names = append(names, f.Title+"("+st+")")
		}
	}
	if len(names) == 0 {
		return "没有脚本插件"
	}
	return strings.Join(names, "、")
}

func ListCronTitles() string {
	return listCronTitles()
}

func listCronTitles() string {
	if ccs == nil {
		return "没有定时任务"
	}
	ccs.RLock()
	defer ccs.RUnlock()
	if len(ccs.Pts) == 0 {
		return "没有定时任务"
	}
	var b strings.Builder
	for _, c := range ccs.Pts {
		if c == nil {
			continue
		}
		fmt.Fprintf(&b, "%s %s\n", c.Name, c.Cron)
	}
	if b.Len() == 0 {
		return "没有定时任务"
	}
	return strings.TrimSpace(b.String())
}
