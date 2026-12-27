// twofa_reset.go: 2FA 离线重置、管理路由注册与内部错误记录。
package core

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// wasEnabled 表示删除前是否处于已启用状态；existed 表示删除前是否存在任意 2FA 记录。
func ResetUserTOTP(userID string) (wasEnabled bool, existed bool, err error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false, false, nil
	}
	twoFAMu.Lock()
	defer twoFAMu.Unlock()
	rec, err := loadTwoFALocked(userID)
	if err != nil {
		return false, false, err
	}
	if rec == nil {
		return false, false, nil
	}
	if err := deleteTwoFALocked(userID); err != nil {
		return false, false, err
	}
	return rec.Enabled, true, nil
}

// ResetUserTOTPOffline 直接通过本地桶删除指定账号的 2FA 记录，供停服后的 CLI 使用；
// 不初始化 HTTP、插件、定时任务或其他子系统。调用方需 FlushBucketWritesErr()。
func ResetUserTOTPOffline(userID string) (existed bool, err error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false, nil
	}
	b, err := MakeBucket(twoFABucketName, 6)
	if err != nil {
		return false, fmt.Errorf("打开两步验证存储失败（请先停止正在运行的 jymw 服务并确认数据目录正确）: %w", err)
	}
	if b == nil {
		return false, fmt.Errorf("打开两步验证存储失败（请先停止正在运行的 jymw 服务并确认数据目录正确）")
	}
	key := "user:" + userID
	if b.GetString(key) == "" {
		return false, nil
	}
	b.Delete(key)
	return true, nil
}

func registerTwoFAApi() {
	g := Server.Group("/jiying/api/security/2fa", requireLogin)
	g.GET("", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		status, err := TwoFAStatus(userID)
		if err != nil {
			twoFAFail(c, "读取两步验证状态失败", "2fa.status", "读取失败")
			return
		}
		jiyingJSON(c, status)
	})
	g.POST("/setup", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		password := c.PostForm("password")
		key := "2fa-mgmt|" + userID
		if !ReserveLoginAttempt(key) {
			twoFAFail(c, "尝试次数过多，请稍后重试", "2fa.setup.fail", "触发限流")
			return
		}
		if !verifyConsolePassword(userID, password) {
			twoFAFail(c, "当前密码不正确", "2fa.setup.fail", "密码错误")
			return
		}
		ResetLoginFailures(key)
		twoFAMu.Lock()
		rec, err := loadTwoFALocked(userID)
		if err != nil {
			twoFAMu.Unlock()
			twoFAFail(c, "读取两步验证状态失败", "2fa.setup.fail", "读取失败")
			return
		}
		if rec == nil {
			rec = &twoFARecord{UserID: userID}
		}
		secret, err := beginTOTPSetupLocked(rec)
		twoFAMu.Unlock()
		if err != nil {
			if strings.Contains(err.Error(), "已启用") {
				twoFAFail(c, err.Error(), "2fa.setup.fail", "已启用")
			} else {
				twoFAFail(c, "生成绑定密钥失败，请稍后重试", "2fa.setup.fail", "保存失败")
			}
			return
		}
		RecordAudit(userID, "2fa.setup", userID, "已生成绑定密钥", "成功")
		jiyingJSON(c, gin.H{
			"secret":      secret,
			"otpauth_uri": otpauthURI(userID, secret),
			"expires_in":  int(twoFAPendingTTL / time.Second),
		})
	})
	g.POST("/enable", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		code := strings.TrimSpace(c.PostForm("code"))
		key := "2fa-mgmt|" + userID
		if !ReserveLoginAttempt(key) {
			twoFAFail(c, "尝试次数过多，请稍后重试", "2fa.enable.fail", "触发限流")
			return
		}
		codes, alreadyEnabled, err := enableUserTOTPAtomic(userID, code)
		if err != nil {
			twoFAFail(c, "验证码错误或已过期", "2fa.enable.fail", "验证失败")
			return
		}
		if alreadyEnabled {
			twoFAFail(c, "已启用两步验证，请先停用后再重新绑定", "2fa.enable.fail", "已启用或状态异常")
			return
		}
		ResetLoginFailures(key)
		RecordAudit(userID, "2fa.enable", userID, "两步验证已启用", "成功")
		jiyingJSON(c, gin.H{"enabled": true, "recovery_codes": codes})
	})
	g.POST("/disable", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		password := c.PostForm("password")
		code := strings.TrimSpace(c.PostForm("code"))
		key := "2fa-mgmt|" + userID
		if !ReserveLoginAttempt(key) {
			twoFAFail(c, "尝试次数过多，请稍后重试", "2fa.disable.fail", "触发限流")
			return
		}
		if !verifyConsolePassword(userID, password) {
			twoFAFail(c, "当前密码不正确", "2fa.disable.fail", "密码错误")
			return
		}
		ok, _, err := DisableUserTOTP(userID, code)
		if err != nil {
			if errors.Is(err, errTwoFANotEnabled) {
				twoFAFail(c, errTwoFANotEnabled.Error(), "2fa.disable.fail", "未启用")
				return
			}
			logTwoFAInternalError("disable", err)
			twoFAFail(c, "验证码错误或已过期", "2fa.disable.fail", "状态异常")
			return
		}
		if !ok {
			twoFAFail(c, "验证码错误或已过期", "2fa.disable.fail", "验证失败")
			return
		}
		ResetLoginFailures(key)
		RecordAudit(userID, "2fa.disable", userID, "两步验证已停用", "成功")
		jiyingJSON(c, gin.H{"enabled": false})
	})
	g.POST("/recovery-codes", requireConsoleSession, func(c *gin.Context) {
		userID := consoleUser(c)
		password := c.PostForm("password")
		code := strings.TrimSpace(c.PostForm("code"))
		key := "2fa-mgmt|" + userID
		if !ReserveLoginAttempt(key) {
			twoFAFail(c, "尝试次数过多，请稍后重试", "2fa.recovery.regenerate.fail", "触发限流")
			return
		}
		if !verifyConsolePassword(userID, password) {
			twoFAFail(c, "当前密码不正确", "2fa.recovery.regenerate.fail", "密码错误")
			return
		}
		codes, _, err := replaceRecoveryCodesAtomic(userID, code)
		if err != nil {
			if strings.Contains(err.Error(), "尚未启用") {
				twoFAFail(c, err.Error(), "2fa.recovery.regenerate.fail", "未启用")
				return
			}
			logTwoFAInternalError("recovery-codes", err)
			twoFAFail(c, "验证码错误或已过期", "2fa.recovery.regenerate.fail", "状态异常")
			return
		}
		if codes == nil {
			twoFAFail(c, "验证码错误或已过期", "2fa.recovery.regenerate.fail", "验证失败")
			return
		}
		ResetLoginFailures(key)
		RecordAudit(userID, "2fa.recovery.regenerate", userID, "恢复码已重新生成", "成功")
		jiyingJSON(c, gin.H{"recovery_codes": codes})
	})
	g.POST("/reset", requireRole(RoleMaster), requireConsoleSession, func(c *gin.Context) {
		username := strings.TrimSpace(c.PostForm("username"))
		password := c.PostForm("password")
		confirm := strings.TrimSpace(c.PostForm("confirm"))
		actor := consoleUser(c)
		if username == "" {
			jiyingErr(c, "用户名不能为空")
			return
		}
		if username == actor {
			jiyingErr(c, "不能通过管理员接口重置当前登录账号；请使用账号安全面板或离线重置")
			return
		}
		if confirm != username {
			jiyingErr(c, "请输入要重置的用户名以确认")
			return
		}
		guardKey := "2fa-admin-reset|" + actor
		if !ReserveLoginAttempt(guardKey) {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "触发限流", "失败")
			jiyingErr(c, "尝试次数过多，请稍后重试")
			return
		}
		if !verifyConsolePassword(actor, password) {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "密码错误", "失败")
			jiyingErr(c, "当前管理员密码不正确")
			return
		}
		matches, available := hasConsoleUser(username)
		if !available {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "用户校验不可用", "失败")
			jiyingErr(c, "用户校验暂不可用，请稍后重试")
			return
		}
		if !matches {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "目标用户不存在", "失败")
			jiyingErr(c, "目标用户不存在")
			return
		}
		wasEnabled, existed, err := ResetUserTOTP(username)
		if err != nil {
			logTwoFAInternalError("admin-reset", err)
			RecordAudit(actor, "2fa.admin.reset.fail", username, "状态异常", "失败")
			jiyingErr(c, "重置失败，请稍后重试")
			return
		}
		if !existed {
			RecordAudit(actor, "2fa.admin.reset.fail", username, "未启用两步验证", "失败")
			jiyingErr(c, "该账号未启用两步验证")
			return
		}
		BumpSessionEpoch(username)
		ResetLoginFailures(guardKey)
		RecordAudit(actor, "2fa.admin.reset", username, "已清除两步验证并失效会话", "成功")
		jiyingJSON(c, gin.H{"username": username, "reset": true, "was_enabled": wasEnabled})
	})
}

// twoFAStatusForTests 暴露内部状态给同包测试，避免测试直接依赖磁盘格式。
func twoFAStatusForTests(userID string) map[string]any {
	status, _ := TwoFAStatus(userID)
	return status
}

func logTwoFAInternalError(action string, err error) {
	if err == nil {
		return
	}
	var redacted error = errors.New("2FA 存储或加解密异常")
	GetMyLog().Warn("2FA 操作失败 %s: %v", action, redacted)
}
