/* 36-observe.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 运行观测 ---------- */
  function renderObserve() {
    var cont = $("#view-observe");
    cont.innerHTML = '<div class="page-head"><div><h2>运行观测</h2><p>匿名探针与指标，不暴露任何凭据</p></div><div class="spacer"></div><button class="btn btn-ghost btn-sm" onclick="Relay.loadObserve()">刷新</button></div>'
      + '<div class="stat-strip cols-3" id="observeTiles">'
      + tile("健康探针", "…", "GET /healthz") + tile("运转时长", "…", "进程已运行")
      + tile("已收消息", "…", "累计接收") + tile("任务队列", "…", "执行中")
      + tile("通道状态", "…", "应用 · 账号") + tile("限流拒绝", "…", "被拒绝任务")
      + "</div>"
      + '<div class="panel mt-16"><div class="panel-head"><h3>RPC 调用</h3><span class="hint">按方法聚合 · 来自 /metrics</span></div><div class="panel-body" id="observeRpc">' + loadingState() + '</div></div>'
      + '<div class="panel mt-16"><div class="panel-head"><h3>原始指标</h3><span class="hint">Prometheus 文本格式</span></div><div class="panel-body"><pre class="mono rl-codeblock" id="observeRaw">加载中…</pre></div></div>';
    Relay.loadObserve();
  }

  function renderRoles() {
    var cont = $("#view-roles");
    clearAdminResetPanel(true);
    cont.innerHTML = '<div class="page-head"><div><h2>' + esc(t("security.heading")) + '</h2><p>' + esc(t("security.intro")) + '</p></div></div>'
      + '<div class="panel" id="securityPanel"><div class="panel-head"><h3>' + esc(t("security.title")) + '</h3><span class="hint" id="securityState"></span></div><div class="panel-body" id="securityBody">' + loadingState() + '</div></div>'
      + (state.role === "master" ? adminResetPanelHTML() : "")
      + (state.role === "master" ? '<div class="panel mt-16" id="roleGrantPanel"><div class="panel-head"><h3>授权成员</h3><span class="hint" id="myAccount"></span></div><div class="panel-body"><div class="input-row"><input class="input" id="roleUser" placeholder="输入用户 ID"><select class="select" id="roleValue" style="max-width:150px"><option value="ops">运营</option><option value="readonly">只读</option><option value="master">主人</option></select><button class="btn btn-primary" id="grantRole">授予权限</button></div></div></div>'
        + '<div class="panel mt-16" id="roleListPanel"><div class="panel-head"><h3>成员角色</h3></div><div class="panel-body" id="roleList">' + loadingState() + '</div></div>'
        + '<div class="panel mt-16" id="masterListPanel"><div class="panel-head"><h3>主人列表</h3></div><div class="panel-body" id="masterList">' + loadingState() + '</div></div>' : "");
    var grant = $("#grantRole");
    if (grant) grant.addEventListener("click", grantRole);
    if (state.role === "master") bindAdminResetPanel();
    loadSecurity();
    loadRoles();
  }
  function securityText(key, fallback) { return t("security." + key, fallback); }
  function adminResetPanelHTML() {
    if (state.role !== "master") return "";
    return '<div class="panel mt-16 rl-admin-reset" id="twoFAAdminPanel"><div class="panel-head"><h3>' + esc(securityText("adminResetTitle", "管理员重置两步验证")) + '</h3><span class="hint">' + esc(securityText("adminResetBadge", "仅主控")) + '</span></div><div class="panel-body">'
      + '<p class="sub muted">' + esc(securityText("adminResetHint", "清除目标账号已启用或待确认的两步验证记录，并使其全部登录会话失效；不能重置当前登录账号；需要当前管理员密码并勾选确认。")) + '</p>'
      + '<div class="field"><label for="twoFAAdminUser">' + esc(securityText("adminResetUser", "目标账号")) + '</label><input class="input" id="twoFAAdminUser" autocomplete="off" placeholder="' + esc(securityText("adminResetUserPh", "输入要重置两步验证的用户名")) + '"></div>'
      + '<div class="field"><label for="twoFAAdminPassword">' + esc(securityText("adminResetPassword", "当前管理员密码")) + '</label><input class="input" id="twoFAAdminPassword" type="password" autocomplete="current-password"></div>'
      + '<div class="field"><label class="rl-admin-reset-check" for="twoFAAdminConfirm"><input type="checkbox" id="twoFAAdminConfirm"><span>' + esc(securityText("adminResetConfirm", "我确认清除该账号的两步验证并使其全部会话失效")) + '</span></label></div>'
      + '<div class="input-row rl-admin-reset-actions"><button type="button" class="btn btn-outline-danger" id="twoFAAdminReset">' + esc(securityText("adminResetBtn", "重置两步验证")) + '</button></div>'
      + '</div></div>';
  }
  function clearAdminResetPanel(clearUser) {
    var user = $("#twoFAAdminUser");
    var pass = $("#twoFAAdminPassword");
    var confirm = $("#twoFAAdminConfirm");
    if (clearUser && user) user.value = "";
    if (pass) pass.value = "";
    if (confirm) confirm.checked = false;
  }
  function bindAdminResetPanel() {
    var btn = $("#twoFAAdminReset");
    if (!btn) return;
    btn.addEventListener("click", function () {
      var userInput = $("#twoFAAdminUser");
      var passInput = $("#twoFAAdminPassword");
      var confirmInput = $("#twoFAAdminConfirm");
      if (!userInput || !passInput || !confirmInput) return;
      var username = userInput.value.trim();
      var password = passInput.value;
      if (!username) { toast(securityText("adminResetNeedUser", "请输入要重置两步验证的目标账号"), "err"); userInput.focus(); return; }
      if (!password) { toast(securityText("adminResetNeedPassword", "请输入当前管理员密码"), "err"); passInput.focus(); return; }
      if (!confirmInput.checked) { toast(securityText("adminResetNeedConfirm", "请勾选确认项后再重置"), "err"); confirmInput.focus(); return; }
      var message = securityText("adminResetConfirmBody", "确认清除账号 {user} 的两步验证并使其全部登录会话失效？").replace("{user}", username);
      if (typeof confirmDialog === "function") {
        confirmDialog(securityText("adminResetConfirmTitle", "确认管理员重置两步验证"), message, securityText("adminResetBtn", "重置两步验证"), function () {
          submitAdminReset(username, password, confirmInput.checked);
        });
      } else {
        submitAdminReset(username, password, confirmInput.checked);
      }
    });
  }
  function submitAdminReset(username, password, checked) {
    var btn = $("#twoFAAdminReset");
    if (!btn || btn.disabled) return;
    btn.disabled = true;
    api("/jiying/api/security/2fa/reset", {
      method: "POST",
      form: { username: username, password: password, confirm: checked ? username : "" }
    }).then(function (r) {
      if (!btn.isConnected) return;
      btn.disabled = false;
      if (r.code !== 200) {
        var pass = $("#twoFAAdminPassword");
        if (pass) pass.value = "";
        toast(r.msg || r.message || securityText("adminResetFail", "重置两步验证失败"), "err");
        return;
      }
      clearAdminResetPanel(true);
      toast(securityText("adminResetDone", "已重置账号 {user} 的两步验证并使其会话失效").replace("{user}", username), "ok");
      loadSecurityStatusOnly();
    }).catch(function () {
      if (!btn.isConnected) return;
      btn.disabled = false;
      var pass = $("#twoFAAdminPassword");
      if (pass) pass.value = "";
      toast(securityText("adminResetFail", "重置两步验证失败"), "err");
    });
  }
  function securityError(message) {
    var box = $("#securityBody");
    if (!box) return;
    clearSensitiveSecurityDOM();
    box.innerHTML = emptyState("shield", securityText("loadFail", "账号安全状态加载失败"), message || "请稍后重试。", '<button class="btn btn-ghost btn-sm" id="securityRetry">重试</button>');
    var retry = $("#securityRetry");
    if (retry) retry.addEventListener("click", loadSecurity);
  }
  function securityStatusHTML(data) {
    var enabled = !!(data && data.enabled);
    var pending = !!(data && data.pending);
    var label = enabled ? securityText("enabled", "已启用") : (pending ? securityText("pending", "待确认绑定") : securityText("disabled", "未启用"));
    var cls = enabled ? "badge-ok" : (pending ? "badge-warn" : "badge-off");
    return '<div class="security-status">'
      + '<div class="kv"><span class="k">' + esc(securityText("2fa", "两步验证（TOTP）")) + '</span><span class="v"><span class="badge ' + cls + '">' + esc(label) + '</span></span></div>'
      + '<div class="kv"><span class="k">' + esc(securityText("remaining", "剩余恢复码")) + '</span><span class="v">' + Number((data && data.recovery_codes_remaining) || 0) + '</span></div>'
      + (data && data.enabled_at ? '<div class="kv"><span class="k">' + esc(securityText("enabledAt", "启用时间")) + '</span><span class="v">' + esc(data.enabled_at) + '</span></div>' : "")
      + (data && data.last_used_at ? '<div class="kv"><span class="k">' + esc(securityText("lastUsed", "最后使用")) + '</span><span class="v">' + esc(data.last_used_at) + '</span></div>' : "")
      + '</div>';
  }
  function loadSecurity() {
    var box = $("#securityBody");
    if (!box) return;
    clearSensitiveSecurityDOM();
    box.innerHTML = loadingState();
    var stateEl = $("#securityState");
    if (stateEl) stateEl.textContent = "";
    api("/jiying/api/security/2fa").then(function (r) {
      if (!$("#securityBody")) return;
      if (r.code !== 200) { securityError(r.msg || r.message || "请稍后重试。"); return; }
      var d = r.data || {};
      var enabled = !!d.enabled;
      var pending = !!d.pending;
      if (stateEl) stateEl.textContent = enabled ? securityText("enabled", "已启用") : (pending ? securityText("pending", "待确认") : securityText("disabled", "未启用"));
      box.innerHTML = securityStatusHTML(d)
        + '<div class="mt-16" id="securityActions">'
        + (enabled
          ? '<button type="button" class="btn btn-ghost" id="securityRegenerate">' + esc(securityText("regenerate", "重新生成恢复码")) + '</button> <button type="button" class="btn btn-outline-danger" id="securityDisable">' + esc(securityText("disable", "停用两步验证")) + '</button>'
          : '<button type="button" class="btn btn-primary" id="securityEnable">' + esc(pending ? securityText("regenerateSetup", "重新生成绑定密钥") : securityText("enable", "启用两步验证")) + '</button>')
        + '<button type="button" class="btn btn-ghost" id="securityRefresh">' + esc(securityText("refresh", "刷新")) + '</button></div>'
        + '<div id="securityWork" class="mt-16"></div>';
      var refresh = $("#securityRefresh");
      if (refresh) refresh.addEventListener("click", loadSecurity);
      var enable = $("#securityEnable");
      if (enable) enable.addEventListener("click", securityShowEnable);
      var regen = $("#securityRegenerate");
      if (regen) regen.addEventListener("click", securityShowRegenerate);
      var disable = $("#securityDisable");
      if (disable) disable.addEventListener("click", securityShowDisable);
    });
  }
  function clearSecurityWork() {
    var work = $("#securityWork");
    if (!work) return;
    clearSensitiveSecurityDOM();
    work.innerHTML = "";
  }
  function clearSecurityView() {
    clearSecurityWork();
    clearAdminResetPanel(true);
  }
  function securityFormHTML(title, hint, needsPassword, needsCode) {
    return '<div class="panel mt-16 rl-security-form"><div class="panel-head"><h3>' + esc(title) + '</h3></div><div class="panel-body">'
      + (hint ? '<p class="sub muted">' + esc(hint) + '</p>' : "")
      + (needsPassword ? '<div class="field"><label for="securityPassword">' + esc(securityText("password", "当前密码")) + '</label><input class="input" id="securityPassword" type="password" autocomplete="current-password"></div>' : "")
      + (needsCode ? '<div class="field"><label for="securityCode">' + esc(securityText("code", "验证码或恢复码")) + '</label><input class="input" id="securityCode" autocomplete="one-time-code"></div>' : "")
      + '<div class="input-row security-actions"><button type="button" class="btn btn-primary" id="securitySubmit">' + esc(securityText("confirm", "确认")) + '</button><button type="button" class="btn btn-ghost" id="securityCancel">' + esc(securityText("cancel", "取消")) + '</button></div>'
      + '</div></div>';
  }
  function securityShowEnable() {
    var work = $("#securityWork");
    if (!work) return;
    clearSensitiveSecurityDOM();
    work.innerHTML = securityFormHTML(securityText("enable", "启用两步验证"), securityText("setupHint", "请输入当前密码以生成绑定密钥。"), true, false);
    $("#securityCancel").addEventListener("click", clearSecurityWork);
    $("#securitySubmit").addEventListener("click", function () {
      var password = $("#securityPassword").value;
      if (!password) { toast(securityText("passwordEmpty", "请输入当前密码"), "err"); return; }
      var btn = $("#securitySubmit");
      btn.disabled = true;
      api("/jiying/api/security/2fa/setup", { method: "POST", form: { password: password } }).then(function (r) {
        btn.disabled = false;
        if (r.code !== 200) { toast(r.msg || securityText("setupFail", "生成绑定密钥失败"), "err"); return; }
        clearSensitiveSecurityDOM();
        renderSecuritySetup(r.data || {});
      });
    });
  }
  function renderSecuritySetup(data) {
    var work = $("#securityWork");
    if (!work) return;
    clearSensitiveSecurityDOM();
    var secret = String(data.secret || "");
    var uri = String(data.otpauth_uri || "");
    work.innerHTML = '<div class="panel mt-16 rl-security-secret"><div class="panel-head"><h3>' + esc(securityText("setupTitle", "绑定身份验证器")) + '</h3></div><div class="panel-body">'
      + '<p class="sub">' + esc(securityText("setupExpiry", "绑定密钥将在 15 分钟内有效。重新生成后旧密钥立即失效。")) + '</p>'
      + '<div class="field"><label>' + esc(securityText("secret", "绑定密钥（Base32）")) + '</label><div class="input-row"><input class="input mono" id="securitySecret" readonly value="' + esc(secret) + '"><button type="button" class="btn btn-ghost btn-sm" id="copySecret">' + esc(securityText("copy", "复制")) + '</button></div></div>'
      + '<div class="field"><label>' + esc(securityText("uri", "otpauth URI")) + '</label><div class="input-row"><input class="input mono" id="securityURI" readonly value="' + esc(uri) + '"><button type="button" class="btn btn-ghost btn-sm" id="copyURI">' + esc(securityText("copy", "复制")) + '</button></div></div>'
      + '<p class="sub muted">' + esc(securityText("enableHint", "将密钥添加到身份验证器，再输入 6 位动态码确认启用。")) + '</p>'
      + '<div class="field"><label for="securityEnableCode">' + esc(securityText("codeLabel", "验证码")) + '</label><input class="input" id="securityEnableCode" autocomplete="one-time-code" placeholder="' + esc(securityText("codePlaceholder", "6 位动态码")) + '"></div>'
      + '<div class="input-row security-actions"><button type="button" class="btn btn-primary" id="confirmEnable">' + esc(securityText("confirmEnable", "确认启用")) + '</button><button type="button" class="btn btn-ghost" id="regenerateSetup">' + esc(securityText("regenerateSetup", "重新生成密钥")) + '</button></div>'
      + '</div></div>';
    $("#copySecret").addEventListener("click", function () { copyPlain(secret, securityText("secretCopied", "已复制绑定密钥")); });
    $("#copyURI").addEventListener("click", function () { copyPlain(uri, securityText("uriCopied", "已复制 otpauth URI")); });
    $("#regenerateSetup").addEventListener("click", function () { clearSecurityWork(); securityShowEnable(); });
    $("#confirmEnable").addEventListener("click", function () {
      var code = $("#securityEnableCode").value.trim();
      if (!code) { toast(securityText("codeEmpty", "请输入验证码"), "err"); return; }
      var btn = $("#confirmEnable");
      btn.disabled = true;
      api("/jiying/api/security/2fa/enable", { method: "POST", form: { code: code } }).then(function (r) {
        btn.disabled = false;
        if (r.code !== 200) { toast(r.msg || securityText("codeInvalid", "验证码错误或已过期"), "err"); return; }
        clearSensitiveSecurityDOM();
        renderSecurityRecovery(r.data && r.data.recovery_codes);
        toast(securityText("enabledToast", "两步验证已启用"), "ok");
        loadSecurityStatusOnly();
      });
    });
  }
  function renderSecurityRecovery(codes) {
    clearSensitiveSecurityDOM();
    var work = $("#securityWork");
    if (!work) return;
    var list = Array.isArray(codes) ? codes.map(String) : [];
    var text = list.join("\n");
    work.innerHTML = '<div class="panel mt-16 rl-security-recovery"><div class="panel-head"><h3>' + esc(securityText("recoveryTitle", "恢复码")) + '</h3></div><div class="panel-body">'
      + '<p class="sub">' + esc(securityText("recoveryHint", "恢复码只在本次显示，请离线妥善保存；每个恢复码只能使用一次。")) + '</p>'
      + '<pre class="mono rl-codeblock" id="securityRecoveryList">' + esc(text) + '</pre>'
      + '<div class="input-row security-actions"><button type="button" class="btn btn-ghost" id="copyRecovery">' + esc(securityText("copyAll", "复制全部恢复码")) + '</button><button type="button" class="btn btn-ghost" id="downloadRecovery">' + esc(securityText("download", "下载恢复码")) + '</button><button type="button" class="btn btn-primary" id="closeRecovery">' + esc(securityText("saved", "我已保存")) + '</button></div>'
      + '</div></div>';
    $("#copyRecovery").addEventListener("click", function () { copyPlain(text, securityText("recoveryCopied", "已复制全部恢复码")); });
    $("#downloadRecovery").addEventListener("click", function () {
      downloadBlob(new Blob([text + "\n"], { type: "text/plain;charset=utf-8" }), "relay-2fa-recovery-codes.txt");
    });
    $("#closeRecovery").addEventListener("click", function () { clearSecurityWork(); loadSecurity(); });
  }
  function clearSensitiveSecurityDOM() {
    var work = $("#securityWork");
    if (!work) return;
    var inputs = work.querySelectorAll("input, textarea, pre");
    Array.prototype.forEach.call(inputs, function (el) {
      if (el.tagName === "INPUT" || el.tagName === "TEXTAREA") el.value = "";
      else el.textContent = "";
    });
  }
  function loadSecurityStatusOnly() {
    var box = $("#securityBody");
    if (!box) return;
    api("/jiying/api/security/2fa").then(function (r) {
      if (!$("#securityBody") || r.code !== 200) return;
      var d = r.data || {};
      var enabled = !!d.enabled;
      var pending = !!d.pending;
      var stateEl = $("#securityState");
      if (stateEl) stateEl.textContent = enabled ? securityText("enabled", "已启用") : (pending ? securityText("pending", "待确认") : securityText("disabled", "未启用"));
      var status = box.querySelector(".security-status");
      if (status) status.innerHTML = securityStatusHTML(d);
      var regen = $("#securityRegenerate");
      var disable = $("#securityDisable");
      if (enabled && (!regen || !disable)) loadSecurity();
      if (pending) {
        var enable = $("#securityEnable");
        if (enable) enable.textContent = securityText("regenerateSetup", "重新生成绑定密钥");
      }
    });
  }
  function securityShowRegenerate() {
    var work = $("#securityWork");
    if (!work) return;
    clearSensitiveSecurityDOM();
    work.innerHTML = securityFormHTML(securityText("regenerate", "重新生成恢复码"), securityText("regenerateConfirm", "确认重新生成恢复码？旧恢复码会立即失效。"), true, true);
    $("#securityCancel").addEventListener("click", clearSecurityWork);
    $("#securitySubmit").addEventListener("click", function () {
      var password = $("#securityPassword").value;
      var code = $("#securityCode").value.trim();
      if (!password || !code) { toast(securityText("fieldsEmpty", "请输入密码和验证码"), "err"); return; }
      var btn = $("#securitySubmit");
      btn.disabled = true;
      api("/jiying/api/security/2fa/recovery-codes", { method: "POST", form: { password: password, code: code } }).then(function (r) {
        btn.disabled = false;
        if (r.code !== 200) { toast(r.msg || securityText("regenerateFail", "重新生成恢复码失败"), "err"); return; }
        clearSensitiveSecurityDOM();
        renderSecurityRecovery(r.data && r.data.recovery_codes);
        toast(securityText("regeneratedToast", "恢复码已重新生成"), "ok");
        loadSecurityStatusOnly();
      });
    });
  }
  function securityShowDisable() {
    var work = $("#securityWork");
    if (!work) return;
    clearSensitiveSecurityDOM();
    work.innerHTML = securityFormHTML(securityText("disable", "停用两步验证"), securityText("disableConfirm", "确认停用两步验证？停用后登录只需密码。"), true, true);
    $("#securityCancel").addEventListener("click", clearSecurityWork);
    $("#securitySubmit").addEventListener("click", function () {
      var password = $("#securityPassword").value;
      var code = $("#securityCode").value.trim();
      if (!password || !code) { toast(securityText("fieldsEmpty", "请输入密码和验证码"), "err"); return; }
      if (typeof confirmDialog === "function") {
        confirmDialog(securityText("disable", "停用两步验证"), securityText("disableConfirm", "确认停用两步验证？停用后登录只需密码。"), securityText("disable", "停用"), function () {
          submitSecurityDisable(password, code);
        });
      } else {
        submitSecurityDisable(password, code);
      }
    });
  }
  function submitSecurityDisable(password, code) {
    var btn = $("#securitySubmit");
    if (btn) btn.disabled = true;
    api("/jiying/api/security/2fa/disable", { method: "POST", form: { password: password, code: code } }).then(function (r) {
      if (btn) btn.disabled = false;
      if (r.code !== 200) { toast(r.msg || securityText("disableFail", "停用失败"), "err"); return; }
      clearSecurityWork();
      toast(securityText("disabledToast", "两步验证已停用"), "ok");
      loadSecurity();
    });
  }
  function loadRoles() {
    if (state.role !== "master") return;
    api("/jiying/api/roles").then(function (r) {
      var box = $("#masterList");
      if (!box) return;
      if (r.code !== 200) {
        var reason = r.msg || r.message || "请稍后重试。";
        errorState(box, "shield", r.code === 403 ? "权限不足" : "主人列表加载失败", reason, loadRoles);
        // 同一接口同时驱动成员角色面板，出错时也要收尾，避免它一直停在「加载中…」。
        var roleBox = $("#roleList");
        if (roleBox) roleBox.innerHTML = emptyState("users", r.code === 403 ? "权限不足" : "成员角色加载失败", reason);
        return;
      }
      var masters = r.data && r.data.masters ? r.data.masters : [];
      var roles = r.data && r.data.roles ? r.data.roles : {};
      var myBox = $("#myAccount");
      if (myBox && r.data) {
        var meId = String(r.data.me_id || "").trim();
        var meRole = ROLE_LABEL[r.data.me] || r.data.me || "";
        myBox.textContent = meId ? "当前控制台账号 " + meId + " · " + meRole : "";
      }
      var roleBox = $("#roleList");
      var roleNames = { ops: "运营", readonly: "只读" };
      var roleEntries = Object.keys(roles);
      if (roleBox) roleBox.innerHTML = roleEntries.length ? roleEntries.map(function (id) {
        var role = roles[id] || "";
        return '<div class="list-item"><div class="grow"><div class="name mono">' + esc(id) + '</div><div class="desc">' + esc(roleNames[role] || role) + '</div></div><button class="btn btn-outline-danger btn-sm" onclick="Relay.deleteRole(' + jsArg(id) + ')">撤销</button></div>';
      }).join("") : emptyState("users", "暂无显式角色", "运营和只读成员会显示在这里。");
      if (!masters.length) { box.innerHTML = emptyState("users", "尚未设置主人", "主人可以使用主控范围的功能和管理指令。"); return; }
      box.innerHTML = masters.map(function (id) {
         return '<div class="list-item"><div class="grow"><div class="name mono">' + esc(id) + '</div><div class="desc">主控权限</div></div><button class="btn btn-outline-danger btn-sm" onclick="Relay.removeMaster(' + jsArg(id) + ')">移除</button></div>';
      }).join("");
    });
  }
  function grantRole() {
    var user = $("#roleUser").value.trim();
    var role = $("#roleValue").value;
    if (!user) { toast("请输入用户 ID", "err"); return; }
    if (role === "master") {
      api("/jiying/api/masters", { method: "POST", form: { user: user } }).then(function (r) {
        if (r.code === 200) { toast("主人权限已授予", "ok"); $("#roleUser").value = ""; loadRoles(); }
        else toast(r.msg || "授权失败", "err");
      });
      return;
    }
    api("/jiying/api/roles", { method: "POST", form: { user: user, role: role } }).then(function (r) {
      if (r.code === 200) { toast("成员角色已更新", "ok"); $("#roleUser").value = ""; loadRoles(); }
      else toast(r.msg || "授权失败", "err");
    });
  }
  function deleteRole(user) {
    confirmDialog("撤销角色", "确认撤销该成员的显式角色？", "撤销", function () {
      api("/jiying/api/roles/delete", { method: "POST", form: { user: user } }).then(function (r) {
        if (r.code === 200) { toast("角色已撤销", "ok"); loadRoles(); }
        else toast(r.msg || "撤销失败", "err");
      });
    });
  }
  function removeMaster(user) {
    confirmDialog("移除主人", "确认移除用户 " + user + " 的主控权限？", "移除", function () {
      api("/jiying/api/masters/delete", { method: "POST", form: { user: user } }).then(function (r) {
        if (r.code === 200) { toast("主人已移除", "ok"); loadRoles(); }
        else toast(r.msg || "移除失败", "err");
      });
    });
  }
