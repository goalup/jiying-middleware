/* 10-navigation.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- CSP 安全事件委托 ---------- */
  // 模板只输出 data-rl-act / data-rl-args / data-rl-calls，由这里统一调用 window.Relay；
  // 不使用内联 onclick/onchange，避免被响应的 script-src 'self' 拦截导致按钮全部失效。
  function rlActAttr(name, args) {
    var list = args == null ? [] : (Array.isArray(args) ? args : [args]);
    var out = 'data-rl-act="' + esc(name) + '"';
    if (list.length) out += ' data-rl-args="' + esc(JSON.stringify(list)) + '"';
    return out;
  }
  function rlCallsAttr(calls) {
    return 'data-rl-calls="' + esc(JSON.stringify(calls || [])) + '"';
  }
  function rlChangeAttr(name, args) {
    var list = args == null ? [] : (Array.isArray(args) ? args : [args]);
    return 'data-rl-change="' + esc(name) + '"' + (list.length ? ' data-rl-change-args="' + esc(JSON.stringify(list)) + '"' : '');
  }
  function rlInvoke(fnName, args) {
    var root = window.Relay || {};
    var fn = root[fnName];
    if (typeof fn !== "function") { if (window.console) console.warn("未注册的控制台动作", fnName); return; }
    try { fn.apply(null, args || []); } catch (e) { if (window.console) console.error("控制台动作执行失败", fnName, e); }
  }
  document.addEventListener("click", function (ev) {
    var el = ev.target && ev.target.closest ? ev.target.closest("[data-rl-act], [data-rl-calls]") : null;
    if (!el || el.disabled) return;
    if (el.tagName === "A") ev.preventDefault();
    var callsRaw = el.getAttribute("data-rl-calls");
    if (callsRaw) {
      try {
        (JSON.parse(callsRaw) || []).forEach(function (item) { rlInvoke(item[0], item[1] || []); });
      } catch (e) { if (window.console) console.error("控制台动作解析失败", e); }
      return;
    }
    var name = el.getAttribute("data-rl-act"), args = [];
    try { args = JSON.parse(el.getAttribute("data-rl-args") || "[]"); } catch (e) { args = []; }
    if (!Array.isArray(args)) args = [];
    rlInvoke(name, args);
  });
  document.addEventListener("change", function (ev) {
    var el = ev.target && ev.target.closest ? ev.target.closest("[data-rl-change]") : null;
    if (!el || el.disabled) return;
    var args = [];
    try { args = JSON.parse(el.getAttribute("data-rl-change-args") || "[]"); } catch (e) { args = []; }
    if (!Array.isArray(args)) args = [];
    if (el.type === "checkbox") args.push(el.checked);
    else args.push(el.value);
    rlInvoke(el.getAttribute("data-rl-change"), args);
  });
  document.addEventListener("error", function (ev) {
    var el = ev.target;
    if (el && el.tagName === "IMG" && el.hasAttribute("data-avatar-fallback")) {
      el.style.display = "none";
      if (el.parentNode) el.parentNode.classList.add("av-fallback");
    }
  }, true);

  /* ---------- 导航 ---------- */
  // 侧栏自定义：顺序、置顶、隐藏三项偏好存在本机浏览器，新增菜单项会自动补齐。
  var NAV_PREF_KEY = "relay-nav-prefs";
  function navPrefs() {
    var p = { order: [], hidden: [], pinned: [] };
    try {
      var raw = JSON.parse(localStorage.getItem(NAV_PREF_KEY) || "null");
      if (raw && typeof raw === "object") {
        if (Array.isArray(raw.order)) p.order = raw.order.filter(function (x) { return typeof x === "string"; });
        if (Array.isArray(raw.hidden)) p.hidden = raw.hidden.filter(function (x) { return typeof x === "string"; });
        if (Array.isArray(raw.pinned)) p.pinned = raw.pinned.filter(function (x) { return typeof x === "string"; });
      }
    } catch (e) { /* 隐私模式等场景下静默回退到默认布局 */ }
    var ids = NAV.map(function (x) { return x.id; });
    function valid(list) { return list.filter(function (id) { return ids.indexOf(id) >= 0; }); }
    p.order = valid(p.order);
    p.hidden = valid(p.hidden);
    p.pinned = valid(p.pinned);
    ids.forEach(function (id) { if (p.order.indexOf(id) < 0) p.order.push(id); });
    return p;
  }
  function saveNavPrefs(p) {
    try { localStorage.setItem(NAV_PREF_KEY, JSON.stringify(p)); } catch (e) { /* 忽略存储失败 */ }
  }
  function defaultNavPrefs() {
    return { order: NAV.map(function (x) { return x.id; }), hidden: [], pinned: [] };
  }
  // 按偏好顺序展开为实际可见菜单：置顶项在前，隐藏项被过滤。
  // 角色不足时隐藏对应菜单；角色尚未加载完成时先全部展示，由后端继续兜底。
  var ROLE_RANK = { master: 3, ops: 2, readonly: 1 };
  function roleAllowed(minRole) {
    if (!minRole) return true;
    var have = ROLE_RANK[state.role] || 0;
    return have === 0 || have >= ROLE_RANK[minRole];
  }
  function canManageCode() { return roleAllowed("master"); }
  function codeManageTitle() { return canManageCode() ? "" : ' title="仅主控控制台可安装/修改代码"'; }
  function denyCodeWrite() {
    if (canManageCode()) return false;
    toast("仅主控控制台可安装/修改代码", "err");
    return true;
  }
  function orderedNav(p) {
    var byId = {};
    NAV.forEach(function (x) { byId[x.id] = x; });
    var visible = p.order.map(function (id) { return byId[id]; }).filter(function (x) { return x && p.hidden.indexOf(x.id) < 0 && roleAllowed(x.minRole); });
    return {
      pinned: visible.filter(function (x) { return p.pinned.indexOf(x.id) >= 0; }),
      rest: visible.filter(function (x) { return p.pinned.indexOf(x.id) < 0; })
    };
  }
  function defaultViewId() {
    var o = orderedNav(navPrefs());
    var all = o.pinned.concat(o.rest);
    return all.length ? all[0].id : "home";
  }
  // 记住上次停留的页面：刷新或重新登录后回到原页面，而不是每次都跳回工作台。
  function savedViewId() {
    try {
      var v = localStorage.getItem(VIEW_KEY);
      if (v && NAV.some(function (x) { return x.id === v; })) return v;
    } catch (e) { /* 隐私模式回退默认页 */ }
    return "";
  }
  function rememberView(id) {
    try { localStorage.setItem(VIEW_KEY, id); } catch (e) { /* 忽略存储失败 */ }
  }
  function renderNav() {
    var nav = $("#nav");
    if (!nav) return;
    var prefs = navPrefs();
    var o = orderedNav(prefs);
    function itemHTML(it) {
      return '<button type="button" class="nav-item" data-view="' + it.id + '"><span class="ico" data-ico="' + it.ik + '">' + ico(it.ik) + '</span><span>' + esc(t(it.name)) + "</span></button>";
    }
    var html = "";
    var last = "";
    if (o.pinned.length) html += '<div class="nav-group">' + esc(t("nav.pinned")) + "</div>" + o.pinned.map(itemHTML).join("");
    o.rest.forEach(function (it) {
      if (it.group !== last) { html += '<div class="nav-group">' + esc(t(it.group)) + "</div>"; last = it.group; }
      html += itemHTML(it);
    });
    nav.innerHTML = html;
     $$("#nav [data-view]").forEach(function (a) {
      a.addEventListener("click", function () { switchView(a.getAttribute("data-view")); closeNav(); });
      a.classList.toggle("active", a.getAttribute("data-view") === state.view);
    });
    var filter = $("#navFilter");
    if (filter) {
      filter.addEventListener("input", function () { filterNav(filter.value); });
      filter.addEventListener("keydown", function (e) {
        if (e.key === "Escape") { filter.value = ""; filterNav(""); }
        if (e.key === "Enter") {
          var first = nav.querySelector('.nav-item:not([hidden])');
          if (first) { switchView(first.getAttribute("data-view")); closeNav(); }
        }
      });
    }
  }
  // 按名称筛选侧栏菜单，文案不匹配的项与空分组一并隐藏。
  function filterNav(kw) {
    kw = String(kw || "").trim().toLowerCase();
    var nav = $("#nav");
    if (!nav) return;
    var group = null, groupVisible = false;
    Array.prototype.forEach.call(nav.children, function (el) {
      if (el.classList.contains("nav-group")) {
        if (group && !groupVisible) group.hidden = true;
        group = el;
        groupVisible = false;
        el.hidden = false;
      } else if (el.classList.contains("nav-item")) {
        var hit = !kw || (el.textContent || "").toLowerCase().indexOf(kw) >= 0;
        el.hidden = !hit;
        if (hit) groupVisible = true;
      }
    });
    if (group && !groupVisible) group.hidden = true;
  }

  // 自定义侧栏弹窗：逐项调整顺序、置顶与显隐，改动即时预览并写入本机浏览器。
  function openNavCustomModal() {
    var prefs = navPrefs();
    var byId = {};
    NAV.forEach(function (x) { byId[x.id] = x; });
    function rowHTML(id, idx) {
      var it = byId[id];
      if (!it) return "";
      var pinned = prefs.pinned.indexOf(id) >= 0;
      var hidden = prefs.hidden.indexOf(id) >= 0;
      return '<div class="nav-custom-row' + (hidden ? " rl-dim" : "") + '">'
        + '<span class="ico">' + ico(it.ik) + '</span>'
        + '<span class="grow"><b>' + esc(t(it.name)) + '</b><small>' + esc(t(it.group)) + '</small></span>'
        + '<button type="button" class="btn btn-ghost btn-sm" data-act="pin" data-id="' + id + '">' + (pinned ? t("nav.custom.unpin") : t("nav.custom.pin")) + '</button>'
        + '<button type="button" class="btn btn-ghost btn-sm" data-act="up" data-id="' + id + '"' + (idx === 0 ? " disabled" : "") + ' aria-label="' + esc(t(it.name)) + '">↑</button>'
        + '<button type="button" class="btn btn-ghost btn-sm" data-act="down" data-id="' + id + '"' + (idx === prefs.order.length - 1 ? " disabled" : "") + ' aria-label="' + esc(t(it.name)) + '">↓</button>'
        + '<button type="button" class="btn btn-ghost btn-sm" data-act="hide" data-id="' + id + '">' + (hidden ? t("nav.custom.show") : t("nav.custom.hide")) + '</button>'
        + '</div>';
    }
    function draw() {
      var body = $("#modalBody");
      if (!body) return;
      body.innerHTML = '<p class="hint" style="margin:0 0 10px">' + esc(t("nav.custom.hint")) + "</p>"
        + '<div class="nav-custom-list">' + prefs.order.map(rowHTML).join("") + '</div>';
      $$("#modalBody [data-act]").forEach(function (b) {
        b.addEventListener("click", function () {
          applyNavAction(prefs, b.getAttribute("data-act"), b.getAttribute("data-id"));
          saveNavPrefs(prefs);
          renderNav();
          draw();
        });
      });
    }
    showModal(t("nav.custom.title"), "", '<button class="btn btn-ghost" id="navReset">' + esc(t("nav.custom.reset")) + '</button><button class="btn btn-primary" data-rl-act="closeModal">' + esc(t("nav.custom.done")) + "</button>");
    draw();
    var rb = $("#navReset");
    if (rb) rb.addEventListener("click", function () {
      prefs = defaultNavPrefs();
      saveNavPrefs(prefs);
      renderNav();
      draw();
      toast("已恢复默认侧栏", "ok");
    });
  }
  function applyNavAction(prefs, act, id) {
    var i = prefs.order.indexOf(id);
    if (i < 0) return;
    if (act === "up" && i > 0) {
      prefs.order.splice(i, 1);
      prefs.order.splice(i - 1, 0, id);
    } else if (act === "down" && i < prefs.order.length - 1) {
      prefs.order.splice(i, 1);
      prefs.order.splice(i + 1, 0, id);
    } else if (act === "pin") {
      var pi = prefs.pinned.indexOf(id);
      if (pi >= 0) prefs.pinned.splice(pi, 1); else prefs.pinned.push(id);
    } else if (act === "hide") {
      var hi = prefs.hidden.indexOf(id);
      if (hi >= 0) prefs.hidden.splice(hi, 1); else prefs.hidden.push(id);
    }
  }

  function isMobile() { return window.innerWidth <= 860; }
  function toggleNav() {
    var sb = $("#sidebar");
    if (!sb) return;
    if (isMobile()) {
      sb.classList.remove("collapsed");
      sb.classList.toggle("open");
      var bd = $("#navBackdrop");
      var open = sb.classList.contains("open");
      if (bd) bd.classList.toggle("show", open);
      document.body.classList.toggle("nav-open", open);
    } else {
      sb.classList.toggle("collapsed");
    }
    var toggle = $("#navToggle");
    if (toggle) toggle.setAttribute("aria-expanded", sb.classList.contains("open") || !sb.classList.contains("collapsed") ? "true" : "false");
  }
  function closeNav() {
    var sb = $("#sidebar");
    if (sb) sb.classList.remove("open");
    var bd = $("#navBackdrop");
    if (bd) bd.classList.remove("show");
    document.body.classList.remove("nav-open");
    var toggle = $("#navToggle");
    if (toggle && isMobile()) toggle.setAttribute("aria-expanded", "false");
  }

  var PAGE_CODE = {
    home: "OVERVIEW / 01", connect: "ACCESS / 02", chat: "MESSAGES / 03", workspace: "WORKSPACE / 03B", pool: "POOL / 04", dingtalk: "DINGTALK / 04B",
    roles: "ROLES / 05", scripts: "PLUGINS / 06", market: "MARKET / 07", features: "FEATURES / 08",
    agent: "AGENT / 09", cron: "SCHEDULE / 10", webhooks: "WEBHOOKS / 10B", executions: "RUNS / 11", tasks: "TASKS / 12",
    audit: "AUDIT / 13", observe: "METRICS / 14", logs: "LOGS / 15"
  };
  // 为没有显式眉标的页面补一条等宽编号，保证 14 个页面版式一致。
  function decoratePage(id) {
    var view = document.getElementById("view-" + id);
    if (!view) return;
    var head = view.querySelector(".page-head");
    if (!head || head.querySelector(".eyebrow")) return;
    var box = head.querySelector("div");
    if (!box) return;
    var span = document.createElement("span");
    span.className = "eyebrow";
    span.textContent = PAGE_CODE[id] || "RELAY";
    box.insertBefore(span, box.firstChild);
  }

  function switchView(id) {
    var target = NAV.filter(function (x) { return x.id === id; })[0];
    if (target && !roleAllowed(target.minRole)) {
      toast("当前角色无权查看该页面", "err");
      id = "home";
    }
    if (state.view === "roles" && id !== "roles") clearSecurityView();
    if (renderers[id]) renderers[id]();
    decoratePage(id);
    if (LANG === "en") i18nLocalize(document.getElementById("view-" + id) || document.body);
     $$("#nav [data-view]").forEach(function (a) { a.classList.toggle("active", a.getAttribute("data-view") === id); });
    $$(".page").forEach(function (p) { p.hidden = p.id !== "view-" + id; });
    state.view = id;
    rememberView(id);
    var n = NAV.filter(function (x) { return x.id === id; })[0];
    $("#crumbs").textContent = n ? "Relay · " + t(n.name) : "Relay";
    clearInterval(state.interval);
    state.interval = null;
    if (id !== "logs") stopLogAuto();
    if (id === "chat" && state.conv) startChatTimer();
    else if (POLL[id]) state.interval = setInterval(POLL[id], POLL_MS[id] || 10000);
    hydrateIcons();
    hintScroll();
  }

  // 窄屏可横向滚动的表格加右缘提示，避免用户误以为内容被裁掉
  function hintScroll() {
    $$(".table-wrap").forEach(function (w) {
      var more = w.scrollWidth - w.clientWidth - w.scrollLeft > 1;
      w.classList.toggle("scroll-x", more);
      if (!w.dataset.hinted) {
        w.dataset.hinted = "1";
        w.addEventListener("scroll", hintScroll);
      }
    });
  }

  function cacheProfile(st) {
    if (!st) return;
    try {
      var old = readProfileCache() || {};
      var email = (st.account && st.account.email) || old.email || "";
      var avatar = (st.account && st.account.avatar_url) || "";
      // 资料接口偶发返回空头像时沿用同账号的旧缓存，避免顶栏头像被空值覆盖。
      if (!avatar && old.email === email && old.avatar) avatar = old.avatar;
      localStorage.setItem(PROFILE_KEY, JSON.stringify({
        name: (st.account && (st.account.nickname || st.account.email)) || (old.email === email ? old.name : "") || "",
        email: email,
        avatar: avatar,
        app_name: (st.app && st.app.name) || "",
        app_avatar: (st.app && st.app.avatar_url) || "",
        at: Date.now()
      }));
    } catch (e) { /* 隐私模式下忽略 */ }
  }
  function readProfileCache() {
    try { return JSON.parse(localStorage.getItem(PROFILE_KEY) || "null"); } catch (e) { return null; }
  }
  // 先用本机缓存渲染顶栏，刷新或网络抖动时头像不会闪烁成默认图标。
  function applyCachedProfile() {
    var cached = readProfileCache();
    if (!cached) return;
    var av = $("#avatar");
    if (av && (cached.avatar || cached.name || cached.email)) {
      var label = cached.name || cached.email || "U";
      av.className = "avatar top-avatar";
      av.innerHTML = avatarInner(cached.avatar, label);
      av.dataset.sig = (cached.avatar || "") + "|" + label;
      av.title = label;
    }
    var un = $("#userName");
    if (un && cached.name && un.textContent === "管理员") un.textContent = cached.name;
  }
  function renderTopAvatar(url, name) {
    var av = $("#avatar");
    if (!av) return;
    var label = name || "U";
    var sig = (url || "") + "|" + label;
    if (av.dataset.sig === sig && av.querySelector("img, .av-fb")) return;
    av.dataset.sig = sig;
    av.className = "avatar top-avatar";
    av.innerHTML = avatarInner(url, label);
    av.title = label;
  }
  function refreshConnUI(st) {
    if (!st) return;
    state.account = st.account || null;
    state.app = st.app || null;
    state.apps = st.apps || [];
    cacheProfile(st);
    var wsOk = st.app && st.app.connected;
    var acctOk = st.account && st.account.logged_in;
    if (mascotState.ws === false && wsOk) mascotReact("ok", "应用通道已连接");
    if (mascotState.acct === false && acctOk) mascotReact("ok", "账号通道已登录");
    mascotState.ws = !!wsOk;
    mascotState.acct = !!acctOk;
    var acctName = acctOk ? (st.account.nickname || st.account.email) : "";
    var dWs = $("#dotWs"), dAcct = $("#dotAcct");
    if (dWs) { dWs.className = "dot " + (wsOk ? "on" : "off"); $("#sideWs").textContent = t("side.ws") + " " + (wsOk ? t("side.connected") : t("side.disconnected")); }
    if (dAcct) { dAcct.className = "dot " + (acctOk ? "on" : "off"); $("#sideAcct").textContent = t("side.acct") + " " + (acctOk ? acctName : t("side.notlogged")); }
    var cw = $("#chipWs"), ca = $("#chipAcct");
    if (cw) {
      cw.className = "chip " + (wsOk ? "chip-success" : "chip-danger");
      cw.textContent = wsOk ? (st.app && st.app.name ? st.app.name : t("chip.app.on")) : t("chip.app.off");
      cw.title = wsOk && st.app && st.app.name ? st.app.name : "";
    }
    if (ca) { ca.className = "chip " + (acctOk ? "chip-success" : "chip-danger"); if (acctName) ca.textContent = acctName; else ca.textContent = t("chip.acct.off"); }
    // 已登录时以服务端资料为准；服务端暂时没给头像时沿用本机缓存，
    // 避免状态轮询的瞬时空值把顶栏头像覆盖成默认图标。
    var cached = readProfileCache();
    if (acctOk && (st.account.avatar_url || acctName)) {
      renderTopAvatar(st.account.avatar_url || (cached && cached.avatar) || "", acctName || "U");
    } else if (cached && (cached.avatar || cached.name || cached.email)) {
      renderTopAvatar(cached.avatar || "", cached.name || cached.email || "U");
    }
    var av = $("#avatar");
    if (av) av.title = acctOk ? (acctName + (st.account.email && st.account.nickname ? " · " + st.account.email : "")) : "未登录账号";
    var un = $("#userName");
    if (un && acctOk && acctName) un.textContent = acctName;
  }

  function loadConnectStatus(cb) {
    api("/jiying/api/connect/status").then(function (r) {
      if (r.code === 200) refreshConnUI(r.data);
      if (cb) cb(r);
    }).catch(function () { if (cb) cb({ code: 0 }); });
  }
