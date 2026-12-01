// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import "testing"

func TestParseTACRequiresCanonicalHex(t *testing.T) {
	got, err := parseTAC("000010")
	if err != nil {
		t.Fatalf("canonical TAC: %v", err)
	}
	if got != [3]byte{0, 0, 0x10} {
		t.Fatalf("TAC bytes = %x, want 000010", got)
	}
	for _, value := range []string{"10", "00001", "0000001", "00GG01", ""} {
		if _, err := parseTAC(value); err == nil {
			t.Errorf("non-canonical TAC %q was accepted", value)
		}
	}
}
