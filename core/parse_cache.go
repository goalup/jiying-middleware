// parse_cache.go: 字符串键解析缓存与请求上下文副本辅助。
package core

import (
	"sync"
)

// stringKeyedCache 按「桶名 + 原始字符串」缓存已解析值；raw 变化即未命中。
type stringKeyedCache[T any] struct {
	mu     sync.RWMutex
	bucket string
	raw    string
	val    T
	ok     bool
}

func (c *stringKeyedCache[T]) lookup(bucket, raw string) (T, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var zero T
	if !c.ok || c.bucket != bucket || c.raw != raw {
		return zero, false
	}
	return c.val, true
}

func (c *stringKeyedCache[T]) store(bucket, raw string, val T) {
	c.mu.Lock()
	c.bucket = bucket
	c.raw = raw
	c.val = val
	c.ok = true
	c.mu.Unlock()
}

func bucketName() string {
	if BucketApp == nil {
		return ""
	}
	return BucketApp.String()
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneAppRolesMap(in map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(in))
	for k, inner := range in {
		out[k] = cloneStringMap(inner)
	}
	return out
}

func cloneAppConns(in []AppConn) []AppConn {
	if in == nil {
		return nil
	}
	out := make([]AppConn, len(in))
	copy(out, in)
	return out
}

func cloneAccountConns(in []AccountConn) []AccountConn {
	if in == nil {
		return nil
	}
	out := make([]AccountConn, len(in))
	copy(out, in)
	return out
}

func cloneSavedAPIKeys(in map[string]savedAPIKey) map[string]savedAPIKey {
	out := make(map[string]savedAPIKey, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneAgentConfig(cfg AgentConfig) AgentConfig {
	out := cfg
	if cfg.Fallback != nil {
		out.Fallback = append([]string(nil), cfg.Fallback...)
	}
	if cfg.AppSystems != nil {
		out.AppSystems = cloneStringMap(cfg.AppSystems)
	}
	if cfg.AppOverrides != nil {
		out.AppOverrides = make(map[string]AppAgentOverride, len(cfg.AppOverrides))
		for k, v := range cfg.AppOverrides {
			out.AppOverrides[k] = v
		}
	}
	return out
}

var (
	agentStoredCache   stringKeyedCache[AgentConfig]
	appConnsCache      stringKeyedCache[[]AppConn]
	accountConnsCache  stringKeyedCache[[]AccountConn]
	relayConnCache     stringKeyedCache[RelayConn]
	rolesCache         stringKeyedCache[map[string]string]
	appRolesCache      stringKeyedCache[map[string]map[string]string]
	mastersCache       stringKeyedCache[[]string]
	apiKeysParsedCache stringKeyedCache[apiKeyParsed]
)

type apiKeyParsed struct {
	items  map[string]savedAPIKey
	byHash map[string]string
}
