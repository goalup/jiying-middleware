/* 33-dingtalk.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 钉钉连接器 ---------- */
  function renderDingTalk() {
    var cont = $("#view-dingtalk");
    var master = roleAllowed("master");
    var actions = master ? '<button class="btn btn-ghost" id="dtProbe">检查登录</button><button class="btn btn-ghost" id="dtTool">工具调试</button><button class="btn btn-ghost" id="dtConfig">配置</button><button class="btn btn-primary" id="dtToggle">启动</button>' : "";
    cont.innerHTML = '<div class="page-head"><div style="display:flex;align-items:center;gap:12px"><img src="/assets/dingtalk.svg" alt="钉钉" width="40" height="40" style="border-radius:10px"><div><h2>钉钉连接器</h2><p>把钉钉私聊、@我与群提醒接入 Relay，并让 Agent 通过 dws 操作钉钉</p></div></div><div class="spacer"></div>' + actions + '</div>'
      + '<div class="grid grid-2"><div class="panel"><div class="panel-head"><h3>连接状态</h3></div><div class="panel-body" id="dtStatus">' + loadingState() + '</div></div>'
      + '<div class="panel"><div class="panel-head"><h3>运行说明</h3></div><div class="panel-body"><div class="rl-cols">'
      + '<div><b>1. 安装 dws</b><p class="muted" style="margin:6px 0 0;font-size:13px">在宿主机安装 dingtalk-workspace-cli，并执行 dws auth login 授权接收通知的账号。</p></div>'
      + '<div><b>2. 订阅事件</b><p class="muted" style="margin:6px 0 0;font-size:13px">连接器会常驻执行 event consume，解析私聊、@我 与 @所有人 事件。</p></div>'
      + '<div><b>3. 受控推送</b><p class="muted" style="margin:6px 0 0;font-size:13px">可把事件自动推送到指定应用会话；Agent 仅在连接器启用时获得钉钉工具。</p></div>'
      + "</div></div></div></div>"
      + '<div class="panel mt-16"><div class="panel-head"><h3>最近事件</h3><div class="spacer"></div><button class="btn btn-ghost btn-sm" id="dtRefresh">刷新</button></div><div class="panel-body" id="dtEvents">' + loadingState() + '</div></div>';
    var cfgBtn = $("#dtConfig");
    var toggleBtn = $("#dtToggle");
    var probeBtn = $("#dtProbe");
    if (cfgBtn) cfgBtn.addEventListener("click", openDingTalkConfig);
    if (toggleBtn) toggleBtn.addEventListener("click", toggleDingTalk);
    if (probeBtn) probeBtn.addEventListener("click", probeDingTalk);
    var toolBtn = $("#dtTool");
    if (toolBtn) toolBtn.addEventListener("click", openDingTalkTool);
    $("#dtRefresh").addEventListener("click", function () { loadDingTalk(); });
    loadDingTalk();
  }
  function loadDingTalk() {
    api("/jiying/api/dingtalk/status").then(function (r) {
      if (r.code !== 200) { errorState($("#dtStatus"), "chat-dots", "状态加载失败", r.msg || "请稍后重试。", loadDingTalk); return; }
      renderDingTalkStatus(r.data || {});
    }).catch(function () { errorState($("#dtStatus"), "chat-dots", "状态加载失败", "网络异常，请检查服务状态。", loadDingTalk); });
    api("/jiying/api/dingtalk/events?limit=50", { silent: true }).then(function (r) {
      if (r.code === 200) renderDingTalkEvents((r.data && r.data.events) || []);
    }).catch(function () { });
  }
  function renderDingTalkStatus(st) {
    state.dingtalk = st;
    var cfg = st.config || {};
    var enabled = st.enabled !== false;
    var badge = !enabled ? '<span class="badge badge-off">本实例已停用</span>'
      : (st.running ? '<span class="badge badge-ok">运行中</span>' : '<span class="badge badge-err">已停止</span>');
    var toggle = $("#dtToggle");
    if (toggle) {
      toggle.textContent = cfg.enabled ? "停止" : "启动";
      toggle.className = "btn " + (cfg.enabled ? "btn-outline-danger" : "btn-primary");
      toggle.disabled = !enabled;
    }
    var cfgBtn = $("#dtConfig");
    if (cfgBtn) cfgBtn.disabled = !enabled;
    var probeBtn = $("#dtProbe");
    if (probeBtn) probeBtn.disabled = !enabled;
    var toolBtn = $("#dtTool");
    if (toolBtn) toolBtn.disabled = !enabled;
    var rows = '<div class="kv"><span class="k">状态</span><span class="v">' + badge + (st.pid ? ' <span class="muted mono">PID ' + Number(st.pid) + "</span>" : "") + "</span></div>"
      + '<div class="kv"><span class="k">dws</span><span class="v">' + (st.bin_found ? '<span class="badge badge-ok">已找到</span>' : '<span class="badge badge-err">未找到</span>') + ' <span class="mono">' + esc(cfg.bin || "dws") + "</span></span></div>"
      + '<div class="kv"><span class="k">自动推送</span><span class="v">' + (cfg.auto_push ? (cfg.topic_mode ? "已开启 · 按会话分话题" : "已开启 · 推送到指定会话") : "未开启") + (cfg.push_conversation_id ? ' · <span class="mono">' + esc(cfg.push_conversation_id) + "</span>" : "") + "</span></div>"
      + (st.started_at ? '<div class="kv"><span class="k">启动时间</span><span class="v mono">' + esc(fmtTime(st.started_at)) + "</span></div>" : "")
      + (st.retry_at ? '<div class="kv"><span class="k">下次重连</span><span class="v mono">' + esc(fmtTime(st.retry_at)) + "</span></div>" : "")
      + (st.last_error ? '<div class="kv"><span class="k">最近错误</span><span class="v" style="color:var(--danger,#d9534f)">' + esc(st.last_error) + "</span></div>" : "")
      + (st.stderr ? '<div class="kv"><span class="k">dws 输出</span><span class="v mono clip" title="' + esc(st.stderr) + '">' + esc(st.stderr) + "</span></div>" : "");
    var box = $("#dtStatus");
    if (box) box.innerHTML = rows;
  }
  function renderDingTalkEvents(events) {
    var box = $("#dtEvents");
    if (!box) return;
    if (!events || !events.length) { box.innerHTML = emptyState("inbox", "暂无钉钉事件", "连接器运行后，私聊、@我 与 @所有人 事件会显示在这里。"); return; }
    var reasonMap = { "dm": "私聊", "mention": "@我", "at-all": "@所有人" };
    box.innerHTML = events.slice().reverse().map(function (e) {
      var badge = e.reason === "at-all" ? "badge-err" : (e.reason === "mention" ? "badge-warn" : "badge-ok");
      return '<div class="list-item"><div class="grow"><div class="name">' + esc(e.sender || "未知发送人") + ' <span class="badge ' + badge + '">' + esc(reasonMap[e.reason] || e.reason || "事件") + '</span> <span class="muted mono">' + esc(e.conversation_id || "") + "</span></div>"
        + '<div class="desc">' + esc((e.content || "").slice(0, 300)) + "</div>"
        + '<div class="desc muted mono">' + esc(fmtTime(e.received_at)) + (e.time ? " · " + esc(e.time) : "") + "</div></div></div>";
    }).join("");
  }
  function openDingTalkConfig() {
    var st = state.dingtalk || {};
    var cfg = st.config || {};
    var apps = (state.apps || []).map(function (a) { return '<option value="' + esc(a.app_id) + '">' + esc(a.name || a.app_id) + "</option>"; }).join("");
    showModal("钉钉连接器配置",
      '<div class="field"><label>dws 可执行文件</label><input class="input mono" id="dt_bin" value="' + esc(cfg.bin || "dws") + '"><div class="hint">可填绝对路径，例如 /usr/local/bin/dws。</div></div>'
      + '<div class="field"><label><input type="checkbox" id="dt_auto"' + (cfg.auto_push ? " checked" : "") + '"> 自动推送事件</label><div class="hint">开启后把钉钉事件推送到下方应用会话。</div></div>'
      + '<div class="field"><label><input type="checkbox" id="dt_topic"' + (cfg.topic_mode ? " checked" : "") + '"> 按钉钉会话分话题</label><div class="hint">每个钉钉群/私聊复用一个即应话题；在话题里回复会直接转发回钉钉。关闭时全部推送到下方会话。</div></div>'
      + '<div class="field"><label>推送应用 ID</label><input class="input mono" id="dt_app" list="dt_apps" value="' + esc(cfg.push_app_id || "") + '"><datalist id="dt_apps">' + apps + "</datalist></div>"
      + '<div class="field"><label>推送会话 ID</label><input class="input mono" id="dt_conv" value="' + esc(cfg.push_conversation_id || "") + '"><div class="hint">即应中的目标会话 ID；留空则只在面板展示事件。</div></div>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">取消</button><button class="btn btn-primary" id="dt_save">保存</button>');
    $("#dt_save").addEventListener("click", function () {
      var form = {
        enabled: cfg.enabled ? "true" : "false",
        bin: $("#dt_bin").value.trim(),
        auto_push: $("#dt_auto").checked ? "true" : "false",
        topic_mode: $("#dt_topic").checked ? "true" : "false",
        push_app_id: $("#dt_app").value.trim(),
        push_conversation_id: $("#dt_conv").value.trim()
      };
      api("/jiying/api/dingtalk/config", { method: "POST", form: form }).then(function (r) {
        if (r.code === 200) { closeModal(); toast("钉钉配置已保存", "ok"); loadDingTalk(); }
        else toast(r.msg || r.message || "保存失败", "err");
      });
    });
  }
  function openDingTalkTool() {
    var names = ["list_unread", "list_mentions", "search_messages", "read_messages", "find_target", "send_message", "reply_message"];
    showModal("钉钉工具调试（排障）",
      '<div class="field"><label>工具名</label><input class="input mono" id="dt_tool_name" list="dt_tool_list" placeholder="例如 list_mentions"><datalist id="dt_tool_list">'
      + names.map(function (n) { return '<option value="' + n + '"></option>'; }).join("") + "</datalist></div>"
      + '<div class="field"><label>参数（JSON 对象）</label><textarea class="input code-editor" id="dt_tool_args" rows="4" spellcheck="false">{}</textarea><div class="hint">直接以当前本机 dws 登录态执行，结果完整保留在下方；调用会写入审计日志（只记参数长度）。</div></div>'
      + '<div class="field"><label>执行结果</label><pre class="script-out" id="dt_tool_out">点击调用查看结果</pre></div>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button><button class="btn btn-ghost" id="dt_tool_copy" disabled>复制结果</button><button class="btn btn-primary" id="dt_tool_run">调用</button>');
    var out = $("#dt_tool_out"), run = $("#dt_tool_run"), cp = $("#dt_tool_copy");
    cp.addEventListener("click", function () { copyPlain(out.textContent || "", "已复制结果"); });
    run.addEventListener("click", function () {
      var name = $("#dt_tool_name").value.trim(), args = $("#dt_tool_args").value.trim() || "{}";
      if (!name) { toast("请填写工具名", "err"); return; }
      try { JSON.parse(args); } catch (e) { toast("参数必须是合法 JSON 对象", "err"); return; }
      run.disabled = true; run.textContent = "调用中…"; out.textContent = "调用中…"; cp.disabled = true;
      api("/jiying/api/dingtalk/tool", { method: "POST", form: { name: name, args: args } }).then(function (r) {
        run.disabled = false; run.textContent = "调用";
        if (r.code === 200) {
          var text = r.data && r.data.result != null ? String(r.data.result) : "(无输出)";
          out.textContent = text || "(无输出)";
          out.style.color = ""; cp.disabled = false;
        } else {
          out.textContent = r.msg || r.message || "调用失败";
          out.style.color = "var(--err)";
        }
      }).catch(function () { run.disabled = false; run.textContent = "调用"; out.textContent = "调用失败"; });
    });
  }
  function toggleDingTalk() {
    var cfg = (state.dingtalk || {}).config || {};
    var url = cfg.enabled ? "/jiying/api/dingtalk/stop" : "/jiying/api/dingtalk/start";
    api(url, { method: "POST" }).then(function (r) {
      if (r.code === 200) { toast(cfg.enabled ? "连接器已停止" : "连接器已启动", "ok"); loadDingTalk(); }
      else toast(r.msg || r.message || "操作失败", "err");
    });
  }
  function probeDingTalk() {
    api("/jiying/api/dingtalk/probe", { method: "POST" }).then(function (r) {
      if (r.code === 200) {
        var text = (r.data && r.data.auth) || "{}";
        showModal("dws 登录状态", '<pre class="mono" style="white-space:pre-wrap;max-height:50vh;overflow:auto">' + esc(text) + "</pre>", '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button>');
      } else {
        toast(r.msg || r.message || "dws 检查失败", "err");
      }
    });
  }
