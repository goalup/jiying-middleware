package users

import (
	"os"
	"path/filepath"
	"testing"

	"jiying/middleware/core"
)

func TestValidatePassword(t *testing.T) {
	if err := ValidatePassword("1234567"); err == nil {
		t.Fatal("7 位口令应当被拒绝")
	}
	if err := ValidatePassword("jiying-strong-8"); err != nil {
		t.Fatalf("8 位强口令应当通过: %v", err)
	}
	if err := ValidatePassword(string(make([]byte, 73))); err == nil {
		t.Fatal("超过 72 字节应当被拒绝")
	}
	for _, weak := range []string{"password", "password1", "admin123", "11111111", "aaaaaaaa"} {
		if err := ValidatePassword(weak); err == nil {
			t.Fatalf("常见弱口令 %q 应被拒绝", weak)
		}
	}
	if err := ValidatePassword("Jiying-Strong-2026"); err != nil {
		t.Fatalf("强口令应通过: %v", err)
	}
}

func TestSetPasswordEnforcesPolicy(t *testing.T) {
	u := NewUser()
	if err := u.SetPassword("password1"); err == nil {
		t.Fatal("SetPassword 应拒绝常见弱口令")
	}
	if err := u.SetPassword("Jiying-Strong-2026"); err != nil {
		t.Fatalf("SetPassword 应接受强口令: %v", err)
	}
}

func TestWriteInitialPasswordFilePermissions(t *testing.T) {
	dir := t.TempDir()
	oldHome := core.DataHome
	core.DataHome = dir
	t.Cleanup(func() { core.DataHome = oldHome })
	if err := writeInitialPassword("temporary-secret"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, initialPasswordFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("初始口令文件权限应为 0600, got %04o", got)
	}
}
