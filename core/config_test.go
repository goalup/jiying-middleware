package core

import (
	"reflect"
	"testing"
)

func TestApplyYamlConf(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JIYING_DATA", dir)
	BucketApp, _ = MakeBucket("config-test", 6)
	BucketApp.Set("port", 9999)
	applyYamlConf("http:\n  port: 8081\n  certFile: /tmp/a.pem\n  keyFile: /tmp/a.key\n  local_host: 127.0.0.1\nsystem:\n  AutoCheck: false\n")
	if got := BucketApp.GetInt("port"); got != 8081 {
		t.Fatalf("port=%d", got)
	}
	if got := BucketApp.GetString("certFile"); got != "/tmp/a.pem" {
		t.Fatalf("certFile=%q", got)
	}
	if BucketApp.GetBool("AutoCheck") {
		t.Fatal("AutoCheck 应被配置为 false")
	}
	applyYamlConf("::not yaml::")
	if got := BucketApp.GetInt("port"); got != 8081 {
		t.Fatal("解析失败时不应覆盖已有配置")
	}
}

func TestApplyYamlConfSecurityDefaults(t *testing.T) {
	t.Setenv("JIYING_DATA", t.TempDir())
	t.Setenv("JIYING_BIND", "")
	t.Setenv("JIYING_TRUSTED_PROXIES", "")
	t.Setenv("JIYING_METRICS_ALLOW_ANONYMOUS", "")
	oldBucket := BucketApp
	t.Cleanup(func() { BucketApp = oldBucket })
	BucketApp, _ = MakeBucket("config-security-test", 6)

	applyYamlConf("http:\n  bind: 0.0.0.0\n  trusted_proxies: 10.0.0.0/8, 192.0.2.10\nmetrics:\n  allow_anonymous: true\n")
	if got := HTTPBind(); got != "0.0.0.0" {
		t.Fatalf("bind=%q", got)
	}
	if got := TrustedProxies(); !reflect.DeepEqual(got, []string{"10.0.0.0/8", "192.0.2.10"}) {
		t.Fatalf("trusted proxies=%#v", got)
	}
	if !MetricsAllowAnonymous() {
		t.Fatal("metrics.allow_anonymous 应为 true")
	}
}

func TestSecurityConfigDefaultsAndEnvOverride(t *testing.T) {
	t.Setenv("JIYING_DATA", t.TempDir())
	t.Setenv("JIYING_BIND", "")
	t.Setenv("JIYING_TRUSTED_PROXIES", "")
	t.Setenv("JIYING_METRICS_ALLOW_ANONYMOUS", "")
	oldBucket := BucketApp
	t.Cleanup(func() { BucketApp = oldBucket })
	BucketApp, _ = MakeBucket("config-default-test", 6)

	if got := HTTPBind(); got != defaultHTTPBind {
		t.Fatalf("default bind=%q", got)
	}
	if got := TrustedProxies(); !reflect.DeepEqual(got, []string{"127.0.0.1", "::1"}) {
		t.Fatalf("default trusted proxies=%#v", got)
	}
	if MetricsAllowAnonymous() {
		t.Fatal("metrics 默认不应允许匿名访问")
	}

	t.Setenv("JIYING_BIND", "0.0.0.0")
	t.Setenv("JIYING_TRUSTED_PROXIES", "203.0.113.5,10.0.0.0/8")
	t.Setenv("JIYING_METRICS_ALLOW_ANONYMOUS", "1")
	if got := HTTPBind(); got != "0.0.0.0" {
		t.Fatalf("env bind=%q", got)
	}
	if got := TrustedProxies(); !reflect.DeepEqual(got, []string{"203.0.113.5", "10.0.0.0/8"}) {
		t.Fatalf("env trusted proxies=%#v", got)
	}
	if !MetricsAllowAnonymous() {
		t.Fatal("env 应允许匿名 metrics")
	}
}
