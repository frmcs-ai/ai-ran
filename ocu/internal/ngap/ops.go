// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// NGAP operational procedures (P1), per 3GPP TS 38.413. These
// don't carry user-plane state but matter for healthy ops:
//
//   - 9.2.5.7 Overload Start  — AMF tells RAN to throttle access
//   - 9.2.5.8 Overload Stop   — AMF clears the throttle
//   - 9.2.4.4 NAS Non-Delivery Indication — report failed NAS PDU
//   - 9.2.4.5 Reroute NAS Request — AMF redirects initial NAS
//   - 9.2.6.1 Uplink RAN Configuration Transfer
//   - 9.2.6.2 Downlink RAN Configuration Transfer
//   - 9.2.9.1 Trace Start
//   - 9.2.9.2 Trace Failure Indication
//   - 9.2.9.3 Deactivate Trace
//   - 9.2.9.4 Cell Traffic Trace
//   - 9.2.1.4 PDU Session Resource Notify
package ngap

import (
	"fmt"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// overloadActive tracks the AMF's last-known overload state. The
// CU can read this before sending Initial UE Message so it can
// hold off non-priority access during congestion. Exported as a
// method so the dashboard / RRC layer can poll.
func (m *Manager) OverloadActive() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.overloadOn
}

// HandleOverloadStart per TS 38.413 §9.2.6.14. AMF declares
// congestion; RAN throttles access.
func (m *Manager) HandleOverloadStart(streamID uint16, body []byte) error {
	pdu := &ngapgen.OverloadStart{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode OverloadStart: %w", err)
	}
	m.mu.Lock()
	m.overloadOn = true
	m.mu.Unlock()
	m.log.Warnf("[ngap] OverloadStart stream=%d ie_count=%d — throttling access",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleOverloadStop per TS 38.413 §9.2.6.15.
func (m *Manager) HandleOverloadStop(streamID uint16, body []byte) error {
	pdu := &ngapgen.OverloadStop{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode OverloadStop: %w", err)
	}
	m.mu.Lock()
	m.overloadOn = false
	m.mu.Unlock()
	m.log.Infof("[ngap] OverloadStop stream=%d ie_count=%d — access restored",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendNASNonDeliveryIndication reports that a NAS PDU couldn't be
// delivered to the UE (TS 38.413 §9.2.5.4). Class-2 — no response.
func (m *Manager) SendNASNonDeliveryIndication() error {
	return fmt.Errorf("ngap: NASNonDeliveryIndication originator disabled: mandatory UE IDs, NAS-PDU and Cause from TS 38.413 v19.3.0 are not modeled")
}

// HandleRerouteNASRequest per TS 38.413 §9.2.5.5. AMF redirects
// the initial NAS message to a different AMF. RAN re-sends.
func (m *Manager) HandleRerouteNASRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.RerouteNASRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode RerouteNASRequest: %w", err)
	}
	m.log.Infof("[ngap] RerouteNASRequest stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleDownlinkRANConfigurationTransfer per §9.2.6.2 — inter-RAN
// configuration message tunneled through the AMF. RAN logs +
// forwards to the appropriate target node.
func (m *Manager) HandleDownlinkRANConfigurationTransfer(streamID uint16, body []byte) error {
	pdu := &ngapgen.DownlinkRANConfigurationTransfer{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode DownlinkRANConfigurationTransfer: %w", err)
	}
	m.log.Infof("[ngap] DownlinkRANConfigurationTransfer stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendUplinkRANConfigurationTransfer per §9.2.6.1 — RAN-initiated
// inter-RAN message via the AMF.
func (m *Manager) SendUplinkRANConfigurationTransfer() error {
	return fmt.Errorf("ngap: UplinkRANConfigurationTransfer originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// HandleTraceStart per §9.2.9.1 — AMF asks RAN to start tracing
// a specific UE.
func (m *Manager) HandleTraceStart(streamID uint16, body []byte) error {
	pdu := &ngapgen.TraceStart{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode TraceStart: %w", err)
	}
	m.log.Infof("[ngap] TraceStart stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleDeactivateTrace per §9.2.9.3.
func (m *Manager) HandleDeactivateTrace(streamID uint16, body []byte) error {
	pdu := &ngapgen.DeactivateTrace{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode DeactivateTrace: %w", err)
	}
	m.log.Infof("[ngap] DeactivateTrace stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendTraceFailureIndication per §9.2.9.2 — RAN reports trace
// collection failed.
func (m *Manager) SendTraceFailureIndication() error {
	return fmt.Errorf("ngap: TraceFailureIndication originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// SendCellTrafficTrace per §9.2.9.4 — RAN reports cell-level
// trace data to the AMF.
func (m *Manager) SendCellTrafficTrace() error {
	return fmt.Errorf("ngap: CellTrafficTrace originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// SendPDUSessionResourceNotify per §9.2.1.4 — RAN tells the SMF
// about events affecting a PDU session.
func (m *Manager) SendPDUSessionResourceNotify() error {
	return fmt.Errorf("ngap: PDUSessionResourceNotify originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}
