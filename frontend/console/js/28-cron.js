/* 28-cron.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 定时任务 ---------- */
  function cronCommandLabel(cmd) {
    var raw = String(cmd || "").trim();
    if (raw.charAt(0) === "{") {
      try {
        var o = JSON.parse(raw);
        if (o.type === "feature" || o.feature) {
          var label = "功能 · " + (o.feature || "");
          if (o.args) label += " · " + o.args;
          return label;
        }
        if (o.type === "command" && o.command) return o.command;
      } catch (e) { /* 保持原文 */ }
    }
    return raw;
  }
  // 把常见 cron 规则翻译成一句话，列表里先看人话再看表达式。
  function cronHuman(spec) {
    spec = String(spec || "").trim();
    var known = {
      "*/1 * * * * *": "每秒", "* * * * * *": "每秒",
      "0 * * * * *": "每分钟", "*/5 * * * * *": "每 5 秒", "*/10 * * * * *": "每 10 秒",
      "*/15 * * * * *": "每 15 秒", "*/30 * * * * *": "每 30 秒",
      "0 */5 * * * *": "每 5 分钟", "0 */10 * * * *": "每 10 分钟",
      "0 */15 * * * *": "每 15 分钟", "0 */30 * * * *": "每 30 分钟",
      "0 0 * * * *": "每小时整点", "0 0 9 * * *": "每天 09:00", "0 0 18 * * *": "每天 18:00",
      "0 0 9 * * 1-5": "工作日 09:00", "0 0 9 * * 1": "每周一 09:00",
      "@hourly": "每小时整点", "@daily": "每天 00:00", "@weekly": "每周一 00:00"
    };
    if (known[spec]) return known[spec];
    var p = spec.split(/\s+/);
    var sec, min, hour, dom, mon, dow;
    if (p.length === 5) {
      sec = "0"; min = p[0]; hour = p[1]; dom = p[2]; mon = p[3]; dow = p[4];
    } else if (p.length === 6) {
      sec = p[0]; min = p[1]; hour = p[2]; dom = p[3]; mon = p[4]; dow = p[5];
    } else {
      return spec;
    }
    if (dom !== "*" || mon !== "*") return spec;
    if (sec === "0" && /^\*\/\d+$/.test(min) && hour === "*" && dow === "*") return "每 " + min.slice(2) + " 分钟";
    if (sec === "0" && min === "0" && /^\*\/\d+$/.test(hour) && dow === "*") return "每 " + hour.slice(2) + " 小时";
    if (sec === "0" && /^\d+$/.test(min) && hour === "*" && dow === "*") return "每小时第 " + Number(min) + " 分";
    if (sec === "0" && /^\d+$/.test(min) && /^\d+$/.test(hour)) {
      var hm = ("0" + Number(hour)).slice(-2) + ":" + ("0" + Number(min)).slice(-2);
      if (dow === "*") return "每天 " + hm;
      if (dow === "1-5") return "工作日 " + hm;
      if (/^[0-6]$/.test(dow)) return "每周" + ["日", "一", "二", "三", "四", "五", "六"][Number(dow)] + " " + hm;
    }
    return spec;
  }
  var CRON_PRESETS = [
    ["0 */5 * * * *", "每 5 分钟"],
    ["0 */30 * * * *", "每 30 分钟"],
    ["0 0 * * * *", "每小时整点"],
    ["0 0 9 * * *", "每天 09:00"],
    ["0 0 18 * * *", "每天 18:00"],
    ["0 0 9 * * 1-5", "工作日 09:00"],
    ["0 0 9 * * 1", "每周一 09:00"]
  ];
  function renderCron() {
    var cont = $("#view-cron");
    cont.innerHTML = '<div class="page-head"><div><h2>定时任务</h2><p>按 cron 表达式执行系统命令或已启用功能，结果写入执行记录</p></div><div class="spacer"></div>'
      + '<button class="btn btn-ghost btn-sm" data-rl-act="gotoExecutions" data-rl-args="[]">执行记录</button>'
      + '<button class="btn btn-primary" id="newCron">新建定时</button></div>'
      + '<div class="panel"><div class="table-wrap"><table class="table align-middle"><thead><tr><th style="width:150px">名称</th><th class="nowrap" style="width:112px">调度</th><th class="nowrap" style="width:150px">下次运行</th><th style="width:136px">上次结果</th><th class="nowrap" style="width:88px">运行 / 失败</th><th class="nowrap" style="width:76px">状态</th><th class="nowrap text-right" style="width:214px">操作</th></tr></thead><tbody id="cronList"><tr><td colspan="7">' + loadingState() + "</td></tr></tbody></table></div></div>"
      + '<div class="muted" style="margin-top:8px;font-size:12px">连续失败 3 次会自动停用该定时，修正后可手动启用。</div>';
    $("#newCron").addEventListener("click", function () { openCronModal(); });
    loadCrons();
  }
  function loadCrons() {
    api("/jiying/api/crons").then(function (r) {
      var box = $("#cronList");
      if (!box) return;
      if (r.code !== 200) { tableError(box, 7, "clock", r.code === 403 ? "权限不足" : "定时任务加载失败", r.msg || r.message, loadCrons); return; }
      var list = r.data ? r.data : [];
      state.crons = list;
      if (!list.length) { box.innerHTML = '<tr><td colspan="7">' + emptyState("clock", "暂无定时任务", "新建定时后，中间件会按 cron 表达式自动执行，并记录每次结果。", '<button class="btn btn-primary btn-sm" id="cronEmptyAdd">新建定时</button>') + "</td></tr>"; var b = $("#cronEmptyAdd"); if (b) b.addEventListener("click", function () { openCronModal(); }); return; }
      box.innerHTML = list.map(function (c) {
        var on = Boolean(c.status);
        var last = String(c.last_status || "");
        var badge = last === "success" ? '<span class="badge badge-ok">成功</span>'
          : last === "failed" ? '<span class="badge badge-err">失败</span>'
          : last === "timeout" ? '<span class="badge badge-err">超时</span>'
          : last === "running" ? '<span class="badge badge-run">执行中</span>'
          : c.last_success ? '<span class="badge badge-ok">成功</span>' : '<span class="badge badge-off">未运行</span>';
        var when = c.last_run ? '<div class="muted mono" style="font-size:11px">' + esc(c.last_run) + "</div>" : "";
        var err = c.last_error ? '<div class="muted clamp1" style="font-size:11px;color:var(--err)" title="' + esc(c.last_error) + '">' + esc(c.last_error) + "</div>" : "";
        var fail = Number(c.fail_count || 0);
        var count = Number(c.run_count || 0);
        var tz = c.timezone ? " · " + esc(c.timezone) : "";
        var opts = [];
        if (Number(c.timeout_sec || 120) !== 120) opts.push("超时 " + Number(c.timeout_sec) + "s");
        if (Number(c.max_retries || 0) > 0) opts.push("重试 " + Number(c.max_retries));
        if (c.overlap === "allow") opts.push("允许重叠");
        if (c.catch_up) opts.push("补跑");
        var optLine = opts.length ? '<div class="muted" style="font-size:11px">' + esc(opts.join(" · ")) + "</div>" : "";
        return '<tr><td class="nowrap"><div>' + esc(c.name) + '</div><div class="muted mono" style="font-size:11px" title="' + esc(cronCommandLabel(c.command)) + '">' + esc(cronCommandLabel(c.command)) + "</div></td>"
          + '<td class="nowrap"><code>' + esc(c.cron) + '</code><div class="muted" style="font-size:11px">' + esc(cronHuman(c.cron)) + tz + "</div>" + optLine + "</td>"
          + '<td class="nowrap mono">' + esc(c.next_run_at || "-") + "</td>"
          + "<td>" + badge + when + err + (c.last_run_at ? '<div class="muted mono" style="font-size:10px" title="最近触发">' + esc(c.last_run_at) + "</div>" : "") + "</td>"
          + '<td class="mono nowrap">' + count + " / " + (fail ? '<span style="color:var(--err)">' + fail + "</span>" : "0") + "</td>"
          + '<td class="nowrap">' + (on ? '<span class="badge badge-ok">启用</span>' : '<span class="badge badge-off">停用</span>') + "</td>"
          + '<td class="text-right nowrap"><button class="btn btn-ghost btn-sm" title="立即执行一次" ' + rlActAttr("runCron", [c.id]) + '>运行一次</button>'
          + '<button class="btn btn-ghost btn-sm" title="查看该任务执行记录" ' + rlActAttr("gotoExecutions", [c.name]) + '>记录</button>'
          + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("toggleCron", [c.id, on ? false : true]) + '>' + (on ? "停用" : "启用") + "</button>"
          + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("editCron", [c.id]) + '>编辑</button>'
          + '<button class="btn btn-outline-danger btn-sm" ' + rlActAttr("delCron", [c.id]) + '>删除</button></td></tr>';
      }).join("");
    }).catch(function () { tableError($("#cronList"), 7, "clock", "定时任务加载失败", "网络异常，请检查服务状态。", loadCrons); });
  }
  function parseCronCommand(cmd) {
    var raw = String(cmd || "").trim();
    var out = { type: "command", command: raw };
    if (raw.charAt(0) === "{") {
      try {
        var o = JSON.parse(raw);
        if (o.type === "feature" || o.feature) {
          out = { type: "feature", feature: o.feature || "", args: o.args || "", conv: o.conversation_id || "" };
        } else if (o.type === "command" && o.command) {
          out = { type: "command", command: o.command };
        }
      } catch (e) { /* 保持纯命令 */ }
    }
    return out;
  }
  function openCronModal(c) {
    var editing = !!(c && c.id);
    var parsed = parseCronCommand(editing ? c.command : "");
    var initType = parsed.type === "command" ? "command" : "feature";
    var preset = editing ? String(c.cron || "") : CRON_PRESETS[0][0];
    var tzInit = editing ? String(c.timezone || "") : "";
    var timeoutInit = editing ? Number(c.timeout_sec || 120) : 120;
    var retriesInit = editing ? Number(c.max_retries || 0) : 0;
    var overlapInit = editing && c.overlap === "allow" ? "allow" : "skip";
    var catchInit = editing && Boolean(c.catch_up);
    var knownPreset = CRON_PRESETS.some(function (p) { return p[0] === preset; });
    var selectPreset = editing && !knownPreset ? "custom" : preset;
    showModal(editing ? "编辑定时任务" : "新建定时任务", '<div class="field"><label>名称</label><input class="input" id="cm_name" placeholder="每日额度重置" value="' + esc(editing ? c.name : "") + '"></div>'
      + '<div class="field"><label>执行频率</label><select class="select" id="cm_preset">'
      + CRON_PRESETS.map(function (p) { return '<option value="' + esc(p[0]) + '"' + (p[0] === selectPreset ? " selected" : "") + '>' + esc(p[1]) + "</option>"; }).join("")
      + '<option value="custom"' + (selectPreset === "custom" ? " selected" : "") + '>自定义</option></select><div class="hint" id="cm_preset_hint"></div></div>'
      + '<div class="field" id="cm_cron_box" hidden><label>Cron 表达式</label><input class="input" id="cm_cron" placeholder="0 5 * * * *" value="' + esc(selectedCronValue(selectPreset, preset)) + '"><div class="hint">秒 分 时 日 月 周，例如 <code>0 5 * * * *</code> 表示每小时第 5 分钟。</div></div>'
      + '<div class="field"><label>执行类型</label><select class="select" id="cm_type"><option value="feature"' + (initType === "feature" ? " selected" : "") + '>已启用功能</option><option value="command"' + (initType === "command" ? " selected" : "") + '>系统命令</option></select></div>'
      + '<div id="cm_feature_box"><div class="field"><label>功能名</label><input class="input" id="cm_feature" list="cm_features" placeholder="选择或输入已启用功能" value="' + esc(parsed.feature || "") + '"><datalist id="cm_features"></datalist></div>'
      + '<div class="field"><label>功能参数（可选）</label><input class="input" id="cm_args" placeholder="例如：重置" value="' + esc(parsed.args || "") + '"></div>'
      + '<div class="field"><label>会话 ID（可选）</label><input class="input" id="cm_conv" placeholder="功能需要会话上下文时填写" value="' + esc(parsed.conv || "") + '"></div></div>'
      + '<div id="cm_command_box" hidden><div class="field"><label>系统命令</label><input class="input" id="cm_command" placeholder="status" value="' + esc(parsed.command || "") + '"></div><div class="hint">管理员命令仅主人角色可创建与运行。</div></div>'
      + '<div class="field"><label>时区（可选）</label><input class="input mono" id="cm_timezone" placeholder="Asia/Shanghai，留空使用服务本地时区" value="' + esc(tzInit) + '"></div>'
      + '<div class="field"><label>执行超时（秒）</label><input class="input mono" id="cm_timeout" type="number" min="1" max="3600" value="' + esc(timeoutInit) + '"><div class="hint">1-3600 秒，默认 120。</div></div>'
      + '<div class="field"><label>最大重试次数</label><input class="input mono" id="cm_retries" type="number" min="0" max="5" value="' + esc(retriesInit) + '"><div class="hint">0-5 次，失败后由任务队列按退避策略重试。</div></div>'
      + '<div class="field"><label>重叠策略</label><select class="select" id="cm_overlap"><option value="skip"' + (overlapInit === "skip" ? " selected" : "") + '>跳过（默认，已有排队/执行中任务时不重复触发）</option><option value="allow"' + (overlapInit === "allow" ? " selected" : "") + '>允许重叠</option></select></div>'
      + '<div class="field"><label><input type="checkbox" id="cm_catchup"' + (catchInit ? " checked" : "") + '> 启动时补偿最近一次错过的执行</label><div class="hint">仅在服务启动/加载任务时补跑一次，不回溯多条历史；需任务此前有运行或创建时间记录。</div></div>'
      + '<pre class="rl-codeblock" id="cm_preview" style="margin:0;max-height:120px"></pre>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">取消</button><button class="btn btn-primary" id="cm_save">' + (editing ? "保存" : "创建") + "</button>");
    var typeEl = $("#cm_type"), fbox = $("#cm_feature_box"), cbox = $("#cm_command_box"), prev = $("#cm_preview");
    var cronEl = $("#cm_cron"), presetEl = $("#cm_preset"), cronBox = $("#cm_cron_box"), presetHint = $("#cm_preset_hint");
    function syncCron() {
      var custom = presetEl.value === "custom";
      cronBox.hidden = !custom;
      if (!custom) cronEl.value = presetEl.value;
      presetHint.textContent = (custom ? "按秒 分 时 日 月 周填写" : presetEl.options[presetEl.selectedIndex].text + "执行一次");
      syncPreview();
    }
    presetEl.addEventListener("change", syncCron);
    function syncType() {
      var isFeature = typeEl.value === "feature";
      fbox.hidden = !isFeature;
      cbox.hidden = isFeature;
      syncPreview();
    }
    function syncPreview() {
      if (!prev) return;
      prev.textContent = buildCronCommand();
    }
    function buildCronCommand() {
      if (typeEl.value === "command") return ($("#cm_command").value || "").trim();
      var feature = ($("#cm_feature").value || "").trim();
      if (!feature) return "";
      var spec = { type: "feature", feature: feature };
      var args = ($("#cm_args").value || "").trim();
      var conv = ($("#cm_conv").value || "").trim();
      if (args) spec.args = args;
      if (conv) spec.conversation_id = conv;
      return JSON.stringify(spec);
    }
    typeEl.addEventListener("change", syncType);
    ["cm_feature", "cm_args", "cm_conv", "cm_command"].forEach(function (id) {
      var el = $("#" + id);
      if (el) el.addEventListener("input", syncPreview);
    });
    syncCron();
    syncType();
    api("/jiying/api/features").then(function (r) {
      var dl = $("#cm_features");
      if (!dl || r.code !== 200 || !r.data) return;
      dl.innerHTML = r.data.filter(function (f) { return f.enabled; }).map(function (f) { return '<option value="' + esc(f.name) + '">' + esc(f.kind || "") + "</option>"; }).join("");
    }).catch(function () {});
    $("#cm_save").addEventListener("click", function () {
      var name = $("#cm_name").value.trim(), cron = cronEl.value.trim(), cmd = buildCronCommand();
      if (!name || !cron || !cmd) { toast("请填写名称、执行频率与执行内容", "err"); return; }
      var timezone = ($("#cm_timezone").value || "").trim();
      if (timezone) {
        try { new Intl.DateTimeFormat("en-US", { timeZone: timezone }).format(new Date()); }
        catch (e) { toast("时区无效，请填写 IANA 时区名称，如 Asia/Shanghai", "err"); return; }
      }
      var timeoutRaw = ($("#cm_timeout").value || "").trim();
      var retriesRaw = ($("#cm_retries").value || "").trim();
      var timeoutSec = Number(timeoutRaw), maxRetries = Number(retriesRaw);
      if (!/^\d+$/.test(timeoutRaw) || timeoutSec < 1 || timeoutSec > 3600) { toast("执行超时必须是 1-3600 的整数", "err"); return; }
      if (!/^\d+$/.test(retriesRaw) || maxRetries < 0 || maxRetries > 5) { toast("最大重试次数必须是 0-5 的整数", "err"); return; }
      var form = {
        name: name, cron: cron, command: cmd,
        timezone: timezone, timeout_sec: String(timeoutSec), max_retries: String(maxRetries),
        overlap: $("#cm_overlap").value, catch_up: $("#cm_catchup").checked ? "true" : "false"
      };
      var url = "/jiying/api/cron/add";
      if (editing) { url = "/jiying/api/cron/update"; form.id = c.id; }
      api(url, { method: "POST", form: form }).then(function (r) {
        if (r.code === 200) { closeModal(); toast(editing ? "已保存" : "已创建", "ok"); loadCrons(); }
        else toast(r.msg || (editing ? "保存失败" : "创建失败"), "err");
      });
    });
  }
  function selectedCronValue(preset, custom) {
    return preset === "custom" ? custom : preset;
  }
  function runCron(id) {
    api("/jiying/api/cron/run", { method: "POST", form: { id: id } }).then(function (r) {
      if (r.code === 200) {
        toast("已触发执行，稍后可在执行记录查看结果", "ok");
        setTimeout(loadCrons, 1500);
      } else toast(r.msg || "触发失败", "err");
    });
  }
  function toggleCron(id, on) {
    api("/jiying/api/cron/toggle", { method: "POST", form: { id: id, enabled: on ? "true" : "false" } }).then(function (r) {
      if (r.code === 200) { toast(on ? "已启用" : "已停用", "ok"); loadCrons(); }
      else toast(r.msg || "操作失败", "err");
    });
  }
  function editCron(id) {
    var c = (state.crons || []).filter(function (x) { return String(x.id) === String(id); })[0];
    if (!c) { toast("定时任务已不在列表中，请刷新", "err"); return; }
    openCronModal(c);
  }
  function delCron(id) {
    confirmDialog("删除定时任务", "确认删除该定时任务？", "删除", function () {
      api("/jiying/api/cron/delete", { method: "POST", form: { id: id } }).then(function (r) { toast(r.code === 200 ? "已删除" : r.msg, r.code === 200 ? "ok" : "err"); loadCrons(); });
    });
  }
