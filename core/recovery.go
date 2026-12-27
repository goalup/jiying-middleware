// recovery.go: 请求 panic 恢复日志中间件。
package core

import (
	"net/http"
	"runtime/debug"

	"github.com/gin-gonic/gin"
)

// panicRecoveryWithLogger 捕获 handler panic：记录脱敏后的 panic 值与堆栈，并向客户端返回通用 500。
// logger 为 nil 时使用 GetMyLog()。http.ErrAbortHandler 重新抛出，不记录。
func panicRecoveryWithLogger(logger *Loggers) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			rv := recover()
			if rv == nil {
				return
			}
			if rv == http.ErrAbortHandler {
				panic(rv)
			}
			log := logger
			if log == nil {
				log = GetMyLog()
			}
			log.Error("panic recovered: %v\n%s", rv, debug.Stack())
			if !c.Writer.Written() {
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
					"code":    500,
					"message": "服务器内部错误",
				})
				return
			}
			c.Abort()
		}()
		c.Next()
	}
}
