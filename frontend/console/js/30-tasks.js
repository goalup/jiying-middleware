/* 30-tasks.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 任务队列 ---------- */
  function renderTasks() {
    var cont = $("#view-tasks");
    cont.innerHTML = '<div class="page-head"><div><h2>任务队列</h2><p>功能执行记录与状态</p></div><div class="spacer"></div>'
      + '<select class="select" id="taskStatus" style="width:140px" title="按状态筛选"><option value="">全部状态</option><option value="failed">失败 / 超时</option><option value="dead_letter">死信</option><option value="retrying">重试中</option><option value="running">执行中</option><option value="pending">排队中</option><option value="waiting">待确认</option><option value="done">完成</option><option value="canceled">已取消</option></select>'
      + '<label class="muted nowrap" style="font-size:12px;display:inline-flex;align-items:center;gap:6px"><input type="checkbox" id="taskSilent"> 含 Agent 调用</label>'
      + '<input class="input" id="taskFilter" placeholder="筛选功能 / 会话 / 结果" style="width:200px">'
      + '<button class="btn btn-ghost btn-sm" data-rl-act="loadTasks">刷新</button></div>'
      + '<div class="panel"><div class="table-wrap"><table class="table align-middle"><thead><tr><th style="width:128px">ID</th><th class="nowrap" style="width:88px">功能</th><th style="width:120px">会话</th><th class="nowrap" style="width:88px">状态</th><th>结果</th><th class="nowrap text-right" style="width:120px">操作</th></tr></thead><tbody id="taskList"><tr><td colspan="6">' + loadingState() + '</td></tr></tbody></table></div></div>'
      + '<div class="muted" id="taskMeta" style="margin-top:8px;font-size:12px"></div>';
    $("#taskStatus").addEventListener("change", paintTasks);
    $("#taskFilter").addEventListener("input", paintTasks);
    $("#taskSilent").addEventListener("change", loadTasks);
    Relay.loadTasks();
  }
  // 状态筛选把 timeout 归入「失败」，与徽标语义一致。
  var TASK_STATUS_GROUP = { failed: ["failed", "timeout"], pending: ["queued", "pending"], done: ["succeeded", "done"], waiting: ["waiting", "waiting_confirmation"] };
  function taskMatchStatus(t, want) {
    if (!want) return true;
    return (TASK_STATUS_GROUP[want] || [want]).indexOf(String(t.status)) >= 0;
  }
  function loadTasks() {
    var withSilent = !!($("#taskSilent") && $("#taskSilent").checked);
    var silentReq = withSilent ? api("/jiying/api/tasks?silent=1&limit=50") : Promise.resolve(null);
    Promise.all([api("/jiying/api/tasks"), silentReq]).then(function (res) {
      var r = res[0], sr = res[1];
      var box = $("#taskList");
      if (!box) return;
      if (r.code !== 200) {
        state.tasks = [];
        state.silentTasks = [];
        state.tasksErr = r.msg || r.message || "请稍后重试。";
        tableError(box, 6, "list", r.code === 403 ? "权限不足" : "任务列表加载失败", state.tasksErr, function () { state.tasksErr = ""; loadTasks(); });
        setTaskMeta(0, 0);
        return;
      }
      state.tasksErr = "";
      state.tasks = r.data ? r.data : [];
      state.silentTasks = (sr && sr.code === 200 && sr.data) ? sr.data : [];
      paintTasks();
    }).catch(function () {
      var box = $("#taskList");
      if (!box) return;
      state.tasks = [];
      state.silentTasks = [];
      state.tasksErr = "网络异常，请稍后重试。";
      tableError(box, 6, "list", "任务列表加载失败", state.tasksErr, function () { state.tasksErr = ""; loadTasks(); });
      setTaskMeta(0, 0);
    });
  }
  function paintTasks() {
    var box = $("#taskList");
    if (!box) return;
    if (state.tasksErr) return;
    var all = (state.tasks || []).concat(state.silentTasks || []);
    all.sort(function (a, b) { return String(b.created_at || "").localeCompare(String(a.created_at || "")); });
    if (!all.length) { box.innerHTML = '<tr><td colspan="6">' + emptyState("list", "暂无任务", "功能执行后会在这里留下记录。") + "</td></tr>"; setTaskMeta(0, 0); return; }
    var want = (($("#taskStatus") || {}).value || "");
    var kw = (($("#taskFilter") || {}).value || "").trim().toLowerCase();
    var shown = all.filter(function (t) {
      if (!taskMatchStatus(t, want)) return false;
      if (!kw) return true;
      return [t.feature, t.conversation_id, t.result, t.error, t.error_code, t.id].some(function (v) { return String(v || "").toLowerCase().indexOf(kw) >= 0; });
    });
    box.innerHTML = shown.map(function (t) {
        var stb = { done: '<span class="badge badge-ok">完成</span>', succeeded: '<span class="badge badge-ok">完成</span>', running: '<span class="badge badge-run">执行中</span>', pending: '<span class="badge badge-warn">排队中</span>', queued: '<span class="badge badge-warn">排队中</span>', retrying: '<span class="badge badge-warn">重试中</span>', waiting: '<span class="badge badge-warn">待确认</span>', waiting_confirmation: '<span class="badge badge-warn">待确认</span>', failed: '<span class="badge badge-err">失败</span>', timeout: '<span class="badge badge-err">超时</span>', dead_letter: '<span class="badge badge-err">死信</span>', canceled: '<span class="badge badge-off">已取消</span>' }[t.status] || '<span class="badge badge-off">' + esc(t.status) + "</span>";
        var tid = String(t.id || "-");
        var cid = String(t.conversation_id || "");
        var res = String(t.result || t.error || "");
        var isAgent = !!t.silent;
        var featureCell = esc(t.feature) + (isAgent ? ' <span class="badge badge-run" title="Agent 工具调用">Agent</span>' : "");
        var canCancel = t.status === "queued" || t.status === "pending" || t.status === "retrying" || t.status === "running";
        var canRetry = t.status === "failed" || t.status === "timeout" || t.status === "dead_letter";
        var actions = isAgent
          ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("taskDetail", [tid]) + '>详情</button>'
          : (canCancel ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("cancelTask", [tid]) + '>取消任务</button> ' : "")
            + (canRetry ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("retryTask", [tid]) + '>重试</button> ' : "")
            + '<button class="btn btn-outline-danger btn-sm" ' + rlActAttr("delTask", [tid]) + '>删除</button>';
        return '<tr><td class="mono clip" title="' + esc(tid) + '"><a href="#" ' + rlActAttr("taskDetail", [tid]) + '>' + esc(shortID(tid)) + "</a></td>"
          + '<td class="nowrap">' + featureCell + "</td>"
          + '<td class="mono clip" title="' + esc(cid) + '">' + esc(cid ? shortID(cid) : "-") + "</td>"
          + '<td class="nowrap">' + stb + "</td>"
          + '<td class="muted"><div class="clamp2" title="' + esc(res) + '">' + esc(res) + "</div><small class=\"muted\">" + esc(t.error_code || "") + (t.attempt ? " · " + esc(t.attempt + "/" + (t.max_retries || 0)) : "") + (t.duration_ms ? " · " + esc(String(t.duration_ms)) + " ms" : "") + "</small></td>"
          + '<td class="text-right nowrap">' + actions + "</td></tr>";
      }).join("") || '<tr><td colspan="6"><div class="empty">没有符合筛选条件的任务</div></td></tr>';
    setTaskMeta(shown.length, all.length);
  }
  function setTaskMeta(shown, total) {
    var el = $("#taskMeta");
    if (!el) return;
    if (!total) { el.textContent = ""; return; }
    // 接口默认只取最近 100 条，筛选范围受此限制，需在计数里说明。
    var scope = total >= 100 ? "（最近 100 条）" : "";
    el.textContent = shown === total ? "共 " + total + " 条" + scope : "匹配 " + shown + " / " + total + " 条" + scope;
  }
  function retryTask(id) { api("/jiying/api/task/retry", { method: "POST", form: { id: id } }).then(function (r) { toast(r.code === 200 ? "已重试" : r.msg, r.code === 200 ? "ok" : "err"); loadTasks(); }); }
  function cancelTask(id) { api("/jiying/api/tasks/cancel", { method: "POST", form: { id: id } }).then(function (r) { toast(r.code === 200 ? "已取消任务" : r.msg, r.code === 200 ? "ok" : "err"); loadTasks(); }); }
  function taskDetail(id) {
    var t = (state.tasks || []).concat(state.silentTasks || []).filter(function (x) { return String(x.id) === String(id); })[0];
    if (!t) { toast("任务已不在列表中，请刷新", "err"); return; }
    var rows = [
      ["任务 ID", t.id],
      ["功能", t.feature],
      ["状态", t.status],
      ["会话", t.conversation_id || "-"],
      ["用户", t.user_id || "-"],
      ["创建时间", fmtTime(t.created_at)],
      ["开始时间", fmtTime(t.started_at)],
      ["结束时间", fmtTime(t.finished_at)],
      ["取消时间", fmtTime(t.canceled_at)],
      ["耗时", t.duration_ms ? t.duration_ms + " ms" : "-"],
      ["重试次数", t.retry_count == null ? "-" : String(t.retry_count)],
      ["尝试次数", (t.attempt == null ? 0 : t.attempt) + " / " + (t.max_retries == null ? 0 : t.max_retries)],
      ["下次重试", fmtTime(t.next_retry_at)],
      ["错误码", t.error_code || "-"],
      ["错误", t.error || "-"],
      ["结果", t.result || "-"]
    ];
    var html = '<table class="table table-sm align-middle" style="margin:0"><tbody>'
      + rows.map(function (kv) { return '<tr><th class="nowrap" style="width:110px">' + esc(kv[0]) + '</th><td class="mono" style="word-break:break-all">' + esc(String(kv[1])) + "</td></tr>"; }).join("")
      + "</tbody></table>";
    if (t.silent) html += '<p class="hint" style="margin:8px 0 0">Agent 静默任务仅保留最近 50 条用于排查，不进入持久任务队列，因此不支持取消、重试和删除。</p>';
    var kw = String(t.id || t.feature || "").slice(0, 12);
    showModal("任务详情",
      html,
      '<button class="btn btn-ghost" data-bs-dismiss="modal">关闭</button>'
      + '<button class="btn btn-primary" id="rl_task_logs">在日志中查找</button>');
    var btn = $("#rl_task_logs");
    if (btn) btn.addEventListener("click", function () { closeModal(); searchLogs(kw); });
  }
  function delTask(id) {
    confirmDialog("删除任务", "确认删除任务？", "删除", function () {
      api("/jiying/api/task/delete", { method: "POST", form: { id: id } }).then(function (r) { toast(r.code === 200 ? "已删除" : r.msg, r.code === 200 ? "ok" : "err"); loadTasks(); });
    });
  }
