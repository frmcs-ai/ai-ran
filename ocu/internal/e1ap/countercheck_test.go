// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"testing"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// TestGNBCUUPCounterCheck_RoundTrip verifies the §8.3.4 report
// carries full 32-bit COUNTs (18-bit SN + HFN split) through APER.
func TestGNBCUUPCounterCheck_RoundTrip(t *testing.T) {
	in := []DRBCount{
		{PDUSessionID: 1, DRBID: 1, UL: 0x0004_0001, DL: 0xFFFF_FFFF},
		{PDUSessionID: 1, DRBID: 2, UL: 7, DL: 9},
	}
	pdu := BuildGNBCUUPCounterCheckRequest(7, 9, in)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcGNBCUUPCounterCheck, CriticalityReject, pdu)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var back e1apgen.GNBCUUPCounterCheckRequest
	if err := back.UnmarshalAPER(dec.Body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var out []DRBCount
	var cucp UEID
	for _, ie := range back.ProtocolIEs {
		switch ie.Value.Present {
		case e1apgen.GNBCUUPCounterCheckRequestIEsValuePresentGNBCUCPUEE1APID:
			cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
		case e1apgen.GNBCUUPCounterCheckRequestIEsValuePresentSystemGNBCUUPCounterCheckRequest:
			out = parseCounterCheckDRBs(ie.Value.SystemGNBCUUPCounterCheckRequest)
		}
	}
	if cucp != 7 {
		t.Errorf("cucp: got %d, want 7", cucp)
	}
	if len(out) != 2 {
		t.Fatalf("drbs: got %d, want 2", len(out))
	}
	for i := range in {
		if out[i] != inCopyNoExt(in[i]) {
			t.Errorf("drb %d: got %+v, want %+v", i, out[i], in[i])
		}
	}
}

func inCopyNoExt(d DRBCount) DRBCount { return d }

// TestPDCPCountSplit pins the 18-bit SN / HFN boundary.
func TestPDCPCountSplit(t *testing.T) {
	for _, c := range []uint32{0, 1, 0x3FFFF, 0x40000, 0xFFFFFFFF} {
		if got := u32FromPDCPCount(pdcpCountFromU32(c)); got != c {
			t.Errorf("COUNT %#x round-trips to %#x", c, got)
		}
	}
}
