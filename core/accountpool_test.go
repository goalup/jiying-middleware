package core

import (
	"bytes"
	"sync"
	"testing"
)

func setupAccountPoolBucket(t *testing.T, name string) {
	t.Helper()
	t.Setenv("JIYING_SECRET_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	t.Setenv("JIYING_DATA", t.TempDir())
	stopMsgStatsFlush()
	stopAppPool()
	b, err := MakeBucket(name, 6)
	if err != nil {
		t.Fatal(err)
	}
	BucketApp = b
	BucketApp.Delete(accountPoolKey)
	BucketApp.Delete(activeAccountEmailKey)
	BucketApp.Delete("relay_conn")
	t.Cleanup(func() {
		BucketApp.Delete(accountPoolKey)
		BucketApp.Delete(activeAccountEmailKey)
		BucketApp.Delete("relay_conn")
	})
}

func TestAccountPoolRoundTripAndSelection(t *testing.T) {
	setupAccountPoolBucket(t, "accountpool-roundtrip")
	accounts := []AccountConn{
		{BaseURL: "https://chat.example", Email: "a@example.com", Secret: "secret-a"},
		{BaseURL: "https://chat.example", Email: "b@example.com", Secret: "secret-b"},
	}
	saveAccountConns(accounts)
	setActiveAccountEmail("b@example.com")

	raw := BucketApp.GetString(accountPoolKey)
	if bytes.Contains([]byte(raw), []byte("secret-a")) || bytes.Contains([]byte(raw), []byte("secret-b")) {
		t.Fatalf("account secrets must be sealed at rest: %s", raw)
	}
	if got := CurrentAccountConn().Email; got != "b@example.com" {
		t.Fatalf("active account = %q, want b@example.com", got)
	}
	if _, err := SelectAccountConn("missing@example.com"); err == nil {
		t.Fatal("missing account must be rejected")
	}
}

func TestAccountPoolFallsBackToLegacyAccount(t *testing.T) {
	setupAccountPoolBucket(t, "accountpool-legacy")
	BucketApp.Set("relay_conn", `{"account":{"base_url":"https://chat.example","email":"legacy@example.com","secret":"legacy-secret"}}`)
	list := loadAccountConns()
	if len(list) != 1 || list[0].Email != "legacy@example.com" || list[0].Secret != "legacy-secret" {
		t.Fatalf("legacy account fallback mismatch: %+v", list)
	}
}

func TestAccountPoolInvalidJSONDoesNotFallbackToLegacy(t *testing.T) {
	setupAccountPoolBucket(t, "accountpool-invalid-json")
	BucketApp.Set(accountPoolKey, `{not-json`)
	BucketApp.Set("relay_conn", `{"account":{"base_url":"https://chat.example","email":"legacy@example.com","secret":"legacy-secret"}}`)
	list := loadAccountConns()
	if len(list) != 0 {
		t.Fatalf("non-empty invalid pool JSON must not fall back to legacy: %+v", list)
	}
}

func TestAccountPoolEmptyRawFallsBackAndTrimsLegacy(t *testing.T) {
	setupAccountPoolBucket(t, "accountpool-legacy-trim")
	BucketApp.Set("relay_conn", `{"account":{"base_url":" https://chat.example/ ","email":"  legacy@example.com  ","secret":"legacy-secret"}}`)
	list := loadAccountConns()
	if len(list) != 1 {
		t.Fatalf("empty pool key should fall back: %+v", list)
	}
	if list[0].BaseURL != "https://chat.example" || list[0].Email != "legacy@example.com" || list[0].Secret != "legacy-secret" {
		t.Fatalf("legacy fallback should trim fields: %+v", list[0])
	}
}

func TestAccountPoolMigrationPreservesLegacyAccount(t *testing.T) {
	setupAccountPoolBucket(t, "accountpool-legacy-migrate")
	BucketApp.Set("relay_conn", `{"account":{"base_url":"https://legacy.example","email":"legacy@example.com","secret":"legacy-secret"}}`)
	if err := UpsertAccountConn(AccountConn{BaseURL: "https://new.example", Email: "new@example.com", Secret: "new-secret"}); err != nil {
		t.Fatal(err)
	}
	list := loadAccountConns()
	if len(list) != 2 {
		t.Fatalf("迁移后账号数错误: %+v", list)
	}
	if legacy, ok := FindAccountConn("LEGACY@example.com"); !ok || legacy.BaseURL != "https://legacy.example" || legacy.Secret != "legacy-secret" {
		t.Fatalf("迁移丢失 legacy 账号: %+v %v", legacy, ok)
	}
	if current := CurrentAccountConn(); current.Email != "new@example.com" {
		t.Fatalf("新保存账号应成为 active: %+v", current)
	}
}

func TestSyncAccountConnDoesNotWriteLegacyAndKeepsLegacyApp(t *testing.T) {
	setupAccountPoolBucket(t, "accountpool-single-source")
	if err := saveRelayConn(RelayConn{App: AppConn{WSURL: "wss://relay.example/ws", AppID: "app-1", AppSecret: "app-secret"}}); err != nil {
		t.Fatal(err)
	}
	if err := SyncAccountConn(AccountConn{BaseURL: "https://chat.example", Email: "one@example.com", Secret: "secret"}); err != nil {
		t.Fatal(err)
	}
	legacy := loadRelayConn()
	if legacy.Account.Email != "" || legacy.Account.Secret != "" {
		t.Fatalf("账号配置不应再写入 relay_conn.account: %+v", legacy.Account)
	}
	if legacy.App.AppID != "app-1" || legacy.App.WSURL != "wss://relay.example/ws" {
		t.Fatalf("relay_conn.app 兼容信息被破坏: %+v", legacy.App)
	}
	if pooled, ok := FindAccountConn(" ONE@example.com "); !ok || pooled.Email != "one@example.com" {
		t.Fatalf("账号池精确查找失败: %+v", pooled)
	}
}

func TestSaveAccountConnsReturnsEncryptionError(t *testing.T) {
	setupAccountPoolBucket(t, "accountpool-seal-error")
	t.Setenv("JIYING_SECRET_KEY", "not-a-valid-key")
	relayKeyOnce = sync.Once{}
	relayKey = nil
	relayKeyErr = nil
	if err := saveAccountConns([]AccountConn{{BaseURL: "https://chat.example", Email: "one@example.com", Secret: "secret"}}); err == nil {
		t.Fatal("加密不可用时保存账号必须返回错误")
	}
	if err := saveRelayConn(RelayConn{Account: AccountConn{Secret: "secret"}}); err == nil {
		t.Fatal("加密不可用时保存 relay_conn 必须返回错误")
	}
	t.Cleanup(func() {
		relayKeyOnce = sync.Once{}
		relayKey = nil
		relayKeyErr = nil
	})
}

func TestCurrentAccountConfigCodeLoginDoesNotFallbackEnv(t *testing.T) {
	setupAccountPoolBucket(t, "accountpool-code-config")
	t.Setenv("JIYING_HTTP_URL", "https://env.example")
	t.Setenv("JIYING_USER_EMAIL", "env@example.com")
	t.Setenv("JIYING_USER_PASSWORD", "env-secret")
	if err := saveAccountConns([]AccountConn{{BaseURL: "https://code.example", Email: "code@example.com", CodeLogin: true}}); err != nil {
		t.Fatal(err)
	}
	setActiveAccountEmail("code@example.com")
	got := CurrentAccountConfig()
	if got.Email != "code@example.com" || got.BaseURL != "https://code.example" || !got.CodeLogin || got.Password != "" {
		t.Fatalf("验证码账号应来自账号池且不回退 env: %+v", got)
	}
}

func TestAccountProfilePersistsAcrossReload(t *testing.T) {
	setupAccountPoolBucket(t, "accountpool-profile")
	saveAccountConns([]AccountConn{{BaseURL: "https://chat.example", Email: "moli@example.com", Secret: "secret"}})

	accountProfileStore.Lock()
	accountProfileStore.loaded = false
	accountProfileStore.items = map[string]AccountProfile{}
	accountProfileStore.Unlock()
	t.Cleanup(func() {
		BucketApp.Delete(accountProfilesKey)
		accountProfileStore.Lock()
		accountProfileStore.loaded = false
		accountProfileStore.items = map[string]AccountProfile{}
		accountProfileStore.Unlock()
	})

	SaveAccountProfile(AccountProfile{Email: "moli@example.com", Nickname: "茉莉", AvatarURL: "https://cdn.example/moli.png"})
	if got := SavedAccountProfile("moli@example.com"); got.Nickname != "茉莉" || got.AvatarURL != "https://cdn.example/moli.png" {
		t.Fatalf("profile not stored: %+v", got)
	}

	// 模拟重启：清空内存后应从桶中恢复，供多账号列表展示。
	accountProfileStore.Lock()
	accountProfileStore.loaded = false
	accountProfileStore.items = map[string]AccountProfile{}
	accountProfileStore.Unlock()

	snap := AccountPoolSnapshot()
	if len(snap) != 1 || snap[0].Nickname != "茉莉" || snap[0].AvatarURL != "https://cdn.example/moli.png" {
		t.Fatalf("snapshot missing persisted profile: %+v", snap)
	}
}
