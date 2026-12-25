package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestAgentConfigSaveRejectsPrivateAndMetadataBaseURL(t *testing.T) {
	setupAgentBucket(t, "agent-ssrf-save")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "")
	prev := LoadAgentConfig().BaseURL

	storeRec := httptest.NewRecorder()
	storeReq := httptest.NewRequest(http.MethodGet, "/", nil)
	sess, err := SessionStore.Get(storeReq, "jiying_session")
	if err != nil {
		t.Fatal(err)
	}
	sess.Values["user"] = "admin"
	if err := sess.Save(storeReq, storeRec); err != nil {
		t.Fatal(err)
	}
	cookies := storeRec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no session cookie")
	}

	for _, raw := range []string{
		"http://127.0.0.1/v1",
		"http://10.0.0.1/v1",
		"http://169.254.169.254/latest",
	} {
		form := url.Values{}
		form.Set("enabled", "true")
		form.Set("base_url", raw)
		form.Set("model", "demo")
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/jiying/api/agent/config", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		Server.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", raw, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"ok":false`) {
			t.Fatalf("%s should be rejected: %s", raw, body)
		}
		if got := LoadAgentConfig().BaseURL; got != prev {
			t.Fatalf("%s leaked into saved config: %q", raw, got)
		}
	}
}

func TestCallChatRejectsPrivateAndMetadataBaseURL(t *testing.T) {
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "")
	ctx := context.Background()
	for _, raw := range []string{
		"http://127.0.0.1/v1",
		"http://10.0.0.1/v1",
		"http://169.254.169.254/latest",
	} {
		cfg := AgentConfig{Enabled: true, BaseURL: raw, APIKey: "k", Model: "m", TimeoutSeconds: 30}
		if _, err := callChat(ctx, cfg, "m", nil, nil, ""); err == nil {
			t.Fatalf("callChat should reject %s", raw)
		}
	}
}
