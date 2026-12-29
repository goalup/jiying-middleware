/* 02-i18n-runtime.js: 控制台源分片（构建时按顺序拼接）。 */
  var I18N_SKIP = "code,script,style,textarea,[data-no-i18n],.conv-item,.msg-body,.log-line,.rl-codeblock";
  var I18N_RULES = [
    [/^(\d+) 项待处理$/, "$1 items pending"],
    [/^(\d+) 个常用动作$/, "$1 quick actions"],
    [/^(\d+) 条（最近 100 条）$/, "$1 rows (last 100)"],
    [/^(\d+) 会话$/, "$1 conversations"],
    [/^(\d+) 条$/, "$1 rows"],
    [/^共 (\d+) 个$/, "$1 total"],
    [/^(\d+) 个$/, "$1 items"],
    [/^(\d+) 行$/, "$1 lines"],
    [/^(\d+) 秒$/, "$1s"],
    [/^(.*)？其登记的可调用功能会一并移除。$/, "Delete $1? Its registered callable features will also be removed."],
    [/^(.*)？引用它的插件可能因此报错。$/, "Delete $1? Plugins that reference it may break."],
    [/^(.*)？已安装的插件与功能不受影响。$/, "Remove $1 from the market? Installed plugins and features are unaffected."],
    [/^功能 · (.*)$/, "Feature · $1"],
    [/^功能详情 · (.*)$/, "Feature details · $1"],
    [/^编辑应用 · (.*)$/, "Edit app · $1"],
    [/^角色 · 主人$/, "Role · Owner"],
    [/^角色 · 运营$/, "Role · Operator"],
    [/^角色 · 只读$/, "Role · Read-only"],
    [/^角色 · (\S+)$/, "Role · $1"],
    [/^账号通道未配置（追踪 (.+)）$/, "Account channel not configured (trace $1)"],
    [/^当前控制台账号 (\S+) · 主人$/, "Current console account $1 · Owner"],
    [/^当前控制台账号 (\S+) · 运营$/, "Current console account $1 · Operator"],
    [/^当前控制台账号 (\S+) · 只读$/, "Current console account $1 · Read-only"],
    [/^来源 (\S+)$/, "Source $1"],
    [/^共 (\d+) 条$/, "$1 rows"],
    [/^共 (\d+) 行$/, "$1 lines"],
    [/^匹配 (\d+) \/ 共 (\d+) 行$/, "$1 / $2 lines matched"],
    [/^筛选 (\d+) \/ 共 (\d+) 行$/, "$1 / $2 lines"],
    [/^共 (\d+) 行 · 最后刷新 (.+)$/, "$1 lines · updated $2"],
    [/^匹配 (\d+) \/ 共 (\d+) 行 · 最后刷新 (.+)$/, "$1 / $2 lines matched · updated $3"],
    [/^筛选 (\d+) \/ 共 (\d+) 行 · 最后刷新 (.+)$/, "$1 / $2 lines · updated $3"],
    [/^已导出当前视图 (\d+) 行$/, "Exported $1 lines"],
    [/^待 (\d+) · 完成 (\d+)$/, "Pending $1 · Done $2"],
    [/^累计拒绝 · 任务失败 (\d+)$/, "Rejected total · failed tasks $1"],
    [/^共 (\d+) 条（最多保留 500 条）$/, "$1 runs (up to 500 kept)"],
    [/^已通过(.+)身份发送$/, "Sent as $1"],
    [/^最近成功 (.+) · 检查于 (.+)$/, "Last success $1 · checked $2"],
    [/^检查于 (.+)$/, "Checked $1"],
    [/^可发送身份：应用 \/ 用户 · 应用通道可用；账号通道可用$/, "Send as: App / User · both channels available"],
    [/^可发送身份：应用 · 应用通道可用；账号通道未登录$/, "Send as: App · app channel available; account signed out"],
    [/^可发送身份：用户 · 会话不属于当前应用；账号通道可用$/, "Send as: User · conversation is not owned by this app; account available"],
    [/^可发送身份：用户 · 应用通道离线；账号通道可用$/, "Send as: User · app channel offline; account available"],
    [/^当前会话没有可用发送身份 · (.*)$/, "No send identity available · $1"],
    [/^命令已执行: (.+)$/, "Command executed: $1"],
    [/^命令未注册: (.+)$/, "Command not registered: $1"],
    [/^权限不足: (.+)$/, "Insufficient permission: $1"],
    [/^执行异常: (.*)$/, "Execution error: $1"],
    [/^连续失败 3 次，已暂停: (.*)$/, "Paused after 3 consecutive failures: $1"],
    [/^缺少功能名$/, "Missing feature name"],
    [/^会话 ID 不合法$/, "Invalid conversation ID"],
    [/^缺少命令$/, "Missing command"],
    [/^空命令$/, "Empty command"]
  ];
  var i18nObserver = null;
  function i18nTranslate(raw) {
    var text = String(raw || "");
    var s = text.trim();
    if (!s) return null;
    if (Object.prototype.hasOwnProperty.call(EN_TEXT, s)) return EN_TEXT[s];
    for (var i = 0; i < I18N_RULES.length; i++) {
      if (I18N_RULES[i][0].test(s)) return s.replace(I18N_RULES[i][0], I18N_RULES[i][1]);
    }
    return null;
  }
  function i18nLocalizeTextNode(node) {
    if (!node || LANG !== "en") return;
    var value = node.nodeValue || "";
    if (!value.trim()) return;
    if (node.__relayEn && node.__relayEn === value) return;
    var parent = node.parentElement;
    if (!parent || parent.closest(I18N_SKIP)) return;
    var hit = i18nTranslate(value);
    if (hit == null) return;
    if (node.__relayZh == null) node.__relayZh = value;
    var lead = value.match(/^\s*/)[0];
    var tail = value.match(/\s*$/)[0];
    node.__relayEn = lead + hit + tail;
    node.nodeValue = node.__relayEn;
  }
  function i18nLocalizeAttrs(el) {
    if (!el || el.nodeType !== 1 || LANG !== "en") return;
    ["placeholder", "title", "aria-label", "alt"].forEach(function (name) {
      var value = el.getAttribute(name);
      if (!value) return;
      var hit = i18nTranslate(value);
      if (hit == null) return;
      if (!el.__relayZhAttr) el.__relayZhAttr = {};
      if (el.__relayZhAttr[name] == null) el.__relayZhAttr[name] = value;
      el.setAttribute(name, hit);
    });
  }
  function i18nLocalize(root) {
    if (LANG !== "en" || !root) return;
    if (root.nodeType === 3) { i18nLocalizeTextNode(root); return; }
    if (root.nodeType !== 1) return;
    if (!root.closest(I18N_SKIP)) {
      var walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, null);
      var nodes = [];
      while (walker.nextNode()) nodes.push(walker.currentNode);
      nodes.forEach(i18nLocalizeTextNode);
    }
    i18nLocalizeAttrs(root);
    Array.prototype.forEach.call(root.querySelectorAll("[placeholder],[title],[aria-label],[alt]"), i18nLocalizeAttrs);
  }
  function i18nRestore(root) {
    root = root || document.body;
    if (root.nodeType === 3) {
      if (root.__relayZh != null) root.nodeValue = root.__relayZh;
      return;
    }
    var walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, null);
    var nodes = [];
    while (walker.nextNode()) nodes.push(walker.currentNode);
    nodes.forEach(function (n) { if (n.__relayZh != null) n.nodeValue = n.__relayZh; delete n.__relayEn; });
    var els = root.querySelectorAll ? root.querySelectorAll("*") : [];
    Array.prototype.forEach.call(els, function (el) {
      if (!el.__relayZhAttr) return;
      Object.keys(el.__relayZhAttr).forEach(function (name) { el.setAttribute(name, el.__relayZhAttr[name]); });
      delete el.__relayZhAttr;
    });
  }
  function i18nStartObserver() {
    if (i18nObserver || LANG !== "en") return;
    i18nObserver = new MutationObserver(function (list) {
      list.forEach(function (m) {
        if (m.type === "characterData") { i18nLocalizeTextNode(m.target); return; }
        Array.prototype.forEach.call(m.addedNodes, function (n) {
          if (n.nodeType === 1) i18nLocalize(n);
          else if (n.nodeType === 3) i18nLocalizeTextNode(n);
        });
      });
    });
    i18nObserver.observe(document.body, { childList: true, subtree: true, characterData: true });
  }
  function i18nStopObserver() {
    if (i18nObserver) { i18nObserver.disconnect(); i18nObserver = null; }
  }
  function readLang() {
    try {
      var v = localStorage.getItem(LANG_KEY);
      if (v === "en" || v === "zh") return v;
    } catch (e) { /* 隐私模式等场景下回退中文 */ }
    return "zh";
  }
  function t(key) {
    var e = DICT[key];
    if (!e) return arguments.length > 1 ? arguments[1] : key;
    return (LANG === "en" && e.en) ? e.en : e.zh;
  }
  function setLang(v) {
    LANG = (v === "en") ? "en" : "zh";
    try { localStorage.setItem(LANG_KEY, LANG); } catch (e) { /* 忽略存储失败 */ }
    document.documentElement.lang = (LANG === "en") ? "en" : "zh-CN";
    if (LANG === "en") i18nStartObserver();
    else i18nStopObserver();
  }
  // 翻译静态 HTML 里带 data-i18n* 标记的节点。
  function applyStaticI18n() {
    Array.prototype.forEach.call(document.querySelectorAll("[data-i18n]"), function (el) {
      el.textContent = t(el.getAttribute("data-i18n"));
    });
    Array.prototype.forEach.call(document.querySelectorAll("[data-i18n-ph]"), function (el) {
      el.setAttribute("placeholder", t(el.getAttribute("data-i18n-ph")));
    });
    Array.prototype.forEach.call(document.querySelectorAll("[data-i18n-title]"), function (el) {
      var v = t(el.getAttribute("data-i18n-title"));
      el.setAttribute("title", v);
      el.setAttribute("aria-label", v);
    });
  }
  function refreshLangButtons() {
    Array.prototype.forEach.call(document.querySelectorAll("[data-lang-label]"), function (el) {
      el.textContent = (LANG === "en") ? "中文" : "EN";
    });
  }
  // 在语言之间切换并重绘受影响的动态外壳；页面正文由各 render 函数按 t() 渲染。
  function toggleLang() {
    var next = LANG === "en" ? "zh" : "en";
    if (next === "zh") { i18nStopObserver(); i18nRestore(document.body); }
    setLang(next);
    applyStaticI18n();
    refreshLangButtons();
    // 登录页没有控制台外壳，只翻译静态文案后即可返回。
    if (!document.querySelector(".sidebar")) {
      if (LANG === "en") i18nLocalize(document.body);
      return;
    }
    renderNav();
    if (state.view) {
      var n = NAV.filter(function (x) { return x.id === state.view; })[0];
      var c = $("#crumbs");
      if (c) c.textContent = n ? "Relay · " + t(n.name) : "Relay";
    }
    loadConnectStatus();
    if (state.view && renderers[state.view]) { renderers[state.view](); decoratePage(state.view); }
    if (LANG === "en") i18nLocalize(document.body);
  }

  var NAV = [
    { id: "home", name: "nav.home", ik: "dashboard", group: "nav.group.overview" },
    { id: "chat", name: "nav.chat", ik: "message", group: "nav.group.access" },
    { id: "workspace", name: "nav.workspace", ik: "folder", group: "nav.group.access" },
    { id: "connect", name: "nav.connect", ik: "link", group: "nav.group.access" },
    { id: "pool", name: "nav.pool", ik: "layers", group: "nav.group.access" },
    { id: "dingtalk", name: "nav.dingtalk", ik: "chat-dots", group: "nav.group.access", minRole: "ops" },
    { id: "roles", name: "nav.roles", ik: "users", group: "nav.group.access" },
    { id: "ai", name: "nav.ai", ik: "key", group: "nav.group.access" },
    { id: "scripts", name: "nav.scripts", ik: "puzzle", group: "nav.group.run" },
    { id: "market", name: "nav.market", ik: "inbox", group: "nav.group.run" },
    { id: "features", name: "nav.features", ik: "toggles", group: "nav.group.run" },
    { id: "agent", name: "nav.agent", ik: "robot", group: "nav.group.run" },
    { id: "cron", name: "nav.cron", ik: "clock", group: "nav.group.run" },
    { id: "webhooks", name: "nav.webhooks", ik: "webhook", group: "nav.group.run", minRole: "master" },
    { id: "executions", name: "nav.executions", ik: "activity", group: "nav.group.run" },
    { id: "tasks", name: "nav.tasks", ik: "list", group: "nav.group.run" },
    { id: "audit", name: "nav.audit", ik: "shield", group: "nav.group.run" },
    { id: "observe", name: "nav.observe", ik: "activity", group: "nav.group.run" },
    { id: "logs", name: "nav.logs", ik: "file", group: "nav.group.run", minRole: "ops" }
  ];

  // 图标统一使用随包内置的 Bootstrap Icons（vendor/bootstrap），不再依赖外部图标服务。
  // 全局错误采集：保留最近 20 条，供自测脚本与排障读取（window.__jsErrors）。
  function installErrorSink() {
    window.__jsErrors = window.__jsErrors || [];
    function push(kind, msg, src) {
      try {
        window.__jsErrors.push({ kind: kind, msg: String(msg), src: String(src || ""), at: Date.now() });
        if (window.__jsErrors.length > 20) window.__jsErrors.shift();
      } catch (e) { /* 采集失败时静默，避免影响主流程 */ }
    }
    window.addEventListener("error", function (e) {
      push("error", e.message, (e.filename || "") + ":" + (e.lineno || 0) + ":" + (e.colno || 0));
    });
    window.addEventListener("unhandledrejection", function (e) {
      var r = e.reason;
      push("rejection", (r && (r.message || r.msg)) || r, "");
    });
  }
  var ICON = {
    dashboard: "bi-grid-1x2",
    message: "bi-chat-dots",
    link: "bi-link-45deg",
    code: "bi-code-slash",
    puzzle: "bi-puzzle",
    folder: "bi-folder2-open",
    "chevron-down": "bi-chevron-down",
    search: "bi-search",
    toggles: "bi-toggles",
    robot: "bi-robot",
    clock: "bi-clock-history",
    list: "bi-list-ul",
    file: "bi-file-earmark-text",
    inbox: "bi-box-seam",
    send: "bi-send",
    webhook: "bi-broadcast",
    users: "bi-people",
    zap: "bi-lightning-charge",
    repeat: "bi-arrow-repeat",
    layers: "bi-layers",
    shield: "bi-shield-check",
    activity: "bi-activity",
    key: "bi-key",
    refresh: "bi-arrow-clockwise",
    user: "bi-person",
    logout: "bi-box-arrow-right",
    theme: "bi-moon-stars",
    themeLight: "bi-sun",
    settings: "bi-sliders",
    language: "bi-translate",
    close: "bi-x-lg"
  };
  function ico(kw) {
    return '<i class="bi ' + (ICON[kw] || ICON.zap) + '" aria-hidden="true"></i>';
  }
  // 插件图标：支持 Bootstrap 图标名（bi-*）、图片地址（http(s)/data:image/相对图片路径）与 emoji 文本。
  // 只放行可预期的安全形式，其余一律按文本转义输出，避免注入。
  function pluginIcon(raw) {
    var s = String(raw == null ? "" : raw).trim();
    if (!s) return ico("puzzle");
    if (/^bi-[a-z0-9-]+$/i.test(s)) return '<i class="bi ' + esc(s) + '" aria-hidden="true"></i>';
    if (/^https?:\/\//i.test(s) || /^data:image\//i.test(s)) return '<img src="' + esc(s) + '" alt="" loading="lazy">';
    if (s.indexOf("..") < 0 && s[0] !== "/" && /^[a-z0-9._/-]+\.(svg|png|jpe?g|gif|webp)$/i.test(s)) return '<img src="' + esc(s) + '" alt="" loading="lazy">';
    return '<span class="ico-emoji">' + esc(s) + "</span>";
  }
  // 仅补齐「声明了 data-ico 但没有内联图标」的静态节点（退出按钮、语言按钮）。
  // 顶栏头像是运行时渲染的图片/首字母，跳过它，避免切页面时被默认用户图标覆盖。
  function hydrateIcons() {
    $$("[data-ico]").forEach(function (el) {
      if (el.id === "avatar") return;
      if (el.querySelector("i, svg, img, .av-fb")) return;
      el.innerHTML = ico(el.getAttribute("data-ico"));
    });
  }
  // 深浅色主题：优先用户选择（localStorage），否则跟随系统；内联在 <head> 的脚本已先行写入属性避免闪白。
  var THEME_KEY = "relay-theme";
  function preferredTheme() {
    try { var t = localStorage.getItem(THEME_KEY); if (t === "dark" || t === "light") return t; } catch (e) {}
    return "dark";
  }
  function applyTheme(t, persist) {
    var dark = t === "dark";
    document.documentElement.setAttribute("data-bs-theme", dark ? "dark" : "light");
    if (persist) { try { localStorage.setItem(THEME_KEY, dark ? "dark" : "light"); } catch (e) {} }
    var b = $("#themeBtn");
    if (b) {
      b.innerHTML = ico(dark ? "themeLight" : "theme");
      var label = dark ? "切换到浅色模式" : "切换到深色模式";
      b.setAttribute("title", label);
      b.setAttribute("aria-label", label);
    }
  }
  function installTheme() {
    applyTheme(preferredTheme(), false);
    var b = $("#themeBtn");
    if (b) b.addEventListener("click", function () {
      applyTheme(document.documentElement.getAttribute("data-bs-theme") === "dark" ? "light" : "dark", true);
    });
  }
  // 统一的空状态：图标 + 主文案 + 说明 + 可选操作，替代单行灰字。
  function emptyState(kw, title, hint, actionHTML) {
    return '<div class="rl-empty" role="status"><div class="rl-empty-ico">' + ico(kw) + "</div>"
      + "<h4>" + esc(title) + "</h4>"
      + (hint ? "<p>" + esc(hint) + "</p>" : "")
      + (actionHTML ? '<div class="rl-empty-act">' + actionHTML + "</div>" : "")
      + "</div>";
  }
  // 统一的加载态：骨架条 + 无障碍播报，避免各页散落的单行灰字。
  function loadingState(label) {
    return '<div class="rl-loading" role="status" aria-live="polite" aria-busy="true">'
      + '<div class="rl-skel" aria-hidden="true"><span></span><span></span><span></span></div>'
      + '<span class="rl-sr">' + esc(label || "加载中…") + "</span>"
      + "</div>";
  }
  // 加载失败态：与空态区分开，并给一个重试入口，避免用户只能刷新整页。
  function errorState(box, kw, title, hint, retry) {
    if (!box) return;
    box.innerHTML = emptyState(kw, title, hint || "请稍后重试。", '<button class="btn btn-ghost btn-sm">重试</button>');
    box.setAttribute("aria-busy", "false");
    var st = box.querySelector(".rl-empty");
    if (st) st.setAttribute("role", "alert");
    var b = box.querySelector(".rl-empty-act button");
    if (b && retry) b.addEventListener("click", retry);
  }
  // 表格内的错误态必须包在 tr/td 中，否则浏览器会把块级元素移出 tbody 破坏表格布局。
  function tableError(box, cols, kw, title, hint, retry) {
    if (!box) return;
    box.innerHTML = '<tr><td colspan="' + cols + '">' + emptyState(kw, title, hint || "请稍后重试。", '<button class="btn btn-ghost btn-sm">重试</button>') + "</td></tr>";
    var b = box.querySelector(".rl-empty-act button");
    if (b && retry) b.addEventListener("click", retry);
  }

  var state = { view: "home", cerr: null, convs: [], conv: null, msgs: [], interval: null, baseUptime: null, uptimeAt: 0, uptimeTimer: null, chatEpoch: 0, chatRequest: 0, chatConvID: "", logLines: [], logShown: [], logPending: "", logTimer: null, logLevel: "all", logPinned: true, logFromBottom: 0, logLoadedAt: "", logDay: "", tasks: [], tasksErr: "", webhooks: [], silentTasks: [], role: "", auditRows: [], auditErr: "", executions: [], executionsErr: "", execFilter: { kind: "", status: "", name: "" }, chatCaps: null, convFilter: "", convQuery: "", convLimit: 60, account: null, app: null, apps: [], appProfiles: {}, appNames: {}, scriptView: "tree", scriptFolders: {} };
  state.auditExporting = false;
  var VIEW_KEY = "relay-view";
  var PROFILE_KEY = "relay-profile";
  var ROLE_LABEL = { master: "主人", ops: "运营", readonly: "只读" };

  function $(sel, root) { return (root || document).querySelector(sel); }
  function $$(sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); }
  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }
  // 受控 Markdown：先转义全部 HTML，再只放开行内代码、加粗与换行，
  // 不解析原始 HTML 或链接，避免消息内容成为 XSS 入口。
  function renderMarkdownSafe(text) {
    var html = esc(text)
      .replace(/`([^`\n]+)`/g, "<code>$1</code>")
      .replace(/\*\*([^*\n]+)\*\*/g, "<strong>$1</strong>")
      .replace(/\r?\n/g, "<br>");
    return html;
  }
  // Inline handlers are retained for generated legacy markup; encode every argument as a JS string literal.
  function jsArg(s) {
    return "'" + String(s == null ? "" : s)
      .replace(/\\/g, "\\\\").replace(/'/g, "\\'").replace(/"/g, "\\u0022")
    .replace(/&/g, "\\u0026").replace(/</g, "\\u003C").replace(/>/g, "\\u003E")
      .replace(/\r/g, "\\r").replace(/\n/g, "\\n").replace(/\u2028/g, "\\u2028").replace(/\u2029/g, "\\u2029") + "'";
  }
  function shortID(id) {
    id = String(id || "");
    return id.length > 18 ? id.slice(0, 8) + "…" + id.slice(-4) : id;
  }
  // 头像统一渲染：有图片时覆盖首字母；加载失败保留同色首字母，避免破图与空白。
  // 首字母底色由名称稳定散列，同名账号在不同页面保持同一颜色。
  function avatarHue(name) {
    var h = 0, s = String(name || "U");
    for (var i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) % 360;
    return h;
  }
  // 头像地址只放行 http(s)、data:image 与站内相对路径，阻止 javascript: 等危险协议。
  function safeAvatarURL(raw) {
    var s = String(raw == null ? "" : raw).trim();
    if (!s) return "";
    if (/^https?:\/\//i.test(s) || /^data:image\//i.test(s)) return s;
    if (/^[a-z][a-z0-9+.-]*:/i.test(s) || s.indexOf("//") === 0) return "";
    return s;
  }
  function avatarInner(url, name) {
    var label = String(name || "U").trim() || "U";
    var ch = esc(label.charAt(0).toUpperCase());
    var safe = safeAvatarURL(url);
    return '<span class="av-fb" style="--av-h:' + avatarHue(label) + '">' + ch + "</span>"
      + (safe ? '<img src="' + esc(safe) + '" alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" data-avatar-fallback="1">' : "");
  }
  function avatarHTML(url, name, cls) {
    var klass = "avatar" + (cls ? " " + cls : "");
    return '<span class="' + klass + '">' + avatarInner(url, name) + "</span>";
  }
  // 上游不同版本把头像放在 avatar/avatar_url/icon 或 peer/user/target 等嵌套对象里，
  // 统一挑出第一个可用地址；缺失时返回空串，由首字母底色兜底，避免出现默认图标或空白。
  function pickAvatarURL(obj, depth) {
    if (!obj || typeof obj !== "object" || (depth || 0) > 3) return "";
    var keys = ["avatar_url", "avatar", "icon", "photo", "avatarUrl"];
    for (var i = 0; i < keys.length; i++) {
      var v = obj[keys[i]];
      if (typeof v === "string" && v.trim()) return v.trim();
    }
    var nested = ["peer", "user", "target", "contact", "sender", "profile", "owner", "from", "account"];
    for (var j = 0; j < nested.length; j++) {
      var got = pickAvatarURL(obj[nested[j]], (depth || 0) + 1);
      if (got) return got;
    }
    if (Object.prototype.toString.call(obj.members) === "[object Array]") {
      for (var k = 0; k < obj.members.length; k++) {
        var m = pickAvatarURL(obj.members[k], (depth || 0) + 1);
        if (m) return m;
      }
    }
    return "";
  }
  // 会话头像只读取会话或直接对端的头像。群会话没有头像时使用名称首字，
  // 不能从 members 里随便挑一个成员，否则会出现与会话无关的头像。
  function pickConversationAvatar(conv) {
    if (!conv || typeof conv !== "object") return "";
    var keys = ["avatar_url", "avatar", "icon", "photo", "avatarUrl"];
    for (var i = 0; i < keys.length; i++) {
      var v = conv[keys[i]];
      if (typeof v === "string" && v.trim()) return v.trim();
    }
    var peer = conv.peer || conv.user || conv.target || conv.contact || null;
    return peer ? pickAvatarURL(peer, 0) : "";
  }
  // 会话成员按 id 建索引，消息 sender 只带 id/type，昵称与头像需要从成员表补齐。
  function memberIndex(conv) {
    var out = {};
    var list = conv && conv.members;
    if (Object.prototype.toString.call(list) !== "[object Array]") return out;
    for (var i = 0; i < list.length; i++) {
      var m = list[i];
      if (m && m.id != null) out[String(m.id)] = m;
    }
    return out;
  }
  function appLookup(id) {
    if (!id) return null;
    var list = state.apps || [];
    for (var i = 0; i < list.length; i++) {
      if (String(list[i].app_id) === String(id)) return list[i];
    }
    return null;
  }
  function pickDisplayName(obj, fallback) {
    if (!obj || typeof obj !== "object") return fallback || "";
    return obj.nickname || obj.name || obj.title || obj.display_name || obj.email || fallback || "";
  }
  function avatarName(st) {
    var a = (st && st.account) || {};
    return a.nickname || a.email || "U";
  }
  // 提示条基于 Bootstrap Toast：自带淡入淡出、自动隐藏与无障碍播报。
  var TOAST_ICON = { ok: "bi-check-circle-fill", err: "bi-exclamation-triangle-fill", info: "bi-info-circle-fill" };
  function toast(msg, type) {
    var box = $("#toasts");
    if (!box) return;
    var kind = TOAST_ICON[type] ? type : "info";
    var el = document.createElement("div");
    el.className = "toast rl-toast rl-toast-" + kind;
    el.setAttribute("role", kind === "err" ? "alert" : "status");
    el.setAttribute("aria-live", kind === "err" ? "assertive" : "polite");
    el.setAttribute("aria-atomic", "true");
    // 错误信息里可能带短追踪号，附一个按钮直接按该号跳运行日志，省去手抄。
    var trace = (String(msg).match(/追踪 ([0-9a-zA-Z-]+)/) || [])[1] || "";
    el.innerHTML = '<div class="d-flex align-items-center">'
      + '<div class="toast-body">'
      + '<i class="bi ' + TOAST_ICON[kind] + ' rl-toast-ico" aria-hidden="true"></i>'
      + '<span class="rl-toast-msg">' + esc(msg) + "</span>"
      + (trace ? '<button type="button" class="btn btn-ghost btn-sm rl-toast-act">去日志</button>' : "")
      + "</div>"
      + '<button type="button" class="btn-close btn-close-white rl-toast-x" data-bs-dismiss="toast" aria-label="关闭"></button>'
      + "</div>";
    box.appendChild(el);
    if (LANG === "en") i18nLocalize(el);
    el.addEventListener("hidden.bs.toast", function () { el.remove(); });
    var act = el.querySelector(".rl-toast-act");
    if (act) act.addEventListener("click", function () {
      bootstrap.Toast.getOrCreateInstance(el).hide();
      searchLogs(trace);
    });
    bootstrap.Toast.getOrCreateInstance(el, { delay: trace ? 8000 : 3200 }).show();
  }
  // 弹窗基于 Bootstrap Modal：自带遮罩、焦点圈定、Esc 关闭与滚动锁定。
  function showModal(title, bodyHTML, actionsHTML, dialogClass) {
    var dlg = document.querySelector("#modal .modal-dialog");
    if (dlg) dlg.className = "modal-dialog modal-dialog-centered" + (dialogClass ? " " + dialogClass : "");
    $("#modalTitle").textContent = title;
    $("#modalBody").innerHTML = bodyHTML;
    $("#modalFoot").innerHTML = actionsHTML || '<button class="btn btn-ghost" data-bs-dismiss="modal">关闭</button>';
    if (LANG === "en") i18nLocalize($("#modal"));
    bootstrap.Modal.getOrCreateInstance($("#modal")).show();
  }
  function closeModal() {
    var inst = bootstrap.Modal.getInstance($("#modal"));
    if (inst) inst.hide();
  }
  // 危险操作确认：统一走 Bootstrap Modal，替代原生 confirm，保证样式、遮罩与可访问性一致。
  function confirmDialog(title, message, confirmLabel, onConfirm, onCancel) {
    showModal(title,
      '<p class="rl-confirm-msg" style="white-space:pre-wrap">' + esc(message) + "</p>",
      '<button class="btn btn-ghost" data-bs-dismiss="modal">取消</button>'
      + '<button class="btn btn-danger" id="rl_confirm_ok">' + esc(confirmLabel || "确认") + "</button>");
    var settled = false;
    var ok = $("#rl_confirm_ok");
    if (ok) ok.addEventListener("click", function () {
      settled = true;
      closeModal();
      if (typeof onConfirm === "function") onConfirm();
    });
    if (typeof onCancel === "function") {
      var modal = $("#modal");
      if (modal) {
        var onHidden = function () {
          modal.removeEventListener("hidden.bs.modal", onHidden);
          if (!settled) onCancel();
        };
        modal.addEventListener("hidden.bs.modal", onHidden);
      }
    }
  }
  function api(url, opts) {
    opts = opts || {};
    var init = { method: opts.method || "GET", credentials: "same-origin", headers: {} };
    if (opts.form) {
      init.headers["Content-Type"] = "application/x-www-form-urlencoded";
      init.body = new URLSearchParams(opts.form).toString();
    } else if (opts.body) {
      init.body = opts.body;
    }
    // 统一超时，避免后端卡死时请求永久悬挂、按钮一直处于加载态。
    var timer = null, ctrl = null;
    if (typeof AbortController !== "undefined") {
      ctrl = new AbortController();
      init.signal = ctrl.signal;
      timer = setTimeout(function () { ctrl.abort(); }, opts.timeout || 30000);
    }
    var clearTimer = function () { if (timer) { clearTimeout(timer); timer = null; } };
    return fetch(url, init).then(function (r) {
      return r.text().then(function (raw) {
        var data;
        try { data = raw ? JSON.parse(raw) : {}; } catch (e) { data = { code: r.status, msg: "服务返回了无法解析的响应" }; }
        if (r.status === 401 || data.code === 401) {
          if (location.pathname.indexOf("login.html") < 0) location.href = "login.html";
          return { code: 401, msg: "登录已过期，请重新登录" };
        }
        if (r.status === 403 && (!data.code || data.code === 200)) data.code = 403;
        if (!data.code && !r.ok) data.code = r.status;
        // 错误响应附带短追踪号，方便在运行日志中按 trace 定位整体链路。
        if (data && data.code !== 200 && data.trace_id) {
          var shortTrace = "（追踪 " + String(data.trace_id).slice(0, 8) + "）";
          if (data.msg) data.msg += shortTrace;
          else if (data.message) data.message += shortTrace;
        }
        return data;
      });
    }).catch(function (err) {
      var timeout = !!(err && err.name === "AbortError");
      if (!opts.silent) toast(timeout ? "请求超时，请稍后重试" : "网络请求失败，请检查服务状态后重试", "err");
      return { code: timeout ? 408 : 0, msg: timeout ? "请求超时" : "网络请求失败" };
    }).then(function (v) { clearTimer(); return v; });
  }
  function badge(el, good, label) {
    el.className = "badge " + (good ? "badge-ok" : "badge-off");
    el.textContent = label + (good ? "" : "");
  }
  function statusChip(ok, yes, no) {
    return '<span class="chip ' + (ok ? "chip-success" : "chip-danger") + '">' + esc(ok ? yes : no) + "</span>";
  }
