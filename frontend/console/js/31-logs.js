/* 31-logs.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 运行日志 ---------- */
  var LOG_LEVEL_LABEL = { error: "错误", warn: "警告", info: "信息", debug: "调试", log: "常规" };
  function renderLogs() {
    stopLogAuto();
    var cont = $("#view-logs");
    state.logLevel = state.logLevel || "all";
    state.logPinned = true;
    state.logFromBottom = 0;
    var day = state.logDay || today();
    cont.innerHTML = '<div class="page-head"><div><h2>运行日志</h2><p>按级别、追踪号与关键字检索；点击 trace 可反向筛选整条链路</p></div><div class="spacer"></div>'
      + '<label class="log-auto muted"><input type="checkbox" id="logAuto"> 自动刷新</label>'
      + '<button class="btn btn-ghost btn-sm" id="logExport">导出当前视图</button>'
      + '<button class="btn btn-primary btn-sm" id="logReload">刷新</button></div>'
      + '<div class="panel log-panel">'
      + '<div class="log-toolbar"><div class="log-filters">'
      + '<label class="log-field"><span>日期</span><input class="input" id="logDay" type="date"></label>'
      + '<label class="log-field"><span>行数</span><select class="select" id="logTail"><option>100</option><option>200</option><option selected>500</option><option>1000</option></select></label>'
      + '<label class="log-field log-search"><span>搜索</span><input class="input" id="logFilter" placeholder="关键字 / trace / 路径" spellcheck="false"></label>'
      + '<label class="log-check"><input type="checkbox" id="logWrap"> 自动换行</label>'
      + '</div><div class="log-stats" id="logStats"></div></div>'
      + '<div class="log-vp"><div class="log-viewport" id="logBox" role="log" aria-live="polite" aria-label="运行日志"></div>'
      + '<button type="button" class="log-latest" id="logLatest" hidden>回到底部</button></div>'
      + '<div class="log-foot"><span id="logMeta">加载中…</span><span class="hint">双击日志行可复制 · 点击 trace 可按追踪号筛选</span></div>'
      + '</div>';
    $("#logDay").value = day;
    $("#logReload").addEventListener("click", loadLogs);
    $("#logDay").addEventListener("change", function () { state.logDay = this.value; loadLogs(); });
    $("#logTail").addEventListener("change", loadLogs);
    $("#logExport").addEventListener("click", exportLogs);
    $("#logAuto").addEventListener("change", function () { setLogAuto(this.checked); });
    $("#logWrap").addEventListener("change", function () { setLogWrap(this.checked); });
    try { if (localStorage.getItem("relay-log-wrap") === "1") { $("#logWrap").checked = true; setLogWrap(true); } } catch (e) { /* 忽略存储失败 */ }
    var filter = $("#logFilter"), ft = null;
    filter.addEventListener("input", function () {
      clearTimeout(ft);
      ft = setTimeout(function () { paintLogs(true); }, 120);
    });
    var box = $("#logBox");
    box.addEventListener("scroll", updateLogPinned, { passive: true });
    box.addEventListener("click", function (e) {
      var trace = e.target.closest(".log-trace");
      if (!trace) return;
      e.preventDefault();
      var value = trace.getAttribute("data-trace") || "";
      if (!value) return;
      state.logPending = value;
      filter.value = value;
      paintLogs(true);
    });
    box.addEventListener("dblclick", function (e) {
      if (e.target.closest(".log-trace")) return;
      var row = e.target.closest(".log-row");
      if (!row) return;
      var raw = (state.logShown || [])[Number(row.getAttribute("data-i")) || 0];
      if (raw == null) return;
      copyText(String(raw));
    });
    $("#logLatest").addEventListener("click", function () {
      var b = $("#logBox");
      if (b) b.scrollTop = b.scrollHeight;
      state.logPinned = true;
      updateLogPinned();
    });
    loadLogs();
  }
  function setLogWrap(on) {
    var box = $("#logBox");
    if (box) box.classList.toggle("rl-logbox-wrap", !!on);
    try { localStorage.setItem("relay-log-wrap", on ? "1" : "0"); } catch (e) { /* 忽略存储失败 */ }
  }
  function setLogAuto(on) {
    stopLogAuto();
    if (on) { state.logTimer = setInterval(loadLogs, 5000); loadLogs(); }
  }
  function stopLogAuto() {
    if (state.logTimer) { clearInterval(state.logTimer); state.logTimer = null; }
  }
  function today() {
    var d = new Date();
    return d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-" + String(d.getDate()).padStart(2, "0");
  }
  function fmtClock(d) {
    function p(n) { return String(n).padStart(2, "0"); }
    return p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
  }
  // 后端时间多为 RFC3339（UTC），统一转成本地「YYYY-MM-DD HH:mm:ss」以对齐服务器时间展示；无法解析则原样返回。
  function fmtTime(s) {
    s = String(s == null ? "" : s).trim();
    if (!s) return "-";
    var d = new Date(s);
    if (isNaN(d.getTime())) return s;
    function p(n) { return String(n).padStart(2, "0"); }
    return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
  }
  function loadLogs() {
    var dayEl = $("#logDay");
    if (!dayEl) return;
    var box = $("#logBox");
    if (box) {
      state.logFromBottom = Math.max(0, box.scrollHeight - box.scrollTop - box.clientHeight);
      state.logPinned = state.logFromBottom <= 32;
      box.setAttribute("aria-busy", "true");
    }
    var day = (dayEl.value || today()).replace(/-/g, "");
    state.logDay = dayEl.value || today();
    var tail = $("#logTail").value;
    api("/jiying/api/logs?day=" + day + "&tail=" + tail).then(function (r) {
      var b = $("#logBox");
      if (!b) return;
      b.removeAttribute("aria-busy");
      if (r.code !== 200) {
        state.logLines = [];
        state.logShown = [];
        b.innerHTML = '<div class="log-empty"><b>日志加载失败</b><p>' + esc(r.msg || "请稍后重试。") + '</p><button type="button" class="btn btn-ghost btn-sm" id="logRetry">重试</button></div>';
        var retry = $("#logRetry");
        if (retry) retry.addEventListener("click", loadLogs);
        var meta = $("#logMeta");
        if (meta) meta.textContent = "加载失败";
        renderLogStats({ all: 0, error: 0, warn: 0, info: 0, debug: 0 }, 0);
        return;
      }
      state.logLines = r.data.lines || [];
      if (state.logPending) { var f = $("#logFilter"); if (f) f.value = state.logPending; state.logPending = ""; }
      state.logLoadedAt = fmtClock(new Date());
      paintLogs(false);
    }).catch(function () {
      var b = $("#logBox");
      if (!b) return;
      b.removeAttribute("aria-busy");
      state.logLines = [];
      state.logShown = [];
      b.innerHTML = '<div class="log-empty"><b>日志加载失败</b><p>网络异常，请检查服务状态。</p><button type="button" class="btn btn-ghost btn-sm" id="logRetry">重试</button></div>';
      var retry = $("#logRetry");
      if (retry) retry.addEventListener("click", loadLogs);
      var meta = $("#logMeta");
      if (meta) meta.textContent = "加载失败";
      renderLogStats({ all: 0, error: 0, warn: 0, info: 0, debug: 0 }, 0);
    });
  }
  function searchLogs(kw) {
    state.logPending = String(kw || "");
    if (state.view === "logs") {
      var f = $("#logFilter");
      if (f) f.value = state.logPending;
      state.logPending = "";
      paintLogs(true);
    } else switchView("logs");
  }
  function parseLogLine(raw) {
    var m = String(raw || "").match(/^\[\[\s*([^\]]+?)\s*\]\s*\[\s*([A-Za-z]+)\s*\]\s*\[\s*([^\]]*?)\s*\]\s*([\s\S]*?)\]\s*$/);
    if (!m) {
      var level = /(\bFATAL\b|\bPANIC\b)/.test(raw) ? "fatal" : (/\bERROR\b/.test(raw) ? "error" : (/\bWARN(ING)?\b/.test(raw) ? "warn" : "log"));
      return { raw: true, time: "", clock: "", level: level, src: "", srcFull: "", msg: String(raw || "") };
    }
    var time = m[1].trim();
    var srcFull = m[3].trim();
    return {
      raw: false,
      time: time,
      clock: time.split(/\s+/).pop() || time,
      level: m[2].toLowerCase(),
      src: srcFull.replace(/^.*[\\/]/, "").replace(/\s*:\s*/g, ":"),
      srcFull: srcFull,
      msg: m[4].trim()
    };
  }
  function logLevelCounts(lines) {
    var counts = { error: 0, warn: 0, info: 0, debug: 0, other: 0 };
    lines.forEach(function (l) {
      var lv = parseLogLine(l).level;
      if (lv === "fatal") counts.error++;
      else if (lv === "error") counts.error++;
      else if (lv === "warn" || lv === "warning") counts.warn++;
      else if (lv === "info") counts.info++;
      else if (lv === "debug" || lv === "trace") counts.debug++;
      else counts.other++;
    });
    return counts;
  }
  function renderLogStats(counts, total) {
    var box = $("#logStats");
    if (!box) return;
    var active = state.logLevel || "all";
    var chips = [
      ["all", "全部", total],
      ["issue", "异常", counts.error + counts.warn],
      ["error", "错误", counts.error],
      ["warn", "警告", counts.warn],
      ["info", "信息", counts.info],
      ["debug", "调试", counts.debug]
    ];
    box.innerHTML = chips.map(function (c) {
      return '<button type="button" class="log-chip' + (active === c[0] ? " active" : "") + '" data-level="' + c[0] + '">' + c[1] + ' <b>' + c[2] + "</b></button>";
    }).join("");
    $$(".log-chip", box).forEach(function (b) {
      b.addEventListener("click", function () {
        state.logLevel = b.getAttribute("data-level");
        paintLogs(true);
      });
    });
  }
  function logLevelPass(level, want) {
    if (!want || want === "all") return true;
    var lv = level === "fatal" ? "error" : (level === "warning" ? "warn" : level);
    if (want === "issue") return lv === "error" || lv === "warn";
    return lv === want;
  }
  function logHighlight(text, kw) {
    text = String(text == null ? "" : text);
    if (!kw) return esc(text);
    var low = text.toLowerCase(), needle = kw.toLowerCase(), out = "", pos = 0, idx;
    if (!needle) return esc(text);
    while ((idx = low.indexOf(needle, pos)) >= 0) {
      out += esc(text.slice(pos, idx)) + "<mark>" + esc(text.slice(idx, idx + needle.length)) + "</mark>";
      pos = idx + needle.length;
    }
    return out + esc(text.slice(pos));
  }
  function logTraceHTML(trace, kw) {
    return '<button type="button" class="log-trace" data-trace="' + esc(trace) + '" title="按此追踪号筛选">trace=' + logHighlight(trace, kw) + "</button>";
  }
  function logMessageHTML(msg, kw) {
    var m = msg.match(/^(?:gin access\s+)?(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+(\S+)\s+(\d{3})\s+(\S+)\s+trace=(\S+)\s*$/i);
    if (!m) return logHighlight(msg, kw);
    var code = Number(m[3]);
    var cls = code >= 500 ? "s-err" : code >= 400 ? "s-warn" : code >= 300 ? "s-info" : "s-ok";
    return '<span class="log-method">' + esc(m[1].toUpperCase()) + '</span> <span class="log-path">' + logHighlight(m[2], kw) + '</span> <span class="log-status ' + cls + '">' + esc(m[3]) + '</span> <span class="log-dur">' + esc(m[4]) + "</span> " + logTraceHTML(m[5], kw);
  }
  function logRowHTML(raw, i, kw) {
    var p = parseLogLine(raw);
    if (p.raw) {
      return '<div class="log-row lv-' + esc(p.level) + '" data-i="' + i + '" title="双击复制该行"><span class="log-no">' + (i + 1) + '</span><span class="log-msg">' + logHighlight(p.msg, kw) + "</span></div>";
    }
    var lv = p.level === "warning" ? "warn" : p.level;
    return '<div class="log-row lv-' + esc(lv) + '" data-i="' + i + '" title="双击复制该行">'
      + '<span class="log-no">' + (i + 1) + '</span>'
      + '<span class="log-time" title="' + esc(p.time) + '">' + esc(p.clock) + '</span>'
      + '<span class="log-level">' + esc(p.level.toUpperCase()) + '</span>'
      + '<span class="log-src" title="' + esc(p.srcFull) + '">' + esc(p.src) + '</span>'
      + '<span class="log-msg">' + logMessageHTML(p.msg, kw) + "</span></div>";
  }
  function paintLogs(resetToTop) {
    var box = $("#logBox");
    if (!box) return;
    var kw = (($("#logFilter") || {}).value || "").trim();
    var lower = kw.toLowerCase();
    var base = lower ? state.logLines.filter(function (l) { return String(l).toLowerCase().indexOf(lower) >= 0; }) : state.logLines;
    var counts = logLevelCounts(base);
    renderLogStats({ all: base.length, error: counts.error, warn: counts.warn, info: counts.info, debug: counts.debug }, state.logLines.length);
    var want = state.logLevel || "all";
    var shown = base.filter(function (l) { return logLevelPass(parseLogLine(l).level, want); });
    state.logShown = shown;
    if (!shown.length) {
      box.innerHTML = '<div class="log-empty"><b>' + (state.logLines.length ? "无匹配日志" : "当日暂无日志") + "</b><p>" + esc(state.logLines.length ? "调整级别或关键字后重试。" : "切换日期或刷新后查看。") + "</p></div>";
    } else {
      box.innerHTML = shown.map(function (l, i) { return logRowHTML(l, i, lower); }).join("");
    }
    if (resetToTop) {
      box.scrollTop = 0;
      state.logPinned = false;
    } else if (state.logPinned) {
      box.scrollTop = box.scrollHeight;
    } else {
      box.scrollTop = Math.max(0, box.scrollHeight - box.clientHeight - (state.logFromBottom || 0));
    }
    var meta = $("#logMeta");
    if (meta) {
      var text = kw || want !== "all"
        ? (kw && want !== "all" ? "匹配 " + shown.length + " / 共 " + state.logLines.length + " 行" : (kw ? "匹配 " + shown.length + " / 共 " + state.logLines.length + " 行" : "筛选 " + shown.length + " / 共 " + state.logLines.length + " 行"))
        : "共 " + state.logLines.length + " 行";
      if (state.logLoadedAt) text += " · 最后刷新 " + state.logLoadedAt;
      meta.textContent = text;
    }
    updateLogPinned();
  }
  function updateLogPinned() {
    var box = $("#logBox"), btn = $("#logLatest");
    if (!box) return;
    var fromBottom = Math.max(0, box.scrollHeight - box.scrollTop - box.clientHeight);
    state.logFromBottom = fromBottom;
    state.logPinned = fromBottom <= 32;
    if (btn) btn.hidden = state.logPinned;
  }
  function exportLogs() {
    var lines = state.logShown || [];
    if (!lines.length) { toast("暂无日志可导出", "err"); return; }
    var day = ($("#logDay").value || today());
    downloadBlob(new Blob([lines.join("\n") + "\n"], { type: "text/plain;charset=utf-8" }), "relay-logs-" + day + ".log");
    toast("已导出当前视图 " + lines.length + " 行", "ok");
  }
  function copyText(text) {
    text = String(text == null ? "" : text);
    var done = function () { toast("已复制该行日志", "ok"); };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done).catch(function () { copyTextFallback(text, done); });
      return;
    }
    copyTextFallback(text, done);
  }
  function copyTextFallback(text, done) {
    var ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.top = "-1000px";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand("copy"); done(); }
    catch (e) { toast("复制失败，请手动选择文本", "err"); }
    document.body.removeChild(ta);
  }
  function downloadBlob(blob, name) {
    var url = URL.createObjectURL(blob);
    var a = document.createElement("a");
    a.href = url;
    a.download = name;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
  }
