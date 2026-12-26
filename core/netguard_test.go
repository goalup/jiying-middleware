package core

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidateOutboundURLBlocksUnsafeTargets(t *testing.T) {
	bad := []string{
		"http://127.0.0.1:8080",
		"http://localhost:8080",
		"http://[::1]:8080",
		"http://10.0.0.8/api",
		"http://192.168.1.10/api",
		"http://172.16.0.9/api",
		"http://169.254.169.254/latest/meta-data",
		"http://100.100.100.200/latest/meta-data",
		"http://100.64.0.1/api",
		"http://0.0.0.0:8080",
		"https://user:pass@chat.example/api",
		"ftp://chat.example/api",
		"file:///etc/passwd",
		"not-a-url",
		"",
	}
	for _, raw := range bad {
		if err := validateOutboundURL(raw, false); err == nil {
			t.Fatalf("应拒绝地址 %q", raw)
		}
	}
	if err := validateOutboundURL("wss://8.8.8.8/api/app/ws", false); err == nil {
		t.Fatal("非 WebSocket 场景应拒绝 ws 协议")
	}
	if err := validateOutboundURL("wss://8.8.8.8/api/app/ws", true); err != nil {
		t.Fatalf("合法 WebSocket 地址不应被拒绝: %v", err)
	}
	if err := validateOutboundURL("https://8.8.8.8/api", false); err != nil {
		t.Fatalf("合法公网地址不应被拒绝: %v", err)
	}
}

func TestValidateOutboundURLPrivateOverride(t *testing.T) {
	if err := validateOutboundURL("http://10.1.2.3/api", false); err == nil {
		t.Fatal("默认应拒绝私网地址")
	}
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	if err := validateOutboundURL("http://10.1.2.3/api", false); err != nil {
		t.Fatalf("开启内网放行后应允许私网地址: %v", err)
	}
	if err := validateOutboundURL("http://169.254.169.254/latest", false); err == nil || !strings.Contains(err.Error(), "元数据") {
		t.Fatalf("元数据地址必须始终拒绝: %v", err)
	}
	if err := validateOutboundURL("http://100.100.100.200/latest", false); err == nil {
		t.Fatal("元数据地址必须始终拒绝")
	}
}

func TestEndpointsEqual(t *testing.T) {
	same := [][2]string{
		{"wss://Relay.Example/api/app/ws", "wss://relay.example/api/app/ws"},
		{"https://chat.example/", "https://chat.example"},
		{"https://chat.example/api/", "https://chat.example/api"},
	}
	for _, pair := range same {
		if !endpointsEqual(pair[0], pair[1]) {
			t.Fatalf("%q 与 %q 应视为同一端点", pair[0], pair[1])
		}
	}
	diff := [][2]string{
		{"wss://relay.example/api/app/ws", "wss://attacker.example/api/app/ws"},
		{"wss://relay.example/api/app/ws", "ws://relay.example/api/app/ws"},
		{"https://chat.example/v1", "https://chat.example/v2"},
		{"https://chat.example/v1?a=1", "https://chat.example/v1?a=2"},
	}
	for _, pair := range diff {
		if endpointsEqual(pair[0], pair[1]) {
			t.Fatalf("%q 与 %q 不应视为同一端点", pair[0], pair[1])
		}
	}
}

func TestSharedOutboundTransportReusesConnections(t *testing.T) {
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	sharedSafeOutboundTransport().CloseIdleConnections()
	var accepted atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			accepted.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	for i := 0; i < 3; i++ {
		req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := safeOutboundHTTPClient(5 * time.Second).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	if got := accepted.Load(); got != 1 {
		t.Fatalf("连续请求应复用连接，实际新建 %d 条", got)
	}
}

func TestSharedOutboundTransportRecoversAfterTimeout(t *testing.T) {
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	sharedSafeOutboundTransport().CloseIdleConnections()
	var accepted atomic.Int32
	var slowFirst atomic.Bool
	slowFirst.Store(true)
	release := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slowFirst.CompareAndSwap(true, false) {
			<-release
			_, _ = w.Write([]byte("slow"))
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			accepted.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := safeOutboundHTTPClient(2 * time.Second).Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("首请求应超时")
	}
	cancel()
	slowFirst.Store(false)

	before := accepted.Load()
	for i := 0; i < 2; i++ {
		resp, err := safeOutboundHTTPClient(5 * time.Second).Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	if accepted.Load() > before+1 {
		t.Fatalf("超时后新请求应重新建立并复用一条连接，新增 %d 条", accepted.Load()-before)
	}
}
