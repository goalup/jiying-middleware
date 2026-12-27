# 文档索引

| 场景 | 文档 | 用途 |
| --- | --- | --- |
| AI/新人入门 | `AGENTS.md` | 仓库约束、常用命令、改动入口、生成物与门禁 |
| 入门与快速开始 | `README.md` | 产品定位、运行架构、配置、构建与部署概览 |
| 架构与改动地图 | `docs/architecture.md` | 数据流、包依赖、路由鉴权、持久化、测试地图与 Cookbook |
| 日常运维与上线 | `docs/production.md`、`deploy/` | 生产配置、反向代理、备份与单实例运行边界 |
| 安全审计 | `docs/security-audit-2026-12.md` | 安全审计项、控制与整改记录 |
| 账号隔离 | `docs/account-isolation-2026-12.md`、`docs/account-ai-auto-reply.md` | 账号会话隔离与账号 AI 行为说明 |
| 历史实现记录 | `docs/jiying-middleware.md` | 协议细节与逐年迭代记录；按主题检索，不是入门必读 |

## 阅读顺序

新人和 AI 编程代理依次阅读 `AGENTS.md`、`docs/architecture.md`、`README.md`，再按具体任务回到本索引选择专项文档。`docs/jiying-middleware.md` 保留历史上下文，遇到接口或实现细节时先在其中按关键词检索相关段落。

## 维护约定

架构与改动路径以 `docs/architecture.md` 为主入口；产品与快速开始以 `README.md` 为准；操作流程以 `docs/production.md` 与 `deploy/` 为准。避免在多个文档重复维护同一份“真相”，更新代码时优先同步对应主文档。
