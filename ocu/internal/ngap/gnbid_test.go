// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package ngap

import "testing"

// The Global gNB ID requires an explicit bit length and rejects missing or
// out-of-range lengths and IDs that do not fit. This is config validation;
// TS 38.413 is absent from the checked-in local spec corpus.
func TestParseGlobalGNBIDLength(t *testing.T) {
	id, err := parseGlobalGNBID("00101/12345/24")
	if err != nil {
		t.Fatalf("explicit: %v", err)
	}
	if id.GNBIDLen != 24 || id.GNBID != 12345 {
		t.Fatalf("explicit parse: len=%d id=%d", id.GNBIDLen, id.GNBID)
	}
	if _, err := parseGlobalGNBID("00101/12345"); err == nil {
		t.Fatal("missing bit length accepted")
	}

	// Explicit lengths across the valid range.
	for _, bits := range []uint8{22, 28, 32} {
		s := "00101/1/" + itoa(int(bits))
		id, err := parseGlobalGNBID(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if id.GNBIDLen != bits {
			t.Fatalf("%s: got len %d", s, id.GNBIDLen)
		}
	}

	// Out-of-range lengths rejected.
	for _, s := range []string{"00101/1/21", "00101/1/33"} {
		if _, err := parseGlobalGNBID(s); err == nil {
			t.Fatalf("%s: expected range error", s)
		}
	}

	// ID that overflows the chosen length rejected: 2^22 in 22 bits.
	if _, err := parseGlobalGNBID("00101/4194304/22"); err == nil {
		t.Fatal("expected overflow error for 2^22 in 22 bits")
	}
	// One below the cap fits.
	if _, err := parseGlobalGNBID("00101/4194303/22"); err != nil {
		t.Fatalf("2^22-1 in 22 bits should fit: %v", err)
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b [4]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}
