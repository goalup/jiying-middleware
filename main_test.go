package main

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func buildJymw(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "jymw")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func TestCLIReadOnlyHasNoFilesystemSideEffects(t *testing.T) {
	bin := buildJymw(t)
	for _, args := range [][]string{{"-version"}, {"-h"}} {
		empty := t.TempDir()
		cmd := exec.Command(bin, args...)
		cmd.Dir = empty
		cmd.Env = append(os.Environ(),
			"JIYING_RES="+empty,
			"JIYING_DATA="+empty,
			"HOME="+empty,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %v\n%s", args, err, out)
		}
		if args[0] == "-version" {
			text := strings.TrimSpace(string(out))
			if !strings.HasPrefix(text, "jymw ") || strings.Contains(text, "\n") {
				t.Fatalf("-version should print a single version line, got %q", text)
			}
		}
		entries, err := os.ReadDir(empty)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			t.Fatalf("%v created files in empty dir: %s", args, strings.Join(names, ", "))
		}
	}
}

func TestNewHTTPServerHardening(t *testing.T) {
	h := http.NewServeMux()
	srv := newHTTPServer("127.0.0.1:8080", h)
	if srv.Addr != "127.0.0.1:8080" {
		t.Fatalf("Addr = %q", srv.Addr)
	}
	if srv.Handler != h {
		t.Fatal("Handler mismatch")
	}
	if srv.ReadHeaderTimeout != 10*time.Second {
		t.Fatalf("ReadHeaderTimeout = %v", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 60*time.Second {
		t.Fatalf("ReadTimeout = %v", srv.ReadTimeout)
	}
	if srv.IdleTimeout != 120*time.Second {
		t.Fatalf("IdleTimeout = %v", srv.IdleTimeout)
	}
	if srv.MaxHeaderBytes != 256<<10 {
		t.Fatalf("MaxHeaderBytes = %d", srv.MaxHeaderBytes)
	}
	if srv.WriteTimeout != 0 {
		t.Fatalf("WriteTimeout = %v, want 0", srv.WriteTimeout)
	}
}
