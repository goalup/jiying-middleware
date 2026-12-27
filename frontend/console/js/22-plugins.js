/* 22-plugins.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 插件（脚本资产） ---------- */
  var SCRIPT_LANG_LABEL = { js: "JavaScript", python: "Python" };
  var SENDER_LABEL = { user: "对方", system: "系统", bot: "机器人", app: "应用" };
  var SCRIPT_EXT = { js: ".js", python: ".py" };
  var SCRIPT_TPL = {
    js: '// [title: 示例插件]\n// [author: 我]\n// [rule: ^示例$]\n// [description: 示例插件]\nresult = "hello " + args;\n',
    python: '# [title: 示例插件]\n# [author: 我]\n# [rule: ^示例$]\n# [description: 示例插件]\nprint("hello " + __import__("os").environ.get("JIYING_ARGS", ""))\n'
  };
  // 模板库降低上手成本：空白模板之外，给出可直接运行的发送与提醒示例。
  var SCRIPT_TEMPLATES = [
    { id: "js-basic", lang: "js", name: "demo.js", title: "JavaScript 空白模板" },
    { id: "py-basic", lang: "python", name: "demo.py", title: "Python 空白模板" },
    {
      id: "js-send", lang: "js", name: "echo.js", title: "回发消息（JavaScript）",
      code: "// [title: 回发消息]\n// [description: 把参数原样发回当前会话]\n// [rule: ^回发\\s+(.+)$]\nvar text = String(args || \"\").trim();\nif (!text) {\n  result = \"用法：回发 内容\";\n} else {\n  sendText(text);\n  result = \"已发送\";\n}\n"
    },
    {
      id: "py-send", lang: "python", name: "remind.py", title: "回发消息（Python）",
      code: "# [title: 定时提醒]\n# [description: 把参数作为提醒发回当前会话]\n# [rule: ^提醒\\s+(.+)$]\nimport os\nmsg = os.environ.get(\"JIYING_ARGS\", \"\").strip() or \"该处理这件事了\"\nprint(\"SEND:\" + msg)\n"
    }
  ];
  function renderScripts() {
    var cont = $("#view-scripts");
    cont.innerHTML = '<div class="page-head"><div><h2>插件</h2><p>按分类归档的插件资产，支持一个插件服务多个应用；安装后会自动登记为可调用功能</p></div><div class="spacer"></div>'
      + '<button class="btn btn-ghost btn-sm" onclick="Relay.go(\'features\')">功能管理 →</button>'
      + (canManageCode() ? '<button class="btn btn-primary" id="newScript">新建插件</button>' : '<button class="btn btn-primary" id="newScript" disabled' + codeManageTitle() + '>新建插件</button>') + '</div>'
      + '<div class="panel"><div class="plugin-toolbar">'
      + '<div class="plugin-tree-map" id="scriptTreeMap"></div>'
      + '<div class="spacer"></div>'
      + '<input class="input plugin-search" id="scriptSearch" type="search" placeholder="搜索插件 / 分类 / 服务 / 应用" aria-label="搜索插件">'
      + '<div class="seg" id="scriptViewToggle" role="group" aria-label="插件视图"><button type="button" data-sview="tree">目录</button><button type="button" data-sview="list">列表</button></div>'
      + '</div><div class="panel-body" id="scriptList">' + loadingState() + '</div></div>'
      + '<div class="panel mt-16"><div class="panel-head"><h3>技能</h3><span class="hint">可被插件 require 复用的 JS 模块，或 Markdown 说明；安装前会隔离试跑</span><div class="spacer"></div><button class="btn btn-primary btn-sm" id="newSkill"' + (canManageCode() ? '>安装技能</button>' : ' disabled title="仅主控控制台可安装/修改代码">安装技能</button>') + '</div><div class="panel-body" id="skillList">' + loadingState() + '</div></div>';
    var n = $("#newScript");
    if (n) n.addEventListener("click", function () { openScriptModal(null); });
    var ns = $("#newSkill");
    if (ns) ns.addEventListener("click", openSkillModal);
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
      var box = $("#scriptList");
      if (!box) return;
      if (r.code !== 200) { errorState(box, "puzzle", "插件列表加载失败", r.msg || r.message, loadScripts); return; }
      SCRIPT_CACHE = r.data || [];
      if (!SCRIPT_CACHE.length) {
        box.innerHTML = emptyState("puzzle", "暂无插件", "插件放在 scripts 目录下，安装后会自动登记为可调用功能。", canManageCode() ? '<button class="btn btn-primary btn-sm" id="scriptEmptyAdd">新建插件</button>' : '');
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
    var detail = [];
    if (s.description) detail.push(esc(s.description));
    detail.push((s.size || 0) + " B");
    if (s.rules && s.rules.length) detail.push("规则 " + esc(s.rules.join(" / ")));
    return '<div class="list-item plugin-row" data-name="' + esc(s.name) + '"><div class="ico li-ico">' + pluginIcon(s.icon) + '</div>'
      + '<div class="grow rl-clickable" onclick="Relay.editScript(' + jsArg(encodeURIComponent(s.name)) + ')"><div class="name">' + esc(s.title || s.name) + ' <span class="badge badge-off">' + esc(s.name) + '</span> ' + meta + '</div>'
      + '<div class="desc">' + detail.join(" · ") + '</div><div class="app-chips">' + scriptAppChips(s) + "</div></div>"
      + '<div class="actions">'
      + '<button class="btn btn-ghost btn-sm" onclick="Relay.editScriptApps(' + jsArg(encodeURIComponent(s.name)) + ')">应用范围</button>'
      + (s.config_schema && s.config_schema.length ? '<button class="btn btn-ghost btn-sm" onclick="Relay.scriptConfig(' + jsArg(encodeURIComponent(s.name)) + ')">配置</button>' : "")
      + (canManageCode() ? '<button class="btn btn-ghost btn-sm" onclick="Relay.editScript(' + jsArg(encodeURIComponent(s.name)) + ')">编辑</button>' : '<button class="btn btn-ghost btn-sm" disabled' + codeManageTitle() + '>编辑</button>')
      + '<button class="btn btn-ghost btn-sm" onclick="Relay.runScript(' + jsArg(encodeURIComponent(s.name)) + ')">运行</button>'
      + (canManageCode() ? '<button class="btn btn-outline-danger btn-sm" onclick="Relay.delScript(' + jsArg(encodeURIComponent(s.name)) + ')">删除</button>' : '<button class="btn btn-outline-danger btn-sm" disabled' + codeManageTitle() + '>删除</button>') + '</div></div>';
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
      box.innerHTML = emptyState("search", kw ? "没有匹配的插件" : "暂无插件", kw ? "换个关键词，或清空搜索查看全部插件。" : "插件放在 scripts 目录下，安装后会自动登记为可调用功能。");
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
      }
    });
  }
  function openScriptModal(prefill) {
    if (denyCodeWrite()) return;
    var isEdit = !!(prefill && prefill.name);
    var lang = (prefill && prefill.lang === "python") ? "python" : "js";
    var name = isEdit ? prefill.name : "demo.js";
    var code = isEdit ? (prefill.content || "") : SCRIPT_TPL[lang];
    showModal(isEdit ? "编辑插件" : "新建插件",
      (isEdit ? "" : '<div class="field"><label>模板</label><select class="select" id="sm_tpl">'
        + SCRIPT_TEMPLATES.map(function (x) { return '<option value="' + esc(x.id) + '">' + esc(x.title) + "</option>"; }).join("")
        + '</select><div class="hint">选一个接近需求的模板，再改文件名和代码即可安装。</div></div>')
      + '<div class="grid grid-2"><div class="field"><label>插件文件名</label><input class="input" id="sm_name" value="' + esc(name) + '" placeholder="demo.js"></div>'
      + '<div class="field"><label>语言</label><select class="select" id="sm_lang"><option value="js">JavaScript</option><option value="python">Python</option></select></div></div>'
      + '<div class="field"><label>插件代码</label><textarea class="input code-editor" id="sm_code" rows="16" spellcheck="false"></textarea></div>'
      + '<p style="color:var(--muted);font-size:12px;margin:6px 0 0">JavaScript 用 <code>result</code> 返回结果；Python 用标准输出返回结果，以 <code>SEND:</code> 开头的行会作为会话消息回发。头部注释可用 <code>[title: ...]</code>、<code>[class: 分类]</code>、<code>[service: 服务名]</code>、<code>[apps: 应用ID]</code>、<code>[rule: ...]</code>、<code>[cron: ...]</code>、<code>[admin: true]</code> 声明元数据（兼容 AutMan）；同一 <code>service</code> 的插件会收进同一服务文件夹。</p>',
      '<button class="btn btn-ghost" onclick="Relay.closeModal()">取消</button><button class="btn btn-primary" id="sm_save">' + (isEdit ? "保存" : "安装") + "</button>");
    var codeEl = $("#sm_code"), langEl = $("#sm_lang"), nameEl = $("#sm_name");
    codeEl.value = code;
    langEl.value = lang;
    bindCodeEditor(codeEl);
    var tplEl = $("#sm_tpl");
    if (tplEl) tplEl.addEventListener("change", function () {
      var tpl = SCRIPT_TEMPLATES.filter(function (x) { return x.id === tplEl.value; })[0];
      if (!tpl) return;
      lang = tpl.lang;
      langEl.value = tpl.lang;
      nameEl.value = tpl.name;
      codeEl.value = tpl.code || SCRIPT_TPL[tpl.lang];
    });
    langEl.addEventListener("change", function () {
      var prevTpl = SCRIPT_TPL[lang];
      lang = this.value;
      if (codeEl.value === "" || codeEl.value === prevTpl) codeEl.value = SCRIPT_TPL[lang];
      if (/\.(js|py)$/i.test(nameEl.value.trim())) nameEl.value = nameEl.value.trim().replace(/\.(js|py)$/i, SCRIPT_EXT[lang]);
    });
    $("#sm_save").addEventListener("click", function () {
      var nm = nameEl.value.trim();
      var body = codeEl.value;
      if (!nm || !body) { toast("请填写文件名与代码", "err"); return; }
      if (!/\.(js|py)$/i.test(nm)) nm += SCRIPT_EXT[langEl.value];
      var risk = scriptRiskReasons(nm, body);
      var form = { name: nm, code: body };
      if (risk.length && !window.confirm("脚本包含：" + risk.join("、") + "。确认安装并允许其以服务权限运行？")) return;
      if (risk.length) form.confirm = "true";
      api("/jiying/api/script/install", { method: "POST", form: form }).then(function (r) {
        if (r.code === 200) { closeModal(); toast(r.data || "已安装", "ok"); loadScripts(); }
        else toast(r.msg || "安装失败", "err");
      });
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
    switchView("scripts");
    editScript(encodeURIComponent(nm));
  }
  function runScript(name) {
    var nm = decodeURIComponent(name);
    showModal("运行插件 · " + esc(nm),
      '<div class="field"><label>参数（可选）</label><input class="input" id="sm_args" placeholder="参数"></div>'
      + '<div class="field"><label>输出</label><pre class="script-out" id="sm_out">点击运行查看结果</pre></div>',
      '<button class="btn btn-ghost" onclick="Relay.closeModal()">关闭</button><button class="btn btn-primary" id="sm_run">运行</button>');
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
    confirmDialog("删除插件", "确认删除插件 " + nm + " ？其登记的可调用功能会一并移除。", "删除", function () {
      api("/jiying/api/script/delete", { method: "POST", form: { name: nm } }).then(function (r) {
        if (r.code === 200) { toast("已删除", "ok"); loadScripts(); }
        else toast(r.msg || "删除失败", "err");
      });
    });
  }
