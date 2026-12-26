package core

import (
	"sync"
	"testing"
	"time"
)

func setupParseCacheBucket(t testing.TB, name string) {
	t.Helper()
	t.Setenv("JIYING_SECRET_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	t.Setenv("JIYING_DATA", t.TempDir())
	stopMsgStatsFlush()
	stopAppPool()
	relayKeyOnce = sync.Once{}
	relayKey = nil
	relayKeyErr = nil
	b, err := MakeBucket(name, 6)
	if err != nil {
		t.Fatal(err)
	}
	BucketApp = b
	BucketApp.Delete(agentConfigKey)
	BucketApp.Delete(apppoolKey)
	BucketApp.Delete(accountPoolKey)
	BucketApp.Delete("relay_conn")
	BucketApp.Delete(rolesKey)
	BucketApp.Delete(appRolesKey)
	BucketApp.Delete("masters")
	BucketApp.Delete(apiKeysKey)
	t.Cleanup(func() {
		BucketApp.Delete(agentConfigKey)
		BucketApp.Delete(apppoolKey)
		BucketApp.Delete(accountPoolKey)
		BucketApp.Delete("relay_conn")
		BucketApp.Delete(rolesKey)
		BucketApp.Delete(appRolesKey)
		BucketApp.Delete("masters")
		BucketApp.Delete(apiKeysKey)
		apiKeyWindows.Lock()
		apiKeyWindows.windows = map[string]*apiKeyWindow{}
		apiKeyWindows.Unlock()
		apiKeyUsage.Lock()
		apiKeyUsage.lastSave = map[string]time.Time{}
		apiKeyUsage.Unlock()
	})
}

func TestAgentConfigParseCacheCloneAndEnv(t *testing.T) {
	setupParseCacheBucket(t, "cache-agent-"+t.Name())
	t.Setenv("USER_LLM_MODEL", "env-a")
	t.Setenv("USER_LLM_API_KEY", "env-key-a")
	SaveAgentConfig(AgentConfig{
		Enabled:    true,
		BaseURL:    "https://llm.example/v1",
		System:     "sys",
		AppSystems: map[string]string{"app-1": "prompt-1"},
	})
	got := LoadAgentConfig()
	if got.Model != "env-a" || got.APIKey != "env-key-a" {
		t.Fatalf("env overlay on first load: %+v", got)
	}
	got.AppSystems["app-1"] = "mutated"
	got.AppSystems["app-x"] = "injected"
	t.Setenv("USER_LLM_MODEL", "env-b")
	t.Setenv("USER_LLM_API_KEY", "env-key-b")
	again := LoadAgentConfig()
	if again.Model != "env-b" || again.APIKey != "env-key-b" {
		t.Fatalf("env overlay must recompute on cache hit: %+v", again)
	}
	if again.AppSystems["app-1"] != "prompt-1" {
		t.Fatalf("cached AppSystems must be a clone: %+v", again.AppSystems)
	}
	if _, ok := again.AppSystems["app-x"]; ok {
		t.Fatalf("injected key leaked into cache: %+v", again.AppSystems)
	}
	if again.System != "sys" || again.BaseURL != "https://llm.example/v1" {
		t.Fatalf("stored fields lost: %+v", again)
	}
}

func TestAppConnsParseCacheCloneAndInvalidate(t *testing.T) {
	setupParseCacheBucket(t, "cache-appconns-"+t.Name())
	if err := saveAppConns([]AppConn{{WSURL: "wss://relay.example/ws", AppID: "app-a", AppSecret: "plain-a"}}); err != nil {
		t.Fatal(err)
	}
	list := loadAppConns()
	if len(list) != 1 || list[0].AppSecret != "plain-a" {
		t.Fatalf("first load: %+v", list)
	}
	list[0].AppSecret = "mutated"
	list[0].AppID = "mutated-id"
	cloned := loadAppConns()
	if cloned[0].AppSecret != "plain-a" || cloned[0].AppID != "app-a" {
		t.Fatalf("cache must return a clone: %+v", cloned)
	}
	if err := saveAppConns([]AppConn{{WSURL: "wss://relay.example/ws", AppID: "app-b", AppSecret: "plain-b"}}); err != nil {
		t.Fatal(err)
	}
	updated := loadAppConns()
	if len(updated) != 1 || updated[0].AppID != "app-b" || updated[0].AppSecret != "plain-b" {
		t.Fatalf("raw change must miss cache: %+v", updated)
	}
}

func TestAccountConnsParseCacheCloneAndInvalidate(t *testing.T) {
	setupParseCacheBucket(t, "cache-accts-"+t.Name())
	if err := saveAccountConns([]AccountConn{{BaseURL: "https://chat.example", Email: "a@example.com", Secret: "secret-a"}}); err != nil {
		t.Fatal(err)
	}
	list := loadAccountConns()
	list[0].Secret = "mutated"
	again := loadAccountConns()
	if again[0].Secret != "secret-a" {
		t.Fatalf("account cache must clone: %+v", again)
	}
	if err := saveAccountConns([]AccountConn{{BaseURL: "https://chat.example", Email: "b@example.com", Secret: "secret-b"}}); err != nil {
		t.Fatal(err)
	}
	updated := loadAccountConns()
	if updated[0].Email != "b@example.com" || updated[0].Secret != "secret-b" {
		t.Fatalf("account raw change must miss cache: %+v", updated)
	}
}

func TestRolesParseCacheCloneAndInvalidate(t *testing.T) {
	setupParseCacheBucket(t, "cache-roles-"+t.Name())
	if err := SetUserRole("ops1", RoleOps); err != nil {
		t.Fatal(err)
	}
	if got := UserRole("ops1"); got != RoleOps {
		t.Fatalf("role=%q", got)
	}
	roles := loadRoles()
	roles["ops1"] = RoleMaster
	if loadRoles()["ops1"] != RoleOps {
		t.Fatal("loadRoles must return a clone")
	}
	if err := SetUserRole("ops1", RoleReadonly); err != nil {
		t.Fatal(err)
	}
	if got := UserRole("ops1"); got != RoleReadonly {
		t.Fatalf("updated role=%q", got)
	}
	BucketApp.Set("masters", "boss")
	if !IsMaster("boss") || UserRole("boss") != RoleMaster {
		t.Fatal("masters cache miss after write")
	}
	BucketApp.Set("masters", "other")
	if IsMaster("boss") {
		t.Fatal("masters cache must invalidate when raw changes")
	}
}

func TestAPIKeyParseCacheVerifyAndClone(t *testing.T) {
	setupParseCacheBucket(t, "cache-apikey-"+t.Name())
	token, item, err := CreateAPIKey("cache-key", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := verifyAPIKey(token)
	if got == nil || got.ID != item.ID {
		t.Fatal("token should verify")
	}
	keys := loadAPIKeys()
	delete(keys, item.ID)
	if _, ok := loadAPIKeys()[item.ID]; !ok {
		t.Fatal("loadAPIKeys must return a clone")
	}
	got.Label = "mutated"
	if again := verifyAPIKey(token); again == nil || again.Label == "mutated" {
		t.Fatalf("verify must not share cached record: %+v", again)
	}
	if verifyAPIKey(token+"x") != nil {
		t.Fatal("wrong token must fail")
	}

	rawAfterFirst := BucketApp.GetString(apiKeysKey)
	if verifyAPIKey(token) == nil {
		t.Fatal("second verify")
	}
	if BucketApp.GetString(apiKeysKey) != rawAfterFirst {
		t.Fatal("LastUsedAt must stay throttled within a minute")
	}

	apiKeysMu.Lock()
	stored := loadAPIKeys()
	cur := stored[item.ID]
	cur.ExpiresAt = time.Now().Add(-time.Hour).Format(time.RFC3339)
	stored[item.ID] = cur
	saveAPIKeys(stored)
	apiKeysMu.Unlock()
	if verifyAPIKey(token) != nil {
		t.Fatal("expired key must still be rejected after cache")
	}
}

func TestParseCacheConcurrentReads(t *testing.T) {
	setupParseCacheBucket(t, "cache-race-"+t.Name())
	SaveAgentConfig(AgentConfig{Enabled: true, BaseURL: "https://llm.example/v1", APIKey: "k", Model: "m", AppSystems: map[string]string{"a": "p"}})
	if err := saveAppConns([]AppConn{{WSURL: "wss://relay.example/ws", AppID: "app-a", AppSecret: "s"}}); err != nil {
		t.Fatal(err)
	}
	if err := SetUserRole("ops1", RoleOps); err != nil {
		t.Fatal(err)
	}
	token, _, err := CreateAPIKey("race-key", RoleReadonly, 0)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				cfg := LoadAgentConfig()
				if cfg.Model != "m" {
					t.Errorf("agent model=%q", cfg.Model)
					return
				}
				if len(loadAppConns()) != 1 {
					t.Errorf("app conns")
					return
				}
				if UserRole("ops1") != RoleOps {
					t.Errorf("role")
					return
				}
				if verifyAPIKey(token) == nil {
					t.Errorf("apikey")
					return
				}
			}
		}()
	}
	wg.Wait()
}

func benchParseCacheSetup(b *testing.B) string {
	b.Helper()
	setupParseCacheBucket(b, "bench-"+b.Name())
	SaveAgentConfig(AgentConfig{
		Enabled:    true,
		BaseURL:    "https://llm.example/v1",
		APIKey:     "bench-key",
		Model:      "gpt-4o-mini",
		System:     "sys",
		AppSystems: map[string]string{"app-1": "prompt"},
		Fallback:   []string{"backup"},
	})
	if err := saveAppConns([]AppConn{
		{WSURL: "wss://relay.example/ws", AppID: "app-a", AppSecret: "secret-a"},
		{WSURL: "wss://relay.example/ws", AppID: "app-b", AppSecret: "secret-b"},
	}); err != nil {
		b.Fatal(err)
	}
	if err := SetUserRole("ops1", RoleOps); err != nil {
		b.Fatal(err)
	}
	token, _, err := CreateAPIKey("bench-key", RoleOps, 0)
	if err != nil {
		b.Fatal(err)
	}
	return token
}

func BenchmarkLoadAgentConfig(b *testing.B) {
	benchParseCacheSetup(b)
	_ = LoadAgentConfig()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cfg := LoadAgentConfig()
		if !cfg.Enabled || cfg.Model == "" {
			b.Fatal(cfg)
		}
	}
}

func BenchmarkLoadAppConns(b *testing.B) {
	benchParseCacheSetup(b)
	_ = loadAppConns()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list := loadAppConns()
		if len(list) != 2 {
			b.Fatal(list)
		}
	}
}

func BenchmarkUserRole(b *testing.B) {
	benchParseCacheSetup(b)
	_ = UserRole("ops1")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if UserRole("ops1") != RoleOps {
			b.Fatal("role")
		}
	}
}

func BenchmarkVerifyAPIKey(b *testing.B) {
	token := benchParseCacheSetup(b)
	if verifyAPIKey(token) == nil {
		b.Fatal("warmup")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if verifyAPIKey(token) == nil {
			b.Fatal("verify")
		}
	}
}
