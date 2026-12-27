/* 24-skills.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 技能（可被插件 require 复用的模块） ---------- */
  var SKILL_TPL = {
    js: '// [title: 示例技能]\nmodule.exports = function (args) {\n  return "hello " + args;\n};\n',
    md: "# 示例技能\n\n在此记录可复用的说明或提示词。\n"
  };
  function loadSkills() {
    api("/jiying/api/skills").then(function (r) {
      var box = $("#skillList");
      if (!box) return;
      if (r.code !== 200) { errorState(box, "code", r.code === 403 ? "权限不足" : "技能列表加载失败", r.msg || r.message, loadSkills); return; }
      var list = r.data || [];
      if (!list.length) {
        box.innerHTML = emptyState("code", "暂无技能", "技能可被插件通过 require 复用；安装 JS 技能时会先在沙箱内试跑。", canManageCode() ? '<button class="btn btn-primary btn-sm" id="skillEmptyAdd">安装技能</button>' : '');
        var b = $("#skillEmptyAdd");
        if (b) b.addEventListener("click", openSkillModal);
        return;
      }
      box.innerHTML = '<div class="list">' + list.map(function (s) {
        var isJS = s.kind === "script";
        return '<div class="list-item"><div class="ico li-ico">' + ico("code") + "</div>"
          + '<div class="grow"><div class="name">' + esc(s.name) + " " + metaBadge(isJS ? "JS 模块" : "Markdown", isJS ? "badge-info" : "badge-off") + "</div>"
          + '<div class="desc">' + (s.size || 0) + " B</div></div>"
          + '<div class="actions">' + (isJS ? '<button class="btn btn-ghost btn-sm" onclick="Relay.runSkill(' + jsArg(encodeURIComponent(s.name)) + ')">运行</button>' : "")
          + (canManageCode() ? '<button class="btn btn-outline-danger btn-sm" onclick="Relay.delSkill(' + jsArg(encodeURIComponent(s.name)) + ')">删除</button>' : '<button class="btn btn-outline-danger btn-sm" disabled' + codeManageTitle() + '>删除</button>') + '</div></div>';
      }).join("") + "</div>";
      hydrateIcons();
    }).catch(function () { errorState($("#skillList"), "code", "技能列表加载失败", "网络异常，请检查服务状态。", loadSkills); });
  }
  function openSkillModal() {
    if (denyCodeWrite()) return;
    var lang = "js";
    showModal("安装技能",
      '<div class="grid grid-2"><div class="field"><label>技能文件名</label><input class="input" id="sk_name" value="helper.js" placeholder="helper.js 或 note.md"></div>'
      + '<div class="field"><label>类型</label><select class="select" id="sk_lang"><option value="js">JavaScript 模块</option><option value="md">Markdown</option></select></div></div>'
      + '<div class="field"><label>技能内容</label><textarea class="input code-editor" id="sk_code" rows="14" spellcheck="false"></textarea></div>'
      + '<p style="color:var(--muted);font-size:12px;margin:6px 0 0">JS 技能用 <code>module.exports</code> 导出函数，可被插件通过 <code>require("helper.js")</code> 复用；安装前会在沙箱内试跑，失败不落盘。Markdown 技能用于沉淀说明与提示词。</p>',
      '<button class="btn btn-ghost" onclick="Relay.closeModal()">取消</button><button class="btn btn-primary" id="sk_save">安装</button>');
    var codeEl = $("#sk_code"), nameEl = $("#sk_name"), langEl = $("#sk_lang");
    codeEl.value = SKILL_TPL.js;
    bindCodeEditor(codeEl);
    langEl.addEventListener("change", function () {
      var prev = SKILL_TPL[lang];
      lang = this.value;
      if (codeEl.value === "" || codeEl.value === prev) codeEl.value = SKILL_TPL[lang];
      nameEl.value = nameEl.value.trim().replace(/\.(js|md)$/i, lang === "js" ? ".js" : ".md");
    });
    $("#sk_save").addEventListener("click", function () {
      var nm = nameEl.value.trim(), body = codeEl.value;
      if (!nm || !body) { toast("请填写文件名与内容", "err"); return; }
      if (!/\.(js|md)$/i.test(nm)) nm += lang === "js" ? ".js" : ".md";
      api("/jiying/api/skill/install", { method: "POST", form: { name: nm, code: body } }).then(function (r) {
        if (r.code === 200) { closeModal(); toast(r.data || "已安装", "ok"); loadSkills(); }
        else toast(r.msg || "安装失败", "err");
      });
    });
  }
  function runSkill(name) {
    var nm = decodeURIComponent(name);
    showModal("运行技能 · " + esc(nm),
      '<div class="field"><label>参数（可选）</label><input class="input" id="sk_args" placeholder="参数"></div>'
      + '<div class="field"><label>输出</label><pre class="script-out" id="sk_out">点击运行查看结果</pre></div>',
      '<button class="btn btn-ghost" onclick="Relay.closeModal()">关闭</button><button class="btn btn-primary" id="sk_run">运行</button>');
    $("#sk_run").addEventListener("click", function () {
      var out = $("#sk_out");
      out.textContent = "运行中…";
      api("/jiying/api/skill/run", { method: "POST", form: { name: nm, args: $("#sk_args").value } }).then(function (r) {
        if (r.code === 200) out.textContent = (r.data === "" || r.data == null) ? "(无输出)" : String(r.data);
        else out.textContent = r.msg || "运行失败";
      }).catch(function () { out.textContent = "运行失败"; });
    });
  }
  function delSkill(name) {
    if (denyCodeWrite()) return;
    var nm = decodeURIComponent(name);
    confirmDialog("删除技能", "确认删除技能 " + nm + " ？引用它的插件可能因此报错。", "删除", function () {
      api("/jiying/api/skill/delete", { method: "POST", form: { name: nm } }).then(function (r) {
        if (r.code === 200) { toast("已删除", "ok"); loadSkills(); }
        else toast(r.msg || "删除失败", "err");
      });
    });
  }
