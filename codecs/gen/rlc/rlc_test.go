// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rlc

import (
	"bytes"
	"testing"
)

// Golden vectors hand-derived from the TS 38.322 §6.2.2 bit layouts (the
// same octets odu/c/src/rlc/rlc_codec.c emits), so the Go emulator and the
// C DU RLC interop byte-for-byte.
func TestEncodeGolden(t *testing.T) {
	cases := []struct {
		name string
		got  []byte
		want []byte
	}{
		{"umd-complete", UMDEncodeComplete([]byte{0xAB, 0xCD}), []byte{0x00, 0xAB, 0xCD}},
		{"umd-first-sn6", must(UMDEncodeFirst(UMSN6, 5, []byte{0xAA})), []byte{0x45, 0xAA}},
		{"umd-first-sn12", must(UMDEncodeFirst(UMSN12, 0x123, []byte{0xAA})), []byte{0x41, 0x23, 0xAA}},
		{"umd-last-sn6-so", must(UMDEncodeWithSO(UMSN6, SILast, 5, 0x0102, []byte{0xBB})), []byte{0x85, 0x01, 0x02, 0xBB}},
		{"umd-mid-sn12-so", must(UMDEncodeWithSO(UMSN12, SIMiddle, 0x123, 0x0102, []byte{0xBB})), []byte{0xC1, 0x23, 0x01, 0x02, 0xBB}},
		{"amd-sn12-poll", must(AMDEncode(AMSN12, AMHeader{DC: true, P: true, SI: SIComplete, SN: 0x123}, []byte{0xCC})), []byte{0xC1, 0x23, 0xCC}},
		{"amd-sn18-last-so", must(AMDEncode(AMSN18, AMHeader{DC: true, SI: SILast, SN: 0x12345, SO: 0x0607}, []byte{0xDD})), []byte{0xA1, 0x23, 0x45, 0x06, 0x07, 0xDD}},
	}
	for _, c := range cases {
		if !bytes.Equal(c.got, c.want) {
			t.Errorf("%s: got % X, want % X", c.name, c.got, c.want)
		}
	}
}

func TestUMDRoundTrip(t *testing.T) {
	data := []byte{0xDE, 0xAD, 0xBE, 0xEF}
	// complete
	if h, d, err := UMDDecode(UMSN12, UMDEncodeComplete(data)); err != nil ||
		h.SI != SIComplete || h.HasSN || h.HasSO || h.HdrLen != 1 || !bytes.Equal(d, data) {
		t.Fatalf("complete: h=%+v d=% X err=%v", h, d, err)
	}
	// first, both SN sizes
	for _, sz := range []UMSNSize{UMSN6, UMSN12} {
		pdu := must(UMDEncodeFirst(sz, 0x2A, data))
		h, d, err := UMDDecode(sz, pdu)
		if err != nil || h.SI != SIFirst || !h.HasSN || h.HasSO || h.SN != 0x2A || !bytes.Equal(d, data) {
			t.Fatalf("first sn%d: h=%+v d=% X err=%v", sz, h, d, err)
		}
	}
	// last/middle with SO
	for _, si := range []SI{SILast, SIMiddle} {
		pdu := must(UMDEncodeWithSO(UMSN12, si, 0x2A, 0x1234, data))
		h, d, err := UMDDecode(UMSN12, pdu)
		if err != nil || h.SI != si || !h.HasSO || h.SN != 0x2A || h.SO != 0x1234 || !bytes.Equal(d, data) {
			t.Fatalf("so si=%d: h=%+v d=% X err=%v", si, h, d, err)
		}
	}
}

func TestAMDRoundTrip(t *testing.T) {
	data := []byte{0x01, 0x02, 0x03}
	for _, sz := range []AMSNSize{AMSN12, AMSN18} {
		maxSN := uint32(0xFFF)
		if sz == AMSN18 {
			maxSN = 0x3FFFF
		}
		in := AMHeader{DC: true, P: true, SI: SILast, SN: maxSN, SO: 0xABCD}
		pdu, err := AMDEncode(sz, in, data)
		if err != nil {
			t.Fatalf("sn%d encode: %v", sz, err)
		}
		h, d, err := AMDDecode(sz, pdu)
		if err != nil || !h.DC || !h.P || h.SI != SILast || h.SN != maxSN || h.SO != 0xABCD || !bytes.Equal(d, data) {
			t.Fatalf("sn%d: h=%+v d=% X err=%v", sz, h, d, err)
		}
	}
}

func TestErrors(t *testing.T) {
	if _, err := UMDEncodeFirst(UMSN6, 0x40, nil); err != ErrRange { // 6-bit max is 0x3F
		t.Errorf("UMSN6 range: %v", err)
	}
	if _, err := UMDEncodeWithSO(UMSN12, SIFirst, 1, 0, nil); err != ErrSI { // SO only for last/middle
		t.Errorf("SO with SIFirst: %v", err)
	}
	if _, err := AMDEncode(AMSN12, AMHeader{DC: false}, nil); err != ErrSI { // data PDU needs D/C=1
		t.Errorf("AMD DC=0: %v", err)
	}
	if _, _, err := UMDDecode(UMSN12, nil); err != ErrShort {
		t.Errorf("empty decode: %v", err)
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
