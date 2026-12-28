/* 39-startup.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 启动 ---------- */
  /* ---------- 吉祥物挂件 ---------- */
  // 素材为 18 帧交付动画 + 8 方向像素切片。
  // 默认开启，关闭后只留一个可恢复的小标签；偏好写入本机，不经过服务端。
  var MASCOT_KEY = "relay-mascot";
  var MASCOT_BASE = "/assets/mascot/";
  var MASCOT_SLICES = ["front", "front_right", "right", "back_right", "back", "back_left", "left", "front_left"];
  var mascotState = { ready: false, acting: false, timer: null, ws: null, acct: null };
  function mascotEnabled() {
    try { return localStorage.getItem(MASCOT_KEY) !== "0"; } catch (e) { return true; }
  }
  function setMascotEnabled(on) {
    try { localStorage.setItem(MASCOT_KEY, on ? "1" : "0"); } catch (e) { /* 忽略存储失败 */ }
  }
  function mascotT(zh, en) { return LANG === "en" ? en : zh; }
  // 点击挂件时轮换的短句，避免每次都同一句。
  var MASCOT_LINES = [
    ["手机给你，验收一下", "Here you go. Take a look"],
    ["活儿干完了，随时喊我", "All done. Call me anytime"],
    ["消息我盯着，放心", "I'm watching the messages"],
    ["插件装好了，试试看", "Plugins are ready. Try them"],
    ["出错别慌，我在这儿", "Don't panic. I'm here"],
    ["通道畅通，消息不丢", "Channel is clear. No lost messages"],
    ["今天也要顺利交付", "Smooth delivery today"]
  ];
  var mascotLineIndex = 0;
  function mascotNextLine() {
    var line = MASCOT_LINES[mascotLineIndex % MASCOT_LINES.length];
    mascotLineIndex++;
    return mascotT(line[0], line[1]);
  }
  function mascotSlice(dir) {
    var img = $("#duduImg");
    if (!img || !dir || mascotState.acting) return;
    img.src = MASCOT_BASE + "slices/" + dir + ".webp";
  }
  function mascotShow(on) {
    var box = $("#dudu"), restore = $("#duduRestore");
    if (box) box.hidden = !on;
    if (restore) restore.hidden = on;
    setMascotEnabled(on);
    if (on) setTimeout(function () { mascotPlay(mascotT("我在这儿，有事叫我", "Right here if you need me"), 3800); }, 220);
  }
  // 播放交付动画：GIF 重新挂载以从头播放，结束后回到正面静态切片。
  function mascotPlay(text, ms) {
    if (!mascotState.ready || !mascotEnabled()) return;
    var box = $("#dudu"), img = $("#duduImg"), bubble = $("#duduBubble");
    if (!box || !img) return;
    mascotState.acting = true;
    box.classList.add("acting");
    if (bubble) {
      bubble.textContent = text || mascotT("交给我", "On it");
      bubble.hidden = false;
      bubble.classList.remove("pop");
      void bubble.offsetWidth;
      bubble.classList.add("pop");
    }
    img.src = MASCOT_BASE + "dudu-take-phone.gif?t=" + Date.now();
    clearTimeout(mascotState.timer);
    mascotState.timer = setTimeout(function () {
      mascotState.acting = false;
      box.classList.remove("acting");
      img.src = MASCOT_BASE + "slices/front.webp";
      if (bubble) bubble.hidden = true;
    }, ms || 7200);
  }
  function mascotReact(kind, msg) {
    if (!mascotState.ready || kind === "err" || !mascotEnabled()) return;
    var line = mascotT("搞定，交给我", "Done. Leave it to me");
    if (/连接|接入|通道/.test(msg || "")) line = mascotT("通道已接通", "Channel connected");
    else if (/保存|创建|安装|更新|成功/.test(msg || "")) line = mascotT("已经办好了", "All set");
    else if (/删除|停用|撤销/.test(msg || "")) line = mascotT("清理完毕", "Cleaned up");
    mascotPlay(line, 6800);
  }
  function installMascot() {
    if (document.getElementById("dudu")) return;
    var wrap = document.createElement("div");
    wrap.id = "dudu";
    wrap.className = "dudu";
    wrap.setAttribute("data-no-i18n", "");
    wrap.innerHTML = '<div class="dudu-bubble" id="duduBubble" role="status" aria-live="polite" hidden></div>'
      + '<div class="dudu-card">'
      + '<button type="button" class="dudu-stage" id="duduStage" title="' + esc(mascotT("点一下看我表演", "Click for a trick")) + '" aria-label="' + esc(mascotT("点击播放交付动画", "Play the handoff animation")) + '"><img id="duduImg" src="' + MASCOT_BASE + 'slices/front.webp" alt="' + esc(mascotT("吉祥物", "Mascot")) + '" draggable="false"></button>'
      + '<div class="dudu-bar"><span class="dudu-dot" aria-hidden="true"></span>'
      + '<button type="button" class="dudu-x" id="duduClose" title="' + esc(mascotT("关闭挂件", "Hide mascot")) + '" aria-label="' + esc(mascotT("关闭挂件", "Hide mascot")) + '">×</button></div>'
      + '</div>';
    // 挂在侧栏底部而不是 fixed 浮层，避免遮挡消息发送按钮与表格右侧操作区。
    var dock = document.querySelector(".sidebar-foot") || document.body;
    dock.appendChild(wrap);
    var restore = document.createElement("button");
    restore.type = "button";
    restore.id = "duduRestore";
    restore.className = "dudu-restore";
    restore.hidden = true;
    restore.title = mascotT("叫回挂件", "Bring mascot back");
    restore.setAttribute("aria-label", mascotT("显示挂件", "Show mascot"));
    restore.innerHTML = '<img src="' + MASCOT_BASE + 'slices/front.webp" alt="">';
    dock.appendChild(restore);
    mascotState.ready = true;
    var stage = $("#duduStage");
    if (stage) {
      stage.addEventListener("click", function () { mascotPlay(mascotNextLine(), 7200); });
      stage.addEventListener("pointermove", function (e) {
        if (mascotState.acting || window.innerWidth < 760) return;
        var r = stage.getBoundingClientRect();
        var dx = e.clientX - (r.left + r.width / 2);
        var dy = e.clientY - (r.top + r.height / 2);
        var ang = (Math.atan2(dy, dx) * 180 / Math.PI + 360 + 22.5) % 360;
        mascotSlice(MASCOT_SLICES[Math.floor(ang / 45) % 8]);
      });
      stage.addEventListener("pointerleave", function () { mascotSlice("front"); });
    }
    var close = $("#duduClose");
    if (close) close.addEventListener("click", function () { mascotShow(false); });
    restore.addEventListener("click", function () { mascotShow(true); });
    // 预载 8 个方向，鼠标环绕时切换不闪白。
    MASCOT_SLICES.forEach(function (d) { var im = new Image(); im.src = MASCOT_BASE + "slices/" + d + ".webp"; });
    if (!mascotEnabled()) mascotShow(false);
    else {
      wrap.hidden = false;
      restore.hidden = true;
      setTimeout(function () {
        if (location.pathname.indexOf("login.html") >= 0) mascotPlay(mascotT("登录后，活都交给我", "Sign in and leave the work to me"), 7200);
      }, 900);
    }
  }

  function init() {
    installErrorSink();
    installTheme();
    // 语言：读取本机偏好并翻译静态外壳，登录页同样生效。
    LANG = readLang();
    document.documentElement.lang = (LANG === "en") ? "en" : "zh-CN";
    applyStaticI18n();
    refreshLangButtons();
    if (LANG === "en") { i18nStartObserver(); i18nLocalize(document.body); }
    hydrateIcons();
    var lb = $("#langBtn");
    if (lb) lb.addEventListener("click", toggleLang);
    installMascot();
    if (location.pathname.endsWith("/login.html") || location.pathname === "/login.html") return;
    hydrateIcons();
    renderNav();
    var nt = $("#navToggle");
    if (nt) nt.addEventListener("click", toggleNav);
    var nc = $("#navCustomBtn");
    if (nc) nc.addEventListener("click", openNavCustomModal);
    var nb = $("#navBackdrop");
    if (nb) nb.addEventListener("click", closeNav);
    var ncl = $("#navClose");
    if (ncl) ncl.addEventListener("click", closeNav);
    document.addEventListener("keydown", function (e) { if (e.key === "Escape") closeNav(); });
    window.addEventListener("resize", function () { if (!isMobile()) closeNav(); hintScroll(); });
    // 快捷键：“/” 或 Ctrl/Cmd+K 聚焦菜单筛选框（输入框内不拦截）。
    document.addEventListener("keydown", function (e) {
      var slash = e.key === "/" && !e.ctrlKey && !e.metaKey && !e.altKey;
      var cmdK = e.key.toLowerCase() === "k" && (e.ctrlKey || e.metaKey);
      if (!slash && !cmdK) return;
      if (cmdK) e.preventDefault();
      var t = e.target;
      if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable)) return;
      var f = $("#navFilter");
      if (f && !isMobile()) { e.preventDefault(); f.focus(); f.select(); }
    });
    // 表格内容异步载入后再计算一次横向溢出提示
    var content = document.querySelector(".content");
    if (content && window.MutationObserver) {
      new MutationObserver(hintScroll).observe(content, { childList: true, subtree: true });
    }
    var lo = $("#logoutBtn");
    if (lo) lo.addEventListener("click", function () {
      api("/logout", { method: "POST" }).then(function () { location.href = "login.html"; });
    });
    api("/login").then(function (r) {
      if (r.code === 200) {
        $("#userName").textContent = r.data && r.data.user ? r.data.user : "管理员";
      } else {
        if (location.pathname.indexOf("login.html") < 0) location.href = "login.html";
        return;
      }
      applyCachedProfile();
      loadConnectStatus();
      // 顶栏显示当前角色等级，便于用户判断自己可执行的操作范围。
      api("/jiying/api/roles", { silent: true }).then(function (rr) {
        if (rr.code === 200 && rr.data) {
          state.role = rr.data.me || "";
          var el = $("#userRole");
          if (el && ROLE_LABEL[state.role]) el.textContent = "角色 · " + ROLE_LABEL[state.role];
          renderNav();
          var cur = NAV.filter(function (x) { return x.id === state.view; })[0];
          if (cur && !roleAllowed(cur.minRole)) switchView("home");
          else if (state.view === "ai" && !roleAllowed("ops")) renderAI();
        }
      });
      var wanted = savedViewId();
      var target = wanted && NAV.filter(function (x) { return x.id === wanted; })[0];
      switchView(target && roleAllowed(target.minRole) ? wanted : defaultViewId());
      setInterval(function () { loadConnectStatus(); }, 15000);
    }).catch(function () { location.href = "login.html"; });
  }
  var modal = $("#modal");
  if (modal) {
    modal.addEventListener("click", function (e) { if (e.target === this) closeModal(); });
    modal.addEventListener("hide.bs.modal", function (e) {
      var rolesView = $("#view-roles");
      if (rolesView && !rolesView.hidden) clearSecurityView();
      if (keyRevealOpen) {
        e.preventDefault();
        toast("请先复制密钥，再点击「我已保存」", "info");
      }
    });
  }

  window.Relay = {
    go: switchView,
    closeModal: closeModal,
    customizeNav: openNavCustomModal,
    refreshHome: refreshHome,
    pickConv: pickConv,
    editScript: editScript,
    scriptHistory: scriptHistory,
    openNewAgentTool: openNewAgentTool,
    scriptConfig: openScriptConfig,
    editPluginOf: editPluginOf,
    runScript: runScript,
    delScript: delScript,
    runSkill: runSkill,
    viewSkill: viewSkill,
    editSkill: editSkill,
    delSkill: delSkill,
    loadFeatures: loadFeatures,
    setFeature: setFeature,
    runFeature: runFeature,
    delFeature: delFeature,
    featureDetail: featureDetail,
    editScriptApps: editScriptApps,
    toggleCron: toggleCron,
    loadWebhooks: loadWebhooks,
    editWebhook: editWebhook,
    delWebhook: delWebhook,
    signWebhook: signWebhook,
    toggleWebhook: toggleWebhook,
    editCron: editCron,
    delCron: delCron,
    loadExecutions: loadExecutions,
    gotoExecutions: gotoExecutions,
    runCron: runCron,
    checkAccountHealth: checkAccountHealth,
    loadTasks: loadTasks,
    retryTask: retryTask,
    cancelTask: cancelTask,
    delTask: delTask,
    renderConnStatus: renderConnStatus,
    selectAccount: selectAccount,
    removeAccount: removeAccount,
    showAppMatrix: showAppMatrix,
    showAppRolesModal: showAppRolesModal,
    renderDingTalk: renderDingTalk,
    removeMaster: removeMaster,
    deleteRole: deleteRole,
    loadPool: loadPool,
    editApp: editApp,
    delApp: delApp,
    defaultApp: defaultApp,
    loadMarket: loadMarket,
    installPlugin: installPlugin,
    exportPlugin: exportPlugin,
    delPlugin: delPlugin,
    loadAudit: loadAudit,
    loadObserve: loadObserve,
    searchLogs: searchLogs,
    taskDetail: taskDetail,
    auditOK: auditOK
  };
  // 供登录页内联脚本与自测脚本复用。
  window.RelayI18N = {
    t: t,
    lang: function () { return LANG; },
    toggle: toggleLang,
    apply: applyStaticI18n,
    refresh: refreshLangButtons
  };

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
