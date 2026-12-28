/* 32-connections.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 连接池 ---------- */
  function renderPool() {
    var cont = $("#view-pool");
    cont.innerHTML = '<div class="page-head"><div><h2>连接池</h2><p>多应用通道与个人账号状态，按应用隔离运行</p></div><div class="spacer"></div><button class="btn btn-primary" id="newApp">接入应用</button></div>'
      + '<div class="grid grid-2">'
      + '<div class="panel"><div class="panel-head"><h3>应用通道</h3></div><div class="panel-body" id="poolApps">' + loadingState() + '</div></div>'
       + '<div class="panel"><div class="panel-head"><h3>个人账号</h3></div><div class="panel-body" id="poolAccountProfile"></div><div class="panel-head pool-account-list-head"><h3>已授权账号</h3></div><div class="panel-body" id="poolAccountList"></div></div>'
      + "</div>"
      + (roleAllowed("ops") ? '<div class="panel mt-16"><div class="panel-head"><h3>应用矩阵</h3><div class="spacer"></div><button class="btn btn-ghost btn-sm" id="poolMatrixRefresh">刷新</button></div><div class="panel-body" id="poolMatrix">' + loadingState() + '</div></div>' : "")
      + '<div class="panel mt-16"><div class="panel-head"><h3>接入指引</h3></div><div class="panel-body"><div class="rl-cols">'
      + '<div><b>1. 准备应用</b><p class="muted" style="margin:6px 0 0;font-size:13px">在 MagicChat 创建应用，取得应用 ID 与应用密钥。</p></div>'
      + '<div><b>2. 接入通道</b><p class="muted" style="margin:6px 0 0;font-size:13px">填写 WebSocket 地址、应用 ID 与密钥，保存后即建立通道。</p></div>'
      + '<div><b>3. 按应用隔离</b><p class="muted" style="margin:6px 0 0;font-size:13px">多个应用各自运行与记账，默认应用用于未指定来源的任务。</p></div>'
      + "</div></div></div>";
    var n = $("#newApp");
    if (n) n.addEventListener("click", openAppModal);
    var mr = $("#poolMatrixRefresh");
    if (mr) mr.addEventListener("click", function () { loadPoolMatrix(); });
    loadPool();
  }
  function loadPool() {
    api("/jiying/api/connections").then(function (r) {
      if (r.code !== 200) { toast(r.msg || "加载失败", "err"); return; }
      var apps = r.data.apps || [];
      state.apps = apps;
      renderPoolApps(apps);
      ensureAppProfiles(apps);
      renderPoolAccount(r.data.account || {});
      renderPoolAccounts(r.data.accounts || []);
      if ($("#poolMatrix")) loadPoolMatrix();
    }).catch(function () { errorState($("#poolApps"), "link", "连接池状态加载失败", "网络异常，请检查服务状态。", loadPool); });
  }
  // 应用资料由服务端异步缓存；刚连接时按需补拉一次，成功后重绘。
  function ensureAppProfiles(apps) {
    var pending = false;
    (apps || []).forEach(function (a) {
      var id = String(a.app_id || "");
      if (!a.online || !id || a.name || state.appProfiles[id]) return;
      pending = true;
      state.appProfiles[id] = { pending: true };
      api("/jiying/api/apps/profile?app_id=" + encodeURIComponent(id), { silent: true }).then(function (r) {
        if (r.code === 200 && r.data) state.appProfiles[id] = r.data;
        else delete state.appProfiles[id];
      }).catch(function () { delete state.appProfiles[id]; }).finally(function () {
        if (state.view === "pool" && !$("#poolApps .rl-loading")) loadPool();
      });
    });
    return pending;
  }
  function renderPoolApps(apps) {
    var box = $("#poolApps");
    if (!box) return;
    if (!apps.length) { box.innerHTML = emptyState("link", "尚未接入应用", "接入后可在此查看通道在线状态，并按应用隔离运行。", '<button class="btn btn-primary btn-sm" id="poolEmptyAdd">接入应用</button>'); bindPoolEmptyAdd(); return; }
    box.innerHTML = apps.map(function (a) {
      var id = String(a.app_id || "");
      var extra = state.appProfiles[id] && !state.appProfiles[id].pending ? state.appProfiles[id] : {};
      var name = a.name || extra.name || "";
      var avatar = a.avatar_url || extra.avatar_url || "";
      var desc = a.description || extra.description || a.ws_url || "";
      var short = shortID(id);
      var offline = !a.online && (a.last_error || a.retry_at);
      return '<div class="list-item"><span class="dot ' + (a.online ? "on" : "off") + '"></span>' + avatarHTML(avatar, name || short, "pool-avatar")
        + '<div class="grow"><div class="name" title="' + esc(id) + '">' + esc(name || short || "(未命名)") + (a.is_default ? ' <span class="badge badge-ok">默认</span>' : "") + (a.conversation_count ? ' <span class="badge">' + Number(a.conversation_count) + " 会话</span>" : "") + "</div>"
        + '<div class="desc mono" title="' + esc(a.ws_url || "") + '">' + esc(desc || "-") + "</div>"
        + (offline ? '<div class="desc" style="color:var(--danger,#d9534f)">' + esc(a.last_error || "通道离线") + (a.retry_at ? " · 下次重连 " + esc(fmtTime(a.retry_at)) : "") + "</div>" : "")
        + '</div><div class="actions"><button class="btn btn-ghost btn-sm" ' + rlActAttr("showAppMatrix", [id]) + '>矩阵</button><button class="btn btn-ghost btn-sm" ' + rlActAttr("editApp", [id]) + '>编辑</button>' + (a.is_default ? "" : '<button class="btn btn-ghost btn-sm" ' + rlActAttr("defaultApp", [id]) + '>设为默认</button>') + '<button class="btn btn-outline-danger btn-sm" ' + rlActAttr("delApp", [id]) + '>移除</button></div></div>';
    }).join("");
  }
  function bindPoolEmptyAdd() {
    var b = $("#poolEmptyAdd");
    if (b) b.addEventListener("click", openAppModal);
  }
  function renderPoolAccount(a) {
    var box = $("#poolAccountProfile");
    if (!box) return;
    var name = a.nickname || a.email || "U";
    var avatar = avatarHTML(a.avatar_url, name, "pool-avatar");
    var st = String(a.status || "未登录");
    var badge = st.indexOf("已登录") >= 0 ? '<span class="badge badge-ok">已登录</span>' : '<span class="badge badge-off">未登录</span>';
    box.innerHTML = '<div class="rl-row">' + avatar
      + '<div class="grow"><div class="kv"><span class="k">账号</span><span class="v">' + esc(a.email || "未配置") + "</span></div>"
      + '<div class="kv"><span class="k">昵称</span><span class="v">' + (a.nickname ? esc(a.nickname) : '<span class="muted">未设置</span>') + "</span></div>"
      + '<div class="kv"><span class="k">状态</span><span class="v">' + badge + "</span></div></div></div>";
  }
  function renderPoolAccounts(accounts) {
    var box = $("#poolAccountList");
    if (!box) return;
    if (!accounts || !accounts.length) { box.innerHTML = emptyState("users", "暂无已授权账号", "授权账号后可按账号身份调用功能，并与应用通道隔离运行。", '<button class="btn btn-primary btn-sm" id="poolAcctEmptyAdd">去授权账号</button>'); var b = $("#poolAcctEmptyAdd"); if (b) b.addEventListener("click", function () { switchView("connect"); }); return; }
    box.innerHTML = accounts.map(function (a) {
      var status = a.logged_in ? '<span class="badge badge-ok">已登录</span>' : (a.active ? '<span class="badge badge-warn">待登录</span>' : '<span class="badge badge-off">未选中</span>');
      var action = a.active ? "" : '<button class="btn btn-ghost btn-sm" ' + rlActAttr("selectAccount", [a.email]) + '>切换</button>';
      if (roleAllowed("ops")) action += '<button class="btn btn-outline-danger btn-sm" ' + rlActAttr("removeAccount", [a.email]) + '>移除</button>';
      return '<div class="list-item"><div class="grow"><div class="name">' + esc(a.email) + (a.active ? ' <span class="badge badge-ok">当前</span>' : "") + '</div><div class="desc">' + esc(a.base_url || "") + " · " + status + '</div></div><div class="actions">' + action + '</div></div>';
    }).join("");
  }
  function selectAccount(email) {
    api("/jiying/api/connections/account/select", { method: "POST", form: { email: email } }).then(function (r) {
      if (r.code === 200) { toast("账号已切换", "ok"); loadPool(); }
      else {
        toast(r.msg || "账号切换失败", "err");
        loadPool();
      }
    });
  }
  function openAppModal() {
    showModal("接入应用", '<div class="field"><label>WebSocket 接入地址</label><input class="input" id="pa_ws" placeholder="wss://<host>/api/app/ws"></div>'
      + '<div class="field"><label>应用 ID</label><input class="input" id="pa_id" placeholder="应用标识"></div>'
      + '<div class="field"><label>应用密钥</label><input class="input" id="pa_secret" type="password" placeholder="连接密钥"></div>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">取消</button><button class="btn btn-primary" id="pa_save">保存</button>');
    $("#pa_save").addEventListener("click", function () {
      var ws = $("#pa_ws").value.trim(), id = $("#pa_id").value.trim(), secret = $("#pa_secret").value;
      if (!ws || !id || !secret) { toast("请填写完整信息", "err"); return; }
      api("/jiying/api/connections/app", { method: "POST", form: { ws_url: ws, app_id: id, app_secret: secret } }).then(function (r) {
        if (r.code === 200) { closeModal(); toast("已接入", "ok"); loadPool(); }
        else toast(r.msg || "接入失败", "err");
      });
    });
  }
  function editApp(appID) {
    var id = String(appID || "");
    var apps = state.apps || [];
    var a = apps.filter(function (x) { return String(x.app_id || "") === id; })[0];
    if (!a) { toast("应用不在当前连接池中", "err"); return; }
    showModal("编辑应用 · " + (a.name || shortID(id)),
      '<div class="field"><label>应用 ID</label><input class="input mono" value="' + esc(id) + '" readonly><div class="hint">应用 ID 由 MagicChat 分配，不可修改。</div></div>'
      + '<div class="field"><label>WebSocket 接入地址</label><input class="input" id="pa_ws" value="' + esc(a.ws_url || "") + '" placeholder="wss://<host>/api/app/ws"></div>'
      + '<div class="field"><label>应用密钥</label><input class="input" id="pa_secret" type="password" value="****"><div class="hint">保持 **** 表示沿用已保存密钥；更换接入地址时必须重新填写密钥。</div></div>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">取消</button><button class="btn btn-primary" id="pa_save">保存</button>');
    $("#pa_save").addEventListener("click", function () {
      var ws = $("#pa_ws").value.trim(), secret = $("#pa_secret").value.trim();
      if (!ws || !secret) { toast("请填写完整信息", "err"); return; }
      api("/jiying/api/connections/app", { method: "POST", form: { ws_url: ws, app_id: id, app_secret: secret } }).then(function (r) {
        if (r.code === 200) { closeModal(); toast("应用已更新", "ok"); loadPool(); }
        else toast(r.msg || "更新失败", "err");
      });
    });
  }
  function delApp(appID) {
    confirmDialog("移除应用", "确认移除应用 " + appID + " ？", "移除", function () {
      api("/jiying/api/connections/app/delete", { method: "POST", form: { app_id: appID } }).then(function (r) {
        if (r.code === 200) { toast("已移除", "ok"); loadPool(); }
        else toast(r.msg || "移除失败", "err");
      });
    });
  }
  function defaultApp(appID) {
    api("/jiying/api/connections/app/default", { method: "POST", form: { app_id: appID } }).then(function (r) {
      if (r.code === 200) { toast("默认应用已切换", "ok"); loadPool(); }
      else toast(r.msg || "切换失败", "err");
    });
  }

  function loadPoolMatrix(done) {
    var box = $("#poolMatrix");
    if (!box) return;
    var cb = typeof done === "function" ? done : null;
    api("/jiying/api/connections/app/matrix", { silent: true }).then(function (r) {
      if (r.code !== 200) { box.innerHTML = '<div class="muted">应用矩阵加载失败：' + esc(r.msg || r.message || "权限不足") + "</div>"; return; }
      state.appMatrix = r.data.apps || [];
      renderPoolMatrix(state.appMatrix);
      if (cb) cb();
    }).catch(function () { box.innerHTML = '<div class="muted">应用矩阵加载失败，请检查网络。</div>'; });
  }
  function renderPoolMatrix(rows) {
    var box = $("#poolMatrix");
    if (!box) return;
    if (!rows || !rows.length) { box.innerHTML = emptyState("grid", "暂无应用矩阵", "接入应用后可查看功能、角色、会话与定时的隔离情况。"); return; }
    box.innerHTML = '<div class="table-wrap"><table class="table align-middle"><thead><tr><th>应用</th><th class="nowrap">状态</th><th class="nowrap">模型</th><th class="nowrap">功能</th><th class="nowrap">会话</th><th class="nowrap">定时</th><th class="nowrap">角色</th><th class="nowrap text-right">操作</th></tr></thead><tbody>'
      + rows.map(function (a) {
        var roles = a.roles ? Object.keys(a.roles).length : 0;
        var ops = '<button class="btn btn-ghost btn-sm" ' + rlActAttr("editApp", [a.app_id]) + '>编辑</button>';
        if (canManageCode()) ops = '<button class="btn btn-ghost btn-sm" ' + rlActAttr("showAppRolesModal", [a.app_id]) + '>角色</button>' + ops;
        ops += '<button class="btn btn-ghost btn-sm" ' + rlActAttr("go", ["agent"]) + '>Agent</button>';
        return '<tr><td><button class="btn btn-ghost btn-sm" ' + rlActAttr("showAppMatrix", [a.app_id]) + '>' + esc(a.name || shortID(a.app_id)) + '</button>' + (a.is_default ? ' <span class="badge badge-ok">默认</span>' : "") + '</td>'
          + '<td>' + (a.online ? '<span class="badge badge-ok">在线</span>' : '<span class="badge badge-err">离线</span>') + '</td>'
          + '<td class="mono clip" title="' + esc(a.model || "") + '">' + esc(a.model || "-") + '</td>'
          + '<td>' + Number((a.features || []).length) + '</td><td>' + Number(a.conversation_count || 0) + '</td><td>' + Number(a.schedules || 0) + '</td><td>' + (a.roles ? Number(roles) + " 条覆盖" : "继承全局") + '</td>'
          + '<td class="text-right nowrap">' + ops + '</td></tr>';
      }).join("") + "</tbody></table></div>";
  }
  function showAppMatrix(appID) {
    var rows = state.appMatrix || [];
    var a = rows.filter(function (x) { return String(x.app_id || "") === String(appID); })[0];
    if (!a) { toast("应用矩阵尚未加载", "err"); return; }
    var features = (a.features || []).map(function (n) { return '<span class="badge">' + esc(n) + "</span>"; }).join(" ") || '<span class="muted">无可见功能</span>';
    var roles = "";
    if (a.roles) {
      roles = Object.keys(a.roles).sort().map(function (u) { return '<div class="kv"><span class="k">' + esc(u) + '</span><span class="v"><span class="badge">' + esc(a.roles[u]) + "</span></span></div>"; }).join("") || '<span class="muted">无应用级角色覆盖</span>';
    } else {
      roles = '<span class="muted">仅主控可见</span>';
    }
    showModal("应用矩阵 · " + (a.name || shortID(a.app_id)),
      '<div class="kv"><span class="k">应用 ID</span><span class="v mono">' + esc(a.app_id) + "</span></div>"
      + '<div class="kv"><span class="k">通道</span><span class="v">' + (a.online ? "在线" : "离线" + (a.last_error ? " · " + esc(a.last_error) : "")) + "</span></div>"
      + '<div class="kv"><span class="k">模型</span><span class="v mono">' + esc(a.model || "-") + "</span></div>"
      + '<div class="kv"><span class="k">会话 / 定时</span><span class="v">' + Number(a.conversation_count || 0) + " / " + Number(a.schedules || 0) + "</span></div>"
      + '<div class="field" style="margin-top:12px"><label>可见功能</label><div>' + features + "</div></div>"
      + '<div class="field"><label>应用级角色</label><div>' + roles + "</div></div>",
      '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button>'
      + '<button class="btn btn-ghost" ' + rlCallsAttr([["closeModal", []], ["editApp", [a.app_id]]]) + '>编辑接入</button>'
      + (canManageCode() ? '<button class="btn btn-ghost" ' + rlCallsAttr([["closeModal", []], ["showAppRolesModal", [a.app_id]]]) + '>管理角色</button>' : "")
      + '<button class="btn btn-primary" ' + rlCallsAttr([["closeModal", []], ["go", ["agent"]]]) + '>Agent 覆盖</button>');
  }
  function showAppRolesModal(appID) {
    if (!canManageCode()) { denyCodeWrite(); return; }
    var id = String(appID || "");
    var rows = state.appMatrix || [];
    var a = rows.filter(function (x) { return String(x.app_id || "") === id; })[0] || { app_id: id, roles: {} };
    var roles = a.roles || {};
    var keys = Object.keys(roles).sort();
    var list = keys.length ? keys.map(function (u) {
      return '<div class="list-item"><div class="grow"><div class="name mono">' + esc(u) + '</div><div class="desc">应用级角色 · ' + esc(roles[u]) + '</div></div>'
        + '<button class="btn btn-outline-danger btn-sm" data-ar-del="' + esc(u) + '">删除</button></div>';
    }).join("") : '<p class="muted">该应用暂无单独的角色覆盖，下面配置后会优先于全局角色。</p>';
    showModal("应用级角色 · " + (a.name || shortID(id)),
      '<div class="panel"><div class="panel-body"><div class="list">' + list + "</div></div></div>"
      + '<div class="grid grid-2" style="margin-top:12px"><div class="field"><label>用户 ID</label><input class="input mono" id="ar_user" list="ar_known_users" placeholder="例如 u_123"><datalist id="ar_known_users"></datalist></div>'
      + '<div class="field"><label>应用内角色</label><select class="select" id="ar_role"><option value="readonly">只读 readonly</option><option value="ops">运营 ops</option><option value="master">主控 master</option></select></div></div>'
      + '<p class="hint">应用级角色只影响该应用下的功能与会话；删除覆盖后回落到全局角色。用户 ID 需与登录态一致。</p>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button><button class="btn btn-ghost" id="ar_me">填入当前账号</button><button class="btn btn-primary" id="ar_save">保存角色</button>');
    api("/jiying/api/roles", { silent: true }).then(function (r) {
      if (r.code !== 200 || !r.data) return;
      var users = [r.data.me_id].concat(Object.keys(r.data.roles || {}), r.data.masters || []).filter(Boolean);
      var uniq = [];
      users.forEach(function (u) { if (uniq.indexOf(u) < 0) uniq.push(u); });
      var dl = $("#ar_known_users");
      if (dl) dl.innerHTML = uniq.map(function (u) { return '<option value="' + esc(u) + '"></option>'; }).join("");
      var me = $("#ar_me");
      if (me && r.data.me_id) me.addEventListener("click", function () { $("#ar_user").value = r.data.me_id; });
    }).catch(function () {});
    function refresh() { loadPoolMatrix(function () { showAppRolesModal(id); }); }
    $$("[data-ar-del]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var user = btn.getAttribute("data-ar-del");
        api("/jiying/api/app-roles/delete", { method: "POST", form: { app_id: id, user: user } }).then(function (r) {
          if (r.code === 200) { toast("应用级角色已删除", "ok"); refresh(); }
          else toast(r.msg || "删除失败", "err");
        });
      });
    });
    $("#ar_save").addEventListener("click", function () {
      var user = $("#ar_user").value.trim(), role = $("#ar_role").value;
      if (!user) { toast("请输入用户 ID", "err"); return; }
      api("/jiying/api/app-roles", { method: "POST", form: { app_id: id, user: user, role: role } }).then(function (r) {
        if (r.code === 200) { toast("应用级角色已保存", "ok"); refresh(); }
        else toast(r.msg || "保存失败", "err");
      });
    });
  }
