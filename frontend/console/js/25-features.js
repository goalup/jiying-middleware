/* 25-features.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 功能管理 ---------- */
  var FEATURE_KIND = { builtin: "内置", http: "HTTP", script: "脚本" };
  var FEATURE_SCOPE = { public: "公开", master: "主控" };
  var FEATURE_IDENTITY = { app: "应用", user: "账号" };
  function metaBadge(text, cls) {
    return '<span class="badge ' + (cls || "badge-off") + '">' + esc(text) + "</span>";
  }
  function renderFeatures() {
    var cont = $("#view-features");
    cont.innerHTML = '<div class="page-head"><div><h2>功能管理</h2><p>面向即应会话与 Agent 的可调用功能：内置、HTTP 与脚本插件的启停、试跑、配置与在线编写</p></div><div class="spacer"></div>'
      + '<button class="btn btn-ghost btn-sm" data-rl-act="loadFeatures">刷新</button>'
      + (canManageCode() ? '<button class="btn btn-ghost btn-sm" id="newScriptFeature">新建插件（脚本）</button>' : '<button class="btn btn-ghost btn-sm" id="newScriptFeature" disabled' + codeManageTitle() + '>新建插件（脚本）</button>')
      + (canManageCode() ? '<button class="btn btn-primary btn-sm" id="newFeature">安装 HTTP 功能</button>' : '<button class="btn btn-primary btn-sm" id="newFeature" disabled' + codeManageTitle() + '>安装 HTTP 功能</button>') + '</div>'
      + '<div class="panel"><div class="panel-body" id="featureList">' + loadingState() + '</div></div>';
    var n = $("#newFeature");
    if (n) n.addEventListener("click", openFeatureModal);
    var ns = $("#newScriptFeature");
    if (ns) ns.addEventListener("click", function () { openScriptModal(null); });
    loadFeatures();
  }
  function featureSwitch(f) {
    return '<div class="form-check form-switch rl-switch" title="' + (f.enabled ? "点击停用" : "点击启用") + '">'
      + '<input class="form-check-input" type="checkbox" role="switch" aria-label="启用 ' + esc(f.name) + '" ' + (f.enabled ? "checked" : "")
      + ' ' + rlChangeAttr("setFeature", [f.name]) + '></div>';
  }
  function featureRow(f) {
    var on = Boolean(f.enabled);
    var kind = FEATURE_KIND[f.kind] || f.kind || "-";
    var ik = f.kind === "script" ? "code" : "zap";
    return '<div class="list-item rl-clickable' + (on ? "" : " rl-dim") + '" data-feature="' + esc(f.name) + '">'
      + '<div class="ico li-ico">' + ico(ik) + "</div>"
      + '<div class="grow"><div class="name">' + esc(f.name) + " " + metaBadge(kind) + " "
      + metaBadge(FEATURE_SCOPE[f.scope] || f.scope, f.scope === "public" ? "badge-info" : "badge-off") + " "
      + metaBadge(FEATURE_IDENTITY[f.identity] || f.identity, "badge-off")
      + (f.class ? " " + metaBadge(f.class, "badge-info") : "")
      + (f.service ? " " + metaBadge(f.service, "badge-off") : "")
      + (f.apps_locked ? " " + metaBadge("手动范围", "badge-warn") : "")
      + (f.confirm ? " " + metaBadge("需确认", "badge-warn") : "") + "</div>"
      + (f.kind === "script" ? '<div class="app-chips">' + scriptAppChips(f) + "</div>" : "")
      + '<div class="desc mono clip" title="' + esc(f.target) + '">' + esc(f.target || "-") + "</div></div>"
      + '<div class="actions">' + featureSwitch(f)
      + (f.kind === "script" ? (canManageCode() ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("editPluginOf", [encodeURIComponent(f.target || "")]) + '>编辑插件</button>' : '<button class="btn btn-ghost btn-sm" disabled' + codeManageTitle() + '>编辑插件</button>') : "")
      + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("featureDetail", [f.name]) + '>' + (canManageCode() ? "编辑配置" : "查看配置") + '</button>'
      + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("runFeature", [f.name]) + '>运行</button>'
      + (canManageCode() ? '<button class="btn btn-outline-danger btn-sm" ' + rlActAttr("delFeature", [f.name, f.kind || ""]) + '>删除</button>' : '<button class="btn btn-outline-danger btn-sm" disabled' + codeManageTitle() + '>删除</button>') + '</div></div>';
  }
  function loadFeatures() {
    loadScriptAppMap(function () { if (state.view === "features") paintFeatureList(); });
    api("/jiying/api/features").then(function (r) {
      var box = $("#featureList");
      if (!box) return;
      if (r.code !== 200) { errorState(box, "toggles", "功能列表加载失败", r.msg || r.message, loadFeatures); return; }
      var list = r.code === 200 && r.data ? r.data : [];
      if (!list.length) {
        var emptyActs = canManageCode() ? '<button class="btn btn-primary btn-sm" id="featureEmptyAdd">新建插件（脚本）</button><button class="btn btn-ghost btn-sm" id="featureEmptyHTTP">安装 HTTP 功能</button>' : '';
        box.innerHTML = emptyState("toggles", "暂无功能", "可以在面板内直接编写脚本插件，或安装 HTTP 功能；启用后 Agent 会自动获得对应工具。", emptyActs);
        var b = $("#featureEmptyAdd");
        if (b) b.addEventListener("click", function () { openScriptModal(null); });
        var bh = $("#featureEmptyHTTP");
        if (bh) bh.addEventListener("click", openFeatureModal);
        return;
      }
      state.featureRows = list;
      paintFeatureList();
    }).catch(function () { errorState($("#featureList"), "toggles", "功能列表加载失败", "网络异常，请检查服务状态。", loadFeatures); });
  }
  function paintFeatureList() {
    var box = $("#featureList");
    if (!box || !state.featureRows) return;
    var list = state.featureRows.slice().sort(function (a, b) {
      return String(a.class || "").localeCompare(String(b.class || ""), "zh") || String(a.kind).localeCompare(String(b.kind)) || String(a.name).localeCompare(String(b.name), "zh");
    });
    box.innerHTML = '<div class="list">' + list.map(featureRow).join("") + "</div>";
    box.onclick = function (e) {
      if (e.target.closest("button, input, select, a, label")) return;
      var row = e.target.closest("[data-feature]");
      if (row) featureDetail(row.getAttribute("data-feature"));
    };
    hydrateIcons();
  }
  function setFeature(name, on) {
    api("/jiying/api/feature/toggle", { method: "POST", form: { name: name, enabled: on ? "true" : "false" } }).then(function (r) {
      if (r.code === 200) toast(on ? "已启用 " + name : "已停用 " + name, "ok");
      else toast(r.msg || "操作失败", "err");
      loadFeatures();
    });
  }
  function runFeature(name) {
    showModal("运行功能 · " + name,
      '<div class="field"><label>参数（可选）</label><textarea class="input code-editor" id="fm_args" rows="3" placeholder="原样传给功能；HTTP / JSON 功能可直接填写 JSON"></textarea><div class="hint">参数会作为原始字符串传给功能，运行结果完整保留在下方。</div></div>'
      + '<div class="field" style="margin-top:10px"><label>运行结果</label><pre class="script-out" id="fm_out">点击运行查看完整结果</pre></div>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button><button class="btn btn-ghost" id="fm_copy" disabled>复制结果</button><button class="btn btn-primary" id="fm_run">运行</button>');
    var out = $("#fm_out"), btn = $("#fm_run"), copyBtn = $("#fm_copy");
    function setOut(v, ok) {
      out.textContent = v || "(无输出)";
      out.style.color = ok ? "" : "var(--err)";
      copyBtn.disabled = !v;
    }
    copyBtn.addEventListener("click", function () { copyPlain(out.textContent || "", "已复制结果"); });
    btn.addEventListener("click", function () {
      var label = btn.textContent;
      btn.disabled = true; btn.textContent = "运行中…";
      setOut("运行中…", true);
      api("/jiying/api/feature/run", { method: "POST", form: { name: name, args: $("#fm_args").value } }).then(function (r) {
        btn.disabled = false; btn.textContent = label;
        if (r.code === 200) {
          var text = r.data == null ? "" : String(r.data);
          try {
            var trimmed = text.trim();
            if (trimmed && (trimmed.charAt(0) === "{" || trimmed.charAt(0) === "[")) text = JSON.stringify(JSON.parse(trimmed), null, 2);
          } catch (e) { /* 非 JSON 输出按原文展示 */ }
          setOut(text, true);
          toast("运行完成", "ok");
        } else {
          setOut(r.msg || r.message || "运行失败", false);
        }
      }).catch(function () {
        btn.disabled = false; btn.textContent = label;
        setOut("网络异常，运行失败", false);
      });
    });
  }
  function featureByName(name) {
    var list = state.featureRows || [];
    for (var i = 0; i < list.length; i++) {
      if (String(list[i].name) === String(name)) return list[i];
    }
    return null;
  }
  function featureAppLabel(id) {
    var known = state.appNames && state.appNames[id];
    if (known && known.name) return known.name;
    var app = appLookup(id);
    return (app && app.name) || shortID(id);
  }
  function featureAppPicker(f) {
    var selected = (f.apps || []).slice();
    var all = !selected.length || selected.indexOf("*") >= 0;
    var ids = [], seen = {};
    function addApp(id) {
      id = String(id || "");
      if (id && id !== "*" && !seen[id]) { seen[id] = 1; ids.push(id); }
    }
    (state.apps || []).forEach(function (a) { addApp(a.app_id); });
    // 未接入连接池时，仍保留功能与插件清单中出现过的应用 ID，避免只能选「全部应用」。
    (state.featureRows || []).forEach(function (row) { (row.apps || []).forEach(addApp); });
    (SCRIPT_CACHE || []).forEach(function (row) { (row.apps || []).forEach(addApp); });
    selected.forEach(addApp);
    var boxes = ids.map(function (id) {
      return '<label class="check app-pick"><input type="checkbox" data-app="' + esc(id) + '"' + (!all && selected.indexOf(id) >= 0 ? " checked" : "") + "> "
        + esc(featureAppLabel(id)) + ' <span class="mono muted">' + esc(shortID(id)) + "</span></label>";
    }).join("");
    if (!boxes) boxes = '<div class="muted" style="font-size:12px">尚未接入应用；接入后可为该功能指定应用范围。</div>';
    return '<div class="field"><label>应用范围</label>'
      + '<label class="check"><input type="checkbox" id="fa_all"' + (all ? " checked" : "") + "> 全部应用</label>"
      + '<div class="app-picker" id="fa_apps">' + boxes + "</div>"
      + '<div class="hint">取消「全部应用」后可勾选部分应用；保存后以手动设置为准，插件重启不会被清单覆盖。</div></div>';
  }
  function featureAccountAppPicker(f, editable) {
    var selected = (f.user_apps || []).slice();
    var all = selected.indexOf("*") >= 0;
    var implicitDefault = !editable && !all && !selected.length;
    var ids = [], seen = {};
    function addApp(id) {
      id = String(id || "");
      if (id && id !== "*" && !seen[id]) { seen[id] = 1; ids.push(id); }
    }
    (state.apps || []).forEach(function (a) { addApp(a.app_id); });
    (state.featureRows || []).forEach(function (row) { (row.user_apps || []).forEach(addApp); (row.apps || []).forEach(addApp); });
    (SCRIPT_CACHE || []).forEach(function (row) { (row.apps || []).forEach(addApp); });
    selected.forEach(addApp);
    if (implicitDefault) {
      (state.apps || []).forEach(function (a) { if (a && a.is_default) addApp(a.app_id); });
    }
    var boxes = ids.map(function (id) {
      var checked = all || (implicitDefault && appLookup(id) && appLookup(id).is_default);
      return '<label class="check app-pick"><input type="checkbox" data-user-app="' + esc(id) + '"' + (checked ? " checked" : "") + (editable ? "" : " disabled") + "> "
        + esc(featureAppLabel(id)) + ' <span class="mono muted">' + esc(shortID(id)) + "</span></label>";
    }).join("");
    if (!boxes && !editable) boxes = '<div class="muted" style="font-size:12px">仅默认应用</div>';
    if (!boxes) boxes = '<div class="muted" style="font-size:12px">尚未接入应用；默认仅允许默认应用使用账号身份。</div>';
    return '<div class="field" id="fu_field"><label>账号身份授权应用</label>'
      + (editable ? '<label class="check"><input type="checkbox" id="fu_all"' + (all ? " checked" : "") + "> 全部应用</label>" : "")
      + '<div class="app-picker" id="fu_apps">' + boxes + "</div>"
      + '<div class="hint">'
      + (editable ? "仅对调用身份为「账号」的功能生效；未勾选时仅默认应用可用，勾选全部应用表示允许所有应用借用账号身份。"
        : "当前角色只读，仅展示账号身份授权范围。")
      + "</div></div>";
  }
  function featureDetail(name) {
    var nm = String(name || "");
    var f = featureByName(nm);
    if (!f) { toast("功能不存在或列表未加载", "err"); return; }
    var isHttp = f.kind === "http";
    var editable = canManageCode();
    var title = (editable ? "功能配置 · " : "功能详情 · ") + nm;
    var httpAuth = isHttp ? featureHTTPAuthFields(f, "fd_") : "";
    var body = '<div class="feature-detail">'
      + (editable ? "" : '<div class="hint" style="margin:0 0 10px">当前角色可查看配置并运行功能；修改范围与参数需要主控控制台。</div>')
      + '<div class="kv"><span class="k">名称</span><span class="v"><b>' + esc(f.name) + '</b> ' + metaBadge(FEATURE_KIND[f.kind] || f.kind || "-", "badge-off") + "</span></div>"
      + '<div class="field"><label>' + (isHttp ? "HTTP 地址" : "目标") + '</label><input class="input" id="fd_target" value="' + esc(f.target || "") + '"' + (isHttp ? "" : " readonly") + ">"
      + (isHttp ? "" : '<div class="hint">插件目标由插件文件决定，请通过「编辑插件」修改。</div>') + "</div>"
      + '<div class="grid grid-2"><div class="field"><label>权限范围</label><select class="select" id="fd_scope">'
      + '<option value="public"' + (f.scope === "public" ? " selected" : "") + '>public · 公开</option>'
      + '<option value="master"' + (f.scope === "master" ? " selected" : "") + '>master · 主控</option></select></div>'
      + '<div class="field"><label>调用身份</label><select class="select" id="fd_identity">'
      + '<option value="app"' + (f.identity === "app" ? " selected" : "") + '>应用</option>'
      + '<option value="user"' + (f.identity === "user" ? " selected" : "") + '>账号</option></select></div></div>'
      + '<label class="check"><input type="checkbox" id="fd_confirm"' + (f.confirm ? " checked" : "") + "> 调用前需要用户确认</label>"
      + httpAuth
      + featureAppPicker(f)
      + '<div id="fd_user_picker"></div>'
      + '<div class="rl-row" style="margin-top:10px">'
      + (editable && f.kind === "script" ? '<button type="button" class="btn btn-ghost btn-sm" id="fd_edit_plugin">编辑插件</button><button type="button" class="btn btn-ghost btn-sm" id="fd_config">插件配置</button>' : "")
      + (editable ? '<button type="button" class="btn btn-ghost btn-sm" id="fd_reset_apps">' + (f.kind === "script" ? "恢复插件声明范围" : "恢复全部应用") + "</button>" : "")
      + '<div class="spacer"></div><button type="button" class="btn btn-ghost btn-sm" id="fd_run">运行</button></div>'
      + "</div>";
    showModal(title, body,
      '<button class="btn btn-ghost" data-rl-act="closeModal">' + (editable ? "取消" : "关闭") + '</button><button class="btn btn-primary" id="fd_save"' + (editable ? ">保存</button>" : ' disabled title="仅主控可修改功能配置">只读</button>'));
    var allEl = $("#fa_all"), boxes = $$("#fa_apps input[type=checkbox]");
    function syncApps() {
      boxes.forEach(function (b) {
        b.disabled = allEl.checked;
        if (allEl.checked) b.checked = false;
      });
    }
    allEl.addEventListener("change", syncApps);
    syncApps();
    function paintUserApps() {
      var wrap = $("#fd_user_picker");
      if (!wrap) return;
      var isUser = $("#fd_identity").value === "user";
      wrap.hidden = !isUser;
      wrap.innerHTML = isUser ? featureAccountAppPicker(f, roleAllowed("master")) : "";
      var fuAll = $("#fu_all"), fuBoxes = $$("#fu_apps input[type=checkbox]");
      if (fuAll) {
        function syncUserApps() {
          fuBoxes.forEach(function (b) {
            b.disabled = fuAll.checked;
            if (fuAll.checked) b.checked = false;
          });
        }
        fuAll.addEventListener("change", syncUserApps);
        syncUserApps();
      }
    }
    $("#fd_identity").addEventListener("change", paintUserApps);
    paintUserApps();
    function refresh() {
      closeModal();
      loadFeatures();
      if (state.view === "scripts") loadScripts();
    }
    $("#fd_save").addEventListener("click", function () {
      var apps;
      if (allEl.checked) {
        apps = ["*"];
      } else {
        apps = boxes.filter(function (b) { return b.checked; }).map(function (b) { return b.getAttribute("data-app"); });
        if (!apps.length) { toast("请选择至少一个应用，或勾选全部应用", "err"); return; }
      }
      var identity = $("#fd_identity").value;
      var userApps = null;
      if (identity === "user") {
        var fuAll = $("#fu_all"), fuBoxes = $$("#fu_apps input[type=checkbox]");
        if (fuAll && fuAll.checked) {
          userApps = ["*"];
        } else {
          userApps = fuBoxes.filter(function (b) { return b.checked; }).map(function (b) { return b.getAttribute("data-user-app"); });
        }
      }
      var form = {
        name: nm,
        scope: $("#fd_scope").value,
        identity: identity,
        confirm: $("#fd_confirm").checked ? "true" : "false",
        apps: JSON.stringify(apps)
      };
      if (userApps) form.user_apps = JSON.stringify(userApps);
      if (isHttp) form.target = $("#fd_target").value.trim();
      if (isHttp) appendHTTPFeatureForm(form, "fd_");
      api("/jiying/api/feature/update", { method: "POST", form: form }).then(function (r) {
        if (r.code === 200) { toast("功能设置已保存", "ok"); refresh(); }
        else toast(r.msg || r.message || "保存失败", "err");
      });
    });
    var resetBtn = $("#fd_reset_apps");
    if (resetBtn) resetBtn.addEventListener("click", function () {
      api("/jiying/api/feature/update", { method: "POST", form: { name: nm, reset_apps: "true" } }).then(function (r) {
        if (r.code === 200) { toast("应用范围已恢复", "ok"); refresh(); }
        else toast(r.msg || "恢复失败", "err");
      });
    });
    var runBtn = $("#fd_run");
    if (runBtn) runBtn.addEventListener("click", function () { closeModal(); runFeature(nm); });
    var editBtn = $("#fd_edit_plugin");
    if (editBtn) editBtn.addEventListener("click", function () { closeModal(); editPluginOf(encodeURIComponent(f.target || "")); });
    var cfgBtn = $("#fd_config");
    if (cfgBtn) cfgBtn.addEventListener("click", function () { closeModal(); openScriptConfig(encodeURIComponent(f.target || "")); });
    if (!editable) $$("#modalBody input, #modalBody select, #modalBody textarea").forEach(function (el) { el.disabled = true; });
  }
  function featureHTTPAuthFields(f, prefix) {
    prefix = prefix || "fd_";
    var authType = String(f.auth_type || "none");
    var opts = [["none", "无鉴权"], ["bearer", "Bearer Token"], ["header", "自定义请求头"], ["hmac_sha256", "HMAC-SHA256"]];
    var select = '<select class="select" id="AUTH_TYPE_ID">' + opts.map(function (o) {
      return '<option value="' + o[0] + '"' + (authType === o[0] ? " selected" : "") + ">" + o[1] + "</option>";
    }).join("") + "</select>";
    var html = '<div class="grid grid-2"><div class="field"><label>HTTP 鉴权</label>' + select + "</div>"
      + '<div class="field"><label>鉴权请求头</label><input class="input" id="AUTH_HEADER_ID" value="' + esc(f.auth_header || "Authorization") + '" placeholder="Authorization"></div></div>'
      + '<div class="field"><label>鉴权密钥</label><input class="input" type="password" id="AUTH_SECRET_ID" autocomplete="new-password" placeholder="'
      + (f.auth_secret_set ? "已设置，留空保持不变" : "未设置") + '"></div>'
      + '<div class="grid grid-2"><div class="field"><label>超时（秒）</label><input class="input" type="number" min="5" max="120" id="TIMEOUT_ID" value="' + esc(f.timeout_seconds || 60) + '"></div>'
      + '<div class="field"><label>失败重试次数</label><input class="input" type="number" min="0" max="3" id="MAX_RETRIES_ID" value="' + esc(f.max_retries || 0) + '"></div></div>'
      + '<div class="hint">Bearer 固定使用 Authorization；自定义头使用上方请求头名；HMAC-SHA256 发送 X-Relay-Timestamp 与 X-Relay-Signature，签名内容为 timestamp + "." + JSON 请求体。仅网络错误与 408/429/502/503/504 会重试。</div>'
    return html
      .replace(/AUTH_TYPE_ID/g, prefix + "auth_type")
      .replace(/AUTH_HEADER_ID/g, prefix + "auth_header")
      .replace(/AUTH_SECRET_ID/g, prefix + "auth_secret")
      .replace(/TIMEOUT_ID/g, prefix + "timeout_seconds")
      .replace(/MAX_RETRIES_ID/g, prefix + "max_retries");
  }
  function appendHTTPFeatureForm(form, prefix) {
    form.auth_type = $("#" + prefix + "auth_type").value;
    form.auth_header = $("#" + prefix + "auth_header").value.trim();
    form.timeout_seconds = $("#" + prefix + "timeout_seconds").value.trim();
    form.max_retries = $("#" + prefix + "max_retries").value.trim();
    var secret = $("#" + prefix + "auth_secret").value.trim();
    if (secret) form.auth_secret = secret;
  }
  // 插件页直接调整应用范围：按脚本目标找到对应功能后复用功能详情弹窗。
  function editScriptApps(target) {
    var nm = decodeURIComponent(target || "");
    if (!nm) { toast("该插件未关联功能记录", "err"); return; }
    api("/jiying/api/features").then(function (r) {
      var list = (r && r.data) || [];
      var hit = list.filter(function (f) { return String(f.target || "") === nm; })[0];
      if (!hit) { toast("该插件尚未登记为功能", "err"); return; }
      state.featureRows = list;
      featureDetail(hit.name);
    });
  }
  function delFeature(name, kind) {
    if (denyCodeWrite()) return;
    var extra = kind === "script" ? "对应插件文件也会一并删除。"
      : kind === "builtin" ? "内置功能会在服务重启后自动恢复。"
      : "";
    confirmDialog("删除功能", "确认删除功能 " + name + " ？" + extra, "删除", function () {
      api("/jiying/api/feature/delete", { method: "POST", form: { name: name } }).then(function (r) {
        if (r.code === 200) { toast("已删除", "ok"); loadFeatures(); }
        else toast(r.msg || "删除失败", "err");
      });
    });
  }
  function openFeatureModal() {
    if (denyCodeWrite()) return;
    showModal("安装 HTTP 功能", '<div class="field"><label>功能名</label><input class="input" id="fm_name" placeholder="例如：天气"></div>'
      + '<div class="field"><label>HTTP 地址</label><input class="input" id="fm_url" placeholder="https://example.com/api"></div>'
      + featureHTTPAuthFields({}, "fm_"),
      '<button class="btn btn-ghost" data-rl-act="closeModal">取消</button><button class="btn btn-primary" id="fm_save">安装</button>');
    $("#fm_save").addEventListener("click", function () {
      var name = $("#fm_name").value.trim(), url = $("#fm_url").value.trim();
      if (!name || !url) { toast("请填写功能名与地址", "err"); return; }
      var form = { name: name, url: url };
      appendHTTPFeatureForm(form, "fm_");
      api("/jiying/api/feature/install", { method: "POST", form: form }).then(function (r) {
        if (r.code === 200) { closeModal(); toast(r.data || "已安装", "ok"); loadFeatures(); }
        else toast(r.msg || "安装失败", "err");
      });
    });
  }
