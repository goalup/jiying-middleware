# Relay · 即应中间件

[![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![CI](https://github.com/goalup/jiying-middleware/actions/workflows/ci.yml/badge.svg?branch=260924-fix-audit-hardening)](https://github.com/goalup/jiying-middleware/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/goalup/jiying-middleware)](https://github.com/goalup/jiying-middleware/releases/latest)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue)](https://www.gnu.org/licenses/agpl-3.0.html)

把即应接进团队的工作流。

Relay 是即应（Jiying）的自动化中间件与控制台。它接住即应的应用通道与账号通道，把聊天、定时任务和 Webhook 归一成一条任务队列，调用内置、HTTP 或脚本功能执行；聊天与定时结果回发原会话，Webhook 执行目标功能并保留审计。

即应负责「沟通与协作」，Relay 负责「接入、执行与治理」：多应用多账号、可靠事件消费、插件生态、AI 工具调用、权限隔离、审计与可观测，都在这里完成。

- 双通道接入，事件按 cursor 去重、确认与重放。
- 聊天、定时、Webhook 统一排队，插件与 Agent 共用一套功能目录。
- 角色、归属、审计与指标内置，适合直接交给团队运维。

![Relay 即应中间件](docs/images/relay-banner.svg)

## 关于即应

[即应](https://jiying.chat/) 是一款开源的团队智能协作应用，由北京长亭科技有限公司开发。它把即时沟通、AI 助理、项目、任务与文档放进同一个工作空间，支持 Web、Windows、macOS、Linux、Android 与 iOS，支持官方服务与团队私有化部署。

即应核心代码以 AGPL-3.0 开源，所有 API 向开发者开放，AI 可以在用户授权范围内调用消息、项目、任务与文档能力，也可以通过 MCP 连接外部工具。官网将它定位为「AI 时代的团队协作入口」与飞书、钉钉、企业微信的开源平替。

| 资源 | 地址 |
| --- | --- |
| 官方网站 | https://jiying.chat/ |
| 在线体验 | https://app.jiying.chat/ |
| 开源仓库 | https://github.com/chaitin/MagicChat |
| 部署文档 | https://jiying.docs.baizhi.cloud/ |
| iOS 客户端 | https://apps.apple.com/cn/app/%E5%8D%B3%E5%BA%94-ai/id6793547066 |

本仓库是构建在即应开放能力之上的独立中间件项目，与即应官方仓库相互独立。

## 为什么需要 Relay

即应已经解决了团队在哪里沟通、AI 如何参与协作。真实团队还会遇到另一类问题：业务系统怎么接进来，定时与 Webhook 怎么统一排队，脚本和插件怎么安全运行，外部 AI 怎么在受控范围内调用能力，出了问题怎么审计和定位。

Relay 补齐这一层执行面：

| 即应负责 | Relay 负责 |
| --- | --- |
| 消息、会话、项目与任务 | 应用与账号双通道接入、事件确认与重放 |
| AI 助理与开放 API | 功能目录、任务队列、插件运行时与 Agent 工具 |
| 成员、权限与协作空间 | API Key 分级、任务归属隔离、审计与指标 |

## 适用场景

- **团队自动化**：把定时提醒、日报汇总、签到、告警和 Webhook 处理统一进任务队列，定时与聊天结果回到原会话，Webhook 执行目标功能并保留审计。
- **业务系统接入**：用 HTTP 功能连接内部系统，不必把每个系统的协议都塞进聊天客户端。
- **插件开发与分发**：用 JavaScript 或 Python 写功能，声明配置 schema 与权限，通过插件市场签名分发。
- **AI 与 Agent 接入**：把已授权功能映射成工具，让模型选功能、填参数，执行仍走可审计的队列。
- **团队运维**：用角色、任务归属、审计、健康检查与 Prometheus 指标管理接入和运行状态。

## 核心能力

### 接入与可靠性

- 应用通道与账号通道双身份接入，事件按 cursor 去重、确认与重放。
- 断线指数退避重连，重连后由服务端补发未确认事件，业务成功后才推进 ack 水位。
- 聊天、定时、Webhook 统一任务队列，支持确认卡片、超时、重试与失败停用。
- 签名入站 Webhook：源配置仅主控控制台维护，`POST /webhook/<source_id>` 校验时间戳、Nonce、HMAC-SHA256、来源 IP 与限流后进入统一队列。
- 连接池支持多应用、多账号与默认出口，旧单连接配置自动迁移。

### 扩展与自动化

- 内置 / HTTP / 脚本三类功能，插件支持 `[config: ...]` 配置 schema。
- 插件市场使用 Ed25519 发布者签名，安装前校验签名与内容摘要，禁止静默降级。
- Python 脚本在独立工作目录执行，只读插件副本配合 mount namespace 隐藏平台数据/资源目录，并带环境变量白名单、CPU/内存/输出限制；`[network: false]` 额外使用无网络命名空间。脚本不再注入控制台账号凭据，改用一次性 `JIYING_SCRIPT_TOKEN` 调用仅回环可访问的发送端点。
- Agent 把功能目录映射为工具，模型只负责选功能与填参数，执行仍走可审计的任务队列。
- MCP Server 通过 `POST /mcp` 暴露已授权功能目录（Streamable HTTP JSON 响应模式），外部 AI 可列工具并调用，执行继续走统一队列与审计。
- MCP Client 由主控控制台配置外部 MCP Server，主控 Agent 动态发现并调用外部工具；密钥以 `enc:v1:` 密文落盘，出站请求全程经过 SSRF 防护。
- Agent 可配置轮次、工具调用次数与上下文预算，超预算时裁剪历史并停止下发工具定义。

### 治理与可观测

- API Key 分 readonly / ops / master 三档，公开 AI 文档按 scope 裁剪。
- 任务与定时按归属隔离：主控可见全部，其他身份只能查看和操作自己创建的任务；Webhook 管理仅接受主控浏览器会话。
- 危险操作写审计，审计 URL 会剥离 userinfo 与查询参数中的凭据；审计支持 CSV/JSON 导出（仅主控浏览器会话），结果脱敏并防 CSV 公式注入。
- 控制台覆盖会话、消息发送、媒体上传、功能、插件、技能、定时、Webhook、执行记录、审计与运行日志。
- AI 编程代理从 `AGENTS.md` 开始；架构与改动地图见 `docs/architecture.md`，文档索引见 `docs/README.md`。
- `/healthz` 匿名输出存活；`/readyz`、`/metrics` 输出就绪与任务排队等待、执行耗时、终态计数，默认需要 `JIYING_METRICS_TOKEN`。

## 界面

登录入口。应用通道与账号通道未就绪时，控制台会直接给出修复项。

![登录控制台](docs/images/login.png)

深色模式：

<table>
  <tr>
    <td width="50%"><img src="docs/images/console-overview.png" alt="工作台"></td>
    <td width="50%"><img src="docs/images/plugins.png" alt="插件管理"></td>
  </tr>
  <tr>
    <td><img src="docs/images/ai-access.png" alt="AI 接入"></td>
    <td><img src="docs/images/features.png" alt="功能管理"></td>
  </tr>
</table>

白天模式：

<table>
  <tr>
    <td width="50%"><img src="docs/images/console-overview-light.png" alt="工作台白天模式"></td>
    <td width="50%"><img src="docs/images/plugins-light.png" alt="插件管理白天模式"></td>
  </tr>
  <tr>
    <td><img src="docs/images/features-light.png" alt="功能管理白天模式"></td>
    <td><img src="docs/images/ai-access-light.png" alt="AI 接入白天模式"></td>
  </tr>
</table>

## 运行架构

即应的事件进入接入层，归一后写入统一任务队列，由执行器调用内置、HTTP 或脚本功能；聊天结果回发会话，聊天、定时与 Webhook 都写入执行账本。控制台覆盖连接、插件、定时、Webhook、AI Key、审计与运行观测。

![Relay 运行架构](docs/images/architecture.svg)

```text
即应应用 / 账号
      │  WebSocket / HTTP
      ▼
  接入与归一  ──  cursor 去重、确认、重放
      │
      ▼
   任务队列  ──  聊天 / 定时 / Webhook / 确认卡片 / 超时重试
      │
      ├── 内置功能
      ├── HTTP 功能
      └── 脚本与插件  ──  JS / Python / 沙箱
      │
      ▼
  聊天结果回发 + 执行账本 + 审计 + 指标
```

控制面与数据面分离：控制台只负责配置、授权与排障，真正的消息处理和任务执行始终走同一条队列，避免出现「页面点了但任务没跑」的状态分裂。

Webhook 的源配置保存在 bbolt，secret 以 `enc:v1:` 密文落盘且列表不回显，只在创建响应中明文返回一次。入口按 `timestamp + "." + nonce + "." + rawBody` 计算十六进制 HMAC-SHA256，允许时间偏差 ±300 秒、同源 Nonce 十分钟内不可重放；IP 白名单按直连对端校验。校验通过后以 `source=webhook:<id>` 入队执行目标功能，原始正文同时作为参数传入，并可通过 JavaScript 全局 `webhookBody` 或 Python 环境变量 `JIYING_WEBHOOK_BODY` 读取；审计动作名为 `webhook.trigger`，不记录正文与 secret。

## 快速开始

### 1. 环境要求

- Linux amd64（发布包）或 Go 1.25 或更新版本（源码编译）
- 可访问的即应服务（应用身份或账号身份）
- 生产环境建议准备反向代理与 HTTPS 证书

如果还没有即应服务，可以参考[即应部署文档](https://jiying.docs.baizhi.cloud/)启动一套，或先在[在线体验](https://app.jiying.chat/)了解产品形态。

### 2. 使用发布包

前往 [Releases](https://github.com/goalup/jiying-middleware/releases/latest) 下载最新的 `jiying-middleware-*-linux-amd64.tar.gz`：

```bash
mkdir relay
tar -xzf jiying-middleware-*-linux-amd64.tar.gz -C relay
cd relay
JIYING_DATA=./data ./jymw
```

发布包已包含 `views2/assets`，解压即可运行，默认监听 `127.0.0.1:8080`。

### 3. 从源码编译

```bash
# 编译
go build -o dist/jymw .

# 控制台静态资源需要与可执行文件放在同一资源目录
mkdir -p dist/views2
cp -R views2-patch/assets dist/views2/

# 启动，默认监听 127.0.0.1:8080
./dist/jymw
```

自定义资源目录与数据目录：

```bash
JIYING_RES=/opt/jiying JIYING_DATA=/var/lib/jiying JIYING_PORT=8080 ./jymw
```

`JIYING_RES` 默认是可执行文件所在目录，`JIYING_DATA` 默认与资源目录相同。日志位于 `<数据目录>/logs/YYYYMMDD.log`，脚本、插件、存储桶也落在数据目录下。

端口优先级为环境变量 `JIYING_PORT` > 配置文件 `http.port` > 默认 `8080`，监听地址优先级为 `JIYING_BIND` > `http.bind` > 默认 `127.0.0.1`；首次启动会在数据目录生成 `config.yaml` 并同步到配置桶，修改后重启生效。Docker 镜像已设置 `JIYING_BIND=0.0.0.0`。监听 `443` 时启用 TLS，需要在 `config.yaml` 或控制台配置 `certFile` 与 `keyFile`。其余端口按 HTTP 启动，生产环境建议由反向代理终止 TLS。

### 4. 接入即应

在即应管理端创建应用，取得应用 ID 与连接密钥，然后启动 Relay：

```bash
export JIYING_WS_URL='wss://<host>/api/app/ws'
export JIYING_APP_ID='<应用 ID>'
export JIYING_APP_SECRET='<应用连接密钥>'
./jymw
```

源码构建时将 `./jymw` 换成 `./dist/jymw`。也可以启动后登录控制台，在「接入系统」或「连接池」中填写应用地址、应用 ID 与密钥。账号通道使用邮箱密码或验证码登录，两者可以同时接入；账号配置以控制台账号池为唯一运行时来源。

无控制台场景可用 `JIYING_HTTP_URL`、`JIYING_USER_EMAIL`、`JIYING_USER_PASSWORD` 显式提供初始账号；这些变量只在账号池没有可用配置时作为回退，详见 `docs/production.md`。旧版 `relay_conn.account` 只在账号池为空时读取迁移。

首次启动会生成管理员引导口令，写入 `<数据目录>/admin-initial-password.txt`；首次登录成功后该文件自动删除。需要固定口令时设置 `JIYING_ADMIN_PASSWORD`。

### 5. Docker

```bash
# 构建镜像
docker build -t jiying/jymw:latest .

# 启动，数据目录必须持久化
docker run -d --name jymw --restart unless-stopped \
  -p 127.0.0.1:8080:8080 \
  -v /srv/jiying:/data \
  --env-file /etc/jiying/jiying.env \
  jiying/jymw:latest
```

镜像内已安装 Python、`prlimit`、`unshare` 与 CA 证书。Python 脚本依赖 mount namespace 隐藏平台数据目录，`[network: false]` 还需要 network namespace；非 root 部署需要内核允许非特权用户命名空间，缺少 `prlimit`、`unshare` 或受限内核上会直接失败关闭。

### 6. 可选：钉钉连接器

Relay 可以把钉钉私聊、@我 与 @所有人 提醒接入面板，并让 Agent 通过本机 `dws` 查询、搜索、发送和引用回复钉钉消息。认证始终由 `dws` 持有，面板不保存钉钉密钥。

```bash
# 安装并登录钉钉工作区 CLI（官方仓库 DingTalk-Real-AI/dingtalk-workspace-cli）
npm install -g dingtalk-workspace-cli --registry=https://registry.npmmirror.com
dws --version
dws auth login

# 启动 Relay 后在控制台「钉钉连接器」页填写 dws 路径并启动
```

无图形界面时使用 `dws auth login --device`。组织未开启 CLI 权限时，需要管理员在钉钉开发者平台授权同名账号。

连接器默认执行 `dws event consume user_im_message_receive_o2o_all user_im_message_receive_at user_im_message_receive_group_all --flatten -f ndjson -y`，事件只保留摘要，默认仅展示在面板。开启自动推送后，事件可以全部发到指定即应会话，也可以开启「按钉钉会话分话题」（新部署默认开启）：每个钉钉群或私聊复用一个即应话题，群消息带发送人，图片会下载后作为即应图片消息发入话题，群聊与单聊中免打扰的会话都不推送。在该话题里回复文字会直接转发回对应钉钉会话，不经过 Agent；该操作同样要求应用内 ops 及以上角色。应用与 Agent 在话题里的回复默认不自动回传钉钉，避免机器人与 Agent 互相触发形成循环；需要对外通报时由 Agent 显式调用钉钉发送工具。Agent 的钉钉工具绑定单一应用：优先使用推送应用 `push_app_id`，未设置时绑定默认应用，只对该应用内 ops 及以上角色开放。连接器共用宿主机钉钉登录，多个应用不会共享工具权限。

官方 `dws` 二进制依赖 glibc。当前 Alpine 运行镜像内不能直接运行官方二进制，生产环境可选两种部署形态：Relay 直接运行在宿主机并安装 `dws`；或改用 Debian slim 运行镜像并在镜像内安装 `dws`。只把 `dws` 挂载进 Alpine 容器无法解决动态链接库缺失。容器部署时还需要持久化 `dws` 的登录态目录，否则重建容器后要重新授权。

### 7. 生产部署

单实例部署、反向代理、备份恢复、告警与多实例边界见 `docs/production.md`。

反向代理静态资源缓存：浏览器实际访问的根路径 `/`、`/login.html`、`/relay.js`、`/relay.css`、`/login.js`、`/theme.js` 使用 `Cache-Control: no-cache`，兼容入口 `/assets/...` 同样保持 `no-cache`；`/vendor/`、`/assets/vendor/` 与图片、字体资源使用 `public, max-age=86400`。

## 配置

连接参数通过环境变量或控制台提供，不写入仓库：

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `JIYING_WS_URL` | 无 | 即应应用通道地址，如 `wss://host/api/app/ws` |
| `JIYING_APP_ID` | 无 | 即应应用 ID |
| `JIYING_APP_SECRET` | 无 | 即应应用连接密钥 |
| `JIYING_RES` | 可执行文件目录 | 静态资源目录，必须包含 `views2/` |
| `JIYING_DATA` | 同 `JIYING_RES` | 数据、日志、脚本、插件与存储桶 |
| `JIYING_PORT` | `8080` | HTTP 监听端口 |
| `JIYING_BIND` | `127.0.0.1` | HTTP 监听地址；容器镜像设为 `0.0.0.0` |
| `JIYING_TRUSTED_PROXIES` | `127.0.0.1,::1` | 可信反向代理 IP/CIDR，逗号分隔 |
| `JIYING_METRICS_TOKEN` | 无 | `/readyz` 与 `/metrics` 的 Bearer 令牌；未配置时默认拒绝 |
| `JIYING_METRICS_ALLOW_ANONYMOUS` | `0` | 设为 `1` 允许匿名访问 `/readyz` 与 `/metrics` |
| `JIYING_POLL_INTERVAL_SECONDS` | `12` | 应用间 @ 消息兜底轮询间隔，范围 5~120 秒 |
| `JIYING_SECRET_KEY` | 自动生成 | 连接密钥加密密钥，32 字节 hex 或 base64 |
| `JIYING_ADMIN_PASSWORD` | 自动生成 | 固定管理员口令；不设置则写入一次性引导文件 |
| `JIYING_ALLOW_PRIVATE_HOSTS` | `0` | 允许出站访问回环、私网与云元数据地址 |
| `JIYING_PPROF` | `0` | 开启 pprof 调试端点，仅限受信任环境 |
| `JIYING_DEBUG` | `0` | 开启 Gin 调试日志 |
| `JIYING_RANK3_KEY` / `JIYING_RANK4_KEY` | 无 | rank 编码密钥，未配置时相关编码失败关闭 |
| `JIYING_INSTANCE_ID` | 主机名 | 实例标识，用于日志、状态接口与指标区分副本 |
| `JIYING_APP_IDS` | 全部应用 | 本实例负责的应用 ID，逗号或空格分隔；多实例部署时按应用分片 |
| `JIYING_ACCOUNT_ENABLED` | `1` | 是否运行个人账号通道；`0` 时仍可查看登录态与授权 |
| `JIYING_CRON_ENABLED` | `1` | 是否运行定时调度；`0` 时仍可查看与手动执行定时任务 |
| `JIYING_DINGTALK_ENABLED` | `1` | 是否运行钉钉连接器；`0` 时对 Agent 隐藏钉钉工具 |

连接密钥在 bbolt 中以 `enc:v1:` 前缀密文存储。本地加密密钥优先读取 `JIYING_SECRET_KEY`，否则使用 `<数据目录>/.relay_secret_key`（0600，首次自动生成）。丢失该密钥会导致已存连接密钥无法解密，需要重新配置。

调试端点默认关闭；只在受信任的本机环境临时开启：

```bash
JIYING_PPROF=1 ./jymw
```

Gin 默认以发布模式运行，排障时再显式打开调试日志：

```bash
JIYING_DEBUG=1 ./jymw
```

出站连接默认拒绝回环、私网与云元数据地址；确认部署在内网且需要访问内网服务时：

```bash
JIYING_ALLOW_PRIVATE_HOSTS=1 ./jymw
```

rank 编码使用部署侧密钥：

```bash
export JIYING_RANK3_KEY='<32 字节以上随机串>'
export JIYING_RANK4_KEY='<32 字节以上随机串>'
```

## 项目结构

| 路径 | 说明 |
| --- | --- |
| `core/` | 事件接入、任务队列、功能与插件运行时、Agent、审计、指标 |
| `develop/` | HTTP 路由、登录、用户与 bbolt 兼容层 |
| `views2-patch/assets/` | 控制台前端资源（原生 JavaScript / CSS） |
| `deploy/` | systemd 单元与部署辅助文件 |
| `docs/` | 开发方案、生产部署与调研文档 |
| `Dockerfile` | 多阶段构建，运行镜像内置 Python 与沙箱工具 |
| `main.go` | 程序入口 |

## 媒体上传

`POST /jiying/api/upload`（运营及以上）支持 multipart 字段 `file`，或表单字段 `name`、`content_type`、`data_base64`，单文件最大 20 MB。返回的 `file_id` 可直接用于 `/jiying/api/send/file`。

## 文档与接口

- 开发方案与实现记录：`docs/jiying-middleware.md`
- 生产部署、Docker、反向代理、备份恢复、告警与多实例边界：`docs/production.md`
- 账号通道与应用隔离说明：`docs/account-isolation-2026-12.md`
- AI 接入说明：`GET /jiying/ai.txt`（无需登录）
- OpenAPI：`GET /jiying/openapi.json`（无需登录）
- 能力清单：`GET /jiying/api/ai/manifest`（需登录或 API Key）
- MCP 接入：`POST /mcp`（需 API Key 或登录 Cookie；readonly 可列工具，ops/master 可调用）
- 健康检查：`GET /healthz`（匿名）、`GET /readyz`、`GET /metrics`（默认 Bearer 令牌）

API Key 在控制台「AI 接入」页创建，明文只显示一次。权限从低到高为只读、运营、主人；密钥管理只接受主人账号的浏览器会话。

## MCP 接入

MCP 端点位于 `POST /mcp`，使用 Streamable HTTP 的 JSON 响应模式。请求头使用 `Authorization: Bearer <API Key>`，也支持浏览器登录 Cookie；`Content-Type` 必须是 `application/json`，请求体上限为 1 MiB。GET/DELETE 返回 `405` 与 `Allow: POST`。

只读密钥可以执行 `initialize` 与 `tools/list`；`tools/call` 需要 `ops` 或 `master`。工具清单只包含当前应用已启用且调用方有权限的功能，执行仍走 Relay 任务队列、权限校验与审计（动作 `mcp.tool`），调用产生的静默任务可在 `GET /jiying/api/tasks?silent=1` 查询。

```bash
# 初始化 MCP 会话
curl -sS https://relay.example.com/mcp \
  -H 'Authorization: Bearer jy_xxx' \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}'

# 列出当前可用工具
curl -sS https://relay.example.com/mcp \
  -H 'Authorization: Bearer jy_xxx' \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
```

Claude Desktop / Cursor 等支持 MCP 的客户端可配置：

```json
{
  "mcpServers": {
    "relay": {
      "url": "https://relay.example.com/mcp",
      "headers": {"Authorization": "Bearer jy_xxx"}
    }
  }
}
```

### 外部 MCP Client

主控可在控制台「AI 接入 → 外部 MCP 服务」中添加外部 MCP Server，或通过以下接口管理。全部接口要求登录后的主控浏览器会话：

- `GET /jiying/api/mcp/servers`：列出服务配置（只返回 `has_secret`，不回显鉴权密钥）。
- `POST /jiying/api/mcp/servers`：创建或更新服务；`id` 留空为创建，带 `id` 为更新；`auth_type` 支持 `none`、`bearer`、`header`，`timeout_seconds` 取值 1-60，默认 15。
- `POST /jiying/api/mcp/servers/delete`：删除服务。
- `POST /jiying/api/mcp/servers/test`：执行 `initialize` 与 `tools/list` 握手并返回协议版本、服务信息、工具数量及前 20 个工具摘要。

外部 MCP 工具只对主控 Agent 动态暴露，普通用户不可见。工具名稳定映射为 `mcp_<服务ID前段>_<远端工具名哈希>`，参数 schema 直接采用远端 `inputSchema`；调用失败返回 `FAILED:`，成功结果经过脱敏与 12 KiB 截断，并写 `mcp.client.call` 审计。外部工具不会暴露到 Relay 自身的 `/mcp` Server。

服务地址保存前与每次出站连接都会校验，默认拒绝回环、私网与云元数据地址，`JIYING_ALLOW_PRIVATE_HOSTS=1` 沿用既有私网例外。鉴权密钥以 `enc:v1:` 密文落盘且不回显；创建或更新拒绝调用方传入 `enc:v1:` 开头的伪密文，历史密文仍可读取；更新时留空保持原密钥，传 `-` 或 `clear_secret=true` 清除。密文解密失败时调用会失败关闭，不降级为匿名请求。

### 账号两步验证（2FA）

控制台「账号安全」面板支持为当前账号启用 TOTP 两步验证。启用后，密码登录成功会先返回 `two_factor_required`，需再提交 6 位动态码或一次性恢复码才能建立会话。管理接口仅接受当前登录浏览器会话，API Key 无法读取或修改 2FA 状态：

- `GET /jiying/api/security/2fa`：读取启用状态、待确认状态与剩余恢复码数量，不返回密钥或恢复码哈希。
- `POST /jiying/api/security/2fa/setup`：校验当前密码后生成绑定密钥，待确认有效期 15 分钟。
- `POST /jiying/api/security/2fa/enable`：提交动态码启用，成功响应一次性返回 10 个恢复码。
- `POST /jiying/api/security/2fa/disable`：校验当前密码与动态码或恢复码后停用并清空记录。
- `POST /jiying/api/security/2fa/recovery-codes`：校验当前密码与动态码或恢复码后重新生成全部恢复码，旧恢复码立即失效。
- `POST /jiying/api/security/2fa/reset`：主控浏览器会话重置其他账号的 2FA；需提交 `username`、当前管理员 `password` 与等于目标用户名的 `confirm`，不能重置当前登录账号，成功后清除目标已启用或待确认记录并使其全部会话失效（API Key 返回 403）。

动态码采用标准 TOTP（SHA1、6 位、30 秒），同一时间步不可重放；启用确认不消耗当前时间步。密钥与待确认密钥以 `enc:v1:` 密文落盘，恢复码只保存加盐哈希。登录挑战 Cookie 短时有效且绑定账号会话代次，取消或完成验证都会消费服务端挑战。管理员在 `/users/save` 设置非空新密码或删除用户时会自动清除目标 2FA，邮箱验证码自助找回密码不会解除 2FA；主控也可在账号安全面板重置其他账号。主控自身或全部恢复方式丢失时，需停服后在与服务相同的 `-c` / `JIYING_DATA` 数据目录执行 `./jymw -reset-2fa <username>`，重启后用原密码登录重新绑定；服务运行时不得执行该离线命令。

## 安全设计

- 连接密钥以 `enc:v1:` 密文落盘，API Key 只保存哈希，页面不回显已存密钥。
- Webhook secret 同样以 `enc:v1:` 密文落盘，创建后不再回显；签名时间戳、Nonce、来源 IP 与限流在入队前校验，失败请求不执行目标功能。
- 外部 MCP 服务鉴权密钥同样以 `enc:v1:` 密文落盘且不回显；管理接口仅接受主控浏览器会话，出站请求复用 SSRF 防护客户端，密文解密失败时调用失败关闭。
- 出站请求默认拒绝回环、私网与云元数据地址，脚本可关闭网络命名空间。
- 插件安装校验 Ed25519 签名与内容摘要，插件配置中的 `secret` 字段以 `enc:v1:` 密文落盘，接口只返回是否已设置。
- 公开 AI 文档按 API Key 角色裁剪；任务与定时按归属隔离，危险操作写审计。
- 审计记录会剥离 URL 中的 userinfo 与敏感查询参数。
- 默认只监听回环地址并只信任本机代理的转发头；写操作校验同源与 CSRF，发送接口要求运营及以上角色，密码强制强度校验。
- 个人账号配置由账号池统一保存，会话请求使用一次性快照；发送身份 `auto` 只在应用身份可用时生效，需账号身份要显式指定 `identity=user`。
- `identity=user` 功能需同时通过插件可见范围与 `user_apps` 账号授权范围校验；未配置 `user_apps` 时仅默认应用可用。
- 应用与账号的临时文件读取按会话归属隔离，未知归属失败关闭，不再跨身份回退。
- 两步验证密钥与待确认密钥以 `enc:v1:` 密文落盘，恢复码只保存加盐哈希；登录响应、管理接口、日志与审计均不输出密钥或恢复码明文，存储或解密异常时登录失败关闭。

## 常见问题

**Relay 是即应官方项目吗？**

Relay 是独立项目，通过即应开放的应用通道、账号通道与 API 接入，不修改即应本体。

**需要改即应服务端吗？**

不需要。在即应管理端创建应用，或使用账号登录即可；两者可以同时接入。

**支持多实例吗？**

同一 `appID` 应只运行一个写入实例。多实例的共享存储与去重边界见 `docs/production.md`。

**支持哪些脚本？**

JavaScript 在 goja 运行时执行，Python 以独立进程执行；两者都支持插件配置 schema 与沙箱限制。

**数据存在哪里？**

默认落在 `JIYING_DATA`，包括 bbolt 存储桶、脚本、插件、日志与加密密钥文件。

## 测试

```bash
gofmt -l .
go build ./...
go vet ./...
go test ./...
```

需要并发相关回归时：

```bash
go test -race -count=1 ./core
```

## 参与贡献

开发环境、测试命令与提交约定见 `CONTRIBUTING.md`。安全问题请不要公开提交 issue，按 `SECURITY.md` 私下报告。

## 许可证

本项目以 [AGPL-3.0](https://www.gnu.org/licenses/agpl-3.0.html) 许可证开源，完整文本见 `LICENSE`。
