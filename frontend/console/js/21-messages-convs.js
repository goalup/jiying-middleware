/* 21-messages-convs.js: 会话列表工具条、筛选搜索、排序、预览与列表渲染。 */
  var CONV_STORE_CONV = "relay-chat-conv";
  var CONV_STORE_FILTER = "relay-chat-filter";
  var CONV_STORE_QUERY = "relay-chat-query";
  function convStoreGet(key) {
    try { return localStorage.getItem(key) || ""; } catch (e) { return ""; }
  }
  function convStoreSet(key, val) {
    try {
      if (val) localStorage.setItem(key, val);
      else localStorage.removeItem(key);
    } catch (e) { /* 隐私模式下忽略 */ }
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
  // convPeerOf 返回应用私聊里的对端用户；只有带上身份字段时才视为已补全资料。
  function convPeerOf(c) {
    if (!c) return null;
    var peer = c.peer || c.user || c.target || c.contact || null;
    return peer && (peer.id || peer.nickname || peer.name || peer.email || peer.avatar || peer.avatar_url) ? peer : null;
  }
  function convIsAppDirect(c) {
    return !!convAppMeta(c) && String(c && c.type || "").toLowerCase() === "app";
  }
  // 控制台管理者会同时看到同一应用下的多个用户私聊；用对端昵称/头像区分，应用本身放到副标题。
  function convDisplayName(c) {
    var peer = convPeerOf(c);
    if (convIsAppDirect(c) && peer) {
      var pn = pickDisplayName(peer, "");
      if (pn) return pn;
    }
    var base = c && (c.name || c.title);
    if (base) return base;
    var pname = pickDisplayName(peer, "");
    if (pname) return pname;
    return (c && c.id) || "会话";
  }
  function convRowAvatar(c) {
    var peer = convPeerOf(c);
    if (convIsAppDirect(c) && peer) {
      var pav = pickAvatarURL(peer);
      if (pav) return pav;
    }
    return pickConversationAvatar(c);
  }
  function convTitleText(c) {
    var name = convDisplayName(c);
    var own = convOwnLabel(c);
    return own && own !== name ? name + " · " + own : name;
  }
  function convNeedsProfile(c) {
    return convIsAppDirect(c) && !convPeerOf(c);
  }
  function convTimeValue(raw) {
    if (!raw) return 0;
    if (typeof raw === "number") return raw < 1e12 ? raw * 1000 : raw;
    var t = Date.parse(String(raw));
    return isNaN(t) ? 0 : t;
  }
  // convActivityMs 取最近活跃时间：账号会话优先 last_message_at，应用会话回退 last_active_at。
  function convActivityMs(c) {
    if (!c) return 0;
    return convTimeValue(c.last_message_at) || convTimeValue(c.last_active_at) || convTimeValue(c.updated_at) || convTimeValue(c.created_at);
  }
  function convTimeLabel(c) {
    var ms = convActivityMs(c);
    if (!ms) return "";
    var d = new Date(ms), now = new Date();
    var pad = function (n) { return n < 10 ? "0" + n : String(n); };
    var hm = pad(d.getHours()) + ":" + pad(d.getMinutes());
    if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) return hm;
    var y = new Date(now.getTime());
    y.setHours(0, 0, 0, 0);
    y.setDate(y.getDate() - 1);
    var day = new Date(d.getTime());
    day.setHours(0, 0, 0, 0);
    if (day.getTime() === y.getTime()) return LANG === "en" ? "Yesterday" : "昨天";
    if (d.getFullYear() === now.getFullYear()) return pad(d.getMonth() + 1) + "-" + pad(d.getDate());
    return d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate());
  }
  function convTimeTitle(c) {
    var ms = convActivityMs(c);
    if (!ms) return "";
    try { return new Date(ms).toLocaleString(); } catch (e) { return ""; }
  }
  function convPreview(c) {
    if (!c) return "";
    var raw = c.last_message_summary || c.lastMessageSummary || c.last_message || c.summary || "";
    if (raw && typeof raw === "object") raw = raw.text || raw.content || raw.summary || "";
    var text = String(raw || "").replace(/\s+/g, " ").trim();
    if (text.length > 72) text = text.slice(0, 72) + "…";
    return text;
  }
  function convUnreadCount(c) {
    var n = Number(c && c.unread_count || 0);
    return isFinite(n) && n > 0 ? Math.floor(n) : 0;
  }
  function convPinned(c) {
    return !!(c && c.pinned === true);
  }
  function hydrateConvProfiles() {
    if (!state.convProfileLoading) state.convProfileLoading = {};
    var queue = (state.convs || []).filter(function (c) {
      return c && c.id && convNeedsProfile(c) && !state.convProfileLoading[c.id];
    }).slice(0, 24);
    var inFlight = 0;
    function loadOne(convID) {
      state.convProfileLoading[convID] = true;
      inFlight += 1;
      api("/jiying/api/conversation/profile?conversation_id=" + encodeURIComponent(convID), { silent: true, timeout: 10000 }).then(function (r) {
        if (!r || r.code !== 200 || !r.data) return;
        var hit = (state.convs || []).filter(function (x) { return String(x.id) === convID; })[0];
        if (!hit) return;
        mergeConvProfile(hit, r.data);
        if (state.conv && String(state.conv.id) === convID) {
          state.chatProfile = r.data;
          renderChatPeer();
          var title = $("#chatTitle");
          if (title) title.textContent = convTitleText(state.conv);
        }
        renderConvs();
      }).catch(function () {}).finally(function () {
        delete state.convProfileLoading[convID];
        inFlight -= 1;
        next();
      });
    }
    function next() {
      while (inFlight < 3 && queue.length) {
        var c = queue.shift();
        loadOne(String(c.id));
      }
    }
    next();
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
      convStoreSet(CONV_STORE_FILTER, state.convFilter);
      renderConvs();
    };
  }
  function convMatches(c) {
    var q = String(state.convQuery || "").trim().toLowerCase();
    if (!q) return true;
    var meta = convAppMeta(c);
    var peer = convPeerOf(c) || {};
    var parts = [c.name, c.title, c.id, pickDisplayName(peer, ""), peer.id, peer.email, meta && meta.name, meta && meta.id, convPreview(c)];
    (c.members || []).forEach(function (m) {
      if (!m) return;
      parts.push(m.id, m.nickname, m.name, m.email);
    });
    return parts.join(" ").toLowerCase().indexOf(q) >= 0;
  }
  function convSortIndexes(list, visible) {
    var rows = visible.map(function (i, order) {
      return { i: i, order: order, pinned: convPinned(list[i]) ? 1 : 0, at: convActivityMs(list[i]) };
    });
    rows.sort(function (a, b) {
      if (a.pinned !== b.pinned) return b.pinned - a.pinned;
      if (a.at !== b.at) return b.at - a.at;
      return a.order - b.order;
    });
    return rows.map(function (x) { return x.i; });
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
    var ordered = convSortIndexes(list, visible);
    var nameCounts = {};
    ordered.forEach(function (i) {
      var base = convDisplayName(list[i]);
      nameCounts[base] = (nameCounts[base] || 0) + 1;
    });
    var limit = Math.max(Number(state.convLimit) || 60, 60);
    var selectedAt = -1;
    if (state.conv) {
      for (var k = 0; k < ordered.length; k++) {
        if (list[ordered[k]] && String(list[ordered[k]].id) === String(state.conv.id)) { selectedAt = k; break; }
      }
      if (selectedAt >= limit) limit = selectedAt + 1;
    }
    var rows = [];
    ordered.slice(0, limit).forEach(function (i) {
      var c = list[i];
      var name = convDisplayName(c);
      var baseName = name;
      var meta = convAppMeta(c);
      // 同名会话优先追加所属应用名，便于区分同一群在不同应用下的入口；
      // 应用名相同或缺失时再追加短 ID。
      if (nameCounts[baseName] > 1) {
        var parts = [];
        if (meta && meta.name && meta.name !== baseName) parts.push(meta.name);
        var kind = convKindLabel(c);
        if (kind) parts.push(kind);
        parts.push(shortID(c.id));
        name = baseName + " · " + parts.join(" · ");
      }
      var active = state.conv && String(state.conv.id) === String(c.id);
      // 应用私聊优先展示对端用户头像；群聊保持自己的群头像。应用图标由下方 appLine 展示。
      var av = convRowAvatar(c);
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
      var preview = convPreview(c);
      var timeLabel = convTimeLabel(c);
      var timeTitle = convTimeTitle(c);
      var unread = convUnreadCount(c);
      var pinned = convPinned(c);
      var badges = "";
      if (pinned) badges += '<span class="conv-pin">' + (LANG === "en" ? "Pinned" : "置顶") + "</span>";
      if (unread > 0) badges += '<span class="conv-unread">' + esc(unread > 99 ? "99+" : String(unread)) + "</span>";
      var sub = appLine + badges;
      var tip = name + (own && own !== name && !sameName ? " · " + own : "") + (preview ? " · " + preview : "");
      rows.push('<button type="button" class="conv-item' + (active ? " active" : "") + (unread > 0 ? " unread" : "") + '" data-conv-index="' + i + '" title="' + esc(tip) + '">'
        + avatarHTML(av, name, "conv-avatar")
        + '<span class="conv-main">'
        + '<span class="conv-top"><span class="cname">' + esc(name) + "</span>"
        + (timeLabel ? '<span class="conv-time" title="' + esc(timeTitle) + '">' + esc(timeLabel) + "</span>" : "") + "</span>"
        + (preview ? '<span class="conv-preview">' + esc(preview) + "</span>" : "")
        + (sub ? '<span class="conv-sub">' + sub + "</span>" : "")
        + "</span></button>");
    });
    var more = "";
    if (ordered.length > limit) {
      more = '<button type="button" class="btn btn-sm" id="convMore">' + esc(t("chat.loadMore")) + (ordered.length - limit) + ')</button>';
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
      convStoreSet(CONV_STORE_QUERY, state.convQuery);
      state.convLimit = 60;
      renderConvs();
    };
  }
  function convMergeRow(row, old) {
    if (!row || !old) return row;
    if (!row.peer && old.peer) row.peer = old.peer;
    if ((!row.members || !row.members.length) && old.members && old.members.length) row.members = old.members;
    if (!row.avatar && old.avatar) row.avatar = old.avatar;
    if (!row.last_message_summary && old.last_message_summary) row.last_message_summary = old.last_message_summary;
    if (!row.last_message_at && old.last_message_at) row.last_message_at = old.last_message_at;
    if (row.unread_count == null && old.unread_count != null) row.unread_count = old.unread_count;
    if (row.pinned == null && old.pinned != null) row.pinned = old.pinned;
    return row;
  }
  function applyConversationList(loaded, restoreID, quiet) {
    var oldByID = {};
    (state.convs || []).forEach(function (c) {
      if (c && c.id) oldByID[String(c.id)] = c;
    });
    var seen = {};
    var next = [];
    (loaded || []).forEach(function (c) {
      if (!c || typeof c !== "object") return;
      var id = String(c.id || "");
      if (!id || seen[id]) return;
      seen[id] = true;
      next.push(convMergeRow(c, oldByID[id]));
    });
    state.convs = next;
    var want = restoreID || state.chatConvID || convStoreGet(CONV_STORE_CONV) || (state.conv && state.conv.id) || "";
    var hit = null, idx = -1;
    for (var k = 0; k < state.convs.length; k++) {
      if (String(state.convs[k].id) === String(want)) { hit = state.convs[k]; idx = k; break; }
    }
    if (hit && !quiet && !convVisible(hit)) state.convFilter = "";
    renderConvs();
    hydrateConvProfiles();
    if (hit) {
      if (quiet && state.conv && String(state.conv.id) === String(hit.id)) {
        state.conv = hit;
        state.chatConvID = hit.id;
        var title = $("#chatTitle");
        if (title) title.textContent = convTitleText(hit);
        renderChatPeer();
      } else if (!quiet) {
        pickConv(idx);
      }
    } else if (!quiet) {
      convStoreSet(CONV_STORE_CONV, "");
      if (!state.conv) state.chatConvID = "";
    }
  }
  function loadConvs(restoreID, quiet) {
    if (!quiet) bindConvSearch();
    var epoch = state.chatEpoch;
    if (quiet && state.convRefreshLoading) return;
    if (quiet) state.convRefreshLoading = true;
    api("/jiying/api/conversations", quiet ? { silent: true, timeout: 15000 } : undefined).then(function (r) {
      if (epoch !== state.chatEpoch) return;
      if (!r || r.code !== 200) {
        if (!quiet) errorState($("#convList"), "message", r && r.code === 403 ? "权限不足" : "会话加载失败", (r && (r.msg || r.message)) || "", function () { loadConvs(restoreID); });
        return;
      }
      var loaded = r.data && r.data.conversations ? r.data.conversations : [];
      applyConversationList(loaded, restoreID, quiet);
    }).catch(function () {
      if (!quiet) errorState($("#convList"), "message", "会话列表加载失败", "网络异常，请检查服务状态。", function () { loadConvs(restoreID); });
    }).finally(function () {
      if (quiet) state.convRefreshLoading = false;
    });
  }
  function loadConvsQuiet() { loadConvs("", true); }
  function pickConv(i) {
    var c = state.convs[i];
    if (!c) return;
    state.conv = c;
    state.chatConvID = c.id;
    convStoreSet(CONV_STORE_CONV, c.id);
    state.msgs = [];
    $$(".conv-item").forEach(function (item) {
      item.classList.toggle("active", Number(item.getAttribute("data-conv-index")) === i);
    });
    var title = $("#chatTitle");
    if (title) title.textContent = convTitleText(c);
    state.chatProfile = null;
    renderChatPeer();
    loadChat();
    loadChatCapabilities();
    loadConvProfile(c);
    startChatTimer();
  }