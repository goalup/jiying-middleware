/* 22-plugins-editor.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 插件 / Agent 工具创作工作台 ---------- */
  var SCRIPT_CONFIG_TYPES = [["string", "文本"], ["text", "多行文本"], ["number", "数字"], ["bool", "布尔"], ["select", "单选"], ["secret", "密钥（不回显）"]];
  var SCRIPT_MANIFEST_EDITABLE = { title: 1, author: 1, version: 1, class: 1, service: 1, description: 1, apps: 1, app: 1, admin: 1, network: 1, rule: 1, cron: 1, param: 1, params: 1, config: 1 };

  function scriptBlankMeta() {
    return { title: "", author: "", version: "", class: "", service: "", description: "", apps: "", admin: false, noNetwork: false, rules: [], crons: [], params: [], configs: [], extras: [] };
  }
  function scriptCloneMeta(src) {
    var base = scriptBlankMeta();
    if (src) Object.keys(base).forEach(function (k) { if (src[k] !== undefined) base[k] = JSON.parse(JSON.stringify(src[k])); });
    return base;
  }
  function scriptLines(v) {
    return String(v || "").split("\n").map(function (x) { return x.trim(); }).filter(function (x) { return x !== ""; });
  }
  function scriptOneLine(v) {
    return String(v == null ? "" : v).replace(/[\r\n]+/g, " ").trim();
  }
  function scriptSplitLimit(str, sep, limit) {
    var parts = String(str || "").split(sep), out = [];
    for (var i = 0; i < limit - 1; i++) {
      if (!parts.length) break;
      out.push(parts.shift());
    }
    if (parts.length) out.push(parts.join(sep));
    return out;
  }
  function splitScriptParam(p) {
    var s = String(p || "").trim();
    for (var i = 0; i < s.length; i++) {
      if (s.charAt(i) === ":" || s.charAt(i) === "=" || s.charAt(i) === "|") {
        if (i > 0) return { name: s.slice(0, i).trim(), desc: s.slice(i + 1).trim() };
      }
    }
    return { name: s, desc: "" };
  }
  function parseScriptConfigDecl(v) {
    var parts = scriptSplitLimit(String(v || "").trim(), ":", 4);
    var key = String(parts[0] || "").trim();
    if (!/^[A-Za-z_][A-Za-z0-9_-]*$/.test(key)) return null;
    var c = { key: key, type: "string", def: "", desc: "" };
    if (parts.length === 2) { c.desc = String(parts[1] || "").trim(); return c; }
    if (parts.length < 3) return c;
    var t = String(parts[1] || "").trim().toLowerCase();
    if (!/^(string|number|bool|select|text|secret)$/.test(t)) { c.desc = parts.slice(1).join(":").trim(); return c; }
    c.type = t; c.def = String(parts[2] || "").trim();
    if (parts.length >= 4) c.desc = String(parts[3] || "").trim();
    if (t === "select") {
      var opts = c.def.split(/[|,]/).map(function (x) { return x.trim(); }).filter(function (x) { return x; });
      c.def = opts.join("|");
    }
    return c;
  }
  function applyScriptManifestKV(meta, key, val) {
    var v = String(val || "").trim();
    switch (key) {
      case "title": meta.title = v; break;
      case "author": meta.author = v; break;
      case "version": meta.version = v; break;
      case "class": meta.class = v; break;
      case "service": meta.service = v; break;
      case "description": meta.description = v; break;
      case "apps": case "app": meta.apps = meta.apps ? meta.apps + ", " + v : v; break;
      case "admin": if (/^(true|1|yes|on|y)$/i.test(v)) meta.admin = true; break;
      case "network": if (/^(false|0|no|off|n)$/i.test(v)) meta.noNetwork = true; break;
      case "rule": if (v) meta.rules.push(v); break;
      case "cron": if (v) meta.crons.push(v); break;
      case "param": if (v) meta.params.push(splitScriptParam(v)); break;
      case "params": scriptLines(v.replace(/[,;|]/g, "\n")).forEach(function (x) { meta.params.push(splitScriptParam(x)); }); break;
      case "config": var c = parseScriptConfigDecl(v); if (c) meta.configs.push(c); break;
      default: meta.extras.push("[" + key + ": " + v + "]"); break;
    }
  }
  // 解析代码头部注释里的 [key: value] 清单，返回结构化字段与剩余正文；无法识别的键原样保留，避免保存时丢声明。
  function parseScriptHeader(content, lang) {
    var meta = scriptBlankMeta();
    var lines = String(content || "").replace(/\r\n/g, "\n").split("\n");
    var body = [], inHeader = true;
    for (var i = 0; i < lines.length; i++) {
      var raw = lines[i], trimmed = raw.trim();
      if (inHeader && trimmed === "") { body.push(raw); continue; }
      if (inHeader && (trimmed.indexOf("//") === 0 || trimmed.indexOf("#") === 0)) {
        var inner = trimmed.replace(/^\/\/\s?/, "").replace(/^#\s?/, "").trim();
        var m = inner.match(/^\[([A-Za-z_][A-Za-z0-9_]*)\s*:\s*(.*)\]$/);
        if (m) { applyScriptManifestKV(meta, m[1].toLowerCase(), m[2]); continue; }
        body.push(raw); continue;
      }
      inHeader = false;
      body.push(raw);
    }
    while (body.length && body[0].trim() === "") body.shift();
    while (body.length && body[body.length - 1].trim() === "") body.pop();
    return { meta: meta, body: body.join("\n") };
  }
  function buildScriptManifest(meta, lang) {
    var prefix = lang === "python" ? "#" : "//";
    var out = [];
    function add(k, v) {
      var s = scriptOneLine(v);
      if (s) out.push(prefix + " [" + k + ": " + s + "]");
    }
    add("title", meta.title); add("author", meta.author); add("version", meta.version);
    add("class", meta.class); add("service", meta.service); add("description", meta.description);
    if (meta.admin) add("admin", "true");
    if (meta.noNetwork) add("network", "false");
    add("apps", meta.apps);
    (meta.rules || []).forEach(function (r) { add("rule", r); });
    (meta.crons || []).forEach(function (c) { add("cron", c); });
    (meta.params || []).forEach(function (p) {
      var name = scriptOneLine(p.name).replace(/[:\s=|]+/g, "_");
      if (!name) return;
      var desc = scriptOneLine(p.desc).replace(/:/g, " ");
      add("param", desc ? name + ": " + desc : name);
    });
    (meta.configs || []).forEach(function (c) {
      var key = scriptOneLine(c.key);
      if (!/^[A-Za-z_][A-Za-z0-9_-]*$/.test(key)) return;
      var type = /^(string|number|bool|select|text|secret)$/.test(c.type) ? c.type : "string";
      var def = scriptOneLine(c.def).replace(/:/g, " ");
      var desc = scriptOneLine(c.desc).replace(/:/g, " ");
      add("config", key + ":" + type + ":" + def + ":" + desc);
    });
    (meta.extras || []).forEach(function (line) {
      var inner = String(line || "").trim();
      if (inner) out.push(prefix + " " + inner);
    });
    return out;
  }
  function composeScriptCode(meta, body, lang) {
    var header = buildScriptManifest(meta, lang).join("\n");
    var text = String(body || "").replace(/\r\n/g, "\n").replace(/^\n+/, "").replace(/\n+$/, "");
    if (header && text) return header + "\n\n" + text + "\n";
    if (header) return header + "\n";
    return text + "\n";
  }
  function scriptTemplateById(id) {
    for (var i = 0; i < SCRIPT_TEMPLATES.length; i++) if (SCRIPT_TEMPLATES[i].id === id) return SCRIPT_TEMPLATES[i];
    return SCRIPT_TEMPLATES[0];
  }
  function applyScriptTemplate(wb, tpl) {
    wb.lang = tpl.lang === "python" ? "python" : "js";
    wb.name = tpl.name;
    wb.meta = scriptCloneMeta(tpl.meta || {});
    wb.body = tpl.body || "";
    wb.templateId = tpl.id;
  }
  function scriptResolvedName(wb) {
    var nm = String(wb.name || "").trim();
    if (!nm) return { err: "请填写插件文件名" };
    if (nm.indexOf("/") >= 0 || nm.indexOf("\\") >= 0 || nm.indexOf("..") >= 0) return { err: "文件名不能包含路径分隔符或 .." };
    var ext = (nm.match(/\.([A-Za-z0-9]+)$/) || [])[1];
    if (!ext) { nm += SCRIPT_EXT[wb.lang]; ext = wb.lang === "python" ? "py" : "js"; }
    var lower = ext.toLowerCase();
    if (lower !== "js" && lower !== "mjs" && lower !== "py") return { err: "只支持 .js 或 .py 插件文件" };
    return { name: nm, lang: lower === "py" ? "python" : "js" };
  }
  function bindCodeGutter(ta, gutter) {
    if (!ta || !gutter) return null;
    bindCodeEditor(ta);
    function sync() {
      var n = String(ta.value || "").split("\n").length;
      var out = "";
      for (var i = 1; i <= n; i++) out += i + (i < n ? "\n" : "");
      gutter.textContent = out;
      gutter.scrollTop = ta.scrollTop;
    }
    ta.addEventListener("input", sync);
    ta.addEventListener("scroll", function () { gutter.scrollTop = ta.scrollTop; });
    sync();
    return sync;
  }
  function scriptConfigPlaceholder(type) {
    if (type === "select") return "候选值用 | 分隔，第一项为默认";
    if (type === "bool") return "true / false";
    if (type === "number") return "数字默认值，如 0";
    if (type === "secret") return "默认值可留空";
    return "默认值，可留空";
  }
  function paintScriptParams(wb) {
    var box = $("#sw_params");
    if (!box) return;
    box.innerHTML = wb.meta.params.length ? wb.meta.params.map(function (p, i) {
      return '<div class="author-row param-row" data-i="' + i + '">'
        + '<input class="input" data-pfield="name" placeholder="参数名，如 city" value="' + esc(p.name) + '" aria-label="参数名">'
        + '<input class="input" data-pfield="desc" placeholder="说明，如 城市名称" value="' + esc(p.desc) + '" aria-label="参数说明">'
        + '<button type="button" class="btn btn-ghost btn-sm author-del" data-pdel="' + i + '">移除</button></div>';
    }).join("") : '<div class="author-empty">未定义参数：Agent 调用时只暴露一个自由文本 args 字段。</div>';
    var cnt = $("#sw_pcount");
    if (cnt) cnt.textContent = wb.meta.params.length ? "(" + wb.meta.params.length + ")" : "";
  }
  function paintScriptConfigs(wb) {
    var box = $("#sw_configs");
    if (!box) return;
    box.innerHTML = wb.meta.configs.length ? wb.meta.configs.map(function (c, i) {
      var opts = SCRIPT_CONFIG_TYPES.map(function (t) { return '<option value="' + t[0] + '"' + (c.type === t[0] ? " selected" : "") + ">" + t[1] + "</option>"; }).join("");
      return '<div class="author-row config-row" data-i="' + i + '">'
        + '<input class="input" data-cfield="key" placeholder="配置键，如 api_key" value="' + esc(c.key) + '" aria-label="配置键">'
        + '<select class="select" data-cfield="type" aria-label="配置类型">' + opts + "</select>"
        + '<input class="input" data-cfield="def" placeholder="' + esc(scriptConfigPlaceholder(c.type)) + '" value="' + esc(c.def) + '" aria-label="默认值">'
        + '<input class="input" data-cfield="desc" placeholder="配置说明" value="' + esc(c.desc) + '" aria-label="配置说明">'
        + '<button type="button" class="btn btn-ghost btn-sm author-del" data-cdel="' + i + '">移除</button></div>';
    }).join("") : '<div class="author-empty">暂无配置项：添加后会在插件「配置」弹窗中生成对应表单。</div>';
    var cnt = $("#sw_ccount");
    if (cnt) cnt.textContent = wb.meta.configs.length ? "(" + wb.meta.configs.length + ")" : "";
  }
  function syncScriptRows(wb) {
    var pRows = $$("#sw_params .author-row");
    if (pRows.length) {
      wb.meta.params = pRows.map(function (row) {
        return { name: row.querySelector('[data-pfield="name"]').value.trim(), desc: row.querySelector('[data-pfield="desc"]').value.trim() };
      });
    }
    var cRows = $$("#sw_configs .author-row");
    if (cRows.length) {
      wb.meta.configs = cRows.map(function (row) {
        return {
          key: row.querySelector('[data-cfield="key"]').value.trim(),
          type: row.querySelector('[data-cfield="type"]').value,
          def: row.querySelector('[data-cfield="def"]').value.trim(),
          desc: row.querySelector('[data-cfield="desc"]').value.trim()
        };
      });
    }
  }
  function scriptSnippetOptions() {
    return '<option value="">插入代码片段…</option>'
      + '<optgroup label="JavaScript">'
      + '<option value="js-config">读取配置项 config.key</option>'
      + '<option value="js-result">设置返回值 result</option>'
      + '<option value="js-send">发送会话消息 sendText</option>'
      + '<option value="js-require">复用技能 require</option>'
      + '</optgroup><optgroup label="Python">'
      + '<option value="py-config">读取配置环境变量</option>'
      + '<option value="py-print">输出结果 print</option>'
      + '<option value="py-send">回发消息 SEND 行</option>'
      + '</optgroup>';
  }
  function scriptSnippetCode(id) {
    var map = {
      "js-config": 'var value = String(config.api_base || "");\n',
      "js-result": 'result = "在这里返回结果";\n',
      "js-send": 'sendText("要发送到当前会话的消息");\n',
      "js-require": 'var helper = require("helper.js");\n',
      "py-config": 'import os\nvalue = os.environ.get("JIYING_CFG_API_KEY", "")\n',
      "py-print": 'print("在这里输出结果")\n',
      "py-send": 'print("SEND:要发送到当前会话的消息")\n'
    };
    return map[id] || "";
  }
  function scriptBasicPaneHTML(wb) {
    var m = wb.meta;
    var tplField = wb.isEdit ? "" : '<div class="field"><label>起步模板</label><select class="select" id="sw_tpl">'
      + SCRIPT_TEMPLATES.map(function (t) { return '<option value="' + t.id + '"' + (t.id === wb.templateId ? " selected" : "") + ">" + esc(t.title) + "</option>"; }).join("")
      + '</select><div class="hint">切换模板会载入对应的示例元数据与代码；已有内容会被替换。</div></div>';
    var nameRO = wb.isEdit ? " readonly" : "";
    var langDis = wb.isEdit ? " disabled" : "";
    var advOpen = (m.rules.length || m.crons.length || m.apps || m.admin || m.noNetwork) ? " open" : "";
    return tplField
      + '<div class="grid grid-2"><div class="field"><label>插件文件名</label><input class="input" id="sw_name" value="' + esc(wb.name) + '" placeholder="my_tool.js"' + nameRO + '><div class="hint">' + (wb.isEdit ? "文件名不可修改；新建同名插件会被拒绝。" : "扩展名决定语言：.js 或 .py") + '</div></div>'
      + '<div class="field"><label>运行语言</label><select class="select" id="sw_lang"' + langDis + '><option value="js"' + (wb.lang === "js" ? " selected" : "") + '>JavaScript</option><option value="python"' + (wb.lang === "python" ? " selected" : "") + '>Python</option></select></div></div>'
      + '<div class="grid grid-2"><div class="field"><label>工具 / 插件名称</label><input class="input" id="sw_title" value="' + esc(m.title) + '" placeholder="例如：天气查询"><div class="hint">会作为「功能」名称与 Agent 工具说明展示给模型。</div></div>'
      + '<div class="field"><label>版本号（可选）</label><input class="input" id="sw_version" value="' + esc(m.version) + '" placeholder="1.0.0"></div></div>'
      + '<div class="grid grid-2"><div class="field"><label>分类</label><input class="input" id="sw_class" value="' + esc(m.class) + '" placeholder="例如：Agent 工具 / 消息回复" list="sw_class_list"><datalist id="sw_class_list"><option value="Agent 工具"></option><option value="消息回复"></option><option value="定时任务"></option><option value="通用"></option></datalist></div>'
      + '<div class="field"><label>服务分组（可选）</label><input class="input" id="sw_service" value="' + esc(m.service) + '" placeholder="例如：天气服务"><div class="hint">同一服务的插件会收进同一个子文件夹。</div></div></div>'
      + '<div class="field"><label>说明</label><textarea class="input" id="sw_desc" rows="2" placeholder="用一句话说明这个插件能做什么；Agent 会结合参数说明决定何时调用">' + esc(m.description) + '</textarea></div>'
      + '<details class="author-advanced"' + advOpen + '><summary>高级声明：作者、应用范围、关键词规则、定时、权限</summary>'
      + '<div class="grid grid-2"><div class="field"><label>作者（可选）</label><input class="input" id="sw_author" value="' + esc(m.author) + '" placeholder="你的名字"></div>'
      + '<div class="field"><label>默认应用范围（可选）</label><input class="input" id="sw_apps" value="' + esc(m.apps) + '" placeholder="应用 ID，逗号分隔；留空表示全部应用"><div class="hint">在功能详情里手动改过应用范围后，以手动设置为准。</div></div></div>'
      + '<div class="grid grid-2"><div class="field"><label>关键词触发规则（可选，每行一条正则）</label><textarea class="input" id="sw_rules" rows="3" placeholder="^你好$">' + esc(m.rules.join("\n")) + '</textarea></div>'
      + '<div class="field"><label>定时表达式（可选，每行一条 cron）</label><textarea class="input" id="sw_crons" rows="3" placeholder="0 9 * * *">' + esc(m.crons.join("\n")) + '</textarea></div></div>'
      + '<div class="author-inline-checks"><label class="check"><input type="checkbox" id="sw_admin"' + (m.admin ? " checked" : "") + '> 仅主控可调用（admin）</label>'
      + '<label class="check"><input type="checkbox" id="sw_network"' + (m.noNetwork ? " checked" : "") + '> 禁止访问外网（network: false）</label></div>'
      + '</details>';
  }
  function scriptCodeDocsHTML() {
    var jsDoc = [
      "args             传入参数（Agent 按声明顺序用空格拼接）",
      "result           返回值，会作为 Agent 工具结果",
      "config.key       配置项值（在插件「配置」里填写）",
      "log(...)         写入调试输出，试跑时可见",
      "sendText / sendMarkdown / sendCard / sendLink",
      "sendImage / sendFile / sendChart / sendChoice",
      "require(\"x.js\")  复用「技能」里的 JS 模块"
    ].join("\n");
    var pyDoc = [
      "os.environ[\"JIYING_ARGS\"]        传入参数",
      "print(...)                       输出作为返回值",
      "print(\"SEND:文本\")                回发消息到当前会话",
      "os.environ[\"JIYING_CFG_API_KEY\"] 配置项（大写，- 变 _）",
      "os.environ[\"JIYING_CONFIG\"]      全部配置的 JSON",
      "sys.argv                         参数按空白切分后的列表"
    ].join("\n");
    return '<details class="author-docs"><summary>开发手册：JavaScript / Python 可用能力</summary>'
      + '<div class="grid grid-2 author-doc-grid"><div><h4>JavaScript</h4><pre>' + esc(jsDoc) + '</pre></div>'
      + '<div><h4>Python</h4><pre>' + esc(pyDoc) + '</pre></div></div>'
      + '<p class="hint">头部清单由上方表单自动生成，无需手写。Agent 工具期望纯文本结果；如返回 JSON，请直接 print / result 输出 JSON 字符串。高风险能力（网络请求、子进程等）首次保存时需要二次确认。</p></details>';
  }
  function paintScriptWorkbench(wb) {
    var root = $("#sw_root");
    if (!root) return;
    root.innerHTML = '<div class="card-tabs author-tabs" id="sw_tabs" role="tablist">'
      + '<button type="button" data-swt="basic" class="active">1. 基本信息</button>'
      + '<button type="button" data-swt="params">2. 工具参数 <span class="author-count" id="sw_pcount"></span></button>'
      + '<button type="button" data-swt="config">3. 配置项 <span class="author-count" id="sw_ccount"></span></button>'
      + '<button type="button" data-swt="code">4. 代码与调试</button></div>'
      + '<div class="author-pane" data-swp="basic">' + scriptBasicPaneHTML(wb) + '</div>'
      + '<div class="author-pane" data-swp="params" hidden><div class="hint" style="margin-bottom:8px">声明后，Agent 工具会为每个参数生成独立字段，并按声明顺序用空格拼成 <code>args</code> 传给脚本（全部以字符串形式传入）。不声明则只暴露一个 <code>args</code> 字段。</div>'
      + '<div class="author-rows" id="sw_params"></div><button type="button" class="btn btn-ghost btn-sm" id="sw_add_param">+ 添加参数</button></div>'
      + '<div class="author-pane" data-swp="config" hidden><div class="hint" style="margin-bottom:8px">配置项会在插件安装后出现在「配置」弹窗中；JS 通过 <code>config.键名</code> 读取，Python 通过环境变量 <code>JIYING_CFG_大写键名</code> 读取。密钥类型只显示是否已设置，不回显明文；默认值与说明中不能包含英文冒号。</div>'
      + '<div class="author-rows" id="sw_configs"></div><button type="button" class="btn btn-ghost btn-sm" id="sw_add_config">+ 添加配置项</button></div>'
      + '<div class="author-pane" data-swp="code" hidden>'
      + '<div class="author-code-head"><div class="hint">在这里编写业务逻辑；Tab 键缩进两格。</div><div class="spacer"></div><select class="select author-snippet" id="sw_snippet" aria-label="插入代码片段">' + scriptSnippetOptions() + '</select></div>'
      + '<div class="code-shell"><pre class="code-gutter" id="sw_gutter" aria-hidden="true">1</pre><textarea class="input code-editor author-code" id="sw_code" rows="20" wrap="off" spellcheck="false" aria-label="插件代码"></textarea></div>'
      + '<div class="grid grid-2 mt-8"><div class="field"><label>试跑参数（可选）</label><input class="input" id="sw_test_args" placeholder="模拟 Agent 传入的 args，例如：杭州"></div>'
      + '<div class="field"><label>试运行（不保存）</label><div><button type="button" class="btn btn-ghost btn-sm" id="sw_test">运行当前代码</button><span class="hint" style="margin-left:8px">不写线上、不登记功能、不真的发消息</span></div></div></div>'
      + '<pre class="script-out" id="sw_test_out">点击「运行当前代码」查看输出</pre>'
      + scriptCodeDocsHTML() + '</div>'
      + '<div class="author-foot-note" id="sw_note"></div>';
    var codeEl = $("#sw_code");
    codeEl.value = wb.body;
    wb.gutterSync = bindCodeGutter(codeEl, $("#sw_gutter"));
    paintScriptParams(wb);
    paintScriptConfigs(wb);
    bindScriptWorkbench(wb);
    switchScriptTab(wb, wb.tab || "basic");
  }
  function collectScriptWorkbench(wb) {
    var m = wb.meta;
    if ($("#sw_name")) wb.name = $("#sw_name").value.trim();
    if ($("#sw_lang") && !wb.isEdit && !$("#sw_lang").disabled) wb.lang = $("#sw_lang").value === "python" ? "python" : "js";
    if ($("#sw_title")) {
      m.title = $("#sw_title").value.trim();
      m.version = $("#sw_version") ? $("#sw_version").value.trim() : m.version;
      m.class = $("#sw_class") ? $("#sw_class").value.trim() : m.class;
      m.service = $("#sw_service") ? $("#sw_service").value.trim() : m.service;
      m.description = $("#sw_desc") ? $("#sw_desc").value.trim() : m.description;
      m.author = $("#sw_author") ? $("#sw_author").value.trim() : m.author;
      m.apps = $("#sw_apps") ? $("#sw_apps").value.trim() : m.apps;
      m.rules = scriptLines($("#sw_rules") ? $("#sw_rules").value : "");
      m.crons = scriptLines($("#sw_crons") ? $("#sw_crons").value : "");
      m.admin = Boolean($("#sw_admin") && $("#sw_admin").checked);
      m.noNetwork = Boolean($("#sw_network") && $("#sw_network").checked);
    }
    syncScriptRows(wb);
    if ($("#sw_code")) wb.body = $("#sw_code").value;
    return wb;
  }
  function switchScriptTab(wb, tab) {
    collectScriptWorkbench(wb);
    wb.tab = tab;
    $$("#sw_tabs [data-swt]").forEach(function (b) {
      var on = b.getAttribute("data-swt") === tab;
      b.classList.toggle("active", on);
      b.setAttribute("aria-selected", on ? "true" : "false");
    });
    $$("#sw_root [data-swp]").forEach(function (p) { p.hidden = p.getAttribute("data-swp") !== tab; });
    if (tab === "code" && typeof wb.gutterSync === "function") wb.gutterSync();
    if (tab === "params") paintScriptParams(wb);
    if (tab === "config") paintScriptConfigs(wb);
  }
  function bindScriptWorkbench(wb) {
    var root = $("#sw_root");
    var tplEl = $("#sw_tpl");
    if (tplEl) tplEl.addEventListener("change", function () {
      applyScriptTemplate(wb, scriptTemplateById(tplEl.value));
      wb.tab = "basic";
      paintScriptWorkbench(wb);
    });
    var langEl = $("#sw_lang");
    if (langEl) langEl.addEventListener("change", function () {
      if (wb.isEdit) return;
      var oldLang = wb.lang;
      wb.lang = langEl.value === "python" ? "python" : "js";
      var nameEl = $("#sw_name");
      if (nameEl) {
        if (!nameEl.value.trim()) nameEl.value = wb.name;
        if (/\.(js|mjs|py)$/i.test(nameEl.value.trim())) nameEl.value = nameEl.value.trim().replace(/\.(js|mjs|py)$/i, SCRIPT_EXT[wb.lang]);
      }
      if (oldLang !== wb.lang && !wb.body.trim()) wb.body = scriptTemplateById(wb.lang === "python" ? "agent-py" : "agent-js").body;
    });
    $$("#sw_tabs [data-swt]", root).forEach(function (b) {
      b.addEventListener("click", function () { switchScriptTab(wb, b.getAttribute("data-swt")); });
    });
    var pBox = $("#sw_params");
    if (pBox) {
      pBox.addEventListener("input", function () { syncScriptRows(wb); });
      pBox.addEventListener("click", function (e) {
        var del = e.target.closest("[data-pdel]");
        if (!del) return;
        syncScriptRows(wb);
        wb.meta.params.splice(Number(del.getAttribute("data-pdel")), 1);
        paintScriptParams(wb);
      });
    }
    var addP = $("#sw_add_param");
    if (addP) addP.addEventListener("click", function () {
      syncScriptRows(wb);
      wb.meta.params.push({ name: "", desc: "" });
      paintScriptParams(wb);
      var inputs = $$("#sw_params [data-pfield='name']");
      if (inputs.length) inputs[inputs.length - 1].focus();
    });
    var cBox = $("#sw_configs");
    if (cBox) {
      cBox.addEventListener("input", function () { syncScriptRows(wb); });
      cBox.addEventListener("change", function (e) {
        if (e.target && e.target.getAttribute("data-cfield") === "type") {
          var row = e.target.closest(".author-row");
          var def = row.querySelector('[data-cfield="def"]');
          if (def) def.placeholder = scriptConfigPlaceholder(e.target.value);
        }
        syncScriptRows(wb);
      });
      cBox.addEventListener("click", function (e) {
        var del = e.target.closest("[data-cdel]");
        if (!del) return;
        syncScriptRows(wb);
        wb.meta.configs.splice(Number(del.getAttribute("data-cdel")), 1);
        paintScriptConfigs(wb);
      });
    }
    var addC = $("#sw_add_config");
    if (addC) addC.addEventListener("click", function () {
      syncScriptRows(wb);
      wb.meta.configs.push({ key: "", type: "string", def: "", desc: "" });
      paintScriptConfigs(wb);
      var inputs = $$("#sw_configs [data-cfield='key']");
      if (inputs.length) inputs[inputs.length - 1].focus();
    });
    var snippet = $("#sw_snippet");
    if (snippet) snippet.addEventListener("change", function () {
      var code = scriptSnippetCode(snippet.value);
      snippet.value = "";
      if (!code) return;
      var ta = $("#sw_code");
      var pos = ta.selectionStart == null ? ta.value.length : ta.selectionStart;
      var end = ta.selectionEnd == null ? pos : ta.selectionEnd;
      ta.value = ta.value.slice(0, pos) + code + ta.value.slice(end);
      ta.selectionStart = ta.selectionEnd = pos + code.length;
      ta.focus();
      ta.dispatchEvent(new Event("input"));
    });
    var testBtn = $("#sw_test");
    if (testBtn) testBtn.addEventListener("click", function () { runScriptDryRun(wb); });
  }
  function runScriptDryRun(wb) {
    collectScriptWorkbench(wb);
    var res = scriptResolvedName(wb);
    if (res.err) { toast(res.err, "err"); return; }
    if (!wb.body.trim()) { toast("请先编写插件代码", "err"); return; }
    var out = $("#sw_test_out"), btn = $("#sw_test");
    if (out) { out.textContent = "运行中…"; out.style.color = ""; }
    if (btn) btn.disabled = true;
    var code = composeScriptCode(wb.meta, wb.body, res.lang);
    api("/jiying/api/script/test", { method: "POST", form: { name: res.name, code: code, args: ($("#sw_test_args") || {}).value || "" } }).then(function (r) {
      if (btn) btn.disabled = false;
      if (!out) return;
      if (r.code === 200) {
        out.textContent = (r.data === "" || r.data == null) ? "(无输出)" : String(r.data);
        out.style.color = "";
      } else {
        out.textContent = r.msg || r.message || "试跑失败";
        out.style.color = "var(--err)";
      }
    }).catch(function () {
      if (btn) btn.disabled = false;
      if (out) { out.textContent = "网络异常，试跑失败"; out.style.color = "var(--err)"; }
    });
  }
  function saveScriptWorkbench(wb) {
    collectScriptWorkbench(wb);
    var res = scriptResolvedName(wb);
    if (res.err) { toast(res.err, "err"); return; }
    if (!wb.body.trim()) { toast("请先编写插件代码", "err"); switchScriptTab(wb, "code"); return; }
    wb.lang = res.lang;
    var nm = res.name;
    var code = composeScriptCode(wb.meta, wb.body, wb.lang);
    var risk = scriptRiskReasons(nm, code);
    var form = { name: nm, code: code };
    if (risk.length && !window.confirm("脚本包含：" + risk.join("、") + "。确认安装并允许其以服务权限运行？")) return;
    if (risk.length) form.confirm = "true";
    var btn = $("#sw_save_btn");
    var label = wb.isEdit ? "保存修改" : "安装插件";
    function doInstall() {
      if (btn) { btn.disabled = true; btn.textContent = "保存中…"; }
      api("/jiying/api/script/install", { method: "POST", form: form }).then(function (r) {
        if (r.code === 200) {
          closeModal();
          toast(r.data || label, "ok");
          loadScripts();
          if (state.view === "features") loadFeatures();
          if (state.view === "agent") loadAgentTools();
          if (typeof wb.onSaved === "function") wb.onSaved(r);
        } else {
          toast(r.msg || r.message || "保存失败", "err");
          if (btn) { btn.disabled = false; btn.textContent = label; }
        }
      });
    }
    if (wb.isEdit) { doInstall(); return; }
    // 新建时现拉一次插件列表，避免从功能/Agent 页首次进入时缓存为空而误覆盖同名插件。
    api("/jiying/api/scripts", { silent: true }).then(function (r) {
      if (!r || r.code !== 200) { toast("无法校验同名插件，请稍后重试", "err"); return; }
      SCRIPT_CACHE = r.data || [];
      if (SCRIPT_CACHE.some(function (s) { return String(s.name) === nm; })) {
        toast("同名插件已存在：请更换文件名，或从列表点击编辑", "err");
        return;
      }
      doInstall();
    }).catch(function () { toast("无法校验同名插件，请检查网络后重试", "err"); });
  }
  function openScriptModal(prefill) {
    if (denyCodeWrite()) return;
    prefill = prefill || {};
    var isEdit = Boolean(prefill.name);
    var wb = { isEdit: isEdit, lang: "js", name: "", meta: scriptBlankMeta(), body: "", templateId: "", tab: "basic", onSaved: prefill.onSaved || null };
    if (isEdit) {
      wb.lang = prefill.lang === "python" ? "python" : "js";
      wb.name = prefill.name;
      var parsed = parseScriptHeader(prefill.content || "", wb.lang);
      wb.meta = parsed.meta;
      wb.body = parsed.body;
    } else {
      applyScriptTemplate(wb, scriptTemplateById(prefill.templateId || SCRIPT_TEMPLATES[0].id));
    }
    showModal(isEdit ? "编辑插件 · " + wb.name : "新建插件 / Agent 工具",
      '<div class="author-workbench" id="sw_root"></div>',
      '<button class="btn btn-ghost" data-rl-act="closeModal">取消</button><button class="btn btn-ghost" id="sw_test_btn">试运行</button><button class="btn btn-primary" id="sw_save_btn">' + (isEdit ? "保存修改" : "安装插件") + "</button>",
      "modal-wide");
    paintScriptWorkbench(wb);
    var saveBtn = $("#sw_save_btn");
    if (saveBtn) saveBtn.addEventListener("click", function () { saveScriptWorkbench(wb); });
    var testBtn = $("#sw_test_btn");
    if (testBtn) testBtn.addEventListener("click", function () { switchScriptTab(wb, "code"); runScriptDryRun(wb); });
  }
  function openNewAgentTool() {
    if (denyCodeWrite()) return;
    openScriptModal({ templateId: "agent-js", onSaved: function () { if (state.view === "agent") loadAgentTools(); } });
  }
  /* ---------- 历史版本（插件与技能共用） ---------- */
  function toggleRevisionContent(row, kind, name, id) {
    var pre = row.querySelector(".rev-content");
    if (!pre) return;
    if (!pre.hidden) { pre.hidden = true; return; }
    if (pre.getAttribute("data-loaded") === "1") { pre.hidden = false; return; }
    pre.hidden = false;
    pre.textContent = "读取中…";
    api("/jiying/api/revision/get", { method: "POST", form: { kind: kind, name: name, id: id } }).then(function (r) {
      if (r.code === 200 && r.data) {
        pre.textContent = r.data.content || "(空内容)";
        pre.setAttribute("data-loaded", "1");
      } else {
        pre.textContent = r.msg || r.message || "读取失败";
      }
    });
  }
  function loadRevisionList(kind, name, onRestore) {
    var box = $("#rev_box");
    if (!box) return;
    api("/jiying/api/revision/list", { method: "POST", form: { kind: kind, name: name } }).then(function (r) {
      if ($("#rev_box") !== box) return;
      if (r.code !== 200) { errorState(box, "clock", "历史版本加载失败", r.msg || r.message, function () { loadRevisionList(kind, name, onRestore); }); return; }
      var list = r.data || [];
      if (!list.length) { box.innerHTML = emptyState("clock", "暂无历史版本", "首次覆盖保存或删除前不会生成快照；之后每次保存前都会自动保留上一版。"); return; }
      box.innerHTML = '<div class="hint" style="margin-bottom:8px">最多保留最近 20 个版本；恢复前当前内容也会自动存档。</div><div class="list">' + list.map(function (it) {
        return '<div class="rev-row" data-rev="' + esc(it.id) + '"><div class="rev-head"><div class="grow"><b class="mono">' + esc(it.time) + '</b> <span class="hint">' + esc(String(it.size || 0)) + ' B</span></div>'
          + '<button type="button" class="btn btn-ghost btn-sm" data-rev-view>查看</button>'
          + (canManageCode() ? '<button type="button" class="btn btn-ghost btn-sm" data-rev-restore>恢复此版本</button>' : "")
          + '</div><pre class="script-out rev-content" hidden></pre></div>';
      }).join("") + "</div>";
      box.onclick = function (e) {
        var row = e.target.closest("[data-rev]");
        if (!row) return;
        var id = row.getAttribute("data-rev");
        if (e.target.closest("[data-rev-view]")) { toggleRevisionContent(row, kind, name, id); return; }
        if (e.target.closest("[data-rev-restore]")) {
          if (denyCodeWrite()) return;
          var when = (row.querySelector("b") || {}).textContent || id;
          confirmDialog("恢复历史版本", "确认把 " + name + " 恢复为 " + when + " 的版本？当前内容会先保存为新的历史版本。", "恢复", function () {
            api("/jiying/api/revision/restore", { method: "POST", form: { kind: kind, name: name, id: id } }).then(function (res) {
              if (res.code === 200) {
                toast(res.data || "已恢复历史版本", "ok");
                if (typeof onRestore === "function") onRestore();
              } else {
                toast(res.msg || res.message || "恢复失败", "err");
              }
            });
          });
        }
      };
    }).catch(function () { errorState(box, "clock", "历史版本加载失败", "网络异常，请检查服务状态。", function () { loadRevisionList(kind, name, onRestore); }); });
  }
  function openRevisionHistory(kind, name, onRestore) {
    var kindLabel = kind === "skill" ? "技能" : "插件";
    showModal(kindLabel + "历史版本 · " + name, '<div id="rev_box">' + loadingState() + "</div>", '<button class="btn btn-ghost" data-rl-act="closeModal">关闭</button>');
    loadRevisionList(kind, name, onRestore);
  }