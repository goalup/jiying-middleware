# 架构与改动地图

Relay 把即应应用/账号通道中的消息、定时任务和 Webhook 归一进统一任务队列，再由内置、HTTP、脚本或 Agent 功能执行。控制台负责配置、授权与排障，真正执行始终经过队列、审计与指标。

## 运行数据流

```text
应用 WebSocket / 账号轮询
        |
        v
事件归一、cursor 去重与确认
        |
        v
统一任务队列（聊天 / 定时 / Webhook / 确认卡片）
        |
        +--> 内置功能
        +--> HTTP 功能（受控出站）
        +--> JS / Python 脚本与插件
        +--> Agent 工具调用
        |
        v
结果回发原会话 + 执行账本 + 审计 + 指标
```

接入事件先归一为内部消息/任务，记录 cursor 并在业务成功后推进确认水位；任务队列按来源、归属、超时、重试和并发策略调度。功能执行结果由发送统一入口回到原会话，同时写入执行记录、审计或 Prometheus 指标。Webhook 复用同一功能执行与任务队列，但入口额外执行签名、时间窗、来源与限流检查。

## Go 包职责与依赖方向

```text
main.go
  -> develop/gin（控制台与 HTTP 页面）
  -> core（业务核心、初始化与后台循环）
  -> develop/users（用户存储/校验）
  -> develop/a_boltdb（bbolt 桶适配）
  -> utils（无业务反向依赖的工具）
```

- `main.go`：解析启动方式，组织配置、日志、进程与服务启动。
- `core`：接入、队列、功能、Agent、MCP、权限、审计、指标及控制台 API 的主要实现；通过全局初始化、回调和接口向其他包暴露能力。
- `develop/gin`：控制台静态页面、登录/2FA 会话流程、上传和管理路由；通过 `core.Server` 注册路由并调用 `core` 提供的业务函数。
- `develop/users`：控制台用户数据与口令/身份校验。
- `develop/a_boltdb`：bbolt 存储封装，core 通过 `Bucket` 接口访问持久化。
- `utils`：加密、环境、ID、进程与通用辅助函数，不反向导入业务包。

初始化顺序由 `core.InitCore`、`core.init*` 文件与 `develop/gin/init.go` 的 `init()` 协作完成：core 先建立日志、存储、路由基础与后台任务，gin 包再注册控制台页面和 API 路由。避免新增循环依赖；需要通过回调解耦时沿用现有 setter/接口模式。

## core 域到文件组映射

| 领域 | 主要文件 | 职责 |
| --- | --- | --- |
| HTTP 控制台 API | `jiying_api*.go` | API 路由注册、总览、功能/脚本、自动化、会话、媒体与统计 |
| 即应接入与协议 | `jiying_app.go`、`jiying_protocol.go`、`jiying_poll.go`、`jiying_sender.go` | 客户端配置、协议解析、轮询重连、发送与状态 |
| 账号与应用连接池 | `apppool*.go`、`accountpool.go`、`connect*.go`、`connections_api.go` | 会话路由、默认出口、连接 CRUD 与账号会话 |
| 统一任务队列 | `taskq*.go`、`executions.go`、`task_metrics.go` | 入队、调度、worker、取消/重试/删除、执行账本与指标 |
| 功能与脚本 | `feature.go`、`feature_runtime.go`、`feature_scripts.go`、`feature_http.go`、`feature_masters.go` | 功能目录、内置/HTTP/脚本执行、插件脚本与主控列表 |
| Agent | `agent.go`、`agent_history.go`、`agent_run.go`、`agent_api.go` | 模型配置、历史裁剪、工具调用、选择等待与管理 API |
| MCP Server/Client | `mcp.go`、`mcp_client*.go` | 对外 MCP 暴露、外部 MCP 配置、握手、RPC 与工具桥接 |
| 2FA 与登录安全 | `twofa.go`、`twofa_crypto.go`、`twofa_login.go`、`twofa_api.go`、`login_guard.go` | 2FA 记录、TOTP、登录挑战、恢复码与登录限流 |
| 定时与 Webhook | `croncmds*.go`、`webhooks.go` | 定时模型、解析、调度、回放与签名 Webhook |
| 审计/指标/日志 | `audit.go`、`stats.go`、`loggers.go`、`logtail.go`、`health.go`、`readiness.go` | 审计导出、统计、日志、健康与就绪检查 |
| 插件与市场 | `plugin_*.go`、`market.go`、`skills.go` | 插件配置、清单、鉴权、市场签名与技能 |
| 钉钉连接器 | `dingtalk_*.go`、`dingtalk_api.go` | 钉钉连接、媒体、主题与工具适配 |
| 媒体与安全基础 | `media*.go`、`netguard.go`、`secret_*.go`、`proxy.go` | 媒体读写、SSRF 防护、密钥加密与脱敏 |

## HTTP 路由分组与鉴权模型

- `core/init2.go` 创建 Gin 服务与基础中间件；`core/jiying_console.go`、`core/jiying_api.go` 及各 `*_api.go` 调用 `registerXxxAPI()` 注册路由。
- 控制台会话路由在 `develop/gin/login.go` 与 `develop/gin/init.go`：登录态通过会话 Cookie 校验；登录与敏感操作使用同源检查中间件（`develop/gin/origin_guard.go`）与 CSRF/来源约束。
- 业务 API 多位于 `/jiying/api`，使用 `requireLogin`、`requireConsoleSession`、`requireRole` 或 API Key scope 校验；`core/apikeys.go` 定义 API Key 认证与权限，`core/roles.go` 定义主控/运营/只读角色。
- 匿名端点包括健康检查 `GET /healthz`、就绪 `GET /readyz`、指标 `GET /metrics`（按配置 Token 保护），以及公开的 AI 接入文档。
- Webhook 入口为 `POST /webhook/<source_id>`（`core/webhooks.go`），校验时间戳、Nonce、HMAC-SHA256、来源地址与限流后入队。
- MCP 请求入口为 `POST /mcp`（`core/mcp.go`），使用已授权功能目录；MCP Client 管理 API 在 `core/mcp_client_api.go`。
- 静态资源由 `views2-patch/assets` 提供：`/assets/relay.js`、`/assets/relay.css`、`/assets/login.js`，HTML 不加载额外脚本或样式。

## 持久化与后台循环

bbolt 桶由 `core/bucket.go` 与 `develop/a_boltdb/bucket.go` 统一访问。主要 key 包括应用连接 `relay_apps`、会话到应用/账号映射 `relay_conv_apps`/`relay_conv_accounts`、任务与消息统计、功能/插件/定时/Webhook/API Key/Agent/MCP 配置以及审计和用户数据。敏感密钥使用 `enc:v1:` 密文落盘并集中脱敏。

后台循环包括任务 worker（`taskq.go`）、即应轮询与重连（`jiying_poll.go`）、定时调度与补跑（`croncmds*.go`）、消息统计 flush（`jiying_msg_stats.go`）、登录限流清理、Webhook 重放/限流、Agent 历史清理与连接状态刷新。项目按单实例写入设计；多实例部署边界见 `docs/production.md`。

## 前端结构

- 源分片：`frontend/console/js/`（i18n、导航、工作台、接入、消息、插件/技能、功能、Agent、执行、定时、Webhook、任务、日志、连接池、钉钉、市场、审计、观测、AI 接入、渲染与启动）；`frontend/console/css/`（tokens、布局、组件、页面、响应式、细节与账号安全）。
- 构建：`frontend/console/build.json` 显式列出有序分片与输出，`scripts/build_frontend.py` 使用 Python 3 标准库拼接并原子写入 `views2-patch/assets/relay.js|css`，`--check` 检测生成物漂移。
- JS 由构建脚本补充固定 IIFE 包装与自动生成头；`DICT`、导航、`t()`/`data-i18n` 与渲染表驱动控制台文案。导航与页面渲染表位于前端启动段，新增视图需同步导航与渲染分派。
- CSS 使用 `:root` 变量、浅色/深色主题与移动端媒体查询；响应式与细节分片顺序不能随意调整。
- `login.js`、`theme.js` 仍为手写源文件，HTML 只引用既有静态 URL。

## 测试地图

- `core`：`jiying_test.go`、`twofa_test.go`、`mcp_test.go`、`account_ai_test.go`、`webhook*_test.go`、任务队列与功能脚本测试，覆盖接入协议、2FA、MCP、AI、队列和安全边界。
- `develop/gin`：`login_twofa_test.go` 等覆盖登录/2FA 会话与 HTTP 行为。
- `develop/a_boltdb`、`develop/users`、`utils`：存储桶、用户与工具函数测试。
- 单域测试：`go test ./core -run '<Pattern>' -count=1`；发布前运行全量 `go test ./... -count=1`、并发改动运行 `go test -race -count=1 ./core`。

## 改动 Cookbook

### 添加 HTTP API

1. 在对应域 `core/*_api.go` 或 `core/jiying_api*.go` 找到路由注册函数。
2. 沿用 `requireLogin`/`requireRole`/`requireConsoleSession` 与现有响应辅助 `jiyingJSON`/`jiyingErr`。
3. 补充对应审计、错误处理和权限测试，优先放在同域 `_test.go`。
4. 运行 `go test ./core -run '<TestName>' -count=1`，再跑全量门禁。

### 添加功能类型

1. 在 `core/feature.go` 检查 `Feature` 模型与存储，按需扩展 `feature_runtime.go` 或 `feature_http.go`。
2. 在功能目录和 `executeFeature` 分派中添加执行路径，保持归属/权限检查。
3. 更新插件/控制台展示字段时同步前端源分片并重建。
4. 在 `core/feature*_test.go` 增加成功、权限和失败路径测试。

### 添加插件能力或脚本能力

1. 插件清单与能力注册看 `core/plugin_manifest.go`、`core/skills.go`、`core/script_capability.go`。
2. 脚本执行与沙箱参数看 `core/feature_scripts.go`、`core/script_lang.go`，不要放宽路径与网络边界。
3. 上传/管理接口在 `develop/gin/plugins_api.go`、`develop/gin/scripts_api.go`。
4. 用现有脚本安全测试扩展回归，运行 `go test ./core ./develop/gin -count=1`。

### 添加控制台视图或侧栏项

1. 在 `frontend/console/js/` 对应分片增加渲染函数与状态处理；交互按钮用 `rlActAttr()/rlCallsAttr()/rlChangeAttr()` 生成 `data-rl-*` 属性，由 `10-navigation.js` 统一委托到 `window.Relay`，不要写内联事件（CSP `script-src 'self'` 会拦截）。
2. 更新导航表、`VIEW_KEY`/渲染分派与权限可见性，保持已有视图文案和顺序。
3. 样式只改 `frontend/console/css/` 对应分片，保留响应式顺序。
4. 运行 `python3 scripts/build_frontend.py`、`--check`、`node --check views2-patch/assets/relay.js`，并用 Chrome 在桌面与移动尺寸验证。

### 修改配置或环境变量

1. 配置解析入口在 `core/config.go`、`utils/env.go` 与各域 `*FromEnv` 函数。
2. 默认值保持兼容，更新 `README.md` 配置表与部署示例。
3. 添加解析/默认值测试，运行 `go test ./core ./utils -count=1`。

### 修改 2FA 或登录流程

1. 记录与 TOTP 在 `core/twofa.go`、`twofa_crypto.go`，挑战与 Cookie 在 `twofa_login.go`，管理 API 在 `twofa_api.go`。
2. 控制台登录页、重置码与同源保护在 `develop/gin/login.go`、`reset_code.go`、`origin_guard.go`。
3. 不改变挑战过期、会话失效与审计语义；补充 `twofa_test.go`、`login_twofa_test.go` 测试。
4. 运行 `go test ./core ./develop/gin -run 'TwoFA|TOTP|Login' -count=1`。

### 修改前端文案或 i18n

1. 在 `frontend/console/js/` 的 i18n 分片修改 `DICT` 或 `EN_TEXT_*`，保持 key/value 与回退一致。
2. 页面文案优先使用 `t()`/`data-i18n`，避免直接散落硬编码。
3. 重新构建并运行 `python3 scripts/build_frontend.py --check`、`node --check`，检查登录页与相关视图。

### 修改部署或反向代理

1. 配置入口在 `deploy/nginx.conf`、`deploy/` 与 `docs/production.md`。
2. 保留 `/assets/relay.js|css`、`/assets/login.js` 等静态 URL，检查根路径缓存与上传大小限制。
3. 同步运维文档，使用占位符域名和路径，不写生产真实地址。
4. 按 `docs/production.md` 的验证步骤检查配置与健康端点。

## 维护规则

Go 文件与测试不超过 800 行；控制台源分片不超过 600 行。生成物只由 `scripts/build_frontend.py` 更新，提交前运行 `scripts/check_hygiene.py`。文档与代码同步：架构、权限、配置或静态 URL 变化时更新本文件与相关入口文档。
