package core

import (
	"strings"
	"testing"
)

func TestScriptConsoleTokenStableAndEncrypted(t *testing.T) {
	setupAgentBucket(t, "script-console-token")
	resetScriptConsoleTokenForTest()
	t.Cleanup(resetScriptConsoleTokenForTest)

	token := scriptConsoleToken()
	if len(token) < 32 {
		t.Fatalf("token too short: %q", token)
	}
	if !ValidateScriptConsolePassword(token) {
		t.Fatal("generated token should validate")
	}
	if ValidateScriptConsolePassword("wrong-token") {
		t.Fatal("wrong token must not validate")
	}
	raw := BucketApp.GetString(scriptConsoleTokenKey)
	if raw == "" || raw == token || !strings.HasPrefix(raw, secretEncPrefix) {
		t.Fatalf("token should be encrypted at rest, got %q", raw)
	}

	env := scriptConsoleEnv("app")
	if env["JIYING_CONSOLE_USER"] != ScriptConsoleUser || env["JIYING_CONSOLE_PASS"] != token {
		t.Fatalf("unexpected console env: %+v", env)
	}
	if _, ok := env["JIYING_ACCOUNT_BASE_URL"]; ok {
		t.Fatalf("app script must not receive account base URL: %+v", env)
	}
	if _, ok := env["JIYING_ACCOUNT_EMAIL"]; ok {
		t.Fatalf("app script must not receive account email: %+v", env)
	}

	SetUserSession("account@example.com", "tok")
	defer SetUserSession("", "")
	if err := saveAccountConns([]AccountConn{{BaseURL: "https://account.example", Email: "account@example.com", Secret: "pw"}}); err != nil {
		t.Fatal(err)
	}
	userEnv := scriptConsoleEnv("user")
	if userEnv["JIYING_ACCOUNT_BASE_URL"] != "https://account.example" || userEnv["JIYING_ACCOUNT_EMAIL"] != "account@example.com" {
		t.Fatalf("user script should receive account metadata: %+v", userEnv)
	}
	appEnv := scriptConsoleEnv("app")
	if _, ok := appEnv["JIYING_ACCOUNT_BASE_URL"]; ok {
		t.Fatalf("app script must not receive account metadata after login: %+v", appEnv)
	}

	resetScriptConsoleTokenForTest()
	if got := scriptConsoleToken(); got != token {
		t.Fatalf("token should survive reload: got %q want %q", got, token)
	}
	if out := redactSecretText("token=" + token); strings.Contains(out, token) {
		t.Fatalf("secret not redacted: %q", out)
	}
}
