// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// SendHandoverSuccess closes the loop after Handover Preparation —
// target gNB tells source that the UE has arrived.
func (p *Peer) SendHandoverSuccess(srcID, tgtID int64) error {
	pdu := &xnapgen.HandoverSuccess{}
	src := xnapgen.NGRANnodeUEXnAPID(srcID)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, xnapgen.HandoverSuccessIEsEntry{
		Id:          xnapgen.ProtocolIEID(xnapgen.IdSourceNGRANnodeUEXnAPID),
		Criticality: xnapgen.Criticality(CriticalityReject),
		Value: xnapgen.HandoverSuccessIEsValue{
			Present:           xnapgen.HandoverSuccessIEsValuePresentNGRANnodeUEXnAPID,
			NGRANnodeUEXnAPID: &src,
		},
	})
	tgt := xnapgen.NGRANnodeUEXnAPID(tgtID)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, xnapgen.HandoverSuccessIEsEntry{
		Id:          xnapgen.ProtocolIEID(xnapgen.IdTargetNGRANnodeUEXnAPID),
		Criticality: xnapgen.Criticality(CriticalityReject),
		Value: xnapgen.HandoverSuccessIEsValue{
			Present:           xnapgen.HandoverSuccessIEsValuePresentNGRANnodeUEXnAPID,
			NGRANnodeUEXnAPID: &tgt,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcHandoverSuccess, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return p.sendLogged(0, enc)
}

func (p *Peer) handleHandoverSuccess(streamID uint16, body []byte) {
	pdu := &xnapgen.HandoverSuccess{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode HandoverSuccess: %v", p.cfg.Name, err)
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
	p.log.Infof("[xnap-%s] HandoverSuccess src=%d tgt=%d stream=%d",
		p.cfg.Name, srcID, tgtID, streamID)
	// Post TS 38.423 clause 8.2.8 HandoverSuccess so the per-UE HOFSM
	// transitions COMPLETED + the cho.Manager bridge (if wired)
	// cancels sibling CHO candidates.
	p.hoFSM(srcID, tgtID).Send(fsm.Event{Type: EvHandoverSuccess})
	if cb := p.handoverSuccessObserver(); cb != nil {
		cb(srcID, tgtID)
	}
}

// SetHandoverSuccessObserver registers a callback fired when an
// inbound §8.2.8 HandoverSuccess arrives — cho.Manager binds this
// to Execute(ue, srcXn) so sibling cancel runs automatically.
func (p *Peer) SetHandoverSuccessObserver(cb func(srcXnUEID, tgtXnUEID int64)) {
	p.mu.Lock()
	p.hoSuccessObs = cb
	p.mu.Unlock()
}

func (p *Peer) handoverSuccessObserver() func(int64, int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hoSuccessObs
}

// SendRANPaging asks the peer gNB to page a UE on its cells (used
// when a UE moved to a peer's tracking area).
func (p *Peer) SendRANPaging(extras []xnapgen.RANPagingIEsEntry) error {
	pdu := &xnapgen.RANPaging{}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, extras...)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRANPaging, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return p.sendLogged(0, enc)
}

func (p *Peer) handleRANPaging(streamID uint16, body []byte) {
	pdu := &xnapgen.RANPaging{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode RANPaging: %v", p.cfg.Name, err)
		return
	}
	p.log.Infof("[xnap-%s] RANPaging stream=%d ies=%d", p.cfg.Name, streamID, len(pdu.ProtocolIEs))
}

// SendXnRemoval initiates teardown of the Xn association.
func (p *Peer) SendXnRemoval() error {
	pdu := &xnapgen.XnRemovalRequest{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcXnRemoval, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return p.sendLogged(0, enc)
}

func (p *Peer) handleXnRemovalRequest(streamID uint16, body []byte) {
	pdu := &xnapgen.XnRemovalRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode XnRemovalRequest: %v", p.cfg.Name, err)
		return
	}
	_ = pdu
	resp := &xnapgen.XnRemovalResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcXnRemoval, CriticalityReject, resp)
	if err != nil {
		p.log.Warnf("[xnap-%s] encode XnRemovalResponse: %v", p.cfg.Name, err)
		return
	}
	if err := p.sendLogged(streamID, enc); err != nil {
		p.log.Warnf("[xnap-%s] send XnRemovalResponse: %v", p.cfg.Name, err)
	}
}

func (p *Peer) handleActivityNotification(streamID uint16, body []byte) {
	pdu := &xnapgen.ActivityNotification{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode ActivityNotification: %v", p.cfg.Name, err)
		return
	}
	p.log.Infof("[xnap-%s] ActivityNotification stream=%d ies=%d", p.cfg.Name, streamID, len(pdu.ProtocolIEs))
}

func (p *Peer) handleNGRANNodeConfigurationUpdate(streamID uint16, body []byte) {
	pdu := &xnapgen.NGRANNodeConfigurationUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		p.log.Warnf("[xnap-%s] decode NGRANNodeConfigurationUpdate: %v", p.cfg.Name, err)
		return
	}
	p.log.Infof("[xnap-%s] NGRANNodeConfigurationUpdate stream=%d ies=%d", p.cfg.Name, streamID, len(pdu.ProtocolIEs))
	ack := &xnapgen.NGRANNodeConfigurationUpdateAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcNGRANNodeConfigUpdate, CriticalityReject, ack)
	if err != nil {
		p.log.Warnf("[xnap-%s] encode NGRANNodeConfigurationUpdateAcknowledge: %v", p.cfg.Name, err)
		return
	}
	if err := p.sendLogged(streamID, enc); err != nil {
		p.log.Warnf("[xnap-%s] send NGRANNodeConfigurationUpdateAcknowledge: %v", p.cfg.Name, err)
	}
}
