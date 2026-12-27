// init.go: 核心初始化入口、数据目录与 bbolt 桶准备。
package core

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/beego/beego/v2/client/httplib"
)

func InitCore() error {
	if err := initBuckets(); err != nil {
		return err
	}
	persistSessionKey()
	initCvt()
	initYamlConf()
	ConfigureTrustedProxies()
	InitReplies()
	initToHandleMessage()
	initDataHome()
	initSys()
	initExecutions()
	InitGoja()
	initPluginsCmd()
	go initWatcher()
	initUpdate()
	httplib.SetDefaultSetting(httplib.BeegoHTTPSettings{})
	initCronCmds()
	initHttpServer()
	InitExternalPlugins()
	initPluginAuth()
	initJiying()
	return nil
}

func initBuckets() error {
	bucket, err := MakeBucket("middleware", 6)
	if err != nil {
		return fmt.Errorf("打开应用存储失败: %w", err)
	}
	BucketApp = bucket
	return nil
}

func initDataHome() {
	if err := os.MkdirAll(DataHome, 0o700); err == nil {
		_ = os.Chmod(DataHome, 0o700)
	}
	dataDir := filepath.Join(DataHome, "data")
	if err := os.MkdirAll(dataDir, 0o700); err == nil {
		_ = os.Chmod(dataDir, 0o700)
	}
}
