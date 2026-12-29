/* 37-ai-access.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- AI 接入 ---------- */
  function aiStep(no, title, desc) {
    return '<div class="panel ai-step"><div class="panel-body"><span class="eyebrow">' + esc(no) + '</span><h3>' + esc(title) + "</h3><p>" + esc(desc) + "</p></div></div>";
  }
  function aiPromptText(token) {
    var base = location.origin;
    var key = token || "在「AI 接入」页创建后填入";
    if (LANG === "en") {
      key = token || "create one on the AI access page";
      return "You are the AI operator for the Relay Jiying console. Use the REST API to complete my requests.\n\n"
        + "Base URL: " + base + "\n"
        + "Auth: Authorization: Bearer " + key + "\n"
        + "Read first: " + base + "/jiying/api/ai/manifest (features, schedules, scopes, endpoints)\n"
        + "Guide: " + base + "/jiying/ai.txt\n"
        + "OpenAPI: " + base + "/jiying/openapi.json\n\n"
        + "Rules:\n"
        + "1. Read before writing; describe the intended change before making it.\n"
        + "2. Ask for confirmation before deleting, disabling, signing out, changing roles or bulk sending.\n"
        + "3. Use application/x-www-form-urlencoded. A response of {\"code\":200,\"data\":...} means success.\n"
        + "4. Dry-run sends with dry_run=true; on failure read /jiying/api/logs.\n"
        + "5. Upload account temporary files with POST /jiying/api/upload (multipart field `file`, max 20 MB) only for account-owned conversations, then pass file_id to /jiying/api/send/file. App-owned or temporarily app-sent conversations must use a public URL; app identity never reads account temporary files.\n"
        + "6. Never read or reveal keys, passwords or cookies.\n"
        + "7. Workspace docs: GET /jiying/api/workspace/projects to find personal_project or team projects; create a weekly report with POST /jiying/api/workspace/documents/create (workspace=personal or project name/ID, folder_path=周报/2026, title, content Markdown, document_type=markdown). Use dry_run=true first; on_conflict=error never overwrites; return web_url to the user.\n";
    }
    return "你是 Relay 即应控制台的 AI 操作助手。请通过 REST API 完成我的请求。\n\n"
      + "Base URL: " + base + "\n"
      + "认证: Authorization: Bearer " + key + "\n"
      + "先读: " + base + "/jiying/api/ai/manifest（当前功能、定时任务、权限与端点）\n"
      + "接入说明: " + base + "/jiying/ai.txt\n"
      + "OpenAPI: " + base + "/jiying/openapi.json\n\n"
      + "规则:\n"
      + "1. 先读后写，写操作前说明将要做什么。\n"
      + "2. 删除、停用、退出、改角色、批量发送必须先征得我确认。\n"
      + "3. 参数用 application/x-www-form-urlencoded 传递；响应为 {\"code\":200,\"data\":...} 表示成功。\n"
      + "4. 发送消息前先用 dry_run=true 预演；失败时读取 /jiying/api/logs 定位原因。\n"
      + "5. 本地文件用 POST /jiying/api/upload 上传（multipart 字段 file，最大 20 MB）只适用于账号归属会话，再把 file_id 交给 /jiying/api/send/file；应用归属或临时以应用身份发送时只能使用公网 URL，应用身份不会读取账号临时文件。\n"
      + "6. 不要读取或输出任何密钥、密码、Cookie。\n"
      + "7. 工作区文档：先 GET /jiying/api/workspace/projects 找个人工作区或团队项目；新建周报用 POST /jiying/api/workspace/documents/create（workspace=personal 或项目名/ID，folder_path=周报/2026，title，content 为 Markdown，document_type=markdown）。先 dry_run=true 预演；默认 on_conflict=error 不覆盖已有文档；完成后把返回的 web_url 发给我。\n";
  }
  function copyPlain(text, okMsg) {
    var done = function () { toast(okMsg || "已复制", "ok"); };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done).catch(function () { copyTextFallback(text, done); });
      return;
    }
    copyTextFallback(text, done);
  }
  function mcpPanelHTML() {
    var endpoint = location.origin + "/mcp";
    var initBody = '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}';
    var listBody = '{"jsonrpc":"2.0","id":2,"method":"tools/list"}';
    return '<div class="panel mt-16" id="mcpPanel"><div class="panel-head"><h3>MCP Server</h3><span class="hint key-warn">需要 ops / master 权限才能调用工具</span></div><div class="panel-body">'
      + '<div class="grid grid-2"><div class="field"><label>端点</label><div class="input-row"><input class="input mono" id="mcpEndpoint" readonly value="' + esc(endpoint) + '"><button class="btn btn-ghost btn-sm" id="copyMcpEndpoint">复制</button></div></div>'
      + '<div class="field"><label>认证</label><input class="input mono" value="Authorization: Bearer jy_..." readonly></div></div>'
      + '<div class="field mt-16"><label>初始化示例</label><div class="input-row"><input class="input mono" id="mcpInitBody" readonly value="' + esc(initBody) + '"><button class="btn btn-ghost btn-sm" id="copyMcpInit">复制</button></div></div>'
      + '<div class="field mt-16"><label>列出工具</label><div class="input-row"><input class="input mono" id="mcpListBody" readonly value="' + esc(listBody) + '"><button class="btn btn-ghost btn-sm" id="copyMcpList">复制</button></div></div>'
      + '<p class="hint">POST /mcp · Content-Type: application/json · GET/DELETE 返回 405。只读密钥可列工具，ops/master 可调用并进入 Relay 队列。</p></div></div>';
  }
  function externalMCPServerHTML() {
    if (state.role !== "master") return "";
    return '<div class="panel mt-16" id="mcpClientPanel"><div class="panel-head"><h3>外部 MCP 服务</h3><span class="hint">仅主控 Agent 可使用；密钥加密保存且不回显</span></div><div class="panel-body">'
      + '<form id="mcpClientForm" class="grid grid-2">'
      + '<input type="hidden" id="mcpClientId">'
      + '<div class="field"><label for="mcpClientName">名称</label><input class="input" id="mcpClientName" maxlength="64" placeholder="例如 知识库 MCP" required></div>'
      + '<div class="field"><label for="mcpClientURL">MCP URL</label><input class="input mono" id="mcpClientURL" placeholder="https://mcp.example.com/mcp" required></div>'
      + '<div class="field"><label for="mcpClientAuthType">鉴权方式</label><select class="select" id="mcpClientAuthType"><option value="none">无</option><option value="bearer">Bearer</option><option value="header">自定义 Header</option></select></div>'
      + '<div class="field" id="mcpClientHeaderField" hidden><label for="mcpClientAuthHeader">Header 名称</label><input class="input mono" id="mcpClientAuthHeader" value="Authorization" placeholder="Authorization"></div>'
      + '<div class="field" id="mcpClientSecretField" hidden><label for="mcpClientSecret">鉴权密钥</label><input class="input mono" id="mcpClientSecret" type="password" autocomplete="new-password" placeholder="留空保持原密钥"></div>'
      + '<div class="field"><label for="mcpClientTimeout">超时秒数（1-60）</label><input class="input" id="mcpClientTimeout" type="number" min="1" max="60" value="15"></div>'
      + '<div class="field"><label for="mcpClientEnabled">状态</label><label class="hint"><input type="checkbox" id="mcpClientEnabled" checked> 启用</label></div>'
      + '<div class="field" style="align-self:end"><div class="input-row"><button type="submit" class="btn btn-primary" id="mcpClientSave">保存</button><button type="button" class="btn btn-ghost" id="mcpClientCancel" hidden>取消编辑</button></div></div>'
      + '</form>'
      + '<p class="hint">保存前会校验目标地址并拒绝云元数据与私网地址；编辑时密钥留空表示沿用原值。</p>'
      + '<div id="mcpClientList" class="mt-16">' + loadingState() + '</div>'
      + '</div></div>';
  }
  function syncMCPClientAuthFields() {
    var type = ($("#mcpClientAuthType") || {}).value || "none";
    var headerBox = $("#mcpClientHeaderField");
    var secretBox = $("#mcpClientSecretField");
    if (headerBox) headerBox.hidden = type !== "header";
    if (secretBox) secretBox.hidden = type === "none";
    var secret = $("#mcpClientSecret");
    if (secret) {
      secret.placeholder = $("#mcpClientId") && $("#mcpClientId").value ? "留空保持原密钥" : "请输入鉴权密钥";
    }
  }
  function resetMCPClientForm() {
    var form = $("#mcpClientForm");
    if (!form) return;
    $("#mcpClientId").value = "";
    $("#mcpClientName").value = "";
    $("#mcpClientURL").value = "";
    $("#mcpClientAuthType").value = "none";
    $("#mcpClientAuthHeader").value = "Authorization";
    $("#mcpClientSecret").value = "";
    $("#mcpClientTimeout").value = "15";
    $("#mcpClientEnabled").checked = true;
    $("#mcpClientCancel").hidden = true;
    syncMCPClientAuthFields();
  }
  function editMCPClient(item) {
    $("#mcpClientId").value = item.id || "";
    $("#mcpClientName").value = item.name || "";
    $("#mcpClientURL").value = item.url || "";
    $("#mcpClientAuthType").value = item.auth_type || "none";
    $("#mcpClientAuthHeader").value = item.auth_header || "Authorization";
    $("#mcpClientSecret").value = "";
    $("#mcpClientTimeout").value = item.timeout_seconds || 15;
    $("#mcpClientEnabled").checked = !!item.enabled;
    $("#mcpClientCancel").hidden = false;
    syncMCPClientAuthFields();
    var form = $("#mcpClientForm");
    if (form && form.scrollIntoView) form.scrollIntoView({ behavior: "smooth", block: "nearest" });
  }
  function renderMCPClients(servers) {
    var box = $("#mcpClientList");
    if (!box) return;
    if (!servers || !servers.length) {
      box.innerHTML = emptyState("key", "暂无外部 MCP 服务", "添加一个已启用的外部 MCP Server 后，主控 Agent 会自动发现其工具。");
      return;
    }
    var rows = servers.map(function (s) {
      var auth = s.auth_type === "bearer" ? "Bearer" : s.auth_type === "header" ? ("Header · " + (s.auth_header || "Authorization")) : "无";
      return '<tr>'
        + '<td><strong>' + esc(s.name || "") + '</strong><div class="hint mono">' + esc(s.url || "") + '</div></td>'
        + '<td>' + esc(auth) + (s.has_secret ? ' <span class="hint">已配置密钥</span>' : '') + '</td>'
        + '<td>' + (s.enabled ? '<span class="badge text-bg-success">启用</span>' : '<span class="badge text-bg-secondary">停用</span>') + '</td>'
        + '<td>' + esc(String(s.timeout_seconds || 15)) + ' 秒</td>'
        + '<td><div class="input-row">'
        + '<button class="btn btn-ghost btn-sm" data-mcp-test="' + esc(s.id) + '">测试</button>'
        + '<button class="btn btn-ghost btn-sm" data-mcp-edit="' + esc(s.id) + '">编辑</button>'
        + '<button class="btn btn-ghost btn-sm text-danger" data-mcp-delete="' + esc(s.id) + '">删除</button>'
        + '</div></td></tr>';
    }).join("");
    box.innerHTML = '<div class="rl-table-wrap"><table class="table table-sm align-middle"><thead><tr><th>名称 / URL</th><th>鉴权</th><th>状态</th><th>超时</th><th>操作</th></tr></thead><tbody>' + rows + '</tbody></table></div>'
      + '<div class="mt-16" id="mcpClientTestResult" hidden></div>';
    $$("[data-mcp-test]", box).forEach(function (btn) {
      btn.addEventListener("click", function () { runMCPClientTest(btn.getAttribute("data-mcp-test")); });
    });
    $$("[data-mcp-edit]", box).forEach(function (btn) {
      btn.addEventListener("click", function () {
        var target = servers.filter(function (s) { return s.id === btn.getAttribute("data-mcp-edit"); })[0];
        if (target) editMCPClient(target);
      });
    });
    $$("[data-mcp-delete]", box).forEach(function (btn) {
      btn.addEventListener("click", function () { deleteMCPClient(btn.getAttribute("data-mcp-delete")); });
    });
  }
  function loadMCPClients() {
    if (state.role !== "master" || !$("#mcpClientList")) return;
    api("/jiying/api/mcp/servers").then(function (r) {
      if (r.code !== 200) { errorState($("#mcpClientList"), "key", "加载 MCP 服务失败", r.msg || "请稍后重试", loadMCPClients); return; }
      renderMCPClients((r.data && r.data.servers) || []);
    });
  }
  function saveMCPClient() {
    var id = ($("#mcpClientId").value || "").trim();
    var form = {
      name: ($("#mcpClientName").value || "").trim(),
      url: ($("#mcpClientURL").value || "").trim(),
      auth_type: $("#mcpClientAuthType").value || "none",
      auth_header: ($("#mcpClientAuthHeader").value || "").trim(),
      auth_secret: $("#mcpClientSecret").value || "",
      timeout_seconds: ($("#mcpClientTimeout").value || "15").trim(),
      enabled: $("#mcpClientEnabled").checked ? "true" : "false"
    };
    if (id) form.id = id;
    if (form.auth_type === "none") { form.auth_secret = ""; form.auth_header = ""; }
    api("/jiying/api/mcp/servers", { method: "POST", form: form }).then(function (r) {
      if (r.code !== 200) { toast(r.msg || r.message || "保存 MCP 服务失败", "err"); return; }
      toast("外部 MCP 服务已保存", "ok");
      resetMCPClientForm();
      loadMCPClients();
    });
  }
  function runMCPClientTest(id) {
    api("/jiying/api/mcp/servers/test", { method: "POST", form: { id: id } }).then(function (r) {
      var box = $("#mcpClientTestResult");
      if (r.code !== 200) {
        if (box) { box.hidden = false; box.innerHTML = '<div class="alert alert-danger" role="alert">测试失败：' + esc(r.msg || r.message || "未知错误") + '</div>'; }
        toast(r.msg || r.message || "MCP 测试失败", "err");
        return;
      }
      var d = r.data || {};
      var tools = (d.tools || []).map(function (item) { return '<li><code>' + esc(item.name || "") + '</code> ' + esc(item.description || "") + '</li>'; }).join("");
      if (box) {
        box.hidden = false;
        box.innerHTML = '<div class="alert alert-success" role="status">测试成功：协议 ' + esc(d.protocol_version || "-") + '，发现 ' + esc(String(d.tool_count || 0)) + ' 个工具'
          + (tools ? '<ul class="mt-8">' + tools + '</ul>' : '') + '</div>';
      }
      toast("MCP 连接测试成功", "ok");
    });
  }
  function deleteMCPClient(id) {
    confirmDialog("删除外部 MCP 服务", "确认删除该服务？主控 Agent 将不再发现其工具。", "删除", function () {
      api("/jiying/api/mcp/servers/delete", { method: "POST", form: { id: id } }).then(function (r) {
        if (r.code !== 200) { toast(r.msg || "删除失败", "err"); return; }
        toast("外部 MCP 服务已删除", "ok");
        loadMCPClients();
      });
    });
  }
  function bindMCPClientPanel() {
    var form = $("#mcpClientForm");
    if (!form) return;
    form.addEventListener("submit", function (e) { e.preventDefault(); saveMCPClient(); });
    $("#mcpClientAuthType").addEventListener("change", syncMCPClientAuthFields);
    $("#mcpClientCancel").addEventListener("click", function () { resetMCPClientForm(); });
    loadMCPClients();
    syncMCPClientAuthFields();
  }
  function renderAI() {
    var cont = $("#view-ai");
    var master = state.role === "master";
    cont.innerHTML = '<div class="page-head"><div><span class="eyebrow">ACCESS / AI</span><h2>AI 接入</h2><p>创建 API Key，把控制台能力交给外部 AI 或脚本；接口文档无需登录即可阅读。</p></div><div class="spacer"></div>'
      + '<a class="btn btn-ghost btn-sm" href="/jiying/ai.txt" target="_blank" rel="noopener">接入说明</a>'
      + '<a class="btn btn-ghost btn-sm" href="/jiying/openapi.json" target="_blank" rel="noopener">OpenAPI</a></div>'
      + '<div class="grid grid-3">'
      + aiStep("01", "创建密钥", "为不同用途分别建钥匙，权限最小化。")
      + aiStep("02", "复制说明", "说明包含地址、认证与常用流程，直接粘贴给 AI。")
      + aiStep("03", "直接调用", "密钥放请求头，先读清单再执行操作。")
      + "</div>"
      + '<div class="panel mt-16"><div class="panel-head"><h3>API Key</h3><span class="hint key-warn">密钥只在创建时显示一次，妥善保存。</span></div><div class="panel-body">'
      + '<div class="grid grid-3 key-create-grid" id="keyCreateRow">'
      + '<div class="field"><label for="keyLabel">备注</label><input class="input" id="keyLabel" placeholder="例如 巡检机器人" maxlength="40"></div>'
      + '<div class="field"><label for="keyScope">权限范围</label><select class="select" id="keyScope"><option value="ops">运营</option><option value="readonly">只读</option><option value="master">主人</option></select></div>'
      + '<div class="field"><label for="keyDays">有效期</label><div class="input-row"><select class="select" id="keyDays" style="flex:1"><option value="30">30 天</option><option value="7">7 天</option><option value="90">90 天</option><option value="0">永久</option></select><button class="btn btn-primary" id="newKey">创建密钥</button></div></div>'
      + '</div>'
      + '<div id="keyList" class="mt-16">' + loadingState() + "</div></div></div>"
      + mcpPanelHTML()
      + externalMCPServerHTML()
      + (roleAllowed("ops") ? uploadPanelHTML() : "")
      + '<div class="panel mt-16"><div class="panel-head"><h3>给 AI 的说明书</h3><div class="spacer"></div><button class="btn btn-ghost btn-sm" id="copyPrompt">复制说明</button><button class="btn btn-ghost btn-sm" id="downloadGuide">下载说明</button></div><div class="panel-body"><pre class="ai-prompt mono" id="aiPrompt"></pre></div></div>';
    $("#aiPrompt").textContent = aiPromptText("");
    if (state.role && !master) $("#keyCreateRow").hidden = true;
    $("#newKey").addEventListener("click", createAPIKey);
    if (roleAllowed("ops")) bindUploadPanel();
    $("#copyMcpEndpoint").addEventListener("click", function () { copyPlain($("#mcpEndpoint").value, "已复制端点"); });
    $("#copyMcpInit").addEventListener("click", function () { copyPlain($("#mcpInitBody").value, "已复制初始化示例"); });
    $("#copyMcpList").addEventListener("click", function () { copyPlain($("#mcpListBody").value, "已复制工具列表示例"); });
    bindMCPClientPanel();
    $("#copyPrompt").addEventListener("click", function () { copyPlain(aiPromptText(""), "已复制说明"); });
    $("#downloadGuide").addEventListener("click", function () {
      downloadBlob(new Blob([aiPromptText("")], { type: "text/plain;charset=utf-8" }), "relay-ai-guide.txt");
    });
    loadAPIKeys();
  }
  function uploadPanelHTML() {
    return '<div class="panel mt-16" id="uploadPanel"><div class="panel-head"><h3>文件上传</h3><span class="hint">最大 20 MB。上传后把 file_id 交给发送接口。</span></div><div class="panel-body">'
      + '<div class="grid grid-2"><div class="field"><label for="uploadFile">选择文件</label><input class="input" type="file" id="uploadFile"></div>'
      + '<div class="field"><label for="uploadName">文件名（可选）</label><input class="input" id="uploadName" placeholder="留空则使用原文件名"></div></div>'
      + '<div class="input-row"><button class="btn btn-primary" id="uploadBtn">上传并获取 file_id</button></div>'
      + '<div id="uploadResult" class="mt-16" hidden></div></div></div>';
  }
  function bindUploadPanel() {
    var btn = $("#uploadBtn");
    if (btn) btn.addEventListener("click", uploadTempFile);
  }
  function uploadTempFile() {
    var input = $("#uploadFile");
    var file = input && input.files && input.files[0];
    if (!file) { toast("请选择文件", "err"); return; }
    if (file.size > 20 * 1024 * 1024) { toast("文件不能超过 20 MB", "err"); return; }
    var fd = new FormData();
    fd.append("file", file);
    var name = ($("#uploadName").value || "").trim();
    if (name) fd.append("name", name);
    var btn = $("#uploadBtn");
    btn.disabled = true;
    api("/jiying/api/upload", { method: "POST", body: fd, timeout: 120000 }).then(function (r) {
      btn.disabled = false;
      if (r.code !== 200) { toast(r.msg || r.message || "上传失败", "err"); return; }
      var d = r.data || {};
      var box = $("#uploadResult");
      box.hidden = false;
      box.innerHTML = '<div class="field"><label>file_id</label><div class="input-row"><input class="input mono" id="uploadFileId" readonly value="' + esc(d.file_id || "") + '">'
        + '<button class="btn btn-ghost btn-sm" id="copyFileId">复制</button></div></div>'
        + '<p class="hint">发送时调用 POST /jiying/api/send/file，传入 conversation_id、file_id、name、size。</p>';
      $("#copyFileId").addEventListener("click", function () { copyPlain(d.file_id || "", "已复制 file_id"); });
      toast("上传成功", "ok");
    });
  }
  function apiKeyStatus(k) {
    if (k.expires_at && Date.parse(k.expires_at) < Date.now()) return { cls: "badge-off", label: "已过期" };
    return { cls: "badge-ok", label: "有效" };
  }
  function loadAPIKeys() {
    api("/jiying/api/keys", { silent: true }).then(function (r) {
      var box = $("#keyList");
      if (!box) return;
      if (r.code === 403) {
        var row = $("#keyCreateRow");
        if (row) row.hidden = true;
        box.innerHTML = emptyState("shield", "仅主人可管理密钥。", "当前账号为只读或运营，可阅读文档但不能签发密钥。");
        return;
      }
      var createRow = $("#keyCreateRow");
      if (createRow) createRow.hidden = false;
      if (r.code !== 200) {
        errorState(box, "key", "密钥加载失败", r.msg || r.message || "请稍后重试。", loadAPIKeys);
        return;
      }
      var keys = (r.data && r.data.keys) || [];
      if (!keys.length) {
        box.innerHTML = emptyState("key", "暂无 API Key", "新建一把密钥后即可让 AI 接入。", '<button class="btn btn-primary btn-sm" id="keyEmptyAdd">创建密钥</button>');
        var add = $("#keyEmptyAdd");
        if (add) add.addEventListener("click", function () {
          var label = $("#keyLabel");
          if (label) { label.focus(); label.scrollIntoView({ block: "center", behavior: "smooth" }); }
        });
        return;
      }
      box.innerHTML = '<div class="table-wrap"><table class="table align-middle"><thead><tr><th>备注</th><th class="nowrap">前缀</th><th class="nowrap">权限</th><th class="nowrap">创建于</th><th class="nowrap">最后使用</th><th class="nowrap">状态</th><th class="text-right">操作</th></tr></thead><tbody>'
        + keys.map(function (k) {
          var st = apiKeyStatus(k);
          return "<tr><td>" + esc(k.label || "-") + '</td><td class="mono">' + esc(k.prefix || "") + '…</td><td>' + esc(EN_TEXT[k.scope === "master" ? "主人" : k.scope === "ops" ? "运营" : "只读"] || k.scope)
            + "</td><td class=\"mono\">" + esc((k.created_at || "").slice(0, 10)) + "</td><td class=\"mono\">" + esc(k.last_used_at ? k.last_used_at.slice(0, 16).replace("T", " ") : "-")
            + '</td><td><span class="badge ' + st.cls + '">' + esc(st.label) + '</span></td><td class="text-right nowrap"><button class="btn btn-ghost btn-sm" data-rotate="' + esc(k.id) + '" data-label="' + esc(k.label || "") + '">轮换</button> <button class="btn btn-outline-danger btn-sm" data-revoke="' + esc(k.id) + '" data-label="' + esc(k.label || "") + '">撤销</button></td></tr>';
        }).join("") + "</tbody></table></div>";
      $$("[data-revoke]", box).forEach(function (btn) {
        btn.addEventListener("click", function () { revokeAPIKey(btn.getAttribute("data-revoke"), btn.getAttribute("data-label")); });
      });
      $$("[data-rotate]", box).forEach(function (btn) {
        btn.addEventListener("click", function () { rotateAPIKey(btn.getAttribute("data-rotate"), btn.getAttribute("data-label")); });
      });
    });
  }
  function createAPIKey() {
    var label = ($("#keyLabel").value || "").trim();
    if (!label) { toast("请输入备注", "err"); return; }
    var btn = $("#newKey");
    btn.disabled = true;
    api("/jiying/api/keys", { method: "POST", form: { label: label, scope: $("#keyScope").value, expires_days: $("#keyDays").value } }).then(function (r) {
      btn.disabled = false;
      if (r.code !== 200) { toast(r.msg || r.message || "生成失败", "err"); return; }
      $("#keyLabel").value = "";
      loadAPIKeys();
      showNewKey(r.data && r.data.token);
    });
  }
  function revokeAPIKey(id, label) {
    confirmDialog("撤销 API Key", "撤销后，使用「" + label + "」的调用会立即失效。", "撤销", function () {
      api("/jiying/api/keys/delete", { method: "POST", form: { id: id } }).then(function (r) {
        if (r.code === 200) { toast("已撤销", "ok"); loadAPIKeys(); }
        else toast(r.msg || r.message || "撤销失败", "err");
      });
    });
  }
  function rotateAPIKey(id, label) {
    confirmDialog("轮换 API Key", "将立即作废「" + label + "」的旧密钥并生成新密钥，正在使用旧密钥的调用会中断。", "轮换", function () {
      api("/jiying/api/keys/rotate", { method: "POST", form: { id: id } }).then(function (r) {
        if (r.code === 200) { toast("已轮换", "ok"); loadAPIKeys(); showNewKey(r.data && r.data.token); }
        else toast(r.msg || r.message || "轮换失败", "err");
      });
    });
  }
  var keyRevealOpen = false;
  function showNewKey(token) {
    if (!token) return;
    keyRevealOpen = true;
    showModal("API Key 已创建",
      '<p class="rl-confirm-msg">这是唯一一次显示明文，关闭后无法找回。</p>'
      + '<div class="key-token mono" id="newKeyToken">' + esc(token) + "</div>"
      + '<div class="input-row mt-16"><button class="btn btn-ghost btn-sm" id="copyToken">复制密钥</button>'
      + '<button class="btn btn-ghost btn-sm" id="copyKeyPrompt">复制接入说明</button></div>',
      '<button class="btn btn-primary" id="keySaved">我已保存</button>');
    $("#copyToken").addEventListener("click", function () { copyPlain(token, "已复制"); });
    $("#copyKeyPrompt").addEventListener("click", function () { copyPlain(aiPromptText(token), "已复制说明"); });
    $("#keySaved").addEventListener("click", function () {
      keyRevealOpen = false;
      closeModal();
    });
  }

  function tile(label, val, sub) {
    return '<div class="stat-cell tile"><span class="t-lab">' + esc(label) + '</span><span class="t-val">' + esc(val) + "</span>" + (sub ? '<span class="t-sub">' + esc(sub) + "</span>" : "") + "</div>";
  }
  function setTile(i, val, sub, tone) {
    var t = $$("#observeTiles .tile")[i];
    if (!t) return;
    var v = t.querySelector(".t-val");
    if (v) {
      var changed = v.textContent !== val;
      v.textContent = val;
      v.className = "t-val" + (tone ? " t-" + tone : "");
      if (changed) { v.classList.remove("rl-flash"); void v.offsetWidth; v.classList.add("rl-flash"); }
    }
    if (sub) { var s = t.querySelector(".t-sub"); if (s) s.textContent = sub; }
  }
  function fmtDur(sec) {
    sec = Math.max(0, Math.floor(sec));
    var d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
    if (d) return d + "d " + h + "h";
    if (h) return h + "h " + m + "m";
    if (m) return m + "m " + (sec % 60) + "s";
    return sec + "s";
  }
  // 解析 /metrics 里的 RPC 聚合行，返回按方法名排序的表格行。
  function rpcRows(txt) {
    var rows = {};
    function row(method) {
      if (!rows[method]) rows[method] = { method: method, ok: 0, failed: 0, avg: null, codes: [] };
      return rows[method];
    }
    txt.split("\n").forEach(function (line) {
      var m = line.match(/^jiying_app_calls_total\{method="([^"]+)",outcome="(ok|error)"\}\s+([0-9.eE+-]+)$/);
      if (m) {
        var r = row(m[1]);
        if (m[2] === "ok") r.ok += parseFloat(m[3]);
        else r.failed += parseFloat(m[3]);
        return;
      }
      m = line.match(/^jiying_app_call_errors_total\{method="([^"]+)",code="([^"]+)"\}\s+([0-9.eE+-]+)$/);
      if (m) { row(m[1]).codes.push(m[2] + " × " + m[3]); return; }
      m = line.match(/^jiying_app_call_duration_milliseconds_avg\{method="([^"]+)"\}\s+([0-9.eE+-]+)$/);
      if (m) { row(m[1]).avg = parseFloat(m[2]); }
    });
    return Object.keys(rows).sort().map(function (k) { return rows[k]; });
  }
  function renderRpc(txt) {
    var box = $("#observeRpc");
    if (!box) return;
    var rows = rpcRows(txt);
    if (!rows.length) {
      box.innerHTML = emptyState("activity", "暂无 RPC 调用", "应用通道产生调用后，这里会按方法显示成功率与耗时。");
      return;
    }
    box.innerHTML = '<div class="table-wrap"><table class="table table-sm"><thead><tr>'
      + '<th>方法</th><th class="text-end">成功</th><th class="text-end">失败</th><th class="text-end">平均耗时</th><th>错误码</th>'
      + "</tr></thead><tbody>"
      + rows.map(function (r) {
        var avg = r.avg == null ? "—" : (r.avg < 10 ? r.avg.toFixed(1) : Math.round(r.avg)) + " ms";
        return "<tr><td class=\"mono\">" + esc(r.method) + "</td>"
          + '<td class="text-end mono">' + r.ok + "</td>"
          + '<td class="text-end mono' + (r.failed ? " text-danger" : "") + '">' + r.failed + "</td>"
          + '<td class="text-end mono">' + avg + "</td>"
          + '<td class="mono muted">' + (r.codes.length ? esc(r.codes.join(" · ")) : "—") + "</td></tr>";
      }).join("")
      + "</tbody></table></div>";
  }
  // 从 Prometheus 文本中取指标值：metric(name,{labels}) 精确匹配样本名。
  function metricVal(txt, name, labelMatch) {
    var re = new RegExp("^" + name + "(?:\\{[^}]*\\})?\\s+([0-9.eE+-]+)\\s*$", "m");
    var lines = txt.split("\n");
    for (var i = 0; i < lines.length; i++) {
      if (lines[i].charAt(0) === "#") continue;
      if (labelMatch && lines[i].indexOf(labelMatch) < 0) continue;
      var m = lines[i].match(re);
      if (m) return parseFloat(m[1]);
    }
    return null;
  }
  function loadObserve() {
    fetch("/healthz").then(function (r) { return r.status; }).then(function (s) {
      setTile(0, s === 200 ? "正常" : "异常", s === 200 ? "GET /healthz · 200" : "GET /healthz · " + s, s === 200 ? "ok" : "err");
    }).catch(function () { });
    fetch("/metrics").then(function (r) {
      if (r.status === 401 || r.status === 403) return { denied: true, status: r.status };
      return r.text().then(function (txt) { return { txt: txt }; });
    }).then(function (res) {
      var box = $("#observeRaw");
      if (res.denied) {
        if (box) box.textContent = "指标接口需要鉴权（HTTP " + res.status + "）。请在服务端配置 metrics.allow_anonymous: true，或为采集器配置 JIYING_METRICS_TOKEN。";
        setTile(1, "需鉴权", "GET /metrics · " + res.status, "warn");
        return;
      }
      var txt = res.txt || "";
      if (box) box.textContent = txt || "（无指标）";
      renderRpc(txt || "");
      var up = metricVal(txt, "jiying_uptime_seconds");
      if (up != null) { setTile(1, fmtDur(up), "进程已运行"); syncUptime(up); }
      var msg = metricVal(txt, "jiying_messages_total");
      if (msg != null) setTile(2, String(msg), "累计接收");
      var run = metricVal(txt, "jiying_tasks", 'status="running"');
      var pend = metricVal(txt, "jiying_tasks", 'status="pending"');
      var done = metricVal(txt, "jiying_tasks", 'status="done"');
      var fail = metricVal(txt, "jiying_tasks", 'status="failed"');
      if (run != null) setTile(3, String(run), "待 " + (pend || 0) + " · 完成 " + (done || 0));
      var app = metricVal(txt, "jiying_channel_up", 'channel="app"');
      var acc = metricVal(txt, "jiying_channel_up", 'channel="account"');
      if (app != null) setTile(4, (app ? "应用在线" : "应用离线"), "账号" + (acc ? "已登录" : "未登录"), app ? "ok" : "err");
      var rl = metricVal(txt, "jiying_ratelimit_rejected_total");
      if (rl != null) setTile(5, String(rl), "累计拒绝 · 任务失败 " + (fail || 0));
    }).catch(function () { });
  }
