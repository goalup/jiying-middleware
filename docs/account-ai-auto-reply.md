# 个人账号 AI 自动回复

本文说明即应中间件的个人账号 AI 自动回复功能（Wave 4）。功能默认关闭，示例邮箱、会话 ID 与用户 ID 均为占位符。

## 设计与边界

个人账号通道只有 HTTP 登录态，没有 WebSocket 或 SSE 事件流。服务在受控轮询器中读取当前账号的 `/api/client/conversations`，仅对发生变化的会话读取 `/api/client/conversations/<id>/messages`，并把已处理序号保存到 BoltDB。首次见到会话只记录水位，不读取历史消息，也不回复历史消息。

个人账号 AI 只使用全局单一模型配置（含已有主备模型降级）与上下文预算；不会读取任何应用的 `AppSystems`、`AppOverrides` 或工具契约，也不向模型下发 `tools`。回复通过 `SendMessageAsUser` 以当前账号快照发送，优先 Markdown，失败时回退纯文本；应用通道和账号通道不会互相回退。

系统提示只由 `AccountAIConfig.Prompt` 与固定安全约束组成，不拼接全局 `AgentConfig.System` 或任何应用提示。历史上下文只从当前账号接口读取；`MaxHistory` 与预算使用全局配置。固定约束提醒模型以账号主人名义回复时不要作出承诺、转账、授权、签署或泄露隐私信息；模型失败、空回复或发送失败只记录状态并推进水位，不会向对方发送错误文本。

## 配置与持久化

配置保存在 `BucketApp` 的 `relay_account_ai_config` 键，运行水位保存在 `relay_account_ai_state` 键。状态按邮箱隔离，不保存消息正文、密码或 token。

| JSON 字段 | 说明 |
| --- | --- |
| `enabled` | 独立启停开关，默认 `false`；保存后同步启动或停止账号轮询器 |
| `mode` | `whitelist`（默认）或 `all_direct` |
| `whitelist` | 规范化的会话 ID，去空去重，最多 200 个 |
| `allow_app_conversations` | 是否允许白名单中的应用会话自测，默认 `false` |
| `prompt` | 账号专用补充提示，最多 4000 字符 |
| `daily_limit_per_conversation` | 每会话每日回复上限，默认 40，范围 1 到 200 |
| `burst_limit_per_minute` | 每会话每分钟回复上限，默认 12，范围 1 到 60 |

环境变量 `JIYING_ACCOUNT_AI_POLL_INTERVAL_SECONDS` 控制轮询间隔（默认 8 秒，范围 3 到 120 秒）；`JIYING_ACCOUNT_AI_APP_COOLDOWN_SECONDS` 控制应用会话回复冷却（默认 60 秒，范围 10 到 600 秒）。账号未登录、通道停用或开关关闭时，轮询不会调用上游服务。

`enabled=true` 保存后立即启动单一轮询循环并先执行一轮检查，重复启用保持单例；`enabled=false` 保存后取消 context、等待轮询退出，取消发生在模型调用或发送前后时不再发送回复。账号通道、应用连接与应用 Agent 继续独立启停。

## 会话过滤与水位

`whitelist` 模式只处理白名单会话；`all_direct` 模式处理所有私聊，群聊仍仅在 `@` 自己时触发。内置助手、未知类型、非文本或非 Markdown 消息、已撤回消息、系统与机器人发送者、以及账号主人自己的消息都会被跳过。

群聊只接受正文包含精确 `{(@user/<selfUserID>)}` 标记的消息，并从提示中剥离该标记；剥离后为空时使用默认提示“有人@了你，请简短回应”。应用会话只有在白名单且开启 `allow_app_conversations` 时才处理，并额外执行冷却与 `reply_to_message_id` 防回环。任何被过滤、限频、失败或发送失败的消息都推进水位，避免重复处理和错误重试风暴；消息读取失败则不推进该会话水位。

全局消息执行并发沿用 `tryAcquireMsgExec` 限制。后台 tick 与手动检查共用同一轮互斥锁，同一轮不会并发执行。账号会话或登录邮箱在一轮中变化时立即中止，避免把状态写入错误账号。

## API

全部新路由需要控制台登录并沿用现有 CSRF 与角色校验：

| 方法与路径 | 最低角色 | 用途 |
| --- | --- | --- |
| `GET /jiying/api/account-ai/config` | `readonly` | 读取配置和轮询状态 |
| `POST /jiying/api/account-ai/config` | `master` | 校验并保存配置，审计不记录提示正文 |
| `GET /jiying/api/account-ai/conversations` | `readonly` | 从当前账号读取可选会话的安全子集 |
| `POST /jiying/api/account-ai/poll` | `ops` | 立即执行一轮检查并返回摘要 |

配置接口的 `whitelist` 表单支持 JSON 数组，或逗号、空格、换行分隔。状态响应只包含运行状态、计数、时间和脱敏后的错误，不包含 token、服务地址或消息正文。
状态新增只读 `model` 字段，表示当前使用的全局单一模型名；`running` 表示账号轮询循环是否实际运行，`active` 仅在开关、账号通道、登录态与轮询循环同时满足时为真。

## 控制台

「接入系统」页新增「个人账号 AI 自动回复」面板。主控可编辑独立开关、回复范围、专用提示、频率上限和可搜索的白名单多选；只读和运营角色只能查看。面板显示“使用模型：<全局模型>（全局单一模型）”与运行/停止/等待登录状态，提供“保存设置”和“立即检查一次”，所有动态内容均经过 HTML 转义。

## 已知限制

当前只处理纯文本和 Markdown 消息；轮询会带来配置间隔以内的延迟；上游消息窗口不足以覆盖水位缺口时只记录警告并推进到已见最新序号；应用会话的自测依赖白名单与冷却配置。多实例部署需要按账号通道职责分片，仅一个副本启用账号自动回复。
