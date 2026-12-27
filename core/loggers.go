// loggers.go: 日志订阅、广播、文件/终端级别与控制台日志输出。
package core

import (
	"fmt"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"jiying/middleware/utils"
)

type Loggers struct {
	mu            sync.Mutex
	logfilelevel  int8
	terminallevel int8
	path          string
	filename      string
	file          *os.File
	time          *time.Time
}

const (
	DebugLevel = iota
	InfoLevel
	WarnLevel
	ErrorLevel
	FatalLevel
)

var (
	myLog   Loggers
	getOnce sync.Once
	// loggerNow 可在测试中替换，用于验证跨日轮转只打开一次新文件。
	loggerNow = time.Now
	// logHub 向本机 SSE 订阅者广播日志；订阅者各自持有有界缓冲区，慢客户端只会丢日志，不会阻塞写日志。
	logHub = struct {
		sync.Mutex
		subs map[chan string]struct{}
	}{subs: map[chan string]struct{}{}}
)

func subscribeLogs() chan string {
	ch := make(chan string, 128)
	logHub.Lock()
	logHub.subs[ch] = struct{}{}
	logHub.Unlock()
	return ch
}

func unsubscribeLogs(ch chan string) {
	logHub.Lock()
	if _, ok := logHub.subs[ch]; ok {
		delete(logHub.subs, ch)
		close(ch)
	}
	logHub.Unlock()
}

func broadcastLog(line string) {
	logHub.Lock()
	defer logHub.Unlock()
	for ch := range logHub.subs {
		select {
		case ch <- line:
		default:
		}
	}
}

func GetMyLog() *Loggers {
	getOnce.Do(func() {
		myLog.path = path.Join(utils.GetResHome(), "logs")
		go func() {
			for {
				time.Sleep(2 * time.Hour)
				GetMyLog().Warn("清理日志文件logFiles")
				files, err := os.ReadDir(path.Join(utils.GetResHome(), "logs"))
				if err != nil {
					continue
				}
				threshold := loggerNow().Add(-72*time.Hour).Format("20060102") + ".log"
				for _, f := range files {
					name := f.Name()
					if len(name) > 3 && strings.HasSuffix(name, ".log") && name < threshold {
						os.RemoveAll(path.Join(utils.GetResHome(), "logs", name))
					}
				}
			}
		}()
		if v := os.Getenv("autLogfileLevel"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				if n < 6 {
					myLog.logfilelevel = int8(n)
				} else {
					myLog.logfilelevel = 2
				}
			}
		}
		if v := os.Getenv("autTerminalLevel"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				if n < 6 {
					myLog.terminallevel = int8(n)
				} else {
					myLog.terminallevel = 0
				}
			}
		}
	})
	return &myLog
}

func (l *Loggers) SetLogfileLevel(level int8) {
	l.logfilelevel = level
}

func (l *Loggers) SetPath(p string) {
	l.path = p
}

func (l *Loggers) SetTerminalLevel(level int8) {
	l.terminallevel = level
}

func (l *Loggers) isOneDay() bool {
	if l.time == nil {
		return false
	}
	now, t := loggerNow(), *l.time
	return now.Year() == t.Year() && now.Month() == t.Month() && now.Day() == t.Day()
}

func (l *Loggers) newLoggersFile() {
	t := loggerNow()
	if l.path == "" {
		fmt.Fprintln(os.Stderr, "日志目录未配置")
		l.time = &t
		return
	}
	if err := os.MkdirAll(l.path, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "日志目录创建失败:", l.path, err)
		l.time = &t
		return
	}
	_ = os.Chmod(l.path, 0o700)
	fullPath := path.Join(l.path, t.Format("20060102")+".log")
	w, err := os.OpenFile(fullPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "日志文件打开失败:", fullPath, err)
		l.time = &t
		return
	}
	if l.file != nil {
		l.file.Close()
	}
	l.file = w
	l.time = &t
}

func (l *Loggers) Sync() {
	if l.file != nil {
		l.file.Sync()
	}
}

func (l *Loggers) writeToLoggers(level int, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.isOneDay() {
		l.newLoggersFile()
	}
	var levelChar string
	switch level {
	case 0:
		levelChar = "DEBUG"
	case 1:
		levelChar = "INFO"
	case 2:
		levelChar = "WARN"
	case 3:
		levelChar = "ERROR"
	default:
		levelChar = "LEVEL"
	}
	_, file, line, _ := runtime.Caller(3)
	fn, _ := os.Hostname()
	_ = fn
	logstr := fmt.Sprintf("[[ %s ] [ %s ] [ %s : %d ] %s]", loggerNow().Format("2006-01-02 15:04:05"), levelChar, file, line, sanitizeLogText(redactSecretText(msg)))

	if logHub.subs != nil {
		broadcastLog(logstr)
	}
	if l.logfilelevel <= int8(level) {
		if l.file == nil {
			fmt.Fprintln(os.Stderr, logstr)
		} else if _, err := fmt.Fprintln(l.file, logstr); err != nil {
			fmt.Fprintln(os.Stderr, logstr)
		}
	}
}

// sanitizeLogText 去除换行与其它控制字符，避免用户可控字段伪造日志行。
func sanitizeLogText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' || r == 0x7f || r < 0x20 || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, s)
}

func (l *Loggers) Debug(format string, args ...interface{}) {
	if l.logfilelevel <= DebugLevel {
		l.writeToLoggers(DebugLevel, fmt.Sprintf(format, args...))
	}
}

func (l *Loggers) Info(format string, args ...interface{}) {
	if l.logfilelevel <= InfoLevel {
		l.writeToLoggers(InfoLevel, fmt.Sprintf(format, args...))
	}
}

func (l *Loggers) Warn(format string, args ...interface{}) {
	if l.logfilelevel <= WarnLevel {
		l.writeToLoggers(WarnLevel, fmt.Sprintf(format, args...))
	}
}

func (l *Loggers) Error(format string, args ...interface{}) {
	if l.logfilelevel <= ErrorLevel {
		l.writeToLoggers(ErrorLevel, fmt.Sprintf(format, args...))
	}
}

func (l *Loggers) Debugf(format string, args ...interface{}) {
	if l.logfilelevel <= DebugLevel {
		l.writeToLoggers(DebugLevel, fmt.Sprintf(format, args...))
	}
}

func (l *Loggers) Infof(format string, args ...interface{}) {
	if l.logfilelevel <= InfoLevel {
		l.writeToLoggers(InfoLevel, fmt.Sprintf(format, args...))
	}
}

func (l *Loggers) Warnf(format string, args ...interface{}) {
	if l.logfilelevel <= WarnLevel {
		l.writeToLoggers(WarnLevel, fmt.Sprintf(format, args...))
	}
}

func (l *Loggers) Errorf(format string, args ...interface{}) {
	if l.logfilelevel <= ErrorLevel {
		l.writeToLoggers(ErrorLevel, fmt.Sprintf(format, args...))
	}
}

func initLogger() {
	Server.Group("/sselogs", func(c *gin.Context) {
		// 只信任 TCP 直连来源，避免伪造 X-Forwarded-For 冒充本机。
		if !isLoopbackRemote(c.Request.RemoteAddr) {
			c.AbortWithStatus(403)
			return
		}
		if !CheckCookie(c) {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	}, requireRole(RoleOps), func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		ch := subscribeLogs()
		defer unsubscribeLogs(ch)
		clientGone := c.Request.Context().Done()
		for {
			select {
			case msg, ok := <-ch:
				if !ok {
					return
				}
				c.SSEvent("message", msg)
				c.Writer.Flush()
			case <-clientGone:
				GetMyLog().Warnf("SSE客户端断开")
				return
			}
		}
	})
}
