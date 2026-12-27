// doc.go: gin 包职责与路由初始化边界说明。
//
// Package gin 提供控制台页面、登录/2FA 会话流程、静态资源路由、上传接口及管理 API。
// 它依赖 core 注册路由和调用业务能力，并在当前包的 init() 中完成控制台初始化。
package gin
