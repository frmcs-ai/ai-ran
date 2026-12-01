// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import "testing"

func TestUEAssociatedStreamUsesConfiguredPool(t *testing.T) {
	const streams = uint16(4)
	want := []uint16{1, 2, 3, 1, 2, 3}
	for i, expected := range want {
		ueID := UEID(i + 1)
		if got := ueAssociatedStream(ueID, streams); got != expected {
			t.Fatalf("ueAssociatedStream(%d, %d)=%d, want %d", ueID, streams, got, expected)
		}
	}
}

func TestUEAssociatedStreamFailsClosedWithoutSeparateUEStream(t *testing.T) {
	for _, streams := range []uint16{0, 1} {
		if got := ueAssociatedStream(1, streams); got != 0 {
			t.Fatalf("ueAssociatedStream(1, %d)=%d, want reserved stream 0 fail-closed result", streams, got)
		}
	}
	if got := ueAssociatedStream(0, 8); got != 0 {
		t.Fatalf("ueAssociatedStream(0, 8)=%d, want 0", got)
	}
}
