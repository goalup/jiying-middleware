# 贡献指南

## 开发环境

- Go 1.25 或更新版本
- 可访问即应服务的测试应用（仅运行完整接入流程时需要）
- Python 3（前端构建与校验脚本必需）

控制台前端源分片位于 `frontend/console/js` 与 `frontend/console/css`，由 Python 3 标准库构建脚本生成到 `views2-patch/assets/relay.js` 与 `relay.css`。`views2-patch/assets/login.js`、`theme.js` 仍是手写源文件。

## 本地检查

提交前请在仓库根目录执行：

```bash
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
python3 scripts/build_frontend.py --check
python3 scripts/check_hygiene.py
node --check views2-patch/assets/relay.js
node --check views2-patch/assets/login.js
```

改动并发相关代码时，补充运行：

```bash
go test -race -count=1 ./core
```

`gofmt -l .` 应无输出。CI 会重复执行上述检查。

## 代码约定

- 连接密钥、账号密码、Token 与生产数据一律不进入仓库、日志和测试夹具。
- 保持单实例写入假设；涉及共享状态时先阅读 `docs/production.md` 中的多实例边界。
- 新增环境变量时同步更新 README 配置表，并保留安全的默认值。
- 修改控制台资源时同时检查深色与浅色主题。
- 修改 `relay.js` 或 `relay.css` 时只编辑 `frontend/console/` 源分片，运行 `python3 scripts/build_frontend.py` 重新生成；不要直接手改带有 `GENERATED`/`DO NOT EDIT` 头标记的生成物。
- Go 源与测试文件不超过 800 行，控制台 JS/CSS 源分片不超过 600 行；新增或修改文件补充顶部职责注释。
- 文档入口：`AGENTS.md`、`docs/architecture.md`、`docs/README.md`；历史实现细节按主题查 `docs/jiying-middleware.md`。
- 错误处理应返回可诊断的信息，同时避免暴露密钥、路径中的用户名等敏感内容。

## 提交与 Pull Request

- 每个提交聚焦一件事，提交信息说明行为变化。
- PR 描述中写明改动目的、影响范围与验证方式。
- 涉及界面变化时附截图；涉及接口或配置变化时附示例。
- 确保 CI 全部通过后再请求评审。

## 公开仓库数据边界

仓库与提交历史均视为公开内容。禁止提交真实服务器 IP、主机名、业务域名、内部邮箱、账号、口令、密钥、Token、生产配置、真实业务脚本、用户数据、日志与个人路径。`data/`、`logs/`、环境变量文件与私钥文件已由忽略规则排除，不要强制加入版本控制。

文档、示例与测试夹具仅使用约定占位符：`example.com`、`jiying.example.com`、`/opt/jiying`、`<应用连接密钥>`。测试密钥必须明显无效且仅用于本地断言。

发现凭据或生产数据误提交时，立即撤销并轮换对应凭据，同时私下通知维护者评估历史清理与影响范围；仅从最新提交删除不能消除公开历史中的泄漏。
