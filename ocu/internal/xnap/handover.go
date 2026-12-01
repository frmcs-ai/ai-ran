// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// handleHandoverRequest decodes a Handover Request from the source
// gNB (we're the target). We acknowledge with HandoverRequestAcknowledge
// after allocating a Target-NG-RAN-node UE XnAP ID; the upper-layer
// orchestrator (RRC, F1AP) is expected to bring the UE context up in
// parallel.
func (p *Peer) handleHandoverRequest(streamID uint16, body []byte) {
	pdu := &xnapgen.HandoverRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode HandoverRequest: %v", p.cfg.Name, err)
		return
	}
	var srcID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(xnapgen.IdSourceNGRANnodeUEXnAPID) && ie.Value.NGRANnodeUEXnAPID != nil {
			srcID = int64(*ie.Value.NGRANnodeUEXnAPID)
		}
	}
	tgtID := p.allocateTargetXnUEID()
	p.log.Infof("[xnap-%s] HandoverRequest src=%d tgt=%d stream=%d", p.cfg.Name, srcID, tgtID, streamID)
	// FSM: target arm IDLE → PREP_REQ_RECV.
	p.hoFSM(srcID, tgtID).Send(fsm.Event{Type: EvHandoverRequestRecv})
	if cb := p.hoObservers().attempt; cb != nil {
		cb()
	}
	if err := p.sendHandoverRequestAcknowledge(streamID, srcID, tgtID); err != nil {
		p.log.Warnf("[xnap-%s] send HOAck: %v", p.cfg.Name, err)
		return
	}
	// FSM: target arm PREP_REQ_RECV → EXEC_STARTED.
	p.hoFSM(srcID, tgtID).Send(fsm.Event{Type: EvHandoverRequestAckSend})
}

func (p *Peer) sendHandoverRequestAcknowledge(streamID uint16, srcID, tgtID int64) error {
	ack := &xnapgen.HandoverRequestAcknowledge{}
	src := xnapgen.NGRANnodeUEXnAPID(srcID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, xnapgen.HandoverRequestAcknowledgeIEsEntry{
		Id:          xnapgen.ProtocolIEID(xnapgen.IdSourceNGRANnodeUEXnAPID),
		Criticality: xnapgen.Criticality(CriticalityReject),
		Value: xnapgen.HandoverRequestAcknowledgeIEsValue{
			Present:           xnapgen.HandoverRequestAcknowledgeIEsValuePresentNGRANnodeUEXnAPID,
			NGRANnodeUEXnAPID: &src,
		},
	})
	tgt := xnapgen.NGRANnodeUEXnAPID(tgtID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, xnapgen.HandoverRequestAcknowledgeIEsEntry{
		Id:          xnapgen.ProtocolIEID(xnapgen.IdTargetNGRANnodeUEXnAPID),
		Criticality: xnapgen.Criticality(CriticalityReject),
		Value: xnapgen.HandoverRequestAcknowledgeIEsValue{
			Present:           xnapgen.HandoverRequestAcknowledgeIEsValuePresentNGRANnodeUEXnAPID,
			NGRANnodeUEXnAPID: &tgt,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcHandoverPreparation, CriticalityReject, ack)
	if err != nil {
		return err
	}
	return p.sendLogged(streamID, enc)
}

func (p *Peer) allocateTargetXnUEID() int64 {
	return int64(p.nextTargetUEID.Add(1))
}

// SendHandoverCancel issues §8.2.3 Handover Cancel toward this
// peer. The TS 38.331 clause 5.3.5.13 CHO sibling-cancel path uses this;
// the TS 38.423 clause 8.2
// HOFSM also drives it from EvHandoverCancelSend.
//
// srcXnUEID is the Source-NG-RAN-node UE XnAP ID; tgtXnUEID may be
// zero if the target hasn't yet allocated theirs (cancel during
// PREP_REQ_SENT). cause is an optional CauseRadioNetwork value;
// nil omits the IE.
func (p *Peer) SendHandoverCancel(srcXnUEID, tgtXnUEID int64, cause *xnapgen.Cause) error {
	req := &xnapgen.HandoverCancel{}
	src := xnapgen.NGRANnodeUEXnAPID(srcXnUEID)
	req.ProtocolIEs = append(req.ProtocolIEs, xnapgen.HandoverCancelIEsEntry{
		Id:          xnapgen.ProtocolIEID(xnapgen.IdSourceNGRANnodeUEXnAPID),
		Criticality: xnapgen.Criticality(CriticalityReject),
		Value: xnapgen.HandoverCancelIEsValue{
			Present:           xnapgen.HandoverCancelIEsValuePresentNGRANnodeUEXnAPID,
			NGRANnodeUEXnAPID: &src,
		},
	})
	if tgtXnUEID != 0 {
		tgt := xnapgen.NGRANnodeUEXnAPID(tgtXnUEID)
		req.ProtocolIEs = append(req.ProtocolIEs, xnapgen.HandoverCancelIEsEntry{
			Id:          xnapgen.ProtocolIEID(xnapgen.IdTargetNGRANnodeUEXnAPID),
			Criticality: xnapgen.Criticality(CriticalityIgnore),
			Value: xnapgen.HandoverCancelIEsValue{
				Present:           xnapgen.HandoverCancelIEsValuePresentNGRANnodeUEXnAPID,
				NGRANnodeUEXnAPID: &tgt,
			},
		})
	}
	if cause != nil {
		req.ProtocolIEs = append(req.ProtocolIEs, xnapgen.HandoverCancelIEsEntry{
			Id:          xnapgen.ProtocolIEID(xnapgen.IdCause),
			Criticality: xnapgen.Criticality(CriticalityIgnore),
			Value: xnapgen.HandoverCancelIEsValue{
				Present: xnapgen.HandoverCancelIEsValuePresentCause,
				Cause:   cause,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcHandoverCancel, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := p.sendLogged(0, enc); err != nil {
		return err
	}
	p.hoFSM(srcXnUEID, tgtXnUEID).Send(fsm.Event{Type: EvHandoverCancelSend})
	p.log.Infof("[xnap-%s] HandoverCancel src=%d tgt=%d", p.cfg.Name, srcXnUEID, tgtXnUEID)
	return nil
}

// SendHandoverRequest initiates §8.2.1 Handover Preparation toward
// this peer. srcXnUEID is the locally-allocated Source-NG-RAN-node-
// UE XnAP ID; snap captures the URLLC posture the source side
// wants carried to the target during TS 38.423 clause 8.2 handover.
//
// The Acknowledge / Failure paths drive the source-arm FSM through
// EvHandoverRequestAckRecv / EvHandoverRequestFailRecv.
func (p *Peer) SendHandoverRequest(srcXnUEID int64, snap HOFlowSnapshot) error {
	req := &xnapgen.HandoverRequest{}
	src := xnapgen.NGRANnodeUEXnAPID(srcXnUEID)
	req.ProtocolIEs = append(req.ProtocolIEs, xnapgen.HandoverRequestIEsEntry{
		Id:          xnapgen.ProtocolIEID(xnapgen.IdSourceNGRANnodeUEXnAPID),
		Criticality: xnapgen.Criticality(CriticalityReject),
		Value: xnapgen.HandoverRequestIEsValue{
			Present:           xnapgen.HandoverRequestIEsValuePresentNGRANnodeUEXnAPID,
			NGRANnodeUEXnAPID: &src,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcHandoverPreparation, CriticalityReject, req)
	if err != nil {
		return err
	}
	// Stage URLLC snapshot before posting Send so a quick Ack
	// finds it.
	p.StageHOFlow(srcXnUEID, snap)
	if err := p.sendLogged(0, enc); err != nil {
		p.releaseHOFlow(srcXnUEID)
		return err
	}
	p.hoFSM(srcXnUEID, 0).Send(fsm.Event{Type: EvHandoverRequestSend})
	if cb := p.hoObservers().attempt; cb != nil {
		cb()
	}
	if snap.URLLC {
		p.log.Infof("[xnap-%s] HandoverRequest src=%d URLLC=true 5QI=%d",
			p.cfg.Name, srcXnUEID, snap.FiveQI)
	}
	return nil
}

func (p *Peer) handleHandoverRequestAck(streamID uint16, body []byte) {
	pdu := &xnapgen.HandoverRequestAcknowledge{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode HandoverRequestAcknowledge: %v", p.cfg.Name, err)
		return
	}
	var srcID, tgtID int64
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(xnapgen.IdSourceNGRANnodeUEXnAPID):
			if ie.Value.NGRANnodeUEXnAPID != nil {
				srcID = int64(*ie.Value.NGRANnodeUEXnAPID)
			}
		case int64(xnapgen.IdTargetNGRANnodeUEXnAPID):
			if ie.Value.NGRANnodeUEXnAPID != nil {
				tgtID = int64(*ie.Value.NGRANnodeUEXnAPID)
			}
		}
	}
	p.log.Infof("[xnap-%s] HandoverRequestAcknowledge src=%d tgt=%d stream=%d",
		p.cfg.Name, srcID, tgtID, streamID)
	// FSM: source arm PREP_REQ_SENT → EXEC_PENDING; rekey from
	// (src,0) to (src,tgt) because tgt was just allocated.
	p.rekeyHOFSM(srcID, tgtID)
	p.hoFSM(srcID, tgtID).Send(fsm.Event{Type: EvHandoverRequestAckRecv})
}

func (p *Peer) handleHandoverRequestFailure(streamID uint16, body []byte) {
	pdu := &xnapgen.HandoverPreparationFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode HandoverPreparationFailure: %v", p.cfg.Name, err)
		return
	}
	var srcID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(xnapgen.IdSourceNGRANnodeUEXnAPID) && ie.Value.NGRANnodeUEXnAPID != nil {
			srcID = int64(*ie.Value.NGRANnodeUEXnAPID)
		}
	}
	p.log.Warnf("[xnap-%s] HandoverPreparationFailure src=%d stream=%d",
		p.cfg.Name, srcID, streamID)
	p.hoFSM(srcID, 0).Send(fsm.Event{Type: EvHandoverRequestFailRecv})
}

// handleSNStatusTransfer carries PDCP COUNT state across the handover
// per TS 38.423 §8.2.2.
func (p *Peer) handleSNStatusTransfer(streamID uint16, body []byte) {
	pdu := &xnapgen.SNStatusTransfer{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode SNStatusTransfer: %v", p.cfg.Name, err)
		return
	}
	_ = pdu
	p.log.Infof("[xnap-%s] SNStatusTransfer stream=%d", p.cfg.Name, streamID)
}

func (p *Peer) handleXnUEContextRelease(streamID uint16, body []byte) {
	pdu := &xnapgen.UEContextRelease{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode XnAP UEContextRelease: %v", p.cfg.Name, err)
		return
	}
	_ = pdu
	p.log.Infof("[xnap-%s] UEContextRelease stream=%d", p.cfg.Name, streamID)
}
