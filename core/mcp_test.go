package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func setupMCPTest(t *testing.T, name string) {
	t.Helper()
	setupAgentBucket(t, name)
	for _, key := range []string{apiKeysKey, rolesKey, appRolesKey, "jiying_audit"} {
		BucketApp.Delete(key)
	}
	t.Cleanup(func() {
		apiKeyWindows.Lock()
		apiKeyWindows.windows = map[string]*apiKeyWindow{}
		apiKeyWindows.Unlock()
		resetTaskQueue()
	})
	t.Cleanup(func() {
		for _, key := range []string{apiKeysKey, rolesKey, appRolesKey, "jiying_audit"} {
			BucketApp.Delete(key)
		}
	})
}

func mcpRequest(t *testing.T, method, body, token string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	Server.ServeHTTP(rec, req)
	return rec
}

func decodeMCPResponse(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("响应不是 JSON: %v body=%s", err, string(body))
	}
	if out["jsonrpc"] != "2.0" {
		t.Fatalf("缺少 jsonrpc=2.0: %s", string(body))
	}
	return out
}

func TestMCPAuthenticationAndPermissions(t *testing.T) {
	setupMCPTest(t, "mcp-auth")
	if err := UpsertFeature(Feature{Name: "MCP 测试功能", Kind: "builtin", Target: "help", Scope: "public", Enabled: true, Apps: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteFeature("MCP 测试功能") })
	roToken, _, err := CreateAPIKey("mcp-ro", RoleReadonly, 0)
	if err != nil {
		t.Fatal(err)
	}
	opsToken, _, err := CreateAPIKey("mcp-ops", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	masterToken, _, err := CreateAPIKey("mcp-master", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	cookies := consoleSessionCookies(t, "ops-user")
	if err := SetUserRole("ops-user", RoleOps); err != nil {
		t.Fatal(err)
	}
	readonlyCookies := consoleSessionCookies(t, "readonly-user")

	unauth := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, "", nil)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应返回 401，实际 %d", unauth.Code)
	}
	invalid := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, "jy_invalid", nil)
	if invalid.Code != http.StatusUnauthorized {
		t.Fatalf("无效密钥应返回 401，实际 %d", invalid.Code)
	}
	roCookieCall := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"`+agentToolName("MCP 测试功能")+`","arguments":{}}}`, "", readonlyCookies)
	if int(decodeMCPResponse(t, roCookieCall.Body.Bytes())["error"].(map[string]any)["code"].(float64)) != mcpErrorForbidden {
		t.Fatalf("只读 Cookie 调用应返回 -32003: %s", roCookieCall.Body.String())
	}
	roInit := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`, roToken, nil)
	if roInit.Code != http.StatusOK || decodeMCPResponse(t, roInit.Body.Bytes())["result"].(map[string]any)["protocolVersion"] != "2024-11-05" {
		t.Fatalf("只读密钥应可初始化: %d %s", roInit.Code, roInit.Body.String())
	}
	roList := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, roToken, nil)
	if roList.Code != http.StatusOK {
		t.Fatalf("只读密钥应可列工具: %d %s", roList.Code, roList.Body.String())
	}
	name := agentToolName("MCP 测试功能")
	body := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"` + name + `","arguments":{"args":"x"}}}`
	roCall := mcpRequest(t, http.MethodPost, body, roToken, nil)
	rpcErr := decodeMCPResponse(t, roCall.Body.Bytes())["error"].(map[string]any)
	if int(rpcErr["code"].(float64)) != mcpErrorForbidden {
		t.Fatalf("只读调用应返回 -32003: %s", roCall.Body.String())
	}

	oldExecute := taskExecute
	taskExecute = func(context.Context, string, string, string, string, string, string) (string, error) {
		return "ok token=SECRET_VALUE", nil
	}
	t.Cleanup(func() { taskExecute = oldExecute })
	for _, token := range []string{opsToken, masterToken} {
		rec := mcpRequest(t, http.MethodPost, body, token, nil)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"error"`) || strings.Contains(rec.Body.String(), "SECRET_VALUE") {
			t.Fatalf("ops/master 应可调用: %d %s", rec.Code, rec.Body.String())
		}
	}
	opsCookieCall := mcpRequest(t, http.MethodPost, body, "", cookies)
	if opsCookieCall.Code != http.StatusOK || strings.Contains(opsCookieCall.Body.String(), `"error"`) {
		t.Fatalf("ops Cookie 应可调用: %d %s", opsCookieCall.Code, opsCookieCall.Body.String())
	}
	for i := 0; i < apiKeyRateLimit; i++ {
		if !allowAPIKeyRequest(verifyAPIKey(opsToken).ID) {
			break
		}
	}
	limited := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, opsToken, nil)
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("超限密钥应返回 429，实际 %d", limited.Code)
	}
}

func TestMCPJSONRPCMethodsAndShape(t *testing.T) {
	setupMCPTest(t, "mcp-rpc")
	token, _, err := CreateAPIKey("mcp-rpc", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	init := mcpRequest(t, http.MethodPost,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`, token, nil)
	result := decodeMCPResponse(t, init.Body.Bytes())["result"].(map[string]any)
	if result["protocolVersion"] != "2025-03-26" || result["serverInfo"].(map[string]any)["name"] != "jiying-relay" {
		t.Fatalf("initialize 响应异常: %s", init.Body.String())
	}
	fallback := mcpRequest(t, http.MethodPost,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`, token, nil)
	if decodeMCPResponse(t, fallback.Body.Bytes())["result"].(map[string]any)["protocolVersion"] != "2025-03-26" {
		t.Fatalf("未知协议版本应回退: %s", fallback.Body.String())
	}
	ping := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":3,"method":"ping"}`, token, nil)
	if ping.Code != http.StatusOK || !strings.Contains(ping.Body.String(), `"result":{}`) {
		t.Fatalf("ping 响应异常: %d %s", ping.Code, ping.Body.String())
	}
	note := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, token, nil)
	if note.Code != http.StatusAccepted || note.Body.Len() != 0 {
		t.Fatalf("通知应返回 202 空体: %d %q", note.Code, note.Body.String())
	}
	unknown := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":4,"method":"missing"}`, token, nil)
	if int(decodeMCPResponse(t, unknown.Body.Bytes())["error"].(map[string]any)["code"].(float64)) != mcpErrorNoMethod {
		t.Fatalf("未知方法应返回 -32601: %s", unknown.Body.String())
	}
	invalid := mcpRequest(t, http.MethodPost, `{bad json`, token, nil)
	if int(decodeMCPResponse(t, invalid.Body.Bytes())["error"].(map[string]any)["code"].(float64)) != mcpErrorInvalidJSON {
		t.Fatalf("非法 JSON 应返回 -32700: %s", invalid.Body.String())
	}
	array := mcpRequest(t, http.MethodPost, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, token, nil)
	if int(decodeMCPResponse(t, array.Body.Bytes())["error"].(map[string]any)["code"].(float64)) != mcpErrorInvalidReq {
		t.Fatalf("数组应返回 -32600: %s", array.Body.String())
	}
	badType := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	badType.Header.Set("Content-Type", "text/plain")
	badType.Header.Set("Authorization", "Bearer "+token)
	badRec := httptest.NewRecorder()
	Server.ServeHTTP(badRec, badType)
	if badRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("非 JSON Content-Type 应返回 415: %d", badRec.Code)
	}
	tooBig := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"ping","params":"`+strings.Repeat("x", mcpMaxBodyBytes)+`"}`, token, nil)
	if tooBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限请求应返回 413: %d", tooBig.Code)
	}
	get := mcpRequest(t, http.MethodGet, "", token, nil)
	if get.Code != http.StatusMethodNotAllowed || get.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET 应返回 405 + Allow: POST: %d %q", get.Code, get.Header().Get("Allow"))
	}
	del := mcpRequest(t, http.MethodDelete, "", token, nil)
	if del.Code != http.StatusMethodNotAllowed || del.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("DELETE 应返回 405 + Allow: POST: %d %q", del.Code, del.Header().Get("Allow"))
	}
	unauthGet := mcpRequest(t, http.MethodGet, "", "", nil)
	if unauthGet.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 应直接返回 405: %d", unauthGet.Code)
	}
}

func TestMCPToolsListFiltersAndSorts(t *testing.T) {
	setupMCPTest(t, "mcp-list")
	features := []Feature{
		{Name: "MCP 普通功能", Kind: "builtin", Target: "help", Scope: "public", Enabled: true, Apps: []string{"*"}},
		{Name: "MCP 主控功能", Kind: "builtin", Target: "help", Scope: "master", Enabled: true, Apps: []string{"*"}},
		{Name: "MCP 停用功能", Kind: "builtin", Target: "help", Scope: "public", Enabled: false, Apps: []string{"*"}},
	}
	for _, f := range features {
		if err := UpsertFeature(f); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, f := range features {
			_ = DeleteFeature(f.Name)
		}
	})
	token, _, err := CreateAPIKey("mcp-list", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	rec := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, token, nil)
	result := decodeMCPResponse(t, rec.Body.Bytes())["result"].(map[string]any)
	tools := result["tools"].([]any)
	names := make([]string, 0, len(tools))
	for _, item := range tools {
		tool := item.(map[string]any)
		names = append(names, tool["name"].(string))
		if desc, _ := tool["description"].(string); !strings.Contains(desc, "「") || !strings.Contains(desc, "类型") {
			t.Fatalf("工具描述缺少功能名或类型: %v", tool)
		}
	}
	if !sort.StringsAreSorted(names) {
		t.Fatalf("工具应按名称稳定排序: %v", names)
	}
	hasNormal, hasMaster, hasDisabled := false, false, false
	for _, n := range names {
		switch n {
		case agentToolName("MCP 普通功能"):
			hasNormal = true
		case agentToolName("MCP 主控功能"):
			hasMaster = true
		case agentToolName("MCP 停用功能"):
			hasDisabled = true
		}
	}
	if !hasNormal || hasMaster || hasDisabled {
		t.Fatalf("ops 工具清单过滤异常: %v", names)
	}
	for _, item := range tools {
		tool := item.(map[string]any)
		if tool["name"] == agentToolName("MCP 普通功能") {
			desc := tool["description"].(string)
			if !strings.Contains(desc, "MCP 普通功能") || !strings.Contains(desc, "builtin") {
				t.Fatalf("工具描述缺少真实功能名或类型: %s", desc)
			}
		}
	}
	masterToken, _, err := CreateAPIKey("mcp-master-list", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}
	masterList := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`, masterToken, nil)
	masterNames := make([]string, 0)
	for _, item := range decodeMCPResponse(t, masterList.Body.Bytes())["result"].(map[string]any)["tools"].([]any) {
		masterNames = append(masterNames, item.(map[string]any)["name"].(string))
	}
	masterHasMaster := false
	masterHasNormal := false
	for _, name := range masterNames {
		if name == agentToolName("MCP 主控功能") {
			masterHasMaster = true
		}
		if name == agentToolName("MCP 普通功能") {
			masterHasNormal = true
		}
	}
	if !masterHasNormal || masterHasMaster || !sort.StringsAreSorted(masterNames) {
		t.Fatalf("master API Key 工具清单过滤异常: %v", masterNames)
	}
	adminCookies := consoleSessionCookies(t, consoleAdminID)
	adminList := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":5,"method":"tools/list"}`, "", adminCookies)
	adminNames := make([]string, 0)
	for _, item := range decodeMCPResponse(t, adminList.Body.Bytes())["result"].(map[string]any)["tools"].([]any) {
		adminNames = append(adminNames, item.(map[string]any)["name"].(string))
	}
	adminHasMaster := false
	for _, name := range adminNames {
		if name == agentToolName("MCP 主控功能") {
			adminHasMaster = true
		}
	}
	if !adminHasMaster {
		t.Fatalf("浏览器 master 会话应可见主控功能: %v", adminNames)
	}
	paramFn := &Function{Title: "MCP 参数功能", Params: []string{"city:城市", "days:天数"}}
	funcLock.Lock()
	Functions = append(Functions, paramFn)
	funcLock.Unlock()
	t.Cleanup(func() {
		funcLock.Lock()
		for i, fn := range Functions {
			if fn == paramFn {
				Functions = append(Functions[:i], Functions[i+1:]...)
				break
			}
		}
		funcLock.Unlock()
	})
	if err := UpsertFeature(Feature{Name: "MCP 参数功能", Kind: "builtin", Target: "help", Scope: "public", Enabled: true, Apps: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteFeature("MCP 参数功能") })
	var mu sync.Mutex
	paramArgs := ""
	oldExecute := taskExecute
	taskExecute = func(_ context.Context, name, args, _ string, _ string, _ string, _ string) (string, error) {
		mu.Lock()
		if name == "MCP 参数功能" {
			paramArgs = args
		}
		mu.Unlock()
		return "ok", nil
	}
	t.Cleanup(func() { taskExecute = oldExecute })
	adminCallBody := `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"` + agentToolName("MCP 主控功能") + `","arguments":{"args":"x"}}}`
	adminRec := mcpRequest(t, http.MethodPost, adminCallBody, "", adminCookies)
	adminResult := decodeMCPResponse(t, adminRec.Body.Bytes())["result"].(map[string]any)
	if adminRec.Code != http.StatusOK || adminResult["isError"] != false {
		t.Fatalf("浏览器 master 会话应可调用主控功能: %d %s", adminRec.Code, adminRec.Body.String())
	}
	paramBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + agentToolName("MCP 参数功能") + `","arguments":{"city":"北京","days":3}}}`
	paramRec := mcpRequest(t, http.MethodPost, paramBody, token, nil)
	if paramRec.Code != http.StatusOK || strings.Contains(paramRec.Body.String(), `"error"`) {
		t.Fatalf("命名参数调用失败: %d %s", paramRec.Code, paramRec.Body.String())
	}
	mu.Lock()
	gotParamArgs := paramArgs
	mu.Unlock()
	if gotParamArgs != "北京 3" {
		t.Fatalf("命名参数拼接异常: %q", gotParamArgs)
	}
	argsBody := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"` + agentToolName("MCP 参数功能") + `","arguments":{"args":"raw"}}}`
	argsRec := mcpRequest(t, http.MethodPost, argsBody, token, nil)
	mu.Lock()
	gotParamArgs = paramArgs
	mu.Unlock()
	if argsRec.Code != http.StatusOK || gotParamArgs != "raw" {
		t.Fatalf("args 直传异常: %d %q", argsRec.Code, gotParamArgs)
	}
}

func TestMCPToolCallRunsQueueAuditsAndRedacts(t *testing.T) {
	setupMCPTest(t, "mcp-call")
	if err := UpsertFeature(Feature{Name: "MCP 执行功能", Kind: "builtin", Target: "help", Scope: "public", Enabled: true, Apps: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteFeature("MCP 执行功能") })
	token, _, err := CreateAPIKey("mcp-call", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	var gotArgs string
	oldExecute := taskExecute
	taskExecute = func(_ context.Context, _ string, args, _ string, _ string, _ string, _ string) (string, error) {
		gotArgs = args
		return "ok token=SECRET_VALUE", nil
	}
	t.Cleanup(func() { taskExecute = oldExecute })
	oldTimeout := taskRunTimeoutFn
	taskRunTimeoutFn = func() time.Duration { return 5 * time.Second }
	t.Cleanup(func() { taskRunTimeoutFn = oldTimeout })
	secret := "SECRET_VALUE"
	body := `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"` + agentToolName("MCP 执行功能") + `","arguments":{"args":"hello"}}}`
	rec := mcpRequest(t, http.MethodPost, body, token, nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("工具调用失败或泄露 secret: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Result.IsError || len(out.Result.Content) != 1 || out.Result.Content[0].Type != "text" {
		t.Fatalf("工具结果格式异常: %s", rec.Body.String())
	}
	if gotArgs != "hello" {
		t.Fatalf("args 转换异常: %q", gotArgs)
	}
	entries := ListAudit(auditKeep)
	foundAudit := false
	for _, item := range entries {
		if item.Action == "mcp.tool" && item.Target == "MCP 执行功能" && item.Result == "成功" {
			foundAudit = true
		}
		if strings.Contains(item.Detail, secret) || strings.Contains(item.Result, secret) {
			t.Fatalf("审计不应包含 secret: %+v", item)
		}
	}
	if !foundAudit {
		t.Fatal("缺少 mcp.tool 成功审计")
	}
	silent := RecentSilentTasks(consoleUserFromToken(token), false, 10)
	foundSilent := false
	taskID := ""
	for _, task := range silent {
		if task.Feature == "MCP 执行功能" && task.Source == "mcp" && task.Silent && task.AppID == CurrentAppConfig().AppID {
			foundSilent = true
			taskID = task.ID
			break
		}
	}
	if !foundSilent {
		t.Fatalf("静默任务应记录 source=mcp: %+v", silent)
	}
	tasks.mu.Lock()
	_, stillInQueue := tasks.items[taskID]
	tasks.mu.Unlock()
	if stillInQueue {
		t.Fatalf("静默任务完成后应从队列删除: %s", taskID)
	}
	chunkedReq := httptest.NewRequest(http.MethodPost, "/mcp", io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":10,"method":"ping"}`)))
	chunkedReq.ContentLength = -1
	chunkedReq.Header.Set("Content-Type", "application/json")
	chunkedReq.Header.Set("Authorization", "Bearer "+token)
	chunkedRec := httptest.NewRecorder()
	Server.ServeHTTP(chunkedRec, chunkedReq)
	if chunkedRec.Code != http.StatusOK || !strings.Contains(chunkedRec.Body.String(), `"result":{}`) {
		t.Fatalf("分块请求体应正常处理: %d %s", chunkedRec.Code, chunkedRec.Body.String())
	}
	nullID := mcpRequest(t, http.MethodPost, `{"jsonrpc":"2.0","id":null,"method":"ping"}`, token, nil)
	if nullID.Code != http.StatusOK || !strings.Contains(nullID.Body.String(), `"id":null`) {
		t.Fatalf("id:null 应作为请求并保留 null: %d %s", nullID.Code, nullID.Body.String())
	}
	unknownBody := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"tool_missing","arguments":{}}}`
	unknownRec := mcpRequest(t, http.MethodPost, unknownBody, token, nil)
	if int(decodeMCPResponse(t, unknownRec.Body.Bytes())["error"].(map[string]any)["code"].(float64)) != mcpErrorBadParams {
		t.Fatalf("未知工具应返回 -32602: %s", unknownRec.Body.String())
	}
}

func TestMCPToolCallFailureAndTimeout(t *testing.T) {
	setupMCPTest(t, "mcp-fail")
	if err := UpsertFeature(Feature{Name: "MCP 失败功能", Kind: "builtin", Target: "help", Scope: "public", Enabled: true, Apps: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteFeature("MCP 失败功能") })
	token, _, err := CreateAPIKey("mcp-fail", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	oldExecute := taskExecute
	taskExecute = func(context.Context, string, string, string, string, string, string) (string, error) {
		return "", context.DeadlineExceeded
	}
	t.Cleanup(func() { taskExecute = oldExecute })
	oldTimeout := taskRunTimeoutFn
	taskRunTimeoutFn = func() time.Duration { return 0 }
	t.Cleanup(func() { taskRunTimeoutFn = oldTimeout })
	if limit := taskRunTimeoutFn(); limit != 0 {
		t.Fatalf("超时配置注入异常: %v", limit)
	}
	limitErrBody := `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"` + agentToolName("MCP 失败功能") + `","arguments":{"args":"` + strings.Repeat("x", 2001) + `"}}}`
	limitRec := mcpRequest(t, http.MethodPost, limitErrBody, token, nil)
	if limitRec.Code != http.StatusOK || !strings.Contains(limitRec.Body.String(), `"isError":true`) {
		t.Fatalf("入队被拒应返回失败结果: %d %s", limitRec.Code, limitRec.Body.String())
	}
	cancelBody := `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"` + agentToolName("MCP 失败功能") + `","arguments":{"args":"x"}}}`
	// 阻塞消费协程，让本次请求创建的静默任务稳定等待，再由测试注入取消终态。
	cancelRelease := make(chan struct{})
	taskExecute = func(context.Context, string, string, string, string, string, string) (string, error) {
		<-cancelRelease
		return "ok", nil
	}
	released := false
	t.Cleanup(func() {
		if !released {
			close(cancelRelease)
		}
	})
	canceledReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(cancelBody))
	canceledReq.Header.Set("Content-Type", "application/json")
	canceledReq.Header.Set("Authorization", "Bearer "+token)
	canceledRec := httptest.NewRecorder()
	canceledDone := make(chan struct{})
	go func() {
		Server.ServeHTTP(canceledRec, canceledReq)
		close(canceledDone)
	}()
	var targetID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tasks.mu.Lock()
		for id, task := range tasks.items {
			if task != nil && task.Feature == "MCP 失败功能" && task.Source == "mcp" && task.Silent && tasks.waits[id] != nil {
				targetID = id
				break
			}
		}
		tasks.mu.Unlock()
		if targetID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if targetID == "" {
		t.Fatal("未找到等待中的静默任务")
	}
	tasks.mu.Lock()
	tasks.items[targetID].Status = taskCanceled
	tasks.mu.Unlock()
	tasks.mu.Lock()
	waiter := tasks.waits[targetID]
	tasks.mu.Unlock()
	tasks.notifyWaiter(targetID, waiter, true)
	select {
	case <-canceledDone:
	case <-time.After(2 * time.Second):
		t.Fatal("取消任务等待未及时结束")
	}
	deadline = time.Now().Add(2 * time.Second)
	cleaned := false
	for time.Now().Before(deadline) {
		tasks.mu.Lock()
		task := tasks.items[targetID]
		_, exists := tasks.items[targetID]
		waiter := tasks.waits[targetID]
		tasks.mu.Unlock()
		if !exists && waiter == nil && task == nil {
			cleaned = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = cleaned
	released = true
	close(cancelRelease)
	waitForTaskQueueIdle(t)
	if canceledRec.Code != http.StatusOK || !strings.Contains(canceledRec.Body.String(), `"isError":true`) {
		t.Fatalf("取消任务应返回失败结果: %d %s", canceledRec.Code, canceledRec.Body.String())
	}
	taskExecute = func(context.Context, string, string, string, string, string, string) (string, error) {
		return "", context.DeadlineExceeded
	}
	body := `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"` + agentToolName("MCP 失败功能") + `","arguments":{"args":"x"}}}`
	rec := mcpRequest(t, http.MethodPost, body, token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("失败调用应返回 MCP 结果: %d", rec.Code)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	result := out["result"].(map[string]any)
	if result["isError"] != true || strings.Contains(rec.Body.String(), "SECRET_VALUE") {
		t.Fatalf("任务失败应返回 isError:true 且脱敏: %s", rec.Body.String())
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if text != "执行超时" {
		t.Fatalf("失败文本应带原因: %s", rec.Body.String())
	}

	failBody := `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"` + agentToolName("MCP 失败功能") + `","arguments":{"args":"x"}}}`
	taskExecute = func(context.Context, string, string, string, string, string, string) (string, error) {
		return "", errors.New("boom token=secret_value")
	}
	failRec := mcpRequest(t, http.MethodPost, failBody, token, nil)
	if failRec.Code != http.StatusOK || !strings.Contains(failRec.Body.String(), `"isError":true`) || strings.Contains(failRec.Body.String(), "boom") {
		t.Fatalf("失败调用应返回脱敏结果: %d %s", failRec.Code, failRec.Body.String())
	}
}

func consoleUserFromToken(token string) string {
	item := verifyAPIKey(token)
	if item == nil {
		return ""
	}
	return "key:" + item.Label + "(" + item.Prefix + ")"
}

func waitForTaskQueueIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tasks.mu.Lock()
		running := len(tasks.runs)
		tasks.mu.Unlock()
		if running == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("任务队列未及时空闲")
}
