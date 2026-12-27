# 生产部署

本文覆盖单实例生产部署、反向代理、备份恢复、告警与多实例边界。二进制部署的资源目录默认是可执行文件所在目录，数据目录默认与资源目录相同；Docker 镜像使用资源目录 `/app`、数据目录 `/data`。

即应服务端自身的部署、客户端分发与模型接入，请参考官方文档：https://jiying.docs.baizhi.cloud/

## 1. 二进制部署

```bash
# 编译
make build

# 核对构建信息
./dist/jymw -version

# 准备资源目录
sudo install -d -o jiying -g jiying /opt/jiying /var/lib/jiying
sudo install -m 0755 dist/jymw /opt/jiying/jymw
sudo cp -R views2-patch/assets /opt/jiying/views2
```

`/etc/jiying/jiying.env`：

```bash
JIYING_RES=/opt/jiying
JIYING_DATA=/var/lib/jiying
JIYING_PORT=8080
JIYING_BIND=127.0.0.1
JIYING_TRUSTED_PROXIES=127.0.0.1,::1
JIYING_METRICS_TOKEN=<随机长令牌>
JIYING_WS_URL=wss://jiying.example.com/api/app/ws
JIYING_APP_ID=<应用ID>
JIYING_APP_SECRET=<应用连接密钥>
TZ=Asia/Shanghai
```

```bash
# 安装 systemd 单元
sudo install -m 0644 deploy/jiying.service /etc/systemd/system/jiying.service
sudo systemctl daemon-reload
sudo systemctl enable --now jiying
sudo systemctl status jiying
```

`JIYING_RES` 必须包含 `views2/`，否则控制台静态资源 404。日志写入 `<JIYING_DATA>/logs/YYYYMMDD.log`。

## 2. Docker 部署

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

镜像内已安装 `python3`、`util-linux`（`prlimit`、`unshare`）和 CA 证书。Python 插件的 `[network: false]` 依赖内核允许非特权用户命名空间；受限内核上该插件会直接执行失败，属于安全兜底。镜像已将 `JIYING_BIND` 设为 `0.0.0.0`，对外暴露范围由 `docker run -p` 控制，示例只绑定本机回环。

## 3. 反向代理

使用 `deploy/nginx.conf`，替换域名与证书路径。关键点：

- 关闭 `proxy_buffering`，控制台状态推送才能实时到达。
- `client_max_body_size` 至少 32m，媒体上传与插件包会超过默认 1m。
- `/webhook/` 是公开入口，无需登录。入站签名 Webhook 的正文上限最高为 1 MiB；nginx 需保留 `Host`、`X-Forwarded-For` 与 `X-Forwarded-Proto`，并建议为 `location /webhook/` 单独设置 `client_max_body_size 1m`，让超限请求在代理层直接返回 413，避免被 32m 控制台上限放大。
- Webhook 的 `ip_allowlist` 校验 TCP 直连对端地址，按 `RemoteAddr` 判断且不采信 `X-Forwarded-For`。经同机 nginx 访问时，对端始终是回环代理，白名单不能按外部客户端 IP 区分来源；需要按真实客户端 IP 过滤时，应让 nginx 或上游负载均衡器完成访问控制，或把只接受该 nginx 的 `127.0.0.1`/`::1` 写入白名单并依赖 TLS 入口鉴权。若客户端直连服务端口，则按真实来源 IP 校验，8080 不得暴露到公网。
- 监听地址由 `JIYING_BIND` > `http.bind` > 默认 `127.0.0.1` 决定，端口由 `JIYING_PORT` > `http.port` > 默认 `8080` 决定。二进制部署默认只监听本机回环，容器内由镜像设置 `JIYING_BIND=0.0.0.0`。
- `deploy/nginx.conf` 对外提供 80（仅跳转到 HTTPS）与 443，并通过 `proxy_pass http://127.0.0.1:8080` 访问同机进程；8080 不要直接暴露到公网。
- 反转代理必须把来源地址写进 `X-Forwarded-For`；只有来自 `http.trusted_proxies`（或 `JIYING_TRUSTED_PROXIES`，默认 `127.0.0.1,::1`）的转发头会被采信，用于客户端 IP、限流键与 HTTPS 判定。
- `/healthz` 保持匿名；`/readyz` 与 `/metrics` 默认需要 `Authorization: Bearer <JIYING_METRICS_TOKEN>`。公网 nginx 入口已拒绝这两个路径，内网采集器直接访问本机端口并携带令牌。若必须沿用匿名采集，显式配置 `metrics.allow_anonymous: true`。
- `deploy/nginx.conf` 已开启 gzip（级别 5，最小 1024 字节）并只压缩文本类响应，`text/event-stream` 不列入压缩类型；浏览器实际访问的根路径 `/`、`/login.html`、`/relay.js`、`/relay.css`、`/login.js`、`/theme.js` 使用 `Cache-Control: no-cache`，兼容入口 `/assets/login.html`、`/assets/relay.js`、`/assets/relay.css`、`/assets/login.js`、`/assets/theme.js` 同样保持 `no-cache`，以配合 ETag/Last-Modified 协商缓存；根路径 `/vendor/`、`/assets/vendor/` 与图片、字体等静态资源使用 `public, max-age=86400`，HTML 与 API 不加长缓存。

Webhook 源配置在控制台「运行 → Webhook」中维护，仅主控浏览器会话可管理。控制台给出的回调地址是 `<公网入口>/webhook/<source_id>`；外部系统使用创建时返回一次的 secret 计算 `hex(HMAC-SHA256(secret, timestamp + "." + nonce + "." + rawBody))`。请求必须携带 `X-Relay-Timestamp`、`X-Relay-Nonce` 与 `X-Relay-Signature`，时间戳允许 ±300 秒，同一源在 10 分钟内不能重复使用同一个 nonce，每分钟触发次数受源级限流限制。验证成功返回 `202 {"task_id":"...","status":"queued"}`，目标功能由统一任务队列执行；Webhook 任务为静默任务，不回发即应会话，结果与失败原因在控制台任务队列、执行记录、审计与运行日志中查询。生产环境先在控制台任务队列确认执行结果，再调整上游重试策略。

```bash
sudo install -m 0644 deploy/nginx.conf /etc/nginx/conf.d/jiying.conf
sudo nginx -t && sudo systemctl reload nginx
```

## 4. 备份与恢复

需要备份：

- `<JIYING_DATA>/data/buckets/middleware.db`（bbolt，配置、API Key、审计、事件台账）
- `<JIYING_DATA>/.relay_secret_key`（连接密钥与插件密钥的静态加密主密钥；丢失后密文无法解密）
- `<JIYING_DATA>/.market_signing_key`（本机插件发布签名私钥）
- `/etc/jiying/jiying.env`

在线直接 `cp` bbolt 文件可能得到不一致快照。推荐停服务后复制：

```bash
# 停服务后备份
sudo systemctl stop jiying
sudo tar -C /var/lib/jiying -czf /backup/jiying-$(date +%F).tgz .
sudo systemctl start jiying
```

若已安装 bbolt CLI，可在线备份：

```bash
bbolt backup /var/lib/jiying/data/buckets/middleware.db /backup/middleware-$(date +%F).db
```

恢复：

```bash
# 停服务，保留旧目录用于回退
sudo systemctl stop jiying
sudo mv /var/lib/jiying /var/lib/jiying.bak
sudo install -d -o jiying -g jiying /var/lib/jiying
sudo tar -C /var/lib/jiying -xzf /backup/jiying-2026-10-19.tgz
sudo chown -R jiying:jiying /var/lib/jiying
sudo systemctl start jiying
```

恢复后登录控制台检查连接就绪度、插件列表与审计，并确认 `.market_signing_key` 权限为 `0600`。

## 5. 告警

`jiying` 单元已设置 `Restart=on-failure`。建议再加三条外部检查：

```bash
# 进程存活
systemctl is-active --quiet jiying

# 错误日志（按天文件）
grep -E "ERROR|panic|失败" /var/lib/jiying/logs/$(date +%Y%m%d).log

# 存活与就绪：readyz 在存储未就绪时返回 503；需携带指标令牌
curl -fsS https://jiying.example.com/healthz
curl -fsS -H "Authorization: Bearer $JIYING_METRICS_TOKEN" http://127.0.0.1:8080/readyz

# 关键计数
curl -fsS -H "Authorization: Bearer $JIYING_METRICS_TOKEN" http://127.0.0.1:8080/metrics
```

任务健康重点看 `jiying_task_queue_wait_seconds`（排队等待）、`jiying_task_duration_seconds`（执行耗时）与 `jiying_task_completed_total{status}`（终态计数）；队列持续堆积或 `timeout` 增长时优先检查插件耗时与 worker 数量。接入配置是否完整看控制台连接页，或登录后请求 `/jiying/api/connect/readiness`，返回 `status=invalid` 时按 `issues[].hint` 修复。磁盘告警重点看 `.db`、`logs/` 和插件目录增长。

## 6. 多实例

bbolt 是单写者嵌入式数据库，`middleware.db` 不能由多个进程同时打开，也不能放在 NFS 上共享。多副本部署时每个实例必须使用独立数据目录，这会导致插件、定时任务和事件台账各自独立，同一即应事件可能被重复处理。

当前版本支持按职责静态分片的横向扩容，前提是每个 `appID`、账号通道、定时调度只落在一个实例：

| 环境变量 | 作用 | 多实例建议 |
| --- | --- | --- |
| `JIYING_INSTANCE_ID` | 实例标识 | 每个副本设置唯一值，便于日志与指标区分 |
| `JIYING_APP_IDS` | 本实例负责的应用 | 各副本互不重叠；未设置表示承载全部应用 |
| `JIYING_ACCOUNT_ENABLED` | 个人账号通道 | 仅一个副本设为 `1`，其余设为 `0` |
| `JIYING_CRON_ENABLED` | 定时调度 | 仅一个副本设为 `1`，其余设为 `0` |
| `JIYING_DINGTALK_ENABLED` | 钉钉连接器 | 仅一个副本设为 `1`，其余设为 `0` |

分片外应用不会建立连接，但配置与登录态仍保留，调整 `JIYING_APP_IDS` 后重启即可把该应用迁到新副本。停用定时调度的实例仍可查看和手动执行定时任务；停用账号通道的实例仍保留会话供控制台查看与判权。

插件、功能目录、定时任务定义与事件台账都落在本地 bbolt，各副本身份独立。跨副本共享仍需要外部数据库；在此之前不要让两个副本负责同一个 `appID`，否则同一事件会在两个实例各执行一次。

账号通道停用的实例不会自动登录、不会做定时健康检查，账号侧接口与上传会直接返回“已在本实例停用”。钉钉连接器停用的实例同样会拒绝配置、启停与工具调用，Agent 也看不到钉钉工具。定时调度停用的实例只停止自动触发，任务定义、列表与手动执行继续可用。

核对方式：`/jiying/api/connect/status` 的 `runtime.instance` 与控制台连接页展示实例 ID 与职责；`/metrics` 的 `jiying_instance_info{instance,app_shard,account,cron,dingtalk}` 可聚合检查是否存在职责重叠。`/readyz` 仍是单实例就绪判断，只校验存储与任务队列。

## 7. 账号通道与无控制台部署

账号配置优先来自控制台管理的账号池（`relay_accounts` 与 `relay_active_account`）。旧版 `relay_conn.account` 只在账号池为空时作为一次性迁移来源读取；保存账号后不会再回写该字段。账号密码与会话 token 都加密存储，日志与状态接口不输出完整凭据。

没有控制台可操作的场景可在进程环境中显式设置账号参数：

```bash
JIYING_HTTP_URL=https://jiying.example.com
JIYING_USER_EMAIL=operator@example.com
JIYING_USER_PASSWORD=<账号密码>
```

`CurrentAccountConfig()` 优先使用账号池当前账号；上述三个变量只在账号池没有可用配置时作为回退。邮箱验证码账号不能仅靠密码环境变量完成登录，首次仍需在控制台或调用验证码接口获取并登录会话。若使用自建测试地址且解析到回环或私网，需显式设置 `JIYING_ALLOW_PRIVATE_HOSTS=1`，云元数据地址始终拒绝。

建议为账号通道、应用通道与定时调度统一配置稳定的加密主密钥；迁移数据目录时同时迁移 `.relay_secret_key`，否则账号池与落盘 token 都无法解密。

## 8. 两步验证运维

控制台账号可在「账号安全」面板启用 TOTP 两步验证。密钥与待确认密钥通过 `JIYING_SECRET_KEY` 或数据目录下 `.relay_secret_key` 加密后落盘，迁移或备份数据目录时必须一并保留该密钥文件，否则 2FA 记录无法解密，登录会按已启用状态失败关闭。

- 启用时一次性展示 10 个恢复码，服务端只保存加盐哈希；恢复码用后即失效，可在面板重新生成全部恢复码。
- 启用 2FA 不再消耗当前动态码步长，启用后可立即用当前动态码登录；登录与敏感操作仍按时间步严格防重放。
- 登录挑战默认有效 300 秒；改密、禁用或删除账号会递增会话代次，未完成的 2FA 挑战和旧会话同时失效。
- 2FA 管理接口只接受浏览器会话，API Key 调用会被拒绝；反向代理需保持 `Host`、`X-Forwarded-For` 与 `X-Forwarded-Proto`，以便同源校验、来源 IP 限流与挑战 Cookie 的 `Secure` 判定正确工作。
- 若账号丢失验证器但仍有恢复码，请用任一恢复码登录后立即重新生成全部恢复码，或停用两步验证后重新绑定；恢复码应离线妥善保存。
- 主控控制台在 `/users/save` 设置非空新密码后自动清除目标账号的 2FA（审计 `2fa.reset`）；仅修改昵称等非密码字段不会清除 2FA。`/users/delete` 删除用户时自动清除 2FA；仅通过邮箱验证码自助找回密码（`ForgetPassword`）不会解除 2FA；禁用账号仍保留 2FA 记录。
- 主控已登录时可在「账号安全」页的管理员重置面板重置其他账号 2FA：`POST /jiying/api/security/2fa/reset` 仅接受 master 浏览器会话（API Key 返回 403），表单字段为 `username`、`password`（当前管理员密码）、`confirm`（必须等于目标用户名）。不能通过该接口重置当前登录账号；成功后清除目标已启用或待确认的 2FA 记录并使其全部登录会话失效。失败与成功分别审计 `2fa.admin.reset.fail` / `2fa.admin.reset`，审计不记录密码或密钥。
- 若主控自身或任何账号丢失验证器且全部恢复码也已丢失：先停止 `jymw` 并确认进程已退出，备份数据目录并保留 `.relay_secret_key`；在与服务相同的 `-c` / `JIYING_DATA` 数据目录下执行 `./jymw -reset-2fa <username>`（超时或锁错误说明服务未停或数据目录不对）。命令输出“已清除...”后重新启动服务，用原密码登录并立即重新绑定 2FA。离线命令只清除 2FA（含待确认绑定），不改密码、不生成恢复码、不写业务审计或日志；服务运行时因 bbolt 单写锁必然失败，严禁热执行。
- 迁移或备份数据目录时必须一并保留 `.relay_secret_key`，否则 2FA 记录无法解密，登录会按已启用失败关闭。
