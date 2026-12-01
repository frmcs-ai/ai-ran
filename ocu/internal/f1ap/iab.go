// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// F1AP IAB (Integrated Access and Backhaul) procedures, per
// 3GPP TS 38.473 §8.10 "IAB Procedures". All Class-1 — Handle + auto-Acknowledge.
package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// HandleBAPMappingConfiguration (§8.10.1) — BAP routing config.
func (m *Manager) HandleBAPMappingConfiguration(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.BAPMappingConfiguration{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode BAPMappingConfiguration: %w", err)
	}
	m.log.Infof("[f1ap] BAPMappingConfiguration assoc=%d", assoc)
	ack := &f1apgen.BAPMappingConfigurationAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(f1apgen.IdBAPMappingConfiguration), CriticalityReject, ack)
	if err != nil {
		return err
	}
	return m.sendTo(assoc, streamID, enc)
}

// HandleIABTNLAddressRequest (§8.10.3) — IAB TNL allocation.
func (m *Manager) HandleIABTNLAddressRequest(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.IABTNLAddressRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode IABTNLAddressRequest: %w", err)
	}
	m.log.Infof("[f1ap] IABTNLAddressRequest assoc=%d", assoc)
	resp := &f1apgen.IABTNLAddressResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(f1apgen.IdIABTNLAddressAllocation), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendTo(assoc, streamID, enc)
}

// HandleIABUPConfigurationUpdateRequest (§8.10.4).
func (m *Manager) HandleIABUPConfigurationUpdateRequest(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.IABUPConfigurationUpdateRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode IABUPConfigurationUpdateRequest: %w", err)
	}
	m.log.Infof("[f1ap] IABUPConfigurationUpdateRequest assoc=%d", assoc)
	resp := &f1apgen.IABUPConfigurationUpdateResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(f1apgen.IdIABUPConfigurationUpdate), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendTo(assoc, streamID, enc)
}
