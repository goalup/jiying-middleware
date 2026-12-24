package core

import (
	"context"
	"strings"
	"testing"
)

func TestFeatureAllowedForApp(t *testing.T) {
	all := &Feature{Name: "all"}
	if !featureAllowedForApp(all, "") || featureAllowedForApp(all, "app-a") {
		t.Fatal("未声明应用白名单时仅默认应用可见")
	}
	one := &Feature{Name: "one", Apps: []string{"app-a"}}
	if !featureAllowedForApp(one, "app-a") || !featureAllowedForApp(one, "APP-A") {
		t.Fatal("白名单应大小写不敏感匹配")
	}
	if featureAllowedForApp(one, "app-b") || featureAllowedForApp(one, "") {
		t.Fatal("不在白名单内的应用应被拒绝")
	}
	star := &Feature{Name: "star", Apps: []string{"*"}}
	if !featureAllowedForApp(star, "anything") {
		t.Fatal("* 应允许任意应用")
	}
}

func TestFeatureAllowedForAccount(t *testing.T) {
	setupAgentBucket(t, "feature-account-allow")
	setAccountFeatureDefaultApp("app-default")
	account := &Feature{Name: "account-default", Identity: "user"}
	if !featureAllowedForAccount(account, "") || !featureAllowedForAccount(account, "APP-DEFAULT") {
		t.Fatal("未配置账号授权时仅默认应用可见")
	}
	if featureAllowedForAccount(account, "app-other") {
		t.Fatal("未配置账号授权时其他应用应被拒绝")
	}
	star := &Feature{Name: "account-all", Identity: "user", UserApps: []string{"*"}}
	if !featureAllowedForAccount(star, "app-any") {
		t.Fatal("* 应允许全部应用")
	}
	list := &Feature{Name: "account-list", Identity: "user", UserApps: []string{"app-a"}}
	if !featureAllowedForAccount(list, "APP-A") || featureAllowedForAccount(list, "app-b") {
		t.Fatal("指定列表应大小写不敏感精确匹配")
	}
	app := &Feature{Name: "app-feature", Identity: "app"}
	if !featureAllowedForAccount(app, "app-any") {
		t.Fatal("非 user 身份应恒为允许")
	}
}

func TestExecuteFeatureForAppRejectsUnauthorizedAccountApp(t *testing.T) {
	setupAgentBucket(t, "feature-account-execute")
	if err := UpsertFeature(Feature{
		Name: "账号授权执行-xyz", Kind: "script", Target: "missing.js", Scope: "public",
		Identity: "user", Enabled: true, Apps: []string{"*"}, UserApps: []string{"app-allowed"},
	}); err != nil {
		t.Fatal(err)
	}
	_, err := executeFeatureForApp(context.Background(), "账号授权执行-xyz", "", "system", "conv-owned", "app-denied")
	if err == nil || !strings.Contains(err.Error(), "该账号身份功能未授权当前应用") {
		t.Fatalf("未授权应用应被拒绝, got %v", err)
	}
}

func setAccountFeatureDefaultApp(appID string) {
	appConnPool.mu.Lock()
	defer appConnPool.mu.Unlock()
	appConnPool.items[appID] = &appRuntime{cfg: AppConn{AppID: appID}}
	appConnPool.defaultID = appID
	appConnPool.syncDefaultLocked()
}

func TestSameStringSet(t *testing.T) {
	if !sameStringSet([]string{"a", "b"}, []string{"b", "a"}) {
		t.Fatal("忽略顺序")
	}
	if sameStringSet([]string{"a"}, []string{"a", "b"}) || sameStringSet([]string{"a", "a"}, []string{"a", "b"}) {
		t.Fatal("长度或重复项不同应视为不同集合")
	}
}
