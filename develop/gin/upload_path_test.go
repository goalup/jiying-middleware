package gin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafeJoinUnderRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	good := map[string]string{
		"":            root,
		"sub":         filepath.Join(root, "sub"),
		"sub/nested/": filepath.Join(root, "sub", "nested"),
		"./sub":       filepath.Join(root, "sub"),
	}
	for in, want := range good {
		got, ok := safeJoinUnder(root, in)
		if !ok || got != want {
			t.Fatalf("safeJoinUnder(%q)=%q,%v want %q", in, got, ok, want)
		}
	}
	bad := []string{"../etc", "sub/../../etc", "..", "a/../../b", "dir\\..\\..\\x", "a\x00b", "/", "/etc/passwd", "%2e%2e/etc"}
	for _, in := range bad {
		if got, ok := safeJoinUnder(root, in); ok {
			t.Fatalf("应拒绝路径 %q，得到 %q", in, got)
		}
	}
}

func TestSafeJoinUnderRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got, ok := safeJoinUnder(root, "link/escape.txt"); ok {
		t.Fatalf("symlink escape should be rejected, got %q", got)
	}
	if got, ok := safeJoinUnder(root, "newdir/file.txt"); !ok || got != filepath.Join(root, "newdir", "file.txt") {
		t.Fatalf("non-existent child under root should be allowed: %q %v", got, ok)
	}
}

func TestSafeUploadName(t *testing.T) {
	if name, ok := safeUploadName("../../evil.js", ".js"); !ok || name != "evil.js" {
		t.Fatalf("应只保留文件名: %q %v", name, ok)
	}
	if name, ok := safeUploadName("a/b.js", ".js"); !ok || name != "b.js" {
		t.Fatalf("带目录的文件名应只保留 basename: %q %v", name, ok)
	}
	for _, in := range []string{"", ".", "..", "evil.sh", "evil", "evil.js.php"} {
		if _, ok := safeUploadName(in, ".js"); ok {
			t.Fatalf("应拒绝文件名 %q", in)
		}
	}
}
