/* 35-audit.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 审计日志 ---------- */
  function renderAudit() {
    var cont = $("#view-audit");
    cont.innerHTML = '<div class="page-head"><div><h2>审计日志</h2><p>敏感操作留痕：操作者、动作、目标与结果</p></div><div class="spacer"></div>'
      + '<input class="input" id="auditFilter" placeholder="筛选操作者 / 动作 / 目标 / 详情" style="width:240px">'
      + '<div class="audit-export-actions" style="display:flex;gap:6px;flex-wrap:wrap">'
      + '<button class="btn btn-ghost btn-sm" id="auditExportCsv" aria-label="导出 CSV">导出 CSV</button>'
      + '<button class="btn btn-ghost btn-sm" id="auditExportJson" aria-label="导出 JSON">导出 JSON</button>'
      + '</div>'
      + '<button class="btn btn-ghost btn-sm" onclick="Relay.loadAudit()">刷新</button></div>'
      + '<div class="panel"><div class="table-wrap"><table class="table align-middle"><thead><tr><th class="nowrap" style="width:150px">时间</th><th class="nowrap" style="width:110px">操作者</th><th class="nowrap" style="width:120px">应用</th><th class="nowrap" style="width:130px">动作</th><th style="width:150px">目标</th><th>详情</th><th class="nowrap" style="width:130px">结果</th></tr></thead><tbody id="auditList"><tr><td colspan="7">' + loadingState() + '</td></tr></tbody></table></div></div>'
      + '<div class="muted" id="auditMeta" style="margin-top:8px;font-size:12px"></div>';
    $("#auditFilter").addEventListener("input", paintAudit);
    $("#auditExportCsv").addEventListener("click", function () { exportAudit("csv"); });
    $("#auditExportJson").addEventListener("click", function () { exportAudit("json"); });
    Relay.loadAudit();
  }
  function loadAudit() {
    api("/jiying/api/audit?limit=100").then(function (r) {
      var box = $("#auditList");
      if (!box) return;
      if (r.code !== 200) {
        state.auditRows = [];
        state.auditErr = r.msg || r.message || "请稍后重试。";
        tableError(box, 7, "shield", r.code === 403 ? "权限不足" : "审计日志加载失败", state.auditErr, function () { state.auditErr = ""; loadAudit(); });
        setAuditMeta(0, 0);
        return;
      }
      state.auditErr = "";
      var list = r.data ? r.data : [];
      state.auditRows = list.slice().reverse();
      paintAudit();
    }).catch(function () {
      var box = $("#auditList");
      if (!box) return;
      state.auditRows = [];
      state.auditErr = "网络异常，请稍后重试。";
      tableError(box, 7, "shield", "审计日志加载失败", state.auditErr, function () { state.auditErr = ""; loadAudit(); });
      setAuditMeta(0, 0);
    });
  }
  // 审计行与筛选逻辑同时服务于渲染和导出，集中一处避免两处过滤条件漂移。
  function filteredAudit(rows) {
    var kw = (($("#auditFilter") || {}).value || "").trim().toLowerCase();
    if (!kw) return rows;
    return rows.filter(function (a) {
      return [a.app_id, a.actor, a.action, a.target, a.detail, a.result].some(function (v) { return String(v || "").toLowerCase().indexOf(kw) >= 0; });
    });
  }
  function paintAudit() {
    var box = $("#auditList");
    if (!box) return;
    if (state.auditErr) return;
    var rows = state.auditRows || [];
    if (!rows.length) { box.innerHTML = '<tr><td colspan="7">' + emptyState("shield", "暂无审计记录", "敏感操作（接入、插件、角色等）会在这里留痕。") + "</td></tr>"; setAuditMeta(0, 0); return; }
    var kw = (($("#auditFilter") || {}).value || "").trim().toLowerCase();
    var shown = filteredAudit(rows);
    box.innerHTML = shown.map(function (a) {
      var ok = auditOK(a.result);
      return '<tr><td class="mono nowrap">' + esc(fmtTime(a.time)) + '</td><td class="nowrap">' + esc(a.actor) + '</td><td class="mono nowrap">' + esc(a.app_id || "-") + '</td><td class="mono nowrap">' + esc(a.action) + '</td><td class="mono clip" title="' + esc(a.target) + '">' + esc(a.target) + '</td><td>' + esc(a.detail) + '</td><td class="nowrap">' + (ok ? '<span class="badge badge-ok">成功</span>' : '<span class="badge badge-err">失败</span>') + ' <button class="btn btn-ghost btn-sm" title="在运行日志中查找" onclick="Relay.searchLogs(' + jsArg(a.action) + ')"><i class="bi bi-search"></i></button></td></tr>';
    }).join("") || '<tr><td colspan="7"><div class="empty">没有匹配「' + esc(kw) + '」的记录</div></td></tr>';
    setAuditMeta(shown.length, rows.length);
  }
  function auditExportFilename(disposition, format) {
    var match = String(disposition || "").match(/filename="?([^";]+)"?/i);
    return match && match[1] ? match[1] : "jiying-audit." + format;
  }
  function exportAudit(format) {
    if (state.auditExporting) return;
    state.auditExporting = true;
    var buttons = [$("#auditExportCsv"), $("#auditExportJson")];
    buttons.forEach(function (btn) { if (btn) btn.disabled = true; });
    var url = "/jiying/api/audit/export?format=" + encodeURIComponent(format);
    fetch(url, { credentials: "same-origin" }).then(function (resp) {
      return resp.blob().then(function (blob) {
        var type = String(resp.headers.get("Content-Type") || "").toLowerCase();
        if (type.indexOf("application/json") >= 0) {
          return blob.text().then(function (raw) {
            var data = {};
            try { data = raw ? JSON.parse(raw) : {}; } catch (e) { data = {}; }
            if (!resp.ok || (data.code != null && Number(data.code) !== 200)) throw new Error(data.message || data.msg || "审计导出失败");
            if (format === "json") {
              downloadBlob(new Blob([raw], { type: "application/json;charset=utf-8" }), auditExportFilename(resp.headers.get("Content-Disposition"), format));
            }
          });
        }
        if (!resp.ok) throw new Error("审计导出失败");
        downloadBlob(blob, auditExportFilename(resp.headers.get("Content-Disposition"), format));
      });
    }).catch(function (err) {
      toast((err && err.message) || "审计导出失败", "err");
    }).finally(function () {
      state.auditExporting = false;
      buttons.forEach(function (btn) { if (btn) btn.disabled = false; });
    });
  }
  function setAuditMeta(shown, total) {
    var el = $("#auditMeta");
    if (!el) return;
    el.textContent = total ? (shown === total ? "共 " + total + " 条" : "匹配 " + shown + " / " + total + " 条（最近 100 条）") : "";
  }
  // 审计结果除「失败:」外还有「拒绝:」「执行超时」等表述，需一并判定为非成功。
  var AUDIT_FAIL_MARKERS = ["失败", "拒绝", "超时", "错误", "异常", "无效", "未授权"];
  function auditOK(result) {
    var s = String(result || "");
    return !AUDIT_FAIL_MARKERS.some(function (m) { return s.indexOf(m) >= 0; });
  }
