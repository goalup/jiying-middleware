/* 24-skills.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 技能（可被插件 require 复用的模块） ---------- */
  var SKILL_TPL = {
    js: '// 可被插件通过 require("helper.js") 复用\nmodule.exports = function (args) {\n  var text = String(args == null ? "" : args).trim();\n  return text ? "处理结果：" + text : "";\n};\n',
    md: "# 示例技能\n\n在此记录可复用的说明或提示词。\n"
  };
  var SKILL_TEMPLATES = [
    { id: "js-helper", lang: "js", name: "helper.js", title: "JavaScript 工具函数（推荐）", content: SKILL_TPL.js },
    {
      id: "js-text", lang: "js", name: "text_utils.js", title: "文本清洗与校验（JavaScript）",
      content: [
        "// 插件里通过 require(\"text_utils.js\") 使用",
        "module.exports = function (args) {",
        "  var text = String(args == null ? \"\" : args).replace(/\\s+/g, \" \").trim();",
        "  return { text: text, length: text.length };",
        "};"
      ].join("\n") + "\n"
    },
    {
      id: "md-prompt", lang: "md", name: "prompt.md", title: "Markdown 提示词 / 规则说明",
      content: [
        "# 角色与任务",
        "",
        "你是一个严谨的助手，负责……",
        "",
        "## 输出要求",
        "- 先给结论，再给依据",
        "- 涉及数据时标明来源"
      ].join("\n") + "\n"
    },
    { id: "md-guide", lang: "md", name: "guide.md", title: "Markdown 说明文档", content: SKILL_TPL.md }
  ];
  function skillTemplateById(id) {
    for (var i = 0; i < SKILL_TEMPLATES.length; i++) if (SKILL_TEMPLATES[i].id === id) return SKILL_TEMPLATES[i];
    return SKILL_TEMPLATES[0];
  }
  function loadSkills() {
    api("/jiying/api/skills").then(function (r) {
      var box = $("#skillList");
      if (!box) return;
      if (r.code !== 200) { errorState(box, "code", r.code === 403 ? "权限不足" : "技能列表加载失败", r.msg || r.message, loadSkills); return; }
      var list = r.data || [];
      if (!list.length) {
        box.innerHTML = emptyState("code", "暂无技能", "技能可被插件通过 require 复用，也可以沉淀 Markdown 说明；在面板内直接编写、试跑并保留历史版本。", canManageCode() ? '<button class="btn btn-primary btn-sm" id="skillEmptyAdd">新建技能</button>' : '');
        var b = $("#skillEmptyAdd");
        if (b) b.addEventListener("click", function () { openSkillModal(); });
        return;
      }
      box.innerHTML = '<div class="list">' + list.map(function (s) {
        var isJS = s.kind === "script";
        return '<div class="list-item"><div class="ico li-ico">' + ico("code") + "</div>"
          + '<div class="grow"><div class="name">' + esc(s.name) + " " + metaBadge(isJS ? "JS 模块" : "Markdown", isJS ? "badge-info" : "badge-off") + "</div>"
          + '<div class="desc">' + (s.size || 0) + " B</div></div>"
          + '<div class="actions">'
          + (roleAllowed("ops") ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("viewSkill", [encodeURIComponent(s.name)]) + '>查看</button>' : "")
          + (isJS ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("runSkill", [encodeURIComponent(s.name)]) + '>运行</button>' : "")
          + '<button class="btn btn-ghost btn-sm" ' + rlActAttr("scriptHistory", ["skill", encodeURIComponent(s.name)]) + '>历史</button>'
          + (canManageCode() ? '<button class="btn btn-ghost btn-sm" ' + rlActAttr("editSkill", [encodeURIComponent(s.name)]) + '>编辑</button><button class="btn btn-outline-danger btn-sm" ' + rlActAttr("delSkill", [encodeURIComponent(s.name)]) + '>删除</button>' : '<button class="btn btn-outline-danger btn-sm" disabled' + codeManageTitle() + '>删除</button>') + '</div></div>';
      }).join("") + "</div>";
      hydrateIcons();
    }).catch(function () { errorState($("#skillList"), "code", "技能列表加载失败", "网络异常，请检查服务状态。", loadSkills); });
  }
  function openSkillModal(name) {
    if (denyCodeWrite()) return;
    var existing = name ? decodeURIComponent(name) : "";
    if (existing) {
      api("/jiying/api/skill/get", { method: "POST", form: { name: existing } }).then(function (r) {
        if (r.code !== 200) { toast(r.msg || "读取技能失败", "err"); return; }
        showSkillForm(existing, r.data ? r.data.content : "", r.data && r.data.kind);
      });
      return;
    }
    showSkillForm("", SKILL_TEMPLATES[0].content, "script");
  }
  function showSkillForm(existing, content, kind) {
    var lang = kind === "markdown" ? "md" : "js";
    var initialTpl = lang === "md" ? "md-prompt" : "js-helper";
    var tplField = existing ? "" : '<div class="field"><label>起步模板</label><select class="select" id="sk_tpl">'
      + SKILL_TEMPLATES.map(function (t) { return '<option value="' + t.id + '"' + (t.id === initialTpl ? " selected" : "") + ">" + esc(t.title) + "</option>"; }).join("")
      + '</select><div class="hint">Markdown 技能适合沉淀提示词与说明；JS 技能可被插件通过 require 复用。</div></div>';
    showModal(existing ? "编辑技能 · " + existing : "新建技能",
      tplField
      + '<div class="grid grid-2"><div class="field"><label>技能文件名</label><input class="input" id="sk_name" value="' + esc(existing || "helper.js") + '" placeholder="helper.js 或 prompt.md"' + (existing ? " readonly" : "") + '></div>'
      + '<div class="field"><label>类型</label><select class="select" id="sk_lang"' + (existing ? " disabled" : "") + '><option value="js"' + (lang === "js" ? " selected" : "") + '>JavaScript 模块</option><option value="md"' + (lang === "md" ? " selected" : "") + '>Markdown</option></select></div></div>'
      + '<div class="field"><label>技能内容</label><div class="code-shell"><pre class="code-gutter" id="sk_gutter" aria-hidden="true">1</pre><textarea class="input code-editor author-code" id="sk_code" rows="14" wrap="off" spellcheck="false" aria-label="技能内容"></textarea></div></div>'
      + '<p class="hint" style="margin:6px 0 0">JS 技能用 <code>module.exports</code> 导出函数，安装或保存前会在沙箱内试跑，失败不落盘；Markdown 技能用于沉淀说明与提示词。覆盖保存前会自动保留上一版，可在列表点击「历史」回滚。</p>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">取消</button><button class="btn btn-primary" id="sk_save">' + (existing ? "保存修改" : "安装技能") + "</button>");
    var codeEl = $("#sk_code"), nameEl = $("#sk_name"), langEl = $("#sk_lang");
    codeEl.value = content || "";
    var syncGutter = bindCodeGutter(codeEl, $("#sk_gutter"));
    var tplEl = $("#sk_tpl");
    if (tplEl) tplEl.addEventListener("change", function () {
      var tpl = skillTemplateById(tplEl.value);
      lang = tpl.lang;
      langEl.value = tpl.lang;
      nameEl.value = tpl.name;
      codeEl.value = tpl.content;
      if (syncGutter) syncGutter();
    });
    langEl.addEventListener("change", function () {
      if (existing) return;
      var prev = SKILL_TPL[lang];
      lang = this.value;
      if (codeEl.value === "" || codeEl.value === prev) codeEl.value = SKILL_TPL[lang];
      if (/\.(js|md)$/i.test(nameEl.value.trim())) nameEl.value = nameEl.value.trim().replace(/\.(js|md)$/i, lang === "js" ? ".js" : ".md");
      if (syncGutter) syncGutter();
    });
    $("#sk_save").addEventListener("click", function () {
      var nm = existing || nameEl.value.trim(), body = codeEl.value;
      if (!nm || !body) { toast("请填写文件名与内容", "err"); return; }
      if (nm.indexOf("/") >= 0 || nm.indexOf("\\") >= 0 || nm.indexOf("..") >= 0) { toast("文件名不能包含路径分隔符或 ..", "err"); return; }
      if (!existing && !/\.(js|md)$/i.test(nm)) nm += lang === "js" ? ".js" : ".md";
      api("/jiying/api/skill/install", { method: "POST", form: { name: nm, code: body } }).then(function (r) {
        if (r.code === 200) { closeModal(); toast(r.data || (existing ? "已保存" : "已安装"), "ok"); loadSkills(); }
        else toast(r.msg || "保存失败", "err");
      });
    });
  }
  function viewSkill(name) {
    var nm = decodeURIComponent(name);
    api("/jiying/api/skill/get", { method: "POST", form: { name: nm } }).then(function (r) {
      if (r.code !== 200) { toast(r.msg || "读取技能失败", "err"); return; }
      var d = r.data || {};
      var isMD = d.kind !== "script";
      showModal("技能 · " + nm,
        '<div class="field"><label>技能内容（' + esc(isMD ? "Markdown" : "JavaScript 模块") + "，只读预览）</label>"
        + '<textarea class="input code-editor" id="sk_view_code" rows="16" readonly spellcheck="false"></textarea></div>',
        '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button><button class="btn btn-ghost" id="sk_copy">复制内容</button>'
        + '<button class="btn btn-ghost" id="sk_history">历史版本</button>'
        + (canManageCode() ? '<button class="btn btn-primary" id="sk_edit">编辑</button>' : ""));
      var ta = $("#sk_view_code");
      ta.value = d.content || "";
      $("#sk_copy").addEventListener("click", function () { copyPlain(ta.value, "已复制技能内容"); });
      $("#sk_history").addEventListener("click", function () { closeModal(); scriptHistory("skill", encodeURIComponent(nm)); });
      var edit = $("#sk_edit");
      if (edit) edit.addEventListener("click", function () { closeModal(); editSkill(name); });
    });
  }
  function editSkill(name) {
    if (denyCodeWrite()) return;
    openSkillModal(name);
  }
  function runSkill(name) {
    var nm = decodeURIComponent(name);
    showModal("运行技能 · " + nm,
      '<div class="field"><label>参数（可选）</label><input class="input" id="sk_args" placeholder="参数"></div>'
      + '<div class="field"><label>输出</label><pre class="script-out" id="sk_out">点击运行查看结果</pre></div>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button><button class="btn btn-primary" id="sk_run">运行</button>');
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
    confirmDialog("删除技能", "确认删除技能 " + nm + " ？引用它的插件可能因此报错。删除前的内容会自动保留在历史版本中。", "删除", function () {
      api("/jiying/api/skill/delete", { method: "POST", form: { name: nm } }).then(function (r) {
        if (r.code === 200) { toast("已删除，可在历史版本中找回", "ok"); loadSkills(); }
        else toast(r.msg || "删除失败", "err");
      });
    });
  }