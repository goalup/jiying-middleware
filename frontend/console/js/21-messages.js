/* 21-messages.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 消息收发 ---------- */
  function startChatTimer() {
    clearInterval(state.interval);
    state.chatTick = 0;
    state.interval = setInterval(function () {
      if (!state.conv) return;
      loadChat();
      // 当前聊天 8 秒刷新一次；会话列表每 3 个周期（24 秒）静默刷新，及时同步新消息摘要和未读。
      state.chatTick = (state.chatTick || 0) + 1;
      if (state.chatTick % 3 === 0) loadConvsQuiet();
    }, 8000);
  }
  function renderChat() {
    // 进入消息页时保留上次选中的会话，状态轮询和切换页面不再把对话框清空。
    state.chatEpoch += 1;
    state.chatRequest += 1;
    var keepID = state.chatConvID || (state.conv && state.conv.id) || convStoreGet(CONV_STORE_CONV) || "";
    if (!state.convFilter) state.convFilter = convStoreGet(CONV_STORE_FILTER);
    if (!state.convQuery) state.convQuery = convStoreGet(CONV_STORE_QUERY);
    state.convs = []; state.conv = null; state.msgs = [];
    var cont = $("#view-chat");
    cont.innerHTML = '<div class="page-head"><div><span class="eyebrow">MESSAGES / 03</span><h2>消息收发</h2><p>选择会话查看消息并发送内容</p></div></div>'
      + '<div class="chat-grid">'
      + '<div class="panel"><div class="panel-head conv-head"><h3>会话</h3><div class="conv-tools"><input class="input conv-search" id="convSearch" type="search" placeholder="' + esc(t("chat.search")) + '" aria-label="' + esc(t("chat.search")) + '"><select class="select conv-filter" id="convAppFilter" aria-label="' + esc(t("chat.filter.title")) + '"></select><button type="button" class="btn btn-ghost btn-sm conv-refresh" id="convRefresh" title="刷新会话列表" aria-label="刷新会话列表">刷新</button></div></div><div class="panel-body" id="convList">' + loadingState() + '</div></div>'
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
    var convRefresh = $("#convRefresh");
    if (convRefresh) convRefresh.addEventListener("click", loadConvsQuiet);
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
           if (result.code === 200) {
            toast("已切换账号", "ok");
            state.chatEpoch += 1; state.chatConvID = ""; state.conv = null; state.msgs = [];
            state.convFilter = ""; state.convQuery = "";
            convStoreSet(CONV_STORE_CONV, ""); convStoreSet(CONV_STORE_FILTER, ""); convStoreSet(CONV_STORE_QUERY, "");
            var search = $("#convSearch"); if (search) search.value = "";
            loadConvs();
          } else toast(result.msg || "账号切换失败", "err");
        }).finally(function () { select.disabled = false; });
      });
    });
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
