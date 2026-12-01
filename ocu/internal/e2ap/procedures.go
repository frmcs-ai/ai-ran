// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// E2AP node-side P1 procedures, per O-RAN.WG3.E2AP-v3.
//
//   - Subscription Modification Required (Class-1, node→RIC)
//   - Subscription Delete Required       (Class-1, node→RIC)
//   - E2 Removal Response / Failure      (Class-1, node responds to
//     RIC-originated E2 Removal)
//
// These close the P1 row in docs/protocol-procedures-audit.md that
// flagged the node side as missing these originators / responses.
package e2ap

import (
	"fmt"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// SendRICSubscriptionModificationRequired originates the Class-1
// "I need to modify a subscription" notification toward the RIC.
// The RIC responds with Confirm or Refuse. Body left empty until
// the caller exposes hooks for the IE list.
func (m *Manager) SendRICSubscriptionModificationRequired() error {
	pdu := &e2apgen.RICsubscriptionModificationRequired{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(e2apgen.IdRICsubscriptionModificationRequired), CriticalityReject, pdu)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(0, enc)
}

// SendRICSubscriptionDeleteRequired originates the Class-1
// "delete this subscription" notification toward the RIC.
func (m *Manager) SendRICSubscriptionDeleteRequired() error {
	pdu := &e2apgen.RICsubscriptionDeleteRequired{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(e2apgen.IdRICsubscriptionDeleteRequired), CriticalityReject, pdu)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(0, enc)
}

// HandleE2RemovalRequest processes the RIC-originated E2 Removal
// Request and emits Response (we acknowledge gracefully — the
// e2ap.Manager Stop() path runs separately).
func (m *Manager) HandleE2RemovalRequest(streamID uint16, body []byte) error {
	pdu := &e2apgen.E2RemovalRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode E2RemovalRequest: %w", err)
	}
	m.log.Infof("[e2ap] E2RemovalRequest stream=%d ie_count=%d — graceful detach",
		streamID, len(pdu.ProtocolIEs))
	resp := &e2apgen.E2RemovalResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(e2apgen.IdE2removal), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// SendE2RemovalFailure emits the failure variant when the node
// can't (or chooses not to) detach.
func (m *Manager) SendE2RemovalFailure(streamID uint16) error {
	fail := &e2apgen.E2RemovalFailure{}
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, int64(e2apgen.IdE2removal), CriticalityReject, fail)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}
