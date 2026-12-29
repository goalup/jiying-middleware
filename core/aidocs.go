// aidocs.go: 公开 AI 接入文档与按 API Key scope 裁剪的接口清单。
package core

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// apiDoc 描述一个可供 AI 调用的控制台接口。Fields 为表单或查询参数名，
// 全部按字符串传输，布尔值使用 "true"/"false"。
type apiDoc struct {
	Method  string
	Path    string
	Summary string
	Scope   string
	Fields  []string
	Notes   string
}

var aiEndpoints = []apiDoc{
	{"GET", "/jiying/api/overview", "总览：连接、账号、应用、功能、定时、任务、插件与就绪状态", "readonly", nil, ""},
	{"GET", "/jiying/api/features", "功能列表（名称、类型、目标、权限、启用状态、应用范围与账号身份授权范围）", "readonly", nil, "apps 控制插件可见应用；user_apps 仅对 identity=user 生效，为空时仅允许默认应用，* 表示全部应用"},
	{"POST", "/jiying/api/feature/toggle", "启用或停用功能", "ops", []string{"name", "enabled"}, `enabled 取 "true"/"false"`},
	{"POST", "/jiying/api/feature/install", "安装 HTTP 功能（转发到外部地址）", "master", []string{"name", "url", "auth_type", "auth_header", "auth_secret", "timeout_seconds", "max_retries"}, "仅主控控制台可安装代码；auth_type 支持 none/bearer/header/hmac_sha256；auth_secret 加密落盘且不返回；timeout_seconds 5-120 默认 60；max_retries 0-3 默认 0；HMAC 签名为 X-Relay-Signature=hex(HMAC-SHA256(secret,timestamp+\".\"+rawBody))，时间戳在 X-Relay-Timestamp"},
	{"POST", "/jiying/api/feature/delete", "删除功能；脚本型功能会同步删除插件文件", "master", []string{"name"}, "破坏性操作，执行前确认；仅主控控制台可执行"},
	{"POST", "/jiying/api/feature/update", "调整功能的权限范围、身份、确认、应用范围、HTTP 鉴权与可靠性配置", "master", []string{"name", "target", "scope", "identity", "confirm", "apps", "user_apps", "reset_apps", "auth_type", "auth_header", "auth_secret", "timeout_seconds", "max_retries"}, "仅主控控制台可执行；仅 http 功能可改 target/auth/timeout/retry；auth_secret 回显空、留空保存保持原值，auth_secret_set 表示已设置；apps 支持 JSON 数组或逗号/空格分隔，* 表示全部应用；手动保存后 apps_locked=true，插件重装/重扫保留；user_apps 仅对 identity=user 生效，为空时仅允许默认应用，* 表示全部应用；reset_apps=true 恢复插件清单声明并解锁"},
	{"POST", "/jiying/api/feature/run", "执行功能并返回输出", "ops", []string{"name", "args"}, "args 为字符串，按功能自行解析；按当前用户权限与会话归属应用校验；审计只记 args 长度"},
	{"GET", "/jiying/api/scripts", "插件列表与清单（title/class/service/apps/description/rules/config_schema）", "readonly", nil, "apps 为插件声明的应用范围；功能上的 apps_locked 表示控制台手动覆盖"},
	{"POST", "/jiying/api/script/get", "读取插件源码与语言", "ops", []string{"name"}, ""},
	{"POST", "/jiying/api/script/test", "隔离试跑插件代码（不保存）", "master", []string{"name", "code", "args"}, "仅主控控制台可执行；在当前表单代码上试跑，不写 scripts 目录、不登记功能、不向真实会话发消息"},
	{"POST", "/jiying/api/script/install", "安装或覆盖插件源码", "master", []string{"name", "code", "confirm"}, "仅主控控制台可安装代码；name 扩展名 .js/.py 决定运行方式；文件头可声明 class/service/apps 与 network，已有手动应用范围不会被覆盖；高风险代码需 confirm=true"},
	{"POST", "/jiying/api/script/delete", "删除插件文件与配置", "master", []string{"name"}, "破坏性操作，执行前确认；仅主控控制台可执行"},
	{"POST", "/jiying/api/script/run", "直接运行插件", "ops", []string{"name", "args"}, "审计只记 args 长度"},
	{"POST", "/jiying/api/script/config", "读取插件配置 schema 与当前值", "ops", []string{"name"}, "secret 字段只返回是否已设置"},
	{"POST", "/jiying/api/script/config/save", "保存插件配置", "ops", []string{"name", "values"}, "values 为 JSON 对象字符串"},
	{"GET", "/jiying/api/crons", "定时任务列表（含下次运行时间与最近结果）", "readonly", nil, "主控返回全部，其他身份只返回本人创建的任务"},
	{"POST", "/jiying/api/cron/add", "新建定时任务", "ops", []string{"name", "cron", "command", "chat_id", "timezone", "timeout_sec", "max_retries", "overlap", "catch_up"}, "command 支持功能 JSON 或系统命令；timezone 为 IANA 时区，timeout_sec 1-3600 默认 120，max_retries 0-5 默认 0，overlap=skip|allow 默认 skip，catch_up=bool 默认 false"},
	{"POST", "/jiying/api/cron/update", "修改并重新调度定时任务", "ops", []string{"id", "name", "cron", "command", "chat_id", "timezone", "timeout_sec", "max_retries", "overlap", "catch_up"}, "字段可选，只更新传入项；非法表达式、时区、数值或命令返回错误且保留原任务"},
	{"POST", "/jiying/api/cron/toggle", "启用或停用定时任务", "ops", []string{"id", "enabled"}, "仅本人任务或主控可操作"},
	{"POST", "/jiying/api/cron/delete", "删除定时任务", "ops", []string{"id"}, "破坏性操作，执行前确认；仅本人任务或主控可操作"},
	{"POST", "/jiying/api/cron/run", "立即执行一次定时任务", "ops", []string{"id"}, "仅本人任务或主控可操作；与定时触发同样落入任务队列并生成 source=cron:<id> 任务"},
	{"GET", "/jiying/api/webhooks", "Webhook 源列表（不含 secret）", "master", nil, "仅主控浏览器会话可查看；secret 不回显"},
	{"POST", "/jiying/api/webhooks", "创建 Webhook 源并返回一次 secret", "master", []string{"name", "target_feature_id", "secret", "max_body_bytes", "rate_limit_per_min", "ip_allowlist"}, "仅主控浏览器会话可创建；创建响应返回一次明文 secret 与签名示例，之后列表/更新/审计均不回显；目标功能必须存在；secret 至少 16 字符，缺省自动生成；max_body_bytes 默认 65536、范围 1-1048576；rate_limit_per_min 默认 60；ip_allowlist 为 IP/CIDR 列表"},
	{"POST", "/jiying/api/webhooks/update", "更新 Webhook 源", "master", []string{"id", "name", "target_feature_id", "secret", "max_body_bytes", "rate_limit_per_min", "ip_allowlist"}, "仅主控浏览器会话可更新；secret 留空或 **** 保持原值，填写新值则重新加密；ip_allowlist 留空清空白名单"},
	{"POST", "/jiying/api/webhooks/delete", "删除 Webhook 源", "master", []string{"id"}, "仅主控浏览器会话可删除；破坏性操作，执行前确认"},
	{"POST", "/jiying/api/webhooks/toggle", "启用或停用 Webhook 源", "master", []string{"id", "enabled"}, "仅主控浏览器会话可操作；停用后对外入口返回 404"},
	{"GET", "/jiying/api/mcp/servers", "外部 MCP 服务配置列表（不含鉴权密钥）", "master", nil, "仅主控浏览器会话可查看；返回 id/name/url/auth_type/auth_header/has_secret/enabled/timeout_seconds"},
	{"POST", "/jiying/api/mcp/servers", "创建或更新外部 MCP 服务", "master", []string{"id", "name", "url", "auth_type", "auth_header", "auth_secret", "clear_secret", "enabled", "timeout_seconds"}, "仅主控浏览器会话可操作；id 留空创建、带 id 更新；url 保存前做 SSRF 与云元数据校验；auth_type 支持 none/bearer/header；auth_secret 加密落盘且列表/审计不回显，更新留空保持原值，传 - 或 clear_secret=true 清除；timeout_seconds 1-60 默认 15"},
	{"POST", "/jiying/api/mcp/servers/delete", "删除外部 MCP 服务", "master", []string{"id"}, "仅主控浏览器会话可操作；破坏性操作，执行前确认"},
	{"POST", "/jiying/api/mcp/servers/test", "测试外部 MCP 服务握手与工具列表", "master", []string{"id"}, "仅主控浏览器会话可操作；返回 protocol_version/server_info/tool_count/tools（最多前 20 个）；总超时不超过配置值且上限 20 秒；错误脱敏"},
	{"GET", "/jiying/api/executions", "执行账本", "readonly", []string{"kind", "name", "status", "limit"}, "kind: cron/feature/task/message"},
	{"GET", "/jiying/api/tasks", "任务队列（含 app_id 应用归属）", "readonly", []string{"status", "feature", "user_id", "limit", "silent"}, "主控返回全部，其他身份只返回本人发起的任务；silent=1 返回最近 50 条 Agent 工具调用（静默任务）"},
	{"POST", "/jiying/api/tasks/cancel", "取消任务", "ops", []string{"id"}, "可取消 queued/retrying/running 任务；running 取消会中断执行上下文且不再重试，仅本人任务或主控可操作并写入审计"},
	{"POST", "/jiying/api/task/retry", "重试任务", "ops", []string{"id"}, "仅本人任务或主控可操作，并写入审计"},
	{"POST", "/jiying/api/task/delete", "删除任务", "ops", []string{"id"}, "仅本人任务或主控可操作，并写入审计"},
	{"GET", "/jiying/api/conversations", "会话列表（个人账号与在线应用合并，含 relay_app_* 归属字段）", "readonly", nil, "账号未登录或查询失败时仍返回应用会话；relay_app_known=false 且 relay_account=true 表示账号会话，relay_app_configured=false 表示创建应用尚未接入；头像/成员头像已解析为绝对 URL，应用会话带缓存到的 peer/members"},
	{"GET", "/jiying/api/messages", "会话消息", "readonly", []string{"conversation_id"}, "账号通道不可用时按会话归属应用回退读取最近 50 条，data.source=app，并补全 sender 头像/昵称/邮箱及 data.members/data.peer"},
	{"GET", "/jiying/api/conversation/capabilities", "会话能力（发送身份与应用归属）", "readonly", []string{"conversation_id"}, "返回 channel/app_id/app_name/app_online/app_known/account/account_email/can_send_as_app/can_send_as_user/reason；能力严格按权威会话归属计算"},
	{"GET", "/jiying/api/conversation/profile", "会话对方资料（单聊对端/群成员头像、昵称、ID）", "readonly", []string{"conversation_id"}, "应用归属会话通过即应 users.get / group_conversations.members.list 补全并缓存；账号归属返回 channel=account，由会话列表 members 提供资料"},
	{"POST", "/jiying/api/send", "发送纯文本（旧接口）", "ops", []string{"conversation_id", "text"}, "建议改用 /send/unified；实际通道由权威会话归属决定，未知归属失败关闭"},
	{"POST", "/jiying/api/send/unified", "统一发送：显式解析身份与消息类型", "ops", []string{"conversation_id", "text", "identity", "reply_to", "dry_run", "app_id"}, "identity 支持 auto/app/user；应用归属仅允许应用身份，账号归属仅允许账号身份，未知归属仅可由主控显式传合法 app_id；dry_run=true 只预演"},
	{"POST", "/jiying/api/send/image", "发送图片", "ops", []string{"conversation_id", "url", "file_id", "caption", "caption_type", "reply_to", "identity", "app_id", "dry_run"}, "url 与 file_id 二选一；身份规则与 send/unified 一致；应用身份不接受账号临时文件 file_id，只能使用公网 URL；未知归属仅主控可显式 app_id 临时发送"},
	{"POST", "/jiying/api/send/file", "发送文件", "ops", []string{"conversation_id", "url", "file_id", "name", "size", "reply_to", "identity", "app_id", "dry_run"}, "url 与 file_id 二选一；size 为字节数；应用身份不接受账号临时文件 file_id，只能使用公网 URL；身份与 app_id 规则同 send/unified"},
	{"POST", "/jiying/api/upload", "上传账号临时文件并获取 file_id", "ops", []string{"name", "content_type", "data_base64", "identity", "conversation_id"}, "也支持 multipart 的 file 字段；最大 20 MB；仅账号身份可用，应用归属会话或 identity=app 会被拒绝，请改用公网 URL"},
	{"POST", "/jiying/api/send/card", "发送卡片", "ops", []string{"conversation_id", "title", "description", "url", "reply_to", "identity", "app_id", "dry_run"}, "身份/app_id/dry_run 规则同 send/unified"},
	{"POST", "/jiying/api/send/markdown", "发送 Markdown", "ops", []string{"conversation_id", "content", "text", "reply_to", "identity", "app_id", "dry_run"}, "content 与 text 等价；身份/app_id/dry_run 规则同 send/unified"},
	{"POST", "/jiying/api/send/link", "发送链接卡片", "ops", []string{"conversation_id", "url", "title", "reply_to", "identity", "app_id", "dry_run"}, "身份/app_id/dry_run 规则同 send/unified"},
	{"POST", "/jiying/api/send/chart", "发送图表", "ops", []string{"conversation_id", "chart_type", "title", "description", "data", "reply_to", "identity", "app_id", "dry_run"}, "data 为 JSON 字符串；身份/app_id/dry_run 规则同 send/unified"},
	{"GET", "/jiying/api/workspace/projects", "工作区列表（个人工作区 + 有权限的团队项目）", "readonly", nil, "需先在控制台登录即应账号；头像已解析为可访问地址；返回 personal_project 与 projects"},
	{"GET", "/jiying/api/workspace/documents", "查看工作区目录与文档树", "readonly", []string{"workspace"}, "workspace 默认 personal；也可传团队项目名称或项目 ID；返回 project、project_url 与 documents（kind=folder/document、document_type=markdown/document、parent_id 等）"},
	{"POST", "/jiying/api/workspace/documents/create", "在工作区新建目录并创建文档（可写入 Markdown 正文）", "ops", []string{"workspace", "title", "folder_path", "parent_id", "document_type", "content", "on_conflict", "dry_run"}, "workspace 默认 personal，也可传项目名称/ID；folder_path 如 周报/2026，缺失目录自动创建（parent_id 与 folder_path 二选一）；document_type 默认 markdown，document 不支持直接写正文；on_conflict=error|return；dry_run=true 只预演；仅新建文档支持写正文（最多 2 MB），返回 document/web_url/project_url/content_written"},
	{"POST", "/jiying/api/workspace/folders/create", "在工作区新建目录", "ops", []string{"workspace", "title", "folder_path", "parent_id"}, "folder_path 是新目录的父级路径（缺失自动创建，如 周报）；parent_id 与 folder_path 二选一；workspace 规则同上"},
	{"GET", "/jiying/api/logs", "读取运行日志", "ops", []string{"tail", "day"}, "tail 最大 2000；day 形如 20261017"},
	{"GET", "/jiying/api/connect/status", "接入状态：应用列表、账号列表与资料、运行时就绪度", "readonly", nil, ""},
	{"GET", "/jiying/api/connect/readiness", "接入就绪度检查", "readonly", nil, ""},
	{"POST", "/jiying/api/connect/app", "配置即应应用（WebSocket 地址等，仅浏览器会话）", "ops", []string{"ws_url", "app_id", "secret"}, "敏感字段用 **** 占位表示不修改；API Key 不能改凭据"},
	{"POST", "/jiying/api/connect/test-app", "测试应用连接（仅浏览器会话）", "ops", []string{"ws_url", "app_id", "secret"}, ""},
	{"POST", "/jiying/api/connect/account", "配置账号（仅浏览器会话）", "ops", []string{"base_url", "email", "password", "code_login"}, ""},
	{"POST", "/jiying/api/connect/test-account", "测试账号连接（仅浏览器会话）", "ops", []string{"base_url", "email", "password"}, ""},
	{"POST", "/jiying/api/connect/account/logout", "退出即应账号（仅浏览器会话）", "ops", nil, ""},
	{"GET", "/jiying/api/connect/account/health", "账号健康快照", "readonly", nil, ""},
	{"POST", "/jiying/api/connect/account/health/check", "立即检查账号健康（仅浏览器会话）", "ops", nil, ""},
	{"POST", "/jiying/api/connect/request-code", "请求邮箱验证码（仅浏览器会话）", "ops", []string{"base_url", "email"}, "base_url 为空时使用该邮箱在账号池中保存的服务地址"},
	{"POST", "/jiying/api/connect/login-code", "使用验证码登录（仅浏览器会话）", "ops", []string{"base_url", "email", "code"}, "base_url 为空时使用该邮箱在账号池中保存的服务地址"},
	{"GET", "/jiying/api/connections", "连接池快照（应用与账号，含昵称与头像）", "readonly", nil, ""},
	{"POST", "/jiying/api/connections/app", "新增或更新连接池应用（仅浏览器会话）", "ops", []string{"app_id", "ws_url", "app_secret"}, "app_secret 传 **** 表示沿用已存密钥"},
	{"POST", "/jiying/api/connections/app/delete", "从连接池删除应用（仅浏览器会话）", "ops", []string{"app_id"}, "破坏性操作，执行前确认"},
	{"POST", "/jiying/api/connections/app/default", "设置默认应用（仅浏览器会话）", "ops", []string{"app_id"}, ""},
	{"POST", "/jiying/api/connections/account/select", "切换当前账号（必要时自动登录，仅浏览器会话）", "ops", []string{"email"}, ""},
	{"POST", "/jiying/api/connections/account/delete", "从连接池删除账号（仅浏览器会话）", "ops", []string{"email"}, "破坏性操作，执行前确认"},
	{"POST", "/jiying/api/connections/account/profile", "刷新当前账号资料（昵称/头像）", "readonly", nil, "幂等刷新，无业务写入"},
	{"GET", "/jiying/api/account-ai/config", "读取个人账号 AI 自动回复配置与轮询状态", "readonly", nil, "默认关闭；status 含只读全局 model/model_configured/running/active，不包含消息正文、token、密钥或服务地址"},
	{"POST", "/jiying/api/account-ai/config", "保存个人账号 AI 自动回复配置（仅浏览器会话）", "master", []string{"enabled", "mode", "whitelist", "allow_app_conversations", "prompt", "daily_limit_per_conversation", "burst_limit_per_minute"}, "enabled 独立启停账号轮询器；白名单模式开启前必须至少选择一个会话；账号仅用全局单一模型、专用 prompt 与固定安全提示，不继承应用提示/覆盖/工具；审计不记录 prompt 正文"},
	{"GET", "/jiying/api/account-ai/conversations", "个人账号 AI 自动回复可选会话（账号接口）", "readonly", nil, "返回安全子集与 eligible/whitelisted/note，不返回消息正文或敏感成员信息"},
	{"POST", "/jiying/api/account-ai/poll", "立即执行一轮个人账号 AI 自动回复检查", "ops", nil, "受 single-flight 保护；未启用或账号未登录返回错误；只处理白名单/群聊@ 的纯账号会话；不启动停用的轮询器"},
	{"POST", "/jiying/api/account-ai/preview", "试写预览个人账号 AI 回复（仅浏览器会话）", "master", []string{"text", "prompt"}, "text 必填且最多 1000 字符；prompt 可选、最多 4000 字符，未保存也可试写；只调用全局模型，不发送、不写水位或配额；失败脱敏；审计只记动作与状态"},
	{"GET", "/jiying/api/apps/profile", "刷新应用资料（名称/头像/描述）", "readonly", []string{"app_id"}, "省略 app_id 时取默认应用；会发起上游调用"},
	{"GET", "/jiying/api/connections/app/matrix", "应用矩阵：功能、角色、会话与定时隔离情况", "ops", nil, "角色明细仅 master 可见"},
	{"POST", "/jiying/api/app-roles", "设置应用级角色覆盖（仅浏览器会话）", "master", []string{"app_id", "user", "role"}, "role: readonly/ops/master；应用必须已接入"},
	{"POST", "/jiying/api/app-roles/delete", "移除应用级角色覆盖（仅浏览器会话）", "master", []string{"app_id", "user"}, ""},
	{"GET", "/jiying/api/roles", "角色列表（控制台 master 返回成员与主人列表，其他角色与 API Key 只返回自身）", "master", nil, "非 master 仅返回 me/me_id；API Key 即使 master 也只返回 me/me_id"},
	{"GET", "/jiying/api/dingtalk/status", "钉钉连接器状态与最近事件", "ops", nil, ""},
	{"GET", "/jiying/api/dingtalk/events", "钉钉事件摘要", "ops", []string{"limit"}, "最多 200 条"},
	{"POST", "/jiying/api/dingtalk/config", "保存钉钉连接器配置并启停（仅浏览器会话）", "master", []string{"enabled", "bin", "auto_push", "push_app_id", "push_conversation_id"}, "认证由本机 dws 持有"},
	{"POST", "/jiying/api/dingtalk/start", "启动钉钉事件订阅（仅浏览器会话）", "master", nil, ""},
	{"POST", "/jiying/api/dingtalk/stop", "停止钉钉事件订阅（仅浏览器会话）", "master", nil, ""},
	{"POST", "/jiying/api/dingtalk/probe", "检查 dws 登录状态（仅浏览器会话）", "master", nil, ""},
	{"POST", "/jiying/api/dingtalk/tool", "调用钉钉工具（排障用）", "master", []string{"name", "args"}, "args 为 JSON 对象；审计只记 args 长度"},
	{"POST", "/jiying/api/roles", "设置用户角色（仅浏览器会话）", "master", []string{"user", "role"}, "role: readonly/ops/master"},
	{"POST", "/jiying/api/roles/delete", "移除角色覆盖（仅浏览器会话）", "master", []string{"user"}, ""},
	{"POST", "/jiying/api/masters", "添加 owner 用户（仅浏览器会话）", "master", []string{"user"}, ""},
	{"POST", "/jiying/api/masters/delete", "移除 owner 用户（仅浏览器会话）", "master", []string{"user"}, ""},
	{"GET", "/jiying/api/audit", "审计日志", "readonly", []string{"limit"}, ""},
	{"GET", "/jiying/api/audit/export", "导出审计日志（仅主控浏览器会话）", "master", []string{"format", "since", "until", "actor", "action", "limit"}, "format 默认 csv，也支持 json；since/until 支持 YYYY-MM-DD 与 RFC3339；最多导出 500 条并取最近 N 条，结果按时间升序；字段脱敏并防 CSV 公式注入"},
	{"GET", "/jiying/api/market", "插件市场列表", "readonly", nil, ""},
	{"GET", "/jiying/api/market/publishers", "受信任插件发布者公钥列表", "master", nil, "公钥用于安装时校验发布者签名"},
	{"POST", "/jiying/api/market/publishers", "登记受信任发布者公钥", "master", []string{"name", "public_key"}, "public_key 为 32 字节 Ed25519 公钥的 Base64；名称登记后不可换键"},
	{"POST", "/jiying/api/market/publishers/delete", "删除受信任发布者公钥", "master", []string{"name"}, "删除后其已上架插件将无法通过签名校验"},
	{"GET", "/jiying/api/market/export", "导出插件包内容", "ops", []string{"name"}, ""},
	{"POST", "/jiying/api/market/install", "从市场安装插件", "master", []string{"name", "force", "confirm"}, "仅主控控制台可安装代码；安装前校验内容摘要与发布者签名；force 只允许降级，不能绕过校验；脚本插件需 confirm=true"},
	{"POST", "/jiying/api/market/publish", "发布插件到市场", "master", []string{"name", "version", "author", "description", "identity", "scope", "kind", "target", "content", "publisher", "signature", "force"}, "仅主控控制台可执行；未指定 publisher 时用本机密钥自动签名；外部发布者需先登记公钥并提供签名"},
	{"POST", "/jiying/api/market/delete", "从市场移除插件", "master", []string{"name"}, "仅主控控制台可执行"},
	{"GET", "/jiying/api/skills", "技能列表", "readonly", nil, ""},
	{"POST", "/jiying/api/skill/get", "读取技能原文与类型", "ops", []string{"name"}, "用于控制台查看与编辑已有技能"},
	{"POST", "/jiying/api/skill/run", "运行技能", "ops", []string{"name", "args"}, "审计只记 args 长度"},
	{"POST", "/jiying/api/skill/install", "安装技能", "master", []string{"name", "code"}, "仅主控控制台可执行"},
	{"POST", "/jiying/api/skill/delete", "删除技能", "master", []string{"name"}, "仅主控控制台可执行"},
	{"POST", "/jiying/api/revision/list", "列出插件或技能的历史版本", "ops", []string{"kind", "name"}, "kind: script/skill；每个文件最多保留 20 个版本"},
	{"POST", "/jiying/api/revision/get", "读取一份历史版本原文", "ops", []string{"kind", "name", "id"}, ""},
	{"POST", "/jiying/api/revision/restore", "恢复历史版本为当前内容", "master", []string{"kind", "name", "id"}, "仅主控控制台可执行；恢复前会把当前内容另存为历史版本"},
	{"GET", "/jiying/api/agent/tools", "AI 工具能力列表", "ops", nil, ""},
	{"GET", "/jiying/api/agent/config", "读取 Agent 模型配置（含 app_systems，密钥仅返回是否已设置）", "master", nil, ""},
	{"POST", "/jiying/api/agent/config", "保存 Agent 模型配置（仅浏览器会话）", "master", []string{"enabled", "base_url", "model", "fallback_models", "system", "temperature", "api_key", "max_turns", "max_history", "max_tools", "max_context_kb"}, "api_key 传 **** 表示不修改；max_context_kb 限制 32-1024，max_tools 限制 1-32"},
	{"POST", "/jiying/api/agent/app-system", "设置或清除单个应用的系统提示（仅浏览器会话）", "master", []string{"app_id", "system"}, "app_id 必填；system 最多 20000 字符，留空删除覆盖并继承全局提示"},
	{"POST", "/jiying/api/agent/app-override", "设置应用级模型/轮次/温度（仅浏览器会话）", "master", []string{"app_id", "model", "max_turns", "temperature"}, "空值恢复继承全局配置"},
	{"POST", "/jiying/api/agent/run", "调用内置 AI 代理", "ops", []string{"prompt", "conversation_id", "reset"}, "需要先在控制台配置模型；按会话归属应用选择系统提示与工具范围；reset=true 清空上下文；审计只记 prompt 长度"},
	{"GET", "/jiying/api/icon", "生成并缓存图标（需 msg 关键词）", "readonly", []string{"msg", "n"}, "n 非空时返回 PNG"},
	{"GET", "/jiying/api/keys", "列出 API Key（仅浏览器会话）", "master", nil, "密钥不能管理自身"},
	{"GET", "/jiying/api/security/2fa", "读取当前账号两步验证状态（仅当前登录浏览器会话可管理本人 2FA）", "readonly", nil, "仅当前登录浏览器会话可管理本人 2FA；不返回密钥、待确认密钥或恢复码哈希"},
	{"POST", "/jiying/api/security/2fa/setup", "生成当前账号两步验证绑定密钥（仅当前登录浏览器会话可管理本人 2FA）", "readonly", []string{"password"}, "仅当前登录浏览器会话可管理本人 2FA；每次重新生成会轮换未启用的待确认密钥"},
	{"POST", "/jiying/api/security/2fa/enable", "确认动态码并启用当前账号两步验证（仅当前登录浏览器会话可管理本人 2FA）", "readonly", []string{"code"}, "仅当前登录浏览器会话可管理本人 2FA；启用响应仅一次返回 10 个恢复码"},
	{"POST", "/jiying/api/security/2fa/disable", "停用当前账号两步验证（仅当前登录浏览器会话可管理本人 2FA）", "readonly", []string{"password", "code"}, "仅当前登录浏览器会话可管理本人 2FA；接受动态码或一次性恢复码，停用后清空记录"},
	{"POST", "/jiying/api/security/2fa/reset", "重置其他账号两步验证（仅主控浏览器会话）", "master", []string{"username", "password", "confirm"}, "仅主控浏览器会话可重置其他账号；需当前主控密码和用户名确认；不能重置当前登录账号；成功后失效目标会话并清除记录"},
	{"POST", "/jiying/api/security/2fa/recovery-codes", "重新生成当前账号恢复码（仅当前登录浏览器会话可管理本人 2FA）", "readonly", []string{"password", "code"}, "仅当前登录浏览器会话可管理本人 2FA；旧恢复码立即失效，响应仅一次返回 10 个新恢复码"},
	{"POST", "/jiying/api/keys", "创建 API Key（仅浏览器会话）", "master", []string{"label", "scope", "expires_days"}, "创建后明文只返回一次"},
	{"POST", "/jiying/api/keys/rotate", "轮换 API Key（仅浏览器会话）", "master", []string{"id", "expires_days"}, "expires_days 留空则沿用旧密钥剩余有效期"},
	{"POST", "/jiying/api/keys/delete", "撤销 API Key（仅浏览器会话）", "master", []string{"id"}, ""},
	{"GET", "/jiying/api/ai/manifest", "AI 能力清单：功能、定时、端点、多应用约定与插件规范", "readonly", nil, ""},
}

func requestBaseURL(c *gin.Context) string {
	scheme := "http"
	if RequestIsHTTPS(c) {
		scheme = "https"
	}
	host := c.Request.Host
	if host == "" {
		host = "127.0.0.1:8080"
	}
	return scheme + "://" + host
}

// normalizeScope 把空值、未知角色与大小写差异统一成只读。
func normalizeScope(scope string) string {
	scope = strings.ToLower(strings.TrimSpace(scope))
	if _, ok := roleRank[scope]; !ok {
		return RoleReadonly
	}
	return scope
}

func scopeRank(scope string) int {
	return roleRank[normalizeScope(scope)]
}

// filterEndpointsByScope 按角色等级裁剪端点；调用方拿不到高于自身 scope 的条目。
func filterEndpointsByScope(items []apiDoc, scope string) []apiDoc {
	allowed := scopeRank(scope)
	out := make([]apiDoc, 0, len(items))
	for _, ep := range items {
		need := roleRank[ep.Scope]
		if need == 0 {
			need = roleRank[RoleReadonly]
		}
		if allowed >= need {
			out = append(out, ep)
		}
	}
	return out
}

// requestPublic 判断是否为匿名公开访问；带有效密钥或会话的请求返回 false。
func requestPublic(c *gin.Context) bool {
	if v, ok := c.Get(ctxAPIKeyScope); ok {
		if scope, ok := v.(string); ok && strings.TrimSpace(scope) != "" {
			return false
		}
	}
	return !CheckCookie(c)
}

// requestScope 解析文档请求方权限：API Key 优先，其次登录会话，最后只读。
func requestScope(c *gin.Context) string {
	if v, ok := c.Get(ctxAPIKeyScope); ok {
		if scope, ok := v.(string); ok && strings.TrimSpace(scope) != "" {
			return normalizeScope(scope)
		}
	}
	if CheckCookie(c) {
		return normalizeScope(UserRole(consoleUser(c)))
	}
	return RoleReadonly
}

// visibleEndpoints 先按权限裁剪；匿名访问只暴露可安全公开的 GET 端点。
func visibleEndpoints(items []apiDoc, scope string, public bool) []apiDoc {
	out := filterEndpointsByScope(items, scope)
	if !public {
		return out
	}
	safe := out[:0]
	for _, ep := range out {
		if ep.Method == http.MethodGet {
			safe = append(safe, ep)
		}
	}
	return safe
}

// optionalAPIKeyAuth 让公开文档也能识别 Bearer；无效密钥仍按 401 拒绝。
func optionalAPIKeyAuth(c *gin.Context) {
	if authenticateAPIKey(c) && c.IsAborted() {
		return
	}
	c.Next()
}

func registerAIDocs() {
	Server.GET("/jiying/ai.txt", optionalAPIKeyAuth, func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Vary", "Authorization, Cookie")
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(buildAIGuide(requestBaseURL(c), requestScope(c), requestPublic(c))))
	})
	Server.GET("/jiying/openapi.json", optionalAPIKeyAuth, func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Vary", "Authorization, Cookie")
		c.JSON(http.StatusOK, buildOpenAPI(requestBaseURL(c), requestScope(c), requestPublic(c)))
	})
	Server.GET("/jiying/api/ai/manifest", optionalAPIKeyAuth, func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Vary", "Authorization, Cookie")
		aiManifest(c)
	})
}

func aiManifest(c *gin.Context) {
	apps := AppPoolSnapshot()
	connected := 0
	for _, a := range apps {
		if a.Online {
			connected++
		}
	}
	scope := requestScope(c)
	public := requestPublic(c)
	plugin := gin.H{
		"extensions": []string{".js 在 JS 运行时执行，.py 在 Python 执行"},
		"manifest":   "文件头注释块，每行 Key: Value；支持 title/class/service/apps/author/version/description/rule/cron/platform/priority/admin/icon/config/network",
		"apps":       "[apps: app-id-1, app-id-2] 声明插件默认应用范围，* 或省略表示全部应用；控制台手动设置后以 apps_locked=true 的记录为准",
		"output":     "功能调用返回 stdout / 返回值；多段结果用 SEND: 前缀可直接回发会话",
		"security":   "插件代码仅主控控制台可安装或修改；Python 插件在独立沙箱中执行并隐藏平台数据目录，[network: false] 额外使用无网络命名空间；发送能力通过一次性 JIYING_SCRIPT_TOKEN 调用仅回环端点",
	}
	if scope == RoleMaster {
		plugin["install"] = "POST /jiying/api/script/install，name 决定类型，code 为完整源码；高风险代码需同时传 confirm=true"
	}
	features := ListFeatureItems()
	cronActor, cronRole := ConsoleActor(c)
	crons := CronCmdsSnapshotFor(cronActor, cronRole)
	if public {
		features = []*Feature{}
		crons = []*CronCmd{}
	}
	jiyingJSON(c, gin.H{
		"name":     "Relay 即应控制台",
		"base_url": requestBaseURL(c),
		"auth": gin.H{
			"header": "Authorization: Bearer <API Key>",
			"note":   "匿名访问只返回只读 GET 文档；在控制台「AI 接入」页创建密钥后按 scope 读取写操作与管理接口。",
		},
		"conventions": gin.H{
			"success":       `{"code":200,"data":...}，部分接口 data 为业务对象或字符串`,
			"error":         `{"code":1,"message":"原因"}`,
			"content_type":  "application/x-www-form-urlencoded；参数一律按字符串传递",
			"bool":          `使用 "true"/"false"`,
			"http_errors":   "401 未认证、403 权限不足、429 触发限流（默认 180 次/分钟/密钥）",
			"before_write":  "先读后写；删除、停用、退出、改角色属于破坏性操作，执行前向用户确认",
			"side_effects":  "发送消息、执行功能、运行插件都会产生真实外部效果",
			"multi_app":     "会话归属决定发送通道、功能可见性、工具契约与系统提示；应用归属只允许应用身份，账号归属只允许账号身份，未知归属失败关闭。仅 send/unified 在主控显式传合法 app_id 时放行未知归属，且不得覆盖已知归属。",
			"app_scope":     "插件可见范围由 apps 控制，为空或 [\"*\"] 表示全部应用；控制台手动保存后 apps_locked=true，重装/重扫保留手动范围；reset_apps=true 恢复插件清单声明。identity=user 功能另受 user_apps 约束：为空仅允许默认应用，[ \"*\" ] 表示全部应用，其余按应用 ID 匹配。",
			"idempotency":   "发送类接口不支持幂等键，重试前先查 /messages",
			"no_simulation": "除 send/unified 的 dry_run=true 外，没有演练模式",
		},
		"runtime": gin.H{
			"role":           scope,
			"public":         public,
			"app_count":      len(apps),
			"app_connected":  connected,
			"account_logged": userLoggedIn(),
			"readiness":      connectionReadiness(),
			"uptime_seconds": JiyingUptimeSeconds(),
			"instance":       instanceSnapshot(),
		},
		"features":  features,
		"crons":     crons,
		"endpoints": visibleEndpoints(aiEndpoints, scope, public),
		"cron": gin.H{
			"format":      "5 段（分 时 日 月 周）或 6 段（秒 分 时 日 月 周），支持 @daily 等描述符",
			"examples":    []string{"*/30 * * * * * 每 30 秒", "0 */5 * * * * 每 5 分钟", "0 0 9 * * 1-5 工作日 9 点", "0 0 18 * * * 每天 18 点"},
			"command":     `{"type":"feature","feature":"状态","args":"","conversation_id":"<可选>"}`,
			"chat_id":     "可选，指定结果回发的会话 ID",
			"timezone":    "可选 IANA 时区（如 Asia/Shanghai）；留空使用服务本地时区",
			"timeout_sec": "任务执行超时秒数，1-3600，默认 120",
			"max_retries": "失败后由任务队列自动重试次数，0-5，默认 0",
			"overlap":     "skip（默认，同 cron 已有 queued/running/retrying 任务时跳过）或 allow",
			"catch_up":    "bool，默认 false；启动/加载时若最近一次计划已过且尚未运行，仅补跑 1 次",
			"status":      "列表与更新响应提供 next_run_at、last_run_at、last_status、last_error",
		},
		"plugin": plugin,
		"links": gin.H{
			"guide":   requestBaseURL(c) + "/jiying/ai.txt",
			"openapi": requestBaseURL(c) + "/jiying/openapi.json",
		},
	})
}

var aiSessionOnly = map[string]bool{
	"GET /jiying/api/keys":                          true,
	"GET /jiying/api/audit/export":                  true,
	"POST /jiying/api/keys":                         true,
	"POST /jiying/api/keys/rotate":                  true,
	"POST /jiying/api/keys/delete":                  true,
	"GET /jiying/api/security/2fa":                  true,
	"POST /jiying/api/security/2fa/setup":           true,
	"POST /jiying/api/security/2fa/enable":          true,
	"POST /jiying/api/security/2fa/disable":         true,
	"POST /jiying/api/security/2fa/reset":           true,
	"POST /jiying/api/security/2fa/recovery-codes":  true,
	"POST /jiying/api/masters":                      true,
	"POST /jiying/api/masters/delete":               true,
	"POST /jiying/api/roles":                        true,
	"POST /jiying/api/roles/delete":                 true,
	"POST /jiying/api/app-roles":                    true,
	"POST /jiying/api/app-roles/delete":             true,
	"POST /jiying/api/connect/app":                  true,
	"POST /jiying/api/connect/test-app":             true,
	"POST /jiying/api/connect/account":              true,
	"POST /jiying/api/connect/test-account":         true,
	"POST /jiying/api/connect/account/logout":       true,
	"POST /jiying/api/connect/account/health/check": true,
	"POST /jiying/api/connect/request-code":         true,
	"POST /jiying/api/connect/login-code":           true,
	"POST /jiying/api/connections/app":              true,
	"POST /jiying/api/connections/app/delete":       true,
	"POST /jiying/api/connections/app/default":      true,
	"POST /jiying/api/connections/account/select":   true,
	"POST /jiying/api/connections/account/delete":   true,
	"POST /jiying/api/agent/config":                 true,
	"POST /jiying/api/agent/app-system":             true,
	"POST /jiying/api/agent/app-override":           true,
	"POST /jiying/api/account-ai/config":            true,
	"POST /jiying/api/account-ai/preview":           true,
	"POST /jiying/api/dingtalk/config":              true,
	"POST /jiying/api/dingtalk/start":               true,
	"POST /jiying/api/dingtalk/stop":                true,
	"POST /jiying/api/dingtalk/probe":               true,
	"POST /jiying/api/feature/install":              true,
	"POST /jiying/api/feature/update":               true,
	"POST /jiying/api/feature/delete":               true,
	"GET /jiying/api/mcp/servers":                   true,
	"POST /jiying/api/mcp/servers":                  true,
	"POST /jiying/api/mcp/servers/delete":           true,
	"POST /jiying/api/mcp/servers/test":             true,
	"POST /jiying/api/script/test":                  true,
	"POST /jiying/api/script/install":               true,
	"POST /jiying/api/script/delete":                true,
	"POST /jiying/api/skill/install":                true,
	"POST /jiying/api/skill/delete":                 true,
	"POST /jiying/api/revision/restore":             true,
	"POST /jiying/api/market/install":               true,
	"POST /jiying/api/market/delete":                true,
	"POST /jiying/api/market/publish":               true,
}

// fieldExample 为常见参数给出可直接替换的示例值，避免文档里只有类型没有形状。
func fieldExample(name string) string {
	switch name {
	case "id", "file_id", "message_id", "reply_to":
		return "abc123"
	case "conversation_id":
		return "conv_abc123"
	case "app_id":
		return "app_abc123"
	case "app_secret", "api_key":
		return "****"
	case "apps":
		return `["app-id-1","app-id-2"]`
	case "reset_apps", "confirm", "dry_run":
		return "false"
	case "enabled":
		return "true"
	case "identity":
		return "auto"
	case "url":
		return "https://example.com/file.png"
	case "name", "label":
		return "巡检机器人"
	case "title":
		return "运行结果"
	case "content", "text", "code", "system", "prompt":
		return "示例内容"
	case "data_base64", "content_base64":
		return "aGVsbG8="
	case "content_type":
		return "text/plain"
	case "scope":
		return "ops"
	case "expires_days":
		return "30"
	case "data":
		return `{"labels":["一月","二月"],"values":[12,18]}`
	case "values":
		return `{"token":"****"}`
	case "fallback_models":
		return "model-a,model-b"
	case "max_turns":
		return "8"
	case "max_history":
		return "20"
	case "msg":
		return "状态"
	case "tail", "day":
		return "200"
	case "cron":
		return "0 */30 * * * *"
	case "args":
		return ""
	default:
		return "<" + name + ">"
	}
}

// openAPIResponse 返回统一的成功响应结构，业务错误仍以 HTTP 200 + code=1 返回。
func openAPIResponse() gin.H {
	return gin.H{
		"description": "统一响应；code=200 表示成功，code=1 表示业务失败",
		"content": gin.H{
			"application/json": gin.H{
				"schema": gin.H{
					"type":     "object",
					"required": []string{"code"},
					"properties": gin.H{
						"ok":       gin.H{"type": "boolean"},
						"code":     gin.H{"type": "integer", "example": 200},
						"message":  gin.H{"type": "string"},
						"trace_id": gin.H{"type": "string"},
						"data":     gin.H{},
					},
				},
				"example": gin.H{"ok": true, "code": 200, "message": "", "data": gin.H{}},
			},
		},
	}
}

func buildOpenAPI(base, scope string, public bool) gin.H {
	scope = normalizeScope(scope)
	paths := gin.H{}
	for _, ep := range visibleEndpoints(aiEndpoints, scope, public) {
		path := ep.Path
		security := []gin.H{{"bearerAuth": []string{}}}
		if aiSessionOnly[ep.Method+" "+path] {
			security = []gin.H{{"cookieAuth": []string{}}}
		}
		op := gin.H{
			"summary":         ep.Summary,
			"tags":            []string{strings.Split(strings.TrimPrefix(path, "/jiying/api/"), "/")[0]},
			"security":        security,
			"x-required-role": ep.Scope,
			"responses": gin.H{
				"200": openAPIResponse(),
				"401": gin.H{"description": "未登录、密钥无效或已过期"},
				"403": gin.H{"description": "角色不足，或密钥无权访问该接口"},
				"429": gin.H{"description": "API Key 请求超过每分钟 180 次"},
			},
		}
		if ep.Notes != "" {
			op["description"] = ep.Notes + "。所需角色：" + ep.Scope
		} else {
			op["description"] = "所需角色：" + ep.Scope
		}
		if aiSessionOnly[ep.Method+" "+path] {
			op["description"] = op["description"].(string) + "。仅限浏览器会话，不支持 API Key。"
		}
		if ep.Method == "GET" {
			if len(ep.Fields) > 0 {
				params := make([]gin.H, 0, len(ep.Fields))
				for _, f := range ep.Fields {
					params = append(params, gin.H{"name": f, "in": "query", "schema": gin.H{"type": "string"}})
				}
				op["parameters"] = params
			}
		} else {
			props := gin.H{}
			example := gin.H{}
			for _, f := range ep.Fields {
				props[f] = gin.H{"type": "string"}
				example[f] = fieldExample(f)
			}
			op["requestBody"] = gin.H{
				"required": true,
				"content": gin.H{
					"application/x-www-form-urlencoded": gin.H{
						"schema":  gin.H{"type": "object", "properties": props},
						"example": example,
					},
				},
			}
		}
		if _, ok := paths[path]; !ok {
			paths[path] = gin.H{}
		}
		paths[path].(gin.H)[strings.ToLower(ep.Method)] = op
	}
	infoDescription := "控制台 REST 接口。统一响应 {code:200,data}；认证使用 Authorization: Bearer <API Key>。文档按请求方权限裁剪。" + base
	if scope == RoleReadonly {
		if public {
			infoDescription = "只读公开版：仅包含只读 GET 端点。写操作与管理能力需在控制台「AI 接入」创建密钥后读取。统一响应 {code:200,data}；认证使用 Authorization: Bearer <API Key>。" + base
		} else {
			infoDescription = "只读版：仅包含 readonly 端点。写操作需使用 ops 及以上密钥。统一响应 {code:200,data}；认证使用 Authorization: Bearer <API Key>。" + base
		}
	}
	return gin.H{
		"openapi": "3.0.3",
		"info": gin.H{
			"title":       "Relay 即应控制台 API",
			"version":     "1.0.0",
			"description": infoDescription,
		},
		"servers": []gin.H{{"url": base}},
		"components": gin.H{
			"securitySchemes": gin.H{
				"bearerAuth": gin.H{"type": "http", "scheme": "bearer", "bearerFormat": "jy_xxx"},
				"cookieAuth": gin.H{"type": "apiKey", "in": "cookie", "name": "jiying_session"},
			},
		},
		"paths": paths,
	}
}

func buildAIGuide(base, scope string, public bool) string {
	scope = normalizeScope(scope)
	ops := scopeRank(scope) >= roleRank[RoleOps]
	master := scope == RoleMaster
	var b strings.Builder
	b.WriteString("Relay 即应控制台 API 接入说明\n")
	b.WriteString("Base URL: " + base + "\n")
	b.WriteString("OpenAPI: " + base + "/jiying/openapi.json\n\n")
	b.WriteString(`一、认证
在控制台「AI 接入」页创建 API Key，然后每个请求带上：
  Authorization: Bearer jy_xxxxxxxx
密钥权限分为 readonly / ops / master，分别对应只读、日常操作与角色管理。
密钥只在创建时显示一次。密钥、权限表、连接凭据、Agent / 账号 AI / 钉钉写配置仅浏览器会话可改；API Key 不能自我复制或改控制面。
`)
	if public {
		b.WriteString("当前为只读公开文档，只包含只读 GET 端点。写操作、管理能力与完整清单需要 API Key。\n\n")
	} else if !ops {
		b.WriteString("当前为只读文档，只包含 readonly 端点。写操作需要 ops 及以上密钥。\n\n")
	} else if master {
		b.WriteString("当前为 master 文档，包含只读、日常操作与管理接口。\n\n")
	} else {
		b.WriteString("当前为 ops 文档，包含只读与日常操作接口。\n\n")
	}
	b.WriteString(`二、响应约定
- 成功：{"code":200,"data":...}
- 业务失败：{"code":1,"message":"原因"}
- HTTP 失败：401 未认证、403 权限不足、429 请求过于频繁（每把钥匙 180 次/分钟）
`)
	if !public {
		b.WriteString(`- 写接口使用 application/x-www-form-urlencoded，所有参数按字符串传递
- 先读后写；删除、停用、退出、改角色前必须先向用户确认
- 发送消息、执行功能、运行插件都会产生真实外部效果
`)
	}
	b.WriteString(`
审计导出（仅主控浏览器会话）：GET /jiying/api/audit/export?format=csv|json&since=YYYY-MM-DD&until=YYYY-MM-DD&actor=xxx&action=xxx&limit=N；结果已脱敏并防 CSV 公式注入，最多 500 条。

三、读懂系统
1. GET /jiying/api/ai/manifest：当前权限、就绪度、多应用约定、端点清单与插件规范
2. GET /jiying/api/overview：连接、账号、应用、任务与运行状态
3. GET /jiying/api/features：功能名称、启用状态、应用范围与应用锁定状态
4. GET /jiying/api/scripts：插件清单、分类、服务分组、应用白名单、说明、规则与 config_schema
5. GET /jiying/api/connect/status：应用是否连接、账号是否登录
6. GET /jiying/api/conversations：账号与在线应用会话合并列表，含 relay_app_id/name/online/known
7. GET /jiying/api/conversation/capabilities：指定会话能否以应用或账号身份发送
8. GET /jiying/api/tasks：任务队列；GET /jiying/api/executions：执行账本

四、多应用与会话归属
- 发送、功能执行、Agent 工具与媒体读取都按权威会话归属选择通道、权限与提示
- 应用归属会话只允许应用身份，账号归属会话只允许账号身份，未知归属失败关闭；已知归属始终优先于历史账号标记
- identity=auto 只在应用归属且应用在线时使用应用身份，账号归属时使用账号身份；显式 user/app 不得越过会话归属
- 仅主控可通过 send/unified 的 app_id 为未知归属会话显式指定已接入应用；跨应用 app_id 与账号归属会话一律拒绝
- 账号未登录或账号看不到会话时，消息接口按归属应用回退，响应 data.source=app
- 功能 apps 为空或 ["*"] 表示全部应用；手工保存后 apps_locked=true，插件重装/重扫保留；传 reset_apps=true 恢复插件清单
- identity=user 功能还必须在 user_apps 中授权当前应用；user_apps 为空时仅默认应用，* 表示全部应用
- Agent 的 app_systems 按应用覆盖系统提示；system 留空即恢复全局提示

五、常用流程
- 查看连接：GET /jiying/api/connect/status
- 查看会话：GET /jiying/api/conversations，再用 /conversation/capabilities 判断发送身份；对方资料用 /conversation/profile?conversation_id=<id>
- 读取消息：GET /jiying/api/messages?conversation_id=<id>（应用回退会补全 sender 头像/昵称与 peer）
- 查看任务：GET /jiying/api/tasks
- 查看执行结果：GET /jiying/api/executions?limit=50
`)
	if ops {
		b.WriteString(`- 执行功能：POST /jiying/api/feature/run  name,args
- 上传账号临时文件：POST /jiying/api/upload  name,content_type,data_base64（或 multipart file），最大 20 MB；仅账号归属会话可用，应用身份请使用公网 URL
- 发送文件：POST /jiying/api/send/file  conversation_id,file_id,name,size（或 url；应用身份只能用 url）
- 预演发送：POST /jiying/api/send/unified  conversation_id,text,dry_run=true
- 正式发送：同上去掉 dry_run；身份不确定时先 dry_run
- 排障：GET /jiying/api/logs?tail=200&day=YYYYMMDD
`)
	}
	if master {
		b.WriteString(`- 安装/修改代码（仅主控控制台）：POST /jiying/api/script/install、/feature/install、/feature/update、/feature/delete、/market/install、/market/publish、/market/delete、/skill/install、/skill/delete
- 调整范围：POST /jiying/api/feature/update  name,apps（JSON 数组）或 reset_apps=true；账号身份授权用 user_apps
- HTTP 功能鉴权：POST /jiying/api/feature/install 或 /feature/update 支持 auth_type=none|bearer|header|hmac_sha256、auth_header、auth_secret、timeout_seconds=5..120、max_retries=0..3
- HTTP 功能密钥只写不读：auth_secret 加密保存，列表返回 auth_secret_set；更新留空保持原值；HMAC 签名内容为 timestamp + "." + 原始 JSON 请求体
- Webhook 源管理（仅主控浏览器会话）：GET /jiying/api/webhooks、POST /jiying/api/webhooks、/webhooks/update、/webhooks/delete、/webhooks/toggle；secret 加密落盘，创建时返回一次明文，列表与审计不回显
- 入站入口：POST /webhook/{source_id}，无需 Cookie/API Key；校验 IP 白名单、body 上限、X-Relay-Timestamp（±300s）、X-Relay-Nonce（8-128 字符，10 分钟内同源重放拒绝）、X-Relay-Signature=hex(HMAC-SHA256(secret, timestamp+"."+nonce+"."+rawBody))；超限触发源级每分钟固定窗口限流并返回 429 + Retry-After，成功返回 202 {task_id,status:"queued"}
- 触发后经统一任务队列执行目标功能：原始 body 同步传给 args，JS 全局 webhookBody，Python 环境变量 JIYING_WEBHOOK_BODY（超长截断到 16384 字节）；审计 webhook.trigger 只记 source_id/task_id/状态码/大小，不记 body 或 secret
- Agent 配置读取：GET /jiying/api/agent/config；写入仅浏览器会话
- API Key 管理（仅浏览器会话）：/jiying/api/keys、/keys/rotate、/keys/delete
- 权限 / 连接凭据 / 账号 AI 配置 / 钉钉启停仅浏览器会话；GET /roles 的成员列表仅控制台 master
`)
	}
	b.WriteString(`
六、插件
- 支持 .js（JS 运行时）与 .py（Python）
- 文件头注释块声明元数据，每行 Key: Value，常用：Title、Class、Service、Apps、Description、Author、Version、Rule、Cron、Priority、Admin、Icon、Config、Network
- Apps 声明默认应用范围，例如 [apps: app-id-1, app-id-2]；* 或省略表示全部应用
- 控制台手动设置应用范围后写入 apps_locked=true，重装或重扫保留；需要回到清单声明时传 reset_apps=true
- Config 声明可配置项，控制台会生成表单；密钥字段不会回显
- Network 默认允许；[network: false] 的 Python 插件在无网络命名空间中执行，看不到外部地址
`)
	if ops {
		b.WriteString(`- 调试：POST /jiying/api/script/run  name,args；配置：/script/config、/script/config/save
`)
	}
	if master {
		b.WriteString(`- 安装：POST /jiying/api/script/install  name,code；高风险代码需同时传 confirm=true（仅主控控制台）
`)
	}
	b.WriteString(`- 插件在独立工作目录执行，只读插件副本通过 JIYING_PLUGIN_DIR 暴露；不再注入控制台账号凭据
- Python 发送能力：一次性 JIYING_SCRIPT_TOKEN 只能向本次会话调用 POST /internal/script/send，支持 text/markdown/image/file，执行结束即失效
- 只安装可信来源；上述隔离不等同于容器或 seccomp 沙箱

七、定时任务
- 查看列表：GET /jiying/api/crons
`)
	if ops {
		b.WriteString(`表达式支持 5 段（分 时 日 月 周）或 6 段（秒 分 时 日 月 周），也支持 @daily 等描述符；时区用 timezone 指定 IANA 名称（留空为服务本地时区）。
示例：
  */30 * * * * *   每 30 秒
  0 */5 * * * *    每 5 分钟
  0 0 9 * * 1-5    工作日 9 点
command 推荐写成功能 JSON：
  {"type":"feature","feature":"状态","args":"","conversation_id":"<可选>"}
chat_id 可选，用于把结果发回指定会话。
可选可靠性参数：timeout_sec（1-3600，默认 120）、max_retries（0-5，默认 0）、overlap（skip|allow，默认 skip）、catch_up（默认 false，仅补最近 1 次）。
定时触发和手动运行都统一进入任务队列，生成 source=cron:<id> 的任务，由队列负责超时、取消与重试；同 cron 已有排队/执行中任务时 overlap=skip 会跳过并写审计 cron.overlap_skip。
新建后默认启用；调整用 /cron/update，停用、删除、立即执行分别用 /cron/toggle、/cron/delete、/cron/run。
非主控身份只能查看和操作自己创建的任务。
`)
	}
	b.WriteString(`
八、Webhook 接入
- 管理入口仅主控浏览器会话；入站入口为 POST /webhook/{source_id}，不接受 GET 或其他方法（405）
- 请求头：X-Relay-Timestamp（Unix 秒，允许 ±300s）、X-Relay-Nonce（8-128 位安全字符，10 分钟内同源不可重放）、X-Relay-Signature
- 签名原文：timestamp + "." + nonce + "." + 原始请求体；结果为 hex(HMAC-SHA256(secret, 原文))
- 成功返回 202 {"task_id":"...","status":"queued"}；任务走统一队列，可由 /jiying/api/tasks 查询取消/重试
- 目标功能可按需读取 args、JS webhookBody 或 Python JIYING_WEBHOOK_BODY；原始 body 超过 16384 字节时下游只拿到截断内容

九、MCP 接入
- 端点：POST /mcp；认证头：Authorization: Bearer <API Key>（或浏览器登录 Cookie）
- Streamable HTTP JSON 响应模式；不支持 GET/DELETE 长连接（405 + Allow: POST）
- 支持方法：initialize、ping、tools/list、tools/call、notifications/initialized、notifications/cancelled
- readonly 可 initialize / tools/list；tools/call 需要 ops/master 权限
- 工具来自已启用且当前身份有权限的功能；执行继续走 Relay 任务队列并写 mcp.tool 审计
`)
	b.WriteString("```bash\n")
	b.WriteString("# 初始化\n")
	b.WriteString("curl -sS https://relay.example.com/mcp \\\n")
	b.WriteString("  -H 'Authorization: Bearer jy_xxx' \\\n")
	b.WriteString("  -H 'Content-Type: application/json' \\\n")
	b.WriteString("  -d '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-03-26\"}}'\n\n")
	b.WriteString("# 列出工具\n")
	b.WriteString("curl -sS https://relay.example.com/mcp \\\n")
	b.WriteString("  -H 'Authorization: Bearer jy_xxx' \\\n")
	b.WriteString("  -H 'Content-Type: application/json' \\\n")
	b.WriteString("  -d '{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}'\n")
	b.WriteString("```\n\n")
	b.WriteString("Claude Desktop / Cursor 配置示例：\n\n")
	b.WriteString("```json\n")
	b.WriteString("{\n")
	b.WriteString("  \"mcpServers\": {\n")
	b.WriteString("    \"relay\": {\n")
	b.WriteString("      \"url\": \"https://relay.example.com/mcp\",\n")
	b.WriteString("      \"headers\": {\"Authorization\": \"Bearer jy_xxx\"}\n")
	b.WriteString("    }\n")
	b.WriteString("  }\n")
	b.WriteString("}\n")
	b.WriteString("```\n\n")
	b.WriteString("MCP Client（外部工具，仅主控浏览器会话管理）：\n")
	b.WriteString("- GET /jiying/api/mcp/servers：列出外部 MCP 服务配置，返回 id/name/url/auth_type/auth_header/has_secret/enabled/timeout_seconds，不返回鉴权密钥\n")
	b.WriteString("- POST /jiying/api/mcp/servers：创建（id 留空）或更新（带 id）外部 MCP 服务；url 保存前校验 SSRF 与云元数据，auth_type=none|bearer|header，auth_secret 以 enc:v1: 密文落盘且不回显，更新留空保持原值，传 - 或 clear_secret=true 清除，timeout_seconds=1..60 默认 15\n")
	b.WriteString("- POST /jiying/api/mcp/servers/delete：删除服务，写 mcp.server.delete 审计\n")
	b.WriteString("- POST /jiying/api/mcp/servers/test：执行 initialize + tools/list 握手，返回 protocol_version/server_info/tool_count 与前 20 个工具摘要，错误响应脱敏；总超时不超过配置值且上限 20 秒\n")
	b.WriteString("- 外部工具只在 buildAgentToolsForApp 中对主控用户（privilegedUser）动态发现并暴露，普通用户零感知；工具名 mcp_<serverID前6位>_<sha1(原工具名)前8位> 稳定且不超过 64 字符，描述带 [外部 MCP: 服务名]，参数 schema 直接采用远端 inputSchema\n")
	b.WriteString("- runAgentTool 执行前再次校验主控权限、服务存在与启用；结果经脱敏与 12 KiB 截断，写 mcp.client.call 审计（不落密钥或原始敏感参数）；外部工具不会暴露到 Relay 自身 /mcp Server\n")
	b.WriteString("- 出站协议使用 Streamable HTTP JSON 响应模式，initialize 默认 2025-03-26 并发送 notifications/initialized；tools/list 支持 nextCursor 分页，最多 20 页与 200 个工具；tools/call 的 arguments 必须是 JSON 对象，isError=true 返回 FAILED；单响应上限 2 MiB；所有请求经安全客户端防 SSRF/DNS 重绑定并拒绝重定向到非法目标\n")
	b.WriteString(`
十、工作区与周报文档（个人工作区 + 团队项目）
- 先查看工作区：GET /jiying/api/workspace/projects（personal_project 是个人工作区，projects 是团队项目）
- 查看目录与文档：GET /jiying/api/workspace/documents?workspace=personal（或传项目名称/ID）
- 新建文档/周报：POST /jiying/api/workspace/documents/create，字段 form-urlencoded：workspace、title、folder_path、content、document_type=markdown、dry_run、on_conflict
  示例：workspace=personal&folder_path=周报/2026&title=2026-W53 周报&content=...；缺失目录会自动创建，返回 data.document.id 与 data.web_url
- 新建目录：POST /jiying/api/workspace/folders/create，字段 workspace、title、folder_path（父级路径）
- 建议流程：先 GET 工作区，再 dry_run=true 预演；确认目录与标题无冲突后正式创建；默认 on_conflict=error 不会覆盖已有文档；返回的 web_url 可直接发给用户
- 仅新建 Markdown 文档时支持写入正文；已有文档不会被本接口修改；富文本文档（document_type=document）仅创建空文档，正文需在即应客户端编辑
`)
	b.WriteString(`
十一、安全边界
- 不要尝试读取或转储密钥、密码、Cookie
- 不要绕过权限；403 表示当前 scope 不足，或该写操作仅限浏览器会话
`)
	b.WriteString("登录两步验证（仅浏览器会话）：启用 2FA 后，POST /login 密码通过时返回 {\"code\":200,\"data\":{\"two_factor_required\":true}} 且不建立会话；随后向 POST /login/2fa 提交 code（6 位动态码或一次性恢复码）完成登录。每个恢复码只能使用一次；管理当前账号 2FA 的 /jiying/api/security/2fa* 接口只接受当前登录浏览器会话，不接受 API Key。主控可在浏览器会话调用 POST /jiying/api/security/2fa/reset 重置其他账号；离线运维可用 jymw -reset-2fa <username>（需停服）。\n")
	if !public {
		b.WriteString("- 不要在未确认时批量发送、删除或停用\n- 日志与审计只读，修改类操作都会记录操作者\n- agent.run / feature.run / script.run / skill.run / dingtalk.tool 的审计只记参数长度，不保存 prompt 或 args 正文\n")
	}
	return b.String()
}
