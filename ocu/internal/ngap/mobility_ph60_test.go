// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Ph 60 — populated mobility IE bodies + path-switch response chain.

package ngap

import (
	"bytes"
	"testing"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

func newMobilityTestManager() *Manager {
	return &Manager{
		log: discardLog{},
		ues: newUETable(),
		cfg: Config{
			GlobalGNBID: "00101/7/24",
			TALs:        []TAEntry{{TAC: [3]byte{0, 0, 1}, PLMN: [3]byte{0x00, 0xf1, 0x10}}},
		},
	}
}

// TestBuildHandoverRequired_FullIEs verifies every mandatory
// HANDOVER REQUIRED IE (§9.2.3.1) survives an on-air round-trip.
func TestBuildHandoverRequired_FullIEs(t *testing.T) {
	causeValue := ngapgen.CauseRadioNetwork_HandoverDesirableForRadioReason
	cause := &ngapgen.Cause{Present: ngapgen.CausePresentRadioNetwork, RadioNetwork: &causeValue}
	p := HandoverRequiredParams{
		AMFUE:          900,
		RANUE:          33,
		TargetGNB:      GlobalGNBIdentity{PLMN: [3]byte{0x00, 0xf1, 0x10}, GNBID: 42, GNBIDLen: 24},
		TargetTAC:      [3]byte{0, 0, 2},
		Sessions:       []HOSession{{ID: 5, Transfer: []byte{0xde, 0xad}}},
		SourceToTarget: []byte{0x01, 0x02, 0x03},
		Cause:          cause,
	}
	req, err := BuildHandoverRequired(p)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdHandoverPreparation), CriticalityReject, req)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var back ngapgen.HandoverRequired
	if err := back.UnmarshalAPER(dec.Body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var haveAMF, haveRAN, haveType, haveCause, haveTarget, haveSessions, haveContainer bool
	for _, ie := range back.ProtocolIEs {
		switch ie.Value.Present {
		case ngapgen.HandoverRequiredIEsValuePresentAMFUENGAPID:
			haveAMF = uint64(*ie.Value.AMFUENGAPID) == 900
		case ngapgen.HandoverRequiredIEsValuePresentRANUENGAPID:
			haveRAN = uint64(*ie.Value.RANUENGAPID) == 33
		case ngapgen.HandoverRequiredIEsValuePresentHandoverType:
			haveType = *ie.Value.HandoverType == ngapgen.HandoverType_Intra5gs
		case ngapgen.HandoverRequiredIEsValuePresentCause:
			haveCause = ie.Value.Cause.Present == ngapgen.CausePresentRadioNetwork &&
				*ie.Value.Cause.RadioNetwork == ngapgen.CauseRadioNetwork_HandoverDesirableForRadioReason
		case ngapgen.HandoverRequiredIEsValuePresentTargetID:
			tid := ie.Value.TargetID
			haveTarget = tid.Present == ngapgen.TargetIDPresentTargetRANNodeID &&
				tid.TargetRANNodeID.GlobalRANNodeID.GlobalGNBID != nil
		case ngapgen.HandoverRequiredIEsValuePresentPDUSessionResourceListHORqd:
			l := *ie.Value.PDUSessionResourceListHORqd
			haveSessions = len(l) == 1 && l[0].PDUSessionID == 5 &&
				bytes.Equal(l[0].HandoverRequiredTransfer, []byte{0xde, 0xad})
		case ngapgen.HandoverRequiredIEsValuePresentSourceToTargetTransparentContainer:
			haveContainer = bytes.Equal([]byte(*ie.Value.SourceToTargetTransparentContainer), []byte{0x01, 0x02, 0x03})
		}
	}
	for name, ok := range map[string]bool{
		"AMFUENGAPID": haveAMF, "RANUENGAPID": haveRAN, "HandoverType": haveType,
		"Cause": haveCause, "TargetID": haveTarget, "Sessions": haveSessions,
		"SourceToTargetContainer": haveContainer,
	} {
		if !ok {
			t.Errorf("HANDover REQUIRED IE %s missing or wrong", name)
		}
	}
}

// TestBuildPathSwitchRequest_RoundTrip checks the §9.2.3.3 IE list
// including the per-session PathSwitchRequestTransfer (DL NG-U
// tunnel + accepted QoS flows).
func TestBuildPathSwitchRequest_RoundTrip(t *testing.T) {
	m := newMobilityTestManager()
	req, err := m.BuildPathSwitchRequest(PathSwitchParams{
		RANUE:       12,
		SourceAMFUE: 700,
		SecCap: &ngapgen.UESecurityCapabilities{
			NRencryptionAlgorithms:             ngapgen.NRencryptionAlgorithms(bitStringFromUint(0b1000_0000_0000_0000, 16)),
			NRintegrityProtectionAlgorithms:    ngapgen.NRintegrityProtectionAlgorithms(bitStringFromUint(0b1000_0000_0000_0000, 16)),
			EUTRAencryptionAlgorithms:          ngapgen.EUTRAencryptionAlgorithms(bitStringFromUint(0, 16)),
			EUTRAintegrityProtectionAlgorithms: ngapgen.EUTRAintegrityProtectionAlgorithms(bitStringFromUint(0, 16)),
		},
		Sessions: []PathSwitchSession{{
			ID: 9, DLAddr: []byte{10, 0, 0, 1}, DLTEID: 0xCAFEBABE, QFIs: []int64{1, 5},
		}},
	})
	if err != nil {
		t.Fatalf("BuildPathSwitchRequest: %v", err)
	}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdPathSwitchRequest), CriticalityReject, req)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var back ngapgen.PathSwitchRequest
	if err := back.UnmarshalAPER(dec.Body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var checked bool
	for _, ie := range back.ProtocolIEs {
		if ie.Value.Present != ngapgen.PathSwitchRequestIEsValuePresentPDUSessionResourceToBeSwitchedDLList {
			continue
		}
		l := *ie.Value.PDUSessionResourceToBeSwitchedDLList
		if len(l) != 1 || l[0].PDUSessionID != 9 {
			t.Fatalf("switched DL list wrong: %+v", l)
		}
		var tr ngapgen.PathSwitchRequestTransfer
		if err := tr.UnmarshalAPER(l[0].PathSwitchRequestTransfer); err != nil {
			t.Fatalf("unmarshal PathSwitchRequestTransfer: %v", err)
		}
		gt := tr.DLNGUUPTNLInformation.GTPTunnel
		if gt == nil {
			t.Fatal("transfer missing GTP tunnel")
		}
		if !bytes.Equal(gt.GTPTEID, []byte{0xCA, 0xFE, 0xBA, 0xBE}) {
			t.Errorf("TEID: got %x", gt.GTPTEID)
		}
		if !bytes.Equal(gt.TransportLayerAddress.Bytes, []byte{10, 0, 0, 1}) {
			t.Errorf("DL addr: got %x", gt.TransportLayerAddress.Bytes)
		}
		if len(tr.QosFlowAcceptedList) != 2 {
			t.Errorf("accepted QFIs: got %d, want 2", len(tr.QosFlowAcceptedList))
		}
		checked = true
	}
	if !checked {
		t.Fatal("PDUSessionResourceToBeSwitchedDLList IE absent")
	}
}

func TestBuildPathSwitchRequestRejectsMissingUESecurityCapabilities(t *testing.T) {
	m := newMobilityTestManager()
	_, err := m.BuildPathSwitchRequest(PathSwitchParams{
		RANUE:       12,
		SourceAMFUE: 700,
		Sessions: []PathSwitchSession{{
			ID: 9, DLAddr: []byte{10, 0, 0, 1}, DLTEID: 1, QFIs: []int64{1},
		}},
	})
	if err == nil {
		t.Fatal("BuildPathSwitchRequest accepted missing UE security capabilities")
	}
}

// TestHandlePathSwitchAck_RebindsAndNotifies drives a populated
// PATH SWITCH REQUEST ACKNOWLEDGE through the handler: the new AMF
// UE NGAP ID must re-bind in the UE table (§8.4.4.2) and the
// observer must see NCC/NH + switched-session count.
func TestHandlePathSwitchAck_RebindsAndNotifies(t *testing.T) {
	m := newMobilityTestManager()
	m.ues.Insert(&UEContext{ID: UEID{RAN: 12, AMF: 700}})

	amf := ngapgen.AMFUENGAPID(701) // AMF re-allocated the ID on switch
	ran := ngapgen.RANUENGAPID(12)
	nh := make([]byte, 32)
	nh[0] = 0xAB
	switched := ngapgen.PDUSessionResourceSwitchedList{
		{PDUSessionID: 9, PathSwitchRequestAcknowledgeTransfer: []byte{0x00}},
	}
	ack := &ngapgen.PathSwitchRequestAcknowledge{}
	ack.ProtocolIEs = append(ack.ProtocolIEs,
		ngapgen.PathSwitchRequestAcknowledgeIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.PathSwitchRequestAcknowledgeIEsValue{
				Present:     ngapgen.PathSwitchRequestAcknowledgeIEsValuePresentAMFUENGAPID,
				AMFUENGAPID: &amf,
			},
		},
		ngapgen.PathSwitchRequestAcknowledgeIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.PathSwitchRequestAcknowledgeIEsValue{
				Present:     ngapgen.PathSwitchRequestAcknowledgeIEsValuePresentRANUENGAPID,
				RANUENGAPID: &ran,
			},
		},
		ngapgen.PathSwitchRequestAcknowledgeIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdSecurityContext),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.PathSwitchRequestAcknowledgeIEsValue{
				Present: ngapgen.PathSwitchRequestAcknowledgeIEsValuePresentSecurityContext,
				SecurityContext: &ngapgen.SecurityContext{
					NextHopChainingCount: 3,
					NextHopNH:            ngapgen.SecurityKey(runtime.BitString{Bytes: nh, BitLength: 256}),
				},
			},
		},
		ngapgen.PathSwitchRequestAcknowledgeIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdPDUSessionResourceSwitchedList),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.PathSwitchRequestAcknowledgeIEsValue{
				Present:                        ngapgen.PathSwitchRequestAcknowledgeIEsValuePresentPDUSessionResourceSwitchedList,
				PDUSessionResourceSwitchedList: &switched,
			},
		},
	)
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdPathSwitchRequest), CriticalityReject, ack)
	if err != nil {
		t.Fatalf("encode ack: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode ack: %v", err)
	}

	var got PathSwitchResult
	m.OnPathSwitchResult(func(r PathSwitchResult) { got = r })
	if err := m.HandlePathSwitchRequestAcknowledge(0, dec.Body); err != nil {
		t.Fatalf("HandlePathSwitchRequestAcknowledge: %v", err)
	}
	if !got.OK || got.AMFUE != 701 || got.RANUE != 12 {
		t.Errorf("observer result wrong: %+v", got)
	}
	if got.NCC != 3 || len(got.NH) != 32 || got.NH[0] != 0xAB {
		t.Errorf("security context not surfaced: ncc=%d nh=%x", got.NCC, got.NH)
	}
	if got.SwitchedSessions != 1 {
		t.Errorf("switched sessions: got %d, want 1", got.SwitchedSessions)
	}
	if ue := m.ues.GetByAMF(701); ue == nil || ue.ID.RAN != 12 {
		t.Error("UE table did not re-bind the new AMF UE NGAP ID")
	}
}

// TestHandlePathSwitchFailure_Notifies pins the failure leg of the
// response chain (§8.4.4.3).
func TestHandlePathSwitchFailure_Notifies(t *testing.T) {
	m := newMobilityTestManager()
	amf := ngapgen.AMFUENGAPID(700)
	ran := ngapgen.RANUENGAPID(12)
	fail := &ngapgen.PathSwitchRequestFailure{}
	fail.ProtocolIEs = append(fail.ProtocolIEs,
		ngapgen.PathSwitchRequestFailureIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.PathSwitchRequestFailureIEsValue{
				Present:     ngapgen.PathSwitchRequestFailureIEsValuePresentAMFUENGAPID,
				AMFUENGAPID: &amf,
			},
		},
		ngapgen.PathSwitchRequestFailureIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.PathSwitchRequestFailureIEsValue{
				Present:     ngapgen.PathSwitchRequestFailureIEsValuePresentRANUENGAPID,
				RANUENGAPID: &ran,
			},
		},
	)
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, int64(ngapgen.IdPathSwitchRequest), CriticalityReject, fail)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var got PathSwitchResult
	got.OK = true
	m.OnPathSwitchResult(func(r PathSwitchResult) { got = r })
	if err := m.HandlePathSwitchRequestFailure(0, dec.Body); err != nil {
		t.Fatalf("HandlePathSwitchRequestFailure: %v", err)
	}
	if got.OK || got.AMFUE != 700 || got.RANUE != 12 {
		t.Errorf("failure observer wrong: %+v", got)
	}
}

// TestBuildHandoverCancel_ExplicitCause pins the signalled cause.
func TestBuildHandoverCancel_ExplicitCause(t *testing.T) {
	causeValue := ngapgen.CauseRadioNetwork_HandoverCancelled
	cause := &ngapgen.Cause{Present: ngapgen.CausePresentRadioNetwork, RadioNetwork: &causeValue}
	cancel, err := BuildHandoverCancel(700, 12, cause)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdHandoverCancel), CriticalityReject, cancel)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var back ngapgen.HandoverCancel
	if err := back.UnmarshalAPER(dec.Body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var haveCause bool
	for _, ie := range back.ProtocolIEs {
		if ie.Value.Present == ngapgen.HandoverCancelIEsValuePresentCause {
			haveCause = *ie.Value.Cause.RadioNetwork == ngapgen.CauseRadioNetwork_HandoverCancelled
		}
	}
	if !haveCause {
		t.Error("HandoverCancel missing default handover-cancelled cause")
	}
}

// TestServingLocation_FromConfig checks the NR-CGI/TAI derivation
// (§9.3.1.16) used by HandoverNotify + PathSwitchRequest.
func TestServingLocation_FromConfig(t *testing.T) {
	m := newMobilityTestManager()
	loc, err := m.servingLocation()
	if err != nil {
		t.Fatalf("servingLocation: %v", err)
	}
	nr := loc.UserLocationInformationNR
	if nr == nil {
		t.Fatal("location not NR flavoured")
	}
	if nr.NRCGI.NRCellIdentity.BitLength != 36 {
		t.Errorf("NR cell identity bits: got %d, want 36", nr.NRCGI.NRCellIdentity.BitLength)
	}
	if !bytes.Equal(nr.TAI.TAC, []byte{0, 0, 1}) {
		t.Errorf("TAC: got %x", nr.TAI.TAC)
	}
}
