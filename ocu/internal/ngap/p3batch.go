// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// NGAP P3 batch — Rel-17 multicast + broadcast session
// procedures and MT Communication / RAN Paging.
//
// These are research-stage / specialised use cases (mission-
// critical, IoT MBS, broadcast TV). Wired as minimal handlers so
// the dispatcher's default arm doesn't log them as "unhandled" —
// each becomes a properly-decoded structured log entry.
package ngap

import (
	"fmt"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// Broadcast Session Setup (§9.2.13.1) — Rel-17 MBS.
func (m *Manager) HandleBroadcastSessionSetupRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.BroadcastSessionSetupRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode BroadcastSessionSetupRequest: %w", err)
	}
	m.log.Infof("[ngap] BroadcastSessionSetupRequest stream=%d", streamID)
	resp := &ngapgen.BroadcastSessionSetupResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdBroadcastSessionSetup), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// Broadcast Session Modification (§9.2.13.2).
func (m *Manager) HandleBroadcastSessionModificationRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.BroadcastSessionModificationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode BroadcastSessionModificationRequest: %w", err)
	}
	m.log.Infof("[ngap] BroadcastSessionModificationRequest stream=%d", streamID)
	resp := &ngapgen.BroadcastSessionModificationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdBroadcastSessionModification), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// Broadcast Session Release (§9.2.13.3).
func (m *Manager) HandleBroadcastSessionReleaseRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.BroadcastSessionReleaseRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode BroadcastSessionReleaseRequest: %w", err)
	}
	m.log.Infof("[ngap] BroadcastSessionReleaseRequest stream=%d", streamID)
	resp := &ngapgen.BroadcastSessionReleaseResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdBroadcastSessionRelease), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// Multicast Session Activation (§9.2.14.1).
func (m *Manager) HandleMulticastSessionActivationRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.MulticastSessionActivationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode MulticastSessionActivationRequest: %w", err)
	}
	m.log.Infof("[ngap] MulticastSessionActivationRequest stream=%d", streamID)
	resp := &ngapgen.MulticastSessionActivationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdMulticastSessionActivation), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// Multicast Session Deactivation (§9.2.14.2).
func (m *Manager) HandleMulticastSessionDeactivationRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.MulticastSessionDeactivationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode MulticastSessionDeactivationRequest: %w", err)
	}
	m.log.Infof("[ngap] MulticastSessionDeactivationRequest stream=%d", streamID)
	resp := &ngapgen.MulticastSessionDeactivationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdMulticastSessionDeactivation), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// Multicast Session Update (§9.2.14.3).
func (m *Manager) HandleMulticastSessionUpdateRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.MulticastSessionUpdateRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode MulticastSessionUpdateRequest: %w", err)
	}
	m.log.Infof("[ngap] MulticastSessionUpdateRequest stream=%d", streamID)
	resp := &ngapgen.MulticastSessionUpdateResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdMulticastSessionUpdate), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// Multicast Group Paging (§9.2.14.4).
func (m *Manager) HandleMulticastGroupPaging(streamID uint16, body []byte) error {
	pdu := &ngapgen.MulticastGroupPaging{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode MulticastGroupPaging: %w", err)
	}
	m.log.Infof("[ngap] MulticastGroupPaging stream=%d", streamID)
	return nil
}

// Distribution Setup / Release (§9.2.13.4/5).
func (m *Manager) HandleDistributionSetupRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.DistributionSetupRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode DistributionSetupRequest: %w", err)
	}
	m.log.Infof("[ngap] DistributionSetupRequest stream=%d", streamID)
	return nil
}

func (m *Manager) HandleDistributionReleaseRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.DistributionReleaseRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode DistributionReleaseRequest: %w", err)
	}
	m.log.Infof("[ngap] DistributionReleaseRequest stream=%d", streamID)
	return nil
}

// MT Communication Handling (§9.2.15.1).
func (m *Manager) HandleMTCommunicationHandlingRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.MTCommunicationHandlingRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode MTCommunicationHandlingRequest: %w", err)
	}
	m.log.Infof("[ngap] MTCommunicationHandlingRequest stream=%d", streamID)
	return nil
}
