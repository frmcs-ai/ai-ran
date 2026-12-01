// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"sync/atomic"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// handleReset — either side; sweep bearer state, emit Acknowledge.
func (m *Manager) handleReset(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &e1apgen.Reset{}
	if err := req.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode Reset: %v", err)
		return
	}
	var txID int64
	for _, ie := range req.ProtocolIEs {
		if int64(ie.Id) == int64(e1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	m.log.Infof("[e1ap] Reset stream=%d txID=%d", streamID, txID)
	// Wipe bearer state.
	for _, b := range m.bearers.snapshot() {
		m.bearers.Remove(b.CUCPUEID)
	}
	ack := &e1apgen.ResetAcknowledge{}
	tx := e1apgen.TransactionID(txID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, e1apgen.ResetAcknowledgeIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdTransactionID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.ResetAcknowledgeIEsValue{
			Present:       e1apgen.ResetAcknowledgeIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcReset, CriticalityReject, ack)
	if err != nil {
		m.log.Warnf("[e1ap] encode Reset Acknowledge: %v", err)
		return
	}
	if err := m.replyTo(assoc, streamID, enc); err != nil {
		m.log.Warnf("[e1ap] send Reset Acknowledge: %v", err)
	}
}

// ───── Peer-Setup receive (CU-CP receives GNBCUUPE1SetupRequest) ──

func (m *Manager) handleGNBCUUPE1SetupRequest(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &e1apgen.GNBCUUPE1SetupRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode GNBCUUPE1SetupRequest: %v", err)
		return
	}
	var txID int64
	var cuupID uint64
	var cuupName string
	for _, ie := range req.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e1apgen.IdTransactionID):
			if ie.Value.TransactionID != nil {
				txID = int64(*ie.Value.TransactionID)
			}
		case int64(e1apgen.IdGNBCUUPID):
			if ie.Value.GNBCUUPID != nil {
				cuupID = uint64(*ie.Value.GNBCUUPID)
			}
		case int64(e1apgen.IdGNBCUUPName):
			if ie.Value.GNBCUUPName != nil {
				cuupName = string(*ie.Value.GNBCUUPName)
			}
		}
	}
	// Register the CU-UP against the ACTUAL association that carried
	// this Setup Request (threaded in via dispatch), so a CU-CP
	// fronting several CU-UPs tracks each one race-free and routes
	// bearer contexts back to the right peer even when setups from
	// different CU-UPs interleave. TS 37.483 §8.2.3.2 says the
	// exchanged data is stored and used while a TNL association is
	// operational, so association is the lifetime/key boundary here.
	m.cuups.Register(&CUUP{Assoc: assoc, ID: cuupID, Name: cuupName})
	m.log.Infof("[e1ap] GNBCUUPE1SetupRequest stream=%d txID=%d cuupID=%d name=%q assoc=%d (CU-UPs up: %d)",
		streamID, txID, cuupID, cuupName, assoc, m.cuups.Count())
	resp := &e1apgen.GNBCUUPE1SetupResponse{}
	tx := e1apgen.TransactionID(txID)
	resp.ProtocolIEs = append(resp.ProtocolIEs, e1apgen.GNBCUUPE1SetupResponseIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdTransactionID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.GNBCUUPE1SetupResponseIEsValue{
			Present:       e1apgen.GNBCUUPE1SetupResponseIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcGNBCUUPE1Setup, CriticalityReject, resp)
	if err != nil {
		m.log.Warnf("[e1ap] encode GNBCUUPE1SetupResponse: %v", err)
		return
	}
	if err := m.srv.SendTo(assoc, streamID, enc); err != nil {
		m.log.Warnf("[e1ap] send GNBCUUPE1SetupResponse: %v", err)
		return
	}
	// CU-CP side: the association is now fully up at the
	// application layer. Mark connected — there's no FSM
	// EvSCTPUp→sendSetup chain on this role (passive listener),
	// so this is the place that flips the bit.
	m.onConnected()
}

// ───── Peer-Setup receive (CU-UP receives GNBCUCPE1SetupRequest) ──

func (m *Manager) handleGNBCUCPE1SetupRequest(streamID uint16, body []byte) {
	req := &e1apgen.GNBCUCPE1SetupRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode GNBCUCPE1SetupRequest: %v", err)
		return
	}
	var txID int64
	for _, ie := range req.ProtocolIEs {
		if int64(ie.Id) == int64(e1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	m.log.Infof("[e1ap] GNBCUCPE1SetupRequest stream=%d txID=%d", streamID, txID)
	resp := &e1apgen.GNBCUCPE1SetupResponse{}
	tx := e1apgen.TransactionID(txID)
	resp.ProtocolIEs = append(resp.ProtocolIEs, e1apgen.GNBCUCPE1SetupResponseIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdTransactionID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.GNBCUCPE1SetupResponseIEsValue{
			Present:       e1apgen.GNBCUCPE1SetupResponseIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcGNBCUCPE1Setup, CriticalityReject, resp)
	if err != nil {
		m.log.Warnf("[e1ap] encode GNBCUCPE1SetupResponse: %v", err)
		return
	}
	if err := m.send(streamID, enc); err != nil {
		m.log.Warnf("[e1ap] send GNBCUCPE1SetupResponse: %v", err)
	}
}

// ───── Configuration Updates (§8.2.5 / §8.2.6) ────────────────────

func (m *Manager) handleGNBCUCPConfigurationUpdate(streamID uint16, body []byte) {
	pdu := &e1apgen.GNBCUCPConfigurationUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode GNBCUCPConfigurationUpdate: %v", err)
		return
	}
	var txID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	m.log.Infof("[e1ap] GNBCUCPConfigurationUpdate stream=%d txID=%d", streamID, txID)
	ack := &e1apgen.GNBCUCPConfigurationUpdateAcknowledge{}
	tx := e1apgen.TransactionID(txID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, e1apgen.GNBCUCPConfigurationUpdateAcknowledgeIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdTransactionID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.GNBCUCPConfigurationUpdateAcknowledgeIEsValue{
			Present:       e1apgen.GNBCUCPConfigurationUpdateAcknowledgeIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcGNBCUCPConfigurationUpdate, CriticalityReject, ack)
	if err != nil {
		m.log.Warnf("[e1ap] encode GNBCUCPConfigurationUpdateAcknowledge: %v", err)
		return
	}
	if err := m.send(streamID, enc); err != nil {
		m.log.Warnf("[e1ap] send GNBCUCPConfigurationUpdateAcknowledge: %v", err)
	}
}

func (m *Manager) handleGNBCUUPConfigurationUpdate(assoc sctp.AssocID, streamID uint16, body []byte) {
	pdu := &e1apgen.GNBCUUPConfigurationUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode GNBCUUPConfigurationUpdate: %v", err)
		return
	}
	var txID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	m.log.Infof("[e1ap] GNBCUUPConfigurationUpdate stream=%d txID=%d", streamID, txID)
	ack := &e1apgen.GNBCUUPConfigurationUpdateAcknowledge{}
	tx := e1apgen.TransactionID(txID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, e1apgen.GNBCUUPConfigurationUpdateAcknowledgeIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdTransactionID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.GNBCUUPConfigurationUpdateAcknowledgeIEsValue{
			Present:       e1apgen.GNBCUUPConfigurationUpdateAcknowledgeIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcGNBCUUPConfigurationUpdate, CriticalityReject, ack)
	if err != nil {
		m.log.Warnf("[e1ap] encode GNBCUUPConfigurationUpdateAcknowledge: %v", err)
		return
	}
	if err := m.replyTo(assoc, streamID, enc); err != nil {
		m.log.Warnf("[e1ap] send GNBCUUPConfigurationUpdateAcknowledge: %v", err)
	}
}

// ───── Data Usage Report (§8.3.8) ─────────────────────────────────

// DataUsageReportConsumer is the contract CU-CP applications
// implement to receive per-UE volume counters from CU-UP.
type DataUsageReportConsumer interface {
	OnDataUsage(cucpUEID, cuupUEID uint64, raw []byte)
}

// SetDataUsageConsumer wires a per-Manager callback.
func (m *Manager) SetDataUsageConsumer(c DataUsageReportConsumer) {
	m.usageMu.Lock()
	m.usage = c
	m.usageMu.Unlock()
}

func (m *Manager) handleDataUsageReport(streamID uint16, body []byte) {
	pdu := &e1apgen.DataUsageReport{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode DataUsageReport: %v", err)
		return
	}
	var cucp, cuup uint64
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e1apgen.IdGNBCUCPUEE1APID):
			if ie.Value.GNBCUCPUEE1APID != nil {
				cucp = uint64(int64(*ie.Value.GNBCUCPUEE1APID))
			}
		case int64(e1apgen.IdGNBCUUPUEE1APID):
			if ie.Value.GNBCUUPUEE1APID != nil {
				cuup = uint64(int64(*ie.Value.GNBCUUPUEE1APID))
			}
		}
	}
	m.log.Infof("[e1ap] DataUsageReport stream=%d cucp=%d cuup=%d", streamID, cucp, cuup)
	m.usageMu.RLock()
	c := m.usage
	m.usageMu.RUnlock()
	if c != nil {
		c.OnDataUsage(cucp, cuup, body)
	}
}

// ───── Status Indication (§8.2.8) ─────────────────────────────────

func (m *Manager) handleStatusIndication(streamID uint16, body []byte) {
	pdu := &e1apgen.GNBCUUPStatusIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode GNBCUUPStatusIndication: %v", err)
		return
	}
	m.log.Warnf("[e1ap] GNBCUUPStatusIndication stream=%d ies=%d", streamID, len(pdu.ProtocolIEs))
}

// snapshot returns a copy of every bearer record.
func (t *BearerTable) snapshot() []BearerContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]BearerContext, 0, len(t.byCUCP))
	for _, b := range t.byCUCP {
		out = append(out, *b)
	}
	return out
}

// keep atomic import alive.
var _ = atomic.AddUint32
