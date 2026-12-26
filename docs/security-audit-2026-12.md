# 安全审计报告（2026-12）

本轮针对即应中间件的应用层安全做了一次系统审计与加固。审计基线为 `260924-fix-audit-hardening` 分支（`a958e9b`），加固工作在 `fix/security-hardening-wave2` 分支完成。范围限定在项目自身代码与随仓库交付的部署示例，不涉及任何线上服务器、网络设备或外部环境。

## 1. 范围与方法

- 逐文件阅读应用入口、配置、路由注册、鉴权中间件、日志与审计、密钥存储、HTTP 出口、上传/路径处理与前端渲染代码。
- 在修改前先确认漏洞证据（文件与行号），再以最小改动修复并补充针对性测试。
- 通过 `go test ./...`、`go test -race ./...`、`go vet ./...`、`go build ./...`、`gofmt -l .` 与 `gitleaks` 验证回归与仓库红线。
- 依赖版本仅做人工核对，本轮未升级任何第三方依赖。

## 2. 发现与修复

严重级别：`高` = 可直接导致越权、凭据泄露或远程代码/数据风险；`中` = 需要特定前置条件但影响明确；`低` = 纵深防御与配置收敛。

| 编号 | 级别 | 发现（证据） | 根因 | 修复 | 验证 |
| --- | --- | --- | --- | --- | --- |
| A1 | 中 | `main.go` 硬编码 `addr := "0.0.0.0:" + port`，无监听地址配置 | 默认对全网卡暴露，缺少最小暴露面 | 新增 `http.bind` / `JIYING_BIND`，默认 `127.0.0.1`，`net.JoinHostPort` 组装并打印实际地址（`core/config.go:77`、`main.go:82`）；`Dockerfile:23` 显式 `JIYING_BIND=0.0.0.0` 保持容器可用 | `TestSecurityConfigDefaultsAndEnvOverride`、`TestApplyYamlConfSecurityDefaults` |
| A2 | 高 | `core/health.go` 中 `/readyz`、`/metrics` 匿名可读，经 nginx 后公网可达 | 探针与指标未做访问控制，指标暴露运行与队列信息 | `/healthz` 保持匿名且仅返回 `{"status":"ok"}`；`/readyz`、`/metrics` 加 `requireMetricsAuth()`，使用 `JIYING_METRICS_TOKEN` 常量时间比较，支持 `metrics.allow_anonymous: true` 兼容旧部署（`core/health.go:16-47`、`core/config.go:114`）；公网 nginx 示例直接 `return 403`（`deploy/nginx.conf`） | `TestMetricsRequiresTokenByDefault`、`TestMetricsRejectsWrongToken`、`TestMetricsAllowAnonymousCompatibility`、`TestHealthzIsAnonymous` |
| A3 | 高 | `core/init2.go` 使用 `gin.New()` 默认信任所有代理，`utils.GetClientIP` 用 `RemoteIP`，`aidocs.go`/`login.go`/`securityHeaders` 直接采信 `X-Forwarded-Proto` | 客户端可伪造 `X-Forwarded-For` 与 `X-Forwarded-Proto`，绕过登录限流键、污染审计来源并影响 Cookie `Secure`/HSTS 判定 | 新增 `core/proxy.go`（`IsTrustedProxy`、`RequestIsHTTPS`、`ConfigureTrustedProxies`）；引擎创建即回环兜底（`core/init2.go:29`），读取配置后应用 `http.trusted_proxies` / `JIYING_TRUSTED_PROXIES`（默认 `127.0.0.1,::1`）；`utils.GetClientIP` 改用 `ClientIP()`；用 `RequestIsHTTPS` 统一替换直接读取转发头 | `TestClientIPIgnoresForwardedForFromUntrustedSource`、`TestClientIPTakesForwardedForFromTrustedProxy`、`TestRequestIsHTTPSRequiresTrustedProxy` |
| A4 | 高 | `core/jiying_api.go` 的 `/send`、`/send/unified`、`/send/image`、`/send/file`、`/send/card`、`/send/markdown`、`/send/link`、`/send/chart` 未显式 `requireRole`，只读 API Key 或低权限身份可触发发送 | 路由级角色校验缺失，鉴权仅依赖登录态 | 全部发送与上传写接口补齐 `requireRole(RoleOps)`（`core/jiying_api.go:374-383`） | `TestWriteRoutesRequireAuthentication`、`TestReadonlyAPIKeyCannotCallOpsWriteRoute`、`TestRequireRoleEnforcesAPIKeyScope` |
| A5 | 中 | 全站无统一 CSRF 中间件，仅依赖 `sameOriginOnly()`、`SameSite=Lax` 与各接口局部校验 | 纵深防御不足，跨站写请求边界分散 | 新增全局 `csrfProtection()` 引擎中间件（`core/init2.go:36`、`core/proxy.go:96`），对 POST/PUT/PATCH/DELETE 校验 Origin/Referer 与 Host 同源，放行无头客户端、Bearer API Key 与专用校验路径 | `TestCSRFRejectsCrossOriginBrowserWrite`、`TestCSRFAcceptsSameOriginBrowserWrite`、`TestCSRFAcceptsHeaderlessNonBrowserWrite`、`TestCSRFAcceptsAPIKeyWriteRegardlessOfOrigin` |
| A6 | 中 | 密码强度只在部分入口校验，`SetPassword` 本身无约束（`develop/users/users.go`） | 创建、修改、重置路径策略不一致 | 新增 `ValidatePassword` / `SetPassword` 统一最小长度、弱口令与重复字符校验（`develop/users/users.go:232,264`），`ForgetPassword` 显式先校验（`develop/gin/login.go:206`） | `TestValidatePassword`、`TestSetPasswordEnforcesPolicy`、`TestWriteInitialPasswordFilePermissions` |
| B1 | 中 | `core/secret_redact.go` 仅覆盖少量模式，运行日志与审计字段未统一脱敏 | 凭据进入日志/审计后可能被回显或归档 | 重写为精确值替换 + 模式替换双轨（`core/secret_redact.go:81`），覆盖 Authorization/Cookie、key=value 凭据、敏感查询参数、URL userinfo、`jy_` token 与存储中的连接/应用/账号/插件/Agent 密钥；日志写入与审计记录统一调用（`core/loggers.go:180`、`core/audit.go:112`） | `TestRedactSecretTextMasksStoredAndPatternSecrets`、`TestAuditAndLogsUseRedaction` |
| B2 | 中 | `core/icon_api.go` 使用 `http.DefaultClient` 直接请求外部图标服务，无地址与响应校验 | 图标代理成为可控出站入口，可被用于 SSRF 或环境代理穿透 | 图标地址先经 `validateOutboundURL` 校验，改用 `safeOutboundHTTPClient`（禁环境代理、DNS 解析后复验、重定向复验，`core/netguard.go:129`），校验响应状态非空（`core/icon_api.go:85-111`） | `TestIconProxyRejectsPrivateDestination`、`TestIconProxyUsesSafeOutboundClient`、`TestIconProxyDefaultClientAvoidsEnvironmentProxy` |
| B3 | 高 | `develop/gin/upload_path.go` 旧 `safeUploadRel` 先剥离前导 `/` 并静默规范化，`safeJoinUnder` 未检查符号链接越界 | 上传/文件接口可能被 `..`、绝对路径或符号链接穿越到根目录外 | `safeUploadRel` 拒绝前导 `/`、`%2e`、`..` 段与 NUL；`safeJoinUnder` 用 `filepath.Abs`+`Rel` 与逐级 `Lstat` 拒绝符号链接，并对已存在的最近祖先做 `EvalSymlinks` 校验（`develop/gin/upload_path.go:12-100`） | `TestSafeJoinUnderRejectsTraversal`、`TestSafeJoinUnderRejectsSymlinkEscape`、`TestSafeUploadName` |
| B4 | 中 | `views2-patch/assets/relay.js` 的 `avatarInner()` 直接将头像地址拼入 `<img src>`，仅做 HTML 转义，未限制协议 | `javascript:`、`data:` 等 URL 可注入渲染结果 | 新增 `safeAvatarURL()` 仅放行 `http(s)`、`data:image/` 与站内相对路径，拒绝带协议的其他地址（`views2-patch/assets/relay.js:1259-1272`）；`configFieldHTML` 的 `id` 属性统一转义 | 人工核查全部 `innerHTML`/`href`/`src` 拼接点；`node --check` 语法校验 |
| B5 | 低 | `/metrics` 收紧后，前端运行观测页直接 `fetch("/metrics")` 无凭据 | 默认安全配置下观测页出现未处理的 401 | 前端处理 401/403，展示「需鉴权」提示与配置说明（`views2-patch/assets/relay.js:5160`），并补充 `.t-val.t-warn` 样式 | 前端语法校验与人工路径核查 |

## 3. 已核查且未发现缺口

- **静态加密**：连接密钥、插件 `secret`、账号凭据、Agent API Key 均以 `enc:v1:` 密文落盘；API Key 只保存 SHA-256 摘要，页面不回显已存密钥。
- **会话与初始口令**：会话 Cookie 为 `HttpOnly`、`SameSite=Lax`，HTTPS 下附加 `Secure`；初始管理员口令文件以 `0600` 写入，改密与禁用通过会话 epoch 失效。
- **出口网络守卫**：`validateOutboundURL` 拒绝 userinfo、localhost/`.local`、私网、链路本地、CGNAT 与云元数据地址；`safeOutboundHTTPClient` 在连接与重定向阶段复验，媒体抓取、应用资料拉取与图标代理均已接入。私网放行需显式 `JIYING_ALLOW_PRIVATE_HOSTS=1`，元数据地址始终拒绝。
  Wave 8 起 Agent 模型 `base_url` 在保存与 `callChat` 运行期同样走上述守卫。
- **脚本与控制台**：每次 Python 执行使用独立工作目录、只读插件副本和 `prlimit` 限制，并在 mount namespace 中隐藏平台数据/资源目录；`[network:false]` 再叠加 network namespace，缺少 `unshare` 或内核不支持时失败关闭。脚本不再持有控制台账号凭据，改用一次性、绑定会话的 `JIYING_SCRIPT_TOKEN` 调用仅回环可访问的发送端点；JavaScript 在 goja 运行时内执行。该隔离不等同于容器或 seccomp 沙箱，仍只应安装可信来源插件。
- **匿名路由**：`/healthz`、`/jiying/ai.txt`、`/jiying/openapi.json` 与 `/ext/ping` 均不接触业务数据或写操作。
- **前端渲染抽查**：`emptyState`、`loadingState`、`errorState`、`toast`、`confirmDialog`、`pluginIcon`、`logRowHTML`、`configFieldHTML`、`renderPoolAccount` 等拼接点均使用 `esc()`/`jsArg()`，`showModal` 标题使用 `textContent`；未发现其他可到达的脚本注入点。
- **依赖核对**：`go.mod` 直接依赖为 gin 1.12.0、bbolt 1.5.0、goja（2026-08）、yaml.v3、gorilla/sessions、robfig/cron v3、x/crypto 0.48.0，无已知明显过旧或滞留的高危组件，本轮不升级。

## 4. 残余风险

以下项目本轮未改动，建议后续处理：

1. **内部 API 出站客户端未统一走 `safeOutboundHTTPClient`**：已关闭。`core/jiying_user.go` 使用 `newAccountHTTPClient`（cookie jar + 连接/重定向复验），`core/media_io.go` 使用 `safeOutboundHTTPClient`。Agent 模型请求在 Wave 8 起同样走该守卫。
2. **Agent `base_url` 配置保存前未做出口地址校验**：已在 Wave 8 关闭。`POST /jiying/api/agent/config` 保存前与 `callChat` 运行期均调用 `validateOutboundURL`；模型请求改用 `safeOutboundHTTPClient`。默认拒绝回环、私网与云元数据地址；内网模型需显式 `JIYING_ALLOW_PRIVATE_HOSTS=1`，元数据地址始终拒绝。
3. **`/ext/ping` 匿名可用**：仅返回 `pong`，但会暴露服务存在与存活状态；如需收敛可加登录或纳入反向代理访问限制。
4. **指标令牌仅支持单一静态值**：已在 Wave 12 关闭。`/metrics` 与 `/readyz` 同时接受 `JIYING_METRICS_TOKEN` 与可选的 `JIYING_METRICS_TOKEN_PREVIOUS`（逗号分隔旧令牌）。轮换时先把旧令牌写入 previous、新令牌写入主变量，等采集器切到新令牌后再清空 previous。旧令牌应尽快撤销。
5. **`safeOutboundHTTPClient` 的私网放行开关全局生效**：开启 `JIYING_ALLOW_PRIVATE_HOSTS=1` 后同一进程的所有出站都将允许私网，建议按功能拆分更细的放行策略。

## 7. Wave 9 控制台边界（2026-12-25）

| 编号 | 级别 | 发现 | 修复 | 验证 |
| --- | --- | --- | --- | --- |
| W9-1 | 高 | master/ops API Key 可写权限表、连接凭据、Agent/账号 AI/钉钉配置 | 高危写接口追加 `requireConsoleSession`；OpenAPI 按 method+path 标 `cookieAuth` | `TestAPIKeyCannotWriteConsoleBoundary`、`TestConsoleSessionCanWriteBoundary`、`TestOpenAPIMarksConsoleWritesCookieAuth` |
| W9-2 | 中 | `GET /roles` 向 master API Key 返回全部成员与主人 | 仅非 API Key 的 master 控制台会话返回 `roles`/`app_roles`/`masters` | `TestGetRolesSensitiveFieldsNeedConsoleMaster` |
| W9-3 | 中 | `agent.run` 等审计写入 prompt/args 正文 | `auditArgsSummary` 只记 trim 后 UTF-8 字符数；HTTP 与 Agent 内部 `dingtalk.tool` 共用 | `TestRunAuditsOmitPromptAndArgs`、`TestAuditArgsSummaryOmitsBody` |

Wave 11 补充：`GET /roles` 的 `me` 改用 `requestRole(c)`，与 API Key scope 一致；权限表仍仅浏览器 master 会话可见。HTTP 服务器补充读请求/空闲超时与请求头上限（不设 `WriteTimeout`，避免截断 `/sselogs`）；停机先 `Shutdown` 等待在途请求，再停账号轮询并落盘消息统计与审计。验证见 `TestGetRolesMeMatchesRequestRole`、`TestNewHTTPServerHardening` 与 `TestStopAccountAIPollerWhenNotStartedIsImmediateAndIdempotent`。

自动化能力保持 API Key 可用：`GET /agent/config`、`POST /agent/run`、`GET /agent/tools`、`GET /account-ai/config`、`POST /account-ai/poll`、`POST /dingtalk/tool`，以及发消息、任务、定时、feature/script/skill run。

## 5. 部署侧建议

- 二进制部署保持默认 `http.bind: 127.0.0.1`，由本机反向代理对外；容器镜像已设置 `JIYING_BIND=0.0.0.0`，通过 `docker run -p 127.0.0.1:8080:8080` 控制暴露范围。
- 配置 `JIYING_METRICS_TOKEN` 为随机长令牌，只在内网采集器使用；公网 nginx 入口继续拒绝 `/metrics` 与 `/readyz`。
- 反向代理必须写入 `X-Forwarded-For`；代理地址与 `http.trusted_proxies` 保持一致，非受信来源的转发头不会被采信。
- 沿用 `deploy/nginx.conf` 的 HTTPS 与安全头配置；旧部署若需兼容匿名采集，显式配置 `metrics.allow_anonymous: true`。

## 6. 相关提交

- `fix(security): 收紧默认监听、探针与可信代理配置`
- `fix(security): 补齐发送路由鉴权、CSRF 与口令强度校验`
- `fix(security): 扩展日志脱敏、SSRF 与上传路径校验并修复前端头像协议注入`
- `docs(security): 同步默认监听、指标令牌与代理部署说明`

## 8. Wave 12 指标令牌轮换（2026-12-25）

| 编号 | 级别 | 发现 | 修复 | 验证 |
| --- | --- | --- | --- | --- |
| W12-1 | 中 | `/metrics` 与 `/readyz` 只接受单一静态令牌，轮换必须重启且旧采集器立刻 401 | `requireMetricsAuth` 同时校验主令牌与 `JIYING_METRICS_TOKEN_PREVIOUS`；对全部候选做常量时间比较后累积匹配 | `TestMetricsPrimaryTokenOnly`、`TestMetricsPreviousTokensDuringRotation`、`TestMetricsPreviousOnlyWhenPrimaryEmpty`、`TestMetricsBothTokensEmptyUnauthorized`、`TestMetricsAnonymousStillBypassesRotation` |
| W12-2 | 低 | Wave 10 发送失败不扣配额缺少回归测试 | 新增发送 markdown/text 连续失败后再成功的配额断言 | `TestAccountAISendFailureDoesNotConsumeQuota` |

## 9. Wave 13 Panic 恢复日志（2026-12-25）

| 编号 | 级别 | 发现 | 修复 | 验证 |
| --- | --- | --- | --- | --- |
| W13-1 | 中 | `gin.RecoveryWithWriter(io.Discard)` 静默吞掉 handler panic，客户端仅见 500，日志无堆栈，线上无法定位 | 改为 `panicRecoveryWithLogger`：Error 级记录 `panic recovered:` + panic 值 + `debug.Stack()`，经 `Loggers.Error`/`redactSecretText` 脱敏；不记录请求头/Cookie/Authorization/请求体/查询串 | `TestPanicRecoveryLogsAndReturnsJSON`、`TestPanicRecoveryDoesNotRewriteCommittedResponse` |
| W13-2 | 低 | gin 默认 Recovery 会把请求头写入日志，可能泄露 Authorization/Cookie | 只记 panic 值与堆栈；`http.ErrAbortHandler` 重新抛出且不写错误日志；已写出的响应不重复写 500 | `TestPanicRecoveryLogsAndReturnsJSON`、`TestPanicRecoveryRethrowsErrAbortHandler` |

## 10. Wave 15 签名入站 Webhook（2026-12-26）

签名入站 Webhook 新增公开入口 `POST /webhook/<source_id>`，需要独立核对伪造请求、重放、来源限制与凭据泄露。源配置仅允许登录后的主控浏览器会话维护；secret 以 `enc:v1:` 密文落盘，创建响应是唯一返回明文 secret 的位置，列表、更新响应、审计与日志均不回显 secret。

| 编号 | 级别 | 风险 | 修复 | 验证 |
| --- | --- | --- | --- | --- |
| W15-C3-1 | 高 | 公开无登录入口可被伪造、重放或批量触发 | 请求校验源存在且启用、IP 白名单、正文上限、±300 秒时间戳、8-128 字符安全 nonce、常量时间 HMAC-SHA256 比较、同源 10 分钟 nonce 去重与每分钟固定窗口限流；失败分别在入队前返回明确 4xx，成功返回 202 | `TestWebhookInboundSignatureAndTaskBody`、`TestWebhookInboundRejectsBadRequests`、`TestWebhookInboundDisabledAndIPAndRateLimit`、`TestWebhookRouteRegistrationAllowsAllMethodsFor405` |
| W15-C3-2 | 高 | 管理 API 返回 secret 或非主控身份读取/修改 Webhook 配置 | 五个管理端点统一 `requireLogin` + `requireRole(RoleMaster)` + `requireConsoleSession`；`webhookView` 永不包含 secret；创建响应单独返回一次明文 secret 与签名示例；创建、更新、删除、启停与触发均写审计 | `TestWebhookManagementAPIAndSecretIsolation` |
| W15-C3-3 | 中 | 触发请求携带的正文通过事务参数、脚本上下文或审计泄露敏感数据 | 原始正文只按配置上限读入，超过源上限返回 413；传给任务与脚本前按 16 KiB 截断；`webhook.trigger` 审计仅记录 source_id、task_id、状态码和实际大小，不记录正文或 secret | `TestWebhookInboundSignatureAndTaskBody`、`TestWebhookManagementAPIAndSecretIsolation` |
| W15-C3-4 | 中 | 白名单信任 `X-Forwarded-For`，使伪造头绕过来源控制 | 白名单按 `Request.RemoteAddr` 的 TCP 对端解析，仅支持 IP 与 CIDR；不读取 `X-Forwarded-For`。部署文档要求公网入口在 nginx 按真实客户端做访问控制，8080 保持回环，且说明代理后对端为代理地址的边界 | `TestWebhookInboundDisabledAndIPAndRateLimit` |
| W15-C3-5 | 中 | 外部触发绕过统一任务队列的重试与取消语义，或失败后无痕 | 校验通过后以 `source=webhook:<id>`、`Silent=true` 入队执行目标功能，不再创建独立 goroutine；任务遵循既有超时、重试、取消与执行账本，审计 `webhook.trigger` 记录入队状态 | `TestWebhookQueueRetryAndCancel`、`TestWebhookInboundSignatureAndTaskBody` |

部署侧建议：`/webhook/` 走独立 nginx location，显式限制请求体并关闭访问日志中的查询串；Webhook 请求不要求 Cookie 或 API Key，不应把该路径接入会话认证，也不要把 8080 直接暴露到公网。需要按外部来源 IP 做白名单时，在 nginx 或上游负载均衡器拒绝对应来源，或让直连服务的对端地址可被校验。`deploy/nginx.conf` 保持 `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for`，用于控制台登录、审计与限流；Webhook 白名单仍按直连对端判定。

自动化回归覆盖签名成功与正文入队、错签/过期/缺头/重放、正文超限、禁用与不存在、限流、IP 白名单、secret 加密与响应/审计不回显，以及经队列的重试与取消语义。人工复核前端 Webhook 页仅主控会话可见，签名示例在浏览器本地用 WebCrypto 计算，secret 不提交服务端；运行 `node --check views2-patch/assets/relay.js` 校验语法。
