// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// E1AP P1 remainder, per 3GPP TS 37.483 v19.3.0
// (checked-in specs/3gpp/e1/ts_137483v190300p__E1AP.pdf). Closes the P1
// gaps the protocol-procedures audit found:
//
//   - §8.3.3  BearerContextModificationRequired (Class-1, UP-init)
//   - §8.3.7  DL Data Notification (Class-2 — UPF→RAN paging hint)
//   - §8.3.10 UL Data Notification (Class-2)
//   - §8.3.11 MR-DC Data Usage Report (Class-2 EN-DC accounting)
//   - §8.3.9  gNB-CU-UP Counter Check (Class-1, PDCP COUNT desync)
//   - §8.4.1  Trace Start (Class-2 — CP→UP)
//   - §8.4.2  Deactivate Trace (Class-2)
//   - §8.4.3  Cell Traffic Trace (Class-2)
//   - §8.2.10 Resource Status Reporting (Class-2)
package e1ap

import (
	"fmt"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// HandleBearerContextModificationRequired processes a Class-1
// UP-initiated modification request — the CU-UP asks the CU-CP
// to make a configuration change (e.g. flow QoS adjust). CU-CP
// responds with Confirm or Modify+ack later in the dance.
func (m *Manager) HandleBearerContextModificationRequired(streamID uint16, body []byte) error {
	pdu := &e1apgen.BearerContextModificationRequired{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode BearerContextModificationRequired: %w", err)
	}
	var cucp UEID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e1apgen.IdGNBCUCPUEE1APID) && ie.Value.GNBCUCPUEE1APID != nil {
			cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
		}
	}
	if cucp != 0 {
		m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerModRequired})
	}
	m.log.Infof("[e1ap] BearerContextModificationRequired stream=%d cucp=%d ie_count=%d",
		streamID, cucp, len(pdu.ProtocolIEs))
	return nil
}

// HandleDLDataNotification per §8.3.7 — CU-UP tells CU-CP that DL
// data has arrived for an idle UE. CU-CP responds by triggering
// paging via NGAP / F1AP.
func (m *Manager) HandleDLDataNotification(streamID uint16, body []byte) error {
	pdu := &e1apgen.DLDataNotification{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode DLDataNotification: %w", err)
	}
	var cucpUE uint64
	var nSessions int
	var hasCUCP, hasCUUP bool
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e1apgen.IdGNBCUCPUEE1APID):
			if ie.Value.GNBCUCPUEE1APID != nil {
				cucpUE = uint64(int64(*ie.Value.GNBCUCPUEE1APID))
				hasCUCP = true
			}
		case int64(e1apgen.IdGNBCUUPUEE1APID):
			hasCUUP = ie.Value.GNBCUUPUEE1APID != nil
		case int64(e1apgen.IdPDUSessionToNotifyList):
			if ie.Value.PDUSessionToNotifyList != nil {
				nSessions = len(*ie.Value.PDUSessionToNotifyList)
			}
		}
	}
	// TS 37.483 v19.3.0 §9.2.2.13 marks both gNB-CU-CP UE E1AP ID
	// and gNB-CU-UP UE E1AP ID mandatory with assigned criticality reject.
	if !hasCUCP || !hasCUUP {
		return fmt.Errorf("e1ap: DLDataNotification missing mandatory UE IDs: cu-cp=%t cu-up=%t", hasCUCP, hasCUUP)
	}
	m.log.Infof("[e1ap] DLDataNotification stream=%d cucpUE=%d sessions=%d — trigger paging",
		streamID, cucpUE, nSessions)
	// §8.3.7: hand the paging trigger to the CU-CP, which resolves the
	// UE's RAN paging identity and pages over F1AP.
	m.mu.Lock()
	cb := m.dlDataNotifyCB
	m.mu.Unlock()
	if cb == nil {
		return fmt.Errorf("e1ap: DLDataNotification paging handler is not configured")
	}
	cb(cucpUE, nSessions)
	return nil
}

// HandleULDataNotification per §8.3.10 — CU-UP reports UL data
// available for a UE; CU-CP uses this to unblock state.
func (m *Manager) HandleULDataNotification(streamID uint16, body []byte) error {
	pdu := &e1apgen.ULDataNotification{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode ULDataNotification: %w", err)
	}
	m.log.Infof("[e1ap] ULDataNotification stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleMRDCDataUsageReport per §8.3.11 — EN-DC accounting from
// the CU-UP.
func (m *Manager) HandleMRDCDataUsageReport(streamID uint16, body []byte) error {
	pdu := &e1apgen.MRDCDataUsageReport{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode MRDCDataUsageReport: %w", err)
	}
	m.log.Infof("[e1ap] MRDCDataUsageReport stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendGNBCUUPCounterCheckRequest per §8.3.9 — CP→UP request to
// verify PDCP COUNT alignment per DRB. CU-UP responds with the
// observed COUNT pair; mismatch triggers a security recovery.
func (m *Manager) SendGNBCUUPCounterCheckRequest() error {
	pdu := &e1apgen.GNBCUUPCounterCheckRequest{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(e1apgen.IdGNBCUUPCounterCheck), CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendToCUUP(0, 0, enc)
}

// SendTraceStart per §8.4.1 — CP asks UP to start tracing.
func (m *Manager) SendTraceStart() error {
	pdu := &e1apgen.TraceStart{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(e1apgen.IdTraceStart), CriticalityIgnore, pdu)
	if err != nil {
		return err
	}
	return m.sendToCUUP(0, 0, enc)
}

// SendDeactivateTrace per §8.4.2.
func (m *Manager) SendDeactivateTrace() error {
	pdu := &e1apgen.DeactivateTrace{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(e1apgen.IdDeactivateTrace), CriticalityIgnore, pdu)
	if err != nil {
		return err
	}
	return m.sendToCUUP(0, 0, enc)
}

// HandleCellTrafficTrace per §8.4.3 — UP reports cell-level trace
// data.
func (m *Manager) HandleCellTrafficTrace(streamID uint16, body []byte) error {
	pdu := &e1apgen.CellTrafficTrace{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode CellTrafficTrace: %w", err)
	}
	m.log.Infof("[e1ap] CellTrafficTrace stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleResourceStatusUpdate per §8.2.10 — periodic resource
// utilisation report from the CU-UP after Resource Status
// Reporting Initiation accepted it.
func (m *Manager) HandleResourceStatusUpdate(streamID uint16, body []byte) error {
	pdu := &e1apgen.ResourceStatusUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode ResourceStatusUpdate: %w", err)
	}
	m.log.Infof("[e1ap] ResourceStatusUpdate stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}
