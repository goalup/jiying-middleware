/* 23-plugin-config.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 插件配置（头部 [config: ...] 动态渲染表单） ---------- */
  function configFieldHTML(f, values, set) {
    var id = "cfg_" + esc(f.key);
    var val = values && values[f.key] != null ? String(values[f.key]) : "";
    var label = '<label for="' + id + '">' + esc(f.key) + (f.desc ? ' <span class="hint">' + esc(f.desc) + "</span>" : "") + "</label>";
    var control;
    if (f.type === "select") {
      var opts = (f.options || []).map(function (o) {
        return '<option value="' + esc(o) + '"' + (o === val ? " selected" : "") + ">" + esc(o) + "</option>";
      }).join("");
      control = '<select class="select" id="' + id + '" data-key="' + esc(f.key) + '" data-type="select">' + opts + "</select>";
    } else if (f.type === "text") {
      control = '<textarea class="input code-editor" rows="5" id="' + id + '" data-key="' + esc(f.key) + '" data-type="text">' + esc(val) + "</textarea>";
    } else if (f.type === "bool") {
      control = '<select class="select" id="' + id + '" data-key="' + esc(f.key) + '" data-type="bool">'
        + '<option value="true"' + (val === "true" ? " selected" : "") + ">true</option>"
        + '<option value="false"' + (val !== "true" ? " selected" : "") + ">false</option></select>";
    } else if (f.type === "secret") {
      var configured = set && set.indexOf(f.key) >= 0;
      control = '<input class="input" type="password" id="' + id + '" data-key="' + esc(f.key) + '" data-type="secret" autocomplete="new-password" placeholder="' + (configured ? "已设置，留空则不修改" : "未设置，请输入") + '">';
    } else if (f.type === "number") {
      control = '<input class="input" type="number" step="any" id="' + id + '" data-key="' + esc(f.key) + '" data-type="number" value="' + esc(val) + '">';
    } else {
      control = '<input class="input" type="text" id="' + id + '" data-key="' + esc(f.key) + '" data-type="string" value="' + esc(val) + '">';
    }
    return '<div class="field config-field">' + label + control + "</div>";
  }
  function configControls() { return $$("#modalBody [data-key]"); }
  function collectConfigValues() {
    var out = {}, bad = "";
    configControls().forEach(function (el) {
      var key = el.getAttribute("data-key"), type = el.getAttribute("data-type"), v = el.value;
      if (type === "number" && v !== "" && isNaN(Number(v))) { bad = key; return; }
      out[key] = v;
    });
    if (bad) { toast("配置 " + bad + " 需要数字", "err"); return null; }
    return out;
  }
  function fillConfigDefaults(schema) {
    var byKey = {};
    (schema || []).forEach(function (f) { byKey[f.key] = f; });
    configControls().forEach(function (el) {
      var f = byKey[el.getAttribute("data-key")];
      if (!f) return;
      if (f.type === "secret") { el.value = ""; return; }
      el.value = f.default != null ? String(f.default) : "";
    });
  }
  function openScriptConfig(name) {
    var nm = decodeURIComponent(name);
    api("/jiying/api/script/config", { method: "POST", form: { name: nm } }).then(function (r) {
      if (r.code !== 200 || !r.data) { toast(r.msg || "读取配置失败", "err"); return; }
      var schema = r.data.schema || [], values = r.data.values || {}, set = r.data.set || [];
      var fields = schema.map(function (f) { return configFieldHTML(f, values, set); }).join("");
      var body = fields
        ? '<p class="hint" style="margin:0 0 10px">配置保存在服务端；运行时以 <code>config</code> 对象（JS）或 <code>JIYING_CONFIG</code> 环境变量（Python）注入。密钥值不会回显，留空表示保持不变。</p><div class="config-form">' + fields + "</div>"
        : emptyState("sliders", "无配置项", "该插件未声明 [config: ...]。");
      showModal("插件配置 · " + esc(nm), body,
        '<button class="btn btn-ghost" id="cfg_reset">恢复默认</button><button class="btn btn-ghost" onclick="Relay.closeModal()">取消</button><button class="btn btn-primary" id="cfg_save">保存</button>');
      var rs = $("#cfg_reset");
      if (rs) rs.addEventListener("click", function () { fillConfigDefaults(schema); });
      var sv = $("#cfg_save");
      if (sv) sv.addEventListener("click", function () {
        var out = collectConfigValues();
        if (out === null) return;
        api("/jiying/api/script/config/save", { method: "POST", form: { name: nm, values: JSON.stringify(out) } }).then(function (rr) {
          if (rr.code === 200) { closeModal(); toast(rr.data || "配置已保存", "ok"); }
          else toast(rr.msg || "保存失败", "err");
        });
      });
    }).catch(function () { toast("读取配置失败", "err"); });
  }
