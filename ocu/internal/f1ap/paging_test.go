// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"bytes"
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// TestBuildRANUEPagingIdentity_RoundTrip packs a 40-bit I-RNTI into
// the PagingIdentity choice (TS 38.473 §9.3.1.62) and round-trips it
// through APER inside a full Paging PDU body.
func TestBuildRANUEPagingIdentity_RoundTrip(t *testing.T) {
	const irnti = uint64(0x1122334455)
	pi := BuildRANUEPagingIdentity(irnti)
	if pi.Present != f1apgen.PagingIdentityPresentRANUEPagingIdentity || pi.RANUEPagingIdentity == nil {
		t.Fatal("PagingIdentity not on the RANUEPagingIdentity arm")
	}
	if got, want := pi.RANUEPagingIdentity.IRNTI.Bytes, []byte{0x11, 0x22, 0x33, 0x44, 0x55}; !bytes.Equal(got, want) {
		t.Fatalf("I-RNTI bytes: got %x, want %x", got, want)
	}
	if pi.RANUEPagingIdentity.IRNTI.BitLength != 40 {
		t.Fatalf("I-RNTI bits: got %d, want 40", pi.RANUEPagingIdentity.IRNTI.BitLength)
	}

	// On-air round-trip: Paging with the PagingIdentity IE (§9.2.3.1).
	pdu := &f1apgen.Paging{}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.PagingIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdPagingIdentity),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.PagingIEsValue{
			Present:        f1apgen.PagingIEsValuePresentPagingIdentity,
			PagingIdentity: pi,
		},
	})
	raw, err := pdu.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal Paging: %v", err)
	}
	var back f1apgen.Paging
	if err := back.UnmarshalAPER(raw); err != nil {
		t.Fatalf("unmarshal Paging: %v", err)
	}
	var found bool
	for _, ie := range back.ProtocolIEs {
		if ie.Value.Present == f1apgen.PagingIEsValuePresentPagingIdentity &&
			ie.Value.PagingIdentity != nil &&
			ie.Value.PagingIdentity.RANUEPagingIdentity != nil {
			found = true
			if got := ie.Value.PagingIdentity.RANUEPagingIdentity.IRNTI.Bytes; !bytes.Equal(got, []byte{0x11, 0x22, 0x33, 0x44, 0x55}) {
				t.Errorf("decoded I-RNTI: got %x", got)
			}
		}
	}
	if !found {
		t.Fatal("decoded Paging missing RANUEPagingIdentity")
	}
}
