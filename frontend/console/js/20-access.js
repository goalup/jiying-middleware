/* 20-access.js: 接入状态与个人账号 AI 配置源分片（构建时按顺序拼接）。 */
  /* ---------- 接入系统 ---------- */
  var CONN_TAB = "app";
  var codeSendTimer = null;
  var accountAIState = { loaded: false, config: null, status: null, conversations: [], selected: [], query: "", error: "" };
  function accountAIText(key) {
    var dict = {
      "title": { zh: "个人账号 AI 自动回复", en: "Personal account AI auto-reply" },
      "hint": { zh: "默认关闭 · 以本人账号名义发送", en: "Off by default · replies as the account owner" },
      "notice": { zh: "仅主控可修改。个人账号 AI 使用全局单一模型与下方专用提示，不继承任何应用提示、模型覆盖或工具；独立开关会实际启动/停止轮询器，不影响应用接入。仅回复纯账号会话，应用归属会话永远由应用身份处理。", en: "Only owners can edit. Account AI uses the single global model and the dedicated prompt below with no app prompts, overrides, or tools. Its switch starts and stops its poller independently of app access. It replies only to account-only conversations; app-owned conversations are always handled with the app identity." },
      "switch": { zh: "启用个人账号自动回复（独立轮询）", en: "Enable personal account auto-reply (independent poller)" },
      "model": { zh: "使用模型", en: "Model" },
      "model_global": { zh: "全局单一模型", en: "single global model" },
      "stopped": { zh: "已停止", en: "Stopped" },
      "disabled": { zh: "自动回复已关闭", en: "Auto-reply is off" },
      "enabled": { zh: "自动回复已开启", en: "Auto-reply is on" },
      "running": { zh: "轮询运行中", en: "Polling" },
      "waiting": { zh: "等待账号登录", en: "Waiting for account sign-in" },
      "channel_off": { zh: "当前实例已停用账号通道", en: "Account channel is disabled on this instance" },
      "logged_out": { zh: "账号未登录", en: "Account signed out" },
      "last_poll": { zh: "最近轮询", en: "Last poll" },
      "last_reply": { zh: "最近成功回复", en: "Last reply" },
      "today": { zh: "今日回复", en: "Replies today" },
      "total": { zh: "累计回复", en: "Total replies" },
      "error": { zh: "最近错误", en: "Last error" },
      "scope": { zh: "回复范围", en: "Reply scope" },
      "scope_whitelist": { zh: "仅白名单会话", en: "Selected conversations only" },
      "scope_all": { zh: "全部私聊（群聊仅 @ 我）", en: "All direct chats (groups only when mentioned)" },
      "app": { zh: "应用归属会话由应用身份处理", en: "App-owned conversations use the app identity" },
      "prompt": { zh: "补充提示", en: "Additional prompt" },
      "prompt_ph": { zh: "可选：补充账号专用回复风格与边界，最多 4000 字", en: "Optional: tone and boundaries for this account, up to 4000 chars" },
      "daily": { zh: "每会话每日上限", en: "Daily limit per conversation" },
      "burst": { zh: "每会话每分钟上限", en: "Per-minute limit per conversation" },
      "whitelist": { zh: "白名单会话", en: "Selected conversations" },
      "search": { zh: "搜索会话、类型或 ID", en: "Search conversations, type or ID" },
      "empty": { zh: "当前账号暂无可用会话，或尚未加载会话列表。", en: "No conversations are available for this account yet." },
      "no_match": { zh: "没有匹配的白名单候选会话", en: "No matching conversations" },
      "builtin": { zh: "内置助手不可用", en: "Built-in assistant unavailable" },
      "save": { zh: "保存设置", en: "Save settings" },
      "check": { zh: "立即检查一次", en: "Check now" },
      "reload": { zh: "刷新", en: "Refresh" },
      "saved": { zh: "自动回复设置已保存", en: "Auto-reply settings saved" },
      "save_failed": { zh: "保存失败", en: "Save failed" },
      "checked": { zh: "已完成一次检查", en: "Check completed" },
      "check_failed": { zh: "检查失败", en: "Check failed" },
      "readonly": { zh: "当前角色只能查看，只有主控可编辑。", en: "Read-only for your role. Only owners can edit." },
      "unavailable": { zh: "会话列表不可用", en: "Conversations unavailable" },
      "direct": { zh: "私聊", en: "Direct" },
      "group": { zh: "群聊", en: "Group" },
      "app_type": { zh: "应用", en: "App" },
      "ineligible": { zh: "不可用", en: "unavailable" },
      "checks": { zh: "开启前检查", en: "Checks before enabling" },
      "check_pass": { zh: "通过", en: "Ready" },
      "check_fail": { zh: "待完成", en: "Needed" },
      "check_model_ok": { zh: "全局模型已配置", en: "Global model is configured" },
      "check_model_bad": { zh: "全局模型未配置", en: "Global model is not configured" },
      "check_whitelist_ok": { zh: "已选择白名单会话", en: "Whitelist conversations selected" },
      "check_whitelist_bad": { zh: "白名单模式需要至少选择一个会话", en: "Whitelist mode needs at least one conversation" },
      "check_scope_all": { zh: "全部私聊模式无需白名单", en: "All-direct mode does not need a whitelist" },
      "need_model": { zh: "开启前请先配置全局模型", en: "Configure the global model before enabling" },
      "need_whitelist": { zh: "开启前请至少选择一个白名单会话", en: "Select at least one whitelist conversation before enabling" },
      "need_channel": { zh: "个人账号通道未启用或未登录，无法开启自动回复", en: "The personal account channel is off or signed out, so auto-reply cannot be enabled" },
      "check_channel_ok": { zh: "个人账号通道已启用且已登录", en: "Account channel is enabled and signed in" },
      "check_channel_bad": { zh: "个人账号通道未启用或未登录", en: "Account channel is off or signed out" },
      "confirm_title": { zh: "确认开启个人账号自动回复", en: "Enable personal account auto-reply?" },
      "confirm_account": { zh: "账号：{email}", en: "Account: {email}" },
      "confirm_scope": { zh: "范围：{scope}", en: "Scope: {scope}" },
      "confirm_scope_all": { zh: "全部私聊（群聊仅 @ 我时回复）", en: "All direct chats (groups only when @mentioned)" },
      "confirm_scope_whitelist": { zh: "{n} 个会话（{names}）", en: "{n} conversations ({names})" },
      "confirm_scope_whitelist_more": { zh: "{n} 个会话（{names} 等）", en: "{n} conversations ({names}, etc.)" },
      "confirm_app": { zh: "应用归属会话不回复", en: "App-owned conversations will not be replied to" },
      "confirm_ok": { zh: "确认开启", en: "Enable" },
      "rules": { zh: "生效规则", en: "Effective rules" },
      "rules_whitelist": { zh: "仅回复白名单中的纯账号会话", en: "Reply only to selected account-only conversations" },
      "rules_all": { zh: "回复全部私聊；群聊仅在被 @ 时触发", en: "Reply to all direct chats; groups only when mentioned" },
      "rules_app": { zh: "应用归属会话始终由应用身份处理", en: "App-owned conversations always use the app identity" },
      "rules_limits": { zh: "每会话每日上限 {daily}，每分钟上限 {burst}", en: "Per conversation: {daily}/day and {burst}/minute" },
      "rules_send": { zh: "以本人账号名义发送；失败不会把错误发给对方", en: "Sends as the account owner; failures are not sent to the peer" },
      "preview": { zh: "试写预览", en: "Draft preview" },
      "preview_ph": { zh: "输入一条模拟来信，查看模型会如何回复（不会发送）", en: "Enter a sample incoming message to preview a reply (nothing is sent)" },
      "preview_hint": { zh: "仅调用全局模型，不发送消息，不写入水位或配额。可使用尚未保存的补充提示。", en: "Calls the global model only. No send, watermark, or quota writes. Uses the unsaved prompt." },
      "preview_run": { zh: "生成预览", en: "Preview reply" },
      "preview_empty": { zh: "请输入预览文本", en: "Enter preview text" },
      "preview_wait": { zh: "正在生成预览…", en: "Generating preview…" },
      "preview_ok": { zh: "预览完成", en: "Preview ready" },
      "preview_failed": { zh: "预览失败", en: "Preview failed" }
    };
    var item = dict[key] || { zh: key, en: key };
    return LANG === "en" ? item.en : item.zh;
  }

  function accountAIPollSummary(r) {
    if (!r) return "";
    return "检查=" + Number(r.checked || 0) + "，命中=" + Number(r.matched || 0) + "，回复=" + Number(r.replied || 0) + "，跳过=" + Number(r.skipped || 0);
  }

  function accountAIStatusText(st) {
    if (!st) return accountAIText("waiting");
    if (!st.account_channel_enabled) return accountAIText("channel_off");
    if (!st.logged_in) return accountAIText("logged_out");
    if (!st.enabled) return accountAIText("disabled");
    return st.running ? accountAIText("running") : accountAIText("stopped");
  }

  function accountAITypeLabel(type, builtin) {
    if (builtin) return accountAIText("builtin");
    if (type === "direct") return accountAIText("direct");
    if (type === "group") return accountAIText("group");
    if (type === "app") return accountAIText("app_type");
    return String(type || "-");
  }

  function accountAICollectDraft() {
    var cfg = accountAIState.config || {};
    var enabledEl = $("#accountAIEnabled");
    var modeEl = $("#accountAIMode");
    var promptEl = $("#accountAIPrompt");
    var dailyEl = $("#accountAIDaily");
    var burstEl = $("#accountAIBurst");
    return {
      enabled: enabledEl ? !!enabledEl.checked : !!cfg.enabled,
      mode: modeEl ? modeEl.value : (cfg.mode || "whitelist"),
      ids: (accountAIState.selected || []).slice().sort(),
      prompt: promptEl ? promptEl.value : (cfg.prompt || ""),
      daily: dailyEl ? dailyEl.value : String(cfg.daily_limit_per_conversation || 40),
      burst: burstEl ? burstEl.value : String(cfg.burst_limit_per_minute || 12)
    };
  }

  function accountAIEnableIssues(draft) {
    var issues = [];
    var st = accountAIState.status || {};
    if (!st.account_channel_enabled || !st.logged_in) issues.push(accountAIText("need_channel"));
    if (!st.model_configured) issues.push(accountAIText("need_model"));
    if ((draft.mode || "whitelist") !== "all_direct" && !(draft.ids && draft.ids.length)) {
      issues.push(accountAIText("need_whitelist"));
    }
    return issues;
  }

  function accountAICheckItems(draft) {
    var st = accountAIState.status || {};
    var items = [];
    var channelOk = !!(st.account_channel_enabled && st.logged_in);
    items.push({
      ok: channelOk,
      text: channelOk ? accountAIText("check_channel_ok") : accountAIText("check_channel_bad")
    });
    items.push({
      ok: !!st.model_configured,
      text: st.model_configured ? accountAIText("check_model_ok") : accountAIText("check_model_bad")
    });
    if ((draft.mode || "whitelist") === "all_direct") {
      items.push({ ok: true, text: accountAIText("check_scope_all") });
    } else {
      var n = (draft.ids || []).length;
      items.push({
        ok: n > 0,
        text: n > 0 ? (accountAIText("check_whitelist_ok") + "（" + n + "）") : accountAIText("check_whitelist_bad")
      });
    }
    return items;
  }

  function accountAIRulesLines(draft) {
    var lines = [];
    if ((draft.mode || "whitelist") === "all_direct") lines.push(accountAIText("rules_all"));
    else lines.push(accountAIText("rules_whitelist") + "（" + (draft.ids || []).length + "）");
    lines.push(accountAIText("rules_app"));
    lines.push(accountAIText("rules_limits").replace("{daily}", draft.daily || "40").replace("{burst}", draft.burst || "12"));
    lines.push(accountAIText("rules_send"));
    return lines;
  }

  function accountAIWhitelistNames(ids) {
    var byID = {};
    (accountAIState.conversations || []).forEach(function (item) {
      if (item && item.id != null) byID[String(item.id)] = item.name || item.id;
    });
    return (ids || []).map(function (id) { return String(byID[String(id)] || id || ""); }).filter(function (name) { return name; });
  }

  function accountAIConfirmBody(draft) {
    var st = accountAIState.status || {};
    var email = st.account_email || "-";
    var scope;
    if ((draft.mode || "whitelist") === "all_direct") {
      scope = accountAIText("confirm_scope_all");
    } else {
      var ids = draft.ids || [];
      var n = ids.length;
      var names = accountAIWhitelistNames(ids);
      var shown = names.slice(0, 2).join(LANG === "en" ? ", " : "、");
      var tpl = n > 2 ? "confirm_scope_whitelist_more" : "confirm_scope_whitelist";
      scope = accountAIText(tpl).replace("{n}", String(n)).replace("{names}", shown);
    }
    return [
      accountAIText("confirm_account").replace("{email}", email),
      accountAIText("confirm_scope").replace("{scope}", scope),
      accountAIText("rules_limits").replace("{daily}", draft.daily || "40").replace("{burst}", draft.burst || "12"),
      accountAIText("confirm_app")
    ].join("\n");
  }

  function renderAccountAIWizard() {
    var checks = $("#accountAIChecks");
    var rules = $("#accountAIRules");
    if (!checks && !rules) return;
    var draft = accountAICollectDraft();
    if (checks) {
      checks.innerHTML = '<div class="muted" style="font-size:12px;margin-bottom:6px">' + esc(accountAIText("checks")) + "</div>"
        + accountAICheckItems(draft).map(function (item) {
          return '<div style="font-size:12px;margin:4px 0">' + esc((item.ok ? accountAIText("check_pass") : accountAIText("check_fail")) + " · " + item.text) + "</div>";
        }).join("");
    }
    if (rules) {
      rules.innerHTML = '<div class="muted" style="font-size:12px;margin-bottom:6px">' + esc(accountAIText("rules")) + "</div>"
        + accountAIRulesLines(draft).map(function (line) {
          return '<div style="font-size:12px;margin:4px 0">· ' + esc(line) + "</div>";
        }).join("");
    }
  }

  function renderAccountAIPanel() {
    var box = $("#accountAIBody");
    if (!box) return;
    if (!accountAIState.loaded && !accountAIState.error) {
      box.innerHTML = '<div class="muted" style="font-size:12px">' + esc("加载自动回复设置…") + "</div>";
      return;
    }
    var cfg = accountAIState.config || {};
    var st = accountAIState.status || {};
    var editable = roleAllowed("master");
    var err = accountAIState.error || st.last_error || "";
    var statusBadge = st.enabled ? '<span class="badge badge-ok">' + esc(accountAIText("enabled")) + "</span>" : '<span class="badge badge-off">' + esc(accountAIText("disabled")) + "</span>";
    var h = '<div class="muted mb-8" style="font-size:12px">' + esc(accountAIText("notice")) + "</div>"
      + '<div id="accountAIChecks" class="mt-12" style="padding:10px 12px;border:1px solid var(--line);border-radius:8px"></div>'
      + '<div id="accountAIRules" class="mt-12" style="padding:10px 12px;border:1px solid var(--line);border-radius:8px"></div>'
      + '<div class="conn-state ' + (st.active ? "on" : "off") + '"><span class="dot ' + (st.active ? "on" : "off") + '"></span><div class="grow"><b>' + statusBadge + " " + esc(accountAIStatusText(st)) + '</b><div class="muted">' + esc(st.account_email || "-") + " · " + esc(accountAIText("last_poll")) + ": " + esc(st.last_poll_at || "-") + "</div></div></div>"
      + '<div class="kv mt-12"><span class="k">' + esc(accountAIText("model")) + '</span><span class="v">' + esc(st.model || "-") + "（" + esc(accountAIText("model_global")) + "）</span></div>"
      + '<div class="kv mt-12"><span class="k">' + esc(accountAIText("last_reply")) + '</span><span class="v">' + esc(st.last_reply_at || "-") + '</span></div>'
      + '<div class="kv"><span class="k">' + esc(accountAIText("today")) + '</span><span class="v">' + esc(st.today_reply_count || 0) + '</span></div>'
      + '<div class="kv"><span class="k">' + esc(accountAIText("total")) + '</span><span class="v">' + esc(st.total_replies || 0) + '</span></div>'
      + (err ? '<div class="muted mt-8" style="font-size:12px;color:var(--err)">' + esc(accountAIText("error")) + ": " + esc(err) + "</div>" : "")
      + (editable ? "" : '<div class="muted mt-8" style="font-size:12px">' + esc(accountAIText("readonly")) + "</div>")
      + '<div class="mt-12"><label class="rl-switch"><input class="form-check-input" id="accountAIEnabled" type="checkbox"' + (cfg.enabled ? " checked" : "") + (editable ? "" : " disabled") + '> <span>' + esc(accountAIText("switch")) + "</span></label></div>"
      + '<div class="field mt-12"><label>' + esc(accountAIText("scope")) + '</label><select class="select" id="accountAIMode"' + (editable ? "" : " disabled") + '>'
      + '<option value="whitelist"' + (cfg.mode !== "all_direct" ? " selected" : "") + ">" + esc(accountAIText("scope_whitelist")) + "</option>"
      + '<option value="all_direct"' + (cfg.mode === "all_direct" ? " selected" : "") + ">" + esc(accountAIText("scope_all")) + "</option></select></div>"
      + '<div class="field mt-12"><label>' + esc(accountAIText("prompt")) + '</label><textarea class="input" id="accountAIPrompt" rows="3" maxlength="4000" placeholder="' + esc(accountAIText("prompt_ph")) + '"' + (editable ? "" : " disabled") + ">" + esc(cfg.prompt || "") + "</textarea></div>"
      + '<div class="input-row mt-12"><div class="field" style="flex:1"><label>' + esc(accountAIText("daily")) + '</label><input class="input" id="accountAIDaily" type="number" min="1" max="200" value="' + esc(cfg.daily_limit_per_conversation || 40) + '"' + (editable ? "" : " disabled") + '></div>'
      + '<div class="field" style="flex:1"><label>' + esc(accountAIText("burst")) + '</label><input class="input" id="accountAIBurst" type="number" min="1" max="60" value="' + esc(cfg.burst_limit_per_minute || 12) + '"' + (editable ? "" : " disabled") + "></div></div>"
      + '<div class="panel-head mt-12" style="padding-left:0;padding-right:0"><h3>' + esc(accountAIText("whitelist")) + '</h3><input class="input" id="accountAISearch" type="search" placeholder="' + esc(accountAIText("search")) + '" value="' + esc(accountAIState.query) + '" style="max-width:230px"></div>'
      + '<div id="accountAIConvs" class="mt-8"></div>'
      + '<div class="field mt-12"><label>' + esc(accountAIText("preview")) + '</label><textarea class="input" id="accountAIPreviewText" rows="3" maxlength="1000" placeholder="' + esc(accountAIText("preview_ph")) + '"' + (editable ? "" : " disabled") + "></textarea></div>"
      + '<div class="muted" style="font-size:12px">' + esc(accountAIText("preview_hint")) + "</div>"
      + '<div id="accountAIPreviewOut" class="mt-8" style="font-size:12px;white-space:pre-wrap"></div>'
      + '<div class="input-row mt-12"><button class="btn btn-primary" id="accountAISave"' + (editable ? "" : " disabled") + ">" + esc(accountAIText("save")) + '</button><button class="btn btn-ghost" id="accountAIPreview"' + (editable ? "" : " disabled") + ">" + esc(accountAIText("preview_run")) + '</button><button class="btn btn-ghost" id="accountAICheck"' + (roleAllowed("ops") ? "" : " disabled") + ">" + esc(accountAIText("check")) + '</button><button class="btn btn-ghost" id="accountAIReload">' + esc(accountAIText("reload")) + "</button></div>";
    box.innerHTML = h;
    renderAccountAIConversations();
    renderAccountAIWizard();
    bindAccountAIPanel();
  }

  function renderAccountAIConversations() {
    var box = $("#accountAIConvs");
    if (!box) return;
    var selected = {};
    (accountAIState.selected || []).forEach(function (id) { selected[id] = true; });
    var query = String(accountAIState.query || "").trim().toLowerCase();
    var items = (accountAIState.conversations || []).filter(function (item) {
      if (item.is_builtin_assistant) return false;
      if (item.channel === "app" || item.app_known) return false;
      if (!query) return true;
      return String(item.name || "").toLowerCase().indexOf(query) >= 0 || String(item.id || "").toLowerCase().indexOf(query) >= 0 || String(item.type || "").toLowerCase().indexOf(query) >= 0;
    });
    if (!accountAIState.conversations || !accountAIState.conversations.length) {
      box.innerHTML = '<div class="muted" style="font-size:12px">' + esc(accountAIState.error || accountAIText("empty")) + "</div>";
      return;
    }
    if (!items.length) {
      box.innerHTML = '<div class="muted" style="font-size:12px">' + esc(accountAIText("no_match")) + "</div>";
      return;
    }
    box.innerHTML = items.map(function (item) {
      var id = String(item.id || "");
      var checked = !!selected[id];
      return '<label class="account-ai-conv" style="display:flex;gap:8px;align-items:flex-start;padding:6px 0;border-bottom:1px solid var(--line)">'
        + '<input type="checkbox" data-account-ai-conv="' + esc(id) + '"' + (checked ? " checked" : "") + (roleAllowed("master") ? "" : " disabled") + ' style="margin-top:3px">'
        + '<span style="min-width:0;flex:1"><b style="display:block;font-size:12px">' + esc(item.name || item.id || "未命名会话") + '</b><span class="muted" style="font-size:11px">'
        + esc(accountAITypeLabel(item.type, false)) + " · " + esc(item.member_count || 0) + " 人 · " + esc(item.last_active_at || item.last_message_at || "-")
        + (item.eligible ? "" : " · " + esc(item.note || accountAIText("ineligible"))) + "</span></span></label>";
    }).join("");
    $$("#accountAIConvs [data-account-ai-conv]").forEach(function (input) {
      input.addEventListener("change", function () {
        var id = input.getAttribute("data-account-ai-conv") || "";
        var next = accountAIState.selected.filter(function (item) { return item !== id; });
        if (input.checked && id) next.push(id);
        accountAIState.selected = next;
        renderAccountAIWizard();
      });
    });
  }

  function loadAccountAISettings(cb) {
    api("/jiying/api/account-ai/config").then(function (r) {
      if (r.code !== 200) {
        accountAIState.loaded = true;
        accountAIState.error = r.msg || accountAIText("unavailable");
        renderAccountAIPanel();
        if (cb) cb();
        return;
      }
      accountAIState.config = (r.data && r.data.config) || {};
      accountAIState.status = (r.data && r.data.status) || {};
      accountAIState.selected = (accountAIState.config.whitelist || accountAIState.config.Whitelist || []).slice();
      accountAIState.selected = accountAIState.selected.map(function (id) { return String(id); }).filter(function (id) { return id; }).sort();
      api("/jiying/api/account-ai/conversations").then(function (cr) {
        accountAIState.loaded = true;
        accountAIState.conversations = cr.code === 200 && cr.data && cr.data.conversations ? cr.data.conversations : [];
        accountAIState.error = cr.code === 200 ? "" : (cr.msg || accountAIText("unavailable"));
        renderAccountAIPanel();
        if (cb) cb();
      }).catch(function () {
        accountAIState.loaded = true;
        accountAIState.error = accountAIText("unavailable");
        renderAccountAIPanel();
        if (cb) cb();
      });
    }).catch(function () {
      accountAIState.loaded = true;
      accountAIState.error = accountAIText("unavailable");
      renderAccountAIPanel();
      if (cb) cb();
    });
  }

  function bindAccountAIPanel() {
    var search = $("#accountAISearch");
    if (search) {
      search.addEventListener("input", function () {
        accountAIState.query = search.value || "";
        renderAccountAIConversations();
      });
    }
    var reload = $("#accountAIReload");
    if (reload) reload.addEventListener("click", function () { loadAccountAISettings(); });
    function accountAIPostConfig(draft, saveBtn) {
      if (saveBtn) saveBtn.disabled = true;
      api("/jiying/api/account-ai/config", { method: "POST", form: {
        enabled: draft.enabled ? "true" : "false",
        mode: draft.mode || "whitelist",
        whitelist: JSON.stringify(draft.ids || []),
        allow_app_conversations: "false",
        prompt: draft.prompt || "",
        daily_limit_per_conversation: draft.daily || "40",
        burst_limit_per_minute: draft.burst || "12"
      } }).then(function (r) {
        if (saveBtn) saveBtn.disabled = false;
        if (r.code === 200) {
          toast(accountAIText("saved"), "ok");
          accountAIState.config = (r.data && r.data.config) || accountAIState.config;
          accountAIState.status = (r.data && r.data.status) || accountAIState.status;
          accountAIState.selected = ((accountAIState.config && (accountAIState.config.whitelist || accountAIState.config.Whitelist)) || []).slice().map(function (id) { return String(id); }).filter(function (id) { return id; }).sort();
          accountAIState.error = "";
          renderAccountAIPanel();
        } else toast(r.msg || accountAIText("save_failed"), "err");
      }).catch(function () {
        if (saveBtn) saveBtn.disabled = false;
        toast(accountAIText("save_failed"), "err");
      });
    }
    var enabled = $("#accountAIEnabled");
    if (enabled) {
      enabled.addEventListener("change", function () {
        if (enabled.checked) {
          var issues = accountAIEnableIssues(accountAICollectDraft());
          if (issues.length) {
            enabled.checked = false;
            toast(issues[0], "err");
          }
        }
        renderAccountAIWizard();
      });
    }
    ["accountAIMode", "accountAIDaily", "accountAIBurst"].forEach(function (id) {
      var el = $("#" + id);
      if (el) el.addEventListener("change", renderAccountAIWizard);
      if (el) el.addEventListener("input", renderAccountAIWizard);
    });
    var save = $("#accountAISave");
    if (save) {
      save.addEventListener("click", function () {
        if (!roleAllowed("master")) { toast(accountAIText("readonly"), "err"); return; }
        var draft = accountAICollectDraft();
        if (draft.enabled) {
          var issues = accountAIEnableIssues(draft);
          if (issues.length) { toast(issues[0], "err"); return; }
          var wasEnabled = !!(accountAIState.config && accountAIState.config.enabled);
          if (!wasEnabled) {
            confirmDialog(accountAIText("confirm_title"), accountAIConfirmBody(draft), accountAIText("confirm_ok"), function () {
              accountAIPostConfig(draft, save);
            }, function () {
              var el = $("#accountAIEnabled");
              if (el) el.checked = wasEnabled;
              renderAccountAIWizard();
            });
            return;
          }
        }
        accountAIPostConfig(draft, save);
      });
    }
    var preview = $("#accountAIPreview");
    if (preview) {
      preview.addEventListener("click", function () {
        if (!roleAllowed("master")) { toast(accountAIText("readonly"), "err"); return; }
        var textEl = $("#accountAIPreviewText");
        var text = textEl ? String(textEl.value || "").trim() : "";
        if (!text) { toast(accountAIText("preview_empty"), "err"); return; }
        if (text.length > 1000) { toast(accountAIText("preview_failed"), "err"); return; }
        var out = $("#accountAIPreviewOut");
        preview.disabled = true;
        if (out) out.textContent = accountAIText("preview_wait");
        api("/jiying/api/account-ai/preview", { method: "POST", form: {
          text: text,
          prompt: $("#accountAIPrompt") ? $("#accountAIPrompt").value : ""
        }, timeout: 180000 }).then(function (r) {
          preview.disabled = false;
          if (r.code === 200 && r.data && r.data.reply != null) {
            if (out) out.textContent = String(r.data.reply);
            toast(accountAIText("preview_ok"), "ok");
          } else {
            if (out) out.textContent = r.msg || accountAIText("preview_failed");
            toast(r.msg || accountAIText("preview_failed"), "err");
          }
        }).catch(function () {
          preview.disabled = false;
          if (out) out.textContent = accountAIText("preview_failed");
          toast(accountAIText("preview_failed"), "err");
        });
      });
    }
    var check = $("#accountAICheck");
    if (check) {
      check.addEventListener("click", function () {
        check.disabled = true;
        api("/jiying/api/account-ai/poll", { method: "POST", form: {}, timeout: 180000 }).then(function (r) {
          check.disabled = false;
          if (r.code === 200) {
            toast(accountAIText("checked") + " · " + accountAIPollSummary(r.data), "ok");
            loadAccountAISettings();
          } else toast(r.msg || accountAIText("check_failed"), "err");
        }).catch(function () {
          check.disabled = false;
          toast(accountAIText("check_failed"), "err");
        });
      });
    }
  }
