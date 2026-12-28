package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	wave9PromptBody = "WAVE9_PROMPT_SECRET_BODY"
	wave9ArgsBody   = "WAVE9_ARGS_SECRET"
)

func setupConsoleBoundary(t *testing.T) {
	t.Helper()
	t.Setenv("JIYING_DATA", t.TempDir())
	t.Setenv("JIYING_SECRET_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	t.Setenv("USER_LLM_BASE_URL", "")
	t.Setenv("USER_LLM_API_KEY", "")
	t.Setenv("USER_LLM_MODEL", "")
	stopMsgStatsFlush()
	stopAppPool()
	b, err := MakeBucket("console-boundary", 6)
	if err != nil {
		t.Fatal(err)
	}
	BucketApp = b
	for _, key := range []string{apiKeysKey, rolesKey, appRolesKey, agentConfigKey, accountAIConfigKey, "jiying_audit", "masters"} {
		BucketApp.Delete(key)
	}
	t.Cleanup(func() {
		for _, key := range []string{apiKeysKey, rolesKey, appRolesKey, agentConfigKey, accountAIConfigKey, "jiying_audit", "masters"} {
			BucketApp.Delete(key)
		}
		apiKeyWindows.Lock()
		apiKeyWindows.windows = map[string]*apiKeyWindow{}
		apiKeyWindows.Unlock()
		apiKeyUsage.Lock()
		apiKeyUsage.lastSave = map[string]time.Time{}
		apiKeyUsage.Unlock()
	})
}

func consoleSessionCookies(t *testing.T, user string) []*http.Cookie {
	t.Helper()
	storeRec := httptest.NewRecorder()
	storeReq := httptest.NewRequest(http.MethodGet, "/", nil)
	sess, err := SessionStore.Get(storeReq, "jiying_session")
	if err != nil {
		t.Fatal(err)
	}
	sess.Values["user"] = user
	if err := sess.Save(storeReq, storeRec); err != nil {
		t.Fatal(err)
	}
	cookies := storeRec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no session cookie")
	}
	return cookies
}

func consoleBoundaryRequest(t *testing.T, method, path, body, token string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" || method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	Server.ServeHTTP(rec, req)
	return rec
}

func consoleBoundaryPayload(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("json: %v body=%s", err, rec.Body.String())
	}
	return payload
}

func TestMasterConsoleOnlyCodeMutationRoutes(t *testing.T) {
	setupConsoleBoundary(t)
	opsToken, _, err := CreateAPIKey("w15-ops", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	masterToken, _, err := CreateAPIKey("w15-master", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetUserRole("wave15-ops", RoleOps); err != nil {
		t.Fatal(err)
	}
	opsCookies := consoleSessionCookies(t, "wave15-ops")
	masterCookies := consoleSessionCookies(t, consoleAdminID)
	routes := []string{
		"/jiying/api/feature/install",
		"/jiying/api/feature/update",
		"/jiying/api/feature/delete",
		"/jiying/api/script/test",
		"/jiying/api/script/install",
		"/jiying/api/script/delete",
		"/jiying/api/revision/restore",
		"/jiying/api/skill/install",
		"/jiying/api/skill/delete",
		"/jiying/api/market/install",
		"/jiying/api/market/delete",
		"/jiying/api/market/publish",
	}
	for _, path := range routes {
		cases := []struct {
			name    string
			token   string
			cookies []*http.Cookie
			want    int
		}{
			{"anonymous", "", nil, http.StatusUnauthorized},
			{"ops-bearer", opsToken, nil, http.StatusForbidden},
			{"ops-session", "", opsCookies, http.StatusForbidden},
			{"master-bearer", masterToken, nil, http.StatusForbidden},
			{"master-session", "", masterCookies, http.StatusOK},
		}
		for _, tc := range cases {
			rec := consoleBoundaryRequest(t, http.MethodPost, path, "name=wave15-missing", tc.token, tc.cookies)
			if rec.Code != tc.want {
				t.Fatalf("%s %s: want %d, got %d body=%s", tc.name, path, tc.want, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestAPIKeyCannotWriteConsoleBoundary(t *testing.T) {
	setupConsoleBoundary(t)
	masterToken, _, err := CreateAPIKey("w9-master", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	opsToken, _, err := CreateAPIKey("w9-ops", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetUserRole("wave9-ops", RoleReadonly); err != nil {
		t.Fatal(err)
	}
	prevAgent := LoadAgentConfig()
	prevAccountAI := LoadAccountAIConfig()
	prevMasters := ListMasters()

	cases := []struct {
		token  string
		method string
		path   string
		body   string
	}{
		{masterToken, http.MethodPost, "/jiying/api/masters", "user=wave9-intruder"},
		{masterToken, http.MethodPost, "/jiying/api/masters/delete", "user=wave9-intruder"},
		{masterToken, http.MethodPost, "/jiying/api/roles", "user=wave9-ops&role=ops"},
		{masterToken, http.MethodPost, "/jiying/api/roles/delete", "user=wave9-ops"},
		{masterToken, http.MethodPost, "/jiying/api/app-roles", "app_id=app-1&user=wave9-ops&role=ops"},
		{masterToken, http.MethodPost, "/jiying/api/app-roles/delete", "app_id=app-1&user=wave9-ops"},
		{opsToken, http.MethodPost, "/jiying/api/connect/app", "app_id=app-1&ws_url=wss://example.test&secret=s"},
		{opsToken, http.MethodPost, "/jiying/api/connect/test-app", "app_id=app-1"},
		{opsToken, http.MethodPost, "/jiying/api/connect/account", "email=user@example.com&password=x"},
		{opsToken, http.MethodPost, "/jiying/api/connect/test-account", "email=user@example.com"},
		{opsToken, http.MethodPost, "/jiying/api/connect/account/logout", ""},
		{opsToken, http.MethodPost, "/jiying/api/connect/account/health/check", ""},
		{opsToken, http.MethodPost, "/jiying/api/connect/request-code", "email=user@example.com"},
		{opsToken, http.MethodPost, "/jiying/api/connect/login-code", "email=user@example.com&code=123456"},
		{opsToken, http.MethodPost, "/jiying/api/connections/app", "app_id=app-1&ws_url=wss://example.test&app_secret=s"},
		{opsToken, http.MethodPost, "/jiying/api/connections/app/delete", "app_id=app-1"},
		{opsToken, http.MethodPost, "/jiying/api/connections/app/default", "app_id=app-1"},
		{opsToken, http.MethodPost, "/jiying/api/connections/account/select", "email=user@example.com"},
		{opsToken, http.MethodPost, "/jiying/api/connections/account/delete", "email=user@example.com"},
		{masterToken, http.MethodPost, "/jiying/api/agent/config", "enabled=true&model=wave9-hijack"},
		{masterToken, http.MethodPost, "/jiying/api/agent/app-system", "app_id=app-1&system=hijack"},
		{masterToken, http.MethodPost, "/jiying/api/agent/app-override", "app_id=app-1&model=wave9-hijack"},
		{masterToken, http.MethodPost, "/jiying/api/account-ai/config", "enabled=true&mode=all_direct"},
		{masterToken, http.MethodPost, "/jiying/api/account-ai/preview", "text=hello"},
		{masterToken, http.MethodPost, "/jiying/api/dingtalk/config", "enabled=true"},
		{masterToken, http.MethodPost, "/jiying/api/dingtalk/start", ""},
		{masterToken, http.MethodPost, "/jiying/api/dingtalk/stop", ""},
		{masterToken, http.MethodPost, "/jiying/api/dingtalk/probe", ""},
	}
	for _, tc := range cases {
		rec := consoleBoundaryRequest(t, tc.method, tc.path, tc.body, tc.token, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "该操作需要在控制台登录后执行") {
			t.Fatalf("%s %s: want 403 console session, got %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if got := LoadAgentConfig(); got.Enabled != prevAgent.Enabled || got.Model != prevAgent.Model {
		t.Fatalf("agent config changed: %+v", got)
	}
	if got := LoadAccountAIConfig(); got.Enabled != prevAccountAI.Enabled || got.Mode != prevAccountAI.Mode {
		t.Fatalf("account-ai config changed: %+v", got)
	}
	if UserRole("wave9-ops") != RoleReadonly {
		t.Fatalf("role table changed: %s", UserRole("wave9-ops"))
	}
	if got := ListMasters(); len(got) != len(prevMasters) {
		t.Fatalf("masters changed: %v -> %v", prevMasters, got)
	}
}

func TestConsoleSessionCanWriteBoundary(t *testing.T) {
	setupConsoleBoundary(t)
	cookies := consoleSessionCookies(t, consoleAdminID)
	rec := consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/roles", "user=wave9-ops&role=ops", "", cookies)
	if rec.Code != http.StatusOK {
		t.Fatalf("console session write status=%d body=%s", rec.Code, rec.Body.String())
	}
	payload := consoleBoundaryPayload(t, rec)
	if ok, _ := payload["ok"].(bool); !ok {
		t.Fatalf("console session write failed: %s", rec.Body.String())
	}
	if UserRole("wave9-ops") != RoleOps {
		t.Fatalf("role not saved: %s", UserRole("wave9-ops"))
	}
}

func TestGetRolesSensitiveFieldsNeedConsoleMaster(t *testing.T) {
	setupConsoleBoundary(t)
	if err := SetUserRole("wave9-ops", RoleOps); err != nil {
		t.Fatal(err)
	}
	if err := AddMaster("wave9-boss"); err != nil {
		t.Fatal(err)
	}
	masterToken, _, err := CreateAPIKey("w9-master", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}

	adminRec := consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/roles", "", "", consoleSessionCookies(t, consoleAdminID))
	if adminRec.Code != http.StatusOK {
		t.Fatalf("console GET /roles status=%d body=%s", adminRec.Code, adminRec.Body.String())
	}
	adminData, _ := consoleBoundaryPayload(t, adminRec)["data"].(map[string]any)
	if adminData["me"] != RoleMaster || adminData["me_id"] != consoleAdminID {
		t.Fatalf("console GET /roles identity: %+v", adminData)
	}
	if adminData["roles"] == nil || adminData["app_roles"] == nil || adminData["masters"] == nil {
		t.Fatalf("console master missing permission fields: %+v", adminData)
	}

	keyRec := consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/roles", "", masterToken, nil)
	if keyRec.Code != http.StatusOK {
		t.Fatalf("API Key GET /roles status=%d body=%s", keyRec.Code, keyRec.Body.String())
	}
	keyData, _ := consoleBoundaryPayload(t, keyRec)["data"].(map[string]any)
	if keyData["me"] != RoleMaster {
		t.Fatalf("master API Key GET /roles me=%v want master", keyData["me"])
	}
	if meID, _ := keyData["me_id"].(string); strings.TrimSpace(meID) == "" {
		t.Fatalf("API Key GET /roles missing me_id: %+v", keyData)
	}
	if _, ok := keyData["roles"]; ok {
		t.Fatalf("API Key leaked roles: %+v", keyData)
	}
	if _, ok := keyData["app_roles"]; ok {
		t.Fatalf("API Key leaked app_roles: %+v", keyData)
	}
	if _, ok := keyData["masters"]; ok {
		t.Fatalf("API Key leaked masters: %+v", keyData)
	}
}

func assertRolesIdentity(t *testing.T, rec *httptest.ResponseRecorder, wantMe, wantMeID string, wantSensitive bool) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /roles status=%d body=%s", rec.Code, rec.Body.String())
	}
	data, _ := consoleBoundaryPayload(t, rec)["data"].(map[string]any)
	if data["me"] != wantMe {
		t.Fatalf("me=%v want %s data=%+v", data["me"], wantMe, data)
	}
	meID, _ := data["me_id"].(string)
	if strings.TrimSpace(meID) == "" {
		t.Fatalf("me_id empty: %+v", data)
	}
	if wantMeID != "" && meID != wantMeID {
		t.Fatalf("me_id=%q want %q", meID, wantMeID)
	}
	_, hasRoles := data["roles"]
	_, hasAppRoles := data["app_roles"]
	_, hasMasters := data["masters"]
	if wantSensitive {
		if !hasRoles || !hasAppRoles || !hasMasters {
			t.Fatalf("missing permission fields: %+v", data)
		}
		return
	}
	if hasRoles || hasAppRoles || hasMasters {
		t.Fatalf("unexpected permission fields: %+v", data)
	}
}

func TestGetRolesMeMatchesRequestRole(t *testing.T) {
	setupConsoleBoundary(t)
	masterToken, _, err := CreateAPIKey("w11-master", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	opsToken, _, err := CreateAPIKey("w11-ops", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	roToken, _, err := CreateAPIKey("w11-ro", RoleReadonly, 0)
	if err != nil {
		t.Fatal(err)
	}

	assertRolesIdentity(t, consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/roles", "", masterToken, nil), RoleMaster, "", false)
	assertRolesIdentity(t, consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/roles", "", opsToken, nil), RoleOps, "", false)
	assertRolesIdentity(t, consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/roles", "", roToken, nil), RoleReadonly, "", false)

	assertRolesIdentity(t, consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/roles", "", "", consoleSessionCookies(t, consoleAdminID)), RoleMaster, consoleAdminID, true)
	assertRolesIdentity(t, consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/roles", "", "", consoleSessionCookies(t, "wave11-reader")), RoleReadonly, "wave11-reader", false)
}

func TestAPIKeyKeepsAutomationRoutes(t *testing.T) {
	setupConsoleBoundary(t)
	masterToken, _, err := CreateAPIKey("w9-auto-master", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	opsToken, _, err := CreateAPIKey("w9-auto-ops", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	roToken, _, err := CreateAPIKey("w9-auto-ro", RoleReadonly, 0)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		token  string
		method string
		path   string
		body   string
	}{
		{masterToken, http.MethodGet, "/jiying/api/agent/config", ""},
		{opsToken, http.MethodGet, "/jiying/api/agent/tools", ""},
		{opsToken, http.MethodPost, "/jiying/api/agent/run", "prompt=" + wave9PromptBody},
		{roToken, http.MethodGet, "/jiying/api/account-ai/config", ""},
		{opsToken, http.MethodPost, "/jiying/api/account-ai/poll", ""},
		{masterToken, http.MethodPost, "/jiying/api/dingtalk/tool", "name=status&args={}"},
		{opsToken, http.MethodPost, "/jiying/api/feature/run", "name=帮助&args=" + wave9ArgsBody},
		{opsToken, http.MethodPost, "/jiying/api/script/run", "name=demo.js&args=" + wave9ArgsBody},
		{opsToken, http.MethodPost, "/jiying/api/skill/run", "name=demo.js&args=" + wave9ArgsBody},
	}
	for _, tc := range cases {
		rec := consoleBoundaryRequest(t, tc.method, tc.path, tc.body, tc.token, nil)
		if rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "该操作需要在控制台登录后执行") {
			t.Fatalf("%s %s blocked as console-only: %s", tc.method, tc.path, rec.Body.String())
		}
		if rec.Code == http.StatusUnauthorized {
			t.Fatalf("%s %s unauthorized: %s", tc.method, tc.path, rec.Body.String())
		}
	}
}

func TestRunAuditsOmitPromptAndArgs(t *testing.T) {
	setupConsoleBoundary(t)
	opsToken, _, err := CreateAPIKey("w9-audit-ops", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	masterToken, _, err := CreateAPIKey("w9-audit-master", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/agent/run", "prompt="+wave9PromptBody+"&conversation_id=conv-w9", opsToken, nil)
	consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/feature/run", "name=帮助&args="+wave9ArgsBody, opsToken, nil)
	consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/script/run", "name=demo.js&args="+wave9ArgsBody, opsToken, nil)
	consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/skill/run", "name=demo.js&args="+wave9ArgsBody, opsToken, nil)
	consoleBoundaryRequest(t, http.MethodPost, "/jiying/api/dingtalk/tool", "name=status&args={}", masterToken, nil)

	want := map[string]string{
		"agent.run":     auditArgsSummary(wave9PromptBody),
		"feature.run":   auditArgsSummary(wave9ArgsBody),
		"script.run":    auditArgsSummary(wave9ArgsBody),
		"skill.run":     auditArgsSummary(wave9ArgsBody),
		"dingtalk.tool": auditArgsSummary("{}"),
	}
	found := map[string]AuditEntry{}
	for _, e := range ListAudit(50) {
		if _, ok := want[e.Action]; ok {
			found[e.Action] = e
		}
		if strings.Contains(e.Detail, wave9PromptBody) || strings.Contains(e.Result, wave9PromptBody) {
			t.Fatalf("audit kept prompt body: %+v", e)
		}
		if strings.Contains(e.Detail, wave9ArgsBody) || strings.Contains(e.Result, wave9ArgsBody) {
			t.Fatalf("audit kept args body: %+v", e)
		}
	}
	for action, summary := range want {
		e, ok := found[action]
		if !ok {
			t.Fatalf("missing audit action %s", action)
		}
		if e.Detail != summary {
			t.Fatalf("%s detail=%q want %q", action, e.Detail, summary)
		}
	}
}

func TestOpenAPIMarksConsoleWritesCookieAuth(t *testing.T) {
	spec := buildOpenAPI("http://example.test", RoleMaster, false)
	paths := spec["paths"].(gin.H)
	for _, path := range []string{
		"/jiying/api/agent/config",
		"/jiying/api/roles",
		"/jiying/api/connect/app",
		"/jiying/api/account-ai/config",
		"/jiying/api/dingtalk/config",
	} {
		methods, ok := paths[path].(gin.H)
		if !ok {
			t.Fatalf("missing path %s", path)
		}
		post, ok := methods["post"].(gin.H)
		if !ok {
			t.Fatalf("%s missing POST", path)
		}
		sec, _ := post["security"].([]gin.H)
		if len(sec) != 1 || sec[0]["cookieAuth"] == nil || sec[0]["bearerAuth"] != nil {
			t.Fatalf("%s POST security=%v", path, post["security"])
		}
	}
	getRoles := paths["/jiying/api/roles"].(gin.H)["get"].(gin.H)
	sec, _ := getRoles["security"].([]gin.H)
	if len(sec) != 1 || sec[0]["bearerAuth"] == nil {
		t.Fatalf("GET /roles should keep bearerAuth, got %v", getRoles["security"])
	}
}
