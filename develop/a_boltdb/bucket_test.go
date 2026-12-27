package a_boltdb

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "w14-boltdb-")
	if err != nil {
		panic(err)
	}
	os.Setenv("JIYING_DATA", dir)
	os.Exit(m.Run())
}

func openBucket(t *testing.T, name string) *Store {
	t.Helper()
	s, err := NewBucket(name, 6)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func diskString(s *Store, key string) (string, bool) {
	raw := s.viewRaw(key)
	if raw == nil {
		return "", false
	}
	var decoded string
	if json.Unmarshal(raw, &decoded) == nil {
		return decoded, true
	}
	return string(raw), true
}

func TestBboltSetGetFlushReload(t *testing.T) {
	s := openBucket(t, "w14-basic")
	if !s.Set("k", "v1") {
		t.Fatal("set failed")
	}
	if got := s.GetString("k"); got != "v1" {
		t.Fatalf("memory get=%q", got)
	}
	Flush()
	got, ok := diskString(s, "k")
	if !ok || got != "v1" {
		t.Fatalf("disk after flush=%q ok=%v", got, ok)
	}
	invalidateCache(s.name)
	if got := s.GetString("k"); got != "v1" {
		t.Fatalf("reload=%q", got)
	}
}

func TestBboltWriteVisibleBeforeFlush(t *testing.T) {
	s := openBucket(t, "w14-mem")
	s.Set("k", "fast")
	if s.GetString("k") != "fast" {
		t.Fatal("write must be visible from cache before flush")
	}
}

func TestBboltAutoFlush(t *testing.T) {
	s := openBucket(t, "w14-auto")
	s.Set("k", "later")
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if got, ok := diskString(s, "k"); ok && got == "later" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("10ms flusher did not persist")
}

func TestBboltGetBytesCopy(t *testing.T) {
	s := openBucket(t, "w14-bytes")
	s.Set("b", "hello")
	got := s.GetBytes("b")
	if len(got) == 0 {
		t.Fatal("empty")
	}
	orig := append([]byte(nil), got...)
	got[0] = 'Z'
	got2 := s.GetBytes("b")
	if bytes.Equal(got, got2) || !bytes.Equal(got2, orig) {
		t.Fatal("GetBytes must return a copy")
	}
}

func TestBboltKeysSortedAndDelete(t *testing.T) {
	s := openBucket(t, "w14-keys")
	s.Set("c", 1)
	s.Set("a", 2)
	s.Set("b", 3)
	keys := s.Keys()
	want := []string{"a", "b", "c"}
	if len(keys) != 3 || keys[0] != "a" || keys[1] != "b" || keys[2] != "c" {
		t.Fatalf("keys=%v want=%v", keys, want)
	}
	s.Delete("b")
	if s.GetInt("b") != 0 {
		t.Fatal("deleted key still present in cache")
	}
	Flush()
	invalidateCache(s.name)
	if s.GetInt("b") != 0 {
		t.Fatal("deleted key reappeared after reload")
	}
	if s.GetInt("a") != 2 {
		t.Fatal("remaining key lost")
	}
}

func TestBboltPush2Array(t *testing.T) {
	s := openBucket(t, "w14-arr")
	s.Push2Array("xs", "a")
	s.Push2Array("xs", "b")
	got := s.GetArray("xs")
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("%#v", got)
	}
}

func TestBboltSharedCacheSameName(t *testing.T) {
	a := openBucket(t, "w14-share")
	b := openBucket(t, "w14-share")
	a.Set("k", "x")
	if b.GetString("k") != "x" {
		t.Fatal("same-name buckets must share cache")
	}
}

func TestBboltFlushFailureRetry(t *testing.T) {
	s := openBucket(t, "w14-fail")
	var n atomic.Int32
	setPersistFailHook(func() error {
		if n.Add(1) == 1 {
			return errors.New("injected")
		}
		return nil
	})
	t.Cleanup(func() { setPersistFailHook(nil) })
	s.Set("k", "ok")
	done := make(chan struct{})
	go func() {
		Flush()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Flush hung after injected persist failure")
	}
	if s.GetString("k") != "ok" {
		t.Fatal("memory lost after failed persist")
	}
	got, ok := diskString(s, "k")
	if !ok || got != "ok" {
		t.Fatalf("disk after retry=%q ok=%v", got, ok)
	}
}

func TestBboltFlushErrReportsPersistentFailure(t *testing.T) {
	s := openBucket(t, "w14-flush-err")
	setPersistFailHook(func() error { return errors.New("injected") })
	t.Cleanup(func() { setPersistFailHook(nil) })
	s.Set("k", "retry")
	if err := FlushErr(); err == nil {
		t.Fatal("persistent flush failure must be reported")
	}
	if got := s.GetString("k"); got != "retry" {
		t.Fatalf("failed flush lost cached value: %q", got)
	}
	setPersistFailHook(nil)
	if err := FlushErr(); err != nil {
		t.Fatal("before retry failed: " + err.Error())
	}
	got, ok := diskString(s, "k")
	if !ok || got != "retry" {
		t.Fatalf("retry did not persist: %q ok=%v", got, ok)
	}
}

func TestBboltConcurrentSetGet(t *testing.T) {
	s := openBucket(t, "w14-conc")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s.Set("k", i)
			_ = s.GetInt("k")
			_ = s.Keys()
		}(i)
	}
	wg.Wait()
	Flush()
	if s.GetString("k") == "" {
		t.Fatal("concurrent writes lost")
	}
}

func TestBboltMigrateTo(t *testing.T) {
	src := openBucket(t, "w14-mig-src")
	dst := openBucket(t, "w14-mig-dst")
	src.Set("only", "yes")
	dst.Set("only", "keep")
	src.Set("new", "n")
	n := src.MigrateTo(dst)
	if n != 1 {
		t.Fatalf("moved=%d", n)
	}
	if dst.GetString("only") != "keep" {
		t.Fatal("existing key overwritten")
	}
	if dst.GetString("new") != "n" {
		t.Fatal("missing migrated key")
	}
}

func TestBboltTypes(t *testing.T) {
	s := openBucket(t, "w14-types")
	s.Set("i", 42)
	s.Set("i64", int64(99))
	s.Set("u", uint64(7))
	s.Set("b", true)
	s.Set("f", 1.5)
	if s.GetInt("i") != 42 || s.GetInt64("i64") != 99 || s.GetUint64("u") != 7 {
		t.Fatal("int getters")
	}
	if !s.GetBool("b") || s.GetFloat64("f") != 1.5 {
		t.Fatal("bool/float getters")
	}
}

func TestBboltSetRejectsWrongArity(t *testing.T) {
	s := openBucket(t, "w14-arity")
	if s.Set("k") {
		t.Fatal("Set with no value should fail")
	}
}
