/* 21-messages-profile.js: 会话对方资料条、成员头像与发送身份解析。 */
  function chatMembers(c) {
    var profile = state.chatProfile && state.chatProfile.conversation_id === (c && c.id) ? state.chatProfile : null;
    var list = (profile && profile.members && profile.members.length ? profile.members : null) || (c && c.members) || [];
    return Object.prototype.toString.call(list) === "[object Array]" ? list : [];
  }
  // chatSelfAccountID 返回当前登录账号的用户 ID；优先状态接口，其次账号池里激活/同邮箱项。
  function chatSelfAccountID() {
    var acct = state.account || {};
    if (acct.id) return String(acct.id);
    var email = String(acct.email || "");
    var list = state.accounts || [];
    for (var i = 0; i < list.length; i++) {
      var a = list[i] || {};
      if (a.id && ((email && a.email === email) || a.active)) return String(a.id);
    }
    return "";
  }
  function chatPeerInfo(c) {
    if (!c) return null;
    var profile = state.chatProfile && state.chatProfile.conversation_id === c.id ? state.chatProfile : null;
    var meta = convAppMeta(c);
    var kind = String(c.type || (profile && profile.type) || "").toLowerCase();
    var members = chatMembers(c);
    var selfID = chatSelfAccountID();
    var peer = (profile && profile.peer) || c.peer || c.user || c.target || c.contact || null;
    if (!peer && kind !== "group" && kind !== "topic") {
      for (var i = 0; i < members.length; i++) {
        var m = members[i] || {};
        if (selfID && String(m.id) === selfID) continue;
        if (meta && String(m.id) === String(meta.id)) continue;
        if (String(m.type || "") === "app") continue;
        peer = m;
        break;
      }
    }
    var avatar = (peer && pickAvatarURL(peer)) || (profile && profile.avatar) || pickConversationAvatar(c) || "";
    var name = (convIsAppDirect(c) && peer && pickDisplayName(peer, "")) || convDisplayName(c);
    var isGroup = kind === "group" || kind === "topic" || (!peer && members.length > 1);
    return {
      kind: isGroup ? "group" : "peer", rawKind: kind, peer: peer, members: members,
      avatar: avatar, name: name, meta: meta, memberCount: Number(c.member_count || members.length || 0)
    };
  }
  function chatChannelLabel(meta, c) {
    if (meta) return (LANG === "en" ? "App: " : "应用：") + meta.name;
    if (convAccount(c)) return LANG === "en" ? "Account channel" : "账号归属";
    return LANG === "en" ? "Unassigned" : "未归属";
  }
  function renderChatPeer() {
    var box = $("#chatPeer");
    if (!box) return;
    var c = state.conv;
    if (!c) { box.hidden = true; box.innerHTML = ""; return; }
    var info = chatPeerInfo(c);
    if (!info) { box.hidden = true; return; }
    var channel = chatChannelLabel(info.meta, c);
    var html = "";
    if (info.kind === "peer") {
      var p = info.peer || {};
      var pid = String(p.id || "");
      var pname = pid ? pickDisplayName(p, c.name || c.id) : info.name;
      var email = String(p.email || "");
      var role = String(p.type || "") === "app"
        ? (LANG === "en" ? "App" : "应用")
        : (LANG === "en" ? "Peer user" : "对方用户");
      html += avatarHTML(info.avatar || pickAvatarURL(p), pname, "peer-avatar")
        + '<div class="peer-main"><div class="peer-name-row"><span class="peer-name">' + esc(pname) + '</span>'
        + '<span class="peer-tag">' + esc(role) + '</span><span class="peer-tag peer-tag-channel" title="' + esc(channel) + '">' + esc(channel) + "</span></div>"
        + '<div class="peer-sub">'
        + (pid
          ? '<span class="peer-field">ID <span class="mono peer-id" title="' + esc(pid) + '">' + esc(pid) + '</span>'
            + '<button type="button" class="peer-copy" data-peer-copy="' + esc(pid) + '" title="复制 ID">复制</button></span>'
          : '<span class="peer-field">' + (LANG === "en" ? "Peer profile is not available yet; messages are still readable." : "暂未获取到对方用户资料，仍可查看消息") + "</span>")
        + (email ? '<span class="peer-field">' + esc(email) + "</span>" : "")
        + '<span class="peer-field">' + (LANG === "en" ? "Conversation " : "会话 ") + '<span class="mono">' + esc(shortID(c.id)) + "</span></span>"
        + "</div></div>";
    } else {
      var count = info.memberCount || info.members.length;
      var kindText = info.rawKind === "topic" ? (LANG === "en" ? "Topic" : "话题") : (LANG === "en" ? "Group" : "群聊");
      html += avatarHTML(info.avatar, info.name, "peer-avatar")
        + '<div class="peer-main"><div class="peer-name-row"><span class="peer-name">' + esc(info.name) + "</span>"
        + '<span class="peer-tag">' + esc(kindText + (count ? " · " + count + (LANG === "en" ? "" : " 人") : "")) + "</span>"
        + '<span class="peer-tag peer-tag-channel">' + esc(channel) + "</span></div>"
        + '<div class="peer-sub"><span class="peer-field">' + (LANG === "en" ? "Conversation ID " : "会话 ID ")
        + '<span class="mono peer-id" title="' + esc(c.id) + '">' + esc(c.id) + "</span>"
        + '<button type="button" class="peer-copy" data-peer-copy="' + esc(c.id) + '" title="复制会话 ID">复制</button></span></div>'
        + (info.members.length
          ? '<div class="peer-members">' + info.members.slice(0, 8).map(function (m) {
              var nm = pickDisplayName(m, m.id || "?");
              var tip = nm + (m.id ? " · ID " + m.id : "") + (m.email ? " · " + m.email : "") + (m.role ? " · " + m.role : "");
              return '<span class="peer-mini" title="' + esc(tip) + '">' + avatarHTML(pickAvatarURL(m), nm, "peer-mini-av")
                + '<span class="peer-mini-name">' + esc(nm) + "</span></span>";
            }).join("") + (info.members.length > 8 ? '<span class="peer-more">+' + (info.members.length - 8) + "</span>" : "") + "</div>"
          : "")
        + "</div>";
    }
    box.innerHTML = html;
    box.hidden = false;
    $$("[data-peer-copy]", box).forEach(function (btn) {
      btn.addEventListener("click", function () {
        var val = btn.getAttribute("data-peer-copy") || "";
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(val).then(function () { toast("已复制 ID", "ok"); }).catch(function () { toast("复制失败", "err"); });
        } else {
          toast(val, "info");
        }
      });
    });
  }
  function mergeConvProfile(c, profile) {
    if (!c || !profile) return false;
    var beforeAv = convRowAvatar(c);
    var beforePeer = convPeerOf(c);
    var beforePeerID = beforePeer ? String(beforePeer.id || beforePeer.nickname || beforePeer.name || "") : "";
    var beforeCount = (c.members || []).length;
    if (profile.members && profile.members.length) c.members = profile.members;
    if (profile.peer) c.peer = profile.peer;
    if (!c.avatar && profile.avatar) c.avatar = profile.avatar;
    if (!c.avatar && c.peer && pickAvatarURL(c.peer)) c.avatar = pickAvatarURL(c.peer);
    var afterPeer = convPeerOf(c);
    var afterPeerID = afterPeer ? String(afterPeer.id || afterPeer.nickname || afterPeer.name || "") : "";
    return beforeAv !== convRowAvatar(c) || beforePeerID !== afterPeerID || beforeCount !== (c.members || []).length;
  }
  function loadConvProfile(c) {
    if (!c || !convAppMeta(c)) { renderChatPeer(); return; }
    var convID = c.id;
    api("/jiying/api/conversation/profile?conversation_id=" + encodeURIComponent(convID)).then(function (r) {
      if (r.code !== 200 || !r.data || !state.conv || state.conv.id !== convID) return;
      state.chatProfile = r.data;
      mergeConvProfile(state.conv, r.data);
      renderChatPeer();
      renderConvs();
      var title = $("#chatTitle");
      if (title) title.textContent = convTitleText(state.conv);
      renderMsgs();
    }).catch(function () { /* 资料补全失败不影响消息读取与发送 */ });
  }
  // chatResolvedIdentity 根据会话能力与当前选择解析本次发送身份。
  // 未知归属会话只有主控在下方临时指定应用时才返回 app_id，且仅本次生效。
  function chatResolvedIdentity() {
    var caps = state.chatCaps || {};
    var sel = $("#chatIdentity");
    var identity = sel ? sel.value : "auto";
    if (caps.channel !== "account" && !caps.app_known) {
      var pickID = chatSelectedAppID();
      if (!pickID) return { identity: "", appID: "", appName: "", temporary: true };
      var picked = appLookup(pickID);
      return { identity: "app", appID: pickID, appName: (picked && picked.name) || pickID, temporary: true };
    }
    if (identity === "app" || (identity === "auto" && caps.can_send_as_app && !caps.can_send_as_user)) {
      return {
        identity: "app", appID: "",
        appName: caps.app_name || (appLookup(caps.app_id) || {}).name || caps.app_id || "",
        temporary: false
      };
    }
    if (identity === "user" || (identity === "auto" && caps.can_send_as_user)) {
      return {
        identity: "user", appID: "",
        appName: (state.account && (state.account.nickname || state.account.email)) || caps.account_email || "",
        temporary: false
      };
    }
    return { identity: "", appID: "", appName: "", temporary: false };
  }