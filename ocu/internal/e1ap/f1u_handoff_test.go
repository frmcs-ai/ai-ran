// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"bytes"
	"testing"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// TestSystemBCSetupResponse_RoundTrip pushes the tunnel list through
// the §9.3.3.2 System-BearerContextSetupResponse encode/decode and
// asserts the flat list survives, inside a full response PDU.
func TestSystemBCSetupResponse_RoundTrip(t *testing.T) {
	in := []F1UTunnel{
		{
			PDUSessionID: 1, DRBID: 1, TEID: 0x00010001,
			Addr: []byte{192, 168, 1, 10}, QFIs: []uint8{1, 5},
			NGDLTEID: 0x00020001, NGDLAddr: []byte{192, 168, 2, 10},
		},
		{
			PDUSessionID: 1, DRBID: 2, TEID: 0x00010002,
			Addr: []byte{192, 168, 1, 10}, QFIs: []uint8{9},
			NGDLTEID: 0x00020001, NGDLAddr: []byte{192, 168, 2, 10},
		},
	}
	resp := &e1apgen.BearerContextSetupResponse{}
	cucpV := e1apgen.GNBCUCPUEE1APID(7)
	resp.ProtocolIEs = append(resp.ProtocolIEs,
		e1apgen.BearerContextSetupResponseIEsEntry{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
			Criticality: e1apgen.Criticality(CriticalityReject),
			Value: e1apgen.BearerContextSetupResponseIEsValue{
				Present:         e1apgen.BearerContextSetupResponseIEsValuePresentGNBCUCPUEE1APID,
				GNBCUCPUEE1APID: &cucpV,
			},
		},
		e1apgen.BearerContextSetupResponseIEsEntry{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdSystemBearerContextSetupResponse),
			Criticality: e1apgen.Criticality(CriticalityIgnore),
			Value: e1apgen.BearerContextSetupResponseIEsValue{
				Present:                          e1apgen.BearerContextSetupResponseIEsValuePresentSystemBearerContextSetupResponse,
				SystemBearerContextSetupResponse: buildSystemBCSetupResponse(in),
			},
		},
	)
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcBearerContextSetup, CriticalityReject, resp)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var back e1apgen.BearerContextSetupResponse
	if err := back.UnmarshalAPER(dec.Body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var out []F1UTunnel
	for _, ie := range back.ProtocolIEs {
		if ie.Value.Present == e1apgen.BearerContextSetupResponseIEsValuePresentSystemBearerContextSetupResponse {
			out = parseSystemBCSetupResponse(ie.Value.SystemBearerContextSetupResponse)
		}
	}
	if len(out) != 2 {
		t.Fatalf("tunnels: got %d, want 2", len(out))
	}
	for i := range in {
		if out[i].DRBID != in[i].DRBID || out[i].TEID != in[i].TEID ||
			out[i].PDUSessionID != in[i].PDUSessionID ||
			!bytes.Equal(out[i].Addr, in[i].Addr) ||
			out[i].NGDLTEID != in[i].NGDLTEID ||
			!bytes.Equal(out[i].NGDLAddr, in[i].NGDLAddr) ||
			len(out[i].QFIs) != len(in[i].QFIs) {
			t.Errorf("tunnel %d mismatch: got %+v, want %+v", i, out[i], in[i])
		}
	}
}
