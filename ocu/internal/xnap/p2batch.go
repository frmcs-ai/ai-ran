// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// XnAP P1+P2 remainder, per TS 38.423 v19.3.0
// (specs/3gpp/xn/ts_138423v190300p__XnAP.pdf):
//
//   - §8.2.4 Retrieve UE Context (Class-1) — RRC Resume across gNBs
//   - §8.2.6 Xn-U Address Indication (Class-2) — post-HO tunnel setup
//   - §8.3.9 RRC Transfer (Class-2) — EN-DC SN→MN forwarding
package xnap

import (
	"fmt"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

// HandleRetrieveUEContextRequest processes the Class-1 request and
// auto-Acks with Response. Body left empty; caller fills the
// transferred UE context when integration with RRC Resume lands.
func (p *Peer) HandleRetrieveUEContextRequest(streamID uint16, body []byte) error {
	req := &xnapgen.RetrieveUEContextRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode RetrieveUEContextRequest: %w", err)
	}
	p.log.Infof("[xnap] RetrieveUEContextRequest stream=%d ie_count=%d",
		streamID, len(req.ProtocolIEs))
	resp := &xnapgen.RetrieveUEContextResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(xnapgen.IdRetrieveUEContext), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// SendRetrieveUEContextFailure emits the failure variant when the
// target gNB can't retrieve the context.
func (p *Peer) SendRetrieveUEContextFailure(streamID uint16) error {
	fail := &xnapgen.RetrieveUEContextFailure{}
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, int64(xnapgen.IdRetrieveUEContext), CriticalityReject, fail)
	if err != nil {
		return err
	}
	return p.sendOnStream(streamID, enc)
}

// HandleXnUAddressIndication per §8.2.6 — peer announces its
// Xn-U transport address (used post-HO for tunnel setup).
func (p *Peer) HandleXnUAddressIndication(streamID uint16, body []byte) error {
	ind := &xnapgen.XnUAddressIndication{}
	if err := ind.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode XnUAddressIndication: %w", err)
	}
	p.log.Infof("[xnap] XnUAddressIndication stream=%d ie_count=%d",
		streamID, len(ind.ProtocolIEs))
	return nil
}

// SendXnUAddressIndication originates the address announcement.
func (p *Peer) SendXnUAddressIndication() error {
	ind := &xnapgen.XnUAddressIndication{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(xnapgen.IdXnUAddressIndication), CriticalityIgnore, ind)
	if err != nil {
		return err
	}
	return p.sendOnStream(0, enc)
}

// HandleRRCTransfer per §8.3.9 — EN-DC SN→MN forwarding of an
// RRC container. NSA-only; logged for diagnostic visibility.
func (p *Peer) HandleRRCTransfer(streamID uint16, body []byte) error {
	tr := &xnapgen.RRCTransfer{}
	if err := tr.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("xnap: decode RRCTransfer: %w", err)
	}
	p.log.Infof("[xnap] RRCTransfer stream=%d ie_count=%d",
		streamID, len(tr.ProtocolIEs))
	return nil
}
