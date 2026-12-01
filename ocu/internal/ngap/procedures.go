// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// NGAP elementary procedures beyond NG Setup, per 3GPP TS 38.413.
// Reset / ErrorIndication / AMFConfigurationUpdate handlers and
// the NGReset originator live in handlers.go + originators.go;
// this file adds:
//
//   - ErrorIndication handler (RAN-side decode + log)
//   - RANConfigurationUpdate originator (Class-1) +
//     handlers for the Acknowledge / Failure outcomes
//   - AMFStatusIndication handler (AMF emits, RAN consumes)

package ngap

import (
	"fmt"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// HandleErrorIndication processes a Class-2 ErrorIndication from
// the AMF. TS 38.413 §8.7.2 — the AMF signals a protocol error;
// the RAN logs it and continues. No response PDU is emitted.
func (m *Manager) HandleErrorIndication(streamID uint16, body []byte) error {
	pdu := &ngapgen.ErrorIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode ErrorIndication: %w", err)
	}
	m.log.Warnf("[ngap] ErrorIndication stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleAMFStatusIndication processes an AMFStatusIndication
// (Class-2, TS 38.413 §8.7.6). The AMF announces its set of
// "unavailable" GUAMI values so the RAN can stop selecting them
// for paging / handover. We log the announcement; the actual
// AMF-set filtering lands when the RAN-side AMF pool grows.
func (m *Manager) HandleAMFStatusIndication(streamID uint16, body []byte) error {
	pdu := &ngapgen.AMFStatusIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode AMFStatusIndication: %w", err)
	}
	m.log.Infof("[ngap] AMFStatusIndication stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendErrorIndication emits a Class-2 ErrorIndication. RAN side
// uses this when it receives a malformed / unsupported message
// from the AMF. The cause / criticality-diagnostics fields are
// kept empty for now — callers populate via the IEs list below
// as we wire specific error sites.
func (m *Manager) SendErrorIndication() error {
	return fmt.Errorf("ngap: ErrorIndication originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// SendRANConfigurationUpdate is the Class-1 originator (TS 38.413
// §8.7.5). RAN-side announces a configuration change to the AMF —
// e.g. supported PLMN list change, gNB rename. Today we emit an
// empty IE list so the procedure round-trips for liveness /
// keep-alive; richer payload lands when CU-CP exposes the right
// hooks.
func (m *Manager) SendRANConfigurationUpdate() error {
	return fmt.Errorf("ngap: RANConfigurationUpdate originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// HandleRANConfigurationUpdateAcknowledge logs the AMF's positive
// outcome of a SendRANConfigurationUpdate.
func (m *Manager) HandleRANConfigurationUpdateAcknowledge(streamID uint16, body []byte) error {
	pdu := &ngapgen.RANConfigurationUpdateAcknowledge{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode RANConfigurationUpdateAck: %w", err)
	}
	m.log.Infof("[ngap] RANConfigurationUpdate Acknowledge stream=%d", streamID)
	return nil
}

// HandleRANConfigurationUpdateFailure logs the AMF's rejection.
func (m *Manager) HandleRANConfigurationUpdateFailure(streamID uint16, body []byte) error {
	pdu := &ngapgen.RANConfigurationUpdateFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode RANConfigurationUpdateFailure: %w", err)
	}
	m.log.Warnf("[ngap] RANConfigurationUpdate Failure stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}
