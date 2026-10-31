package core

import (
	"strings"
	"testing"
)

const (
	testAppA = "11111111-1111-4111-8111-111111111111"
	testAppB = "22222222-2222-4222-8222-222222222222"
)

func TestAppShardFiltersConnections(t *testing.T) {
	setupAppPoolBucket(t, "instance-shard")
	t.Cleanup(stopAppPool)
	t.Setenv("JIYING_APP_IDS", "app-a, app-c")

	saveAppConns([]AppConn{
		{WSURL: "ws://127.0.0.1:1/api/app/ws", AppID: "app-a", AppSecret: "secret-a"},
		{WSURL: "ws://127.0.0.1:1/api/app/ws", AppID: "app-b", AppSecret: "secret-b"},
		{WSURL: "ws://127.0.0.1:1/api/app/ws", AppID: "app-c", AppSecret: "secret-c"},
	})
	applyAppConns(loadAppConns())

	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	for _, id := range []string{"app-a", "app-c"} {
		if _, ok := appConnPool.items[id]; !ok {
			t.Fatalf("分片内应用 %s 应建立连接", id)
		}
	}
	if _, ok := appConnPool.items["app-b"]; ok {
		t.Fatal("分片外应用不应建立连接")
	}
	if appConnPool.defaultID != "app-a" {
		t.Fatalf("默认应用应取本分片首个应用，实际=%s", appConnPool.defaultID)
	}
}

func TestAppShardWithoutEnvKeepsAllApps(t *testing.T) {
	setupAppPoolBucket(t, "instance-shard-all")
	t.Cleanup(stopAppPool)
	t.Setenv("JIYING_APP_IDS", "")

	saveAppConns([]AppConn{
		{WSURL: "ws://127.0.0.1:1/api/app/ws", AppID: "app-a", AppSecret: "secret-a"},
		{WSURL: "ws://127.0.0.1:1/api/app/ws", AppID: "app-b", AppSecret: "secret-b"},
	})
	applyAppConns(loadAppConns())

	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	if len(appConnPool.items) != 2 {
		t.Fatalf("未配置分片时应承载全部应用，实际=%d", len(appConnPool.items))
	}
}

func TestInstanceFlagsControlResponsibilities(t *testing.T) {
	t.Setenv("JIYING_INSTANCE_ID", "relay-2")
	t.Setenv("JIYING_ACCOUNT_ENABLED", "false")
	t.Setenv("JIYING_CRON_ENABLED", "0")
	t.Setenv("JIYING_DINGTALK_ENABLED", "off")

	if accountChannelEnabled() {
		t.Fatal("账号通道应被停用")
	}
	if cronSchedulerEnabled() {
		t.Fatal("定时调度应被停用")
	}
	if dingTalkChannelEnabled() {
		t.Fatal("钉钉连接器应被停用")
	}
	snap := instanceSnapshot()
	if snap["id"] != "relay-2" || snap["account_enabled"] != false || snap["cron_enabled"] != false || snap["dingtalk_enabled"] != false {
		t.Fatalf("实例职责快照不符: %+v", snap)
	}
}

func TestInstanceMetricsLabel(t *testing.T) {
	t.Setenv("JIYING_INSTANCE_ID", "relay-1")
	t.Setenv("JIYING_APP_IDS", "app-a")
	t.Setenv("JIYING_ACCOUNT_ENABLED", "0")
	t.Setenv("JIYING_CRON_ENABLED", "1")
	t.Setenv("JIYING_DINGTALK_ENABLED", "1")

	if got := enabledLabel(accountChannelEnabled()); got != "off" {
		t.Fatalf("账号标签=%s", got)
	}
	if !appShardingActive() || !appShardAllowed("APP-A") {
		t.Fatal("应用分片应忽略大小写并识别 app-a")
	}
	if appShardAllowed("app-b") {
		t.Fatal("分片外应用不应命中")
	}
	if id := instanceID(); !strings.HasPrefix(id, "relay-1") {
		t.Fatalf("实例 ID=%s", id)
	}
}

func TestReadinessReportsAppsNotAssigned(t *testing.T) {
	setupAppPoolBucket(t, "instance-readiness")
	t.Cleanup(stopAppPool)
	t.Setenv("JIYING_APP_IDS", testAppB+",99999999-9999-4999-8999-999999999999")
	t.Setenv("JIYING_ACCOUNT_ENABLED", "0")
	saveAppConns([]AppConn{{WSURL: "ws://127.0.0.1:1/api/app/ws", AppID: testAppA, AppSecret: "secret-a"}})

	ready := connectionReadiness()
	app, ok := ready["app"].(readinessCheck)
	if !ok {
		t.Fatalf("应用就绪结构不符: %#v", ready["app"])
	}
	if app.Status != "missing" || len(app.Issues) != 1 || app.Issues[0].Code != "app_not_assigned" {
		t.Fatalf("分片外应用应提示未分配: %+v", app)
	}
	account, ok := ready["account"].(readinessCheck)
	if !ok || account.Status != "ready" {
		t.Fatalf("停用账号通道时应直接就绪: %+v", ready["account"])
	}
	snap, ok := ready["instance"].(map[string]any)
	if !ok || snap["id"] == "" {
		t.Fatalf("就绪结果应带实例快照: %#v", ready["instance"])
	}
}

func TestReadinessUsesAssignedApp(t *testing.T) {
	setupAppPoolBucket(t, "instance-readiness-assigned")
	t.Cleanup(stopAppPool)
	t.Setenv("JIYING_APP_IDS", testAppA)
	t.Setenv("JIYING_ACCOUNT_ENABLED", "0")
	saveAppConns([]AppConn{{WSURL: "ws://127.0.0.1:1/api/app/ws", AppID: testAppA, AppSecret: "secret-a"}})

	ready := connectionReadiness()
	app, ok := ready["app"].(readinessCheck)
	if !ok {
		t.Fatalf("应用就绪结构不符: %#v", ready["app"])
	}
	if app.Status != "configured" {
		t.Fatalf("本实例负责的应用应显示已配置未连接: %+v", app)
	}
}
