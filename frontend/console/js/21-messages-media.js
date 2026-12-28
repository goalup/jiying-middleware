/* 21-messages-media.js: 控制台消息页的媒体、Markdown、卡片与图表发送弹窗。 */
  /* ---------- 媒体 / 卡片发送 ---------- */
  function openChatMediaModal() {
    if (!state.conv) { toast("请先选择会话", "err"); return; }
    if (!roleAllowed("ops")) { toast("当前角色无权发送消息", "err"); return; }
    var resolved = chatResolvedIdentity();
    if (!resolved.identity) {
      toast("当前会话无法发送媒体，请先确认会话归属、应用在线，或在文本发送区下方选择临时发送应用", "err");
      return;
    }
    var isApp = resolved.identity === "app";
    var identityText = (isApp ? "应用" : "账号") + "「" + (resolved.appName || "当前身份") + "」" + (resolved.temporary ? "（临时指定，仅本次生效）" : "");
    var identityNote = '<div class="cm-identity-note' + (isApp ? " cm-note-warn" : "") + '"><span>本次发送身份：<strong>' + esc(identityText) + "</strong></span>"
      + '<span>' + (isApp
        ? "应用身份不支持上传账号临时文件，图片与文件请填写公网可访问的 URL。"
        : "可填写远程 URL，或选择本地文件先上传为账号临时文件（最大 20 MB）。") + "</span></div>";
    var replyToEl = $("#chatReplyTo");
    var replyTo = replyToEl ? replyToEl.value.trim() : "";
    var types = [
      ["markdown", "Markdown 富文本"], ["image", "图片"], ["file", "文件"],
      ["link", "链接"], ["card", "卡片"], ["chart", "图表"]
    ];
    showModal("发送媒体与卡片 · " + (state.conv.name || state.conv.id),
      identityNote
      + '<div class="field"><label>消息类型</label><select class="select" id="cm_type">'
      + types.map(function (t) { return '<option value="' + t[0] + '">' + t[1] + "</option>"; }).join("")
      + '</select></div><div id="cm_fields"></div>'
      + '<p class="hint" style="margin-top:8px">发送到会话 <span class="mono">' + esc(state.conv.id) + "</span>"
      + (replyTo ? " · 回复消息 <span class=\"mono\">" + esc(replyTo) + "</span>" : "")
      + (resolved.temporary ? " · 临时指定应用不会写入或改变会话归属。" : "") + "</p>",
      '<button class="btn btn-ghost" data-rl-act="closeModal">取消</button><button class="btn btn-primary" id="cm_send">发送</button>');

    var typeEl = $("#cm_type"), fieldsEl = $("#cm_fields"), sendBtn = $("#cm_send");
    function field(id, label, placeholder, tag) {
      if (tag === "textarea") return '<div class="field"><label>' + label + '</label><textarea class="input" id="' + id + '" rows="4" placeholder="' + esc(placeholder || "") + '"></textarea></div>';
      return '<div class="field"><label>' + label + '</label><input class="input" id="' + id + '" placeholder="' + esc(placeholder || "") + '"></div>';
    }
    function paintFields() {
      var tp = typeEl.value;
      if (tp === "markdown") {
        fieldsEl.innerHTML = '<div class="field"><label>Markdown 内容</label><textarea class="input code-editor" id="cm_content" rows="10" placeholder="# 标题&#10;正文支持 Markdown"></textarea></div>';
      } else if (tp === "image") {
        fieldsEl.innerHTML = field("cm_url", isApp ? "图片 URL（应用身份必填，公网可访问）" : "图片 URL", "https://example.com/image.png")
          + (isApp ? "" : '<div class="field"><label>或上传本地图片（账号临时文件）</label><input class="input" type="file" id="cm_file" accept="image/*"></div>')
          + field("cm_caption", "图片说明（可选）", "图片说明文字");
      } else if (tp === "file") {
        fieldsEl.innerHTML = field("cm_url", isApp ? "文件 URL（应用身份必填，公网可访问）" : "文件 URL", "https://example.com/file.pdf")
          + (isApp ? "" : '<div class="field"><label>或上传本地文件（账号临时文件）</label><input class="input" type="file" id="cm_file"></div>')
          + field("cm_name", "文件名（URL 发送时可选）", "report.pdf");
      } else if (tp === "link") {
        fieldsEl.innerHTML = field("cm_url", "链接 URL", "https://example.com/page") + field("cm_title", "标题（可选）", "页面标题");
      } else if (tp === "card") {
        fieldsEl.innerHTML = field("cm_title", "卡片标题", "标题") + field("cm_desc", "描述", "卡片正文")
          + field("cm_url", "跳转链接（可选）", "https://example.com/page");
      } else {
        fieldsEl.innerHTML = '<div class="field"><label>图表类型</label><select class="select" id="cm_chart_type"><option value="bar">柱状图</option><option value="line">折线图</option><option value="pie">饼图</option></select></div>'
          + field("cm_title", "图表标题", "本周数据")
          + field("cm_desc", "说明（可选）", "图表说明")
          + '<div class="field"><label>图表数据（JSON）</label><textarea class="input code-editor" id="cm_data" rows="6" placeholder=\'{"labels":["A","B"],"series":[{"name":"数量","data":[1,2]}]}\'></textarea></div>';
      }
    }
    typeEl.addEventListener("change", paintFields);
    paintFields();

    function uploadFile(file) {
      if (isApp) return Promise.reject(new Error("应用身份不支持上传账号临时文件，请填写公网 URL"));
      var fd = new FormData();
      fd.append("file", file);
      fd.append("identity", "user");
      fd.append("conversation_id", state.conv.id);
      return api("/jiying/api/upload", { method: "POST", body: fd, timeout: 120000 }).then(function (r) {
        if (r.code !== 200) throw new Error(r.msg || r.message || "上传失败");
        return r.data || {};
      });
    }
    sendBtn.addEventListener("click", function () {
      var tp = typeEl.value;
      var fileEl = $("#cm_file"), file = fileEl && fileEl.files && fileEl.files[0];
      var base = { conversation_id: state.conv.id, identity: resolved.identity };
      if (resolved.appID) base.app_id = resolved.appID;
      if (replyTo) base.reply_to = replyTo;
      function fail(msg) { toast(msg, "err"); }
      function sendForm(url, form) {
        sendBtn.disabled = true; sendBtn.textContent = "发送中…";
        api(url, { method: "POST", form: form, timeout: 60000 }).then(function (r) {
          sendBtn.disabled = false; sendBtn.textContent = "发送";
          if (r.code !== 200) { toast(r.msg || r.message || "发送失败", "err"); return; }
          var res = r.data && typeof r.data === "object" ? r.data : {};
          var appName = resolved.appName || "";
          if (res.app_id) { var ra = appLookup(res.app_id); if (ra && ra.name) appName = ra.name; }
          var who = res.identity === "user" ? "用户" : res.identity === "app" ? ("应用" + (appName ? "「" + appName + "」" : "")) : "自动";
          closeModal();
          toast("已通过" + who + "身份发送" + (resolved.temporary ? "（临时指定，仅本次生效）" : ""), "ok");
          setTimeout(loadChat, 800);
        }).catch(function () {
          sendBtn.disabled = false; sendBtn.textContent = "发送";
          toast("网络异常，发送失败", "err");
        });
      }
      function withUpload(cb) {
        if (!file) { cb(null); return; }
        sendBtn.disabled = true; sendBtn.textContent = "上传中…";
        uploadFile(file).then(function (d) {
          sendBtn.disabled = false; sendBtn.textContent = "发送";
          cb(d);
        }).catch(function (err) {
          sendBtn.disabled = false; sendBtn.textContent = "发送";
          fail((err && err.message) || "上传失败");
        });
      }
      if (tp === "markdown") {
        var content = $("#cm_content").value.trim();
        if (!content) { fail("请填写 Markdown 内容"); return; }
        var f = Object.assign({}, base, { content: content });
        sendForm("/jiying/api/send/markdown", f);
      } else if (tp === "image") {
        var imgUrl = $("#cm_url").value.trim(), caption = $("#cm_caption").value.trim();
        if (!imgUrl && (!file || isApp)) { fail(isApp ? "应用身份请填写公网图片 URL" : "请填写图片 URL 或选择本地图片"); return; }
        withUpload(function (up) {
          var f = Object.assign({}, base, { caption: caption, caption_type: "text" });
          if (up) f.file_id = up.file_id; else f.url = imgUrl;
          sendForm("/jiying/api/send/image", f);
        });
      } else if (tp === "file") {
        var fileUrl = $("#cm_url").value.trim(), name = $("#cm_name").value.trim();
        if (!fileUrl && (!file || isApp)) { fail(isApp ? "应用身份请填写公网文件 URL" : "请填写文件 URL 或选择本地文件"); return; }
        withUpload(function (up) {
          var f = Object.assign({}, base);
          if (up) {
            f.file_id = up.file_id; f.name = name || up.name || "file"; f.size = String(up.size || 0);
          } else {
            f.url = fileUrl;
            if (!name) name = fileUrl.split("?")[0].split("/").pop() || "file";
            f.name = name;
          }
          sendForm("/jiying/api/send/file", f);
        });
      } else if (tp === "link") {
        var url = $("#cm_url").value.trim();
        if (!url) { fail("请填写链接 URL"); return; }
        sendForm("/jiying/api/send/link", Object.assign({}, base, { url: url, title: $("#cm_title").value.trim() }));
      } else if (tp === "card") {
        var title = $("#cm_title").value.trim();
        if (!title) { fail("请填写卡片标题"); return; }
        sendForm("/jiying/api/send/card", Object.assign({}, base, { title: title, description: $("#cm_desc").value.trim(), url: $("#cm_url").value.trim() }));
      } else if (tp === "chart") {
        var chartTitle = $("#cm_title").value.trim();
        if (!chartTitle) { fail("请填写图表标题"); return; }
        var raw = $("#cm_data").value.trim();
        if (raw) { try { JSON.parse(raw); } catch (e) { fail("图表数据不是合法 JSON"); return; } }
        sendForm("/jiying/api/send/chart", Object.assign({}, base, {
          chart_type: $("#cm_chart_type").value, title: chartTitle,
          description: $("#cm_desc").value.trim(), data: raw
        }));
      }
    });
  }