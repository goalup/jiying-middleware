/* 23-workspace.js: 控制台工作区文档页（个人工作区/团队项目、目录与 Markdown 文档）。 */
var wsState = { personal: null, projects: [], activeId: "", active: null, docs: [], projectURL: "", projectsLoading: false, docsLoading: false, docsReq: 0 };

function renderWorkspace() {
  var cont = $("#view-workspace");
  var canWrite = roleAllowed("ops");
  cont.innerHTML = '<div class="page-head"><div><h2>工作区文档</h2><p>个人工作区与团队项目的目录、文档与周报归档；AI 可通过工作区接口自动写入 Markdown 文档。</p></div><div class="spacer"></div>'
    + '<button type="button" class="btn btn-ghost btn-sm" data-ws-act="refresh">刷新</button>'
    + (canWrite ? '<button type="button" class="btn btn-ghost btn-sm" data-ws-act="newWeekly">本周周报</button>' : '')
    + '</div>'
    + '<div class="ws-layout">'
    + '<div class="panel"><div class="panel-head"><h3>工作区</h3><span class="hint">个人 + 团队</span></div><div class="panel-body" id="wsProjects">' + loadingState() + '</div></div>'
    + '<div class="panel"><div class="panel-head"><h3 id="wsCurrentTitle">文档</h3><span class="hint" id="wsCurrentHint">选择左侧工作区</span><div class="spacer"></div>'
    + '<a class="btn btn-ghost btn-sm" id="wsOpenProject" target="_blank" rel="noopener" hidden>在即应打开</a>'
    + '<button type="button" class="btn btn-ghost btn-sm" data-ws-act="newFolder"' + (canWrite ? "" : ' disabled title="当前角色只读"') + '>新建目录</button>'
    + '<button type="button" class="btn btn-primary btn-sm" data-ws-act="newDoc"' + (canWrite ? "" : ' disabled title="当前角色只读"') + '>新建文档</button>'
    + '</div><div class="panel-body" id="wsDocs">' + emptyState("folder", "请选择一个工作区", "个人工作区与团队项目会显示在左侧。") + '</div></div>'
    + '</div>';
  cont.onclick = wsHandleClick;
  wsLoadProjects();
}

function wsHandleClick(ev) {
  var el = ev.target && ev.target.closest ? ev.target.closest("[data-ws-project],[data-ws-act],[data-ws-copy]") : null;
  if (!el || el.disabled) return;
  if (el.hasAttribute("data-ws-project")) { wsPickProject(el.getAttribute("data-ws-project")); return; }
  if (el.hasAttribute("data-ws-copy")) { copyPlain(el.getAttribute("data-ws-copy"), "已复制文档链接"); return; }
  var act = el.getAttribute("data-ws-act");
  if (act === "refresh") wsLoadProjects();
  else if (act === "newDoc") wsOpenDocModal();
  else if (act === "newWeekly") wsOpenDocModal({ weekly: true });
  else if (act === "newFolder") wsOpenFolderModal();
  else if (act === "retryDocs" && wsState.activeId) wsLoadDocs(wsState.activeId);
}

function wsFindProject(id) {
  if (wsState.personal && wsState.personal.id === id) return wsState.personal;
  var list = wsState.projects || [];
  for (var i = 0; i < list.length; i++) if (list[i].id === id) return list[i];
  return null;
}

function wsAvatarHTML(p) {
  var name = String(p.name || "?");
  var fb = '<span class="ws-av-fb" aria-hidden="true">' + esc(name.charAt(0) || "?") + '</span>';
  if (!p.avatar) return '<span class="ws-av ws-av-empty">' + fb + '</span>';
  return '<span class="ws-av"><img src="' + esc(p.avatar) + '" alt="" data-avatar-fallback>' + fb + '</span>';
}

function wsProjectRowHTML(p) {
  var active = p.id === wsState.activeId ? " active" : "";
  var meta = p.is_personal ? "仅自己可见" : "团队项目";
  if (p.description) meta += " · " + p.description;
  return '<button type="button" class="ws-project-btn' + active + '" data-ws-project="' + esc(p.id) + '">'
    + wsAvatarHTML(p) + '<span class="ws-project-meta"><b>' + esc(p.name || "未命名工作区") + '</b><small>' + esc(meta) + '</small></span></button>';
}

function wsProjectsHTML() {
  var list = [];
  if (wsState.personal) list.push(wsState.personal);
  list = list.concat(wsState.projects || []);
  if (!list.length) return emptyState("folder", "暂无工作区", "请先在「接入系统」登录即应账号。");
  return '<div class="ws-projects">' + list.map(wsProjectRowHTML).join("") + '</div>';
}

function wsLoadProjects() {
  if (wsState.projectsLoading) return;
  wsState.projectsLoading = true;
  var box = $("#wsProjects");
  if (box) box.innerHTML = loadingState();
  api("/jiying/api/workspace/projects", { silent: true, timeout: 20000 }).then(function (r) {
    wsState.projectsLoading = false;
    var box = $("#wsProjects");
    if (!box) return;
    if (!r || r.code !== 200) {
      var msg = (r && (r.msg || r.message)) || "加载失败";
      box.innerHTML = emptyState("folder", "工作区加载失败", msg + "（请确认即应账号已登录）", '<button type="button" class="btn btn-ghost btn-sm" data-ws-act="refresh">重试</button>');
      return;
    }
    var d = r.data || {};
    wsState.personal = d.personal_project || null;
    wsState.projects = d.projects || [];
    box.innerHTML = wsProjectsHTML();
    var ids = [];
    if (wsState.personal) ids.push(wsState.personal.id);
    (wsState.projects || []).forEach(function (p) { ids.push(p.id); });
    if (wsState.activeId && ids.indexOf(wsState.activeId) >= 0) { wsSyncActiveProject(); wsLoadDocs(wsState.activeId); }
    else if (wsState.personal && wsState.personal.id) wsPickProject(wsState.personal.id);
    else if (wsState.projects.length) wsPickProject(wsState.projects[0].id);
  });
}

function wsPickProject(id) {
  wsState.activeId = id;
  wsSyncActiveProject();
  wsLoadDocs(id);
}

function wsSyncActiveProject() {
  var p = wsFindProject(wsState.activeId);
  wsState.active = p;
  $$("#wsProjects [data-ws-project]").forEach(function (b) {
    b.classList.toggle("active", b.getAttribute("data-ws-project") === wsState.activeId);
  });
  var title = $("#wsCurrentTitle"), hint = $("#wsCurrentHint");
  if (title) title.textContent = p ? (p.name || "文档") : "文档";
  if (hint) hint.textContent = p ? (p.is_personal ? "个人工作区" : "团队项目") : "选择左侧工作区";
}

function wsLoadDocs(projectId) {
  var req = ++wsState.docsReq;
  wsState.docsLoading = true;
  wsState.docs = [];
  wsState.projectURL = "";
  var box = $("#wsDocs");
  if (box) box.innerHTML = loadingState();
  var openLink = $("#wsOpenProject");
  if (openLink) openLink.hidden = true;
  api("/jiying/api/workspace/documents?workspace=" + encodeURIComponent(projectId), { silent: true, timeout: 20000 }).then(function (r) {
    if (req !== wsState.docsReq) return;
    wsState.docsLoading = false;
    var box = $("#wsDocs");
    if (!box) return;
    if (!r || r.code !== 200) {
      var msg = (r && (r.msg || r.message)) || "请稍后重试";
      box.innerHTML = emptyState("folder", "文档加载失败", msg, '<button type="button" class="btn btn-ghost btn-sm" data-ws-act="retryDocs">重试</button>');
      return;
    }
    var d = r.data || {};
    wsState.docs = d.documents || [];
    wsState.projectURL = d.project_url || "";
    if (d.project) {
      wsState.active = d.project;
      var title = $("#wsCurrentTitle");
      if (title) title.textContent = d.project.name || "文档";
    }
    var openLink = $("#wsOpenProject");
    if (openLink && wsState.projectURL) { openLink.href = wsState.projectURL; openLink.hidden = false; }
    box.innerHTML = wsDocsHTML();
  });
}

function wsDocRowHTML(doc, depth) {
  var isFolder = doc.kind === "folder";
  var typeLabel = isFolder ? "目录" : (doc.document_type === "document" ? "富文本文档" : "Markdown");
  var creator = doc.creator || {};
  var who = creator.name || creator.nickname || "";
  var updated = String(doc.updated_at || "").slice(0, 16).replace("T", " ");
  var meta = typeLabel + (who ? " · " + who : "") + (updated ? " · " + updated : "");
  var actions = "";
  if (!isFolder && doc.web_url) {
    actions = '<a class="btn btn-ghost btn-sm" href="' + esc(doc.web_url) + '" target="_blank" rel="noopener">打开</a>'
      + '<button type="button" class="btn btn-ghost btn-sm" data-ws-copy="' + esc(doc.web_url) + '">复制链接</button>';
  }
  return '<div class="ws-tree-row" style="padding-left:' + (12 + depth * 22) + 'px">'
    + '<span class="ws-tree-ico">' + ico(isFolder ? "folder" : "file") + '</span>'
    + '<div class="ws-tree-main"><b>' + esc(doc.title || "未命名") + '</b><small>' + esc(meta) + '</small></div>'
    + '<div class="ws-tree-actions">' + actions + '</div></div>';
}

function wsDocsHTML() {
  if (!wsState.docs.length) {
    var action = roleAllowed("ops") ? '<button type="button" class="btn btn-primary btn-sm" data-ws-act="newDoc">新建 Markdown 文档</button>' : "";
    return emptyState("folder", "还没有目录或文档", "点击右上角「新建目录」或「新建文档」开始整理；AI 也可以调用工作区接口自动创建周报。", action);
  }
  var children = {};
  wsState.docs.forEach(function (doc) {
    var key = doc.parent_id || "";
    if (!children[key]) children[key] = [];
    children[key].push(doc);
  });
  function sortDocs(list) {
    return list.slice().sort(function (a, b) {
      var ka = a.kind === "folder" ? 0 : 1, kb = b.kind === "folder" ? 0 : 1;
      if (ka !== kb) return ka - kb;
      if ((a.sort_order || 0) !== (b.sort_order || 0)) return (a.sort_order || 0) - (b.sort_order || 0);
      return String(a.title || "").localeCompare(String(b.title || ""), "zh-CN");
    });
  }
  var seen = {};
  var rows = [];
  function walk(parent, depth) {
    sortDocs(children[parent] || []).forEach(function (doc) {
      if (seen[doc.id]) return;
      seen[doc.id] = true;
      rows.push(wsDocRowHTML(doc, depth));
      if (doc.kind === "folder" && depth < 20) walk(doc.id, depth + 1);
    });
  }
  walk("", 0);
  wsState.docs.forEach(function (doc) {
    if (!seen[doc.id]) { seen[doc.id] = true; rows.push(wsDocRowHTML(doc, 0)); }
  });
  return '<div class="ws-tree">' + rows.join("") + '</div>';
}

function wsFolderOptions() {
  var children = {};
  wsState.docs.forEach(function (d) {
    if (d.kind !== "folder") return;
    var key = d.parent_id || "";
    if (!children[key]) children[key] = [];
    children[key].push(d);
  });
  var out = [];
  function walk(parent, prefix, depth) {
    (children[parent] || []).slice().sort(function (a, b) {
      return String(a.title || "").localeCompare(String(b.title || ""), "zh-CN");
    }).forEach(function (f) {
      var path = prefix ? prefix + " / " + (f.title || "未命名") : (f.title || "未命名");
      out.push({ id: f.id, label: path });
      if (depth < 12) walk(f.id, path, depth + 1);
    });
  }
  walk("", "", 0);
  return out;
}

function wsParentSelectHTML(id, weekly) {
  var opts = ['<option value="">项目根目录</option>'];
  if (weekly) opts.push('<option value="__weekly__">自动归档：周报 / ' + new Date().getFullYear() + '（缺失目录自动创建）</option>');
  wsFolderOptions().forEach(function (f) {
    opts.push('<option value="' + esc(f.id) + '">' + esc(f.label) + '</option>');
  });
  return '<select class="select" id="' + id + '">' + opts.join("") + '</select>';
}

function wsContextHTML() {
  var p = wsFindProject(wsState.activeId) || wsState.active;
  var label = p ? (p.name || "工作区") : "未选择";
  if (p && p.is_personal && label !== "个人工作区") label += "（个人工作区）";
  return '<div class="ws-context">' + esc(label) + '</div>';
}

function wsOpenFolderModal() {
  if (!roleAllowed("ops")) { toast("当前角色只读，无法新建目录", "err"); return; }
  if (!wsState.activeId) { toast("请先选择工作区", "err"); return; }
  var body = '<div class="field"><label>所属工作区</label>' + wsContextHTML() + '</div>'
    + '<div class="field"><label for="wsFolderParent">上级目录</label>' + wsParentSelectHTML("wsFolderParent") + '</div>'
    + '<div class="field"><label for="wsFolderTitle">目录名称</label><input class="input" id="wsFolderTitle" maxlength="500" placeholder="例如 周报"></div>';
  showModal("新建目录", body, '<button type="button" class="btn btn-ghost" data-bs-dismiss="modal">取消</button><button type="button" class="btn btn-primary" id="wsFolderSubmit">创建目录</button>');
  var btn = $("#wsFolderSubmit");
  if (btn) btn.addEventListener("click", wsSubmitFolder);
  var input = $("#wsFolderTitle");
  if (input) input.focus();
}

function wsSubmitFolder() {
  var input = $("#wsFolderTitle");
  var title = input ? String(input.value || "").trim() : "";
  if (!title) { toast("请输入目录名称", "err"); if (input) input.focus(); return; }
  var btn = $("#wsFolderSubmit");
  if (!btn || btn.disabled) return;
  btn.disabled = true;
  btn.textContent = "创建中…";
  var parentId = ($("#wsFolderParent") && $("#wsFolderParent").value) || "";
  api("/jiying/api/workspace/folders/create", { method: "POST", form: { workspace: wsState.activeId, title: title, parent_id: parentId }, silent: true, timeout: 25000 }).then(function (r) {
    btn.disabled = false;
    btn.textContent = "创建目录";
    if (!r || r.code !== 200) { toast((r && (r.msg || r.message)) || "创建目录失败", "err"); return; }
    closeModal();
    toast("目录已创建", "ok");
    wsLoadDocs(wsState.activeId);
  });
}

function wsWeekRange(base) {
  var now = base ? new Date(base.getTime()) : new Date();
  var diff = (now.getDay() + 6) % 7;
  var monday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - diff);
  var sunday = new Date(monday.getFullYear(), monday.getMonth(), monday.getDate() + 6);
  function pad(n) { return n < 10 ? "0" + n : String(n); }
  function day(d) { return d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate()); }
  return { monday: day(monday), sunday: day(sunday), year: String(monday.getFullYear()) };
}
function wsWeeklyTitle() {
  var r = wsWeekRange();
  return "周报（" + r.monday + " ~ " + r.sunday + "）";
}
function wsWeeklyTemplate() {
  var r = wsWeekRange();
  return "# 周报（" + r.monday + " ~ " + r.sunday + "）\n\n## 本周完成\n- \n\n## 进行中\n- \n\n## 下周计划\n- \n\n## 风险与需要协调\n- \n";
}

function wsOpenDocModal(opts) {
  opts = opts || {};
  var weekly = opts.weekly === true;
  if (!roleAllowed("ops")) { toast("当前角色只读，无法新建文档", "err"); return; }
  if (!wsState.activeId) { toast("请先选择工作区", "err"); return; }
  var body = '<div class="field"><label>所属工作区</label>' + wsContextHTML() + '</div>'
    + '<div class="field"><label for="wsDocParent">上级目录</label>' + wsParentSelectHTML("wsDocParent", true) + '</div>'
    + '<div class="field"><label for="wsDocTitle">文档标题</label><input class="input" id="wsDocTitle" maxlength="500" placeholder="例如 2026-W53 周报"></div>'
    + '<div class="field"><label for="wsDocType">文档类型</label><select class="select" id="wsDocType"><option value="markdown">Markdown 文档（可写入正文）</option><option value="document">富文本文档（空文档，正文到即应编辑）</option></select></div>'
    + '<div class="field" id="wsDocContentField"><div class="ws-field-head"><label for="wsDocContent">正文（Markdown）</label><button type="button" class="btn btn-ghost btn-sm" id="wsFillTemplate">填入周报模板</button></div><textarea class="input ws-doc-content" id="wsDocContent" rows="10" placeholder="支持 Markdown；留空则创建空文档"></textarea></div>'
    + '<p class="hint">创建后会写入正文（约需 3 秒保存）；已有同名文档不会覆盖。</p>';
  showModal(weekly ? "新建本周周报" : "新建文档", body, '<button type="button" class="btn btn-ghost" data-bs-dismiss="modal">取消</button><button type="button" class="btn btn-primary" id="wsDocSubmit">' + (weekly ? "创建本周周报" : "创建文档") + '</button>');
  var typeSel = $("#wsDocType");
  if (typeSel) typeSel.addEventListener("change", function () {
    var field = $("#wsDocContentField");
    if (field) field.hidden = typeSel.value === "document";
  });
  if (weekly) {
    var titleInput = $("#wsDocTitle");
    var parentSel = $("#wsDocParent");
    var contentArea = $("#wsDocContent");
    if (titleInput) titleInput.value = wsWeeklyTitle();
    if (parentSel) parentSel.value = "__weekly__";
    if (contentArea) contentArea.value = wsWeeklyTemplate();
  }
  var fillBtn = $("#wsFillTemplate");
  if (fillBtn) fillBtn.addEventListener("click", function () {
    var area = $("#wsDocContent");
    if (!area) return;
    if (String(area.value || "").trim()) { toast("正文已有内容，未覆盖", "info"); return; }
    area.value = wsWeeklyTemplate();
    var titleInput2 = $("#wsDocTitle");
    if (titleInput2 && !String(titleInput2.value || "").trim()) titleInput2.value = wsWeeklyTitle();
    var parentSel2 = $("#wsDocParent");
    if (parentSel2 && parentSel2.value === "") parentSel2.value = "__weekly__";
    area.focus();
  });
  var btn = $("#wsDocSubmit");
  if (btn) btn.addEventListener("click", wsSubmitDoc);
  if (!weekly) {
    var input = $("#wsDocTitle");
    if (input) input.focus();
  }
}

function wsSubmitDoc() {
  var input = $("#wsDocTitle");
  var title = input ? String(input.value || "").trim() : "";
  if (!title) { toast("请输入文档标题", "err"); if (input) input.focus(); return; }
  var docType = ($("#wsDocType") && $("#wsDocType").value) || "markdown";
  var content = docType === "markdown" ? (($("#wsDocContent") && $("#wsDocContent").value) || "") : "";
  var btn = $("#wsDocSubmit");
  if (!btn || btn.disabled) return;
  btn.disabled = true;
  btn.textContent = content ? "创建并写入中…" : "创建中…";
  var parentVal = ($("#wsDocParent") && $("#wsDocParent").value) || "";
  var form = { workspace: wsState.activeId, title: title, document_type: docType, content: content };
  if (parentVal === "__weekly__") form.folder_path = "周报/" + wsWeekRange().year;
  else form.parent_id = parentVal;
  api("/jiying/api/workspace/documents/create", {
    method: "POST", silent: true, timeout: 40000, form: form
  }).then(function (r) {
    btn.disabled = false;
    btn.textContent = "创建文档";
    if (!r || r.code !== 200) { toast((r && (r.msg || r.message)) || "创建文档失败", "err"); return; }
    var d = r.data || {};
    toast(d.content_written ? "文档已创建并写入正文" : "文档已创建", "ok");
    wsShowCreated(d);
    wsLoadDocs(wsState.activeId);
  });
}

function wsShowCreated(d) {
  if (!d || !d.document) return;
  var url = d.web_url || "";
  var folder = (d.folder_path || []).join(" / ") || "根目录";
  var body = '<p class="ws-created-msg">「' + esc(d.document.title || "") + '」已创建在 ' + esc(folder) + (d.content_written ? "，正文已写入。" : "。") + '</p>'
    + (url ? '<div class="field"><label>文档链接</label><div class="input-row"><input class="input mono" id="wsCreatedURL" readonly value="' + esc(url) + '"><button type="button" class="btn btn-ghost btn-sm" id="wsCopyCreated">复制链接</button></div></div>' : "");
  showModal("创建成功", body, (url ? '<a class="btn btn-primary" href="' + esc(url) + '" target="_blank" rel="noopener">在即应打开</a>' : "") + '<button type="button" class="btn btn-ghost" data-bs-dismiss="modal">完成</button>');
  var copyBtn = $("#wsCopyCreated");
  if (copyBtn) copyBtn.addEventListener("click", function () { copyPlain(url, "已复制文档链接"); });
}
