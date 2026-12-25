package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func readLoggerDir(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
	}
	return b.String()
}

func TestPanicRecoveryLogsAndReturnsJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	logger := &Loggers{path: dir}
	engine := gin.New()
	engine.Use(panicRecoveryWithLogger(logger))
	engine.GET("/panic", func(c *gin.Context) {
		panic("Authorization: Bearer sk-panic-secret-123456 token=query-secret-123456 boom")
	})
	engine.GET("/ok", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/panic", nil)
	req.Header.Set("Authorization", "Bearer header-secret-123456")
	req.Header.Set("Cookie", "jiying_session=cookie-secret-123456")
	engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic route want 500, got %d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json: %v body=%s", err, rec.Body.String())
	}
	if body["code"] != float64(500) || body["message"] != "服务器内部错误" {
		t.Fatalf("unexpected json: %#v", body)
	}

	logger.Sync()
	logged := readLoggerDir(t, dir)
	if logged == "" {
		t.Fatal("expected panic log file")
	}
	if !strings.Contains(logged, "panic recovered") {
		t.Fatalf("log missing panic recovered: %s", logged)
	}
	if !strings.Contains(logged, "boom") {
		t.Fatalf("log missing panic text: %s", logged)
	}
	if !strings.Contains(logged, "TestPanicRecoveryLogsAndReturnsJSON") && !strings.Contains(logged, "recovery_test.go") {
		t.Fatalf("log missing stack clue: %s", logged)
	}
	for _, secret := range []string{
		"sk-panic-secret-123456",
		"query-secret-123456",
		"header-secret-123456",
		"cookie-secret-123456",
	} {
		if strings.Contains(logged, secret) {
			t.Fatalf("log leaked %s: %s", secret, logged)
		}
	}

	okRec := httptest.NewRecorder()
	okReq := httptest.NewRequest(http.MethodGet, "/ok", nil)
	engine.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("follow-up route want 200, got %d", okRec.Code)
	}
}

func TestPanicRecoveryRethrowsErrAbortHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	logger := &Loggers{path: dir}
	engine := gin.New()
	engine.Use(panicRecoveryWithLogger(logger))
	engine.GET("/abort", func(c *gin.Context) {
		panic(http.ErrAbortHandler)
	})

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/abort", nil)
		engine.ServeHTTP(rec, req)
	}()
	if recovered != http.ErrAbortHandler {
		t.Fatalf("want http.ErrAbortHandler, got %#v", recovered)
	}
	logger.Sync()
	if logged := readLoggerDir(t, dir); strings.Contains(logged, "panic recovered") {
		t.Fatalf("ErrAbortHandler must not write error log: %s", logged)
	}
}

func TestPanicRecoveryDoesNotRewriteCommittedResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	logger := &Loggers{path: dir}
	engine := gin.New()
	engine.Use(panicRecoveryWithLogger(logger))
	engine.GET("/partial", func(c *gin.Context) {
		c.String(http.StatusOK, "already-written")
		panic("after write")
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/partial", nil)
	engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("committed response want 200, got %d", rec.Code)
	}
	if rec.Body.String() != "already-written" {
		t.Fatalf("body overwritten: %q", rec.Body.String())
	}
	logger.Sync()
	if logged := readLoggerDir(t, dir); !strings.Contains(logged, "panic recovered") || !strings.Contains(logged, "after write") {
		t.Fatalf("still want panic log: %s", logged)
	}
}
