package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestAccessLogSkipsNoisyPaths(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(accessLog())
	ok := func(c *gin.Context) { c.String(http.StatusOK, "ok") }
	r.GET("/jiying/api/connect/status", ok)
	r.GET("/assets/app.js", ok)
	r.GET("/logo.png", ok)
	r.GET("/jiying/api/health", ok)

	_ = GetMyLog()
	prevLevel := myLog.logfilelevel
	myLog.logfilelevel = DebugLevel
	t.Cleanup(func() { myLog.logfilelevel = prevLevel })
	ch := subscribeLogs()
	t.Cleanup(func() { unsubscribeLogs(ch) })

	hit := func(path string) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s -> %d", path, w.Code)
		}
	}
	hit("/jiying/api/connect/status")
	hit("/assets/app.js")
	hit("/logo.png")

	deadline := time.Now().Add(80 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case line := <-ch:
			if strings.Contains(line, "gin access") {
				t.Fatalf("skip path logged: %s", line)
			}
		case <-time.After(10 * time.Millisecond):
		}
	}

	hit("/jiying/api/health")
	timeout := time.After(2 * time.Second)
	for {
		select {
		case line := <-ch:
			if strings.Contains(line, "gin access") && strings.Contains(line, "/jiying/api/health") {
				return
			}
		case <-timeout:
			t.Fatal("non-skip path should write an access log")
		}
	}
}
