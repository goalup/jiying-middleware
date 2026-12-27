// secret_redact.go: 密钥、URL 与敏感文本脱敏规则。
package core

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
)

var redactInProgress atomic.Bool

var redactPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)(authorization\s*[:=]\s*)(bearer\s+)?[^\s,;"']+`), "${1}${2}***"},
	{regexp.MustCompile(`(?i)((?:set-)?cookie\s*[:=]\s*)[^\r\n|]+`), "${1}***"},
	{regexp.MustCompile(`(?i)((?:^|[\s|,;])(?:token|access_token|refresh_token|api_key|apikey|secret|password|passwd|pwd|signature|sig|client_secret)\s*[:=]\s*)[^\s,;&|]+`), "${1}***"},
	{regexp.MustCompile(`(?i)([?&](?:token|access_token|refresh_token|api_key|apikey|key|secret|password|passwd|pwd|signature|sig|auth|authorization)=)[^&#\s]+`), "${1}***"},
	{regexp.MustCompile(`(?i)(https?://)[^/\s:@]+:[^/\s@]+@`), "${1}***:***@"},
	{regexp.MustCompile(`\bjy_[A-Za-z0-9_-]{16,}\b`), "***"},
}

// redactSecretValues 收集当前进程中可能出现在输出、日志或审计里的敏感值。
// 读取失败时忽略对应来源，保证日志路径不会因存储异常中断。
func redactSecretValues() []string {
	values := []string{CurrentAccountConfig().Password}
	if key := strings.TrimSpace(LoadAgentConfig().APIKey); key != "" {
		values = append(values, key)
	}
	for _, app := range loadAppConns() {
		values = append(values, app.AppSecret)
	}
	for _, account := range loadAccountConns() {
		values = append(values, account.Secret)
	}
	features.mu.RLock()
	for _, feature := range features.items {
		if feature != nil && feature.Kind == "http" {
			if feature.AuthSecret != "" {
				stored := strings.TrimSpace(feature.AuthSecret)
				if strings.HasPrefix(stored, secretEncPrefix) {
					if secret := strings.TrimSpace(redactDecryptSecret(stored)); secret != "" {
						values = append(values, secret)
					}
				} else {
					values = append(values, stored)
				}
			}
		}
	}
	features.mu.RUnlock()
	mcpServers.mu.Lock()
	if mcpServers.loaded && mcpServers.bucket == BucketApp {
		for _, server := range mcpServers.items {
			if server == nil || server.AuthType == "none" {
				continue
			}
			stored := strings.TrimSpace(server.AuthSecret)
			if stored == "" {
				continue
			}
			if strings.HasPrefix(stored, secretEncPrefix) {
				if secret := strings.TrimSpace(redactDecryptSecret(stored)); secret != "" {
					values = append(values, secret)
				}
			} else {
				values = append(values, stored)
			}
		}
	}
	mcpServers.mu.Unlock()
	legacy := loadRelayConn()
	values = append(values, legacy.App.AppSecret, legacy.Account.Secret)
	if BucketApp != nil {
		for _, key := range BucketApp.Keys() {
			if !strings.HasPrefix(key, pluginConfigPrefix) {
				continue
			}
			secretKeys := map[string]bool{}
			for _, field := range pluginConfigSchemaFor(strings.TrimPrefix(key, pluginConfigPrefix)) {
				if field.Type == "secret" {
					secretKeys[field.Key] = true
				}
			}
			if len(secretKeys) == 0 {
				continue
			}
			var cfg map[string]string
			if json.Unmarshal([]byte(BucketApp.GetString(key)), &cfg) != nil {
				continue
			}
			for field := range secretKeys {
				if opened := strings.TrimSpace(openSecret(cfg[field])); opened != "" {
					values = append(values, opened)
				}
			}
		}
	}
	return values
}

func redactDecryptSecret(stored string) string {
	if stored == "" || !strings.HasPrefix(stored, secretEncPrefix) {
		return stored
	}
	key, err := relaySecretKey()
	if err != nil {
		return ""
	}
	plain, _ := openWithKeyQuiet(key, stored)
	return plain
}

func redactURLSecrets(text string) string {
	// 先处理内嵌在任意文本中的 URL，再按整词处理，避免只覆盖独立字段。
	text = urlUserinfoPattern.ReplaceAllString(text, "${1}***:***@")
	return urlQuerySecretPattern.ReplaceAllString(text, "${1}***")
}

var (
	urlUserinfoPattern    = regexp.MustCompile(`(?i)\b(https?://)[^/\s:@]+:[^/\s@]+@`)
	urlQuerySecretPattern = regexp.MustCompile(`(?i)([?&](?:token|access_token|refresh_token|api_key|apikey|key|secret|password|passwd|pwd|signature|sig|auth|authorization|client_secret)=)[^&#\s]+`)
)

// redactSecretText 把可能被脚本或工具输出带出的凭据替换为 ***。
// 只替换长度足够的精确值，避免把普通短词误当成密钥。
func redactSecretText(text string) string {
	if text == "" {
		return text
	}
	// 收集密钥时可能触发存储/解密日志；嵌套调用只做模式脱敏，避免递归。
	if !redactInProgress.CompareAndSwap(false, true) {
		return redactSecretPatterns(text)
	}
	defer redactInProgress.Store(false)

	text = redactSecretPatterns(text)
	values := redactSecretValues()
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, v := range values {
		v = strings.TrimSpace(v)
		if len(v) < 6 || v == "***" {
			continue
		}
		text = strings.ReplaceAll(text, v, "***")
	}
	return text
}

func redactSecretPatterns(text string) string {
	for _, p := range redactPatterns {
		text = p.re.ReplaceAllString(text, p.repl)
	}
	text = redactURLSecrets(text)
	return text
}
