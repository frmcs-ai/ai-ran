// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Byte-equality interop: asn1go's APER output vs pycrate's reference
// encoder for the vendored e3ap-1.0.0 schema and the FRMCS SM. The
// reference hex was produced by compiling the same .asn sources with
// pycrate (see scripts note in specs/oran/e3/README.md); equality here
// means a libe3-based dApp decodes our PDUs and vice versa.
package e3

import (
	"bytes"
	"encoding/hex"
	"testing"

	e3ap "github.com/mmt/mmt-studio-gnb/codecs/gen/e3ap"
	smfrmcs "github.com/mmt/mmt-studio-gnb/codecs/gen/e3sm-frmcs"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex fixture: %v", err)
	}
	return b
}

func roundTrip(t *testing.T, name string, pdu *e3ap.E3PDU, wantHex string) {
	t.Helper()
	got, err := pdu.MarshalAPER()
	if err != nil {
		t.Fatalf("%s: encode: %v", name, err)
	}
	want := mustHex(t, wantHex)
	if !bytes.Equal(got, want) {
		t.Fatalf("%s: APER mismatch\n got %x\nwant %x", name, got, want)
	}
	var back e3ap.E3PDU
	if err := back.UnmarshalAPER(got); err != nil {
		t.Fatalf("%s: decode: %v", name, err)
	}
	if back.Msg.Present != pdu.Msg.Present {
		t.Fatalf("%s: present %d != %d", name, back.Msg.Present, pdu.Msg.Present)
	}
}

func TestE3APSetupRequestPycrateEquality(t *testing.T) {
	pdu := &e3ap.E3PDU{
		Id: 1,
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentSetupRequest,
			SetupRequest: &e3ap.E3SetupRequest{
				E3apProtocolVersion: "1.0.0",
				DAppName:            "qosguard",
				DAppVersion:         "0.1.0",
				Vendor:              "MakeMyTechnology",
			},
		},
	}
	roundTrip(t, "setupRequest", pdu,
		"000004312e302e301c716f73677561726440302e312e303c4d616b654d79546563686e6f6c6f6779")
}

func TestE3APSubscriptionRequestPycrateEquality(t *testing.T) {
	p := int64(100)
	pdu := &e3ap.E3PDU{
		Id: 2,
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentSubscriptionRequest,
			SubscriptionRequest: &e3ap.E3SubscriptionRequest{
				DAppIdentifier:          1,
				RanFunctionIdentifier:   1,
				TelemetryIdentifierList: []int64{1},
				ControlIdentifierList:   []int64{1, 2},
				Periodicity:             &p,
			},
		},
	}
	roundTrip(t, "subscriptionRequest", pdu, "0001240000200100020064")
}

func TestE3APIndicationPycrateEquality(t *testing.T) {
	pdu := &e3ap.E3PDU{
		Id: 3,
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentIndicationMessage,
			IndicationMessage: &e3ap.E3IndicationMessage{
				DAppIdentifier:        1,
				RanFunctionIdentifier: 1,
				ProtocolData:          []byte{1, 2, 3, 4},
			},
		},
	}
	roundTrip(t, "indicationMessage", pdu, "0002500000000301020304")
}

func TestFRMCSControlPycrateEquality(t *testing.T) {
	// Root alternative.
	qos := smfrmcs.FRMCSDAppControlData{
		ControlPayload: smfrmcs.FRMCSDAppControlPayload{
			Present: smfrmcs.FRMCSDAppControlPayloadPresentQosPriorityControl,
			QosPriorityControl: &smfrmcs.FRMCSQoSPriorityControl{
				UeId: 7, DrbId: 1, Priority: 200,
			},
		},
	}
	got, err := qos.MarshalAPER()
	if err != nil {
		t.Fatalf("qos encode: %v", err)
	}
	if want := mustHex(t, "000700c8"); !bytes.Equal(got, want) {
		t.Fatalf("qos APER mismatch\n got %x\nwant %x", got, want)
	}

	// Extension alternative — exercises the extensible-CHOICE
	// (ext bit + normally-small index + open-type wrap) path.
	validity := int64(60)
	prb := smfrmcs.FRMCSDAppControlData{
		ControlPayload: smfrmcs.FRMCSDAppControlPayload{
			Present: smfrmcs.FRMCSDAppControlPayloadPresentPrbCeilingControl,
			PrbCeilingControl: &smfrmcs.FRMCSPRBCeilingControl{
				PrbCeiling: 100, ValidityPeriod: &validity,
			},
		},
	}
	got, err = prb.MarshalAPER()
	if err != nil {
		t.Fatalf("prb encode: %v", err)
	}
	if want := mustHex(t, "8005800063003b"); !bytes.Equal(got, want) {
		t.Fatalf("prb APER mismatch\n got %x\nwant %x", got, want)
	}
	var back smfrmcs.FRMCSDAppControlData
	if err := back.UnmarshalAPER(got); err != nil {
		t.Fatalf("prb decode: %v", err)
	}
	if back.ControlPayload.Present != smfrmcs.FRMCSDAppControlPayloadPresentPrbCeilingControl ||
		back.ControlPayload.PrbCeilingControl.PrbCeiling != 100 {
		t.Fatalf("prb round-trip mismatch: %+v", back.ControlPayload)
	}
}

func TestFRMCSTelemetryPycrateEquality(t *testing.T) {
	bsr := int64(1200)
	ind := smfrmcs.FRMCSMacTelemetryIndication{
		Timestamp:  1722268800123456789,
		Sfn:        512,
		Slot:       7,
		PrbCeiling: 273,
		UlTBs:      42,
		UlTBBytes:  8400,
		UeList: []smfrmcs.FRMCSUETelemetry{{
			UeId: 1, Crnti: 0x4601,
			UlBytes: 4000, UlSdus: 20, DlBytes: 4000, DlSdus: 20,
			BsrBytes: &bsr,
		}},
	}
	got, err := ind.MarshalAPER()
	if err != nil {
		t.Fatalf("telemetry encode: %v", err)
	}
	want := mustHex(t,
		"0817e6ba594718cd15020000070111012a0220d00600014601020fa00114020fa001140204b0")
	if !bytes.Equal(got, want) {
		t.Fatalf("telemetry APER mismatch\n got %x\nwant %x", got, want)
	}
	var back smfrmcs.FRMCSMacTelemetryIndication
	if err := back.UnmarshalAPER(got); err != nil {
		t.Fatalf("telemetry decode: %v", err)
	}
	if len(back.UeList) != 1 || back.UeList[0].Crnti != 0x4601 ||
		back.UeList[0].BsrBytes == nil || *back.UeList[0].BsrBytes != 1200 {
		t.Fatalf("telemetry round-trip mismatch: %+v", back)
	}
}
