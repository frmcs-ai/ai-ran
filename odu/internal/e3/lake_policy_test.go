// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e3

import (
	"bytes"
	"testing"
)

func TestLakeUsesConfiguredULTBRingCapacity(t *testing.T) {
	if _, err := NewLake(0); err == nil {
		t.Fatal("NewLake accepted an absent ring capacity")
	}
	lake, err := NewLake(3)
	if err != nil {
		t.Fatalf("NewLake: %v", err)
	}
	lake.RecordULTB(8, 9, 0x4601, []byte{1, 2, 3, 4, 5})
	dst := make([]byte, 8)
	n, sfn, slot := lake.RecentULTB(dst)
	if n != 3 || sfn != 8 || slot != 9 {
		t.Fatalf("snapshot=(n=%d,sfn=%d,slot=%d), want (3,8,9)", n, sfn, slot)
	}
	if want := []byte{3, 4, 5}; !bytes.Equal(dst[:n], want) {
		t.Fatalf("retained bytes=%v, want %v", dst[:n], want)
	}
}
