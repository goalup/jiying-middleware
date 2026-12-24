package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactSecretTextMasksStoredAndPatternSecrets(t *testing.T) {
	t.Setenv("JIYING_RES", t.TempDir())
	t.Setenv("JIYING_DATA", t.TempDir())
	t.Setenv("JIYING_SECRET_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	b, err := MakeBucket("secret-redact-test", 6)
	if err != nil {
		t.Fatal(err)
	}
	BucketApp = b
	SaveAgentConfig(AgentConfig{Enabled: true, BaseURL: "https://api.example.com/v1", APIKey: "sk-agent-secret-123456", Model: "demo"})
	saveAppConns([]AppConn{{WSURL: "wss://api.example.com/ws", AppID: "app-1", AppSecret: "app-secret-123456"}})
	saveAccountConns([]AccountConn{{BaseURL: "https://api.example.com", Email: "user@example.com", Secret: "account-secret-123456"}})

	in := strings.Join([]string{
		"agent=sk-agent-secret-123456",
		"app=app-secret-123456",
		"account=account-secret-123456",
		"Authorization: Bearer header-token-123",
		"Cookie: jiying_session=cookie-token-123",
		"https://user:pass@api.example.com/hook?token=query-token-123&safe=1",
		"key=jy_abcdefghijklmnopqrstuvwxyz",
	}, " | ")
	got := redactSecretText(in)
	for _, leaked := range []string{
		"sk-agent-secret-123456", "app-secret-123456", "account-secret-123456",
		"header-token-123", "cookie-token-123", "user:pass", "query-token-123",
		"jy_abcdefghijklmnopqrstuvwxyz",
	} {
		if strings.Contains(got, leaked) {
			t.Errorf("secret %q was not redacted: %s", leaked, got)
		}
	}
	if !strings.Contains(got, "api.example.com/hook?token=***&safe=1") {
		t.Errorf("URL path and non-sensitive query should remain readable: %s", got)
	}
}

func TestAuditAndLogsUseRedaction(t *testing.T) {
	setupAuditBucket(t, "audit-redact")
	RecordAudit("admin", "connect.app", "app-1", "Authorization: Bearer abcdef123456", "失败: token=xxxxxxxxxxxx")
	list := ListAudit(1)
	if len(list) != 1 {
		t.Fatalf("want 1 entry, got %d", len(list))
	}
	if strings.Contains(list[0].Detail, "abcdef123456") || strings.Contains(list[0].Result, "xxxxxxxxxxxx") {
		t.Fatalf("audit leaked secret: %+v", list[0])
	}

	dir := t.TempDir()
	l := Loggers{path: dir}
	l.writeToLoggers(InfoLevel, "Authorization: Bearer logtoken123456")
	raw, err := os.ReadFile(filepath.Join(dir, "latest.log"))
	if err != nil {
		// 日志文件名按日期切分，读取目录中的文件以兼容时区变化。
		entries, readErr := os.ReadDir(dir)
		if readErr != nil || len(entries) != 1 {
			t.Fatalf("read log: %v / %v", err, readErr)
		}
		raw, err = os.ReadFile(filepath.Join(dir, entries[0].Name()))
		if err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(string(raw), "logtoken123456") {
		t.Fatalf("log leaked authorization token: %s", raw)
	}
}
