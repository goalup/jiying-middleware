// main.go: 进程入口：解析运行参数、加载配置并启动 Relay 核心与控制台服务。
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/DeanThompson/ginpprof"
	"jiying/middleware/core"
	_ "jiying/middleware/develop/gin"
	"jiying/middleware/develop/users"
	"jiying/middleware/utils"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildTime = "unknown"
)

func monitorGoroutine() {
	tick := time.NewTicker(60 * time.Second)
	for range tick.C {
		gcount := runtime.NumGoroutine()
		if gcount < 1 {
			gcount = 1
		}
		if gcount > 0x40000 {
			core.GetMyLog().Warnf("进程goroutine数量过多，%d个，准备重启", gcount)
			core.RequestRestart("goroutine 数量超过阈值")
		}
	}
}

func main() {
	resPath := flag.String("c", "", "resource path")
	disableTerminal := flag.Bool("d", false, "disable terminal")
	enableTerminal := flag.Bool("t", false, "enable terminal")
	showVersion := flag.Bool("version", false, "print version and exit")
	reset2FA := flag.String("reset-2fa", "", "reset two-factor authentication for username (stop service first)")
	flag.Parse()
	if *showVersion {
		fmt.Printf("jymw %s commit %s built %s\n", version, commit, buildTime)
		os.Exit(0)
	}
	if *resPath != "" {
		utils.ResPath = *resPath
	}
	if *reset2FA != "" || flagPassed("reset-2fa") {
		username := strings.TrimSpace(*reset2FA)
		if username == "" {
			fmt.Fprintln(os.Stderr, "用法：jymw -reset-2fa <username>")
			os.Exit(2)
		}
		existed, err := core.ResetUserTOTPOffline(username)
		if err != nil {
			fmt.Fprintf(os.Stderr, "重置两步验证失败：%v\n请确认已停止 jymw 服务，并使用与服务相同的 -c / JIYING_DATA 数据目录后重试。\n", err)
			os.Exit(1)
		}
		if !existed {
			fmt.Printf("账号 %s 未找到两步验证记录（未修改）\n", username)
			os.Exit(0)
		}
		if err := core.FlushBucketWritesErr(); err != nil {
			fmt.Fprintf(os.Stderr, "重置两步验证失败：%v\n请确认已停止 jymw 服务，并使用与服务相同的 -c / JIYING_DATA 数据目录后重试。\n", err)
			os.Exit(1)
		}
		fmt.Printf("已清除账号 %s 的两步验证记录，请重新启动 jymw 服务。\n", username)
		os.Exit(0)
	}

	if err := core.InitCore(); err != nil {
		core.GetMyLog().Error("初始化失败: %v", err)
		os.Exit(1)
	}
	users.Init()
	// pprof 会暴露堆栈、内存与 CPU 采样，默认关闭；仅在显式设置 JIYING_PPROF=1 时挂载。
	if os.Getenv("JIYING_PPROF") == "1" {
		ginpprof.Wrapper(core.Server)
		core.GetMyLog().Warn("pprof 调试端点已启用（/debug/pprof/），请勿暴露到公网")
	} else {
		core.GetMyLog().Info("pprof 未启用；如需调试请设置 JIYING_PPROF=1")
	}
	go monitorGoroutine()

	port := 8080
	if bucketPort := core.BucketApp.GetInt("port"); bucketPort != 0 {
		port = bucketPort
	}
	// 环境变量优先级最高，便于容器编排临时覆盖 config.yaml。
	if v := os.Getenv("JIYING_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil {
			port = p
		}
	}
	bind := core.HTTPBind()
	addr := net.JoinHostPort(bind, strconv.Itoa(port))
	srv := newHTTPServer(addr, core.Server)
	go func() {
		var err error
		if port == 443 {
			certFile := core.BucketApp.GetString("certFile")
			keyFile := core.BucketApp.GetString("keyFile")
			err = srv.ListenAndServeTLS(certFile, keyFile)
		} else {
			core.GetMyLog().Info("Http服务已运行(%s)。", addr)
			err = srv.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			core.GetMyLog().Error("Http服务退出: %v", err)
		}
	}()
	// 收到退出信号后先 Shutdown 停止接收新请求并等待在途请求结束，
	// 再停账号轮询并落盘统计/审计，避免停机窗口内的请求丢失。
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		core.GetMyLog().Info("收到退出信号，正在停止服务")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		core.StopAccountAIPoller()
		core.FlushMsgStats()
		core.FlushAudit()
		core.FlushBucketWrites()
		os.Exit(0)
	}()

	core.LocalIPv4 = utils.GetInternalIP()
	if len(core.LocalIPv4) >= 7 && core.LocalIPv4[:7] == "172.17." {
		host := core.BucketApp.GetString("local_host")
		if utils.IsPrivateIP(host) {
			core.LocalIPv4 = host
		} else {
			core.GetMyLog().Warn("疑似Docker网络地址：%s，无法获取真实内网地址，请在系统管理->系统设置->系统参数中设置本机地址参数。", core.LocalIPv4)
		}
	}
	core.GetMyLog().Info("内网地址：%s 内部端口：%s", core.LocalIPv4, strconv.Itoa(port))

	if !*disableTerminal && *enableTerminal {
		core.GetMyLog().Info("终端交互已启用。")
		reader := bufio.NewReader(os.Stdin)
		for {
			line, _, err := reader.ReadLine()
			if err != nil {
				return
			}
			sender := &core.Faker{}
			sender.Type = 2
			sender.Message = string(line)
			core.Senders <- sender
		}
	}
	if !*disableTerminal && !*enableTerminal {
		core.GetMyLog().Info("终端交互不可用，运行带-t参数即可启用。")
	}

	select {}
}

func flagPassed(name string) bool {
	found := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    256 << 10,
	}
}
