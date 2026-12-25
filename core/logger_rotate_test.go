package core

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLoggerRotatesOnceAcrossDayBoundary(t *testing.T) {
	dir := t.TempDir()
	day1 := time.Date(2026, 12, 24, 23, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)
	now := day1
	loggerNow = func() time.Time { return now }
	t.Cleanup(func() { loggerNow = time.Now })

	l := &Loggers{path: dir}
	l.Info("day-one")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "20261224.log" {
		t.Fatalf("day1 should write one dated file, got %v", logNames(entries))
	}

	now = day2
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.Info("day-two")
		}()
	}
	wg.Wait()
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("cross-day concurrent writes should open one new file, got %v", logNames(entries))
	}
}

func TestLoggerOpenFailureFallsBackWithoutPanic(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := &Loggers{path: blocked}
	l.Error("should not panic")
}

func logNames(entries []os.DirEntry) []string {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}
