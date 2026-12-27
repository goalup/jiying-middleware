// instance.go: 实例环境开关、分片、账号/定时/钉钉通道启用判断。
package core

import (
	"os"
	"sort"
	"strings"
)

// 多实例部署时，事件台账、任务队列与连接配置都落在各实例自己的 bbolt 中。
// 跨实例无法共享这些状态，因此进程内不尝试做分布式选主，而是用静态职责划分：
//   - JIYING_APP_IDS：当前实例负责的应用，未设置表示全部应用；
//   - JIYING_ACCOUNT_ENABLED：是否运行个人账号通道，默认开启；
//   - JIYING_CRON_ENABLED：是否运行定时调度，默认开启；
//   - JIYING_DINGTALK_ENABLED：是否运行钉钉连接器，默认开启。
// 同一应用、账号或定时任务在同一时刻只应落在一个实例上。

func envFlag(name string, def bool) bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	switch raw {
	case "":
		return def
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}

// instanceID 返回当前实例标识，用于日志、状态面板与指标区分副本。
func instanceID() string {
	if id := strings.TrimSpace(os.Getenv("JIYING_INSTANCE_ID")); id != "" {
		return id
	}
	if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
		return host
	}
	return "default"
}

// appShardSet 解析 JIYING_APP_IDS。未设置时返回 nil，表示本实例承载全部应用。
func appShardSet() map[string]bool {
	raw := strings.TrimSpace(os.Getenv("JIYING_APP_IDS"))
	if raw == "" {
		return nil
	}
	out := map[string]bool{}
	for _, id := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t'
	}) {
		id = strings.ToLower(strings.TrimSpace(id))
		if id != "" {
			out[id] = true
		}
	}
	return out
}

func appShardingActive() bool {
	return len(appShardSet()) > 0
}

func appShardAllowed(appID string) bool {
	allowed := appShardSet()
	if allowed == nil {
		return true
	}
	return allowed[strings.ToLower(strings.TrimSpace(appID))]
}

func accountChannelEnabled() bool {
	return envFlag("JIYING_ACCOUNT_ENABLED", true)
}

func cronSchedulerEnabled() bool {
	return envFlag("JIYING_CRON_ENABLED", true)
}

func dingTalkChannelEnabled() bool {
	return envFlag("JIYING_DINGTALK_ENABLED", true)
}

func enabledLabel(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// instanceSnapshot 供控制台与就绪接口展示当前实例承担的职责。
func instanceSnapshot() map[string]any {
	apps := make([]string, 0)
	if allowed := appShardSet(); allowed != nil {
		for id := range allowed {
			apps = append(apps, id)
		}
		sort.Strings(apps)
	}
	return map[string]any{
		"id":               instanceID(),
		"app_ids":          apps,
		"all_apps":         appShardSet() == nil,
		"account_enabled":  accountChannelEnabled(),
		"cron_enabled":     cronSchedulerEnabled(),
		"dingtalk_enabled": dingTalkChannelEnabled(),
	}
}
