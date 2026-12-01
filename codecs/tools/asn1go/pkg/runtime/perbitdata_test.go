// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runtime

import (
	"testing"
)

func TestConstrainedWholeRoundTrip(t *testing.T) {
	cases := []struct{ value, lb, ub int64 }{
		{42, 0, 100},
		{-7, -10, 10},
		{0, 0, 0},      // range 1 → 0 bits
		{255, 0, 255},  // boundary: rng=256 (byte-aligned)
		{1000, 0, 65535}, // 16-bit
		{1 << 20, 0, 1 << 24}, // indefinite length
	}
	for _, aligned := range []bool{true, false} {
		for _, c := range cases {
			w := NewWriter(aligned)
			if err := w.PutConstrainedWhole(c.value, c.lb, c.ub); err != nil {
				t.Fatalf("aligned=%v Put %+v: %v", aligned, c, err)
			}
			r := NewReader(w.Bytes(), aligned)
			got, err := r.GetConstrainedWhole(c.lb, c.ub)
			if err != nil {
				t.Fatalf("aligned=%v Get %+v: %v", aligned, c, err)
			}
			if got != c.value {
				t.Errorf("aligned=%v roundtrip %+v: got %d", aligned, c, got)
			}
		}
	}
}

func TestConstrainedWholeOutOfRange(t *testing.T) {
	w := NewWriter(true)
	if err := w.PutConstrainedWhole(101, 0, 100); err == nil {
		t.Errorf("expected out-of-range error")
	}
}

func TestUnconstrainedWholeRoundTrip(t *testing.T) {
	cases := []int64{0, 1, -1, 127, -128, 1 << 20, -(1 << 20)}
	for _, aligned := range []bool{true, false} {
		for _, v := range cases {
			w := NewWriter(aligned)
			if err := w.PutUnconstrainedWhole(v); err != nil {
				t.Fatalf("aligned=%v Put %d: %v", aligned, v, err)
			}
			r := NewReader(w.Bytes(), aligned)
			got, err := r.GetUnconstrainedWhole()
			if err != nil {
				t.Fatalf("aligned=%v Get %d: %v", aligned, v, err)
			}
			if got != v {
				t.Errorf("aligned=%v: got %d want %d", aligned, got, v)
			}
		}
	}
}

func TestGetUnconstrainedWholeRejectsZeroLength(t *testing.T) {
	// A length-determinant of 0 should reject — would otherwise
	// trigger the underflow at (v >> (n-1)) in the old code.
	w := NewWriter(true)
	// Manually craft: short-form length determinant = 0 (1 bit "0" + 7-bit 0)
	_ = w.PutBits(0, 8)
	r := NewReader(w.Bytes(), true)
	if _, err := r.GetUnconstrainedWhole(); err == nil {
		t.Errorf("expected zero-length rejection")
	}
}

func TestSignedMinOctetsBoundaries(t *testing.T) {
	cases := []struct {
		v        int64
		expected int
	}{
		{0, 1},
		{127, 1},
		{128, 2},
		{-128, 1},
		{-129, 2},
		{32767, 2},
		{32768, 3},
		{-32768, 2},
	}
	for _, c := range cases {
		if got := signedMinOctets(c.v); got != c.expected {
			t.Errorf("signedMinOctets(%d) = %d, want %d", c.v, got, c.expected)
		}
	}
}

func TestAlignReadToByteBoundsCheck(t *testing.T) {
	// Build a 5-bit buffer (NumBits=5) and try to align past it.
	w := NewWriter(true)
	_ = w.PutBits(0b11111, 5)
	r := &PerBitData{Buffer: w.Bytes(), NumBits: 5, Aligned: true}
	r.Pos = 5
	if err := r.AlignReadToByte(); err == nil {
		t.Errorf("expected out-of-data error when aligning past NumBits")
	}
}

func TestLengthDeterminantRoundTrip(t *testing.T) {
	cases := []uint64{0, 1, 127, 128, 16383, 16384, 100000}
	for _, aligned := range []bool{true, false} {
		for _, n := range cases {
			if aligned && n >= 16384 {
				// 16384+ requires fragmentation, which the bare
				// PutLengthDeterminant rejects — covered separately.
				continue
			}
			w := NewWriter(aligned)
			if err := w.PutLengthDeterminant(n, 0, 0, false); err != nil {
				if n >= 16384 {
					continue // expected for the !ubKnown long form fragmentation
				}
				t.Fatalf("aligned=%v n=%d: %v", aligned, n, err)
			}
			r := NewReader(w.Bytes(), aligned)
			got, err := r.GetLengthDeterminant(0, 0, false)
			if err != nil {
				t.Fatalf("aligned=%v decode n=%d: %v", aligned, n, err)
			}
			if got != n {
				t.Errorf("aligned=%v roundtrip n=%d got %d", aligned, n, got)
			}
		}
	}
}
