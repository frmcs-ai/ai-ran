// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mac

import (
	"bytes"
	"testing"
)

func TestSubheaderCCCH(t *testing.T) {
	// CCCH (variable, LCID 0) with a 6-octet SDU → [0x00][0x06].
	sh := SubheaderEncode(LCIDCCCH, 6)
	if !bytes.Equal(sh, []byte{0x00, 0x06}) {
		t.Fatalf("CCCH subheader = % x, want 00 06", sh)
	}
	// 300-octet DCCH SDU → F=1, 16-bit L.
	sh = SubheaderEncode(LCIDSRB1, 300)
	if !bytes.Equal(sh, []byte{0x41, 0x01, 0x2c}) {
		t.Fatalf("SRB1 long subheader = % x, want 41 01 2c", sh)
	}
}

func TestPDURoundTrip(t *testing.T) {
	elems := []Element{
		{LCID: LCIDCCCH, SDU: []byte{1, 2, 3, 4, 5, 6}},
		{LCID: LCIDSRB1, SDU: bytes.Repeat([]byte{0xAB}, 40)},
	}
	pdu := PDUEncode(elems)
	got, err := PDUParse(pdu)
	if err != nil {
		t.Fatalf("PDUParse: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d elements, want 2", len(got))
	}
	for i := range elems {
		if got[i].LCID != elems[i].LCID || !bytes.Equal(got[i].SDU, elems[i].SDU) {
			t.Fatalf("element %d mismatch: %+v vs %+v", i, got[i], elems[i])
		}
	}
}

func TestRARRoundTrip(t *testing.T) {
	in := RAR{RAPID: 17, TimingAdvance: 0x2A, ULGrant: 0, TempCRNTI: 0x4601}
	b := RAREncode(in)
	if len(b) != 8 {
		t.Fatalf("RAR len = %d, want 8", len(b))
	}
	// Subheader E=0,T=1,RAPID=17 → 0x40|17 = 0x51.
	if b[0] != 0x51 {
		t.Fatalf("RAR subheader = %#x, want 0x51", b[0])
	}
	// TC-RNTI in the last two octets, big-endian.
	if b[6] != 0x46 || b[7] != 0x01 {
		t.Fatalf("TC-RNTI octets = %#x %#x, want 0x46 0x01", b[6], b[7])
	}
	out, ok := RARParse(b)
	if !ok {
		t.Fatalf("RARParse: not a RAR")
	}
	if out.RAPID != in.RAPID || out.TempCRNTI != in.TempCRNTI || out.TimingAdvance != in.TimingAdvance {
		t.Fatalf("RAR round-trip mismatch: %+v vs %+v", out, in)
	}
}
