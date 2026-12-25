package users

import (
	"testing"

	"jiying/middleware/core"
)

func TestInitIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JIYING_RES", dir)
	t.Setenv("JIYING_DATA", dir)
	t.Setenv("JIYING_ADMIN_PASSWORD", "Jiying-Strong-2026")
	core.DataHome = dir
	Init()
	Init()
	if Count() != 1 {
		t.Fatalf("Init should create one admin once, got %d", Count())
	}
	if GetUser("admin") == nil {
		t.Fatal("admin user missing after Init")
	}
}
