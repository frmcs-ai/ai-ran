// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pdcp

import (
	"bytes"
	"testing"
)

// Golden vectors from TS 38.323 §6.2.2 (the same octets
// ocu/c/src/pdcp/pdcp_codec.c pdcp_data_encode emits).
func TestEncodeGolden(t *testing.T) {
	data := []byte{0xAA, 0xBB}
	// DRB SN12: D/C=1 | R(3) | SN[11:8]=0x1 → 0x81; SN[7:0]=0x23.
	if got, _ := DRBEncode(SN12, 0x123, data, nil); !bytes.Equal(got, []byte{0x81, 0x23, 0xAA, 0xBB}) {
		t.Errorf("drb sn12: got % X", got)
	}
	// DRB SN18: D/C=1 | R(5) | SN[17:16]=0x1 → 0x81; SN[15:8]=0x23; SN[7:0]=0x45.
	if got, _ := DRBEncode(SN18, 0x12345, data, nil); !bytes.Equal(got, []byte{0x81, 0x23, 0x45, 0xAA, 0xBB}) {
		t.Errorf("drb sn18: got % X", got)
	}
	// SRB SN12 (no D/C): R(4)|SN[11:8]=0x1 → 0x01; SN[7:0]=0x23; + 4B MAC-I.
	got, _ := SRBEncode(0x123, data, [4]byte{0xDE, 0xAD, 0xBE, 0xEF})
	if !bytes.Equal(got, []byte{0x01, 0x23, 0xAA, 0xBB, 0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Errorf("srb: got % X", got)
	}
}

func TestRoundTrip(t *testing.T) {
	data := []byte{0x01, 0x02, 0x03, 0x04}
	// DRB, both SN sizes, without MAC-I.
	for _, sz := range []SNSize{SN12, SN18} {
		maxSN := uint32(0xFFF)
		if sz == SN18 {
			maxSN = 0x3FFFF
		}
		pdu, err := DRBEncode(sz, maxSN, data, nil)
		if err != nil {
			t.Fatalf("sn%d encode: %v", sz, err)
		}
		h, d, err := DRBDecode(sz, false, pdu)
		if err != nil || !h.DC || h.SN != maxSN || h.MACI != nil || !bytes.Equal(d, data) {
			t.Fatalf("sn%d rt: h=%+v d=% X err=%v", sz, h, d, err)
		}
	}
	// DRB with a MAC-I trailer.
	mac := []byte{0x11, 0x22, 0x33, 0x44}
	pdu, _ := DRBEncode(SN12, 7, data, mac)
	h, d, err := DRBDecode(SN12, true, pdu)
	if err != nil || h.SN != 7 || !bytes.Equal(d, data) || !bytes.Equal(h.MACI, mac) {
		t.Fatalf("mac-i rt: h=%+v d=% X err=%v", h, d, err)
	}
	// SRB round-trip.
	spdu, _ := SRBEncode(9, data, [4]byte{0xAB, 0xCD, 0xEF, 0x01})
	sh, sd, err := SRBDecode(spdu)
	if err != nil || sh.SN != 9 || !bytes.Equal(sd, data) || !bytes.Equal(sh.MACI, []byte{0xAB, 0xCD, 0xEF, 0x01}) {
		t.Fatalf("srb rt: h=%+v d=% X err=%v", sh, sd, err)
	}
}

func TestErrors(t *testing.T) {
	if _, err := DRBEncode(SN12, 0x1000, nil, nil); err != ErrRange { // 12-bit max is 0xFFF
		t.Errorf("sn12 range: %v", err)
	}
	if _, _, err := DRBDecode(SN18, false, []byte{0x00}); err != ErrShort {
		t.Errorf("short sn18: %v", err)
	}
	if _, _, err := DRBDecode(SN12, true, []byte{0x81, 0x23, 0x01}); err != ErrShort { // needs 4B MAC-I
		t.Errorf("missing mac-i: %v", err)
	}
}
