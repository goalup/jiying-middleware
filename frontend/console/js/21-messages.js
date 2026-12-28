/* 21-messages.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 消息收发 ---------- */
  function startChatTimer() {
    clearInterval(state.interval);
    state.interval = setInterval(function () { if (state.conv) loadChat(); }, 8000);
  }
  function renderChat() {
    // 进入消息页时保留上次选中的会话，状态轮询和切换页面不再把对话框清空。
    state.chatEpoch += 1;
    state.chatRequest += 1;
    var keepID = state.chatConvID || (state.conv && state.conv.id) || "";
    state.convs = []; state.conv = null; state.msgs = [];
    var cont = $("#view-chat");
    cont.innerHTML = '<div class="page-head"><div><span class="eyebrow">MESSAGES / 03</span><h2>消息收发</h2><p>选择会话查看消息并发送内容</p></div></div>'
      + '<div class="chat-grid">'
      + '<div class="panel"><div class="panel-head"><h3>会话</h3><input class="input" id="convSearch" type="search" placeholder="' + esc(t("chat.search")) + '" aria-label="' + esc(t("chat.search")) + '" style="max-width:96px;margin-left:auto"><select class="select" id="convAppFilter" aria-label="' + esc(t("chat.filter.title")) + '" style="max-width:108px"></select></div><div class="panel-body" id="convList">' + loadingState() + '</div></div>'
      + '<div class="panel" style="display:flex;flex-direction:column"><div class="panel-head"><h3>消息</h3><span class="hint" id="chatTitle"></span><select class="select" id="chatAccountSelect" style="max-width:250px;margin-left:auto"><option>加载账号中…</option></select></div>'
      + '<div class="chat-peer" id="chatPeer" hidden></div>'
      + '<div class="panel-body" style="flex:1;display:flex;flex-direction:column"><div class="chat-stream" id="chatStream">' + emptyState("message", "选择一个会话", "从会话列表中选择，即可查看历史消息并发送内容。") + "</div>"
      + '<div class="muted" id="chatCap" style="font-size:12px;margin-top:8px">选择会话后显示可用发送身份</div>'
      + '<div class="input-row mt-8 chat-compose"><select class="select" id="chatIdentity" style="width:126px" title="发送身份"><option value="auto">身份 · 自动</option><option value="app">身份 · 应用</option><option value="user">身份 · 用户</option></select><input class="input" id="chatInput" placeholder="输入消息，回车或点击发送"><button class="btn btn-ghost" id="chatMedia" disabled title="发送图片、文件、Markdown、卡片或图表">媒体 / 卡片</button><button class="btn btn-ghost" id="chatPreview">预演</button><button class="btn btn-primary" id="chatSend">发送</button></div>'
      + '<div class="input-row mt-8" style="align-items:center"><input class="input" id="chatReplyTo" placeholder="回复消息 ID（可选）" style="max-width:220px">'
      + '<select class="select" id="chatAppPick" style="max-width:300px;display:none" title="未知归属会话可指定接入应用发送"></select>'
      + '<span class="hint" id="chatUnknownHint" style="display:none">归属未知：主控指定已接入应用后，可以应用身份发送</span></div>'
      + "</div></div></div>";
    loadConvs(keepID);
    loadChatAccounts();
    $("#chatSend").addEventListener("click", function () { sendChat(false); });
    $("#chatPreview").addEventListener("click", function () { sendChat(true); });
    $("#chatMedia").addEventListener("click", openChatMediaModal);
    $("#chatAppPick").addEventListener("change", function () { if (state.chatCaps) applyChatCapabilityButtons(state.chatCaps); });
    $("#chatInput").addEventListener("keydown", function (e) { if (e.key === "Enter") sendChat(false); });
  }

  function loadChatAccounts() {
    var epoch = state.chatEpoch;
    api("/jiying/api/connections").then(function (r) {
      if (epoch !== state.chatEpoch) return;
      var select = $("#chatAccountSelect");
      if (!select) return;
      if (r.code !== 200) { select.innerHTML = '<option value="">账号状态加载失败，点「刷新」重试</option>'; return; }
      var accounts = r.data && r.data.accounts ? r.data.accounts : [];
      state.accounts = accounts;
      if (r.data && r.data.account) state.account = r.data.account;
      if (r.data && r.data.app) state.app = r.data.app;
      state.apps = r.data && r.data.apps ? r.data.apps : [];
      paintConvFilter();
      if (state.chatCaps) paintChatAppPicker(state.chatCaps);
      if (!accounts.length) {
        select.innerHTML = '<option value="">请先在接入系统登录账号</option>';
        return;
      }
      select.innerHTML = accounts.map(function (a) {
        var label = (a.nickname ? a.nickname + " · " : "") + a.email;
        return '<option value="' + esc(a.email) + '"' + (a.active ? " selected" : "") + '>' + esc(label) + (a.logged_in ? " · 已登录" : "") + "</option>";
      }).join("");
      select.addEventListener("change", function () {
        if (!select.value) return;
        select.disabled = true;
        api("/jiying/api/connections/account/select", { method: "POST", form: { email: select.value } }).then(function (result) {
           if (result.code === 200) { toast("已切换账号", "ok"); state.chatEpoch += 1; state.chatConvID = ""; state.conv = null; state.msgs = []; loadConvs(); }
          else toast(result.msg || "账号切换失败", "err");
        }).finally(function () { select.disabled = false; });
      });
    });
  }

  // convAppMeta 把后端补充的 relay_* 归属字段解析成前端可直接展示的应用信息。
  function convAppMeta(c) {
    if (!c) return null;
    var id = String(c.relay_app_id || "").trim();
    if (!id) return null;
    var known = state.apps.filter(function (a) { return String(a.app_id || "") === id; })[0] || {};
    var cached = state.appNames[id] || {};
    var name = c.relay_app_name || known.name || cached.name || shortID(id);
    var avatar = known.avatar_url || cached.avatar || "";
    return { id: id, name: name, avatar: avatar, online: c.relay_app_online !== false && known.online !== false, configured: c.relay_app_configured !== false };
  }
  function convAccount(c) {
    return !!c && !convAppMeta(c) && (c.relay_channel === "account" || c.relay_account === true);
  }
  // convKindLabel 用会话类型与成员数区分同名会话，例如「群 · 12 人」「私聊」。
  function convKindLabel(c) {
    var kind = String(c && c.type || "").toLowerCase();
    var n = Number(c && c.member_count || 0);
    if (kind === "group" || kind === "topic") {
      var base = kind === "topic" ? (LANG === "en" ? "Topic" : "话题") : t("chat.group");
      return n > 0 ? base + " · " + n + (LANG === "en" ? "" : " 人") : base;
    }
    if (kind === "app" || kind === "direct" || kind === "dm") return t("chat.dm");
    return "";
  }
  function convOwnLabel(c) {
    var meta = convAppMeta(c);
    if (meta) {
      if (meta.configured === false) return meta.name + " · " + t("chat.appMissing");
      return meta.name + (meta.online ? "" : " · " + t("chat.appOffline"));
    }
    return convAccount(c) ? t("chat.account") : t("chat.unassigned");
  }
  function convVisible(c) {
    var f = state.convFilter;
    if (!f) return true;
    var meta = convAppMeta(c);
    if (f === "__none__") return !meta && !convAccount(c);
    if (f === "__account__") return !meta && convAccount(c);
    return !!meta && meta.id === f;
  }
  function paintConvFilter() {
    var sel = $("#convAppFilter");
    if (!sel) return;
    var counts = {};
    var missing = {};
    var unowned = 0;
    var account = 0;
    (state.convs || []).forEach(function (c) {
      var meta = convAppMeta(c);
      if (!meta) {
        if (convAccount(c)) account += 1;
        else unowned += 1;
      } else {
        counts[meta.id] = (counts[meta.id] || 0) + 1;
        if (meta.configured === false) missing[meta.id] = meta.name;
      }
    });
    var seen = {};
    var html = '<option value="">' + esc(t("chat.allApps")) + "</option>";
    (state.apps || []).forEach(function (a) {
      var id = String(a.app_id || "");
      if (!id || seen[id]) return;
      // 离线且没有会话的应用不进入筛选，避免「全部应用」出现一串 (0)。
      if (a.online === false && !counts[id]) return;
      seen[id] = true;
      var name = a.name || state.appNames[id] && state.appNames[id].name || shortID(id);
      html += '<option value="' + esc(id) + '">' + esc(name) + " (" + (counts[id] || 0) + ")</option>";
    });
    Object.keys(counts).forEach(function (id) {
      if (seen[id]) return;
      var label = missing[id] ? missing[id] + " · " + t("chat.appMissing") : shortID(id);
      html += '<option value="' + esc(id) + '">' + esc(label) + " (" + counts[id] + ")</option>";
    });
    if (account) html += '<option value="__account__">' + esc(t("chat.account")) + " (" + account + ")</option>";
    html += '<option value="__none__">' + esc(t("chat.unassigned")) + " (" + unowned + ")</option>";
    sel.innerHTML = html;
    var want = state.convFilter;
    if (want && want !== "__none__" && want !== "__account__" && !seen[want]) {
      var extra = counts[want] ? want : "";
      if (!extra) { state.convFilter = ""; want = ""; }
    }
    sel.value = want || "";
    sel.onchange = function () {
      state.convFilter = sel.value;
      renderConvs();
    };
  }
  function convMatches(c) {
    var q = String(state.convQuery || "").trim().toLowerCase();
    if (!q) return true;
    var meta = convAppMeta(c);
    var peer = c.peer || c.user || c.target || c.contact || {};
    var parts = [c.name, c.title, c.id, pickDisplayName(peer, ""), peer.id, peer.email, meta && meta.name, meta && meta.id];
    (c.members || []).forEach(function (m) {
      if (!m) return;
      parts.push(m.id, m.nickname, m.name, m.email);
    });
    return parts.join(" ").toLowerCase().indexOf(q) >= 0;
  }
  function renderConvs() {
    var box = $("#convList");
    if (!box) return;
    paintConvFilter();
    var list = state.convs || [];
    if (!list.length) { box.innerHTML = emptyState("message", "暂无会话", "收到或发起会话后，会在这里列出。"); return; }
    var visible = [];
    list.forEach(function (c, i) {
      if (convVisible(c) && convMatches(c)) visible.push(i);
    });
    if (!visible.length) { box.innerHTML = emptyState("message", state.convQuery ? t("chat.noMatch") : t("chat.filter.empty"), ""); return; }
    var nameCounts = {};
    visible.forEach(function (i) {
      var c = list[i];
      var peer = c.peer || c.user || c.target || c.contact || {};
      var base = c.name || c.title || pickDisplayName(peer, "") || c.id;
      nameCounts[base] = (nameCounts[base] || 0) + 1;
    });
    var limit = Math.max(Number(state.convLimit) || 60, 60);
    var selectedAt = -1;
    if (state.conv) {
      for (var k = 0; k < visible.length; k++) {
        if (list[visible[k]] && String(list[visible[k]].id) === String(state.conv.id)) { selectedAt = k; break; }
      }
      if (selectedAt >= limit) limit = selectedAt + 1;
    }
    var rows = [];
    visible.slice(0, limit).forEach(function (i) {
      var c = list[i];
      var peer = c.peer || c.user || c.target || c.contact || {};
      var name = c.name || c.title || pickDisplayName(peer, "") || c.id;
      var baseName = name;
      var meta = convAppMeta(c);
      // 同名会话优先追加所属应用名，便于区分同一群在不同应用下的入口；
      // 应用名相同或缺失时再追加短 ID。
      if (nameCounts[name] > 1) {
        var parts = [];
        if (meta && meta.name && meta.name !== name) parts.push(meta.name);
        var kind = convKindLabel(c);
        if (kind) parts.push(kind);
        parts.push(shortID(c.id));
        name = name + " · " + parts.join(" · ");
      }
      var active = state.conv && state.conv.id === c.id;
      // 会话头像不能回退到当前选中应用的图标：多应用混排时会把所有无头像会话
      // 显示成同一个应用头像，看起来像随机错配。应用归属由下方 appLine 单独展示。
      var av = pickConversationAvatar(c);
      var own = convOwnLabel(c);
      var sameName = !!meta && meta.configured !== false && String(meta.name || "").trim() === String(baseName || "").trim();
      var appLine = "";
      if (meta && meta.configured === false) {
        appLine = '<span class="conv-app-line conv-app-none" title="' + esc(t("chat.appMissing")) + '">' + esc(own) + "</span>";
      } else if (meta && !sameName) {
        appLine = '<span class="conv-app-line" title="' + esc(t("chat.app") + "：" + own) + '">' + avatarHTML(meta.avatar, meta.name, "conv-app-av") + '<span class="conv-app-name">' + esc(own) + "</span></span>";
      } else if (meta && !meta.online) {
        appLine = '<span class="conv-app-line conv-app-none" title="' + esc(t("chat.appOffline")) + '">' + esc(t("chat.appOffline")) + "</span>";
      } else if (!meta && convAccount(c)) {
        appLine = '<span class="conv-app-line conv-app-account" title="' + esc(t("chat.account")) + '">' + esc(t("chat.account")) + "</span>";
      } else if (!meta) {
        appLine = '<span class="conv-app-line conv-app-none" title="' + esc(t("chat.noAssignment")) + '">' + esc(t("chat.unassigned")) + "</span>";
      }
      var tip = name + (own && own !== name && !sameName ? " · " + own : "");
      rows.push('<button type="button" class="conv-item' + (active ? " active" : "") + '" data-conv-index="' + i + '" title="' + esc(tip) + '">' + avatarHTML(av, name, "conv-avatar") + '<span class="conv-main"><span class="cname">' + esc(name) + "</span>" + appLine + "</span></button>");
    });
    var more = "";
    if (visible.length > limit) {
      more = '<button type="button" class="btn btn-sm" id="convMore">' + esc(t("chat.loadMore")) + (visible.length - limit) + ')</button>';
    }
    box.innerHTML = rows.join("") + more;
    $$("[data-conv-index]", box).forEach(function (item) {
      item.addEventListener("click", function () { pickConv(Number(item.getAttribute("data-conv-index"))); });
    });
    var moreBtn = $("#convMore");
    if (moreBtn) moreBtn.addEventListener("click", function () { state.convLimit = limit + 60; renderConvs(); });
    hydrateIcons();
  }
  function bindConvSearch() {
    var input = $("#convSearch");
    if (!input) return;
    input.value = state.convQuery || "";
    input.oninput = function () {
      state.convQuery = input.value;
      state.convLimit = 60;
      renderConvs();
    };
  }
  function loadConvs(restoreID) {
    bindConvSearch();
    var epoch = state.chatEpoch;
    api("/jiying/api/conversations").then(function (r) {
      if (epoch !== state.chatEpoch) return;
      if (r.code !== 200) { errorState($("#convList"), "message", r.code === 403 ? "权限不足" : "会话加载失败", r.msg || r.message, loadConvs); return; }
      var loaded = r.data && r.data.conversations ? r.data.conversations : [];
      var seenIDs = {};
      state.convs = loaded.filter(function (c) {
        var id = String(c && c.id || "");
        if (!id || seenIDs[id]) return false;
        seenIDs[id] = true;
        return true;
      });
      var want = restoreID || state.chatConvID;
      if (want) {
        var hit = (state.convs || []).filter(function (c) { return String(c.id) === String(want); })[0];
        if (hit && !convVisible(hit)) state.convFilter = "";
      }
      state.convLimit = 60;
      renderConvs();
      if (want) {
        for (var k = 0; k < state.convs.length; k++) {
          if (String(state.convs[k].id) === String(want)) { pickConv(k); break; }
        }
      }
    }).catch(function () { errorState($("#convList"), "message", "会话列表加载失败", "网络异常，请检查服务状态。", loadConvs); });
  }

  function pickConv(i) {
    var c = state.convs[i];
    if (!c) return;
    state.conv = c;
    state.chatConvID = c.id;
    state.msgs = [];
    $$(".conv-item").forEach(function (item) {
      item.classList.toggle("active", Number(item.getAttribute("data-conv-index")) === i);
    });
    var titleName = c.name || "会话";
    var own = convOwnLabel(c);
    $("#chatTitle").textContent = own && own !== titleName ? titleName + " · " + own : titleName;
    state.chatProfile = null;
    renderChatPeer();
    loadChat();
    loadChatCapabilities();
    loadConvProfile(c);
    startChatTimer();
  }
  // capsReasonText 在英文模式下翻译后端返回的中文原因片段，应用名等用户数据保持原样。
  function capsReasonText(reason) {
    var raw = String(reason || "");
    if (!raw || LANG !== "en") return raw;
    return raw.split("；").map(function (part) {
      var key = part.trim();
      return i18nTranslate(key) || key;
    }).join("; ");
  }
  function loadChatCapabilities() {
    if (!state.conv) return;
    var convID = state.conv.id;
    state.chatCaps = null;
    var el = $("#chatCap");
    if (el) el.textContent = "正在检查可用发送身份…";
    api("/jiying/api/conversation/capabilities?conversation_id=" + encodeURIComponent(convID)).then(function (r) {
      if (!state.conv || state.conv.id !== convID) return;
      if (r.code !== 200 || !r.data) {
        if (el) el.textContent = r.msg || "可用身份检查失败，发送时会再次校验";
        setChatIdentityAvailability(null);
        applyChatCapabilityButtons(null);
        return;
      }
      state.chatCaps = r.data;
      var caps = r.data;
      setChatIdentityAvailability(caps);
      if (!el) return;
      var can = [];
      if (caps.can_send_as_app) can.push(t("chat.app"));
      if (caps.can_send_as_user) can.push(t("chat.user"));
      var route = caps.app_known
        ? t("chat.app") + (LANG === "en" ? ": " : "：") + (caps.app_name || shortID(caps.app_id))
        : caps.channel === "account"
          ? t("chat.account") + (caps.account_email ? (LANG === "en" ? ": " : "：") + caps.account_email : "")
          : t("chat.noAssignment");
      if (caps.app_known && !caps.app_online) route += " · " + t("chat.appOffline");
      var reason = capsReasonText(caps.reason);
      paintChatAppPicker(caps);
      var pickSel = $("#chatAppPick"), hasPick = false;
      if (pickSel) {
        Array.prototype.forEach.call(pickSel.options, function (o) { if (o.value) hasPick = true; });
      }
      var canPick = caps.channel !== "account" && !caps.app_known && roleAllowed("master") && hasPick;
      if (can.length) {
        el.textContent = route + " · " + t("chat.canSend") + can.join(" / ") + (reason ? " · " + reason : "");
        el.style.color = "";
      } else if (canPick) {
        el.textContent = route + " · 请在下方选择发送应用" + (reason ? " · " + reason : "");
        el.style.color = "";
      } else {
        el.textContent = route + " · " + t("chat.noIdentity") + (reason ? " · " + reason : "");
        el.style.color = "var(--err)";
      }
      applyChatCapabilityButtons(caps);
    }).catch(function () {
      if (el) el.textContent = "可用身份检查失败，发送时会再次校验";
      setChatIdentityAvailability(null);
      applyChatCapabilityButtons(null);
    });
  }
  function setChatIdentityAvailability(caps) {
    var sel = $("#chatIdentity");
    if (!sel) return;
    Array.prototype.forEach.call(sel.options, function (o) {
      if (o.value === "app") o.disabled = caps ? !caps.can_send_as_app : false;
      if (o.value === "user") o.disabled = caps ? !caps.can_send_as_user : false;
    });
    var allowed = caps
      ? (caps.can_send_as_app ? "app" : caps.can_send_as_user ? "user" : "")
      : "";
    if (allowed) {
      sel.value = allowed;
    } else if (caps) {
      sel.value = "auto";
    }
  }

  function loadChat() {
    if (!state.conv) return;
    var epoch = state.chatEpoch;
    var convID = state.conv.id;
    var request = ++state.chatRequest;
    api("/jiying/api/messages?conversation_id=" + encodeURIComponent(convID)).then(function (r) {
      if (epoch !== state.chatEpoch || request !== state.chatRequest || !state.conv || state.conv.id !== convID) return;
      if (r.code !== 200) { toast(r.msg || "消息加载失败", "err"); return; }
      var msgs = r.data && r.data.messages ? r.data.messages : [];
      state.msgs = msgs;
      if (r.data && (r.data.members || r.data.peer) && state.conv && state.conv.id === convID) {
        var profile = {
          conversation_id: convID, channel: "app",
          members: r.data.members || [], peer: r.data.peer || null,
          avatar: r.data.peer && r.data.peer.avatar || ""
        };
        if (!state.chatProfile || !state.chatProfile.members || !state.chatProfile.members.length) state.chatProfile = profile;
        var avChanged = mergeConvProfile(state.conv, profile);
        renderChatPeer();
        if (avChanged) renderConvs();
      }
      renderMsgs();
    });
  }

  function renderMsgs() {
    var box = $("#chatStream");
    if (!box) return;
    // 用户正在向上翻阅历史时不要每次轮询都强行拉回底部。
    var pinned = box.scrollHeight - box.scrollTop - box.clientHeight < 80;
    var prevTop = box.scrollTop;
    if (!state.msgs.length) { box.innerHTML = emptyState("message", "暂无消息", "在下方输入框发送内容，中间件会按功能或 Agent 自动回复。"); return; }
    var acct = state.account || {};
    var conv = state.conv || {};
    var convMeta = convAppMeta(conv);
    var members = memberIndex(conv);
    var convAv = pickConversationAvatar(conv);
    if (!convAv && state.chatProfile && state.chatProfile.avatar) convAv = state.chatProfile.avatar;
    box.innerHTML = state.msgs.map(function (m) {
      var body = m.body || {};
      var isMarkdown = body.type === "markdown";
      var content = "";
      if (typeof body === "string") content = body;
      else if (body.type === "text") content = body.content || body.text || "";
      else if (body.type === "image") content = "[图片]";
      else if (body.type === "file") content = "[文件] " + (body.name || body.filename || "");
      else content = m.summary || body.content || body.text || (body.type ? "[" + body.type + "]" : "");
      var sender = (m.sender && typeof m.sender === "object") ? m.sender : {};
      var senderType = String(sender.type || "");
      var senderID = String(sender.id || "");
      var member = members[senderID] || null;
      var appSender = senderType === "app" ? appLookup(senderID) : null;
      // 身份隔离：账号本人的消息按用户 ID 判定；应用消息只有归属当前会话的应用才算发出，
      // 群聊里其他应用的发言仍按入站展示，避免把第三方应用消息误画成自己发送。
      var selfAcctID = chatSelfAccountID();
      var selfAcct = senderType !== "app" && !!(selfAcctID && senderID && senderID === selfAcctID);
      var selfApp = senderType === "app" && !!(convMeta && senderID && senderID === String(convMeta.id));
      var out = selfAcct || selfApp || senderType === "assistant" || (!senderType && (m.direction === "out" || m.is_out === true));
      var t = fmtTime(m.created_at || m.createdAt || m.time);
      var who = pickDisplayName(member, "") || pickDisplayName(appSender, "") || pickDisplayName(sender, "") || m.sender_name;
      if (!who && senderType === "assistant") who = LANG === "en" ? "Jiying Assistant" : "即应助手";
      if (!who && selfApp && convMeta) who = convMeta.name || "";
      if (!who && selfAcct) who = acct.nickname || acct.email || "";
      if (!who && out) who = "Relay";
      if (!who) who = SENDER_LABEL[senderType] || senderType || (LANG === "en" ? "Peer" : "对方");
      // 头像优先级：成员/发送者资料 → 应用资料 → 会话归属应用/当前账号 → 会话头像（入站）。
      var av = pickAvatarURL(member) || pickAvatarURL(appSender) || pickAvatarURL(sender);
      if (!av && selfApp && convMeta) av = convMeta.avatar || "";
      if (!av && selfAcct) av = acct.avatar_url || "";
      if (!av && out) av = (convMeta && convMeta.avatar) || "";
      if (!av && !out) av = convAv;
      if (!av && senderType === "assistant") av = "/assets/apps/assistant.webp";
      var role = senderType === "app"
        ? (selfApp ? (LANG === "en" ? "This app" : "本会话应用") : (LANG === "en" ? "App" : "应用"))
        : senderType === "user"
          ? (selfAcct ? (LANG === "en" ? "This account" : "账号本人") : (LANG === "en" ? "User" : "用户"))
          : senderType === "assistant" ? (LANG === "en" ? "Assistant" : "助手") : "";
      var idText = senderID ? (LANG === "en" ? "ID " : "ID ") + shortID(senderID) : "";
      var shownID = senderID || (member && member.id) || "";
      var metaTip = who + (shownID ? " · ID " + shownID : "") + " · " + t;
      var meta = '<span class="msg-meta" title="' + esc(metaTip) + '"><span class="msg-who">' + esc(who) + "</span>"
        + (role ? '<span class="msg-role">' + esc(role) + "</span>" : "")
        + (idText ? '<span class="msg-id mono" title="' + esc(shownID) + '">' + esc(idText) + "</span>" : "")
        + '<span class="msg-time">' + esc(t) + "</span></span>";
      var rendered = isMarkdown ? renderMarkdownSafe(content) : esc(content);
      return '<div class="msg-item ' + (out ? "msg-item-out" : "msg-item-in") + '">' + avatarHTML(av, who, "msg-avatar")
        + '<div class="msg-main">' + meta + '<div class="msg-bubble ' + (out ? "msg-out" : "msg-in") + '">' + rendered + "</div></div></div>";
    }).join("");
    if (pinned) box.scrollTop = box.scrollHeight;
    else box.scrollTop = prevTop;
  }

  function paintChatAppPicker(caps) {
    var sel = $("#chatAppPick"), hint = $("#chatUnknownHint");
    if (!sel || !hint) return;
    var unknown = !!caps && caps.channel !== "account" && !caps.app_known;
    if (!unknown || !roleAllowed("master")) {
      sel.style.display = "none"; hint.style.display = "none"; sel.innerHTML = ""; return;
    }
    var prev = sel.value;
    var seen = {}, opts = '<option value="">选择发送应用（在线）</option>';
    (state.apps || []).forEach(function (a) {
      var id = String(a.app_id || "");
      if (!id || seen[id] || a.online === false || a.configured === false) return;
      seen[id] = true;
      opts += '<option value="' + esc(id) + '">' + esc(a.name || shortID(id)) + "</option>";
    });
    var hasOnline = Object.keys(seen).length > 0;
    if (!hasOnline) opts = '<option value="">暂无在线应用</option>';
    sel.innerHTML = opts;
    if (prev && seen[prev]) sel.value = prev;
    sel.style.display = "";
    hint.textContent = hasOnline ? "归属未知：主控指定已接入应用后，可以应用身份发送" : "归属未知，且当前没有在线应用；请先到连接池接入应用并等待上线";
    hint.style.display = "";
  }
  function chatSelectedAppID() {
    var sel = $("#chatAppPick");
    return sel && sel.style.display !== "none" ? String(sel.value || "") : "";
  }
  function applyChatCapabilityButtons(caps) {
    var isOps = roleAllowed("ops");
    var canDirect = !!(caps && (caps.can_send_as_app || caps.can_send_as_user));
    var unknownMaster = !!(caps && caps.channel !== "account" && !caps.app_known && roleAllowed("master"));
    var pick = $("#chatAppPick");
    var canText = isOps && (canDirect || (unknownMaster && pick && pick.value));
    var send = $("#chatSend"), prev = $("#chatPreview");
    if (send) send.disabled = !canText;
    if (prev) prev.disabled = !canText;
    var media = $("#chatMedia");
    if (media) {
      var canMedia = !!(caps && ((caps.channel === "account" && caps.can_send_as_user) || (caps.app_known && caps.can_send_as_app) || (unknownMaster && pick && pick.value)));
      media.disabled = !(isOps && canMedia);
      media.title = (unknownMaster && pick && pick.value)
        ? "以临时指定应用发送媒体（仅支持公网 URL）"
        : "发送图片、文件、Markdown、卡片或图表";
    }
  }

  function sendChat(dryRun) {
    var input = $("#chatInput");
    var text = input.value.trim();
    if (!state.conv || !text) { toast("请选择会话并输入内容", "err"); return; }
    var resolved = chatResolvedIdentity();
    if (!resolved.identity) { toast("该会话归属未知，请先在下方选择发送应用（仅本次生效）", "err"); return; }
    var identity = resolved.identity;
    var appID = resolved.appID;
    var replyToEl = $("#chatReplyTo");
    var replyTo = replyToEl ? replyToEl.value.trim() : "";
    var form = { conversation_id: state.conv.id, text: text, identity: identity, dry_run: dryRun ? "true" : "false" };
    if (replyTo) form.reply_to = replyTo;
    if (appID) form.app_id = appID;
    if (!dryRun) input.value = "";
    api("/jiying/api/send/unified", { method: "POST", form: form }).then(function (r) {
      if (r.code === 200) {
        var res = r.data || {};
        var appName = resolved.appName || "";
        if (res.app_id) {
          var ra = appLookup(res.app_id);
          appName = (ra && ra.name) || appName || res.app_id;
        }
        var who = res.identity === "user" ? "用户" : res.identity === "app" ? ("应用" + (appName ? "「" + appName + "」" : "")) : "自动";
        var tempNote = resolved.temporary ? "（临时指定，仅本次生效，不改变会话归属）" : "";
        if (dryRun) {
          showModal("发送预演", '<div class="kv"><span class="k">会话</span><span class="v mono">' + esc(state.conv.id) + '</span></div>'
            + '<div class="kv"><span class="k">解析身份</span><span class="v">' + esc(who) + (res.app_id && appName !== res.app_id ? " · " + esc(res.app_id) : "") + '</span></div>'
            + '<div class="kv"><span class="k">内容</span><span class="v">' + esc(text) + '</span></div>'
            + (tempNote ? '<div class="kv"><span class="k">归属</span><span class="v">' + esc(tempNote.replace(/[（）]/g, "")) + '</span></div>' : "")
            + '<div class="muted mt-8" style="font-size:12px">' + esc(res.reason || "未产生实际发送，也不会写入消息记录。") + '</div>',
            '<button class="btn btn-primary" data-bs-dismiss="modal">知道了</button>');
          return;
        }
        toast("已通过" + who + "身份发送" + tempNote, "ok");
        setTimeout(loadChat, 800);
      } else {
        // 发送失败时把内容还回输入框，避免用户手打的消息丢失（已在输入新内容则不覆盖）。
        if (!dryRun) {
          var box = $("#chatInput");
          if (box && !box.value.trim()) box.value = text;
        }
        toast(r.msg || "发送失败", "err");
      }
    });
  }
