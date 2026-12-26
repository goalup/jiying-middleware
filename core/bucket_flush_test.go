package core

import "testing"

func TestBucketFlushWritesPersists(t *testing.T) {
	t.Setenv("JIYING_DATA", t.TempDir())
	old := BucketApp
	t.Cleanup(func() { BucketApp = old })
	b, err := MakeBucket("w14-core-flush", 6)
	if err != nil {
		t.Fatal(err)
	}
	BucketApp = b
	if !b.Set("hello", "world") {
		t.Fatal("set")
	}
	FlushBucketWrites()
	if b.GetString("hello") != "world" {
		t.Fatal("value lost after FlushBucketWrites")
	}
}
