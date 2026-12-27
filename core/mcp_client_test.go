package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type mockMCPRemote struct {
	server      *httptest.Server
	authCalls   atomic.Int32
	pageTwoHits atomic.Int32
	toolCalls   atomic.Int32
	nextCursor  string
	tools       []map[string]any
	callResult  func(name string, args map[string]any) (string, bool)
}

func newMockMCPRemote(t *testing.T, requireAuth func(*http.Request) bool) *mockMCPRemote {
	t.Helper()
	mock := &mockMCPRemote{
		tools: []map[string]any{{
			"name":        "lookup_item",
			"description": "查询外部条目",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "关键词"},
				},
				"required": []string{"query"},
			},
		}},
	}
	mock.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if requireAuth != nil && !requireAuth(r) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("secret token=" + r.Header.Get("X-Test-Secret")))
			return
		}
		mock.authCalls.Add(1)
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"invalid"}}`))
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		id := req.ID
		writeResult := func(result any) {
			raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "result": result})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(raw)
		}
		switch req.Method {
		case "initialize":
			writeResult(map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "mock-mcp", "version": "1.2.3"},
			})
		case "tools/list":
			var params struct {
				Cursor string `json:"cursor"`
			}
			_ = json.Unmarshal(req.Params, &params)
			if mock.nextCursor != "" && params.Cursor == mock.nextCursor {
				mock.pageTwoHits.Add(1)
				writeResult(map[string]any{"tools": []map[string]any{{
					"name": "second_tool", "description": "第二页工具",
					"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
				}}})
				return
			}
			result := map[string]any{"tools": mock.tools}
			if mock.nextCursor != "" {
				result["nextCursor"] = mock.nextCursor
			}
			writeResult(result)
		case "tools/call":
			mock.toolCalls.Add(1)
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &params)
			text := "ok"
			isError := false
			if mock.callResult != nil {
				text, isError = mock.callResult(params.Name, params.Arguments)
			}
			writeResult(map[string]any{
				"content": []map[string]any{{"type": "text", "text": text}},
				"isError": isError,
			})
		default:
			writeResult(map[string]any{})
		}
	}))
	t.Cleanup(mock.server.Close)
	return mock
}

func setupMCPClientTest(t *testing.T, name string) {
	t.Helper()
	setupAgentBucket(t, name)
	resetMCPServersForTest()
	t.Cleanup(resetMCPServersForTest)
}

func TestMCPClientCRUDAndSecretIsolation(t *testing.T) {
	setupMCPClientTest(t, "mcp-client-crud")
	first, err := CreateMCPServerConfig(MCPServerConfig{
		Name: "外部服务", URL: "https://example.com/mcp", AuthType: "bearer",
		AuthSecret: "plain-secret-value", Enabled: true, TimeoutSeconds: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first.ID, "mcp_") || !first.view().HasSecret {
		t.Fatalf("创建结果未脱敏或 ID 异常: %+v", first)
	}
	firstView, _ := json.Marshal(first.view())
	if strings.Contains(string(firstView), "plain-secret-value") {
		t.Fatalf("视图泄露 secret: %s", firstView)
	}
	raw := BucketApp.GetString(mcpClientBucketKey)
	if strings.Contains(raw, "plain-secret-value") || !strings.Contains(raw, secretEncPrefix) {
		t.Fatalf("密钥必须以密文落盘: %s", raw)
	}
	views := ListMCPServerViews()
	encoded, _ := json.Marshal(views)
	if len(views) != 1 || strings.Contains(string(encoded), "plain-secret-value") {
		t.Fatalf("列表泄露 secret: %s", encoded)
	}
	if _, err := UpdateMCPServerConfig(first.ID, mcpServerPatch{}, secretEncPrefix+"forged", false); err == nil {
		t.Fatal("更新时传入 enc:v1: 前缀应被拒绝")
	}
	stored, _ := getMCPServerConfig(first.ID)
	if got, err := openMCPServerSecret(stored); err != nil || got != "plain-secret-value" {
		t.Fatalf("拒绝伪密文更新后应保留原 secret: got=%q err=%v", got, err)
	}
	enabled := false
	timeout := 12
	updated, err := UpdateMCPServerConfig(first.ID, mcpServerPatch{
		Name: ptrString("外部服务 2"), Enabled: &enabled, TimeoutSeconds: &timeout,
	}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled || updated.TimeoutSeconds != 12 || !updated.view().HasSecret {
		t.Fatalf("更新字段异常: %+v", updated)
	}
	stored, _ = getMCPServerConfig(first.ID)
	if got, err := openMCPServerSecret(stored); err != nil || got != "plain-secret-value" {
		t.Fatalf("留空更新应保持原 secret: got=%q err=%v", got, err)
	}
	updated, err = UpdateMCPServerConfig(first.ID, mcpServerPatch{}, "new-secret-value", false)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ = getMCPServerConfig(first.ID)
	if got, _ := openMCPServerSecret(stored); got != "new-secret-value" {
		t.Fatalf("替换 secret 失败: %q", got)
	}
	authNone := "none"
	if _, err := UpdateMCPServerConfig(first.ID, mcpServerPatch{AuthType: &authNone}, "-", false); err != nil {
		t.Fatal(err)
	}
	updated, _ = getMCPServerConfig(first.ID)
	if updated.view().HasSecret {
		t.Fatal("传入 - 应清除 secret")
	}
	authBearer := "bearer"
	if _, err := UpdateMCPServerConfig(first.ID, mcpServerPatch{AuthType: &authBearer}, "third-secret", false); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateMCPServerConfig(first.ID, mcpServerPatch{AuthType: &authNone}, "", true); err != nil {
		t.Fatal(err)
	}
	updated, _ = getMCPServerConfig(first.ID)
	if updated.view().HasSecret {
		t.Fatal("clearSecret 应清除 secret")
	}
	if err := DeleteMCPServerConfig(first.ID); err != nil {
		t.Fatal(err)
	}
	if len(ListMCPServerViews()) != 0 {
		t.Fatal("删除后列表仍存在")
	}
	if err := DeleteMCPServerConfig(first.ID); err == nil {
		t.Fatal("删除不存在服务应返回错误")
	}
}

func ptrString(s string) *string { return &s }

func TestMCPClientRejectsInvalidConfigAndSSRF(t *testing.T) {
	setupMCPClientTest(t, "mcp-client-invalid")
	cases := []MCPServerConfig{
		{Name: "", URL: "https://example.com/mcp"},
		{Name: strings.Repeat("名", 65), URL: "https://example.com/mcp"},
		{Name: "bad-url", URL: "ftp://example.com/mcp"},
		{Name: "userinfo", URL: "https://user:pass@example.com/mcp"},
		{Name: "metadata", URL: "http://169.254.169.254/latest/meta-data"},
		{Name: "priv", URL: "http://127.0.0.1/mcp"},
		{Name: "bad-auth", URL: "https://example.com/mcp", AuthType: "oauth"},
		{Name: "secret-missing", URL: "https://example.com/mcp", AuthType: "bearer"},
		{Name: "danger-header", URL: "https://example.com/mcp", AuthType: "header", AuthHeader: "Host", AuthSecret: "x"},
	}
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "")
	before := len(ListMCPServerViews())
	if _, err := CreateMCPServerConfig(MCPServerConfig{Name: "enc-prefix", URL: "https://example.com/mcp", AuthType: "bearer", AuthSecret: secretEncPrefix + "forged"}); err == nil {
		t.Fatal("enc:v1: 前缀的伪密文应被拒绝")
	}
	if after := len(ListMCPServerViews()); after != before {
		t.Fatalf("拒绝伪密文后列表不应新增: before=%d after=%d", before, after)
	}
	for _, tc := range cases {
		if _, err := CreateMCPServerConfig(tc); err == nil {
			t.Fatalf("非法配置应被拒绝: %+v", tc)
		}
	}
}

func TestMCPClientAuthModesPaginationAndCall(t *testing.T) {
	setupMCPClientTest(t, "mcp-client-protocol")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var authMu sync.Mutex
	var gotAuth, gotHeader string
	mock := newMockMCPRemote(t, func(r *http.Request) bool {
		authMu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotHeader = r.Header.Get("X-Test-Secret")
		authMu.Unlock()
		switch r.Header.Get("X-Auth-Mode") {
		default:
			return true
		}
	})
	mock.nextCursor = "page-2"
	mock.tools = append(mock.tools, map[string]any{"name": "", "description": "skip"})
	mock.callResult = func(name string, args map[string]any) (string, bool) {
		switch name {
		case "lookup_item":
			return "查询结果 token=secret-123 Authorization: Bearer secret-123", false
		case "is_error":
			return "远端报错 secret-123", true
		default:
			return "ok", false
		}
	}
	mock.tools = append(mock.tools, map[string]any{"name": "is_error", "description": "", "inputSchema": nil})
	for _, mode := range []struct {
		authType, header, secret string
	}{
		{"none", "", ""},
		{"bearer", "", "secret-123"},
		{"header", "X-Test-Secret", "secret-123"},
	} {
		cfg := MCPServerConfig{
			Name: "mock-" + mode.authType, URL: mock.server.URL + "/mcp",
			AuthType: mode.authType, AuthHeader: mode.header, AuthSecret: mode.secret,
			Enabled: true, TimeoutSeconds: 5,
		}
		item, err := CreateMCPServerConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		hs, _, err := mcpClientHandshake(ctx, item)
		cancel()
		if err != nil {
			t.Fatalf("handshake failed mode=%s: %v", mode.authType, err)
		}
		if hs.ProtocolVersion != "2025-03-26" || len(hs.Tools) != 3 {
			t.Fatalf("握手结果异常: %+v", hs)
		}
		if hs.ServerInfo["name"] != "mock-mcp" {
			t.Fatalf("serverInfo 异常: %+v", hs.ServerInfo)
		}
		authMu.Lock()
		switch mode.authType {
		case "none":
			if gotAuth != "" || gotHeader != "" {
				t.Fatalf("none 模式不应带鉴权头: auth=%q header=%q", gotAuth, gotHeader)
			}
		case "bearer":
			if gotAuth != "Bearer secret-123" {
				t.Fatalf("bearer 鉴权头错误: %q", gotAuth)
			}
		case "header":
			if gotHeader != "secret-123" {
				t.Fatalf("自定义 Header 错误: %q", gotHeader)
			}
		}
		authMu.Unlock()
		out := callMCPRemoteTool(context.Background(), item, "lookup_item", `{"query":"x"}`)
		if !strings.Contains(out, "查询结果") || (mode.secret != "" && strings.Contains(out, "secret-123")) {
			t.Fatalf("成功结果应脱敏: %q", out)
		}
		failed := callMCPRemoteTool(context.Background(), item, "is_error", `{}`)
		if !strings.HasPrefix(failed, "FAILED:") || (mode.secret != "" && strings.Contains(failed, "secret-123")) {
			t.Fatalf("isError 应失败且脱敏: %q", failed)
		}
		if missing := callMCPRemoteTool(context.Background(), item, "missing_tool", `{}`); !strings.HasPrefix(missing, "FAILED:") {
			t.Fatalf("远端不存在工具应失败: %q", missing)
		}
		// 清理，避免影响下一模式。
		_ = DeleteMCPServerConfig(item.ID)
	}
	if mock.pageTwoHits.Load() == 0 {
		t.Fatal("分页第二页未被请求")
	}
	cfg, _ := CreateMCPServerConfig(MCPServerConfig{Name: "mock-bad-json", URL: mock.server.URL + "/mcp", Enabled: true, TimeoutSeconds: 3})
	// 非法 JSON / 超时 / 非 2xx 用独立服务器验证。
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{not-json"))
	}))
	defer bad.Close()
	badCfg, err := CreateMCPServerConfig(MCPServerConfig{Name: "mock-bad", URL: bad.URL, Enabled: true, TimeoutSeconds: 2})
	if err != nil {
		t.Fatal(err)
	}
	if out := callMCPRemoteTool(context.Background(), badCfg, "lookup_item", `{}`); !strings.HasPrefix(out, "FAILED:") {
		t.Fatalf("非法 JSON 应转失败文本: %q", out)
	}
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
	}))
	defer slow.Close()
	slowCfg, err := CreateMCPServerConfig(MCPServerConfig{Name: "mock-slow", URL: slow.URL, Enabled: true, TimeoutSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	if out := callMCPRemoteTool(context.Background(), slowCfg, "lookup_item", `{}`); !strings.HasPrefix(out, "FAILED:") {
		t.Fatalf("超时应转失败文本: %q", out)
	}
	_ = cfg
}

func TestMCPClientFailClosedSecretAndResponseLimit(t *testing.T) {
	setupMCPClientTest(t, "mcp-client-failclosed")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	mock := newMockMCPRemote(t, nil)
	cfg, err := CreateMCPServerConfig(MCPServerConfig{Name: "broken", URL: mock.server.URL + "/mcp", AuthType: "bearer", AuthSecret: "broken-secret", Enabled: true, TimeoutSeconds: 2})
	if err != nil {
		t.Fatal(err)
	}
	// 人为改为不可解密密文，调用必须失败关闭且不发请求。
	cfg.AuthSecret = "enc:v1:not-a-valid-ciphertext"
	mcpServers.mu.Lock()
	mcpServers.items[cfg.ID] = cfg
	mcpServers.mu.Unlock()
	before := mock.authCalls.Load()
	out := callMCPRemoteTool(context.Background(), cfg, "lookup_item", `{}`)
	if !strings.HasPrefix(out, "FAILED:") || mock.authCalls.Load() != before {
		t.Fatalf("解密失败必须 fail-closed: out=%q calls=%d", out, mock.authCalls.Load()-before)
	}
	// 响应体上限：返回 2 MiB 以上。
	large := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}` + strings.Repeat(" ", mcpClientMaxResponse)))
	}))
	defer large.Close()
	largeCfg, _ := CreateMCPServerConfig(MCPServerConfig{Name: "large", URL: large.URL, Enabled: true, TimeoutSeconds: 2})
	if out := callMCPRemoteTool(context.Background(), largeCfg, "lookup_item", `{}`); !strings.Contains(out, "上限") {
		t.Fatalf("超限响应应失败: %q", out)
	}
}

func TestMCPClientAgentToolExposureAndExecution(t *testing.T) {
	setupMCPClientTest(t, "mcp-client-agent")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	mock := newMockMCPRemote(t, nil)
	mock.callResult = func(name string, args map[string]any) (string, bool) {
		return fmt.Sprintf("result:%v key=agent-secret", args["query"]), false
	}
	cfg, err := CreateMCPServerConfig(MCPServerConfig{
		Name: "外部查询", URL: mock.server.URL + "/mcp", AuthType: "bearer",
		AuthSecret: "agent-secret", Enabled: true, TimeoutSeconds: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	masterDefs, masterIndex, masterNames := buildAgentToolsForApp("system", "")
	normalDefs, normalIndex, normalNames := buildAgentToolsForApp("normal-user", "")
	var toolName, feature string
	for _, item := range masterNames {
		server, remote, ok := parseMCPRemoteToolFeature(item.Feature)
		if ok && server == cfg.ID && remote == "lookup_item" {
			toolName, feature = item.Name, item.Feature
			break
		}
	}
	if toolName == "" || feature == "" {
		t.Fatalf("主控应发现外部工具: names=%+v index=%+v", masterNames, masterIndex)
	}
	if len(toolName) > 64 || !strings.HasPrefix(toolName, "mcp_") || toolName != stableMCPRemoteToolName(cfg.ID, "lookup_item", map[string]bool{}) {
		t.Fatalf("工具名不稳定或不符合限制: %q", toolName)
	}
	if !strings.Contains(fmt.Sprint(masterDefs), "外部 MCP") || !strings.Contains(fmt.Sprint(masterDefs), "query") {
		t.Fatalf("工具描述或 schema 透传失败: %+v", masterDefs)
	}
	normalText := fmt.Sprintf("%v %v %v", normalDefs, normalIndex, normalNames)
	if strings.Contains(normalText, "mcp_remote:") || strings.Contains(normalText, "lookup_item") {
		t.Fatalf("普通用户不应看到外部工具: %s", normalText)
	}
	out := runAgentTool(context.Background(), feature, `{"query":"hello"}`, "system", "conv-mcp")
	if !strings.Contains(out, "result:hello") || strings.Contains(out, "agent-secret") {
		t.Fatalf("外部工具结果异常或未脱敏: %q", out)
	}
	denied := runAgentTool(context.Background(), feature, `{"query":"hello"}`, "normal-user", "conv-mcp")
	if !strings.HasPrefix(denied, "FAILED:") {
		t.Fatalf("普通用户调用应被拒绝: %q", denied)
	}
	cfgPath, _ := getMCPServerConfig(cfg.ID)
	cfgPath.Enabled = false
	mcpServers.mu.Lock()
	mcpServers.items[cfg.ID] = cfgPath
	mcpServers.mu.Unlock()
	disabled := runAgentTool(context.Background(), feature, `{"query":"hello"}`, "system", "conv-mcp")
	if !strings.HasPrefix(disabled, "FAILED:") {
		t.Fatalf("停用服务调用应失败: %q", disabled)
	}
	audit := findAuditAction(t, "mcp.client.call")
	if audit.Action != "mcp.client.call" || strings.Contains(audit.Detail, "agent-secret") || strings.Contains(audit.Result, "agent-secret") {
		t.Fatalf("审计未记录或泄露 secret: %+v", audit)
	}
}

func mcpClientConsolePost(t *testing.T, path, body string, cookies []*http.Cookie, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	Server.ServeHTTP(rec, req)
	return rec
}

func TestMCPClientManagementAPI(t *testing.T) {
	setupMCPClientTest(t, "mcp-client-api")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	mock := newMockMCPRemote(t, nil)
	mock.nextCursor = "page-2"
	masterCookies := consoleSessionCookies(t, consoleAdminID)
	opsCookies := consoleSessionCookies(t, "mcp-client-ops")
	if err := SetUserRole("mcp-client-ops", RoleOps); err != nil {
		t.Fatal(err)
	}
	masterToken, _, err := CreateAPIKey("mcp-client-master", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	// 未登录、非主控与 API Key 均不能访问浏览器会话管理面。
	if rec := mcpClientConsolePost(t, "/jiying/api/mcp/servers",
		"name=bad&url=https%3A%2F%2Fexample.com%2Fmcp", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401: %d %s", rec.Code, rec.Body.String())
	}
	if rec := mcpClientConsolePost(t, "/jiying/api/mcp/servers",
		"name=bad&url=https%3A%2F%2Fexample.com%2Fmcp", opsCookies, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("非主控应 403: %d %s", rec.Code, rec.Body.String())
	}
	if rec := mcpClientConsolePost(t, "/jiying/api/mcp/servers",
		"name=bad&url=https%3A%2F%2Fexample.com%2Fmcp", nil, masterToken); rec.Code != http.StatusForbidden {
		t.Fatalf("API Key 应被会话限制拒绝: %d %s", rec.Code, rec.Body.String())
	}
	body := "name=" + "API服务" + "&url=" + mock.server.URL + "%2Fmcp&auth_type=bearer&auth_secret=api-secret-123&enabled=true&timeout_seconds=8"
	created := mcpClientConsolePost(t, "/jiying/api/mcp/servers", body, masterCookies, "")
	if created.Code != http.StatusOK || strings.Contains(created.Body.String(), "api-secret-123") {
		t.Fatalf("创建响应异常或泄露 secret: %d %s", created.Code, created.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Server mcpServerView `json:"server"`
		} `json:"data"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &resp); err != nil || resp.Code != 200 || resp.Data.Server.ID == "" || !resp.Data.Server.HasSecret {
		t.Fatalf("创建响应格式异常: %s", created.Body.String())
	}
	id := resp.Data.Server.ID
	req := httptest.NewRequest(http.MethodGet, "/jiying/api/mcp/servers", nil)
	for _, cookie := range masterCookies {
		req.AddCookie(cookie)
	}
	listRec := httptest.NewRecorder()
	Server.ServeHTTP(listRec, req)
	if listRec.Code != http.StatusOK || strings.Contains(listRec.Body.String(), "api-secret-123") || !strings.Contains(listRec.Body.String(), id) {
		t.Fatalf("列表响应异常: %d %s", listRec.Code, listRec.Body.String())
	}
	tested := mcpClientConsolePost(t, "/jiying/api/mcp/servers/test", "id="+id, masterCookies, "")
	if tested.Code != http.StatusOK || !strings.Contains(tested.Body.String(), `"protocol_version"`) || !strings.Contains(tested.Body.String(), `"tool_count":2`) {
		t.Fatalf("测试接口响应异常: %d %s", tested.Code, tested.Body.String())
	}
	if strings.Contains(tested.Body.String(), "api-secret-123") {
		t.Fatal("测试接口不应泄露 secret")
	}
	deleted := mcpClientConsolePost(t, "/jiying/api/mcp/servers/delete", "id="+id, masterCookies, "")
	if deleted.Code != http.StatusOK || !strings.Contains(deleted.Body.String(), `"ok":true`) {
		t.Fatalf("删除接口响应异常: %d %s", deleted.Code, deleted.Body.String())
	}
	audit := findAuditAction(t, "mcp.server.delete")
	if audit.Action != "mcp.server.delete" || audit.Target != id {
		t.Fatalf("删除审计异常: %+v", audit)
	}
	for _, action := range []string{"mcp.server.save", "mcp.server.test"} {
		entry := findAuditAction(t, action)
		if strings.Contains(entry.Detail, "api-secret-123") || strings.Contains(entry.Result, "api-secret-123") {
			t.Fatalf("审计泄露 secret: %+v", entry)
		}
	}
}
