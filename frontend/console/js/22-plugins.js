/* 22-plugins.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 插件（脚本资产） ---------- */
  var SCRIPT_LANG_LABEL = { js: "JavaScript", python: "Python" };
  var SENDER_LABEL = { user: "对方", system: "系统", bot: "机器人", app: "应用" };
  var SCRIPT_EXT = { js: ".js", python: ".py" };
  // 模板库降低上手成本：Agent 工具、HTTP 调用与关键词回复都可直接改名改参数后上线。
  var SCRIPT_TEMPLATES = [
    {
      id: "agent-js", lang: "js", name: "text_tool.js", title: "Agent 工具 · JavaScript（推荐）",
      meta: {
        title: "文本处理", version: "1.0.0", class: "Agent 工具", service: "通用工具",
        description: "接收 Agent 传入的参数并返回处理结果",
        params: [{ name: "text", desc: "要处理的内容" }]
      },
      body: [
        "// Agent 会把工具参数按声明顺序拼成 args 传入；result 作为工具结果返回。",
        "var text = String(args || \"\").trim();",
        "if (!text) {",
        "  result = \"请提供要处理的内容\";",
        "} else {",
        "  log(\"收到参数：\" + text);",
        "  result = \"已处理：\" + text;",
        "}"
      ].join("\n")
    },
    {
      id: "agent-py", lang: "python", name: "text_tool.py", title: "Agent 工具 · Python",
      meta: {
        title: "文本处理（Python）", version: "1.0.0", class: "Agent 工具", service: "通用工具",
        description: "接收 Agent 传入的参数并返回处理结果",
        params: [{ name: "text", desc: "要处理的内容" }]
      },
      body: [
        "import os",
        "msg = os.environ.get(\"JIYING_ARGS\", \"\").strip()",
        "if not msg:",
        "    print(\"请提供要处理的内容\")",
        "else:",
        "    print(\"已处理：\" + msg)"
      ].join("\n")
    },
    {
      id: "http-py", lang: "python", name: "http_lookup.py", title: "HTTP 查询 · Python（含配置项）",
      meta: {
        title: "接口查询示例", version: "1.0.0", class: "Agent 工具", service: "通用工具",
        description: "调用外部 HTTP 接口并把 JSON 结果返回给 Agent",
        params: [{ name: "query", desc: "查询关键词" }],
        configs: [
          { key: "api_base", type: "string", def: "httpbin.org", desc: "接口域名，末尾不带 /" },
          { key: "api_key", type: "secret", def: "", desc: "接口密钥（可选）" }
        ]
      },
      body: [
        "# 配置项会注入为环境变量 JIYING_CFG_<KEY>，也可读取完整 JSON：JIYING_CONFIG。",
        "import json, os, urllib.parse, urllib.request",
        "base = \"https://\" + os.environ.get(\"JIYING_CFG_API_BASE\", \"httpbin.org\").rstrip(\"/\")",
        "key = os.environ.get(\"JIYING_CFG_API_KEY\", \"\")",
        "q = urllib.parse.quote(os.environ.get(\"JIYING_ARGS\", \"\").strip())",
        "headers = {\"User-Agent\": \"jiying-plugin\"}",
        "if key:",
        "    headers[\"Authorization\"] = \"Bearer \" + key",
        "req = urllib.request.Request(base + \"/get?q=\" + q, headers=headers)",
        "with urllib.request.urlopen(req, timeout=10) as resp:",
        "    data = json.loads(resp.read().decode(\"utf-8\"))",
        "print(json.dumps({\"query\": q, \"echo\": data.get(\"args\")}, ensure_ascii=False))"
      ].join("\n")
    },
    {
      id: "js-send", lang: "js", name: "reply_tool.js", title: "回发消息 · JavaScript",
      meta: {
        title: "回发消息", version: "1.0.0", class: "消息回复", service: "消息工具",
        description: "把参数作为消息发回当前会话",
        params: [{ name: "text", desc: "要发送的文本" }]
      },
      body: [
        "var text = String(args || \"\").trim();",
        "if (!text) {",
        "  result = \"请填写要发送的内容\";",
        "} else if (sendText(text)) {",
        "  result = \"已发送\";",
        "} else {",
        "  result = \"当前没有可用的会话上下文（试跑时不会真的发送）\";",
        "}"
      ].join("\n")
    },
    {
      id: "js-rule", lang: "js", name: "keyword_reply.js", title: "关键词自动回复",
      meta: {
        title: "关键词回复", version: "1.0.0", class: "消息回复", service: "消息工具",
        description: "收到匹配规则的文字时自动回复",
        rules: ["^你好$"]
      },
      body: [
        "// [rule: ...] 声明的正则命中消息后会触发本插件，args 为消息原文。",
        "result = \"你好，我在。\";"
      ].join("\n")
    },
    {
      id: "blank-js", lang: "js", name: "my_plugin.js", title: "空白模板 · JavaScript",
      meta: { class: "通用", service: "" },
      body: "// 在这里编写插件逻辑\nresult = \"hello \" + args;\n"
    },
    {
      id: "blank-py", lang: "python", name: "my_plugin.py", title: "空白模板 · Python",
      meta: { class: "通用", service: "" },
      body: "# 在这里编写插件逻辑\nimport os\nprint(\"hello \" + os.environ.get(\"JIYING_ARGS\", \"\"))\n"
    }
  ];

  function renderScripts() {
    var cont = $("#view-scripts");
    cont.innerHTML = '<div class="page-head"><div><h2>插件</h2><p>在面板内编写、试跑、发布与回滚插件（脚本资产）；插件可对接 Agent 工具、关键词回复与定时任务</p></div><div class="spacer"></div>'
      + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("go", ["agent"]) + '>Agent 工作台 →</button>'
      + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("go", ["features"]) + '>功能管理 →</button>'
      + (canManageCode() ? '<button class="btn btn-primary" id="newScript">新建插件</button>' : '<button class="btn btn-primary" id="newScript" disabled' + codeManageTitle() + '>新建插件</button>') + '</div>'
      + '<div class="panel"><div class="plugin-toolbar">'
      + '<div class="plugin-tree-map" id="scriptTreeMap"></div>'
      + '<div class="spacer"></div>'
      + '<input class="input plugin-search" id="scriptSearch" type="search" placeholder="搜索插件 / 分类 / 服务 / 应用" aria-label="搜索插件">'
      + '<div class="seg" id="scriptViewToggle" role="group" aria-label="插件视图"><button type="button" data-sview="tree">目录</button><button type="button" data-sview="list">列表</button></div>'
      + '</div><div class="panel-body" id="scriptList">' + loadingState() + '</div></div>'
      + '<div class="panel mt-16"><div class="panel-head"><h3>技能</h3><span class="hint">可被插件 require 复用的 JS 模块，或 Markdown 说明；支持在线编写、试跑与历史版本</span><div class="spacer"></div><button class="btn btn-primary btn-sm" id="newSkill"' + (canManageCode() ? '>新建技能</button>' : ' disabled title="仅主控控制台可安装/修改代码">新建技能</button>') + '</div><div class="panel-body" id="skillList">' + loadingState() + '</div></div>';
    var n = $("#newScript");
    if (n) n.addEventListener("click", function () { openScriptModal(null); });
    var ns = $("#newSkill");
    if (ns) ns.addEventListener("click", function () { openSkillModal(); });
    var search = $("#scriptSearch");
    if (search) search.addEventListener("input", function () { paintScripts(); });
    $$("#scriptViewToggle [data-sview]").forEach(function (b) {
      b.addEventListener("click", function () {
        state.scriptView = b.getAttribute("data-sview");
        paintScripts();
      });
    });
    bindScriptFolders();
    loadScripts();
    loadSkills();
  }
  var SCRIPT_CACHE = [];
  function loadScripts() {
    api("/jiying/api/scripts").then(function (r) {
      if (r.code === 200) SCRIPT_CACHE = r.data || [];
      var box = $("#scriptList");
      if (!box) return;
      if (r.code !== 200) { errorState(box, "puzzle", "插件列表加载失败", r.msg || r.message, loadScripts); return; }
      if (!SCRIPT_CACHE.length) {
        box.innerHTML = emptyState("puzzle", "暂无插件", "点击「新建插件」从模板开始编写 Agent 工具或消息插件，保存后会自动登记为可调用功能。", canManageCode() ? '<button class="btn btn-primary btn-sm" id="scriptEmptyAdd">新建插件</button>' : '');
        var b = $("#scriptEmptyAdd");
        if (b) b.addEventListener("click", function () { openScriptModal(null); });
        paintScriptTreeMap();
        return;
      }
      loadScriptAppMap(function () { paintScripts(); });
      paintScripts();
    }).catch(function () { errorState($("#scriptList"), "puzzle", "插件列表加载失败", "网络异常，请检查服务状态。", loadScripts); });
  }
  // 应用名与头像来自连接池；只拉一次，插件列表即可把应用 ID 显示成人名与头像。
  function loadScriptAppMap(cb) {
    if (state.appNamesLoaded) { if (cb) cb(); return; }
    api("/jiying/api/connections", { silent: true }).then(function (r) {
      var apps = (r && r.data && r.data.apps) || [];
      state.apps = apps;
      apps.forEach(function (a) {
        var id = String(a.app_id || "");
        if (!id) return;
        state.appNames[id] = { name: a.name || state.appProfiles[id] && state.appProfiles[id].name || shortID(id), avatar: a.avatar_url || state.appProfiles[id] && state.appProfiles[id].avatar_url || "" };
      });
      state.appNamesLoaded = true;
      if (cb) cb();
    }).catch(function () { state.appNamesLoaded = true; if (cb) cb(); });
  }
  function scriptClass(s) {
    var c = String((s && s.class) || "").trim();
    return c || "未分类";
  }
  // 服务用于把同一业务/项目的多个插件收进一个子文件夹，与分类形成「分类 → 服务 → 插件」三层。
  function scriptService(s) {
    return String((s && s.service) || "").trim();
  }
  function scriptFilterText(s) {
    var apps = (s.apps || []).map(function (id) { var a = state.appNames[id]; return (a && a.name) || id; });
    return [s.title, s.name, s.class, s.service, s.description, (s.rules || []).join(" "), (s.platform || []).join(" "), apps.join(" ")].join(" ").toLowerCase();
  }
  function scriptAppChips(s) {
    var apps = s.apps || [];
    if (!apps.length || apps.indexOf("*") >= 0) return '<span class="app-chip app-chip-all"><span class="ico">' + ico("layers") + '</span>全部应用</span>';
    return apps.map(function (id) {
      var a = state.appNames[id] || {};
      var name = a.name || shortID(id);
      var av = a.avatar ? '<span class="app-chip-av">' + avatarInner(a.avatar, name) + "</span>" : '<span class="app-chip-av app-chip-av-fb">' + esc(name.charAt(0).toUpperCase()) + "</span>";
      return '<span class="app-chip" title="' + esc(id) + '">' + av + esc(name) + "</span>";
    }).join("");
  }
  function scriptRow(s) {
    var lang = s.lang === "python" ? "python" : "js";
    var meta = '<span class="badge badge-off">' + (SCRIPT_LANG_LABEL[lang] || lang) + '</span>';
    if (s.version) meta += ' <span class="badge badge-info">v' + esc(s.version) + '</span>';
    if (s.admin) meta += ' <span class="badge badge-warn">主控</span>';
    if (s.config_schema && s.config_schema.length) meta += ' <span class="badge badge-off">配置 ' + s.config_schema.length + '</span>';
    var detail = [];
    if (s.description) detail.push(esc(s.description));
    detail.push((s.size || 0) + " B");
    if (s.rules && s.rules.length) detail.push("规则 " + esc(s.rules.join(" / ")));
    return '<div class="list-item plugin-row" data-name="' + esc(s.name) + '"><div class="ico li-ico">' + pluginIcon(s.icon) + '</div>'
      + '<div class="grow rl-clickable" ' + rlActAttr("editScript", [encodeURIComponent(s.name)]) + '><div class="name">' + esc(s.title || s.name) + ' <span class="badge badge-off">' + esc(s.name) + '</span> ' + meta + '</div>'
      + '<div class="desc">' + detail.join(" · ") + '</div><div class="app-chips">' + scriptAppChips(s) + "</div></div>"
      + '<div class="actions">'
      + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("editScriptApps", [encodeURIComponent(s.name)]) + '>应用范围</button>'
      + (s.config_schema && s.config_schema.length ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("scriptConfig", [encodeURIComponent(s.name)]) + '>配置</button>' : "")
      + (canManageCode() ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("editScript", [encodeURIComponent(s.name)]) + '>编辑</button>' : '<button class="btn btn-ghost btn-sm" disabled' + codeManageTitle() + '>编辑</button>')
      + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("runScript", [encodeURIComponent(s.name)]) + '>运行</button>'
      + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("scriptHistory", ["script", encodeURIComponent(s.name)]) + '>历史</button>'
      + (canManageCode() ? '<button class="btn btn-outline-danger btn-sm" ' + rlActAttr("delScript", [encodeURIComponent(s.name)]) + '>删除</button>' : '<button class="btn btn-outline-danger btn-sm" disabled' + codeManageTitle() + '>删除</button>') + '</div></div>';
  }
  function scriptGroups(list) {
    var groups = {};
    list.forEach(function (s) { var c = scriptClass(s); (groups[c] = groups[c] || []).push(s); });
    return groups;
  }
  function paintScriptTreeMap() {
    var el = $("#scriptTreeMap");
    if (!el) return;
    var groups = scriptGroups(SCRIPT_CACHE || []);
    var classes = Object.keys(groups).sort(function (a, b) { return a.localeCompare(b, "zh"); });
    var appSet = {}, serviceSet = {};
    (SCRIPT_CACHE || []).forEach(function (s) {
      (s.apps || []).forEach(function (id) { if (id !== "*") appSet[id] = 1; });
      var svc = scriptService(s);
      if (svc) serviceSet[scriptClass(s) + "//" + svc] = 1;
    });
    el.innerHTML = '<span class="ptm-node"><span class="ico">' + ico("puzzle") + "</span><b>" + (SCRIPT_CACHE || []).length + "</b> 插件</span>"
      + '<span class="ptm-link" aria-hidden="true"></span>'
      + '<span class="ptm-node"><span class="ico">' + ico("folder") + "</span><b>" + classes.length + "</b> 分类</span>"
      + '<span class="ptm-link" aria-hidden="true"></span>'
      + '<span class="ptm-node"><span class="ico">' + ico("layers") + "</span><b>" + Object.keys(serviceSet).length + "</b> 服务</span>"
      + '<span class="ptm-link" aria-hidden="true"></span>'
      + '<span class="ptm-node"><span class="ico">' + ico("layers") + "</span><b>" + Object.keys(appSet).length + "</b> 应用</span>";
  }
  function paintScripts() {
    var box = $("#scriptList");
    if (!box) return;
    var kw = (($("#scriptSearch") || {}).value || "").trim().toLowerCase();
    var list = (SCRIPT_CACHE || []).filter(function (s) { return !kw || scriptFilterText(s).indexOf(kw) >= 0; });
    $$("#scriptViewToggle [data-sview]").forEach(function (b) { b.classList.toggle("active", b.getAttribute("data-sview") === state.scriptView); });
    paintScriptTreeMap();
    if (!list.length) {
      box.innerHTML = emptyState("search", kw ? "没有匹配的插件" : "暂无插件", kw ? "换个关键词，或清空搜索查看全部插件。" : "在面板内编写、试跑并发布你的第一个插件。");
      return;
    }
    if (state.scriptView === "list") {
      box.innerHTML = '<div class="list">' + list.slice().sort(function (a, b) {
        return scriptClass(a).localeCompare(scriptClass(b), "zh") || scriptService(a).localeCompare(scriptService(b), "zh") || String(a.name).localeCompare(String(b.name));
      }).map(function (s) {
        var svc = scriptService(s);
        return '<div class="plugin-flat"><span class="plugin-class-tag">' + esc(scriptClass(s)) + "</span>"
          + (svc ? '<span class="plugin-class-tag plugin-service-tag">' + esc(svc) + "</span>" : "")
          + scriptRow(s) + "</div>";
      }).join("") + "</div>";
      hydrateIcons();
      return;
    }
    var groups = scriptGroups(list);
    var classes = Object.keys(groups).sort(function (a, b) { return a.localeCompare(b, "zh"); });
    box.innerHTML = classes.map(function (cls) {
      var folded = state.scriptFolders[cls] === false;
      var items = groups[cls].slice().sort(function (a, b) { return String(a.name).localeCompare(String(b.name)); });
      var direct = [], services = {};
      items.forEach(function (s) {
        var svc = scriptService(s);
        if (svc) (services[svc] = services[svc] || []).push(s);
        else direct.push(s);
      });
      var svcNames = Object.keys(services).sort(function (a, b) { return a.localeCompare(b, "zh"); });
      var body = svcNames.map(function (svc) {
        var key = cls + "//" + svc;
        var subFolded = state.scriptFolders[key] === false;
        var svcItems = services[svc].slice().sort(function (a, b) { return String(a.name).localeCompare(String(b.name)); });
        return '<section class="plugin-folder plugin-folder-sub' + (subFolded ? " folded" : "") + '" data-folder="' + esc(key) + '">'
          + '<button type="button" class="plugin-folder-head" aria-expanded="' + (subFolded ? "false" : "true") + '"><span class="pf-chevron">' + ico("chevron-down") + '</span><span class="pf-ico">' + ico("layers") + '</span><b>' + esc(svc) + '</b><span class="pf-count">' + svcItems.length + '</span><span class="pf-line" aria-hidden="true"></span></button>'
          + '<div class="plugin-folder-body"><div class="list">' + svcItems.map(scriptRow).join("") + "</div></div></section>";
      }).join("");
      if (direct.length) body += '<div class="list">' + direct.map(scriptRow).join("") + "</div>";
      return '<section class="plugin-folder' + (folded ? " folded" : "") + '" data-folder="' + esc(cls) + '">'
        + '<button type="button" class="plugin-folder-head" aria-expanded="' + (folded ? "false" : "true") + '"><span class="pf-chevron">' + ico("chevron-down") + '</span><span class="pf-ico">' + ico("folder") + '</span><b>' + esc(cls) + '</b><span class="pf-count">' + items.length + '</span>'
        + (svcNames.length ? '<span class="pf-svc-count">' + svcNames.length + " 服务</span>" : "")
        + '<span class="pf-line" aria-hidden="true"></span></button>'
        + '<div class="plugin-folder-body">' + body + "</div></section>";
    }).join("");
    bindScriptFolders();
    hydrateIcons();
  }
  function bindScriptFolders() {
    $$("#scriptList .plugin-folder-head").forEach(function (b) {
      b.addEventListener("click", function () {
        var sec = b.parentNode;
        var cls = sec.getAttribute("data-folder");
        var folded = !sec.classList.contains("folded");
        sec.classList.toggle("folded", folded);
        b.setAttribute("aria-expanded", folded ? "false" : "true");
        state.scriptFolders[cls] = !folded;
      });
    });
  }
  function bindCodeEditor(el) {
    el.addEventListener("keydown", function (e) {
      if (e.key === "Tab") {
        e.preventDefault();
        var s = this.selectionStart, en = this.selectionEnd;
        this.value = this.value.slice(0, s) + "  " + this.value.slice(en);
        this.selectionStart = this.selectionEnd = s + 2;
        this.dispatchEvent(new Event("input"));
      }
    });
  }
  function editScript(name) {
    if (denyCodeWrite()) return;
    var nm = decodeURIComponent(name);
    api("/jiying/api/script/get", { method: "POST", form: { name: nm } }).then(function (r) {
      if (r.code !== 200 || !r.data) { toast(r.msg || "读取失败", "err"); return; }
      openScriptModal({ name: r.data.name, lang: r.data.lang, content: r.data.content });
    });
  }
  function editPluginOf(target) {
    var nm = decodeURIComponent(target || "");
    if (!nm) { toast("该功能未关联插件文件", "err"); return; }
    // 从功能页 / Agent 页直接就地打开编辑器，保存后留在当前页并刷新列表，不打断操作上下文。
    editScript(encodeURIComponent(nm));
  }
  function scriptHistory(kind, name) {
    var k = kind === "skill" ? "skill" : "script";
    var nm = decodeURIComponent(name || "");
    if (!nm) return;
    openRevisionHistory(k, nm, function () {
      if (k === "script") loadScripts();
      else loadSkills();
      if (state.view === "agent") loadAgentTools();
    });
  }
  function runScript(name) {
    var nm = decodeURIComponent(name);
    showModal("运行插件 · " + esc(nm),
      '<div class="field"><label>参数（可选）</label><input class="input" id="sm_args" placeholder="参数"></div>'
      + '<div class="field"><label>输出</label><pre class="script-out" id="sm_out">点击运行查看结果</pre></div>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button><button class="btn btn-primary" id="sm_run">运行</button>');
    $("#sm_run").addEventListener("click", function () {
      var out = $("#sm_out");
      out.textContent = "运行中…";
      api("/jiying/api/script/run", { method: "POST", form: { name: nm, args: $("#sm_args").value } }).then(function (r) {
        if (r.code === 200) out.textContent = (r.data === "" || r.data == null) ? "(无输出)" : String(r.data);
        else out.textContent = r.msg || "运行失败";
      }).catch(function () { out.textContent = "运行失败"; });
    });
  }
  function delScript(name) {
    if (denyCodeWrite()) return;
    var nm = decodeURIComponent(name);
    confirmDialog("删除插件", "确认删除插件 " + nm + " ？其登记的可调用功能会一并移除，删除前的内容会自动保留在历史版本中。", "删除", function () {
      api("/jiying/api/script/delete", { method: "POST", form: { name: nm } }).then(function (r) {
        if (r.code === 200) { toast("已删除，可在历史版本中找回", "ok"); loadScripts(); }
        else toast(r.msg || "删除失败", "err");
      });
    });
  }