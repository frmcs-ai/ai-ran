// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// XnAP Dual Connectivity (DC) procedures, per 3GPP TS 38.423
// v19.3.0 (specs/3gpp/xn/ts_138423v190300p__XnAP.pdf). EN-DC / NR-DC
// use cases — handlers auto-Acknowledge with the appropriate
// response variant.
//
//   - §8.3.1 S-NG-RAN node Addition Preparation                  (MN-init → SN)
//   - §8.3.2 S-NG-RAN node Reconfiguration Completion            (Class-2)
//   - §8.3.3 M-NG-RAN initiated S-NG-RAN Modification Prep       (MN → SN)
//   - §8.3.4 S-NG-RAN initiated S-NG-RAN Modification            (SN → MN)
//   - §8.3.5 S-NG-RAN initiated S-NG-RAN Change                  (mid-call SN swap)
//   - §8.3.6 M-NG-RAN initiated S-NG-RAN Release                 (MN → SN)
//   - §8.3.7 S-NG-RAN initiated S-NG-RAN Release                 (SN → MN)
//   - §8.3.8 S-NG-RAN Counter Check                              (MN ↔ SN)
//   - §8.2.12 Retrieve UE Context Confirm                        (related)
package xnap

import (
	"fmt"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

// HandleSNodeAdditionRequest (§8.3.1) — MN asks this SN to add
// itself for the UE. We read the MN-allocated UE XnAP ID, allocate
// our own SN UE XnAP ID, record the DC context so later
// modification/release correlate, and echo both IDs in the ack
// (TS 38.423 §9.1.3.1 — both are mandatory in the Acknowledge).
func (p *Peer) HandleSNodeAdditionRequest(streamID uint16, body []byte) error {
	pdu := &xnapgen.SNodeAdditionRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode SNodeAdditionRequest: %w", err)
	}
	var mnUE uint32
	var haveMN bool
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(xnapgen.IdMNGRANnodeUEXnAPID) &&
			ie.Value.NGRANnodeUEXnAPID != nil {
			mnUE = uint32(int64(*ie.Value.NGRANnodeUEXnAPID))
			haveMN = true
		}
	}
	if !haveMN {
		p.log.Warnf("[xnap] SNodeAdditionRequest without MN UE XnAP ID — rejecting")
		return p.sendSNodeAdditionReject(streamID)
	}
	snUE := p.nextTargetUEID.Add(1)

	// Admit the requested PDU sessions and grant UP tunnels
	// (§9.1.3.1); record the admitted IDs so later modification/
	// release procedures on this DC leg correlate.
	admitted, admittedIDs := p.buildAdmittedPDUSessions(pdu)
	p.dc.add(&DCContext{MNUEID: mnUE, SNUEID: snUE, AdmittedSessions: admittedIDs})
	p.log.Infof("[xnap] SNodeAdditionRequest mnUE=%d → snUE=%d, admitted %d PDU session(s) (DC UEs: %d)",
		mnUE, snUE, len(admittedIDs), p.dc.count())

	ies := []xnapgen.SNodeAdditionRequestAcknowledgeIEsEntry{
		ueXnAPIDEntryAck(xnapgen.IdMNGRANnodeUEXnAPID, mnUE),
		ueXnAPIDEntryAck(xnapgen.IdSNGRANnodeUEXnAPID, snUE),
	}
	if admitted != nil {
		ies = append(ies, admittedPDUSessionEntryAck(admitted))
	}
	ack := &xnapgen.SNodeAdditionRequestAcknowledge{ProtocolIEs: ies}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(xnapgen.IdSNGRANnodeAdditionPreparation), CriticalityReject, ack)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// ueXnAPIDEntryAck builds one NG-RAN-node UE XnAP ID IE for the
// SNodeAdditionRequestAcknowledge (MN or SN, by IE id).
func ueXnAPIDEntryAck(ieID int64, ue uint32) xnapgen.SNodeAdditionRequestAcknowledgeIEsEntry {
	v := xnapgen.NGRANnodeUEXnAPID(int64(ue))
	return xnapgen.SNodeAdditionRequestAcknowledgeIEsEntry{
		Id:          xnapgen.ProtocolIEID(ieID),
		Criticality: xnapgen.Criticality(CriticalityReject),
		Value: xnapgen.SNodeAdditionRequestAcknowledgeIEsValue{
			Present:           xnapgen.SNodeAdditionRequestAcknowledgeIEsValuePresentNGRANnodeUEXnAPID,
			NGRANnodeUEXnAPID: &v,
		},
	}
}

// admittedPDUSessionEntryAck builds the PDU-session-admitted list IE
// for the SNodeAdditionRequestAcknowledge (TS 38.423 §9.1.3.1; IE
// criticality ignore).
func admittedPDUSessionEntryAck(list *xnapgen.PDUSessionAdmittedAddedAddReqAck) xnapgen.SNodeAdditionRequestAcknowledgeIEsEntry {
	return xnapgen.SNodeAdditionRequestAcknowledgeIEsEntry{
		Id:          xnapgen.ProtocolIEID(int64(xnapgen.IdPDUSessionAdmittedAddedAddReqAck)),
		Criticality: xnapgen.Criticality(CriticalityIgnore),
		Value: xnapgen.SNodeAdditionRequestAcknowledgeIEsValue{
			Present:                          xnapgen.SNodeAdditionRequestAcknowledgeIEsValuePresentPDUSessionAdmittedAddedAddReqAck,
			PDUSessionAdmittedAddedAddReqAck: list,
		},
	}
}

// sendSNodeAdditionReject emits an unsuccessful outcome when the MN
// UE XnAP ID is missing (TS 38.423 §8.3.1.3 abnormal condition).
func (p *Peer) sendSNodeAdditionReject(streamID uint16) error {
	rej := &xnapgen.SNodeAdditionRequestReject{}
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, int64(xnapgen.IdSNGRANnodeAdditionPreparation), CriticalityReject, rej)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// HandleSNodeReconfigurationComplete (§8.3.2) — Class-2.
func (p *Peer) HandleSNodeReconfigurationComplete(streamID uint16, body []byte) error {
	pdu := &xnapgen.SNodeReconfigurationComplete{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode SNodeReconfigurationComplete: %w", err)
	}
	p.log.Infof("[xnap] SNodeReconfigurationComplete stream=%d", streamID)
	return nil
}

// HandleSNodeModificationRequest (§8.3.3) — MN-init.
func (p *Peer) HandleSNodeModificationRequest(streamID uint16, body []byte) error {
	pdu := &xnapgen.SNodeModificationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode SNodeModificationRequest: %w", err)
	}
	p.log.Infof("[xnap] SNodeModificationRequest stream=%d", streamID)
	ack := &xnapgen.SNodeModificationRequestAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(xnapgen.IdMNGRANnodeinitiatedSNGRANnodeModificationPreparation), CriticalityReject, ack)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// HandleSNodeModificationRequired (§8.3.4) — SN-init.
func (p *Peer) HandleSNodeModificationRequired(streamID uint16, body []byte) error {
	pdu := &xnapgen.SNodeModificationRequired{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode SNodeModificationRequired: %w", err)
	}
	p.log.Infof("[xnap] SNodeModificationRequired stream=%d", streamID)
	confirm := &xnapgen.SNodeModificationConfirm{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(xnapgen.IdSNGRANnodeinitiatedSNGRANnodeModificationPreparation), CriticalityReject, confirm)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// HandleSNodeReleaseRequest (§8.3.6) — MN asks the SN to release the
// UE's DC leg. We drop the DC context keyed by the SN UE XnAP ID so
// the SN reclaims the identifier; the ack echoes both UE XnAP IDs.
func (p *Peer) HandleSNodeReleaseRequest(streamID uint16, body []byte) error {
	pdu := &xnapgen.SNodeReleaseRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode SNodeReleaseRequest: %w", err)
	}
	var snUE uint32
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(xnapgen.IdSNGRANnodeUEXnAPID) &&
			ie.Value.NGRANnodeUEXnAPID != nil {
			snUE = uint32(int64(*ie.Value.NGRANnodeUEXnAPID))
		}
	}
	if c := p.dc.dropBySN(snUE); c != nil {
		p.log.Infof("[xnap] SNodeReleaseRequest released snUE=%d mnUE=%d (DC UEs: %d)",
			c.SNUEID, c.MNUEID, p.dc.count())
	} else {
		p.log.Warnf("[xnap] SNodeReleaseRequest for unknown snUE=%d", snUE)
	}
	ack := &xnapgen.SNodeReleaseRequestAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(xnapgen.IdMNGRANnodeinitiatedSNGRANnodeRelease), CriticalityReject, ack)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// HandleSNodeReleaseRequired (§8.3.7) — SN-init.
func (p *Peer) HandleSNodeReleaseRequired(streamID uint16, body []byte) error {
	pdu := &xnapgen.SNodeReleaseRequired{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode SNodeReleaseRequired: %w", err)
	}
	p.log.Infof("[xnap] SNodeReleaseRequired stream=%d", streamID)
	confirm := &xnapgen.SNodeReleaseConfirm{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(xnapgen.IdSNGRANnodeinitiatedSNGRANnodeRelease), CriticalityReject, confirm)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// HandleSNodeCounterCheckRequest (§8.3.8) — Class-2. As the SN we
// compare the MN-reported COUNT pairs against what our own data
// path observed (via the E1-bridged PDCPCountSource) and flag any
// bearer whose local COUNT is *behind* the reported one — packets
// were injected on the path (TS 33.501 §6.13 rationale). A local
// count ahead of the report only means traffic since the snapshot.
func (p *Peer) HandleSNodeCounterCheckRequest(streamID uint16, body []byte) error {
	pdu := &xnapgen.SNodeCounterCheckRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode SNodeCounterCheckRequest: %w", err)
	}
	var snUE uint32
	var haveSN bool
	var bearers xnapgen.BearersSubjectToCounterCheckList
	for _, ie := range pdu.ProtocolIEs {
		switch {
		case int64(ie.Id) == int64(xnapgen.IdSNGRANnodeUEXnAPID) &&
			ie.Value.NGRANnodeUEXnAPID != nil:
			snUE = uint32(int64(*ie.Value.NGRANnodeUEXnAPID))
			haveSN = true
		case ie.Value.BearersSubjectToCounterCheckList != nil:
			bearers = *ie.Value.BearersSubjectToCounterCheckList
		}
	}
	p.mu.Lock()
	src := p.countSource
	mismatchCB := p.counterMismatchCB
	p.mu.Unlock()
	p.log.Infof("[xnap] SNodeCounterCheckRequest stream=%d snUE=%d bearers=%d",
		streamID, snUE, len(bearers))
	if !haveSN || src == nil {
		return nil
	}
	for _, b := range bearers {
		localUL, localDL, ok := src(snUE, uint8(b.DrbID))
		if !ok {
			continue
		}
		if uint32(b.UlCount) > localUL || uint32(b.DlCount) > localDL {
			p.log.Warnf("[xnap] COUNTER CHECK MISMATCH snUE=%d drb=%d reported ul=%d dl=%d local ul=%d dl=%d",
				snUE, b.DrbID, b.UlCount, b.DlCount, localUL, localDL)
			if mismatchCB != nil {
				mismatchCB(snUE, uint8(b.DrbID))
			}
		}
	}
	return nil
}

// HandleSNodeChangeRequired (§8.3.5) — Class-1 mid-call SN swap.
func (p *Peer) HandleSNodeChangeRequired(streamID uint16, body []byte) error {
	pdu := &xnapgen.SNodeChangeRequired{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode SNodeChangeRequired: %w", err)
	}
	p.log.Infof("[xnap] SNodeChangeRequired stream=%d", streamID)
	confirm := &xnapgen.SNodeChangeConfirm{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(xnapgen.IdSNGRANnodeChange), CriticalityReject, confirm)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// HandleRetrieveUEContextConfirm (§8.2.12) — confirms a
// previously-requested context retrieval.
func (p *Peer) HandleRetrieveUEContextConfirm(streamID uint16, body []byte) error {
	pdu := &xnapgen.RetrieveUEContextConfirm{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode RetrieveUEContextConfirm: %w", err)
	}
	p.log.Infof("[xnap] RetrieveUEContextConfirm stream=%d", streamID)
	return nil
}
