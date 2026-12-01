// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"testing"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// TestPDUSessionModifyResponseRoundTrip — the modify response encodes as
// a valid successful outcome and decodes back with the UE NGAP ID pair.
func TestPDUSessionModifyResponseRoundTrip(t *testing.T) {
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcPDUSessionResourceModify,
		CriticalityReject, buildPDUSessionResourceModifyResponse(7, 42))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resp := &ngapgen.PDUSessionResourceModifyResponse{}
	if err := resp.UnmarshalAPER(dec.Body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	assertUEIDs(t, resp.ProtocolIEs)
}

// TestPDUSessionReleaseResponseRoundTrip — same for the release response.
func TestPDUSessionReleaseResponseRoundTrip(t *testing.T) {
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcPDUSessionResourceRelease,
		CriticalityReject, buildPDUSessionResourceReleaseResponse(7, 42))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resp := &ngapgen.PDUSessionResourceReleaseResponse{}
	if err := resp.UnmarshalAPER(dec.Body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	assertReleaseUEIDs(t, resp.ProtocolIEs)
}

func assertUEIDs(t *testing.T, ies []ngapgen.PDUSessionResourceModifyResponseIEsEntry) {
	t.Helper()
	var ran, amf int64 = -1, -1
	for _, ie := range ies {
		if ie.Value.RANUENGAPID != nil {
			ran = int64(*ie.Value.RANUENGAPID)
		}
		if ie.Value.AMFUENGAPID != nil {
			amf = int64(*ie.Value.AMFUENGAPID)
		}
	}
	if ran != 7 || amf != 42 {
		t.Fatalf("UE NGAP IDs not echoed: ran=%d amf=%d", ran, amf)
	}
}

func assertReleaseUEIDs(t *testing.T, ies []ngapgen.PDUSessionResourceReleaseResponseIEsEntry) {
	t.Helper()
	var ran, amf int64 = -1, -1
	for _, ie := range ies {
		if ie.Value.RANUENGAPID != nil {
			ran = int64(*ie.Value.RANUENGAPID)
		}
		if ie.Value.AMFUENGAPID != nil {
			amf = int64(*ie.Value.AMFUENGAPID)
		}
	}
	if ran != 7 || amf != 42 {
		t.Fatalf("UE NGAP IDs not echoed: ran=%d amf=%d", ran, amf)
	}
}
