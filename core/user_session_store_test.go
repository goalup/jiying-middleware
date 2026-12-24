package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUserSessionTokenRoundTrip(t *testing.T) {
	oldHome := DataHome
	DataHome = t.TempDir()
	defer func() { DataHome = oldHome }()
	savedSessions.Lock()
	savedSessions.items = map[string]savedUserSession{}
	savedSessions.Unlock()

	saveUserToken("a@example.com", "tok-123")
	token, meta, ok := loadUserToken("a@example.com")
	if !ok || token != "tok-123" || meta.LastOK == "" {
		t.Fatalf("token 保存失败: %q %+v %v", token, meta, ok)
	}
	info, err := os.Stat(filepath.Join(DataHome, "user_sessions.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("会话文件权限错误: %v %v", info, err)
	}
	savedSessions.Lock()
	delete(savedSessions.items, "a@example.com")
	savedSessions.Unlock()
	loadSavedSessions()
	if token, _, ok := loadUserToken("a@example.com"); !ok || token != "tok-123" {
		t.Fatalf("重启恢复失败: %q %v", token, ok)
	}
	clearUserToken("a@example.com")
	if _, _, ok := loadUserToken("a@example.com"); ok {
		t.Fatal("退出后 token 未清除")
	}
}

func TestSessionSnapshotUsesBoundBaseURLAndToken(t *testing.T) {
	setupAccountPoolBucket(t, "session-snapshot-bases")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var gotAuthA, gotAuthB string
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthA = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srvA.Close()
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthB = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srvB.Close()
	if err := saveAccountConns([]AccountConn{
		{BaseURL: srvA.URL, Email: "a@example.com", Secret: "pa"},
		{BaseURL: srvB.URL, Email: "b@example.com", Secret: "pb"},
	}); err != nil {
		t.Fatal(err)
	}
	SetUserSession("a@example.com", "tok-a")
	if _, err := UserCall(context.Background(), http.MethodGet, "/api/client/me", nil); err != nil {
		t.Fatal(err)
	}
	SetUserSession("b@example.com", "tok-b")
	if _, err := UserCall(context.Background(), http.MethodGet, "/api/client/me", nil); err != nil {
		t.Fatal(err)
	}
	if gotAuthA != "Bearer tok-a" || gotAuthB != "Bearer tok-b" {
		t.Fatalf("快照 token/base 错配: authA=%q authB=%q", gotAuthA, gotAuthB)
	}
}

func TestRestoreSessionRebuildsClientAndBaseURL(t *testing.T) {
	setupAccountPoolBucket(t, "session-restore")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	t.Setenv("JIYING_ACCOUNT_ENABLED", "1")
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	if err := saveAccountConns([]AccountConn{{BaseURL: srv.URL, Email: "restore@example.com", Secret: "pw", CodeLogin: true}}); err != nil {
		t.Fatal(err)
	}
	setActiveAccountEmail("restore@example.com")
	saveUserToken("restore@example.com", "tok-restore")
	clearSessionSnapshot("")
	restoreUserSessionFromStore()
	snapshot := sessionSnapshot()
	if snapshot.Email != "restore@example.com" || snapshot.BaseURL != srv.URL || snapshot.Client == nil || !snapshot.CodeLogin {
		t.Fatalf("恢复快照不完整: %+v", snapshot)
	}
	if _, err := UserCall(context.Background(), http.MethodGet, "/api/client/me", nil); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok-restore" {
		t.Fatalf("恢复后鉴权头错误: %q", gotAuth)
	}
}

func TestRestoreRejectsRemovedAccountToken(t *testing.T) {
	setupAccountPoolBucket(t, "session-restore-removed")
	setActiveAccountEmail("gone@example.com")
	saveUserToken("gone@example.com", "tok-gone")
	clearSessionSnapshot("")
	restoreUserSessionFromStore()
	if userLoggedIn() {
		t.Fatalf("账号池已删除的 token 不应恢复: %+v", sessionSnapshot())
	}
}

func TestUserCall401ClearsSnapshotAndPersistedToken(t *testing.T) {
	setupAccountPoolBucket(t, "session-401")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"expired"}}`))
	}))
	defer srv.Close()
	if err := saveAccountConns([]AccountConn{{BaseURL: srv.URL, Email: "expired@example.com", Secret: "pw"}}); err != nil {
		t.Fatal(err)
	}
	SetUserSession("expired@example.com", "tok-expired")
	saveUserToken("expired@example.com", "tok-expired")
	if _, err := UserCall(context.Background(), http.MethodGet, "/api/client/me", nil); err == nil || !strings.Contains(err.Error(), "账号会话失效") {
		t.Fatalf("401 应返回会话失效, got %v", err)
	}
	if snapshot := sessionSnapshot(); snapshot.Token != "" || snapshot.Client != nil || snapshot.BaseURL != "" {
		t.Fatalf("401 后快照未清空: %+v", snapshot)
	}
	if _, _, ok := loadUserToken("expired@example.com"); ok {
		t.Fatal("401 后落盘 token 未删除")
	}
}

func TestStaleToken401DoesNotClearNewSession(t *testing.T) {
	setupAccountPoolBucket(t, "session-401-stale")
	if err := saveAccountConns([]AccountConn{{BaseURL: "https://chat.example", Email: "same@example.com", Secret: "pw"}}); err != nil {
		t.Fatal(err)
	}
	SetUserSession("same@example.com", "tok-new")
	saveUserToken("same@example.com", "tok-new")
	if invalidateUserSessionIfToken("same@example.com", "tok-old") {
		t.Fatal("旧 token 的 401 不应清理新会话")
	}
	if snapshot := sessionSnapshot(); snapshot.Token != "tok-new" || snapshot.Client == nil {
		t.Fatalf("新会话被旧请求破坏: %+v", snapshot)
	}
}

func TestStaleAccountHealth401DoesNotClearRefreshedToken(t *testing.T) {
	setupAccountPoolBucket(t, "session-health-stale")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer tok-old" {
			close(entered)
			<-release
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"expired"}}`))
	}))
	defer srv.Close()
	if err := saveAccountConns([]AccountConn{{BaseURL: srv.URL, Email: "same@example.com", Secret: "pw"}}); err != nil {
		t.Fatal(err)
	}
	SetUserSession("same@example.com", "tok-old")
	saveUserToken("same@example.com", "tok-old")

	done := make(chan struct{})
	go func() {
		defer close(done)
		checkAccountHealth(context.Background())
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("健康检查请求未到达")
	}
	SetUserSession("same@example.com", "tok-new")
	saveUserToken("same@example.com", "tok-new")
	close(release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("健康检查未结束")
	}

	if snapshot := sessionSnapshot(); snapshot.Token != "tok-new" || snapshot.Client == nil {
		t.Fatalf("旧健康检查 401 清掉了新会话: %+v", snapshot)
	}
	if token, _, ok := loadUserToken("same@example.com"); !ok || token != "tok-new" {
		t.Fatalf("旧健康检查 401 清掉了新落盘 token: %q %v", token, ok)
	}
}

func TestRemoveAccountClearsSessionTokenAndProfile(t *testing.T) {
	setupAccountPoolBucket(t, "session-delete")
	if err := saveAccountConns([]AccountConn{
		{BaseURL: "https://a.example", Email: "a@example.com", Secret: "pa"},
		{BaseURL: "https://b.example", Email: "b@example.com", Secret: "pb"},
	}); err != nil {
		t.Fatal(err)
	}
	setActiveAccountEmail("a@example.com")
	SetUserSession("a@example.com", "tok-a")
	saveUserToken("a@example.com", "tok-a")
	SaveAccountProfile(AccountProfile{Email: "a@example.com", Nickname: "A"})
	if err := RemoveAccountConnAndSession("a@example.com"); err != nil {
		t.Fatal(err)
	}
	if snapshot := sessionSnapshot(); snapshot.Token != "" || snapshot.Client != nil {
		t.Fatalf("删除后会话未清空: %+v", snapshot)
	}
	if _, _, ok := loadUserToken("a@example.com"); ok {
		t.Fatal("删除后 token 仍存在")
	}
	if profile := SavedAccountProfile("a@example.com"); profile.Email != "" {
		t.Fatalf("删除后 profile 仍存在: %+v", profile)
	}
	if got := CurrentAccountConn().Email; got != "b@example.com" {
		t.Fatalf("删除 active 后应切换到下一账号, got %q", got)
	}
	clearSessionSnapshot("")
	restoreUserSessionFromStore()
	if userLoggedIn() {
		t.Fatalf("删除账号重启后不应恢复旧 token: %s", fmt.Sprint(sessionSnapshot().Email))
	}
}

func TestConnectionsAccountSelectResetsHealthWhenSwitchingToStoredToken(t *testing.T) {
	setupAccountPoolBucket(t, "session-select-health")
	if err := saveAccountConns([]AccountConn{
		{BaseURL: "https://a.example.com", Email: "a@example.com", Secret: "pa"},
		{BaseURL: "https://b.example.com", Email: "b@example.com", Secret: "pb"},
	}); err != nil {
		t.Fatal(err)
	}
	setActiveAccountEmail("a@example.com")
	SetUserSession("a@example.com", "tok-a")
	saveUserToken("a@example.com", "tok-a")
	saveUserToken("b@example.com", "tok-b")
	setAccountHealth("expired", "", "", "旧账号会话已失效")

	c, rec := newFormContext(http.MethodPost, "/jiying/api/connections/account/select", map[string]string{"email": "b@example.com"})
	connectionsAccountSelect(c)
	if !strings.Contains(rec.Body.String(), `"code":200`) {
		t.Fatalf("切换账号失败: %s", rec.Body.String())
	}
	if snapshot := sessionSnapshot(); snapshot.Email != "b@example.com" || snapshot.Token != "tok-b" || !userLoggedIn() {
		t.Fatalf("未切换到 B 的落盘 token: %+v", snapshot)
	}
	health := accountHealthSnapshot()
	if health.Status != "unknown" || health.Message != "账号已切换，待检查" {
		t.Fatalf("切换账号后健康状态未重置为 unknown: %+v", health)
	}
}

func TestRemoveAccountConnAndSessionNormalizesEmail(t *testing.T) {
	setupAccountPoolBucket(t, "session-delete-case")
	if err := saveAccountConns([]AccountConn{
		{BaseURL: "https://a.example.com", Email: "a@example.com", Secret: "pa"},
	}); err != nil {
		t.Fatal(err)
	}
	setActiveAccountEmail("a@example.com")
	SetUserSession("a@example.com", "tok-a")
	saveUserToken("a@example.com", "tok-a")

	if err := RemoveAccountConnAndSession("A@EXAMPLE.COM"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := loadUserToken("a@example.com"); ok {
		t.Fatal("大小写不同的邮箱删除后 token 仍残留")
	}
	if len(AccountPoolSnapshot()) != 0 {
		t.Fatalf("账号未删除: %+v", AccountPoolSnapshot())
	}
	if snapshot := sessionSnapshot(); snapshot.Token != "" || snapshot.Email != "" || snapshot.Client != nil {
		t.Fatalf("删除后会话未清空: %+v", snapshot)
	}
}
