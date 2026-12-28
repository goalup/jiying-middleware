/* 34-market.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 插件市场 ---------- */
  function renderMarket() {
    var cont = $("#view-market");
    cont.innerHTML = '<div class="page-head"><div><h2>插件市场</h2><p>发现、上架与分发包，已安装的插件在「插件」页统一管理</p></div><div class="spacer"></div>'
      + '<input class="input" id="marketSearch" type="search" placeholder="搜索插件" style="width:180px">'
      + '<button class="btn btn-ghost" id="marketPublishers">信任发布者</button>' + (canManageCode() ? '<button class="btn btn-primary" id="newPlugin">上架插件</button>' : '<button class="btn btn-primary" id="newPlugin" disabled' + codeManageTitle() + '>上架插件</button>') + '</div>'
      + '<div class="panel"><div class="panel-body" id="marketList">' + loadingState() + '</div></div>'
      + '<div class="panel mt-16"><div class="panel-head"><h3>插件规范</h3></div><div class="panel-body"><div class="rl-cols">'
      + '<div><b>作用范围</b><p class="muted" style="margin:6px 0 0;font-size:13px">插件归属 <span class="mono">public</span> 或 <span class="mono">master</span>，安装时按应用或个人账号隔离。</p></div>'
      + '<div><b>类型</b><p class="muted" style="margin:6px 0 0;font-size:13px">支持脚本型与 http 型，脚本型随插件一同分发源码。</p></div>'
      + '<div><b>版本</b><p class="muted" style="margin:6px 0 0;font-size:13px">同名插件按版本区分，已安装的会在列表中标注。</p></div>'
      + "</div></div></div>";
    var n = $("#newPlugin");
    if (n) n.addEventListener("click", openPluginModal);
    var p = $("#marketPublishers");
    if (p) p.addEventListener("click", openPublisherModal);
    var ms = $("#marketSearch");
    if (ms) ms.addEventListener("input", paintMarketList);
    loadMarket();
  }
  function loadMarket() {
    api("/jiying/api/market").then(function (r) {
      var box = $("#marketList");
      if (!box) return;
      if (r.code !== 200) { errorState(box, "inbox", "插件市场加载失败", r.msg || r.message, loadMarket); return; }
      state.marketList = r.code === 200 && r.data ? r.data : [];
      paintMarketList();
    });
  }
  function paintMarketList() {
    var box = $("#marketList");
    if (!box) return;
    var all = state.marketList || [];
    if (!all.length) {
      box.innerHTML = emptyState("inbox", "市场暂无插件", "上架插件后会在这里展示，供按应用或个人账号范围安装分发。", canManageCode() ? '<button class="btn btn-primary btn-sm" id="marketEmptyAdd">上架插件</button>' : '');
      bindMarketEmptyAdd();
      return;
    }
    var kw = String(($("#marketSearch") || {}).value || "").trim().toLowerCase();
    var list = all.filter(function (p) {
      if (!kw) return true;
      return [p.name, p.version, p.description, p.kind].some(function (v) { return String(v || "").toLowerCase().indexOf(kw) >= 0; });
    });
    if (!list.length) { box.innerHTML = emptyState("inbox", "没有匹配的插件", "换一个关键词试试。"); return; }
    box.innerHTML = '<div class="list">' + list.map(function (p) {
      var share = roleAllowed("ops") ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("exportPlugin", [p.name]) + '>导出</button>' : "";
      return '<div class="list-item"><div class="ico li-ico" data-ico="inbox">' + ico("inbox") + '</div>'
        + '<div class="grow"><div class="name">' + esc(p.name) + ' <span class="muted">@' + esc(p.version) + '</span> '
        + metaBadge(p.installed ? "已安装" : "未安装", p.installed ? "badge-ok" : "badge-off") + " "
        + metaBadge(FEATURE_KIND[p.kind] || p.kind || "-") + " "
        + metaBadge(FEATURE_SCOPE[p.scope] || p.scope, p.scope === "public" ? "badge-info" : "badge-off") + " "
        + metaBadge(FEATURE_IDENTITY[p.identity] || p.identity, "badge-off") + "</div>"
        + '<div class="desc">' + esc(p.description || "-") + "</div></div>"
        + '<div class="actions">' + share + (canManageCode() ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("installPlugin", [p.name]) + '>' + (p.installed ? "重装" : "安装") + '</button><button class="btn btn-outline-danger btn-sm" ' + rlActAttr("delPlugin", [p.name]) + '>下架</button>' : '<button class="btn btn-ghost btn-sm" disabled' + codeManageTitle() + '>安装</button><button class="btn btn-outline-danger btn-sm" disabled' + codeManageTitle() + '>下架</button>') + '</div></div>';
    }).join("") + "</div>";
    hydrateIcons();
  }
  function exportPlugin(name) {
    api("/jiying/api/market/export?name=" + encodeURIComponent(name)).then(function (r) {
      if (r.code !== 200 || !r.data) { toast(r.msg || "导出失败", "err"); return; }
      var blob = new Blob([JSON.stringify(r.data, null, 2)], { type: "application/json" });
      var url = URL.createObjectURL(blob);
      var a = document.createElement("a");
      a.href = url;
      a.download = String(name || "plugin") + ".json";
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
      toast("插件包已导出", "ok");
    });
  }
  function openPublisherModal() {
    api("/jiying/api/market/publishers").then(function (r) {
      var list = r.code === 200 && r.data ? r.data : [];
      var rows = list.length ? list.map(function (p) {
        return '<div class="list-item"><div class="grow"><div class="name">' + esc(p.name) + '</div>'
          + '<div class="desc mono" style="word-break:break-all">' + esc(p.public_key) + '</div></div>'
          + '<div class="actions"><button class="btn btn-outline-danger btn-sm" data-pub="' + esc(p.name) + '">删除</button></div></div>';
      }).join("") : '<p class="muted">尚未登记外部发布者。本机发布会自动登记 local 公钥。</p>';
      showModal("信任发布者", '<div class="field"><label>名称</label><input class="input" id="pub_name" placeholder="vendor"></div>'
        + '<div class="field"><label>Ed25519 公钥（Base64）</label><input class="input mono" id="pub_key" placeholder="32 字节公钥"></div>'
        + '<div class="panel mt-16"><div class="panel-body"><div class="list">' + rows + "</div></div></div>"
        + '<p class="muted" style="font-size:12px">公钥登记后不可更换；删除后该发布者已上架插件将无法通过签名校验。</p>',
        '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button><button class="btn btn-primary" id="pub_save">登记</button>');
      $("#pub_save").addEventListener("click", function () {
        var name = $("#pub_name").value.trim(), key = $("#pub_key").value.trim();
        if (!name || !key) { toast("请填写名称与公钥", "err"); return; }
        api("/jiying/api/market/publishers", { method: "POST", form: { name: name, public_key: key } }).then(function (res) {
          if (res.code === 200) { toast("已登记", "ok"); openPublisherModal(); }
          else toast(res.msg || "登记失败", "err");
        });
      });
      Array.prototype.forEach.call(document.querySelectorAll("[data-pub]"), function (btn) {
        btn.addEventListener("click", function () {
          var name = btn.getAttribute("data-pub");
          confirmDialog("删除发布者", "删除 " + name + " 后，其已上架插件将无法安装，确认？", "删除", function () {
            api("/jiying/api/market/publishers/delete", { method: "POST", form: { name: name } }).then(function (res) {
              if (res.code === 200) { toast("已删除", "ok"); openPublisherModal(); }
              else toast(res.msg || "删除失败", "err");
            });
          });
        });
      });
    });
  }
  function bindMarketEmptyAdd() {
    var b = $("#marketEmptyAdd");
    if (b) b.addEventListener("click", openPluginModal);
  }
  function openPluginModal() {
    if (denyCodeWrite()) return;
    showModal("上架插件", '<div class="grid grid-2"><div class="field"><label>名称</label><input class="input" id="pm_name" placeholder="greeter"></div>'
      + '<div class="field"><label>版本</label><input class="input" id="pm_ver" placeholder="1.0.0"></div></div>'
      + '<div class="field"><label>说明</label><input class="input" id="pm_desc" placeholder="插件用途"></div>'
      + '<div class="grid grid-2"><div class="field"><label>类型</label><select class="select" id="pm_kind"><option value="script">script</option><option value="http">http</option></select></div>'
      + '<div class="field"><label>身份</label><select class="select" id="pm_identity"><option value="app">应用插件</option><option value="user">个人账号插件</option></select></div></div>'
      + '<div class="grid grid-2"><div class="field"><label>范围</label><select class="select" id="pm_scope"><option value="public">public</option><option value="master">master</option></select></div>'
      + '<div class="field"><label>目标（http 地址 / 脚本文件名）</label><input class="input" id="pm_target" placeholder="demo.js"></div></div>'
      + '<div class="field"><label>脚本代码（http 插件可留空）</label><textarea class="input" id="pm_content" rows="8" placeholder="// 脚本代码"></textarea></div>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">取消</button><button class="btn btn-primary" id="pm_save">上架</button>');
    $("#pm_save").addEventListener("click", function () {
      var form = {
        name: $("#pm_name").value.trim(), version: $("#pm_ver").value.trim(),
        description: $("#pm_desc").value.trim(), kind: $("#pm_kind").value,
        identity: $("#pm_identity").value, scope: $("#pm_scope").value,
        target: $("#pm_target").value.trim(), content: $("#pm_content").value
      };
      if (!form.name || !form.target) { toast("请填写名称与目标", "err"); return; }
      if (form.kind === "script" && !form.content) { toast("script 插件需要代码", "err"); return; }
      api("/jiying/api/market/publish", { method: "POST", form: form }).then(function (r) {
        if (r.code === 200) { closeModal(); toast("已上架", "ok"); loadMarket(); }
        else toast(r.msg || "上架失败", "err");
      });
    });
  }
  function scriptRiskReasons(name, code) {
    var lower = String(code || "").toLowerCase();
    var py = /\.py$/i.test(name || "");
    var checks = py ? [
      ["os.system", "执行系统命令"], ["os.popen", "执行系统命令"], ["subprocess", "执行子进程"],
      ["shutil.rmtree", "删除目录"], ["socket.", "网络连接"], ["requests.", "网络请求"],
      ["urllib.", "网络请求"], ["httpx.", "网络请求"], ["ftplib", "网络连接"], ["paramiko", "网络连接"],
      ["eval(", "动态执行代码"], ["exec(", "动态执行代码"]
    ] : [
      ["child_process", "执行子进程"], ["require('fs')", "读写文件"], ['require("fs")', "读写文件"],
      ["readfile", "读写文件"], ["writefile", "读写文件"], ["fetch(", "网络请求"],
      ["xmlhttprequest", "网络请求"], ["eval(", "动态执行代码"], ["new function", "动态执行代码"]
    ];
    var seen = {}, out = [];
    checks.forEach(function (c) {
      if (!seen[c[1]] && lower.indexOf(c[0]) >= 0) { seen[c[1]] = 1; out.push(c[1]); }
    });
    return out;
  }
  function installPlugin(name) {
    if (denyCodeWrite()) return;
    confirmDialog("安装插件", "插件将以服务进程权限运行，请确认来源可信。是否安装 " + name + " ？", "安装", function () {
      api("/jiying/api/market/install", { method: "POST", form: { name: name, confirm: "true" } }).then(function (r) {
        if (r.code === 200) { toast(r.data || "已安装", "ok"); loadMarket(); }
        else toast(r.msg || "安装失败", "err");
      });
    });
  }
  function delPlugin(name) {
    if (denyCodeWrite()) return;
    confirmDialog("下架插件", "确认从市场上架列表移除 " + name + " ？已安装的插件与功能不受影响。", "下架", function () {
      api("/jiying/api/market/delete", { method: "POST", form: { name: name } }).then(function (r) {
        if (r.code === 200) { toast("已删除", "ok"); loadMarket(); }
        else toast(r.msg || "删除失败", "err");
      });
    });
  }
