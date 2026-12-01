// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"testing"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

func encodeCounterCheck(t *testing.T, mn, sn uint32, bearers []BearerCount) []byte {
	t.Helper()
	pdu := BuildSNodeCounterCheckRequest(mn, sn, bearers)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcSNCounterCheck, CriticalityReject, pdu)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return dec.Body
}

// TestSNodeCounterCheck_RoundTripAndVerify covers the Ph 63 SN-side
// verification: matching counts stay quiet, a reported COUNT ahead
// of the local data path flags a mismatch.
func TestSNodeCounterCheck_RoundTripAndVerify(t *testing.T) {
	p := newTestPeer()
	local := map[uint8][2]uint32{
		1: {100, 200}, // ul, dl
		2: {50, 60},
	}
	p.SetPDCPCountSource(func(snUE uint32, drb uint8) (uint32, uint32, bool) {
		if snUE != 44 {
			return 0, 0, false
		}
		c, ok := local[drb]
		return c[0], c[1], ok
	})
	var mismatches []uint8
	p.OnCounterCheckMismatch(func(_ uint32, drb uint8) {
		mismatches = append(mismatches, drb)
	})

	// DRB 1 matches (reported <= local); DRB 2 is ahead on DL.
	body := encodeCounterCheck(t, 33, 44, []BearerCount{
		{DRBID: 1, UL: 100, DL: 200},
		{DRBID: 2, UL: 50, DL: 999},
	})
	if err := p.HandleSNodeCounterCheckRequest(0, body); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if len(mismatches) != 1 || mismatches[0] != 2 {
		t.Errorf("mismatches: got %v, want [2]", mismatches)
	}
}

// TestBuildSNodeCounterCheckRequest_IEs pins the §9.1.2.19 IE list.
func TestBuildSNodeCounterCheckRequest_IEs(t *testing.T) {
	body := encodeCounterCheck(t, 33, 44, []BearerCount{{DRBID: 3, UL: 1, DL: 2}})
	var back xnapgen.SNodeCounterCheckRequest
	if err := back.UnmarshalAPER(body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var ids []uint32
	var bearers int
	for _, ie := range back.ProtocolIEs {
		if ie.Value.NGRANnodeUEXnAPID != nil {
			ids = append(ids, uint32(int64(*ie.Value.NGRANnodeUEXnAPID)))
		}
		if ie.Value.BearersSubjectToCounterCheckList != nil {
			l := *ie.Value.BearersSubjectToCounterCheckList
			bearers = len(l)
			if l[0].DrbID != 3 || l[0].UlCount != 1 || l[0].DlCount != 2 {
				t.Errorf("bearer item wrong: %+v", l[0])
			}
		}
	}
	if len(ids) != 2 || ids[0] != 33 || ids[1] != 44 {
		t.Errorf("UE XnAP IDs: got %v, want [33 44]", ids)
	}
	if bearers != 1 {
		t.Errorf("bearers: got %d, want 1", bearers)
	}
}
