package a_boltdb

import "testing"

func BenchmarkStoreSet(b *testing.B) {
	s, err := NewBucket("w14-bench-set", 6)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !s.Set("k", i) {
			b.Fatal("set")
		}
	}
}

func BenchmarkStoreGetString(b *testing.B) {
	s, err := NewBucket("w14-bench-get", 6)
	if err != nil {
		b.Fatal(err)
	}
	s.Set("k", "value")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if s.GetString("k") != "value" {
			b.Fatal("get")
		}
	}
}
