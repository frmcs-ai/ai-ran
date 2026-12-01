// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"testing"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

// snAddReqWithPDUSessions builds an SNodeAdditionRequest carrying the MN
// UE XnAP ID plus a PDU-session-to-be-added list of minimal sessions
// (PduSessionId + SNSSAI only), then round-trips it through the wire.
func snAddReqWithPDUSessions(t *testing.T, mnUE uint32, ids ...uint8) []byte {
	t.Helper()
	v := xnapgen.NGRANnodeUEXnAPID(int64(mnUE))
	toAdd := make(xnapgen.PDUSessionToBeAddedAddReq, 0, len(ids))
	for _, id := range ids {
		toAdd = append(toAdd, xnapgen.PDUSessionToBeAddedAddReqItem{
			PduSessionId: xnapgen.PDUSessionID(int64(id)),
			SNSSAI:       xnapgen.SNSSAI{Sst: []byte{1}},
		})
	}
	req := &xnapgen.SNodeAdditionRequest{
		ProtocolIEs: []xnapgen.SNodeAdditionRequestIEsEntry{
			{
				Id:          xnapgen.ProtocolIEID(xnapgen.IdMNGRANnodeUEXnAPID),
				Criticality: xnapgen.Criticality(CriticalityReject),
				Value: xnapgen.SNodeAdditionRequestIEsValue{
					Present:           xnapgen.SNodeAdditionRequestIEsValuePresentNGRANnodeUEXnAPID,
					NGRANnodeUEXnAPID: &v,
				},
			},
			{
				Id:          xnapgen.ProtocolIEID(xnapgen.IdPDUSessionToBeAddedAddReq),
				Criticality: xnapgen.Criticality(CriticalityReject),
				Value: xnapgen.SNodeAdditionRequestIEsValue{
					Present:                   xnapgen.SNodeAdditionRequestIEsValuePresentPDUSessionToBeAddedAddReq,
					PDUSessionToBeAddedAddReq: &toAdd,
				},
			},
		},
	}
	return roundtripDecode(t, PresentInitiatingMessage, ProcSNAdditionPreparation, req)
}

// TestSNodeAdditionAdmitsPDUSessions — an addition carrying PDU sessions
// admits each one, records the admitted IDs in the DC context, and the
// handler encodes an ack that includes them (the encode runs inside the
// handler before send).
func TestSNodeAdditionAdmitsPDUSessions(t *testing.T) {
	p := newTestPeer()
	body := snAddReqWithPDUSessions(t, 4242, 5, 9)
	if err := p.HandleSNodeAdditionRequest(0, body); err != nil {
		t.Fatalf("HandleSNodeAdditionRequest: %v", err)
	}
	c := p.dc.getBySN(1)
	if c == nil {
		t.Fatal("no DC context for snUE=1")
	}
	if len(c.AdmittedSessions) != 2 || c.AdmittedSessions[0] != 5 || c.AdmittedSessions[1] != 9 {
		t.Fatalf("admitted sessions = %v, want [5 9]", c.AdmittedSessions)
	}
}

// TestBuildAdmittedPDUSessions_Terminated — the admitted list carries an
// SN DL NG-U tunnel for SN-terminated sessions and per-DRB SN DL SCG
// tunnels for MN-terminated sessions, and round-trips on the wire.
func TestBuildAdmittedPDUSessions_Terminated(t *testing.T) {
	p := newTestPeer()
	p.upTransportAddr = []byte{10, 0, 0, 7}

	// Session 5: SN-terminated. Session 9: MN-terminated with 2 DRBs.
	snTerm := &xnapgen.PDUSessionResourceSetupInfoSNterminated{}
	mnTerm := &xnapgen.PDUSessionResourceSetupInfoMNterminated{
		DRBsToBeSetup: xnapgen.DRBsToBeSetupListSetupMNterminated{
			{DrbID: 1},
			{DrbID: 2},
		},
	}
	toAdd := xnapgen.PDUSessionToBeAddedAddReq{
		{PduSessionId: 5, SnTerminated: snTerm},
		{PduSessionId: 9, MnTerminated: mnTerm},
	}
	req := &xnapgen.SNodeAdditionRequest{
		ProtocolIEs: []xnapgen.SNodeAdditionRequestIEsEntry{{
			Id:          xnapgen.ProtocolIEID(xnapgen.IdPDUSessionToBeAddedAddReq),
			Criticality: xnapgen.Criticality(CriticalityReject),
			Value: xnapgen.SNodeAdditionRequestIEsValue{
				Present:                   xnapgen.SNodeAdditionRequestIEsValuePresentPDUSessionToBeAddedAddReq,
				PDUSessionToBeAddedAddReq: &toAdd,
			},
		}},
	}

	admitted, ids := p.buildAdmittedPDUSessions(req)
	if admitted == nil || len(*admitted) != 2 {
		t.Fatalf("admitted = %+v, want 2 items", admitted)
	}
	if len(ids) != 2 || ids[0] != 5 || ids[1] != 9 {
		t.Fatalf("ids = %v, want [5 9]", ids)
	}

	// SN-terminated: DL NG-U tunnel present, address = local IP, TEID 4B.
	sn := (*admitted)[0]
	if sn.PduSessionId != 5 || sn.SnTerminated == nil {
		t.Fatalf("session 5 not SN-terminated: %+v", sn)
	}
	tun := sn.SnTerminated.DLNGUTNLatNGRAN
	if tun.Present != xnapgen.UPTransportLayerInformationPresentGtpTunnel || tun.GtpTunnel == nil {
		t.Fatalf("SN DL NG-U tunnel missing: %+v", tun)
	}
	if len(tun.GtpTunnel.GtpTeid) != 4 {
		t.Fatalf("TEID length = %d, want 4", len(tun.GtpTunnel.GtpTeid))
	}
	if tun.GtpTunnel.TnlAddress.BitLength != 32 {
		t.Fatalf("TnlAddress bit length = %d, want 32 (IPv4)", tun.GtpTunnel.TnlAddress.BitLength)
	}

	// MN-terminated: one admitted DRB per requested DRB, each with a tunnel.
	mn := (*admitted)[1]
	if mn.PduSessionId != 9 || mn.MnTerminated == nil {
		t.Fatalf("session 9 not MN-terminated: %+v", mn)
	}
	drbs := mn.MnTerminated.DRBsAdmittedList
	if len(drbs) != 2 || drbs[0].DrbID != 1 || drbs[1].DrbID != 2 {
		t.Fatalf("admitted DRBs = %+v, want DRB 1 and 2", drbs)
	}
	for i, d := range drbs {
		if len(d.SNDLSCGUPTNLInfo) != 1 ||
			d.SNDLSCGUPTNLInfo[0].UpTNLInfo.GtpTunnel == nil {
			t.Fatalf("DRB %d SCG tunnel missing: %+v", i, d.SNDLSCGUPTNLInfo)
		}
	}

	// TEIDs are distinct across the three allocated tunnels.
	seen := map[uint32]bool{}
	for _, teid := range [][]byte{
		tun.GtpTunnel.GtpTeid,
		drbs[0].SNDLSCGUPTNLInfo[0].UpTNLInfo.GtpTunnel.GtpTeid,
		drbs[1].SNDLSCGUPTNLInfo[0].UpTNLInfo.GtpTunnel.GtpTeid,
	} {
		key := uint32(teid[0])<<24 | uint32(teid[1])<<16 | uint32(teid[2])<<8 | uint32(teid[3])
		if seen[key] {
			t.Fatalf("duplicate TEID %d", key)
		}
		seen[key] = true
	}

	// The admitted list round-trips inside a full ack on the wire.
	ack := &xnapgen.SNodeAdditionRequestAcknowledge{
		ProtocolIEs: []xnapgen.SNodeAdditionRequestAcknowledgeIEsEntry{
			ueXnAPIDEntryAck(xnapgen.IdMNGRANnodeUEXnAPID, 4242),
			ueXnAPIDEntryAck(xnapgen.IdSNGRANnodeUEXnAPID, 1),
			admittedPDUSessionEntryAck(admitted),
		},
	}
	body := roundtripDecode(t, PresentSuccessfulOutcome, ProcSNAdditionPreparation, ack)
	var back xnapgen.SNodeAdditionRequestAcknowledge
	if err := back.UnmarshalAPER(body); err != nil {
		t.Fatalf("unmarshal ack: %v", err)
	}
	var got *xnapgen.PDUSessionAdmittedAddedAddReqAck
	for _, ie := range back.ProtocolIEs {
		if int64(ie.Id) == int64(xnapgen.IdPDUSessionAdmittedAddedAddReqAck) {
			got = ie.Value.PDUSessionAdmittedAddedAddReqAck
		}
	}
	if got == nil || len(*got) != 2 {
		t.Fatalf("admitted list lost on wire: %+v", got)
	}
	if (*got)[0].SnTerminated == nil || (*got)[0].SnTerminated.DLNGUTNLatNGRAN.GtpTunnel == nil {
		t.Fatalf("SN-terminated tunnel lost on wire")
	}
	if (*got)[1].MnTerminated == nil || len((*got)[1].MnTerminated.DRBsAdmittedList) != 2 {
		t.Fatalf("MN-terminated DRBs lost on wire")
	}
}
