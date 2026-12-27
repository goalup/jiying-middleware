// doc.go: core 包职责与初始化边界说明。
//
// Package core 实现 Relay 的即应接入、统一任务队列、功能与插件执行、Agent、MCP、2FA、
// 定时/Webhook、权限审计、指标以及控制台业务 API。core 通过回调与接口访问用户存储
// 和开发层能力，避免反向依赖 develop 包；主要后台循环由 InitCore 与各 init* 文件装配。
package core
