# 即应中间件开发方案

> 阅读提示：本文是历史实现记录，新人/AI 请先读 `AGENTS.md`、`docs/architecture.md`、`docs/README.md`，再按关键词检索本文；不要从头通读。

本文面向开发者与维护者，记录 Relay 的实现约定、协议细节与迭代记录。产品介绍、截图与快速开始见仓库根目录的 `README.md`。

## 相关资源

即应是一款开源的团队智能协作应用，由北京长亭科技有限公司开发，把即时沟通、AI 助理、项目、任务与文档放在同一个工作空间。Relay 通过它的应用通道、账号通道与开放 API 接入，不修改即应本体。

| 资源 | 地址 |
| --- | --- |
| 官方网站 | https://jiying.chat/ |
| 在线体验 | https://app.jiying.chat/ |
| 开源仓库 | https://github.com/chaitin/MagicChat |
| 部署文档 | https://jiying.docs.baizhi.cloud/ |

## 阅读顺序

1. 「目标」「两个身份」「消息怎么走」说明 Relay 在即应中的位置与事件链路。
2. 「任务」「功能目录」「脚本和 skill」「聊天命令」说明执行面与扩展方式。
3. 「当前实现补充」按日期记录已落地的接口、权限与加固细节，排查回归时优先查最新日期。

## 目标

即应中间件作为即应应用的中间件运行。即应只做操作面：收消息、回消息、发选择卡片。中间件负责认人、排队、执行、把结果发回原来的会话。

接上即应应用，或再接一个普通账号之后，主控可以在聊天里管理中间件自己：看状态、改定时、安装功能、写脚本并测试。普通用户只能触发已经授权的功能。

不接 QQ、微信、京东、售卡。不把即应自带的 assistant 进程嵌进来。

## 两个身份

应用身份走 `wss://<host>/api/app/ws`，请求头带 `X-MagicChat-App-ID` 和 `Authorization: Bearer <连接密钥>`。它能做第三方文档里的应用 RPC：发消息、列会话、读历史、话题、群管理、文件签名 URL、确认事件。

账号身份用邮箱密码登录，拿会话后再走用户通道。联系人、项目、任务、未点名的群消息，只在功能声明需要这个身份时使用。

改插件、改定时、看日志、写脚本，不看即应权限，只认中间件里保存的主控用户 ID。

密钥放环境变量：`JIYING_WS_URL`、`JIYING_APP_ID`、`JIYING_APP_SECRET`。主控 ID 存配置，逗号分隔。密码和连接密钥不进仓库，不回显到页面。

## 消息怎么走

```
即应事件
  → 应用通道
  → 现有消息入口
  → 关键词回复 / 系统命令 / 功能
  → 任务队列
  → 结果发回该会话
```

`message.created` 变成一条内部消息。用户 ID、会话 ID、消息 ID 保留，回复时带上原消息 ID。群里的普通消息由即应决定是否推送，中间件不再滤一遍。

`choice.response_created` 用来放行挂起的任务。`topic.closed` 之后不再往该话题发消息。`conversation.status` 是瞬时状态，不确认、不补发。

可靠事件按 cursor 串行处理。业务和后续调用都成功后才 `events.ack`。失败不确认，重连后由服务端重放。同一应用可能多连接收到同一事件，用应用 ID 加 cursor 去重，结果落到本地存储。断线后指数退避重连，并在退避窗口内加入抖动，避免多实例同时重连形成尖峰。

多实例边界：去重状态由 `ackWatermark`、已确认集合与最近 512 条 cursor 台账组成，落在本地 `BucketApp`（键 `jiying_ack_<appID>` 与 `jiying_evt_<appID>`）。`events.ack` 单调推进水位，确认失败但业务已成功时也会先记台账，重放时只确认不重复执行。因此同一 `appID` 应只运行一个写入实例；多个进程若各自使用独立存储，无法共享水位与台账，会让同一条事件在每个实例各执行一次。

横向扩容采用静态职责划分：用 `JIYING_APP_IDS` 按应用分片，让每个 `appID` 只落在一个实例；用 `JIYING_ACCOUNT_ENABLED`、`JIYING_CRON_ENABLED`、`JIYING_DINGTALK_ENABLED` 把账号通道、定时调度与钉钉连接器收敛到指定副本。当前实例承担的职责可通过 `/jiying/api/connect/status` 的 `runtime.instance`、`/jiying/api/ai/manifest` 的 `runtime.instance` 与 `/metrics` 的 `jiying_instance_info` 查看；控制台连接页也会展示实例 ID 与职责。分片外应用不建立连接，但仍保留配置，调整分片后重启即可接管。

停用职责的实例保留只读与手动能力：账号通道停用后不再自动登录、不做健康检查、不发起账号侧 HTTP 调用，但控制台仍能展示已保存的账号与登录态；定时调度停用后仍可查看和手动执行定时任务；钉钉连接器停用后对 Agent 隐藏全部钉钉工具，配置与启停接口返回“已在本实例停用”。就绪检查会区分“应用未分配给本实例”和“应用未配置”，避免分片副本被误判为故障。

## 任务

聊天、定时、Webhook 进同一个队列。一条任务记录功能名、参数、会话、发起人、状态和结果。状态为 `queued`、`waiting_confirmation`、`running`、`succeeded`、`failed`、`retrying`、`dead_letter`、`canceled`，兼容旧记录中的 `pending`、`done`、`timeout` 并归一化；单任务执行超时默认 2 分钟，记录耗时、尝试次数、最大重试次数与错误码。重启时，`running` 任务会记录 `PROCESS_RESTARTED`，仍有重试额度则进入 `retrying`，额度用尽进入 `dead_letter`，关闭重试则落 `failed`。

定时沿用现有 cron 调度器。到点由调度器创建 `source=cron:<id>` 的统一队列任务，队列负责超时、取消与自动重试；手动 `/cron/run` 同样落入任务记录，纯文本命令仍可派发回绑定的会话。

Webhook 由主控控制台维护源配置，入站请求校验通过后创建 `source=webhook:<id>` 的队列任务并执行目标功能。原始正文同时作为任务 `args` 传递；JavaScript 通过全局 `webhookBody` 读取，Python 通过环境变量 `JIYING_WEBHOOK_BODY` 读取。Webhook 配置与密钥加密落盘规则见下节。

需要确认的功能先发选择卡片，用户点确认才入队执行。取消则标记失败，不调用外部服务。

## 签名入站 Webhook

- 源配置：`id`、`name`、`enabled`、`secret`、`target_feature_id`（必须指向已存在功能）、`max_body_bytes`（默认 65536，范围 1-1 MiB）、`rate_limit_per_min`（默认 60，范围 1-100000）、`ip_allowlist`（IP/CIDR 列表）以及创建/更新时间。配置持久化到 bbolt 桶键 `jiying_webhooks`；secret 复用 `enc:v1:` 加密存储，管理列表、更新响应和审计均不回显，只有创建响应返回一次明文 secret。
- 管理接口：`GET /jiying/api/webhooks`、`POST /jiying/api/webhooks`、`POST /jiying/api/webhooks/update`、`POST /jiying/api/webhooks/delete`、`POST /jiying/api/webhooks/toggle`。全部要求登录后的主控浏览器会话；API Key 即使具备 master scope 也被拒绝。
- 入站入口：`POST /webhook/<source_id>`，不挂控制台登录组，不要求 Cookie 或 API Key；非 POST 统一返回 405。校验顺序为源存在且启用、来源 IP 白名单、请求体大小、三个签名头齐全、时间戳在 ±300 秒、Nonce 为 8-128 个安全字符且同源 10 分钟内不可重复、HMAC-SHA256 常量时间比较、固定一分钟限流与 Nonce 记录。
- 签名格式：`hex(HMAC-SHA256(secret, timestamp + "." + nonce + "." + rawBody))`，请求头为 `X-Relay-Timestamp`、`X-Relay-Nonce`、`X-Relay-Signature`。缺头或错签返回 401，过期返回 401，重放 Nonce 返回 409，IP 拒绝返回 403，正文超限返回 413，限流返回 429 并带 `Retry-After`，源不存在或未启用返回 404。
- 入队执行：校验通过后以 `Silent=true` 创建统一队列任务，`source` 为 `webhook:<id>`，默认执行超时为 120 秒；成功返回 202 `{task_id, status:"queued"}`。审计记录 `webhook.trigger`，只包含 `source_id`、任务 ID、状态码和正文大小，不记录 secret 或正文。原始正文传给功能时保留在任务上下文中，同时按 16 KiB 上限截断后作为 `args` 与脚本上下文传递。
- 控制台：提供 Webhook 列表、新建、编辑、启停、删除与签名示例；配置弹窗可选择已启用功能，示例弹窗用浏览器 WebCrypto 在本地按相同规则生成签名与 curl 命令，secret 不提交到服务端。

## 功能目录

功能是登记项，不是写死的分支。字段：名字、类型、目标、范围、是否确认、使用哪个身份、是否启用。

类型三种：

- 内置：状态、日志、帮助、插件列表、定时列表、任务列表。
- HTTP：主控登记一个地址。调用时 POST JSON，带功能名、参数和用户 ID。可选鉴权支持 `none`、`bearer`、自定义请求头 `header` 与 `hmac_sha256`；`auth_secret` 使用本地静态密钥加密保存，列表只返回 `auth_secret_set`，编辑留空保持原值。`timeout_seconds` 取值 5-120，默认 60；`max_retries` 取值 0-3，默认 0，仅对网络错误及 `408/429/502/503/504` 重试，退避带抖动并服从请求取消。HMAC 发送 `X-Relay-Timestamp` 与 `X-Relay-Signature`，签名为 `hex(HMAC-SHA256(secret, timestamp + "." + rawBody))`。出站请求按协议、主机与路径进程内熔断，默认连续失败 5 次后打开 30 秒，可用 `JIYING_HTTP_BREAKER_THRESHOLD` 与 `JIYING_HTTP_BREAKER_OPEN_SEC` 调整，冷却后允许一次半开探测，成功即恢复。
- 脚本：指向 `scripts/` 下的文件。

范围是 `public` 或 `master`。停用后命令和后续 Agent 都看不到它。

没有模型时，`跑 <功能名> <参数>` 直接入队。有模型以后，模型只负责选择已启用的功能，不能自己拿密钥，也不能调用未登记的地址。

## 脚本和 skill

脚本写入 `scripts/`，skill 写入 `skills/`。路径只允许这两个目录下的文件名，拒绝 `..`。

安装顺序：写入临时内容，在独立运行时里跑一遍，通过后再热加载并启用。失败则删除，不留在线上。只有主控能写、能装、能停用。

脚本与技能按 CommonJS 语义执行，运行时提供 `module` / `exports` / `require`：安装时先在沙箱试跑，热加载到线上引擎时同样具备这些全局，避免「试跑通过、上线报 `module is not defined`」。技能若以 `module.exports` 导出函数，控制台运行与插件 `require('xxx.js')` 都会以参数调用该函数；未导出函数时回退读取脚本的 `result`，空值统一为 `ok`。

插件可在头部用 `[config: key:type:default:desc]` 声明配置项，类型为 `string` / `number` / `bool` / `select` / `text` / `secret`（`select` 用 `a|b|c`，首项默认）。简写 `[config: key:说明]` 等价于 string。控制台按 schema 动态生成表单，`secret` 不回显（界面标注「已设置，留空则不修改」），保存时留空保持旧值。运行时把配置注入脚本：JS 通过全局 `config` 对象读取（number/bool 已类型化），Python 通过 `JIYING_CONFIG`（JSON）与逐项 `JIYING_CFG_<KEY>` 读取。配置按插件文件名存于桶 `plugincfg:<basename>`，删除插件时一并清理；`secret` 字段以 `enc:v1:` 密文落盘，审计只记录变更的配置键名，不记值。

插件还可用 `[class: 分类名]` 归档，用 `[service: 服务名]` 把同一业务/项目的多个插件收进同一文件夹，用 `[apps: app-a, app-b]` 声明可服务的应用白名单（`*` 或省略表示全部应用）。`/jiying/api/scripts` 会返回 `class` / `service` / `apps`，功能记录同步保存；执行功能与 Agent 工具裁剪都会校验当前应用是否命中白名单，未授权返回「该插件未授权当前应用」。控制台按「分类 → 服务 → 插件」三层展示：分类是顶层文件夹，服务是分类内的子文件夹，未声明服务的插件直接挂在分类下；搜索同时匹配分类、服务、应用与插件说明。

脚本运行时按最小权限执行：每次运行创建独立工作目录并替换 `HOME` / `TMPDIR`，环境变量只放行 `PATH`、语言与 `JIYING_*` 白名单，插件目录通过 `JIYING_PLUGIN_DIR` 只读暴露；Python 子进程用 `prlimit` 限制地址空间、CPU、进程数与文件句柄，输出上限 256 KB，超时 15 秒。文件系统命名空间隐藏平台敏感路径：资源目录下的 `backups`、`ops`、`plugin`、`config.yaml`、`executions.json`、`user_sessions.json` 与 `data/buckets`，以及独立于资源目录的数据目录整树；旧插件依赖的 `lib`、`scripts`、`env.sh`、`xiaoapi.key`、`secrets`、其余 `data`、`media`、`logs` 保持可读。脚本可写本次工作目录及保留下来的可写旧插件路径，这是兼容旧插件的已知边界，不等同于把写操作限制在本次工作目录。`[network: false]` 的 Python 插件在独立网络命名空间中运行；非 root 部署使用 `unshare -Urn`。缺少 `prlimit`、`unshare` 或内核禁用用户命名空间时直接失败关闭，不再退化为无限制子进程。安装含 `subprocess`、`os.system`、`child_process`、`requests`、`fetch`、`eval` 等高风险能力的脚本时，API 要求 `confirm=true`，控制台先弹确认框。

插件市场使用 Ed25519 发布者签名。本机发布者首次发布自动生成 `<数据目录>/.market_signing_key`(0600) 并登记 `local` 公钥；外部发布者先通过 `POST /jiying/api/market/publishers` 登记公钥，再在发布或导入时携带 `publisher` 与 `signature`（base64，payload 为规范化元数据）。安装前同时校验发布者签名与内容摘要，签名失败或未知发布者直接拒绝；`force` 仅允许降级，不能绕过校验。发布者的公钥登记后不能更换，需要先删除旧记录。

## 聊天命令

所有人：`帮助`、`我的ID`、`状态`、`功能列表`，以及已授权功能。

主控：`任务列表`、`定时列表`、`插件列表`、`安装功能 <名字> <地址>`、`安装脚本 <文件名.js> <代码>`、启停插件、增删定时。

命令结果必须回当前即应会话，不能只写本地日志。

## 控制台

保留一个说明页，告诉操作者环境变量和命令，不展示密钥。登录后的状态接口只返回功能列表、最近任务和账号是否已登录，不返回 Cookie。

日志推送只允许本机访问。

## 开发顺序

1. 应用通道：连上、收到文本、回复文本、确认事件、去重。
2. 主控命令把结果回会话。
3. 任务队列接上现有定时任务。
4. 功能目录，先支持 HTTP 和确认卡片。
5. 账号通道，只给声明了该身份的功能用。
6. 脚本安装、隔离测试、热加载。
7. 可选的薄 Agent：选功能或起草脚本，执行仍走功能目录。

每一步用假连接做测试，不依赖真实即应。联调时再提供部署地址、应用 ID 和连接密钥。

## 不做的事

不代用户发送，不使用即应未对普通应用开放的能力。不在中间件里保存即应连接密钥的副本到日志。不把外部 HTTP 功能开放给非主控登记。

## 当前实现补充（2026-09-25）

以下在原始设计之上落地，描述的是现有行为。

### 连接与身份

- 多应用连接池：可登记多条应用连接，其中一条为默认出口；未指定来源的任务走默认应用。控制台可切换默认应用、增删应用。
- 多账号池：可登记多个个人账号，同一时刻只有一个是当前账号；切换账号会以该账号重新登录。旧版单账号配置在首次读取时自动迁移为池中首个账号。账号密钥同样以 `enc:v1:` 密文落盘。
- 应用与账号通道分别显示在线与登录状态，并提供就绪自检与连通测试：应用侧做真实 WS 握手，账号侧调用 `/api/client/me`。
- 控制台回填的地址以掩码显示（如 `wss://********`）；提交时掩码与空值都按「不修改」处理，回退到已存地址，避免把掩码误存成真实地址导致通道失效。密钥同理，回传 `****` 时沿用已存密钥。
- 就绪清单前置到工作台：`/jiying/api/overview` 一并返回存储、应用、账号、模型四项就绪结果，首页按顺序编号显示状态、原因与跳转入口（就绪项显示「查看」，待处理项显示「去修复」）；接入页在存在待处理项时同步列出。
- 就绪项会一次列出该项的全部问题与修复提示（不只第一条）。应用通道额外校验 App ID 必须是 `8-4-4-4-12` 的 UUID：格式不符时保存前即拒绝（`connect/app` 与连接池写入同一规则），因为 MagicChat 对非 UUID 的应用 ID 会直接返回 400。

### 权限

- 角色为 master（主人）、ops（运营）、readonly（只读）三档，按操作而非按即应权限判定。
- 主人列表与角色分配在控制台管理；成员可用 `我的ID` 命令获取自己的用户 ID 后由主人授权。
- 主控范围的功能对主人与运营管理员均放行。
- 运行日志接口要求运营或主人：`GET /jiying/api/logs` 使用 `requireRole(RoleOps)`，只读角色在侧栏看不到入口，直接访问也会被拒绝。
- Agent 可见工具按调用者权限裁剪：主控专属与清单 Admin 标记的功能不会出现在无权用户的工具列表中，避免模型调用后才被拒绝。
- 控制台登录成功、失败与触发锁定都会写入审计（动作 `login.success` / `login.fail` / `login.blocked`，附带来源 IP），便于事后追溯口令猜解；登录失败按「来源 + 账号」计数锁定 5 分钟，避免共享出口 IP 下不同账号相互牵连。

### 任务与 Agent

- 任务生命周期含待确认、已取消、超时；失败任务可重试，重试累计次数。
- 控制台任务列表支持按状态（失败与超时合并为一组）和关键字（功能、会话、结果、错误码、任务 ID）过滤，并实时显示匹配计数；列表展示错误码与耗时，点击任务 ID 打开详情弹窗，可查看会话、用户、各阶段时间与结果，并一键跳转到运行日志按任务 ID 查找。
- Agent 唤醒策略：应用会话中用户的普通文本直接触发自动回复；群聊需显式 @ 应用才触发，应用之间同样遵守该规则，避免普通文本唤醒全部应用。应用间消息由每个应用按自身可见会话列表轮询补齐（12 秒一轮，优先读取活跃时间变化的会话，多会话并行，并每分钟全量补扫一次），不依赖单值会话归属，因此同群多应用能各自收到 @；回复会带上对方的结构化 mention，形成双向对话。
- 应用间自动回复按会话每日限 40 条，计数写入桶 `relay_app_reply_budget`，进程重启后继续生效，跨天自动清零，避免对刷消耗 token。
- Agent 单次模型请求超时 150 秒、整轮上限 240 秒；失败回复按超时、鉴权、限流、上下文过长、轮次耗尽等原因给出不同提示，不再统一显示「执行失败」。
- Agent 自动回复记录结果日志（会话、用户、提示与回复字数、耗时），失败单独告警，便于从运行日志排查。
- 功能既可用显示名（如 `状态`）调用，也可用唯一内部标识（如 `status`）调用；标识重复时只接受显示名，避免歧义。
- 队列限流按全局深度、单功能深度、单用户并发与单用户速率四层保护（阈值可用 `JIYING_MAX_QUEUE`、`JIYING_MAX_FEATURE_QUEUE`、`JIYING_MAX_USER_QUEUE`、`JIYING_USER_RATE_PER_MIN` 覆盖），被拒任务计入 `rate_limit_rejected` 指标；单用户令牌桶空闲超过一个满载周期后会被周期回收，避免长期运行时按用户数无界增长。
- 消息触发的直接执行（功能命令与 Agent 自动回复）另有并发上限（`JIYING_MSG_EXEC_CONCURRENCY`，默认 8）：槽位用满时立即回「系统繁忙，请稍后再试」并确认消息，避免消息洪峰把上游模型与本地脚本一起打爆或在通道内堆积重放。

### 接口与观测

- 控制台 API 统一返回 `{ok, code, message, error_code, data, trace_id}`；每个请求都会分配追踪 ID 并同时通过响应头 `X-Trace-ID` 回传与写入访问日志（`trace=`），客户端传入的 `X-Trace-ID` 会被透传复用，便于把一次调用与运行日志逐条关联。前端在错误提示中附带短追踪号（`（追踪 xxxxxxxx）`）与「去日志」按钮，点击即跳运行日志并把该前缀填入筛选框。
- `/healthz` 匿名供进程存活检查；`/readyz`、`/metrics` 默认要求 `Authorization: Bearer <JIYING_METRICS_TOKEN>`，显式配置 `metrics.allow_anonymous: true` 可恢复匿名访问。就绪检查以本地存储与任务消费线程为硬条件，应用通道作为状态字段展示，外部通道短暂断线不会让实例退出负载均衡。运行观测页通过 `/metrics` 展示健康、时长、任务与通道状态，「RPC 调用」表解析各方法的成功/失败数、平均耗时与错误码分布；服务端收紧指标鉴权后，观测页在未放行匿名读取时显示「需鉴权」提示。
- 访问日志跳过高频心跳 `/jiying/api/connect/status` 与静态资源请求，保留有意义的接口调用记录。
- 运行日志支持按关键字筛选、导出为 `.log` 文件，以及可选的自动刷新（勾选后每 5 秒拉取当日日志并滚到底部，离开视图即停止），便于 tail 式跟踪；审计日志支持按操作者 / 动作 / 目标 / 详情关键字筛选并显示匹配计数，每行可一键跳到运行日志并带入该动作作为筛选条件，配合 `trace_id` 完成从操作到日志的关联。审计日志支持导出 CSV/JSON（`GET /jiying/api/audit/export`，仅主控浏览器会话），支持 `since` / `until` / `actor` / `action` / `limit` 过滤，最多 500 条；导出内容逐字段脱敏并防 CSV 公式注入，审计动作 `audit.export` 不包含在本次导出结果中。审计加载失败时显示错误态与「重试」，不再与「暂无审计记录」混淆。审计结果的成功与失败按关键字判定（失败、拒绝、超时、错误、异常、无效、未授权），避免只匹配「失败」二字而把「拒绝」「执行超时」误标为成功。审计、任务与消息时间统一按本地 `YYYY-MM-DD HH:mm:ss` 展示，避免直接暴露 RFC3339 的 `T`/`Z`。
- 日志接口只从文件尾部读取（最多 2 MiB）再按 `tail` 参数截取所需行数，并在从中间截断时丢弃首行残段，避免为了最后几百行把整天的日志读进内存。
- 审计留痕写入 URL 前只保留协议、主机与路径，剥离 userinfo、查询串与片段，避免把挂在 URL 上的 token、签名写进审计存储。
- 侧栏菜单提供筛选框，按名称即时过滤并按分组隐藏空组，快捷键 `/` 聚焦筛选框、回车打开首个匹配项。
- 侧栏支持自定义：每项可置顶 / 上移 / 下移 / 隐藏，偏好存于 `localStorage`（`relay-nav-prefs`），置顶项集中显示在「置顶」分组，新增菜单自动补齐，弹窗内可一键恢复默认。
- 插件列表按头部 `icon` 渲染图标，支持 `bi-*` 图标名、`http(s)` / `data:image` / 相对图片路径，其他值按文本转义显示，避免注入；插件若声明了配置 schema，列表项出现「配置」按钮，打开动态表单填写并保存。
- 顶栏提供深浅色主题切换：默认深色，切换后写入 `localStorage`，登录页与主控制台共用同一偏好；`<head>` 内联脚本在样式加载前写入 `data-bs-theme`，避免首帧闪白。两套主题共用同一组设计令牌，基于 Bootstrap 5.3 的 `data-bs-theme` 生效。
- 提交类弹窗（运行功能、安装功能、新建定时、接入应用、上架插件）只在后端返回成功时关闭；失败时保持打开并保留已填内容，便于修正后重试，无需重新输入。
- 列表类面板把「加载失败」与「空数据」分开呈现：接口报错时显示错误态与「重试」按钮（原地重跑该加载函数），不再与空态混用，网络恢复后可一键恢复列表，无需刷新整页。覆盖插件、功能、市场、连接池、权限、审计以及任务队列 / 定时任务 / Agent 工具列表；表格内的错误态包在 `tr`/`td` 中，避免块级元素被浏览器移出 `tbody` 破坏表格布局。
- 控制台 Webhook 页位于「运行」分组，仅主控浏览器会话可见；列表、新建、编辑、启停、删除与导航项都服从同一权限边界。
- 顶栏在登录后显示当前角色等级（主人 / 运营 / 只读），取自 `GET /jiying/api/roles` 的 `me` 字段，便于用户判断可执行的操作范围。
- 前端内置全局错误采集（`window.__jsErrors` 保留最近 20 条未捕获异常与 Promise 拒绝），自测脚本据此判定页面无 JS 错误。
- 媒体能力贯穿功能与脚本：脚本可上传临时文件、读取签名地址与内容，并把图片、文件、卡片等结果发回会话。
- 插件页内嵌「技能」面板（不新增导航项）：列出 `skills/` 下的 JS 模块与 Markdown 文档，展示类型徽标与大小；JS 技能可一键运行并回显结果、可删除（删除前提示会波及引用它的插件），安装入口与插件一致，均走独立运行时试跑后再落盘。
- 模型降级：Agent 配置支持一个主模型加多个后备模型，主模型不可用（无渠道、限流、超时）时按顺序自动重试后备模型，成功与最终失败都会写入审计；后备模型可用环境变量 `USER_LLM_FALLBACK_MODELS` 或控制台配置，逗号分隔。
- Agent 配置里的 Base URL 同样以掩码回显，提交掩码或空值即保持原值；API Key 留空或回传 `****` 也保持原值，界面只提示「已配置」。

## 当前实现补充（2026-10-16）

对照《第三方应用开发指南》（协议 v1）补齐协议面能力。

### 应用通道协议

- 接收回执：命中处理（命令匹配或 Agent 唤醒）后立即异步回发 `message.reaction.set`，文本为 `🔥`、`reacted=true`。回执在业务执行前发出，不阻塞队列、不等待模型，失败只记 Debug 日志，不影响 `events.ack`。常量 `receiptReaction` 定义于 `core/jiying_app.go`。
- 限流退避：`message.send` 的滚动 60 秒限额（单应用 300 条 / 30 个不同用户）超限时服务端返回 `rate_limited`。`Call` 解析错误体中的 `retry_after_seconds`，按该值退避（上限 10 秒）后复用原请求 ID 重试一次；限流次数计入指标 `jiying_app_ratelimited_total`。
- 错误分类：`internal_error` 与传输层失败复用原请求 ID 重试；`rate_limited` 按退避重试；`unsupported_version`、`request_id_conflict`、`response_too_large`、`request_too_large`、`invalid_conversation`、`not_found`、`invalid_request`、`invalid_target`、`permission_denied` 属确定性失败，不重试并写一条带排查提示的告警日志（提示表 `jiyingFailureHints`）。
- 调用观测：`Call` 按方法聚合成功/失败次数、平均耗时与错误码，输出到 `/metrics` 的 `jiying_app_calls_total{method,outcome}`、`jiying_app_call_errors_total{method,code}` 与 `jiying_app_call_duration_milliseconds_avg{method}`；快照经 `JiyingCallStats()` 读取，方法名与错误码都做了归一，避免高基数标签。
- 话题上下文：`message.created` 解析 `conversation.parent`、`conversation.source_message` 与 `conversation.created_by_app_id`，落在 `JiyingSender` 的 `ParentConvID` / `ParentConvType` / `ParentConvName` / `SourceMessageID` / `CreatedByAppID`；`IsTopic()` 判断话题会话，父会话同时登记进会话归属映射以保证出站路由。
- 握手诊断：应用通道握手失败按 HTTP 状态给出可读原因（400 应用 ID 格式错误、401 密钥错误、403 应用已停用），最近一次失败原因经 `AppChannelLastError()` 在 `/jiying/api/connect/readiness` 的应用项中作为 `app_connect_failed` 问题展示，便于就地排障。
- 出站保护：单条文本经 `clampOutboundText` 截断到 256 KiB 以内（按 UTF-8 边界），避免 Envelope 触顶 1 MiB；`SendChoice` 在发送前校验正文长度（≤5000）、选项数量（2~20）、选项 ID（1~64，限 `[A-Za-z0-9_-]` 且不重复）与展示文本（1~200、无换行），非法参数直接返回错误而不发请求。
- 单测覆盖：`core/jiying_test.go` 新增接收回执、限流复用请求 ID、话题上下文解析、选择参数校验、握手错误文案、出站文本截断等用例。

### 应用通道 RPC 面（`core/jiying_rpc.go`）

按指南把应用通道对普通应用开放的方法补齐为类型化的 Go API，并接入脚本运行时。

- 目标类型化发送：`rpcTarget{Type,UserID,ConversationID}` 覆盖 `user` / `app` / `group` / `topic` / `conversation`，`SendTo` 统一构造 `message.send` 请求体；`SendMessage` 改为委托 `SendTo`，消除重复实现。`SendToConv` 按会话归属选通道。
- 查询类：`UsersGet`（`users.get`）、`AppsGet`（`apps.get`）、`ListConversations`（`conversations.list`）、`ListMessages`（`conversation.messages.list`，要求 `before_or_equal_seq` 为正整数）。
- 话题类：`TopicCreate` / `TopicGet` / `TopicClose`（`conversation.topic.create|get|close`），`JiyingTopic` 暴露话题会话 ID、父会话、来源消息与 `last_message_seq`。
- 群聊类：`GroupCreate` / `GroupGet` / `GroupUpdate` / `GroupDissolve` 与 `GroupMembers` / `GroupAddMembers` / `GroupRemoveMember` / `GroupSetRole`，并在发送前校验群名称（1~120 字符）、公告长度（≤200）、名称与公告只能改其一、`member_type`（user/app）与 `role`（admin/member）。
- 脚本能力：`registerSendApis` 末尾调用 `registerAppApis`，向 goja 注入完整应用通道能力。查询与回执：`appUser` / `appSelf` / `appConversations` / `appHistory` / `appReaction`；话题与状态：`appTopic`（查询）/ `appTopicCreate` / `appTopicClose` / `appStatus`；群管理：`groupCreate` / `groupGet` / `groupRename` / `groupAnnounce` / `groupDissolve` / `groupMembers` / `groupAddMembers` / `groupRemoveMember` / `groupSetRole`。查询类失败返回 `null`、写操作返回布尔，便于脚本判空。数组参数（成员/应用 ID）统一经 `gojaArgStrings` 清洗，空数组视为未提供。
- 选择与媒体便捷函数：脚本 `sendChoice(content, [{id, label}, ...])` 发送单选集卡片并返回消息 ID（失败返回空串），参数先经 `validateChoice` 校验；`lastMediaUrl()` 直接返回当前会话最近一条入站媒体的临时访问地址，等价于 `readFileUrl(lastMediaFileId())` 且省去脚本侧拼接。
- 覆盖范围：上述脚本接口覆盖指南对普通应用开放的全部 20 个方法，不含 `runas`、代用户发送与 `entity_card`。
- 单测覆盖：`core/jiying_rpc_test.go` 覆盖目标校验、用户/会话发送、查询解析、话题解析、群参数校验、脚本 API 行为（含群/话题/状态注入）与数组参数清洗。

### Agent 服务端历史上下文（`core/agent.go`）

- 序号捕获：`message.created` 解析 `message.seq` 存入 `JiyingSender.Seq`，作为读取服务端历史的锚点。
- 上下文来源：`RunAgent` 新增 `seq` 参数，经 `agentContext` 优先通过 `conversation.messages.list`（`before_or_equal_seq=seq`）拉取服务端可见历史；`seq` 缺失、未连接或读取失败时回退本地短历史（`getAgentHistory`），读取失败仅记 Debug，不阻断回复。
- 角色映射：`messagesToChatHistory` 把发送方 `type=app`（或 ID 等于本应用）映射为 assistant，其余为 user；`seq` 不小于锚点的消息（即当前 prompt）从历史中剔除以免重复；消息体经 `plainText` 取文本，缺失时回退 `summary`。
- 调用点：`handle_msg.go` 传入 `sender.Seq`；即应命令 `问` 经 `senderSeq` 传入；控制台 Agent 无锚点传入 0。
- 选择卡片：内置工具 `ask_choice(question, options)` 恒随功能工具一起下发。模型调用后发送单选集卡片并返回消息 ID，挂起项记录会话、用户与选项标签；`choice.response_created` 到达时由 `resumeAgentChoice` 异步恢复 Agent，把所选标签作为新提示继续对话并回发最终答复。未命中挂起项时仍走原有任务确认逻辑。
- 单测覆盖：`TestMessageCreatedEnrichesSender` 断言 seq 捕获；`TestMessagesToChatHistory` / `TestJiyingMessagePlainTextFallsBackToSummary` 覆盖角色映射、剔除当前消息与文本回退；`TestBuildAgentToolsIncludesAskChoice` 断言内置工具始终可用。

### 媒体消息 URL 化（`core/media.go`）

按指南要求，图片/文件消息体使用服务端可拉取的 URL，不再发送仅应用可见的 `file_id`。

- 解析入口：`resolveMediaContent` 统一处理媒体来源——传入绝对 `http(s)` URL 时原样返回，传入 `file_id` 时经 `appReadTemporaryURL`（`temporary_files.read_urls`）换取签名 URL；空白来源直接报错。`buildImageMessage` / `buildFileMessage` 先解析再构造消息体。
- 消息体字段差异（对齐服务端实现）：图片的远程 URL 放 `content`（服务端 `createRemoteImageMessageBody` 接受 `content` 或 `url`，`url` 为别名）；**文件的远程 URL 必须放 `url`**，`content` 在服务端只作内联纯文本（≤64KiB、`text/plain`，走 `createInlineFileMessageBody`）。两者同时提供会报「文件 URL 和内容只能二选一」。`ImageMessage(content, caption, captionType)` 写 `content` 与可选 `caption` / `caption_type`（默认 `text`，为 `markdown` 时保留）；`FileMessage(url, name, sizeBytes)` 写 `url` / `name` / `size_bytes`；新增 `MarkdownMessage(content)` 构造 `markdown` 富文本。
- 服务端拉取约束：URL 须为 `http(s)`，DNS 解析不得命中 loopback/私有/链路本地/多播/`100.64.0.0/10`（SSRF 防护，`validateLinkFetchAddr`），否则报「URL 不允许访问」；图片下载后转 WebP，服务端上限 `request_too_large`（图片 >5MiB、文件 >20MiB）。
- 调用面：控制台 `/send/image`、`/send/file` 同时接受 `url` 或 `file_id`（无 `url` 时回退 `file_id`），新增 `/send/markdown`；脚本 `sendImage` / `sendFile` 接受 URL 或 `file_id` 并支持 `caption_type`，新增 `sendMarkdown`；便捷函数 `SendImageToConv` / `SendFileToConv` 语义同步为「URL 或 `file_id`」，新增 `SendMarkdownToConv`。
- 单测覆盖：`TestMediaMessageBuilders` 断言图片 `content`/`caption_type` 与文件 `url`（并断言文件体不出现 `content`）；`TestResolveMediaContentPassthroughURL` 覆盖 URL 直通与空白报错。


### 控制台视觉系统（Ops Console，2026-10-17）

- 方向：工控台 / Ops Console。近黑石墨底、单一信号色（琥珀）、细线分隔；圆角统一 3px，阴影只用于浮层（弹窗、下拉、Toast）。
- 令牌：`relay.css` 顶部定义 `--bg` / `--panel` / `--panel-2` / `--line` / `--line-strong` / `--text` / `--muted` / `--primary` / `--ok` / `--warn` / `--err` / `--info` / `--sidebar*`，深浅色各自覆盖；语义色只用于状态，不用于装饰。
- 字体：界面用 IBM Plex Sans + Noto Sans SC，ID、指标、时间、键值、日志用 IBM Plex Mono（`Tabular numbers`），通过 Google Fonts 加载并带系统字体回退。
- 结构：左轨固定 236px（收起 60px），顶栏 54px；页面标题带等宽编号眉标（`OVERVIEW / 01` … `LOGS / 14`），由 `decoratePage` 统一补齐。工作台指标改为单一 `stat-strip`（8 格），观测页复用同一组件（6 格）。
- 列表：面板内列表改成发丝线分隔的行（`.panel-body > .list > .list-item`），不再使用独立卡片；表格表头为等宽大写小字。
- 状态：chip / badge 统一为直角 + 前置状态点，颜色由语义色按 `color-mix` 生成浅底与描边。
- 交互：保留 `/` 聚焦菜单筛选，新增 `Ctrl/Cmd+K`；窄栏可收起，860px 以下切换为抽屉并带遮罩。
- 无障碍：保留 `prefers-reduced-motion` 关闭入场动画，所有可聚焦控件使用 `:focus-visible` 描边。

## 当前实现补充（2026-10-17）

### 执行记录与定时任务

- 执行账本：`core/executions.go` 记录定时、手动与流程执行，内存保留最近 500 条，并异步单槽落盘到 `executions.json`（权限 `0600`，临时文件 + rename）；记录字段包含 `id` / `kind` / `name` / `command` / `status` / `started_at` / `finished_at` / `duration_ms` / `owner` / `trace_id` / `detail` / `error`。状态取 `success` / `failed` / `timeout` / `skipped` / `running`。
- 查询接口：`GET /jiying/api/executions?kind=&status=&name=&limit=`，按类型、状态与名称过滤；执行详情可在控制台打开并跳转运行日志按 `trace_id` 查找。
- 定时执行：定时与手动运行统一创建 `Feature=cron:<name>`、`Source=cron:<id>` 的 Task，执行身份继续按 `owner_role` / `owner` 解析；队列负责超时（`timeout_sec`，默认 120）与重试（`max_retries`，默认 0，最多 5），完成后回写 `last_run_at` / `last_run` / `last_success` / `last_status` / `last_error` / `run_count` / `fail_count`，历史保留在任务与执行台账；连续失败 3 次自动停用任务（`status=false`），panic 会被捕获为执行错误并可按队列策略重试。`max_retries=0` 显式关闭该任务自动重试且不受全局默认值影响。
- 调度选项：`CronCmd` 兼容新增 `timezone`（IANA 时区，空为服务本地）、`timeout_sec`（1-3600）、`max_retries`（0-5）、`overlap=skip|allow`（默认 skip）、`catch_up`（默认 false）；旧 JSON 缺失字段按默认值归一化。`overlap=skip` 时同一 cron 已有 queued/running/retrying 任务会跳过并记录日志与 `cron.overlap_skip` 审计；`overlap=allow` 允许并行。`catch_up=true` 仅在启动/加载时判断最近一次计划是否已过且 `last_run_at`/`last_run` 早于它，最多补跑一次，不回溯多条历史。
- 下次运行：`GET /jiying/api/crons` 按任务时区计算并返回 `next_run_at`，并返回 `last_run_at`，控制台展示时区与可靠性选项；`POST /jiying/api/cron/update` 可修改名称、表达式、命令及上述选项并立即重排，非法表达式、时区、数值（timeout_sec/max_retries）、overlap 或命令返回错误且保留原任务；`POST /jiying/api/cron/run` 可立即入队一次，结果进入任务与执行记录。
- 命令格式：定时任务接受纯系统命令名，或 JSON 功能命令 `{"type":"feature","feature":"功能名","args":"参数","conversation_id":"会话 ID"}`；`type=command` 可显式包装系统命令。功能模式会校验功能存在与 `conversation_id` 合法性，默认执行超时 2 分钟，可由 `timeout_sec` 覆盖。系统命令若标记 `Admin`，仅 `system` / 主人 / `admin` 可运行，避免通过定时任务提权。

### 账号会话持久化与健康

- 登录 token 按邮箱加密落盘到 `user_sessions.json`（复用 `sealSecret` / `openSecret`，`0600`，临时文件 + rename）；重启后自动恢复，无需重复验证码。
- 账号健康状态为 `valid` / `expired` / `unknown` / `unconfigured`，记录最近成功、检查时间与原因；启动时恢复并每小时调用 `GET /api/client/me` 检查一次。网络错误只标记 `unknown`，仅 401 才判定失效。
- 接口：`GET /jiying/api/connect/account/health` 读取快照，`POST /jiying/api/connect/account/health/check` 主动检查；`connect/status` 的 `account.health` 同步返回，并带 `code_login` 标识验证码账号。
- 失效处理：`UserCall` 遇到 `CodeLogin` 返回 `errAccountNeedsCode`，不再静默降级；登录成功即保存 token，401 时清除落盘 token。验证码账号不会自动登录，切号优先使用已落盘 token。

### 统一发送与身份

- `POST /jiying/api/send/unified` 统一发送文本，参数 `conversation_id` / `text` / `identity`（`auto` / `user` / `app`）/ `reply_to` / `dry_run`。`auto` 优先应用通道，探测失败直接报错，不默认降级为用户身份。
- `GET /jiying/api/conversation/capabilities?conversation_id=` 返回 `can_send_as_user` / `can_send_as_app` / `reason`，控制台据此禁用不可用身份并展示原因。
- 用户身份发送走 `POST /api/client/conversations/{id}/messages`，请求体为 `{client_message_id, body:{type:"text",content}}`；应用身份走既有应用通道。`dry_run=true` 只解析身份与校验参数，不发送、不计数、不写消息，仅落一条 `message.dry_run` 审计。

### 控制台面板（2026-10-17）

- 新增「执行记录」页：按类型 / 状态 / 名称过滤，展示开始时间、类型、名称、状态、耗时与摘要；点击行打开详情，可复制字段并跳转运行日志。定时任务页的「记录」按钮会带上任务名跳转并自动筛选。
- 消息收发侧栏按会话 ID 去重；同名会话追加短 ID 区分；未记录归属的会话显示「待识别」，与「账号会话」明确区分。
- 定时任务页改版：展示下次运行、上次结果（含错误摘要）、运行 / 失败次数与启停状态；支持立即运行、查看记录、启停与删除。新建弹窗可选「已启用功能」或「系统命令」，功能模式提供功能名、参数与会话 ID，并实时预览最终命令 JSON；创建失败保留已填内容。
- 接入页新增账号会话卡片：展示 `valid` / `expired` / `unknown` / `unconfigured`、最近成功与检查时间，提供「立即检查」「重新登录」「退出账号」；验证码账号重新登录会切到验证码页签。
- 消息收发页新增发送身份选择（自动 / 应用 / 用户）与「预演」：选中会话后加载可用身份，不可用选项置灰并显示原因；预演弹窗展示会话、解析身份与内容，不产生实际消息。
- 英文模式覆盖以上新增页面与弹窗；执行摘要、账号健康与身份原因等动态文案通过正则规则翻译，用户数据（任务名、功能名、错误原文）保持原样。

### 运行日志查看器（2026-10-17）

- 结构化解析：按 `[[ 时间 ] [ 级别 ] [ 来源 ] 消息]` 拆分为行号、时间、级别、来源与正文；gin access 行进一步拆出方法、路径、状态码、耗时与 `trace=`，状态码按 2xx / 3xx / 4xx / 5xx 着色。
- 过滤与检索：级别 chips（全部 / 异常 / 错误 / 警告 / 信息 / 调试）带计数，可与关键字搜索叠加；命中关键字用 `<mark>` 高亮，点击 access 行的 trace 按钮按 `trace_id` 反查并保留当前级别筛选。
- 交互：支持自动换行（本机记忆 `relay-log-wrap`）、手动刷新与自动刷新切换、双击行复制原始文本、导出当前筛选结果；轮询刷新时保持滚动位置，贴底时自动跟随，并提供「回到底部」悬浮按钮。
- 状态与无障碍：加载骨架、空态、错误态均可重试；工具栏 meta 显示匹配行数与最后刷新时间；窄屏下工具栏与行内字段自动换行，日期、行数与筛选在 390px 宽度仍可用。

### 头像与昵称同步（2026-10-17）

- 个人账号资料读取 `/api/client/me`，服务端缓存 5 分钟；登录、切号、退出或会话 401 时立即失效。`connect/status` 与 `connections` 统一返回 `nickname` / `avatar_url`，避免状态轮询反复请求上游。
- 多账号资料按邮箱持久化到桶 `relay_account_profiles`：每个账号登录或被轮询到时记录昵称与头像，重启后仍可展示；`connect/status` 额外返回 `accounts`，包含每个账号的 `nickname` / `avatar_url` / `logged_in` / `active`，接入页据此渲染账号列表并支持切换、移除。
- 应用资料来自应用通道 RPC `apps.get`：连接建立后 3 秒拉取，未连通时短间隔重试，成功后每 10 分钟刷新；连接池快照返回 `name` / `description` / `avatar_url`，并提供 `GET /jiying/api/apps/profile?app_id=` 供控制台按需刷新。
- 接入页的应用通道展示默认应用头像与最多 4 个应用头像堆叠（其余以 `+N` 表示），下方列出每个应用的名称、在线状态与默认标记；账号通道按账号逐行展示头像、昵称、邮箱、登录状态与当前标记。
- 控制台顶栏头像、侧栏账号、接入状态、连接池应用与账号卡片、会话列表与消息发送者均优先展示头像，图片加载失败自动回退为首字母；头像地址兼容 `avatar` / `avatar_url` / `icon` 以及 `peer` / `user` / `target` / `members` 等嵌套结构。
- 顶栏头像不再带 `data-ico`：切换页面时图标水合会跳过头像节点，未登录或状态轮询暂时拿不到资料时保留本地缓存，避免头像被默认用户图标覆盖。
- 消息气泡按发送方向兜底头像：入站依次取发送者头像、会话头像，出站取应用头像、当前账号头像；昵称缺失时按方向回退为「Relay / 对方」。会话列表即使没有头像也显示名称首字母，不再退化为通用消息图标。

### API Key 与 AI 接入（2026-10-17）

- 密钥模型：`core/apikeys.go` 生成 `jy_` + 32 字节随机串，落盘只存 SHA-256 摘要、前缀、备注、scope、创建/到期/最后使用时间；明文仅在创建响应返回一次。默认有效期 30 天，可选 7 / 30 / 90 天或永久；单把密钥限流 180 次/分钟，超限返回 429。
- 鉴权：`requireLogin` 先解析 `Authorization: Bearer jy_...`，失败直接 401；无该头时回退 `jiying_session` Cookie。`requireRole` 对密钥按 `scope`（readonly / ops / master）比较角色等级，`consoleUser` 返回 `key:备注(前缀)` 写入审计，密钥调用与人工操作可区分。
- 管理边界：密钥的创建、列表、轮换、撤销仅允许浏览器会话（`requireConsoleSession`），API Key 不能自我复制或提权；撤销与轮换即时生效。权限写接口、连接凭据、Agent 配置、账号 AI 配置/预览、钉钉启停同样仅浏览器会话；发消息、任务、定时、`feature/script/skill run`、`POST /agent/run` 与 `POST /dingtalk/tool` 仍可用 API Key。
- 生命周期：单实例最多保留 100 把有效密钥；读取列表与创建时自动清理已过期密钥；轮换会作废旧密钥并签发同备注、同 scope 的新密钥，留空有效期时沿用旧密钥剩余天数（永久密钥保持永久）；限流窗口表超过 256 项时回收两个窗口周期前的条目。
- 公开文档：`GET /jiying/ai.txt` 为面向 AI 的纯文本说明（认证、响应约定、常用流程、定时与插件规范），`GET /jiying/openapi.json` 为 OpenAPI 3.0 文档。两者都按调用者 scope 裁剪：匿名只保留只读 GET，readonly / ops / master 各自看到授权范围内的端点，密钥管理、角色列表与写操作不会出现在低权限文档中；无效 Bearer 返回 401，响应带 `Cache-Control: no-store` 与 `Vary`。
- 能力清单：`GET /jiying/api/ai/manifest` 返回当前功能、定时任务、就绪度、调用者角色、端点表、cron 示例与插件协议，供 AI 在执行前自助读取。匿名调用时功能、定时与插件安装信息为空；端点表覆盖连接池应用/账号管理与资料刷新；删除类接口按路由实际权限标记为 `ops`，`/jiying/api/roles` 仅 master 可见。OpenAPI 中密钥管理与控制面写接口使用 `cookieAuth`，并注明不支持 Bearer；`GET /roles` 仍为 `bearerAuth`，API Key 只返回 `me`/`me_id`。
- 控制台新增「AI 接入」页（`view-ai`）：三步说明、密钥列表（状态 / 最后使用 / 轮换 / 撤销）、带可见标签的创建表单（备注 / 权限 / 有效期）、文件上传区与「给 AI 的说明书」；创建或轮换成功后弹窗提供复制密钥与复制带密钥的接入说明，未点击「我已保存」前阻止关闭，避免明文丢失。只读账号可阅读文档，文件上传、签发与撤销仍要求运营或主人。
- 文件上传：`POST /jiying/api/upload`（运营及以上）接受 multipart 字段 `file`，或表单字段 `name` / `content_type` / `data_base64`，单文件最大 20 MB，同时最多处理 2 个上传，返回 `file_id` 供 `send/file` 引用；审计只记录文件名、大小与类型，不记录内容。
- 测试：`core/apikeys_test.go` 覆盖创建、摘要落盘、校验、过期、清理、轮换、撤销、非法输入与限流窗口；`core/aidocs_test.go` 校验 `aiEndpoints` 与 Gin 实际路由逐条一致，并检查 OpenAPI 安全方案与操作数量。

### 定时任务与插件易用性（2026-10-17）

- 定时新建改为频率优先：预设每 5 分钟、每 30 分钟、每小时整点、每天 09:00 / 18:00、工作日 09:00、每周一 09:00 与自定义 cron；预设自动写入表达式，自定义时展开原始输入，弹窗内实时提示「多久执行一次」。
- 定时列表在表达式下补充人话说明（如「每 30 分钟」「工作日 09:00」），常见 5 段与 6 段写法均可识别，其余保留原始表达式。6 段预设显式把秒位固定为 0（如 `0 */30 * * * *`），避免把「每 30 分钟」误写成每 30 秒。
- 新建插件提供模板库：JavaScript / Python 空白模板、JS 回发消息、Python 回发消息；选择模板自动切换语言、文件名与代码，减少从零编写。已有插件编辑时仍直接进入源码编辑。
- Python 模板演示 `JIYING_ARGS` 入参与 `SEND:` 回发协议，JS 模板演示 `args` / `result` 与 `sendText()`；安装后自动登记为功能，可在功能管理或定时任务中直接引用。

### 插件分类、多应用与控制台体验（2026-10-17）

- 插件元数据：头部清单支持 `[class: ...]` 归档、`[service: ...]` 服务分组与 `[apps: app-a, app-b]` 应用白名单，`*` 或省略表示全部应用；服务重启或安装后扫描同步到功能记录，`/jiying/api/scripts` 返回 `class` / `service` / `apps`。
- 应用隔离：功能执行与 Agent 工具列表两处都做白名单校验，避免模型选中未授权插件后才被拒绝。
- 插件页：顶部「插件 → 分类 → 服务 → 应用」树脉络统计，支持按分类和服务两级折叠、关键词搜索（插件名/标题/分类/服务/应用）与目录、列表两种视图；同一 `service` 的插件收进分类内的子文件夹，未声明服务的插件直接挂在分类下；每个插件显示分类标签与服务应用 chip，未声明白名单时显示「全部应用」。
- 功能页：脚本功能同样显示分类、服务与应用 chip；应用名与头像来自连接池，未知应用回退短 ID。
- 头像与状态保持：头像底色按名称稳定散列，图片失败保留首字母；顶栏资料写入本地缓存，切页面不再被图标水合覆盖；多账号资料按邮箱持久化并在接入页列出；会话页记住上次选中的会话，侧栏记住上次停留页面。
- 吉祥物挂件：登录页与控制台右下角常驻，指针环绕切换 8 个方向切片，点击时轮换短句并播放交付动画，连接成功、保存成功等事件同样触发；可关闭并保留恢复入口，开关状态存于 `relay-mascot`。

### 生产加固（2026-10-17）

- pprof 默认关闭：`main.go` 仅在 `JIYING_PPROF=1` 时挂载 `/debug/pprof/`，启动日志会明确提示已启用；生产环境保持默认关闭，避免堆栈、内存与 CPU 采样数据暴露。
- 端点目录一致性：`core/aidocs_test.go` 把 `aiEndpoints` 与 `Server.Routes()` 的 `/jiying/api/` 路由双向比对，新增或改名接口未同步文档时测试直接失败；同时校验 OpenAPI 的 `bearerAuth` / `cookieAuth` 与操作总数。
- OpenAPI 增强：写接口附带可直接替换的 form 示例，统一成功响应包含 `ok/code/message/trace_id/data` 结构，错误响应补充 401、403、429 语义，并输出 `x-required-role`。
- 工程化：新增顶层 `README.md`，说明构建、资源目录、环境变量、数据目录、文档入口与测试命令；仓库根目录准备了 GitHub Actions 工作流，需使用具备 `workflow` 权限的令牌推送后生效。

### 安全审计修复（第二轮，2026-10-17）

- 权限与身份：定时任务的创建、修改、删除、执行、启停均按会话或 API Key 身份判定；主控任务仅主控可管，其余用户只能管理自己的任务。调度与手动执行共用 `cronIdentity`，只有主控任务以 `system` 运行。`cron:` 前缀在完成鉴权后才允许派发。
- 凭据保护：连接地址统一经 `validateOutboundURL` 校验，默认拒绝回环、私网、链路本地与云元数据地址；内网自建部署可设 `JIYING_ALLOW_PRIVATE_HOSTS=1`。掩码密钥只能复用同一应用的已存端点，杜绝借测试接口外带凭据。
- 认证会话：重置验证码改为服务端票据（Cookie 仅存随机票据 ID，验证码只存 SHA-256、10 分钟有效、一次性、限次）；会话 Cookie 增加代次校验，改密、禁用、删除用户后旧会话立即失效；登录/发码/重置/退出增加同源校验，HTTPS 下自动加 `Secure`。
- 上传与渲染：上传与脚本路径统一走 `safeUploadRel` / `safeJoinUnder`，限制根目录、扩展名与单文件 4 MB；multipart 文件名剥离 CR/LF/引号，Content-Type 经 `mime.ParseMediaType` 校验；控制台功能列表改用 `jsArg` 编码内联参数，修复存储型 XSS。
- 日志与并发：应用日志、审计与访问日志在落盘前剥离控制字符；发送者上下文改为按 goroutine 隔离；确认卡片绑定发起人与会话；插件权限表加互斥锁；定时任务状态更新加锁，任务队列使用原子桶引用消除后台竞态。
- 静态加密：连接密钥、账号密码、应用密钥、模型密钥与会话令牌统一 AES-GCM（随机 nonce）；密钥不可用时中止保存，禁止回退明文。AES-CBC 与 SM4-CBC 改为随机 IV 并带版本头；rank 编码密钥改由 `JIYING_RANK3_KEY` / `JIYING_RANK4_KEY` 提供，未配置时失败关闭。
- 暴露面与响应头：默认 `gin.ReleaseMode`，仅 `JIYING_DEBUG=1` 开启调试；移除 `GET /exit`、`GET /js/debug`，插件启停改为 POST；`/local/msg` 拒绝携带浏览器上下文头的请求；静态资源移除接入测试页；全局下发 `X-Frame-Options: DENY`、CSP `frame-ancestors 'none'`、`X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`，HTTPS 下追加 HSTS。
- 文件权限：数据、日志、配置目录统一 `0700`，日志与配置、BoltDB 文件 `0600`，脚本目录 `0750`；启动时同步收紧已存在目录权限。

### MCP Server（Wave 16A）

- 端点与传输：新增 `POST /mcp`，采用 Streamable HTTP 的 JSON 响应模式；不支持 GET/DELETE 长连接，返回 `405` 并带 `Allow: POST`。请求体上限 1 MiB（超限 413），`Content-Type` 必须为 `application/json`（否则 415）。通知（无 `id`）返回 202 空响应体。
- 认证与权限：复用现有 API Key / 浏览器 Cookie 登录；无效密钥 401、超限 429，不开放匿名访问。只读身份可 `initialize` / `tools/list`，`tools/call` 要求 `ops` 或 `master`，否则返回 JSON-RPC `-32003`；工具清单只包含当前应用已启用且调用方有权限的功能。
- 工具目录：`initialize` 支持 `2025-03-26` 与 `2024-11-05` 协议版本；`tools/list` 复用 Agent 工具契约与 `tool_<hash>` 稳定命名，返回 `{name, description, inputSchema}`；`tools/call` 按现有参数拼接规则转换，经统一任务队列（`Source="mcp"`、`Silent=true`）同步等待并返回 `{content:[{type:"text",text}],isError}`，失败、超时或取消均返回 `isError:true`。
- 审计与边界：每次工具调用写 `mcp.tool` 审计，仅记录参数长度与脱敏后的结果摘要；响应与任务结果经 `redactSecretText` 清理，结果长度沿用 Agent 12 KiB 上限；不改变现有 `/jiying/api`、`/webhook`、`/internal` 行为。
- 文档与控制台：`README.md`、`docs/jiying-middleware.md`、`GET /jiying/ai.txt` 增加 MCP 接入说明与客户端配置示例；「AI 接入」页增加 MCP 端点、权限要求、初始化/列工具示例与复制按钮。

### MCP Client（Wave 16B）

- 配置模型：主控控制台维护外部 MCP Server 的 `id`（服务端生成 `mcp_` + 随机串）、`name`、`url`、`auth_type`（`none` / `bearer` / `header`）、`auth_header`、`auth_secret`、`enabled`、`timeout_seconds`（1-60，默认 15）与时间戳。配置持久化到 bbolt 桶键 `jiying_mcp_servers`；`auth_secret` 复用 `enc:v1:` 加密落盘，列表返回 `has_secret` 且绝不回显明文；创建或更新时拒绝调用方传入 `enc:v1:` 开头的伪密文，历史密文仍可解密；更新留空保持原密钥，传 `-` 或 `clear_secret=true` 可清除。历史明文密钥仍可读取；已存在密文解密失败时失败关闭，不发送空或降级的鉴权请求。
- 管理接口：`GET /jiying/api/mcp/servers`、`POST /jiying/api/mcp/servers`、`POST /jiying/api/mcp/servers/delete`、`POST /jiying/api/mcp/servers/test`。全部要求登录后的主控浏览器会话，API Key 即使具备 master scope 也被拒绝。保存、删除、测试分别写入 `mcp.server.save`、`mcp.server.delete`、`mcp.server.test` 审计，不记录密钥。
- 出站协议：使用 Streamable HTTP JSON 响应模式，`initialize`（默认协议 `2025-03-26`，携带 `notifications/initialized` 通知）、`tools/list` 分页（最多 20 页、最多 200 个工具、重复游标保护）与 `tools/call`。每次请求带 `application/json` 的 `Content-Type` 与 `Accept`；响应体上限 2 MiB；所有出站请求先经 `validateOutboundURL`，再使用 `safeOutboundHTTPClient` 处理重定向与 DNS 重绑定，云元数据地址始终拒绝，`JIYING_ALLOW_PRIVATE_HOSTS=1` 沿用既有私网例外。错误响应、日志与审计不包含 Authorization 或 token。
- Agent 集成：仅主控用户（`privilegedUser`）在 `buildAgentToolsForApp` 中动态发现已启用服务的工具；普通用户零感知。工具名稳定映射为 `mcp_<服务ID前段>_<远端工具名哈希>`（全小写字母数字下划线，总长不超过 64，碰撞时追加稳定后缀），描述带 `[外部 MCP: <服务名>]`，参数直接透传远端 `inputSchema`（缺失或非法时退化为空对象 schema）。`runAgentTool` 再次校验主控身份、服务存在且启用后调用远端；失败返回 `FAILED:` 原因，成功结果经 `redactSecretText` 与 12 KiB 截断；审计动作 `mcp.client.call` 仅记录参数摘要与结果状态，不落密钥。外部工具不暴露到 Relay 自身的 `/mcp` Server，避免递归转发。
- 控制台：主控「AI 接入」页新增「外部 MCP 服务」面板，支持列表、新建、编辑、启停、删除、鉴权方式切换与连接测试；密钥输入为密码框且编辑留空保持原密钥，测试结果只展示协议版本、工具数与工具摘要，不展示密钥。

## 当前实现补充（2026-10-18）

### 消息计数与就绪判定

- 收发计数落盘：`jiyingMsgStats` 以桶键 `jiying_msg_stats` 保存当日 `inbound` / `outbound` 与日期，首次读取时懒加载；跨日自动清零。计数在内存聚合，最多每 2 秒批量落盘一次，避免每条消息都写桶；落盘失败只记日志，不影响消息处理，进程退出前可调用 `flushMsgStats` 补写。出站计数在所有发送入口统一收口到 `SendTo` / `SendText` / `SendChoice` 与账号发送成功分支，覆盖控制台、Agent、脚本与定时任务；入站计数在 `handleSender` 处理 `JiyingSender` 时执行，避免控制台重复计数。
- 验证码账号就绪：`accountReadiness` 接受「已保存密码」或 `code_login=true` 两种凭据；已登录时直接判定 `connected`，未登录才按配置完整性返回 `configured` / `invalid`。`UserLogin` 与 `connect/status` 同步暴露 `CodeLogin`，避免验证码账号被误报为缺少密钥。

### Agent 回复与工具调用

- 回复格式：Agent 最终答复优先走 `ReplyMarkdown`（即应 `markdown` 富文本），标题、列表、表格与代码块可正常渲染；发送失败自动回退纯文本。`SendMarkdownToConv` 与纯文本共用 `clampOutboundText`，超长内容按上限截断。
- 身份注入：`agentSystemPrompt` 在系统提示末尾追加「当前用户ID（主控权限/普通用户）」与可信度约束（实时数据先调工具、失败如实说明、不编造数据或图片）；用户自定义 system 不再覆盖这两项，身份为空时仍保留可信度约束。
- 实时意图强制工具：`agentToolChoice` 在首轮命中天气、新闻、股价、快递、实时等关键词且存在匹配工具时，向模型传 `tool_choice=required`；未命中或没有对应工具仍为 `auto`，避免为普通对话强行调用工具。
- 失败可感知：工具执行被拒绝、超时或失败时，回灌内容以 `FAILED:` 开头并附带「不要编造结果」提示，模型据此如实回复；成功结果保持原样。等待任务时使用调用方上下文并覆盖 `taskRunTimeout`，只有 `done` 状态才算成功，`failed` / `timeout` / `canceled` 及取消时仍为 `running` 的快照都按失败处理。
- 图片降级：模型最终文本中的 Markdown 图片语法 `![alt](url)` 统一改写为 `[图片：alt](url)`。Agent 需要发图必须调用图片工具，防止未真正发送却让客户端渲染出图片。
- 静默任务可追溯：`taskq` 为静默任务保留最近 50 条内存副本（`RecentSilentTasks`），`GET /jiying/api/tasks?silent=1` 返回；控制台任务队列新增「含 Agent 调用」开关，Agent 行带标记并只提供详情，不参与重试/删除。该接口要求运维及以上角色，主控可看全量，其他角色只返回自己发起的静默任务。静默任务仍不进入持久层，重启即清空。
- 参数边界：`max_turns` 限制在 1~12，`max_history` 限制在 1~50，`max_tools` 限制在 1~32，`max_context_bytes` 限制在 32 KiB~1 MiB（控制台按 KB 提交），保存与加载都会归一化；输入提示最多 8000 字符，历史按预算从最旧开始裁剪，单次工具结果截断到 12 KiB，单轮工具结果总量截断到 64 KiB，超出上下文预算时直接返回明确错误。工具次数用尽后不再向模型下发工具定义，强制其基于已有结果作答。

### 插件运行环境与失败详情

- 脚本运行环境：Python 插件仅注入本次沙箱所需的 `JIYING_PORT`、`JIYING_BASE_URL`（本机 `127.0.0.1` 回环地址）与发送能力令牌；不再注入 `JIYING_CONSOLE_USER`、`JIYING_CONSOLE_PASS` 或 `JIYING_RES_HOME`，旧脚本控制台账号与登录分支已移除。需要账号身份时仅 `identity=user` 功能额外注入 `JIYING_ACCOUNT_BASE_URL` / `JIYING_ACCOUNT_EMAIL`，密码始终留在服务端。仅主控控制台可安装或修改代码，插件自身配置的同名变量仍可覆盖默认环境值。
- 一次性发送能力：每次带会话上下文的 Python 执行生成随机 `JIYING_SCRIPT_TOKEN`，30 秒内有效、只可成功使用一次，并绑定本次 `convID/replyTo`。插件通过仅回环可访问的 `POST /internal/script/send` 发送 text / markdown / image / file（JSON，请求体上限 1 MiB，拒绝浏览器上下文），不能读取配置、审计或操作其他会话；执行结束后令牌立即撤销。
- 输出脱敏：脚本成功/失败输出、任务结果、审计与 Agent 工具回灌统一经过 `redactSecretText`，账号密码等已知敏感值替换为 `***`；任务详情不再展示原始凭据。
- 失败详情：脚本非零退出时合并 `stderr` 与 `stdout`（各带标签，总计截断 2000 字符）返回。插件把错误 JSON 打印到 stdout 时不再只剩 `exit status 1`，Agent 与任务列表都能看到真实原因。
- 账号通道边界：账号通道只有 HTTP 会话与 token，不存在应用通道那样的实时事件流；「账号侧收到入站消息」依赖应用通道，文档与就绪检查均按此语义描述。

### 总览会话数缓存

- `overviewConversationCount` 以「账号 BaseURL + 邮箱」为键缓存会话数 30 秒，切号后键变化自然失效；上游调用失败时回退该账号上次结果，没有历史结果则返回 0，并对失败结果做 8 秒负缓存，避免远端故障时每次刷新都等待超时。

### 媒体发送的部署限制

- 即应服务端拉取媒体时执行 SSRF 防护，`localhost`、回环、私网与链路本地地址一律拒绝。中间件部署在私网时，图片/文件必须先上传到公网可访问的地址（对象存储、带公网域名的静态服务等），不能直接使用本机临时文件路径。
- 发送失败会返回明确错误（`URL 不允许访问` 或下载超限），控制台、脚本与 Agent 工具调用都应把失败原样告知用户，并降级为文字说明或链接，不要假定图片已送达。

### 消息身份与头像（2026-10-18 补充）

- 账号资料补 `id`：`parseAccountProfile` 解析 `/api/client/me` 的 `data.user.id`，`AccountProfile` 与 `GET /jiying/api/connections` 的 `account.id` 一并返回；切换账号后由资料缓存刷新。
- 消息方向：前端优先用 `sender.id === account.id` 判定本人消息，`sender.type=app/assistant`、`direction` 与 `is_out` 作为兼容兜底，避免把 `type=app` 一律当成自己。
- 昵称与头像：根据会话 `members` 建立 id 索引，`sender` 只带 id 时也能显示成员昵称与头像；应用发送者按 `app_id` 匹配应用快照，助手消息回退 `/assets/apps/assistant.webp`（随包提供）。头像加载失败时保留首字母占位并记录控制台警告，不再静默移除。

### 出站下载与脚本进程（2026-10-18 补充）

- 媒体下载：`ReadFileContent` 在请求前校验临时文件 URL，并通过 `safeOutboundHTTPClient` 在建立连接时重新解析、校验 IP（防 DNS 重绑定），重定向逐跳校验，最多 5 次；`JIYING_ALLOW_PRIVATE_HOSTS=1` 仍可放行私网自建部署，云元数据地址始终拒绝。
- 脚本进程组：Python 脚本及其子进程使用独立进程组，超时或取消时整组终止；工作目录切换到脚本所在目录，便于读取同目录数据文件。
- 任务队列：默认 2 个 worker 并发消费，单个慢插件不再阻塞后续任务；执行完成一个任务后若仍有待执行任务，会唤醒其他 worker。worker 数量、单任务超时、自动重试次数与退避可由 `JIYING_TASK_WORKERS`（默认 2）、`JIYING_TASK_TIMEOUT_SEC`（默认 120）、`JIYING_TASK_MAX_RETRIES`（默认 1，范围 0–5，0 关闭）与 `JIYING_TASK_RETRY_BACKOFF_SEC`（基础秒数或逗号分隔序列）配置。

### 多应用会话归属与展示（2026-10-18）

- 归属持久化：会话到应用的映射写入桶键 `relay_conv_apps`，按最近使用排序并限制 2000 条；进程重启后自动恢复，不再只依赖入站消息临时填充。应用被移除时同步清理对应归属，避免留下悬空映射。
- 路由失败关闭：已知归属但应用通道不存在时，`clientForConv` 返回空并拒绝发送，避免把消息或脚本回执误发到默认应用。账号可见且没有 `created_by_app_id` 的会话登记到 `relay_conv_accounts`，允许回退默认应用；跨应用未知会话仍失败关闭。确认卡片与脚本运行时改为按发送者或会话归属选客户端，不再固定使用 `currentJiying()`。
- 任务归属：任务记录新增 `app_id`，入队时从会话归属填充；执行前重新登记归属，回复可送回原应用通道。
- 会话列表合并：`GET /jiying/api/conversations` 合并个人账号可见会话与各在线应用 `conversations.list` 的结果，按最近活跃时间排序并去重；账号未登录或查询失败时仍返回应用会话。每条会话补充 `relay_app_id`、`relay_app_name`、`relay_app_online`、`relay_app_known`、`relay_app_configured`；无应用归属的账号会话带 `relay_account=true`，创建应用尚未接入时 `relay_app_configured=false`。
- 消息回退：个人账号读取失败或未登录时，按会话归属应用调用 `conversation.messages.list` 读取最近 50 条消息，响应带 `source=app`；多应用专属会话不再在控制台空白。
- 发送能力：`/jiying/api/conversation/capabilities` 返回 `app_id`、`app_name`、`app_online`、`app_known` 与当前账号邮箱；原因文案区分「未记录归属」「应用通道离线」「账号未登录」。
- 控制台：会话列表新增应用筛选与应用徽标，区分「应用通道离线」「应用未接入」「账号会话」「未归属」；应用名与会话名相同时不再重复渲染；消息页标题与发送身份提示显示当前会话的应用通道；连接池的应用行显示已绑定会话数。

### 多应用边界加固（2026-10-21）

- 路由收紧：`clientForConv` 在多应用部署下只接受已知归属或账号会话；未知会话不再回退默认应用，覆盖控制台旧发送接口、媒体发送、历史读取与脚本回执。单应用部署保留旧会话的默认出口兼容。已知归属应用被移除时继续失败关闭。
- 账号范围：`relay_conv_accounts` 增加 `scope` 字段，按当前活动账号邮箱隔离。切换账号后旧账号的会话标记立即失效，避免旧账号可见的会话在新账号下回退默认应用；旧版无范围标记直接丢弃，等待下一次会话列表重建。
- 任务回退：账号会话任务可以回退默认应用执行，但不会把会话改写成应用归属；未知跨应用任务仍拒绝执行。Agent 工具预填的默认应用同样不会污染账号会话标记。
- 账号媒体：账号会话发送图片、文件、卡片等媒体时优先使用当前账号身份，`file_id` 也先用账号临时文件接口解析；有应用归属的会话仍走应用通道，避免借默认应用读取其他租户文件。
- 钉钉绑定：钉钉工具只对绑定应用开放，优先取 `push_app_id`，未设置时取默认应用；执行前再次校验应用内 ops 角色，避免一个应用的运维使用共享的宿主机钉钉登录读取其他应用的数据。

### 插件应用范围与按应用提示（2026-10-19）

- 手动应用范围：功能记录新增 `apps_locked`。控制台保存应用范围后，插件重新扫描或重装只同步分类与服务，不再用清单覆盖手动范围；`POST /jiying/api/feature/update` 支持 `apps`（JSON 数组，`*` 表示全部应用）与 `reset_apps=true` 恢复清单声明。
- 出站连接池：`safeOutboundHTTPClientWithJar` 复用共享 `http.Transport`（`MaxIdleConns=100`、`MaxIdleConnsPerHost=10`、`IdleConnTimeout=90s`、HTTP/2、TLS 握手 10 秒、响应头 15 秒），每次请求仍独立设置超时、CookieJar 与重定向校验；`DialContext` 在建立连接时重新解析并校验目标 IP，保留 SSRF、私网拦截与 DNS 重绑定防护。HTTP 功能日志只记录脱敏 URL、尝试次数与状态码，不记录密钥或请求/响应正文。
- 范围归一：应用 ID 去空、忽略大小写去重；包含 `*` 时统一存为 `["*"]`，空范围表示全部应用。执行与工具契约都按会话归属应用裁剪，未授权应用不会拿到该功能。
- 插件入口：插件列表与应用范围按钮可直接打开功能详情；脚本行点击进入编辑。功能详情可调整 HTTP 地址、权限范围、调用身份、确认策略与应用范围。
- 按应用系统提示：Agent 配置新增 `app_systems`，`POST /jiying/api/agent/app-system` 写入或清除单个应用的提示；为空时继承全局系统提示。运行 Agent 时按 `appIDForConversation` 选择提示，并使用同一应用的工具契约。
- AI 文档同步：`/jiying/ai.txt`、`/jiying/openapi.json` 与 `/jiying/api/ai/manifest` 补充多应用会话归属、`relay_app_*`、`source=app`、任务 `app_id`、`apps_locked`/`reset_apps`、`app_systems`，以及插件清单的 `class/service/apps` 字段；OpenAPI 写接口示例补 `apps` JSON、`app_id`、`reset_apps` 等参数形状。
- 控制台：连接池应用行新增编辑入口，可查看应用 ID、接入地址并复用已保存密钥；Agent 页新增「按应用覆盖系统提示」选择器。

### 权限收口、定时编辑与调度观测（2026-10-19）

- 任务归属：`GET /jiying/api/tasks` 主控返回全部，其他身份只返回本人发起的任务；显式 `user_id` 查询也不能突破该范围。`task/retry`、`tasks/cancel` 与 `task/delete` 先经 `TaskForActor` 校验归属，主控可操作全部，其他身份只能操作自己的任务，拒绝、失败与成功都会写审计。系统内部调用仍走 `RetryTask` / `DeleteTask`，保持全量语义。
- 定时编辑：新增 `POST /jiying/api/cron/update`，按 `id` 更新 `name` / `cron` / `command` / `chat_id`，未传字段保持不变。更新前校验表达式、功能命令与归属，成功后先移除旧调度再挂载新调度，避免留下旧触发器；失败路径不修改原任务。控制台定时任务行新增编辑入口并复用新建弹窗。
- 定时可见性：`CronCmdsSnapshotFor` 按调用者裁剪，主控看全部，其他身份只看本人创建的任务；`cronManageable` 以角色为准，只读 API Key 即使用户是主控也不能管理他人任务。AI 文档中的定时列表同样按调用者裁剪。
- 调度指标：`/metrics` 新增 `jiying_task_queue_wait_seconds`（入队到开始执行）、`jiying_task_duration_seconds`（执行耗时）与 `jiying_task_completed_total{status}`，均为 Prometheus 文本格式并带累计桶；不引入第三方依赖，桶覆盖 10ms~120s。任务队列 gauge 同时暴露 `queued`、`retrying`、`running`、`succeeded`、`failed`、`dead_letter`、`waiting_confirmation`、`canceled`、`timeout`，并保留 `pending` / `done` 兼容序列。

### 任务队列可靠性与取消（2026-12-26）

- 状态机：`queued` → `running` → `succeeded` / `failed` / `dead_letter`；可重试失败进入 `retrying` 并按 `next_retry_at` 退避再次执行，取消进入 `canceled`；旧记录中的 `pending`、`done`、`timeout` 仍可读取并归一化。`Task` 增加 `attempt`、`max_retries`、`next_retry_at`、`canceled_at`、`error` 字段。
- 自动重试：失败或超时后若当前尝试次数未超过 `max_retries`，任务进入 `retrying` 并按 `JIYING_TASK_RETRY_BACKOFF_SEC` 计算下次执行时间；超过上限进入 `dead_letter`。`JIYING_TASK_MAX_RETRIES=0` 关闭自动重试，失败直接落 `failed`；手动重试仍通过 `POST /jiying/api/task/retry` 保留。
- 取消：`POST /jiying/api/tasks/cancel`（RoleOps）可取消 `queued` / `retrying` / `running`；running 任务会取消其 `context` 中断执行并保持 `canceled`，不再自动重试。操作者只能取消本人任务，主控可取消全部，拒绝与成功均记录 `task.cancel` 审计。
- 重启恢复：已入队 `queued` 与 `waiting_confirmation` 任务保留；上次处于 `running` 的任务恢复时标记 `PROCESS_RESTARTED`，若仍有重试额度则进入 `retrying` 并递增尝试次数，额度用尽进入 `dead_letter`，关闭重试则落 `failed`，避免静默丢失任务。
- 持久化裁剪：落盘与内存快照都保留全部活跃任务（`queued` / `running` / `retrying` / `waiting_confirmation`）以及最近 200 条终态任务，活跃任务不会被历史数量上限截断。
- 控制台：任务页状态筛选与徽标覆盖 `queued` / `retrying` / `dead_letter` / `succeeded` 等新状态，列表显示错误摘要、尝试次数与耗时；`queued` / `retrying` / `running` 提供「取消任务」按钮，`failed` / `timeout` / `dead_letter` 保留「重试」按钮；详情补充尝试次数、下次重试、取消时间与错误信息。

## 当前实现补充（2026-12-24）

### 定时调度修复

- 根因：cron 到点后把 `cron:<名称>` 任务入队，但该任务通常没有会话 ID，`feature.go` 的 `cron:` 兼容分支因参数或会话为空直接返回成功，导致定时任务没有真正执行，却仍被记为成功。
- 修复方案：调度回调与手动运行统一改为调用 `runCronCmd` 直接异步执行；执行前按任务 ID 防重入，持锁读取任务快照，纯文本命令在绑定会话存在时通过 `dispatchChatCommand` 派发，结构化功能命令继续走 `dispatchLocalCommandFor`。连续失败 3 次暂停任务时同时移除调度项；一次性任务完成后清理；调度器关闭时不挂载也不触发。
- 涉及文件：`core/croncmds.go`、`core/feature.go`、`core/taskq.go`、`core/croncmds_security_test.go`、`core/cron_scheduler_test.go`。
- 测试覆盖：新增 7 个调度器测试，覆盖真实触发与统计回写、带会话功能命令、连续失败熔断、纯文本会话派发、一次性任务清理、重入跳过与调度关闭；更新 1 个权限回归测试。
- `cron:` 分支行为变化：保留归属校验，但不再把 `cron:<名称>` 当作可执行命令并返回假成功，直接返回明确错误；定时任务应通过调度器或手动运行接口执行。

### 个人账号通道正确性与应用隔离

- 账号配置单一来源：`relay_accounts` 与 `relay_active_account` 是唯一运行时来源，`relay_conn.account` 只在账号池为空时作为迁移读取，保存时不再双写；账号保存失败会向接口返回错误，登录流程先成功落库再切换内存会话。
- 账号会话快照：会话以包含邮箱、BaseURL、token、安全 HTTP 客户端与 `code_login` 的不可变快照保存；登录、切号、重启恢复与 401 失效都按快照处理，旧请求的 401 只清理匹配 token，避免覆盖新登录。账号通道的登录、验证码、普通调用、上传与临时文件请求统一使用带 cookie jar 的出站防护客户端。
- 按邮箱解析配置：`connect/account`、连接测试、验证码请求与登录都按提交邮箱精确查找账号池；`password=****` 仅复用同邮箱、同 BaseURL 且非验证码账号的已存密码，换地址或换邮箱必须重新输入。
- 会话生命周期：验证码账号未登录时状态为 `expired`、就绪度仍为 `configured`；退出或删除账号会清理内存快照、落盘 token 与资料缓存，删除当前账号时切换到池中下一账号或清空。`accountConversationScope()` 只认当前实际登录会话的邮箱。
- 身份隔离：`send/unified` 的 `identity=auto` 只在会话归属应用在线时使用应用身份，失败返回明确错误；个人账号发送需显式 `identity=user`。功能在原有 `apps` 之外新增 `user_apps`，仅对 `identity=user` 生效，未配置时仅默认应用，`*` 为全部应用，执行层与 Agent 工具契约同时校验。
- 媒体与脚本边界：应用会话临时文件只走应用通道，账号会话只走账号通道，归属未知失败关闭；脚本环境仅在执行 `identity=user` 功能时注入 `JIYING_ACCOUNT_BASE_URL` 与 `JIYING_ACCOUNT_EMAIL`，普通应用插件不再看到账号元数据。
- 控制台：验证码表单增加发送倒计时与真实错误展示，账号状态卡片提示验证码账号重新登录入口；账号列表的切换/移除按钮按 ops 权限显示，功能详情对 `identity=user` 功能提供仅 master 可编辑的账号授权应用选择。
- AI 文档：`/jiying/ai.txt`、`/jiying/openapi.json` 与 `/jiying/api/ai/manifest` 已同步 `user_apps`、`identity=auto` 不降级与账号授权范围说明。

### 会话归属与发送身份硬隔离（2026-12-25）

- 权威路由：`ResolveConversationRoute` 区分应用归属、账号归属与未知归属；应用归属优先，历史双标在读取和写入时清理。会话能力接口同步返回 `channel`、`can_send_as_app`、`can_send_as_user` 与权威原因。
- 发送身份：`send/unified` 按权威归属解析身份；应用归属只允许应用身份，账号归属只允许账号身份，未知归属默认拒绝。仅主控可为未知归属会话显式指定已接入且在线的 `app_id`，跨应用或账号归属指定一律拒绝；预演与真实发送共用同一解析结果。
- 直接发送入口：确认卡片、Agent 选择卡片、钉钉话题推送与发送者回复统一通过 `appClientForConversation` / `clientMatchesConversationOwner` 校验通道归属；会话不可跨应用发送。
- 账号与媒体边界：账号会话标记可在未登录范围写入，供随后自动登录或验证码登录读取；应用会话仍只走应用临时文件接口，账号会话只走账号接口，未知归属读取失败关闭。
- 审计与前端：发送审计只记录身份、通道、应用 ID 与状态，不记录消息正文、token 或 secret；控制台发送身份仅展示服务端能力矩阵，账号 AI 仅处理纯账号会话，并移除残留的应用开关。

### 仓库治理

- 构建与版本：`main.go` 新增 `-version` 及可注入的 `version` / `commit` / `buildTime`；新增根目录 `Makefile`，提供 `build`、`test`、`race`、`vet`、`fmt-check`、`clean` 与 `version`，构建保留 Go module buildinfo。
- 密钥扫描：新增 `.gitleaks.toml` 与 CI 独立 `secret-scan` job，固定使用 gitleaks v8.18.4，同时扫描完整历史与当前工作树；allowlist 仅匹配文档中的约定占位符。
- 公开仓库约束：忽略环境文件、私钥、运行数据与备份文件；新增 PR 模板，并在 `CONTRIBUTING.md` 明确公开仓库数据边界、占位符与误提交处置流程。

### 个人账号 AI 自动回复（Wave 4）

- 后台轮询：个人账号通过 HTTP 轮询 `/api/client/conversations` 与消息接口，轮询器单例启动、single-flight 防重入，首轮只初始化会话水位，不回放历史消息。后台 tick 与手动检查共用同一轮互斥状态。
- 配置与持久化：`relay_account_ai_config` 保存默认关闭的 `enabled/mode/whitelist/allow_app_conversations/prompt/daily_limit_per_conversation/burst_limit_per_minute`；`allow_app_conversations` 仅兼容保留。`relay_account_ai_state` 按邮箱隔离保存水位、会话配额计数、账号级统计（累计/当日回复、最近回复会话）和最近回复信息。状态不含消息正文、token 或服务地址。
- 触发护栏：默认白名单模式；群聊必须带精确 `{(@user/<selfUserID>)}` 标记；内置助手、撤回、空文本、非文本消息、系统/机器人发送者与自己的消息全部跳过；应用归属会话始终不由账号 AI 回复。
- Agent 与发送：账号自动回复读取账号接口历史构建上下文，发送者 ID 始终使用触发消息的实际发送者；独立于应用插件，只使用全局单一模型、账号专用提示与固定安全提示，不下发任何工具；回复以账号快照通过 `SendMessageAsUser` 发送，Markdown 失败回退纯文本，失败不发送错误提示并推进该条水位。每日/每分钟配额只在发送成功后计数。
- API 与文档：新增 `GET/POST /jiying/api/account-ai/config`、`GET /jiying/api/account-ai/conversations` 与 `POST /jiying/api/account-ai/poll`，分别要求 readonly/master/readonly/ops；`/jiying/ai.txt`、`/jiying/openapi.json` 与接入页控制台已同步。

完整设计与边界见 `docs/account-ai-auto-reply.md`。

### 个人账号 AI 独立启停（Wave 5）

- 去耦合：账号 Agent 使用全局 `AgentConfig` 模型、预算与账号接口历史，忽略 `AppSystems`、`AppOverrides` 与应用工具；系统提示仅由账号 `prompt` 和固定安全提示组成。
- 独立生命周期：保存账号配置 `enabled=true` 后立即同步启动单一轮询循环并完成首轮检查，重复启用不重复创建循环；`enabled=false` 时取消 context 并等待退出，模型调用和发送前后均检查取消，关闭后不会继续发送。
- 状态：`status.model` 返回只读全局模型名；`running` 表示轮询循环实际存在，`active` 仅在开关开启、账号通道启用、已登录且循环运行时为真；关闭或等待登录时 `last_error` 保持空闲语义。
- 控制台：接入页明确说明不继承应用提示/模型/工具，显示全局模型与运行/停止/等待登录状态；独立开关只影响个人账号自动回复。

### 个人账号 AI 面板向导（Wave 7）

- 开启护栏：白名单模式在 `enabled=true` 时必须至少选择一个会话；关闭或 `all_direct` 允许空白名单。控制台与保存接口使用同一中文错误。
- 状态：`status.model_configured` 只返回布尔值，不泄露密钥或服务地址。
- 试写预览：`POST /jiying/api/account-ai/preview` 仅主控可用，使用账号固定安全提示与可选未保存 prompt，不发送、不写水位/配额，失败脱敏。
- 控制台：接入页增加开启前检查（含账号通道启用且已登录）、确认弹窗（邮箱、范围前 2 名或全部私聊、限额、应用归属不回复）、试写预览和生效规则摘要；取消确认时开关复位；只读角色不能保存或预览。

### 启动与模型出站（Wave 8）

- CLI 只读：`jymw -version` 与 `-h` 只打印信息后退出，不创建数据目录、日志目录或管理员口令文件。用户加载改为 `users.Init()`，在 `core.InitCore()` 成功之后、HTTP 启动之前调用。
- 日志轮转：按日切分时加锁，同一天只打开一次新文件；打开或写入失败时把该行打到标准错误，不 panic。日志目录在首次真正写日志时创建。
- 模型地址：保存 Agent `base_url` 与 `callChat` 都走 `validateOutboundURL`；请求使用 `safeOutboundHTTPClient`。默认拒绝 `127.0.0.1`、私网与 `169.254.169.254` 等元数据地址。内网自建模型需设置 `JIYING_ALLOW_PRIVATE_HOSTS=1`，元数据地址始终拒绝。

### 控制台会话边界与审计摘要（Wave 9）

- 高危写接口在既有 `requireRole` 之后追加 `requireConsoleSession`：权限表、连接凭据、Agent 配置、账号 AI 配置/预览、钉钉配置与启停。API Key 调用返回 403「该操作需要在控制台登录后执行」，配置保持不变。
- `GET /jiying/api/roles` 仍可供 API Key 调用，仅浏览器控制台 master 会话返回 `roles`/`app_roles`/`masters`。
- `agent.run`、`feature.run`、`script.run`、`skill.run`、`dingtalk.tool` 的审计 detail 只记 trim 后的 UTF-8 字符数（`"%d 字符"`），不保存 prompt/args 正文；错误信息仍会 redact 后写入 result。查询权限与 500 条上限不变，旧记录不迁移。

### 账号 AI 统计与水位可靠性（Wave 10）

- 统计：`GET /jiying/api/account-ai/config` 的 `total_replies` / `today_reply_count` / `last_reply_*` 先解锁内存状态再按当前登录邮箱读取 `relay_account_ai_state`。跨日 `today_reply_count` 显示为 0；进程重启后计数仍在。未登录时计数为零。
- 配额：`allowAccountAIReply` 只重置窗口并判断上限；`recordAccountAIReply` 在真实发送成功后才增加会话 `DayCount` / `BurstCount` 与账号统计。
- 水位：`tryAcquireMsgExec` 失败、发送前取消、会话变化中止时，不把 `LastSeq` 一次性推到窗口 `maxSeq`，也不推进当前未完成消息。过滤、限频、模型失败与发送失败仍逐条推进。仅窗口正常处理完才补齐到已见最新序号。

### API Key 身份与 HTTP 生命周期（Wave 11）

- `GET /jiying/api/roles` 的 `me` 改为 `requestRole(c)`：API Key 返回自身 scope（master/ops/readonly），浏览器会话仍按用户角色返回；`me_id` 保持 `consoleUser(c)`。API Key 仍只返回 `me`/`me_id`，不返回权限表。
- HTTP 服务器：`ReadHeaderTimeout=10s`、`ReadTimeout=60s`、`IdleTimeout=120s`、`MaxHeaderBytes=256 KiB`；不设置 `WriteTimeout`，保留 `/sselogs` 长连接。
- 停机顺序：收到 SIGINT/SIGTERM 后先 `srv.Shutdown`（最多 10 秒，等待在途请求），再停止账号 AI 轮询，最后依次 `FlushMsgStats`、`FlushAudit` 后退出。未启动的账号轮询器停止时立即返回。

### 指标令牌热轮换（Wave 12）

- `/metrics` 与 `/readyz` 接受主令牌 `JIYING_METRICS_TOKEN`，以及可选旧令牌 `JIYING_METRICS_TOKEN_PREVIOUS`（逗号分隔，忽略空项）。任一有效即可通过；两者都为空仍 401。`metrics.allow_anonymous` 仍直接放行。
- 轮换：先设置 previous=旧令牌、primary=新令牌，等采集器切到新令牌后再清空 previous。旧令牌应尽快撤销。
- 账号 AI：发送失败（markdown 与 text 回退均失败）推进该条水位，不增加会话配额与账号统计。

### Panic 恢复日志（Wave 13）

- HTTP handler panic 由 `panicRecoveryWithLogger` 捕获：经 `GetMyLog()` 记 Error（前缀 `panic recovered:`，含 panic 值与堆栈），并走统一 `redactSecretText` 脱敏。不记录请求头、Cookie、Authorization、请求体或查询串。
- 响应尚未写出时返回 JSON 500 `{"code":500,"message":"服务器内部错误"}`；已写出则只 Abort。`http.ErrAbortHandler` 重新抛出，不记日志。

### 热路径缓存与写合并（Wave 14）

- 桶写入走进程内缓存，后台单 flusher 每 10ms 合并 dirty 再落盘。`GetBytes` 返回副本；`Keys()` 排序。`Flush()` / `FlushBucketWrites()` 阻塞到调用时 dirty 落盘。SIGINT/SIGTERM、控制台重启与 `doRestart` 在 `FlushMsgStats`、`FlushAudit` 之后、进程退出或 `syscall.Exec` 之前调用。崩溃窗口内未 Flush 的写入可能丢失。
- 配置与鉴权按「桶名 + 原文」缓存解析结果，命中返回深拷贝：`LoadAgentConfig` 只缓存落盘 JSON 解析与解密，环境变量每次现算；`loadAppConns` / `loadAccountConns` / `loadRelayConn` / `loadRoles` / `loadAppRoles` / `IsMaster` / `loadAPIKeys` / `verifyAPIKey` 同样按原文失效。
- `verifyAPIKey` 仍走哈希索引后 `ConstantTimeCompare`，过期拒绝与 `LastUsedAt` 分钟节流不变。
- `mergedConversationList` 并发拉取账号通道（6s）与各在线应用（3s），外层 ctx 取消结束全部 goroutine；主协程按账号先、appID 升序合并去重后再注解一次。
- accessLog 对 `/jiying/api/connect/status`、`/assets/` 与静态扩展名在 `time.Now` / defer 之前跳过。删除无调用方的 `utils.HTTPGet`。

### 账号两步验证与登录挑战（Wave 18）

- `core/twofa.go` 实现标准 TOTP（SHA1、6 位、30 秒，前后各 1 个时间步容差）与 10 个一次性恢复码；同一时间步以 `LastUsedStep` 防重放，恢复码规范化后只保存加盐 SHA-256 哈希并在消费后立即移除。
- 2FA 记录保存在独立桶 `jiyingUser2FA`，挑战保存在 `jiying2FAChallenges`；密钥与待确认密钥使用 `enc:v1:` 密文落盘。存储损坏、密文无法解密或恢复码记录结构异常时按已启用失败关闭，登录不会降级为单因素。
- 启用 2FA 后，`POST /login` 密码通过时只返回 `{"code":200,"data":{"two_factor_required":true}}` 并写入短时挑战 Cookie，不签发会话；`POST /login/2fa` 校验动态码或恢复码后才签发会话，`POST /login/2fa/cancel` 会同时清 Cookie 与服务端挑战。
- 登录挑战有效期 300 秒并绑定账号会话代次，改密、禁用或删除用户导致代次变化后自动失效。验证码尝试按 `2fa|<IP>|<账号>` 独立限流，密码错误计数在 2FA 成功后才清零。启用确认不占用当前 TOTP 时间步，`LastUsedStep=-1`、`LastUsedAt=""`，启用后可直接用当前动态码登录，同一时间步仍防重放。
- `/jiying/api/security/2fa*` 管理接口要求登录且仅接受浏览器会话：API Key 调用返回 403；`/setup`、`/disable` 与 `/recovery-codes` 需校验当前密码，`/enable` 需提交当前动态码；setup 待确认记录 15 分钟过期，启用或重新生成时恢复码明文仅在响应中出现一次。
- 审计仅记录 `2fa.setup`、`2fa.enable`、`2fa.disable`、`2fa.recovery.regenerate`、`login.2fa.*` 等动作与结果，不包含密码、密钥、验证码或恢复码。

### 两步验证重置与离线恢复（Wave 19）

- 核心新增 `ResetUserTOTP`（删除已启用或待确认记录并返回 `wasEnabled`/`existed`）与 `ResetUserTOTPOffline`（停服后直接打开本地 `jiyingUser2FA` 桶删除记录）；`core.FlushBucketWritesErr` 与 `a_boltdb.FlushErr` 把 dirty 落盘失败反馈给 CLI，避免未持久化即报成功。
- `POST /jiying/api/security/2fa/reset` 位于 `/jiying/api/security/2fa` 组，需 master 角色与浏览器会话，API Key 与跨站请求均拒绝。校验目标名、当前管理员密码和 `confirm=username`；禁止重置当前登录账号；对当前管理员限流；目标不存在或未启用返回失败；成功后递增目标会话代次并清除记录。失败/成功审计 `2fa.admin.reset.fail` / `2fa.admin.reset`，不记录密码、密钥、恢复码或验证码。
- 主控控制台 `/users/save` 只在提交非空新密码时清理目标 2FA 并写 `2fa.reset` 审计；仅改非密码字段保留 2FA。`/users/delete` 同步清理 2FA（含同名重建前的残留记录），重复删除仍幂等。仅邮箱验证码的 `ForgetPassword` 改密不清理 2FA；禁用账号保留记录。
- `main.go` 新增 `-reset-2fa <username>`，在 `InitCore()` 前执行，要求已停服并使用与服务相同的 `-c` / `JIYING_DATA`；失败退出 1，空用户名退出 2，无记录退出 0 并提示未修改，成功 Flush 后退出 0 并提示重启服务。离线命令不启动 HTTP、不写审计。
- 登录页改用 `<form id="loginForm">` 提交，2FA 输入自动聚焦、失败标记 `aria-invalid` 并选中重填，恢复码输入自动转大写；提示和按钮文案均有中英文。
- 主控「账号安全」页在个人安全面板后新增“管理员重置两步验证”面板：要求目标账号、当前管理员密码与确认勾选，经二次确认后提交重置；失败清空密码、成功清空账号密码与勾选；离开视图、重渲染或切换语言时清空敏感 DOM，避免密码残留。
- `deploy/nginx.conf` 为浏览器实际访问的根路径 `/`、`/login.html`、`/relay.js`、`/relay.css`、`/login.js`、`/theme.js` 配置 `Cache-Control: no-cache` 精确 location；兼容入口 `/assets/login.js` 与 `/assets/login.html` 及既有 `/assets/relay.js`、`/assets/relay.css`、`/assets/theme.js` 保持相同规则。根路径 `/vendor/` 与图片、字体静态资源使用 `public, max-age=86400`，`docs/production.md` 同步缓存清单。
- 测试约束：`core/twofa_test.go` 使用由 RFC 测试向量派生的 `rfcTOTPSecret()`，仓库不出现硬编码测试密钥；覆盖重置生命周期、离线删除、管理员接口权限/同源/限流/目标校验/审计、启用后当前步首次验证与重放拒绝、Gin 改密/删号/仅改昵称/邮箱找回的 2FA 保留或清理语义。

### 头像与消息身份隔离闭环（Wave 23）

- 对照即应开源仓库（MagicChat）确认：账号会话列表的 `avatar`/`members[].avatar` 与 `apps.get`/`users.get`/`group_conversations.members.list` 返回的头像均为相对资源路径（如 `/assets/...`），直接放到控制台域下会 404；`conversation.messages.list` 的发送者只带 `id/type`，而应用历史消息额外带 `name/nickname/email`，群成员 RPC 还带 `avatar/email`。`core/avatar_url.go` 统一把相对路径按账号 HTTP 源或应用 WS 源解析为绝对地址，账号资料、账号池、会话成员、群成员、应用资料与用户资料均复用。
- `GET /jiying/api/connections` 与 `/connect/status`、账号池项补齐账号 `id`；`storeAccountProfile` 按当前账号源解析头像并在上游临时失败时回落到本地资料缓存。控制台会话页新增对方资料条：单聊展示对端头像、昵称/姓名、完整用户 ID（一键复制）、邮箱、会话归属；群聊展示群资料与成员头像/昵称/ID/角色；消息气泡补充发送者角色标签（用户 / 账号本人 / 应用 / 本会话应用）与短 ID。
- 新增 `GET /jiying/api/conversation/profile?conversation_id=`：应用归属群聊通过 `group_conversations.get` + `group_conversations.members.list` 补全群头像与成员；单聊/回退路径从 `conversation.messages.list` 发送者调用 `users.get`（10 分钟成功缓存、30 秒失败负缓存）补全昵称/邮箱/头像并写入 2 分钟资料缓存；`/jiying/api/messages` 应用回退会补全 `sender` 字段并附带 `members`/`peer`，会话合并列表复用资料缓存。控制台会话搜索可按成员昵称/邮箱/用户 ID 匹配。
- 消息方向按归属判断：只有当前登录账号（`connect/status`/`connections` 的账号 `id`）的用户消息、或归属当前会话的应用消息才算发出；群聊中其他应用发言按入站展示。未知归属会话主控在下方选择应用后，文本与 URL 媒体都可临时以应用身份发送，不写入会话归属。
- 媒体身份隔离：`/send/image|file|card|markdown|link|chart` 支持 `identity`/`app_id`/`dry_run` 并复用 `send/unified` 的身份规则；应用身份只能使用公网 URL，拒绝账号上传的临时 `file_id`（`resolveMediaSourceForTarget`）；`/upload` 在 `identity=app` 或应用归属会话下直接拒绝。控制台媒体弹窗展示本次发送身份，账号会话保留本地临时文件上传并携带 `identity=user`/`conversation_id`，应用会话与临时指定应用仅显示 URL 输入。
- 现有 `buildImageMessage`/`resolveMediaContent` 等脚本与旧接口路径保持兼容；新增测试 `core/wave23_identity_profile_test.go` 覆盖相对头像解析、账号会话资源规范化、应用单聊 peer 补全、`users.get` 缓存、应用消息发送者补全与媒体身份/临时应用不落归属。
