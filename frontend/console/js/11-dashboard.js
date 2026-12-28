/* 11-dashboard.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 工作台 ---------- */
  function renderHome() {
    var cont = $("#view-home");
    cont.innerHTML = '<div class="page-head"><div><span class="eyebrow">OVERVIEW / 01</span><h2>工作台</h2><p>即应接入与任务调度实时总览</p></div><div class="spacer"></div><button class="btn btn-ghost btn-sm" data-rl-act="refreshHome">刷新</button></div>'
      + '<div class="stat-strip">'
      + statCard("今日收", "-", "g-1", "inbox", "chat")
      + statCard("今日发", "-", "g-2", "send", "chat")
      + statCard("会话", "-", "g-3", "users", "chat")
      + statCard("运行时长", "-", "g-4", "clock", "observe")
      + statCard("功能", "-", "g-1", "zap", "features")
      + statCard("定时", "-", "g-2", "repeat", "cron")
      + statCard("任务", "-", "g-3", "list", "tasks")
      + statCard("插件", "-", "g-5", "layers", "scripts")
      + "</div>"
      + '<div class="grid grid-2 mt-16">'
      + '<div class="panel"><div class="panel-head"><h3>接入状态</h3><span class="hint"><a href="#" ' + rlActAttr("go", ["connect"]) + '>connect →</a></span></div><div class="panel-body" id="hcState"></div></div>'
      + '<div class="panel"><div class="panel-head"><h3>快捷入口</h3><span class="hint">7 个常用动作</span></div><div class="panel-body">'
      + quick("chat", "消息收发", "会话列表与发送", "message", "01")
      + quick("scripts", "插件", "安装与调试插件", "puzzle", "02")
      + quick("cron", "定时任务", "创建定时调度", "clock", "03")
      + quick("tasks", "任务队列", "执行记录与重试", "list", "04")
      + quick("features", "功能管理", "启停、配置与试跑功能", "zap", "05")
      + quick("agent", "Agent 工作台", "模型配置与按应用覆盖", "robot", "06")
      + quick("pool", "连接池", "应用通道、账号与应用矩阵", "link", "07")
        + "</div></div>"
        + "</div>"
      + '<div class="panel mt-16"><div class="panel-head"><h3>接入检查</h3><span class="hint">首次使用按此顺序逐项自检</span></div><div class="panel-body" id="hcReady">' + loadingState() + '</div></div>';
    Relay.refreshHome();
  }

  function statCard(label, val, cls, ik, go) {
    return '<div class="stat-cell"' + (go ? ' style="cursor:pointer" title="点击查看详情" ' + rlActAttr("go", [go]) : "") + '><small>' + label + '<span class="ico ' + cls + '" data-ico="' + ik + '">' + ico(ik) + '</span></small><b id="' + label + '">' + val + "</b></div>";
  }
  function quick(id, name, desc, ik, no) {
    return '<div class="list-item cmd-row" ' + rlActAttr("go", [id]) + '><span class="cmd-no">' + (no || "·") + '</span><div class="cmd-ico" data-ico="' + ik + '">' + ico(ik) + '</div><div class="grow"><div class="name">' + name + '</div><div class="desc">' + desc + '</div></div><div class="actions">→</div></div>';
  }

  // 接入检查清单：把就绪检查前置到首页，并给出可点击的修复入口。
  var READY_LABEL = { ready: "正常", connected: "已连接", configured: "已配置未连接", invalid: "配置有误", missing: "未配置", blocked: "不可用" };
  function readyOK(check) {
    var s = (check && check.status) || "missing";
    return s === "ready" || s === "connected";
  }
  // 多实例分片时把当前副本承担的职责显示在接入页，便于确认应用是否连在该副本上。
  function instanceLine(info) {
    if (!info || !info.id) return "";
    var parts = [];
    parts.push(info.all_apps ? "全部应用" : ("应用分片 " + (info.app_ids || []).length + " 个"));
    parts.push("账号 " + (info.account_enabled ? "启用" : "停用"));
    parts.push("定时 " + (info.cron_enabled ? "启用" : "停用"));
    parts.push("钉钉 " + (info.dingtalk_enabled ? "启用" : "停用"));
    return '<div class="kv"><span class="k">实例职责</span><span class="v"><code>' + esc(info.id) + "</code> · " + esc(parts.join(" · ")) + "</span></div>";
  }
  function readinessPanel(r, opts) {
    opts = opts || {};
    r = r || {};
    var rows = [
      { name: "1. 本地存储", check: r.storage || {}, fix: "" },
      { name: "2. 应用通道", check: r.app || {}, fix: "pool" },
      { name: "3. 账号通道", check: r.account || {}, fix: "connect" },
      { name: "4. 模型 Agent", check: r.agent || {}, fix: "agent" }
    ];
    var bad = 0;
    var html = rows.map(function (row) {
      var ok = readyOK(row.check);
      if (!ok) bad += 1;
      var issues = (row.check.issues || []).filter(function (x) { return x && (x.message || x.hint); });
      var text = issues.length
        ? issues.map(function (x) { return (x.message || "") + (x.hint ? " · " + x.hint : ""); }).join("；")
        : (READY_LABEL[row.check.status] || "未知状态");
      var fixLabel = ok ? "查看" : "去修复";
      var fix = (row.fix && !opts.noFix) ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("go", [row.fix]) + '>' + fixLabel + "</button>" : "";
      return '<div class="conn-state mt-8 ' + (ok ? "on" : "off") + '"><span class="dot ' + (ok ? "on" : "off") + '"></span><div class="grow"><b>' + row.name + '</b><div class="muted" style="font-size:12px">' + esc(text) + '</div></div>' + fix + "</div>";
    }).join("");
    if (opts.onlyIssues && bad === 0) return "";
    return '<div class="hint mb-8">' + (bad === 0 ? "全部就绪，可正常接收与回复消息" : bad + " 项待处理") + "</div>" + html;
  }
  function setReady(r) {
    var box = $("#hcReady");
    if (box) box.innerHTML = readinessPanel(r);
  }

  function refreshHome(silent) {
    api("/jiying/api/overview").then(function (r) {
      if (r.code !== 200) { if (!silent) toast(r.msg || "加载失败", "err"); return; }
      var d = r.data;
      setText("#今日收", d.msg_in); setText("#今日发", d.msg_out); setText("#会话", d.conv_cnt);
      setText("#运行时长", d.uptime); setText("#功能", d.features); setText("#定时", d.crons);
      setText("#任务", d.tasks); setText("#插件", d.plugins);
      syncUptime(d.uptime_seconds);
      setReady(d.readiness);
      var ws = String(d.ws).indexOf("已连接") >= 0;
      var acct = String(d.account).indexOf("已登录") >= 0;
      $("#hcState").innerHTML = '<div class="rl-row"><div class="grow">'
        + '<div class="kv"><span class="k">应用通道</span><span class="v">' + statusChip(ws, "已连接", d.ws) + "</span></div>"
        + '<div class="kv"><span class="k">账号通道</span><span class="v">' + statusChip(acct, d.account, d.account) + "</span></div>"
        + '<div class="kv"><span class="k">应用 ID</span><span class="v"><code>' + esc(d.app_id || "-") + "</code></span></div>"
        + '<div class="kv"><span class="k">服务器时间</span><span class="v">' + esc(d.time) + "</span></div>"
        + '<div class="kv"><span class="k">刷新周期</span><span class="v">10 秒自动刷新</span></div>'
        + "</div></div>";
    }).catch(function () { if (!silent) toast("接口请求失败", "err"); });
  }
  function setText(sel, v) { var el = $(sel); if (el) el.textContent = v; }

  // 运行时长本地 1s 递增：以服务端返回的秒数为基准，避免每秒打接口。
  function syncUptime(sec) {
    if (sec == null || isNaN(sec)) return;
    state.baseUptime = Number(sec);
    state.uptimeAt = Date.now();
    startUptimeTick();
  }
  function uptimeSeconds() {
    if (state.baseUptime == null) return null;
    return state.baseUptime + Math.floor((Date.now() - state.uptimeAt) / 1000);
  }
  function startUptimeTick() {
    if (state.uptimeTimer) return;
    state.uptimeTimer = setInterval(function () {
      var s = uptimeSeconds();
      if (s == null) return;
      setText("#运行时长", fmtDur(s));
      var tiles = $$("#observeTiles .tile");
      if (tiles[1]) {
        var v = tiles[1].querySelector(".t-val");
        if (v) v.textContent = fmtDur(s);
      }
    }, 1000);
  }
