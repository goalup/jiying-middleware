/* 38-render-table.js: 控制台源分片（构建时按顺序拼接）。 */
  /* ---------- 渲染表 ---------- */
  var renderers = {
    home: renderHome,
    connect: renderConnect,
    pool: renderPool,
    dingtalk: renderDingTalk,
    chat: renderChat,
    workspace: renderWorkspace,
    scripts: renderScripts,
    features: renderFeatures,
    agent: renderAgent,
    cron: renderCron,
    webhooks: renderWebhooks,
    executions: renderExecutions,
    tasks: renderTasks,
    market: renderMarket,
    audit: renderAudit,
    observe: renderObserve,
    logs: renderLogs,
    roles: renderRoles,
    ai: renderAI
  };

  // 需要定时轮询的视图：切换视图时自动启动，离开时由 switchView 清理。
  var POLL = { home: function () { refreshHome(true); }, features: loadFeatures, observe: loadObserve, executions: function () { loadExecutions(true); } };
  var POLL_MS = { home: 10000, features: 10000, observe: 5000, executions: 8000 };
