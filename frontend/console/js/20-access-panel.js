/* 20-access-panel.js: 接入系统面板、连接状态与连接表单源分片（构建时按顺序拼接）。 */
  function renderConnect() {
    var cont = $("#view-connect");
    cont.innerHTML = '<div class="page-head"><div><span class="eyebrow">ACCESS / 02</span><h2>接入系统</h2><p>推荐顺序：先配「应用密钥」建立应用通道，再用「账号密码 / 邮箱验证码」授权账号；完成后在 <a href="#" ' + rlActAttr("go", ["home"]) + '>工作台 · 接入检查</a> 逐项确认。</p></div></div>'
      + '<div class="grid-aside">'
      + '<div class="panel"><div class="panel-head"><h3>接入状态</h3><span class="hint">1 应用密钥 → 2 账号授权 → 3 模型 Agent</span></div><div class="panel-body" id="connStatus"></div></div>'
      + '<div class="panel"><div class="panel-body">'
      + '<div class="card-tabs" id="connTabs">'
      + '<button data-tab="app">应用密钥</button><button data-tab="pw">账号密码</button><button data-tab="code">邮箱验证码</button>'
      + "</div><div id=" + '"connForm"></div>'
      + "</div></div>"
      + "</div>"
      + '<div class="panel mt-16" id="accountAIPanel"><div class="panel-head"><h3>个人账号 AI 自动回复</h3><span class="hint">默认关闭 · 以本人账号名义发送</span></div><div class="panel-body" id="accountAIBody"></div></div>';
    accountAIState = { loaded: false, config: null, status: null, conversations: [], selected: [], query: "", error: "" };
    renderAccountAIPanel();
    $$("#connTabs button").forEach(function (b) {
      b.addEventListener("click", function () { setConnTab(b.getAttribute("data-tab")); });
    });
    setConnTab(CONN_TAB);
    loadConnectStatus();
    loadAccountAISettings();
  }

  function setConnTab(tab) {
    CONN_TAB = tab;
    $$("#connTabs button").forEach(function (b) { b.classList.toggle("active", b.getAttribute("data-tab") === tab); });
    var form = $("#connForm");
    if (!form) return;
    loadConnectStatus(function (st) {
      renderConnStatus(st);
      var app = st && st.data ? st.data.app : null;
      var acct = st && st.data ? st.data.account : null;
      var html = "";
      if (tab === "app") {
        html = connAppForm(app);
      } else if (tab === "pw") {
        html = connPwForm(acct);
      } else {
        html = connCodeForm(acct);
      }
      form.innerHTML = html;
      bindConnForms();
    });
  }

  function connAppForm(app) {
    var ws = app ? app.ws_url || "" : "";
    var id = app ? app.app_id || "" : "";
    var secret = app && app.configured ? "****" : "";
    var hint = app && app.configured ? '<div class="muted mb-8" style="font-size:12px">已保存的地址以掩码显示，保持掩码或留空表示不修改。</div>' : "";
    return '<div class="field"><label>WebSocket 接入地址</label><input class="input" id="cf_ws" placeholder="wss://<host>/api/app/ws" value="' + esc(ws) + '"></div>'
      + '<div class="field"><label>应用 ID</label><input class="input" id="cf_id" placeholder="8-4-4-4-12 的 UUID，从应用详情复制" value="' + esc(id) + '"></div>'
      + '<div class="muted mb-8" style="font-size:12px">应用 ID 必须是 UUID，与账号通道指向同一个即应服务；不一致会导致应用握手 400。</div>'
      + '<div class="field"><label>应用密钥</label><input class="input" id="cf_secret" type="password" placeholder="连接密钥" value="' + esc(secret) + '"></div>'
      + hint
       + '<div class="input-row"><button class="btn btn-primary btn-lg" id="cf_save">保存并连接</button><button class="btn btn-ghost btn-lg" id="cf_test">测试连接</button></div>';
  }
  function connPwForm(acct) {
    var base = acct ? acct.base_url || "" : "";
    var email = acct ? acct.email || "" : "";
    var secret = acct && acct.configured ? "****" : "";
    var hint = acct && acct.configured ? '<div class="muted mb-8" style="font-size:12px">已保存的地址以掩码显示，保持掩码或留空表示不修改。</div>' : "";
    return '<div class="field"><label>即应服务地址</label><input class="input" id="cf_base" placeholder="https://<host> 或 http://127.0.0.1:20080" value="' + esc(base) + '"></div>'
      + '<div class="field"><label>邮箱账号</label><input class="input" id="cf_email" placeholder="user@example.com" value="' + esc(email) + '"></div>'
      + '<div class="field"><label>密码</label><input class="input" id="cf_pw" type="password" value="' + esc(secret) + '"></div>'
      + hint
      + '<button class="btn btn-primary btn-lg" id="cf_save">登录并接入</button>';
  }
  function connCodeForm(acct) {
    var base = acct ? acct.base_url || "" : "";
    var email = acct ? acct.email || "" : "";
    var hint = acct && acct.configured ? '<div class="muted mb-8" style="font-size:12px">已保存的地址以掩码显示，保持掩码或留空表示不修改。</div>' : "";
    return '<div class="field"><label>即应服务地址</label><input class="input" id="cf_base" placeholder="https://<host> 或 http://127.0.0.1:20080" value="' + esc(base) + '"></div>'
      + '<div class="field"><label>邮箱账号</label><input class="input" id="cf_email" placeholder="user@example.com" value="' + esc(email) + '"></div>'
      + '<div class="input-row"><input class="input" id="cf_code" placeholder="8 位邮箱验证码"><button class="btn btn-ghost" id="cf_sendcode">发送验证码</button></div>'
      + '<div class="muted mb-8" style="font-size:12px" id="cf_codetip">验证码 15 分钟内有效</div>'
      + hint
      + '<button class="btn btn-primary btn-lg" id="cf_save">验证并接入</button>';
  }

  function bindConnForms() {
    var save = $("#cf_save");
    if (!save) return;
    save.addEventListener("click", function () {
      if (CONN_TAB === "app") {
        api("/jiying/api/connect/app", { method: "POST", form: { ws_url: $("#cf_ws").value.trim(), app_id: $("#cf_id").value.trim(), app_secret: $("#cf_secret").value } }).then(function (r) {
          if (r.code === 200) { toast("应用通道已更新", "ok"); CONN_TAB = "app"; setConnTab("app"); }
          else toast(r.msg || "配置失败", "err");
        });
      } else if (CONN_TAB === "pw") {
        api("/jiying/api/connect/account", { method: "POST", form: { base_url: $("#cf_base").value.trim(), email: $("#cf_email").value.trim(), password: $("#cf_pw").value } }).then(function (r) {
          if (r.code === 200) { toast("账号登录成功", "ok"); CONN_TAB = "pw"; loadConnectStatus(function (st) { renderConnStatus(st); setConnTab("pw"); }); }
          else toast(r.msg || "登录失败", "err");
        });
      } else {
        api("/jiying/api/connect/login-code", { method: "POST", form: { base_url: $("#cf_base").value.trim(), email: $("#cf_email").value.trim(), code: $("#cf_code").value.trim() } }).then(function (r) {
          if (r.code === 200) {
            toast("账号验证并登录成功", "ok");
            CONN_TAB = "code";
            loadConnectStatus(function (st) { renderConnStatus(st); setConnTab("code"); });
          }
          else toast(r.msg || "登录失败", "err");
        });
      }
    });
    var test = $("#cf_test");
    if (test) test.addEventListener("click", function () {
      api("/jiying/api/connect/test-app", { method: "POST", form: { ws_url: $("#cf_ws").value.trim(), app_id: $("#cf_id").value.trim(), app_secret: $("#cf_secret").value } }).then(function (r) {
        if (r.code === 200) toast("应用握手成功", "ok");
        else toast(r.msg || "连接测试失败", "err");
      });
    });
    var send = $("#cf_sendcode");
    if (send) {
      send.addEventListener("click", function () {
        if (send.disabled) return;
        var base = $("#cf_base").value.trim(), email = $("#cf_email").value.trim();
        if (!email) { toast("请先填写邮箱", "err"); return; }
        send.disabled = true;
        send.textContent = "发送中…";
        api("/jiying/api/connect/request-code", { method: "POST", form: { base_url: base, email: email } }).then(function (r) {
          if (r.code === 200) {
            var data = r.data || {};
            var retry = Number(data.retry_after_seconds) > 0 ? Number(data.retry_after_seconds) : 60;
            var expires = Number(data.expires_in_seconds) > 0 ? Number(data.expires_in_seconds) : 900;
            toast("验证码已发送", "ok");
            var tip = $("#cf_codetip");
            if (tip) tip.textContent = "验证码已发送，有效期 " + expires + " 秒";
            startCodeCountdown(send, retry);
          } else {
            send.disabled = false;
            send.textContent = "发送验证码";
            toast(r.msg || "发送失败", "err");
          }
        }).catch(function () {
          send.disabled = false;
          send.textContent = "发送验证码";
          toast("发送失败，请检查网络后重试", "err");
        });
      });
    }
  }

  function startCodeCountdown(btn, seconds) {
    if (codeSendTimer) clearInterval(codeSendTimer);
    var left = Math.max(1, Math.floor(Number(seconds) || 60));
    function paint() {
      if (!btn || !document.body.contains(btn)) { clearInterval(codeSendTimer); codeSendTimer = null; return; }
      btn.textContent = left > 0 ? left + " 秒后重试" : "发送验证码";
      btn.disabled = left > 0;
      if (left <= 0) { clearInterval(codeSendTimer); codeSendTimer = null; return; }
      left -= 1;
    }
    paint();
    codeSendTimer = setInterval(paint, 1000);
  }

  var ACCOUNT_HEALTH = {
    valid: { label: "会话有效", cls: "badge-ok" },
    expired: { label: "会话已失效", cls: "badge-err" },
    unknown: { label: "状态未知", cls: "badge-warn" },
    unconfigured: { label: "未配置账号", cls: "badge-off" },
    disabled: { label: "本实例已停用", cls: "badge-off" }
  };
  function accountHealthView(h, acct) {
    var key = h.status || (acct.logged_in ? "valid" : "unconfigured");
    if (key === "disabled") {
      // 分片实例主动停用账号通道时，保留“已停用”而不是误报为未配置。
    } else if (!acct.configured) key = "unconfigured";
    else if (!acct.logged_in && key === "valid") key = "expired";
    var meta = ACCOUNT_HEALTH[key] || ACCOUNT_HEALTH.unknown;
    var bits = [];
    if (h.last_ok) bits.push("最近成功 " + h.last_ok);
    if (h.checked_at) bits.push("检查于 " + h.checked_at);
    if (!bits.length) {
      if (key === "unconfigured") bits.push("配置账号后可检查登录会话");
      else if (acct.code_login && !acct.logged_in) bits.push("该账号使用邮箱验证码登录，登录态失效后请重新获取验证码");
      else bits.push(acct.code_login ? "该账号使用邮箱验证码登录" : "点击「立即检查」确认会话状态");
    }
    return { key: key, badge: '<span class="badge ' + meta.cls + '">' + meta.label + "</span>", detail: bits.join(" · ") };
  }
  function checkAccountHealth() {
    api("/jiying/api/connect/account/health/check", { method: "POST", form: {} }).then(function (r) {
      if (r.code === 200 && r.data) {
        var key = r.data.status || "unknown";
        var meta = ACCOUNT_HEALTH[key] || ACCOUNT_HEALTH.unknown;
        toast("账号会话：" + meta.label + (r.data.message ? " · " + r.data.message : ""), key === "valid" ? "ok" : "err");
        loadConnectStatus(function (st) { renderConnStatus(st); });
      } else toast(r.msg || "检查失败", "err");
    });
  }
  function reloginAccount() {
    var codeLogin = !!(state.account && state.account.code_login);
    setConnTab(codeLogin ? "code" : "pw");
    toast(codeLogin ? "请重新获取验证码并登录" : "请重新输入密码并登录", "ok");
  }
  function logoutAccount() {
    confirmDialog("退出账号", "退出后账号通道与自动发送将停止，确认退出？", "退出", function () {
      api("/jiying/api/connect/account/logout", { method: "POST", form: {} }).then(function (r) {
        if (r.code === 200) { toast("已退出账号", "ok"); loadConnectStatus(function (st) { renderConnStatus(st); }); }
        else toast(r.msg || "退出失败", "err");
      });
    });
  }

  // 应用通道头像堆叠：默认应用优先，最多展示 4 个，其余用 +N 表示。
  function connAppAvatars(apps) {
    apps = apps || [];
    if (!apps.length) return "";
    var sorted = apps.slice().sort(function (a, b) { return (b.is_default ? 1 : 0) - (a.is_default ? 1 : 0); });
    var head = sorted.slice(0, 4).map(function (a) {
      return '<span class="conn-av" title="' + esc((a.name || a.app_id) + (a.online ? " · 已连接" : " · 未连接")) + '">' + avatarHTML(a.avatar_url, a.name || a.app_id, "conn-avatar") + "</span>";
    }).join("");
    if (sorted.length > 4) head += '<span class="conn-av-more">+' + (sorted.length - 4) + "</span>";
    return '<span class="conn-av-stack">' + head + "</span>";
  }
  function connAppList(apps) {
    apps = apps || [];
    if (!apps.length) return "";
    return '<div class="conn-app-list">' + apps.map(function (a) {
      var nm = a.name || shortID(a.app_id);
      return '<span class="app-chip" title="' + esc(a.app_id) + '">'
        + '<span class="app-chip-av">' + avatarInner(a.avatar_url, nm) + "</span>"
        + esc(nm)
        + '<span class="dot ' + (a.online ? "on" : "off") + '" style="width:5px;height:5px"></span>'
        + (a.is_default ? '<span class="muted" style="font-size:10px">默认</span>' : "")
        + "</span>";
    }).join("") + "</div>";
  }
  function connAccountList(accounts, activeEmail, enabled) {
    accounts = accounts || [];
    if (!accounts.length) {
      return '<div class="muted" style="font-size:12px">' + (enabled === false ? "本实例未启用账号通道。" : "还没有账号，先在右侧用密码或邮箱验证码登录。") + "</div>";
    }
    var editable = roleAllowed("ops");
    return '<div class="conn-acct-list" id="connAccounts">' + accounts.map(function (a) {
      var nm = a.nickname || a.email;
      var active = a.active || a.email === activeEmail;
      return '<div class="conn-acct-row' + (active ? " active" : "") + '" data-email="' + esc(a.email) + '">'
        + avatarHTML(a.avatar_url, nm, "conn-avatar")
        + '<div class="conn-acct-main"><b title="' + esc(nm) + '">' + esc(nm) + '</b><small title="' + esc(a.email) + '">' + esc(a.email) + "</small></div>"
        + '<span class="badge ' + (a.logged_in ? "badge-ok" : "badge-off") + '">' + (a.logged_in ? "已登录" : "未登录") + "</span>"
        + (active ? '<span class="badge badge-info">当前</span>' : (editable ? '<button type="button" class="btn btn-ghost btn-sm" data-acct-switch="' + esc(a.email) + '">切换</button>' : ""))
        + (editable && enabled !== false ? '<button type="button" class="btn btn-outline-danger btn-sm" data-acct-del="' + esc(a.email) + '">移除</button>' : "")
        + "</div>";
    }).join("") + "</div>";
  }
  function switchAccount(email) {
    if (!email) return;
    toast("正在切换到 " + email, "info");
    api("/jiying/api/connections/account/select", { method: "POST", form: { email: email } }).then(function (r) {
      if (r.code === 200) {
        toast("已切换账号", "ok");
        loadConnectStatus(function (st) { renderConnStatus(st); });
      } else {
        toast(r.msg || "账号切换失败", "err");
        loadConnectStatus(function (st) { renderConnStatus(st); });
      }
    });
  }
  function removeAccount(email) {
    confirmDialog("移除账号", "从连接池移除 " + email + "？已保存的登录令牌会一并清除。", "移除", function () {
      api("/jiying/api/connections/account/delete", { method: "POST", form: { email: email } }).then(function (r) {
        if (r.code === 200) {
          toast("已移除账号", "ok");
          loadConnectStatus(function (st) { renderConnStatus(st); });
          if (state.view === "pool") loadPool();
        } else toast(r.msg || "移除失败", "err");
      });
    });
  }

  function renderConnStatus(st) {
    var box = $("#connStatus");
    if (!box) return;
    var d = st && st.data ? st.data : null;
    if (!d) { errorState(box, "link", "接入状态加载失败", "网络异常，请检查服务状态。", function () { loadConnectStatus(); }); return; }
    refreshConnUI(d);
    var apps = d.apps || [];
    var accounts = d.accounts || [];
    var appOn = d.app.connected, acctOn = d.account.logged_in, acctEnabled = d.account.enabled !== false;
    var readiness = d.readiness || {};
    // 接入页两个通道都可直接编辑：仅在存在待处理项时提示，且不重复给出跳转按钮。
    var readyBlock = readinessPanel(readiness, { noFix: true, onlyIssues: true });
    var readinessHTML = readyBlock ? '<div class="mt-16 mb-8"><b>待处理项</b></div>' + readyBlock : "";
    state.account = d.account;
    var h = d.account.health || {};
    var health = accountHealthView(h, d.account);
    box.innerHTML = '<div class="conn-state ' + (appOn ? "on" : "off") + '"><span class="dot ' + (appOn ? "on" : "off") + '"></span><div class="conn-main">'
      + '<div class="conn-account-head">' + connAppAvatars(apps) + "<b>应用通道</b>"
      + (apps.length ? '<span class="badge badge-off">' + apps.length + " 个应用</span>" : "")
      + '<a href="#" ' + rlActAttr("go", ["pool"]) + ' class="hint" style="margin-left:auto">管理应用 →</a>'
      + "</div>"
      + '<div class="muted" style="font-size:12px">' + esc((appOn ? "已连接 · " : "未连接") + (d.app.name ? d.app.name + " · " : "") + (d.app.ws_url || "")) + "</div>"
      + connAppList(apps)
      + "</div></div>"
      + '<div class="conn-state mt-8 ' + (acctOn ? "on" : "off") + '"><span class="dot ' + (acctOn ? "on" : "off") + '"></span><div class="conn-main"><div class="conn-account-head"><b>账号通道</b>'
      + (accounts.length ? '<span class="badge badge-off">' + accounts.length + " 个账号</span>" : "")
      + "</div>"
      + '<div class="muted" style="font-size:12px">' + esc(!acctEnabled ? "本实例已停用账号通道" : (acctOn ? (d.account.nickname ? d.account.nickname + " · " + d.account.email : d.account.email) : d.account.status || "未登录")) + "</div>"
      + connAccountList(accounts, d.account.email, acctEnabled)
      + "</div></div>"
      + '<div class="health-card mt-12"><div class="health-head"><b>账号会话</b>' + health.badge + '</div>'
      + '<div class="muted" style="font-size:12px">' + esc(health.detail) + "</div>"
      + (h.message && health.key !== "unconfigured" ? '<div class="muted clamp2" style="font-size:12px;color:var(--err);margin-top:4px" title="' + esc(h.message) + '">' + esc(h.message) + "</div>" : "")
      + '<div class="input-row mt-8">'
      + '<button class="btn btn-ghost btn-sm" id="acctHealthCheck"' + (d.account.configured && acctEnabled ? "" : " disabled") + '>立即检查</button>'
      + (d.account.configured && acctEnabled ? '<button class="btn btn-ghost btn-sm" id="acctRelogin">重新登录</button>' : "")
      + (acctOn ? '<button class="btn btn-outline-danger btn-sm" id="acctLogout">退出账号</button>' : "")
      + "</div></div>"
      + readinessHTML
      + '<div class="kv mt-16"><span class="k">应用 ID</span><span class="v"><code>' + esc(d.app.app_id || "-") + "</code></span></div>"
      + '<div class="kv"><span class="k">接入状态</span><span class="v">' + esc(d.account.status || "未登录") + "</span></div>"
      + '<div class="kv"><span class="k">运行时长</span><span class="v">' + esc(d.runtime.uptime) + "</span></div>"
      + '<div class="kv"><span class="k">服务器时间</span><span class="v">' + esc(d.runtime.time) + "</span></div>"
      + instanceLine(d.runtime.instance);
    var hc = $("#acctHealthCheck");
    if (hc) hc.addEventListener("click", checkAccountHealth);
    var rl = $("#acctRelogin");
    if (rl) rl.addEventListener("click", reloginAccount);
    var lo = $("#acctLogout");
    if (lo) lo.addEventListener("click", logoutAccount);
    $$("#connAccounts [data-acct-switch]").forEach(function (b) {
      b.addEventListener("click", function () { switchAccount(b.getAttribute("data-acct-switch")); });
    });
    $$("#connAccounts [data-acct-del]").forEach(function (b) {
      b.addEventListener("click", function () { removeAccount(b.getAttribute("data-acct-del")); });
    });
  }
