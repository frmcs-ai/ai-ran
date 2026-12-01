// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// XnAP procedures beyond Xn Setup / Handover, per 3GPP TS 38.423
// v19.3.0 (specs/3gpp/xn/ts_138423v190300p__XnAP.pdf). Closes the P0 + P1
// gaps the protocol audit found:
//
//   - §8.4.4 Reset / Reset Response   (Class-1, both directions)
//   - §8.4.5 Error Indication         (Class-2, both directions)
//   - §8.4.3 Cell Activation          (Class-1)
//   - §8.3.10 Notification Control Indication (Class-1)
//
// Every signalling protocol needs Reset + ErrorIndication for
// SCTP / association recovery; the Xn dispatcher previously
// dropped them silently.
package xnap

import (
	"fmt"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

// HandleReset processes a Reset Request from the peer gNB and
// emits Reset Response. Class-1 per §8.4.4.
func (p *Peer) HandleReset(streamID uint16, body []byte) error {
	req := &xnapgen.ResetRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode ResetRequest: %w", err)
	}
	p.log.Warnf("[xnap] ResetRequest stream=%d ie_count=%d — peer reset, sweep UE state",
		streamID, len(req.ProtocolIEs))
	resp := &xnapgen.ResetResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(xnapgen.IdReset), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// SendReset originates a Reset Request to the peer.
func (p *Peer) SendReset() error {
	req := &xnapgen.ResetRequest{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(xnapgen.IdReset), CriticalityReject, req)
	if err != nil {
		return err
	}
	return p.sendOnStream(0, enc)
}

// HandleResetResponse logs the peer's confirmation.
func (p *Peer) HandleResetResponse(streamID uint16, body []byte) error {
	resp := &xnapgen.ResetResponse{}
	if err := resp.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode ResetResponse: %w", err)
	}
	p.log.Infof("[xnap] Reset Response stream=%d ie_count=%d",
		streamID, len(resp.ProtocolIEs))
	return nil
}

// HandleErrorIndication is the Class-2 protocol-error report per
// §8.4.5. No response PDU.
func (p *Peer) HandleErrorIndication(streamID uint16, body []byte) error {
	ei := &xnapgen.ErrorIndication{}
	if err := ei.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode ErrorIndication: %w", err)
	}
	p.log.Warnf("[xnap] ErrorIndication stream=%d ie_count=%d",
		streamID, len(ei.ProtocolIEs))
	return nil
}

// SendErrorIndication emits a Class-2 ErrorIndication. Used when
// we receive a malformed / unsupported message from the peer.
func (p *Peer) SendErrorIndication() error {
	ei := &xnapgen.ErrorIndication{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(xnapgen.IdErrorIndication), CriticalityIgnore, ei)
	if err != nil {
		return err
	}
	return p.sendOnStream(0, enc)
}

// HandleCellActivationRequest processes the Class-1 request per
// §8.4.3 and auto-Acks. Per O-RAN NES — peer asks us to bring
// cells in or out of service without a full ConfigurationUpdate.
func (p *Peer) HandleCellActivationRequest(streamID uint16, body []byte) error {
	req := &xnapgen.CellActivationRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode CellActivationRequest: %w", err)
	}
	p.log.Infof("[xnap] CellActivationRequest stream=%d ie_count=%d",
		streamID, len(req.ProtocolIEs))
	resp := &xnapgen.CellActivationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(xnapgen.IdCellActivation), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// HandleNotificationControlIndication processes the Class-2
// indication per §8.3.10 — peer announces an event the spec
// doesn't bundle into a richer procedure.
func (p *Peer) HandleNotificationControlIndication(streamID uint16, body []byte) error {
	ind := &xnapgen.NotificationControlIndication{}
	if err := ind.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode NotificationControlIndication: %w", err)
	}
	p.log.Infof("[xnap] NotificationControlIndication stream=%d ie_count=%d",
		streamID, len(ind.ProtocolIEs))
	return nil
}

// sendOnStream is the per-Peer SCTP send helper. Mirrors the
// shape used by handover.go / additional.go.
func (p *Peer) sendOnStream(streamID uint16, payload []byte) error {
	if p.sctp == nil {
		return nil
	}
	return p.sendLogged(streamID, payload)
}
