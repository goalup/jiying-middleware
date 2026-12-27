/* 29-webhooks.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- Webhook ---------- */
  function webhookFeatureName(id) {
    return String(id || "");
  }
  function renderWebhooks() {
    var cont = $("#view-webhooks");
    cont.innerHTML = '<div class="page-head"><div><h2>Webhook</h2><p>签名入站触发：外部系统按 HMAC 签名请求，校验后进入统一任务队列</p></div><div class="spacer"></div>'
      + '<button class="btn btn-ghost btn-sm" onclick="Relay.loadWebhooks()">刷新</button>'
      + '<button class="btn btn-primary" id="newWebhook">新建 Webhook</button></div>'
      + '<div class="panel"><div class="table-wrap"><table class="table align-middle"><thead><tr><th style="width:180px">名称 / ID</th><th style="width:140px">目标功能</th><th class="nowrap" style="width:150px">限流 / 正文</th><th>IP 白名单</th><th class="nowrap" style="width:76px">状态</th><th class="nowrap text-right" style="width:230px">操作</th></tr></thead><tbody id="webhookList"><tr><td colspan="6">' + loadingState() + "</td></tr></tbody></table></div></div>"
      + '<div class="muted" style="margin-top:8px;font-size:12px">只接受签名 POST；请求体、nonce 与时间戳均会校验，成功后进入统一任务队列。Webhook 密钥只在创建时显示一次，列表与审计不回显。</div>';
    $("#newWebhook").addEventListener("click", function () { openWebhookModal(); });
    loadWebhooks();
  }
  function loadWebhooks() {
    api("/jiying/api/webhooks").then(function (r) {
      var box = $("#webhookList");
      if (!box) return;
      if (r.code !== 200) { tableError(box, 6, "webhook", r.code === 403 ? "权限不足" : "Webhook 加载失败", r.msg || r.message, loadWebhooks); return; }
      var list = r.data || [];
      state.webhooks = list;
      if (!list.length) {
        box.innerHTML = '<tr><td colspan="6">' + emptyState("webhook", "暂无 Webhook", "新建 Webhook 后可获得一次性密钥、签名示例与安全回调地址。", '<button class="btn btn-primary btn-sm" id="webhookEmptyAdd">新建 Webhook</button>') + "</td></tr>";
        var b = $("#webhookEmptyAdd"); if (b) b.addEventListener("click", function () { openWebhookModal(); });
        return;
      }
      box.innerHTML = list.map(function (w) {
        var allow = (w.ip_allowlist || []).length ? (w.ip_allowlist || []).map(esc).join("<br>") : '<span class="muted">不限来源</span>';
        return "<tr><td><div>" + esc(w.name) + '</div><div class="muted mono" style="font-size:11px">' + esc(w.id) + '</div></td>'
          + '<td class="mono">' + esc(webhookFeatureName(w.target_feature_id)) + "</td>"
          + '<td class="nowrap mono">' + esc(w.rate_limit_per_min) + " / 分<div class=\"muted\" style=\"font-size:11px\">" + esc(w.max_body_bytes) + " B</div></td>"
          + '<td class="mono" style="font-size:11px">' + allow + "</td>"
          + '<td class="nowrap">' + (w.enabled ? '<span class="badge badge-ok">启用</span>' : '<span class="badge badge-off">停用</span>') + "</td>"
          + '<td class="text-right nowrap"><button class="btn btn-ghost btn-sm" onclick="Relay.signWebhook(' + jsArg(w.id) + ')">签名示例</button>'
          + '<button class="btn btn-ghost btn-sm" onclick="Relay.toggleWebhook(' + jsArg(w.id) + "," + (w.enabled ? "false" : "true") + ')">' + (w.enabled ? "停用" : "启用") + "</button>"
          + '<button class="btn btn-ghost btn-sm" onclick="Relay.editWebhook(' + jsArg(w.id) + ')">编辑</button>'
          + '<button class="btn btn-outline-danger btn-sm" onclick="Relay.delWebhook(' + jsArg(w.id) + ')">删除</button></td></tr>';
      }).join("");
    }).catch(function () { tableError($("#webhookList"), 6, "webhook", "Webhook 加载失败", "网络异常，请检查服务状态。", loadWebhooks); });
  }
  function webhookParams(w, isEdit) {
    return '<div class="field"><label>名称</label><input class="input" id="wh_name" placeholder="订单通知" value="' + esc(isEdit ? w.name : "") + '"></div>'
      + '<div class="field"><label>目标功能</label><input class="input" id="wh_target" list="wh_features" placeholder="选择或输入已启用功能" value="' + esc(isEdit ? w.target_feature_id : "") + '"><datalist id="wh_features"></datalist><div class="hint">v1 仅触发已有功能，Webhook 原始正文会作为 args、JS webhookBody 和 Python JIYING_WEBHOOK_BODY 传入。</div></div>'
      + '<div class="field"><label>Secret</label><input class="input mono" id="wh_secret" placeholder="' + (isEdit ? "留空保持原值" : "留空则自动生成；至少 16 个字符") + '"><div class="hint">' + (isEdit ? "留空保存保持原 secret；填写新值会重新加密" : "新建后只显示一次，请立即保存。") + "</div></div>"
      + '<div class="field"><label>正文大小上限（字节）</label><input class="input mono" id="wh_max" type="number" min="1" max="1048576" value="' + esc(isEdit ? w.max_body_bytes : 65536) + '"><div class="hint">1-1048576，默认 65536；超限返回 413。</div></div>'
      + '<div class="field"><label>每分钟限流</label><input class="input mono" id="wh_rate" type="number" min="1" max="100000" value="' + esc(isEdit ? w.rate_limit_per_min : 60) + '"><div class="hint">1-100000，固定一分钟窗口；超限返回 429 + Retry-After。</div></div>'
      + '<div class="field"><label>IP 白名单（可选）</label><input class="input mono" id="wh_allow" placeholder="可选，逗号空格分隔 IP / CIDR；留空表示不限制" value="' + esc(isEdit ? (w.ip_allowlist || []).join(", ") : "") + '"><div class="hint">按直连对端校验，不信任 X-Forwarded-For；支持单 IP 与 CIDR。</div></div>';
  }
  function openWebhookModal(w) {
    var editing = !!w;
    showModal(editing ? "编辑 Webhook 源" : "新建 Webhook 源",
      '<div id="wh_form">' + webhookParams(w || {}, editing) + '</div>'
      + '<div id="wh_example" hidden></div>',
      '<button class="btn btn-ghost" onclick="Relay.closeModal()">取消</button><button class="btn btn-primary" id="wh_save">' + (editing ? "保存" : "创建") + "</button>");
    api("/jiying/api/features").then(function (r) {
      var dl = $("#wh_features");
      if (!dl || r.code !== 200 || !r.data) return;
      dl.innerHTML = r.data.filter(function (f) { return f.enabled; }).map(function (f) { return '<option value="' + esc(f.name) + '">' + esc(f.kind || "") + "</option>"; }).join("");
    }).catch(function () {});
    $("#wh_save").addEventListener("click", function () {
      var name = ($("#wh_name").value || "").trim(), target = ($("#wh_target").value || "").trim();
      if (!name || !target) { toast("请填写名称与目标功能", "err"); return; }
      var maxRaw = ($("#wh_max").value || "").trim(), rateRaw = ($("#wh_rate").value || "").trim();
      var maxBody = Number(maxRaw), rate = Number(rateRaw);
      if (!/^\d+$/.test(maxRaw) || maxBody < 1 || maxBody > 1048576) { toast("最大正文必须是 1-1048576 的整数", "err"); return; }
      if (!/^\d+$/.test(rateRaw) || rate < 1 || rate > 100000) { toast("每分钟限流必须是 1-100000 的整数", "err"); return; }
      var form = { name: name, target_feature_id: target, max_body_bytes: String(maxBody), rate_limit_per_min: String(rate), ip_allowlist: ($("#wh_allow").value || "").trim() };
      var secret = ($("#wh_secret").value || "").trim();
      if (secret) form.secret = secret;
      if (editing) { form.id = w.id; form.secret = secret; }
      var url = editing ? "/jiying/api/webhooks/update" : "/jiying/api/webhooks";
      api(url, { method: "POST", form: form }).then(function (r) {
        if (r.code !== 200) { toast(r.msg || r.message || (editing ? "保存失败" : "创建失败"), "err"); return; }
        if (!editing && r.data && r.data.secret) {
          openWebhookCreated(r.data.webhook, r.data.secret, r.data.signing_example);
          loadWebhooks();
          return;
        }
        closeModal(); toast(editing ? "Webhook 已保存" : "已创建", "ok"); loadWebhooks();
      });
    });
  }
  function openWebhookModalById(id) {
    var w = (state.webhooks || []).filter(function (x) { return String(x.id) === String(id); })[0];
    if (!w) { toast("Webhook 不存在或列表未加载", "err"); return; }
    openWebhookModal(w);
  }
  function openWebhookCreated(w, secret, example) {
    var callback = location.origin + "/webhook/" + w.id;
    showModal("Webhook 已创建",
      '<div class="field"><label>回调地址（POST）</label><pre class="rl-codeblock" id="wh_callback" style="margin:0;max-height:80px">' + esc(callback) + "</pre></div>"
      + '<div class="field"><label>Secret（仅显示一次）</label><pre class="rl-codeblock" id="wh_secret_once" style="margin:0;max-height:80px">' + esc(secret) + "</pre></div>"
      + '<div class="field"><label>签名示例</label><pre class="rl-codeblock" id="wh_signing_example" style="margin:0;max-height:210px;white-space:pre-wrap">' + esc(example || "") + "</pre></div>"
      + '<div class="hint">签名原文：timestamp + "." + nonce + "." + 原始请求体；请求头为 X-Relay-Timestamp / X-Relay-Nonce / X-Relay-Signature。</div>',
      '<button class="btn btn-ghost" id="wh_copy_once">复制 secret</button>'
      + '<button class="btn btn-ghost" id="wh_copy_callback">复制地址</button>'
      + '<button class="btn btn-primary" id="wh_copy_example">复制示例</button>'
      + '<button class="btn btn-primary" data-bs-dismiss="modal">我已保存</button>');
    var copy = function (sel, msg) { var el = $(sel); if (el) copyPlain(el.textContent || "", msg || "已复制"); };
    $("#wh_copy_once").addEventListener("click", function () { copy("#wh_secret_once", "已复制 secret"); });
    $("#wh_copy_callback").addEventListener("click", function () { copy("#wh_callback", "已复制回调地址"); });
    $("#wh_copy_example").addEventListener("click", function () { copy("#wh_signing_example", "已复制签名示例"); });
  }
  function signWebhook(id) {
    var w = (state.webhooks || []).filter(function (x) { return String(x.id) === String(id); })[0];
    if (!w) { toast("Webhook 不存在或列表未加载", "err"); return; }
    var callback = location.origin + "/webhook/" + w.id;
    showModal("签名示例",
      '<div class="field"><label>回调地址（POST）</label><pre class="rl-codeblock" style="margin:0;max-height:80px">' + esc(callback) + "</pre></div>"
      + '<div class="field"><label>Secret</label><input class="input mono" id="wh_demo_secret" type="password" placeholder="输入该 Webhook 的 secret（列表不回显）"><div class="hint">Secret 只在创建时返回一次；这里仅用于本地生成签名，不会提交到服务端。</div></div>'
      + '<div class="field"><label>Timestamp（Unix 秒）</label><input class="input mono" id="wh_demo_ts" value="' + Math.floor(Date.now() / 1000) + '"></div>'
      + '<div class="field"><label>Nonce</label><input class="input mono" id="wh_demo_nonce" value="' + esc("demo" + Math.random().toString(36).slice(2, 12)) + '"></div>'
      + '<div class="field"><label>原始请求体</label><input class="input mono" id="wh_demo_body" value="' + esc('{"event":"demo"}') + '"></div>'
      + '<div class="field"><label>Signature</label><pre class="rl-codeblock" id="wh_demo_sig" style="margin:0;max-height:80px"></pre></div>'
      + '<div class="field"><label>curl 示例</label><pre class="rl-codeblock" id="wh_demo_curl" style="margin:0;max-height:200px;white-space:pre-wrap"></pre></div>',
      '<button class="btn btn-ghost" id="wh_demo_gen">生成示例</button><button class="btn btn-primary" id="wh_demo_copy">复制 curl</button>');
    var update = function () {
      var ts = ($("#wh_demo_ts").value || "").trim(), nonce = ($("#wh_demo_nonce").value || "").trim(), body = $("#wh_demo_body").value || "", secret = $("#wh_demo_secret").value || "";
      if (!secret || !ts || !nonce) { $("#wh_demo_sig").textContent = ""; $("#wh_demo_curl").textContent = "填写 secret、timestamp 与 nonce 后生成示例。"; return; }
      var enc = new TextEncoder(), keyData = enc.encode(secret), msgData = enc.encode(ts + "." + nonce + "." + body);
      if (!window.crypto || !crypto.subtle) { $("#wh_demo_sig").textContent = "当前浏览器不支持 WebCrypto，请使用服务端或 Node 计算 HMAC。"; $("#wh_demo_curl").textContent = ""; return; }
      crypto.subtle.importKey("raw", keyData, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]).then(function (key) {
        return crypto.subtle.sign("HMAC", key, msgData);
      }).then(function (buf) {
        var sig = Array.prototype.map.call(new Uint8Array(buf), function (b) { return ("0" + b.toString(16)).slice(-2); }).join("");
        $("#wh_demo_sig").textContent = sig;
        $("#wh_demo_curl").textContent = "curl -X POST " + callback + " \\\n  -H 'X-Relay-Timestamp: " + ts + "' \\\n  -H 'X-Relay-Nonce: " + nonce + "' \\\n  -H 'X-Relay-Signature: " + sig + "' \\\n  --data-raw '" + body.replace(/'/g, "'\\''") + "'";
      }).catch(function () { $("#wh_demo_sig").textContent = "签名计算失败，请检查输入。"; $("#wh_demo_curl").textContent = ""; });
    };
    $("#wh_demo_gen").addEventListener("click", update);
    ["wh_demo_secret", "wh_demo_ts", "wh_demo_nonce", "wh_demo_body"].forEach(function (id) { var el = $("#" + id); if (el) el.addEventListener("input", update); });
    $("#wh_demo_copy").addEventListener("click", function () { var el = $("#wh_demo_curl"); if (el && el.textContent) copyPlain(el.textContent, "已复制 curl 示例"); else toast("请先生成示例", "err"); });
    update();
  }
  function toggleWebhook(id, on) {
    api("/jiying/api/webhooks/toggle", { method: "POST", form: { id: id, enabled: on ? "true" : "false" } }).then(function (r) {
      if (r.code === 200) { toast(on ? "Webhook 已启用" : "Webhook 已停用", "ok"); loadWebhooks(); }
      else toast(r.msg || r.message || "操作失败", "err");
    });
  }
  function editWebhook(id) { openWebhookModalById(id); }
  function delWebhook(id) {
    confirmDialog("删除 Webhook", "确认删除这个 Webhook？删除后原回调地址立即失效。", "删除", function () {
      api("/jiying/api/webhooks/delete", { method: "POST", form: { id: id } }).then(function (r) {
        toast(r.code === 200 ? "Webhook 已删除" : (r.msg || r.message || "删除失败"), r.code === 200 ? "ok" : "err");
        loadWebhooks();
      });
    });
  }
