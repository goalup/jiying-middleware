// avatar_url.go: 将即应上游返回的相对头像/资源路径解析为控制台可加载的绝对地址。
package core

import (
	"net/url"
	"strings"
)

// upstreamOrigin 从账号 HTTP 地址或应用 WebSocket 地址提取浏览器可访问的源。
// ws/wss 分别映射为 http/https；地址非法时返回空串，调用方保留原值或空值。
func upstreamOrigin(base string) (string, string) {
	base = strings.TrimSpace(base)
	if base == "" {
		return "", ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", ""
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	case "http", "https":
	default:
		return "", ""
	}
	return scheme, u.Host
}

// resolveUpstreamAssetURL 把相对路径按上游源解析为绝对 URL；绝对地址与 data:image 原样保留。
// 非法协议（javascript:/vbscript: 等）和不带源可用的相对路径返回空串，避免输出不可控地址。
func resolveUpstreamAssetURL(base, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:image/") {
		return raw
	}
	scheme, host := upstreamOrigin(base)
	if scheme == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		return scheme + ":" + raw
	}
	if strings.HasPrefix(raw, "/") {
		return scheme + "://" + host + raw
	}
	if strings.Contains(raw, ":") {
		return ""
	}
	return scheme + "://" + host + "/" + strings.TrimLeft(raw, "./")
}

// normalizeConversationAssets 就地规范化上游会话行中的头像字段（会话、成员、项目）。
func normalizeConversationAssets(conv map[string]any, base string) {
	if conv == nil || strings.TrimSpace(base) == "" {
		return
	}
	if v, ok := conv["avatar"].(string); ok {
		conv["avatar"] = resolveUpstreamAssetURL(base, v)
	}
	for _, key := range []string{"members", "projects"} {
		list, ok := conv[key].([]any)
		if !ok {
			continue
		}
		for _, item := range list {
			row, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if v, ok := row["avatar"].(string); ok {
				row["avatar"] = resolveUpstreamAssetURL(base, v)
			}
		}
	}
	for _, key := range []string{"peer", "user", "target", "contact"} {
		if row, ok := conv[key].(map[string]any); ok {
			if v, ok := row["avatar"].(string); ok {
				row["avatar"] = resolveUpstreamAssetURL(base, v)
			}
		}
	}
}

// currentAccountBaseURL 返回当前账号上游源：优先登录会话快照，其次连接池/环境配置。
func currentAccountBaseURL() string {
	if base := strings.TrimRight(strings.TrimSpace(sessionSnapshot().BaseURL), "/"); base != "" {
		return base
	}
	return strings.TrimRight(strings.TrimSpace(CurrentAccountConfig().BaseURL), "/")
}
