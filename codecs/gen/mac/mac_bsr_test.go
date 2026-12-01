// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mac

import (
	"bytes"
	"testing"
)

// Golden vectors from TS 38.321 §6.1.3.1 bit layouts (the same octets
// odu/c/src/mac/mac_codec.c mac_ce_*_bsr_encode emit).
func TestBSRGolden(t *testing.T) {
	// Short BSR: LCG(3)=2 | BS index(5)=10 → 0x4A.
	if got := ShortBSREncode(2, 10); !bytes.Equal(got, []byte{0x4A}) {
		t.Errorf("short BSR: got % X want 4A", got)
	}
	// Long BSR: LCGs 0 and 2 present (bitmap 0x05), indices 20 and 30.
	l := LongBSR{LCGBitmap: 0x05}
	l.BSIndex[0], l.BSIndex[2] = 20, 30
	if got := l.LongBSREncode(); !bytes.Equal(got, []byte{0x05, 20, 30}) {
		t.Errorf("long BSR: got % X want 05 14 1E", got)
	}
}

func TestBSRRoundTrip(t *testing.T) {
	lcg, bs, ok := ShortBSRDecode(ShortBSREncode(7, 31))
	if !ok || lcg != 7 || bs != 31 {
		t.Fatalf("short BSR rt: lcg=%d bs=%d ok=%v", lcg, bs, ok)
	}
	in := LongBSR{LCGBitmap: 0xFF}
	for i := range in.BSIndex {
		in.BSIndex[i] = uint8(i * 10)
	}
	out, ok := LongBSRDecode(in.LongBSREncode())
	if !ok || out != in {
		t.Fatalf("long BSR rt: %+v vs %+v ok=%v", out, in, ok)
	}
	// truncated long BSR (bitmap claims LCGs but no index bytes)
	if _, ok := LongBSRDecode([]byte{0x01}); ok {
		t.Errorf("truncated long BSR should fail")
	}
}
