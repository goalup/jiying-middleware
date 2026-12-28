/* 26-agent.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- Agent 工作台 ---------- */
  function renderAgent() {
    var cont = $("#view-agent");
    cont.innerHTML = '<div class="page-head"><div><h2>Agent 工作台</h2><p>薄 Agent 配置与在线试跑，模型只负责选功能与填参数；工具可在面板内直接编写、试跑与维护</p></div><div class="spacer"></div>'
      + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("go", ["scripts"]) + '>插件管理 →</button>'
      + (canManageCode() ? '<button class="btn btn-primary btn-sm" id="ag_new_tool">新建 Agent 工具</button>' : '<button class="btn btn-primary btn-sm" id="ag_new_tool" disabled' + codeManageTitle() + '>新建 Agent 工具</button>')
      + '</div>'
      + '<div class="grid grid-2">'
      + '<div class="panel"><div class="panel-head"><h3>模型配置</h3><span class="hint">仅主控可改</span></div><div class="panel-body" id="agentCfg">' + loadingState() + '</div></div>'
      + '<div class="panel"><div class="panel-head"><h3>试跑</h3><span class="hint">不经过即应会话</span></div><div class="panel-body">'
      + '<div class="field"><label>会话 ID（可选）</label><input class="input" id="ag_conv" placeholder="留空则使用临时会话"></div>'
      + '<div class="field"><label>提问</label><textarea class="input" id="ag_prompt" rows="4" placeholder="例如：现在系统状态怎么样"></textarea></div>'
      + '<div class="rl-row"><label class="check"><input type="checkbox" id="ag_reset"> 先清空上下文</label><div class="spacer"></div>'
      + '<button class="btn btn-primary btn-sm" id="ag_run">运行</button></div>'
      + '<pre class="mono rl-out" id="ag_out">等待运行…</pre>'
      + "</div></div>"
      + '<div class="panel" style="margin-top:16px"><div class="panel-head"><h3>工具契约</h3><span class="hint">由已启用功能与插件清单生成；工具参数在插件的「工具参数」中声明</span><div class="spacer"></div>'
      + (canManageCode() ? '<button class="btn btn-ghost btn-sm" id="ag_new_tool2">新建 Agent 工具</button>' : '')
      + '</div><div class="panel-body" id="agentTools">' + loadingState() + '</div></div>'
      + "</div>";
    $("#ag_run").addEventListener("click", runAgent);
    var nt = $("#ag_new_tool"), nt2 = $("#ag_new_tool2");
    if (nt) nt.addEventListener("click", openNewAgentTool);
    if (nt2) nt2.addEventListener("click", openNewAgentTool);
    loadAgentConfig();
    loadAgentTools();
  }
  function loadAgentConfig() {
    api("/jiying/api/agent/config").then(function (r) {
      var box = $("#agentCfg");
      if (!box) return;
      if (r.code !== 200) { box.innerHTML = emptyState("robot", "无权限或未就绪", r.msg || r.message || "需要主控账号才能查看与修改 Agent 配置。"); return; }
      var d = r.data || {};
      var baseHint = /:\/\/\*+$/.test(String(d.base_url || "")) ? '<div class="hint">已保存地址以掩码显示，保持掩码或留空表示不修改。</div>' : "";
      // 候选项只取本部署已配置过的模型（当前模型 + 后备模型），避免回填与本部署供应商无关的模型名。
      var knownModels = [];
      [d.model].concat(d.fallback_models || []).forEach(function (m) {
        m = String(m || "").trim();
        if (m && knownModels.indexOf(m) < 0) knownModels.push(m);
      });
      var modelList = knownModels.length ? '<datalist id="agentModelOptions">' + knownModels.map(function (m) { return '<option value="' + esc(m) + '"></option>'; }).join("") + "</datalist>" : "";
      box.innerHTML = '<div class="field"><label>启用</label><div class="form-check form-switch rl-switch"><input class="form-check-input" type="checkbox" role="switch" id="ag_enabled" ' + (d.enabled ? "checked" : "") + "></div></div>"
        + '<div class="field"><label>Base URL</label><input class="input" id="ag_base" value="' + esc(d.base_url || "") + '" placeholder="https://api.example.com/v1">' + baseHint + "</div>"
       + '<div class="field"><label>模型</label><input class="input" id="ag_model" list="agentModelOptions" value="' + esc(d.model || "") + '" placeholder="填写服务商支持的模型名">' + modelList + "</div>"
         + '<div class="field"><label>后备模型</label><input class="input" id="ag_fallback" value="' + esc((d.fallback_models || []).join(", ")) + '" placeholder="模型A, 模型B"><div class="hint">主模型不可用时按顺序降级，逗号分隔；留空表示不降级。</div></div>'
        + '<div class="field"><label>API Key</label><input class="input" id="ag_key" type="password" placeholder="' + (d.has_key ? "已配置，留空保持不变" : "尚未配置") + '"></div>'
        + '<div class="field"><label>全局系统提示</label><textarea class="input" id="ag_system" rows="3">' + esc(d.system || "") + "</textarea></div>"
        + '<div class="field"><label>采样温度（可选）</label><input class="input" id="ag_temp" type="number" min="0" max="2" step="0.1" value="' + esc(d.temperature ? String(d.temperature) : "") + '" placeholder="留空或 0 表示不发送该参数"><div class="hint">越低越稳定、越高越发散；常见范围 0～2，不同服务商支持范围不同。</div></div>'
        + '<details class="agent-advanced" open><summary>按应用覆盖系统提示与运行参数</summary>'
        + '<div class="grid grid-2"><div class="field"><label>应用</label><select class="select" id="ag_app"></select></div>'
        + '<div class="field"><label>该应用的系统提示</label><textarea class="input" id="ag_app_system" rows="3" placeholder="留空则继承全局系统提示"></textarea><div class="hint" id="ag_app_hint">在系统提示后追加该应用的约束与上下文。</div></div></div>'
        + '<div class="grid grid-2"><div class="field"><label>覆盖模型（可选）</label><input class="input" id="ag_app_model" placeholder="留空继承全局模型"></div>'
        + '<div class="field"><label>覆盖最大轮次（可选）</label><input class="input" id="ag_app_turns" type="number" min="1" max="12" placeholder="留空继承全局"></div></div>'
        + '<div class="field"><label>覆盖采样温度（可选）</label><input class="input" id="ag_app_temp" type="number" min="0" max="2" step="0.1" placeholder="留空或 0 继承全局"></div>'
        + '<div class="hint" id="ag_app_override_hint" style="margin-bottom:8px"></div>'
        + '<div class="rl-row"><div class="spacer"></div><button class="btn btn-ghost btn-sm" id="ag_app_save">保存应用提示</button><button class="btn btn-ghost btn-sm" id="ag_app_override_save">保存覆盖参数</button></div></details>'
         + '<div class="field"><label>上下文消息数</label><input class="input" id="ag_hist" type="number" min="2" max="64" value="' + esc(String(d.max_history || 12)) + '"><div class="hint">每个会话保留的最近消息数量，数值越大越能延续上下文。</div></div>'
         + '<details class="agent-advanced"><summary>高级运行保护</summary>'
         + '<div class="grid grid-2"><div class="field"><label>最大模型轮次</label><input class="input" id="ag_turns" type="number" min="1" max="12" value="' + esc(String(d.max_turns || 6)) + '"><div class="hint">模型连续决策的最大轮次，用于防止异常循环。</div></div>'
         + '<div class="field"><label>工具调用上限</label><input class="input" id="ag_tools" type="number" min="1" max="32" value="' + esc(String(d.max_tools || 8)) + '"><div class="hint">单次运行实际执行的功能调用总数，超出后要求模型直接作答。</div></div></div>'
         + '<div class="field"><label>上下文预算（KB）</label><input class="input" id="ag_ctx" type="number" min="32" max="1024" value="' + esc(String(Math.round((d.max_context_bytes || 131072) / 1024))) + '"><div class="hint">系统提示、历史消息与当前输入的总预算；超出时优先丢弃最旧历史。</div></div>'
         + '<div class="field"><label>模型超时（秒）</label><input class="input" id="ag_timeout" type="number" min="30" max="600" value="' + esc(String(d.timeout_seconds || 150)) + '"><div class="hint">单次模型请求等待上限，默认 150 秒；长回复可适当调大。</div></div></details>'
        + '<div class="rl-row"><div class="spacer"></div><button class="btn btn-primary btn-sm" id="ag_save">保存配置</button></div>';
      $("#ag_save").addEventListener("click", saveAgentConfig);
      $("#ag_app_save").addEventListener("click", saveAgentAppSystem);
      $("#ag_app_override_save").addEventListener("click", saveAgentAppOverride);
      loadAgentAppOptions(d);
    }).catch(function () { errorState($("#agentCfg"), "robot", "Agent 配置加载失败", "网络异常，请检查服务状态。", loadAgentConfig); });
  }
  function loadAgentTools() {
    var box = $("#agentTools");
    Promise.all([
      api("/jiying/api/agent/tools"),
      api("/jiying/api/features", { silent: true }).catch(function () { return { code: 200, data: [] }; })
    ]).then(function (res) {
      box = $("#agentTools");
      if (!box) return;
      var r = res[0], fr = res[1];
      if (r.code !== 200) { errorState(box, "toggles", r.code === 403 ? "权限不足" : "工具列表加载失败", r.msg || r.message, loadAgentTools); return; }
      var list = r.data ? r.data : [];
      var fmap = {};
      ((fr && fr.code === 200 && fr.data) || []).forEach(function (f) { fmap[f.name] = f; });
      if (!list.length) {
        var acts = (canManageCode() ? '<button class="btn btn-primary btn-sm" id="agentToolsEmptyNew">新建 Agent 工具</button>' : '')
          + '<button class="btn btn-ghost btn-sm" id="agentToolsEmptyGo">去功能管理</button>';
        box.innerHTML = emptyState("toggles", "暂无可调用功能", "点击「新建 Agent 工具」在面板内编写并发布插件，或去功能管理启用已有功能。", acts);
        var bn = $("#agentToolsEmptyNew"), bg = $("#agentToolsEmptyGo");
        if (bn) bn.addEventListener("click", openNewAgentTool);
        if (bg) bg.addEventListener("click", function () { switchView("features"); });
        return;
      }
      box.innerHTML = '<div class="list">' + list.map(function (t) {
        var params = (t.params && t.params.length) ? t.params.join(" / ") : "args";
        var f = fmap[t.feature] || null;
        var badges = "";
        if (f) badges += ' <span class="badge ' + (f.kind === "script" ? "badge-info" : "badge-off") + '">' + esc(FEATURE_KIND[f.kind] || f.kind || "-") + "</span>";
        if (t.scope === "master") badges += ' <span class="badge badge-warn">主控</span>';
        if (t.identity === "user") badges += ' <span class="badge badge-info">用户身份</span>';
        var ops = '<button class="btn btn-ghost btn-sm" ' + rlActAttr("runFeature", [t.feature]) + '>试跑</button>';
        if (f && f.kind === "script" && canManageCode()) {
          ops += '<button class="btn btn-ghost btn-sm" ' + rlActAttr("editPluginOf", [encodeURIComponent(f.target || "")]) + '>编辑插件</button>';
        } else if (f && f.kind === "http") {
          ops += '<button class="btn btn-ghost btn-sm" ' + rlActAttr("featureDetail", [t.feature]) + '>编辑配置</button>';
        } else if (!f) {
          ops += '<span class="badge badge-warn">来源功能不存在</span>';
        }
        return '<div class="list-item"><div class="grow"><div class="name">' + esc(t.feature) + ' <span class="badge badge-off">' + esc(t.tool) + "</span>" + badges + "</div>"
          + '<div class="desc">' + esc(t.description || "") + " · 参数 " + esc(params) + "</div></div>"
          + '<div class="actions">' + ops + "</div></div>";
      }).join("") + "</div>";
    }).catch(function () { box = $("#agentTools"); if (box) errorState(box, "toggles", "工具列表加载失败", "网络异常，请检查服务状态。", loadAgentTools); });
  }
  function saveAgentConfig() {
    var form = {
      enabled: $("#ag_enabled").checked ? "true" : "false",
      base_url: $("#ag_base").value.trim(),
      model: $("#ag_model").value.trim(),
      fallback_models: $("#ag_fallback").value.trim(),
      api_key: $("#ag_key").value,
      system: $("#ag_system").value,
      temperature: $("#ag_temp").value.trim() || "0",
      max_turns: $("#ag_turns").value.trim(),
      max_tools: $("#ag_tools").value.trim(),
      max_context_kb: $("#ag_ctx").value.trim(),
      max_history: $("#ag_hist").value.trim(),
      timeout_seconds: $("#ag_timeout").value.trim()
    };
    api("/jiying/api/agent/config", { method: "POST", form: form }).then(function (r) {
      if (r.code === 200) { toast("配置已保存", "ok"); loadAgentConfig(); }
      else toast(r.msg || "保存失败", "err");
    });
  }
  function loadAgentAppOptions(d) {
    var sel = $("#ag_app");
    if (!sel) return;
    function fill(apps) {
      state.apps = apps || [];
      var overrides = (d && d.app_systems) || {};
      var appOverrides = (d && d.app_overrides) || {};
      var ids = [], seen = {};
      state.apps.forEach(function (a) {
        var id = String(a.app_id || "");
        if (id && !seen[id]) { seen[id] = 1; ids.push(id); }
      });
      Object.keys(overrides).forEach(function (id) {
        if (id && !seen[id]) { seen[id] = 1; ids.push(id); }
      });
      if (!ids.length) {
        sel.innerHTML = '<option value="">暂无应用</option>';
        sel.disabled = true;
        ["#ag_app_system", "#ag_app_save", "#ag_app_model", "#ag_app_turns", "#ag_app_temp", "#ag_app_override_save"].forEach(function (id) { $(id).disabled = true; });
        $("#ag_app_hint").textContent = "接入应用后可为其设置独立系统提示。";
        $("#ag_app_override_hint").textContent = "接入应用后可覆盖模型、轮次与温度。";
        return;
      }
      sel.innerHTML = ids.map(function (id) {
        return '<option value="' + esc(id) + '">' + esc(featureAppLabel(id)) + " · " + esc(shortID(id)) + "</option>";
      }).join("");
      function paint() {
        var id = sel.value;
        var ov = appOverrides[id] || {};
        $("#ag_app_system").value = overrides[id] || "";
        $("#ag_app_hint").textContent = overrides[id] ? "该应用当前使用独立系统提示；留空保存即恢复继承全局。" : "留空保存即继承全局系统提示。";
        $("#ag_app_model").value = ov.model || "";
        $("#ag_app_turns").value = ov.max_turns || "";
        $("#ag_app_temp").value = ov.temperature || "";
        var bits = [];
        if (ov.model) bits.push("模型 " + ov.model);
        if (ov.max_turns) bits.push("最大轮次 " + ov.max_turns);
        if (ov.temperature) bits.push("温度 " + ov.temperature);
        $("#ag_app_override_hint").textContent = bits.length ? "当前覆盖：" + bits.join(" / ") + "；清空后保存即恢复继承全局。" : "当前全部继承全局设置。";
      }
      sel.addEventListener("change", paint);
      paint();
    }
    if (state.apps && state.apps.length) { fill(state.apps); return; }
    api("/jiying/api/connections", { silent: true }).then(function (r) {
      fill((r && r.data && r.data.apps) || []);
    }).catch(function () { fill([]); });
  }
  function saveAgentAppSystem() {
    var sel = $("#ag_app");
    if (!sel || !sel.value) { toast("请选择应用", "err"); return; }
    api("/jiying/api/agent/app-system", { method: "POST", form: { app_id: sel.value, system: $("#ag_app_system").value } }).then(function (r) {
      if (r.code === 200) { toast($("#ag_app_system").value.trim() ? "应用系统提示已保存" : "已清除覆盖，继承全局", "ok"); loadAgentConfig(); }
      else toast(r.msg || "保存失败", "err");
    });
  }
  function saveAgentAppOverride() {
    var sel = $("#ag_app");
    if (!sel || !sel.value) { toast("请选择应用", "err"); return; }
    var form = {
      app_id: sel.value,
      model: $("#ag_app_model").value.trim(),
      max_turns: $("#ag_app_turns").value.trim() || "0",
      temperature: $("#ag_app_temp").value.trim() || "0"
    };
    api("/jiying/api/agent/app-override", { method: "POST", form: form }).then(function (r) {
      if (r.code === 200) { toast((form.model || Number(form.max_turns) || Number(form.temperature)) ? "应用覆盖参数已保存" : "已清除覆盖，继承全局", "ok"); loadAgentConfig(); }
      else toast(r.msg || "保存失败", "err");
    });
  }
  function runAgent() {
    var prompt = $("#ag_prompt").value.trim();
    if (!prompt) { toast("请输入提问内容", "err"); return; }
    var out = $("#ag_out");
    out.textContent = "运行中…";
    api("/jiying/api/agent/run", { method: "POST", form: { conversation_id: $("#ag_conv").value.trim(), prompt: prompt, reset: $("#ag_reset").checked ? "true" : "false" } }).then(function (r) {
      out.textContent = r.code === 200 ? String(r.data) : (r.msg || "运行失败");
    }).catch(function () { out.textContent = "运行失败"; });
  }
