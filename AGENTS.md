# Relay AI 编程代理指南

Relay（即应中间件）是连接即应应用/账号通道的自动化与治理中间件：Go 1.25 + Gin + bbolt 后端，原生 JS/CSS 控制台。目标是用最少上下文找到改动点，并保持权限、审计、队列与静态资源行为稳定。

## 目录速览

- `main.go`：进程入口、参数与环境启动。
- `core/`：业务核心；接入、任务队列、功能、Agent、MCP、控制台 API 与持久化都在此。
- `develop/gin/`：控制台 HTTP 页面、会话/2FA 登录、静态路由与上传接口。
- `develop/users/`：账号用户存储与校验。
- `develop/a_boltdb/`：bbolt 桶封装。
- `utils/`：通用基础函数，不反向依赖业务包。
- `frontend/console/`：控制台 JS/CSS 源分片；`scripts/build_frontend.py` 生成运行资源。
- `views2-patch/assets/`：运行期静态资源；`relay.js`、`relay.css` 是生成物，`login.js`、`theme.js` 是手写源文件。
- `scripts/`：前端构建与仓库体量/卫生门禁脚本。

## 5 分钟阅读顺序

1. 本文 `AGENTS.md`：行为边界与常用命令。
2. `docs/architecture.md`：运行数据流、包职责、域文件地图和改动 Cookbook。
3. `README.md`：快速开始、配置与部署方式。
4. 按任务查 `docs/README.md` 的文档索引。

`docs/jiying-middleware.md` 是逐年追加的历史详细记录，只按主题 grep，不要从头通读；与代码冲突时以代码和测试为准，并顺手修正文档。

## 常用命令

```bash
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
go test -race -count=1 ./core
make frontend
make frontend-check
python3 scripts/build_frontend.py --check
python3 scripts/check_hygiene.py
```

控制台本地运行：先执行 `go build -o dist/jymw .`，按 `README.md` 的配置启动 `dist/jymw`，浏览器访问本机服务端口。生产静态 URL 保持不变，无需 npm。

## 改哪里

| 改动目标 | 首选入口 |
| --- | --- |
| 新增控制台 API、权限与路由 | `core/jiying_api.go`、`core/jiying_console.go`、`develop/gin/init.go`；按域可落到 `*_api.go` |
| 新增功能类型/执行器 | `core/feature.go`、`core/feature_runtime.go`、`core/feature_http.go`、`core/feature_scripts.go` |
| 插件/脚本能力 | `core/feature_scripts.go`、`core/script_lang.go`、`core/script_capability.go`、`develop/gin/scripts_api.go` |
| Agent 配置、历史与工具运行 | `core/agent.go`、`core/agent_history.go`、`core/agent_run.go`、`core/agent_api.go` |
| 定时、Webhook、任务队列 | `core/croncmds*.go`、`core/webhooks.go`、`core/taskq*.go` |
| 2FA 与登录 | `core/twofa*.go`、`develop/gin/login.go`、`develop/gin/reset_code.go`、`develop/gin/origin_guard.go` |
| 控制台页面、文案、样式 | `frontend/console/js/`、`frontend/console/css/`；构建后更新 `views2-patch/assets/relay.{js,css}` |

## 生成物纪律

`views2-patch/assets/relay.js` 与 `relay.css` 由 `frontend/console/build.json` 定义的分片生成，文件头带自动生成标记，禁止直接手改。修改流程：编辑 `frontend/console/js|css` 分片，运行 `python3 scripts/build_frontend.py`，再运行 `--check` 与 `node --check views2-patch/assets/relay.js`。`login.js`、`theme.js` 本轮仍是手写源文件。

控制台响应头带 `Content-Security-Policy: script-src 'self'`：模板里禁止内联 `onclick`/`onchange`/`onerror` 或 `javascript:` 链接（会被浏览器拦截导致按钮失效）。统一用 `rlActAttr(fn, args)`、`rlCallsAttr(calls)`、`rlChangeAttr(fn, args)` 输出 `data-rl-*`，由 `frontend/console/js/10-navigation.js` 的事件委托调用 `window.Relay`；`scripts/check_hygiene.py` 会拦截回归。弹窗 `#modal` 不使用 `.fade`，保证“关闭并立即打开下一个弹窗”的链式操作同步生效；头像加载失败走 `data-avatar-fallback` 捕获监听。

## 体量预算与门禁

- Go 源文件与测试文件均不超过 800 行。
- `frontend/console/**/*.js` 与 `*.css` 源分片不超过 600 行。
- 新增或修改的 Go 源文件在 `package` 声明前写 1~2 行真实职责注释；前端分片顶部写分片职责。
- 提交前运行 `gofmt -l .`、`go build ./...`、`go vet ./...`、`go test ./... -count=1`、`python3 scripts/build_frontend.py --check`、`python3 scripts/check_hygiene.py` 与 `git diff --check`。

## 测试要求

后端行为改动必须补对应 `_test.go`，或说明无需测试的具体原因。前端改动至少运行构建、`node --check` 与 `--check`，并用真实 Chrome 覆盖受影响页面（至少登录页与账号安全/相关视图），在桌面 1440×900 与移动 390×844 下确认无 console/page/http 错误。并发与队列改动额外运行 `go test -race -count=1 ./core`。

## 安全边界摘要

- 单实例写入假设；多实例边界见 `docs/production.md`。
- 出站 HTTP 默认拒绝私网/回环目标，变更网络访问前先检查 `core/netguard.go`。
- 密钥只以密文落盘；日志、审计和错误信息必须脱敏。
- 未经明确需求，不改变权限、CSRF、2FA、审计文案与存储 bucket/key 语义。
- 公开仓库不得写入真实 IP、业务域名、生产路径、账号、口令、Token、Cookie、内部邮箱或个人用户名；示例只用 `example.com`、`jiying.example.com`、`/opt/jiying` 等占位符。

文档是导航，不是事实来源；与代码或测试冲突时，以代码与测试为准并修复文档。
