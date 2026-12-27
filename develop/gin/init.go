// init.go: 控制台包初始化入口，装配登录、用户、公共与管理路由。
package gin

import (
	"github.com/gin-gonic/gin"
	"jiying/middleware/core"
)

func init() {
	initLogin()
	initUsers()
	initPublic()
	initWebMenu()
	initSystem()
	initMisc()
	initMisc2()
	initCloudJS()
	initPluginsAPI()
	initScriptsAPI()
}

func initLogin() {
	core.Server.POST("/login", sameOriginOnly(), PostLogin)
	core.Server.POST("/login/2fa", sameOriginOnly(), PostLogin2FA)
	core.Server.POST("/login/2fa/cancel", sameOriginOnly(), CancelLogin2FA)
	core.Server.GET("/login", GetLogin)
	core.Server.GET("/icp", GetICPP)
	core.Server.POST("/sendCode2", sameOriginOnly(), SendCode2)
	core.Server.POST("/forgetPassword", sameOriginOnly(), ForgetPassword)
	core.Server.POST("/logout", sameOriginOnly(), PostLogout)
}

func initUsers() {
	au := core.Server.Group("/users")
	au.Use(AuthRequired(), requireConsoleMaster())
	au.GET("", ListUsers)
	au.POST("/save", SaveUser)
	au.POST("/delete", DeleteUser)
	au.POST("/toggle", ToggleUser)
}

func initPublic() {
	core.Server.GET("/register", func(c *gin.Context) {
		jsonOK(c, gin.H{"open": registerOpen()})
	})
}
