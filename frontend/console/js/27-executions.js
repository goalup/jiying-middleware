/* 27-executions.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 执行记录 ---------- */
  function renderExecutions() {
    var cont = $("#view-executions");
    var f = state.execFilter || (state.execFilter = { kind: "", status: "", name: "" });
    cont.innerHTML = '<div class="page-head"><div><h2>执行记录</h2><p>定时任务与手动触发的执行结果、耗时和追踪号</p></div><div class="spacer"></div>'
      + '<select class="select" id="execKind" style="width:120px" title="按类型筛选"><option value="">全部类型</option><option value="cron">定时</option><option value="manual">手动</option><option value="flow">流程</option></select>'
      + '<select class="select" id="execStatus" style="width:120px" title="按状态筛选"><option value="">全部状态</option><option value="success">成功</option><option value="failed">失败</option><option value="running">执行中</option><option value="skipped">跳过</option></select>'
      + '<input class="input" id="execName" placeholder="筛选名称 / 命令" style="width:190px">'
      + '<button class="btn btn-ghost btn-sm" data-rl-act="loadExecutions" data-rl-args="[false]">刷新</button></div>'
      + '<div class="panel"><div class="table-wrap"><table class="table align-middle"><thead><tr><th class="nowrap" style="width:150px">开始时间</th><th class="nowrap" style="width:80px">类型</th><th style="width:170px">名称</th><th class="nowrap" style="width:88px">状态</th><th class="nowrap" style="width:88px">耗时</th><th>摘要</th></tr></thead><tbody id="execList"><tr><td colspan="6">' + loadingState() + '</td></tr></tbody></table></div></div>'
      + '<div class="muted" id="execMeta" style="margin-top:8px;font-size:12px"></div>';
    var k = $("#execKind"), st = $("#execStatus"), nm = $("#execName");
    if (k) k.value = f.kind;
    if (st) st.value = f.status;
    if (nm) nm.value = f.name;
    function sync() {
      state.execFilter = { kind: k.value, status: st.value, name: nm.value.trim() };
      loadExecutions(false);
    }
    if (k) k.addEventListener("change", sync);
    if (st) st.addEventListener("change", sync);
    if (nm) nm.addEventListener("keydown", function (e) { if (e.key === "Enter") sync(); });
    loadExecutions(false);
  }
  function loadExecutions(silent) {
    var f = state.execFilter || {};
    var qs = "?limit=200&kind=" + encodeURIComponent(f.kind || "") + "&status=" + encodeURIComponent(f.status || "") + "&name=" + encodeURIComponent(f.name || "");
    api("/jiying/api/executions" + qs).then(function (r) {
      var box = $("#execList");
      if (!box) return;
      if (r.code !== 200) {
        state.executions = [];
        state.executionsErr = r.msg || r.message || "请稍后重试。";
        tableError(box, 6, "activity", r.code === 403 ? "权限不足" : "执行记录加载失败", state.executionsErr, function () { state.executionsErr = ""; loadExecutions(false); });
        setExecMeta(0);
        return;
      }
      state.executionsErr = "";
      state.executions = r.data || [];
      paintExecutions();
    }).catch(function () {
      var box = $("#execList");
      if (!box) return;
      state.executions = [];
      state.executionsErr = "网络异常，请稍后重试。";
      tableError(box, 6, "activity", "执行记录加载失败", state.executionsErr, function () { state.executionsErr = ""; loadExecutions(false); });
      setExecMeta(0);
    });
  }
  var EXEC_KIND = { cron: "定时", manual: "手动", flow: "流程" };
  var EXEC_STATUS = {
    success: '<span class="badge badge-ok">成功</span>',
    failed: '<span class="badge badge-err">失败</span>',
    timeout: '<span class="badge badge-err">超时</span>',
    running: '<span class="badge badge-run">执行中</span>',
    skipped: '<span class="badge badge-off">跳过</span>'
  };
  function paintExecutions() {
    var box = $("#execList");
    if (!box || state.executionsErr) return;
    var list = state.executions || [];
    if (!list.length) {
      box.innerHTML = '<tr><td colspan="6">' + emptyState("activity", "暂无执行记录", "定时任务执行或手动触发后会在这里留下结果。") + "</td></tr>";
      setExecMeta(0);
      return;
    }
    box.innerHTML = list.map(function (e) {
      var id = String(e.id || "");
      var detail = String(e.detail || e.error || "").replace(/\s+/g, " ");
      var dur = Number(e.duration_ms || 0);
      var durText = dur >= 1000 ? (dur / 1000).toFixed(1) + " s" : (dur ? dur + " ms" : "-");
      return '<tr class="exec-row" data-exec-id="' + esc(id) + '"><td class="mono nowrap">' + esc(e.started_at || "-") + "</td>"
        + '<td class="nowrap">' + esc(EXEC_KIND[e.kind] || e.kind || "-") + "</td>"
        + '<td class="clip" title="' + esc(e.name || "") + '">' + esc(e.name || "-") + "</td>"
        + '<td class="nowrap">' + (EXEC_STATUS[e.status] || '<span class="badge badge-off">' + esc(e.status || "-") + "</span>") + "</td>"
        + '<td class="mono nowrap">' + esc(durText) + "</td>"
        + '<td class="muted"><div class="clamp2" title="' + esc(detail) + '">' + esc(detail || "-") + "</div></td></tr>";
    }).join("");
    $$(".exec-row", box).forEach(function (tr) {
      tr.addEventListener("click", function () { executionDetail(tr.getAttribute("data-exec-id")); });
    });
    setExecMeta(list.length);
  }
  function setExecMeta(n) {
    var el = $("#execMeta");
    if (el) el.textContent = n ? "共 " + n + " 条（最多保留 500 条）" : "";
  }
  function executionDetail(id) {
    var e = (state.executions || []).filter(function (x) { return String(x.id) === String(id); })[0];
    if (!e) return;
    var rows = [
      ["记录 ID", e.id],
      ["类型", EXEC_KIND[e.kind] || e.kind || "-"],
      ["名称", e.name || "-"],
      ["命令", e.command || "-"],
      ["状态", e.status || "-"],
      ["开始", e.started_at || "-"],
      ["结束", e.finished_at || "-"],
      ["耗时", e.duration_ms ? e.duration_ms + " ms" : "-"],
      ["执行者", e.owner || "-"],
      ["追踪号", e.trace_id || "-"],
      ["摘要", e.detail || "-"],
      ["错误", e.error || "-"]
    ];
    var html = '<table class="table table-sm align-middle" style="margin:0"><tbody>'
      + rows.map(function (kv) { return '<tr><th class="nowrap" style="width:96px">' + esc(kv[0]) + '</th><td class="mono" style="word-break:break-all">' + esc(String(kv[1] == null ? "" : kv[1])) + "</td></tr>"; }).join("")
      + "</tbody></table>";
    var actions = '<button class="btn btn-ghost" data-bs-dismiss="modal">关闭</button>';
    if (e.trace_id) actions += '<button class="btn btn-ghost" id="exec_logs">在日志中查找</button>';
    if (e.kind === "cron" && roleAllowed("ops")) actions += '<button class="btn btn-primary" id="exec_rerun">再次执行</button>';
    if (e.kind === "cron") actions += '<button class="btn btn-ghost" id="exec_goto_cron">定时任务</button>';
    showModal("执行详情", html, actions);
    var btn = $("#exec_logs");
    if (btn) btn.addEventListener("click", function () { closeModal(); searchLogs(e.trace_id); });
    var goto = $("#exec_goto_cron");
    if (goto) goto.addEventListener("click", function () { closeModal(); switchView("cron"); });
    var rerun = $("#exec_rerun");
    if (rerun) rerun.addEventListener("click", function () {
      rerun.disabled = true; rerun.textContent = "查找定时…";
      function restore() { rerun.disabled = false; rerun.textContent = "再次执行"; }
      api("/jiying/api/crons").then(function (r) {
        if (r.code !== 200) { restore(); toast(r.msg || r.message || "读取定时任务失败", "err"); return; }
        var cron = (r.data || []).filter(function (c) { return String(c.name || "") === String(e.name || ""); })[0];
        if (!cron) { restore(); toast("未找到同名定时任务，可能已删除或改名", "err"); return; }
        api("/jiying/api/cron/run", { method: "POST", form: { id: cron.id } }).then(function (res) {
          if (res.code === 200) {
            closeModal();
            toast("已触发定时任务，稍后刷新查看结果", "ok");
            setTimeout(function () { loadExecutions(true); }, 1200);
          } else { restore(); toast(res.msg || "触发失败", "err"); }
        });
      }).catch(function () { restore(); });
    });
  }
  function gotoExecutions(name) {
    state.execFilter = { kind: "", status: "", name: name || "" };
    switchView("executions");
  }
