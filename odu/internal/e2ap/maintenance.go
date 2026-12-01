// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"
	"sync/atomic"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// This file implements the maintenance-class E2AP procedures that the
// E2 Node originates or handles beyond Subscription / Control / Indication.
//
//   * Reset (both directions)            (O-RAN.WG3.E2AP §8.2.1)
//   * RIC Service Query (inbound)         (§8.2.4)
//   * RIC Service Update (originator)     (§8.2.5)
//   * E2 Node Configuration Update (orig) (§8.2.6)
//   * E2 Connection Update (inbound)      (§8.2.7)
//   * E2 Removal Request (originator)     (§8.2.9)
//   * Error Indication                    (§8.2.3)
//   * E2 Setup Failure capture            (§8.2.2)

// SetupFailureInfo surfaces the most recent E2 Setup Failure cause
// for OAM/observability.
type SetupFailureInfo struct {
	TransactionID int64
	Cause         Cause
	TimeToWaitSec int
}

// CauseGroup mirrors the seven CHOICE alternatives of E2AP Cause
// (O-RAN.WG3.E2AP §9.2.1).
type CauseGroup uint8

const (
	CauseGroupNothing CauseGroup = iota
	CauseGroupRICRequest
	CauseGroupRICService
	CauseGroupE2Node
	CauseGroupTransport
	CauseGroupProtocol
	CauseGroupMisc
)

// Cause is the package-internal cause representation.
type Cause struct {
	Group CauseGroup
	Code  int64
}

func (c Cause) String() string {
	switch c.Group {
	case CauseGroupRICRequest:
		return fmt.Sprintf("ric-request(%d)", c.Code)
	case CauseGroupRICService:
		return fmt.Sprintf("ric-service(%d)", c.Code)
	case CauseGroupE2Node:
		return fmt.Sprintf("e2-node(%d)", c.Code)
	case CauseGroupTransport:
		return fmt.Sprintf("transport(%d)", c.Code)
	case CauseGroupProtocol:
		return fmt.Sprintf("protocol(%d)", c.Code)
	case CauseGroupMisc:
		return fmt.Sprintf("misc(%d)", c.Code)
	}
	return "unknown-cause"
}

// CauseUnspecified — catch-all.
func CauseUnspecified() Cause {
	return Cause{Group: CauseGroupMisc, Code: 3} // CauseMisc_Unspecified
}

func encodeCause(c Cause) e2apgen.Cause {
	out := e2apgen.Cause{}
	switch c.Group {
	case CauseGroupRICRequest:
		v := e2apgen.CauseRICrequest(c.Code)
		out.Present = e2apgen.CausePresentRicRequest
		out.RicRequest = &v
	case CauseGroupRICService:
		v := e2apgen.CauseRICservice(c.Code)
		out.Present = e2apgen.CausePresentRicService
		out.RicService = &v
	case CauseGroupE2Node:
		v := e2apgen.CauseE2node(c.Code)
		out.Present = e2apgen.CausePresentE2Node
		out.E2Node = &v
	case CauseGroupTransport:
		v := e2apgen.CauseTransport(c.Code)
		out.Present = e2apgen.CausePresentTransport
		out.Transport = &v
	case CauseGroupProtocol:
		v := e2apgen.CauseProtocol(c.Code)
		out.Present = e2apgen.CausePresentProtocol
		out.Protocol = &v
	case CauseGroupMisc:
		v := e2apgen.CauseMisc(c.Code)
		out.Present = e2apgen.CausePresentMisc
		out.Misc = &v
	default:
		v := e2apgen.CauseMisc(3) // unspecified
		out.Present = e2apgen.CausePresentMisc
		out.Misc = &v
	}
	return out
}

func decodeCause(in *e2apgen.Cause) Cause {
	if in == nil {
		return Cause{}
	}
	switch in.Present {
	case e2apgen.CausePresentRicRequest:
		if in.RicRequest != nil {
			return Cause{Group: CauseGroupRICRequest, Code: int64(*in.RicRequest)}
		}
	case e2apgen.CausePresentRicService:
		if in.RicService != nil {
			return Cause{Group: CauseGroupRICService, Code: int64(*in.RicService)}
		}
	case e2apgen.CausePresentE2Node:
		if in.E2Node != nil {
			return Cause{Group: CauseGroupE2Node, Code: int64(*in.E2Node)}
		}
	case e2apgen.CausePresentTransport:
		if in.Transport != nil {
			return Cause{Group: CauseGroupTransport, Code: int64(*in.Transport)}
		}
	case e2apgen.CausePresentProtocol:
		if in.Protocol != nil {
			return Cause{Group: CauseGroupProtocol, Code: int64(*in.Protocol)}
		}
	case e2apgen.CausePresentMisc:
		if in.Misc != nil {
			return Cause{Group: CauseGroupMisc, Code: int64(*in.Misc)}
		}
	}
	return Cause{}
}

// nextTxID returns a fresh transaction identifier (0..255).
func (m *Manager) nextTxID() int64 {
	return int64(atomic.AddUint32(&m.txCounter, 1) % 256)
}

// LastSetupFailure returns the cached E2 Setup Failure, or nil.
func (m *Manager) LastSetupFailure() *SetupFailureInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastSetupFailure == nil {
		return nil
	}
	out := *m.lastSetupFailure
	return &out
}

// HandleE2SetupFailure decodes E2 Setup Failure into SetupFailureInfo
// and caches it.
func (m *Manager) HandleE2SetupFailure(body []byte) error {
	pdu := &e2apgen.E2setupFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode E2setupFailure: %w", err)
	}
	info := SetupFailureInfo{}
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdTransactionID):
			if ie.Value.TransactionID != nil {
				info.TransactionID = int64(*ie.Value.TransactionID)
			}
		case int64(e2apgen.IdCause):
			if ie.Value.Cause != nil {
				info.Cause = decodeCause(ie.Value.Cause)
			}
		case int64(e2apgen.IdTimeToWait):
			if ie.Value.TimeToWait != nil {
				info.TimeToWaitSec = e2TimeToWaitSeconds(*ie.Value.TimeToWait)
			}
		}
	}
	m.mu.Lock()
	m.lastSetupFailure = &info
	m.mu.Unlock()
	m.log.Warnf("[e2ap] E2setupFailure tx=%d cause=%v ttw=%ds",
		info.TransactionID, info.Cause, info.TimeToWaitSec)
	return nil
}

func e2TimeToWaitSeconds(v e2apgen.TimeToWait) int {
	switch int64(v) {
	case 0:
		return 1
	case 1:
		return 2
	case 2:
		return 5
	case 3:
		return 10
	case 4:
		return 20
	case 5:
		return 60
	}
	return 0
}

// ───── Reset (§8.2.1) ────────────────────────────────────────────

// HandleReset processes a RIC-initiated Reset and emits ResetResponse.
func (m *Manager) HandleReset(streamID uint16, body []byte) error {
	pdu := &e2apgen.ResetRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode Reset: %w", err)
	}
	var txID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	// Spec semantics for Reset: drop every active subscription.
	for _, sub := range m.subs.All() {
		m.subs.Remove(sub.ID)
	}
	_ = pdu
	m.log.Infof("[e2ap] Reset tx=%d — subscription table cleared", txID)
	return m.sendResetResponse(streamID, txID)
}

func (m *Manager) sendResetResponse(streamID uint16, txID int64) error {
	resp := &e2apgen.ResetResponse{}
	tx := e2apgen.TransactionID(txID)
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.ResetResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.ResetResponseIEsValue{
			Present:       e2apgen.ResetResponseIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcReset, CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// SendReset originates an E2 Node-initiated Reset.
func (m *Manager) SendReset(cause Cause) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	req := &e2apgen.ResetRequest{}
	txID := m.nextTxID()
	tx := e2apgen.TransactionID(txID)
	req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.ResetRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.ResetRequestIEsValue{
			Present:       e2apgen.ResetRequestIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	c := encodeCause(cause)
	req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.ResetRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdCause),
		Criticality: e2apgen.Criticality(CriticalityIgnore),
		Value: e2apgen.ResetRequestIEsValue{
			Present: e2apgen.ResetRequestIEsValuePresentCause,
			Cause:   &c,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcReset, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := m.pending.Track(ProcReset, txID, m.cfg.ProcedureTimeout, func() {
		m.log.Warnf("[e2ap] Reset tx=%d: no response within %s (E2AP §8.3.4.4)",
			txID, m.cfg.ProcedureTimeout)
	}); err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// ───── RIC Service Query (§8.2.4 inbound) ─────────────────────────

// HandleRICServiceQuery: the RIC asks the E2 Node which RAN functions
// are currently registered. We reply with a RIC Service Update echoing
// the currently configured RAN functions.
func (m *Manager) HandleRICServiceQuery(_ uint16, body []byte) error {
	pdu := &e2apgen.RICserviceQuery{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode RICserviceQuery: %w", err)
	}
	m.log.Infof("[e2ap] RICserviceQuery — emitting Service Update")
	return m.SendRICServiceUpdate()
}

// ───── RIC Service Update (§8.2.5 originator) ─────────────────────

// SendRICServiceUpdate announces the current RAN function set to the
// RIC. Called after E2 Setup completes and any time the SM set changes.
func (m *Manager) SendRICServiceUpdate() error {
	if !m.Connected() {
		return ErrNotConnected
	}
	req := &e2apgen.RICserviceUpdate{}
	txID := m.nextTxID()
	tx := e2apgen.TransactionID(txID)
	req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.RICserviceUpdateIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICserviceUpdateIEsValue{
			Present:       e2apgen.RICserviceUpdateIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	if len(m.cfg.RANFunctions) > 0 {
		list := e2apgen.RANfunctionsList{}
		for _, fn := range m.cfg.RANFunctions {
			functionID, ok := fn.FunctionID()
			if !ok || fn.Revision == nil {
				continue
			}
			rid := e2apgen.RANfunctionID(int64(functionID))
			rev := e2apgen.RANfunctionRevision(int64(*fn.Revision))
			def := e2apgen.RANfunctionDefinition(fn.Definition)
			oid := e2apgen.RANfunctionOID(fn.OID)
			item := e2apgen.RANfunctionItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionItem),
				Criticality: e2apgen.Criticality(CriticalityReject),
				Value: e2apgen.RANfunctionItemIEsValue{
					Present: e2apgen.RANfunctionItemIEsValuePresentRANfunctionItem,
					RANfunctionItem: &e2apgen.RANfunctionItem{
						RanFunctionID:         rid,
						RanFunctionDefinition: def,
						RanFunctionRevision:   rev,
						RanFunctionOID:        oid,
					},
				},
			}
			list = append(list, item)
		}
		req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.RICserviceUpdateIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionsAdded),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICserviceUpdateIEsValue{
				Present:          e2apgen.RICserviceUpdateIEsValuePresentRANfunctionsList,
				RANfunctionsList: &list,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICServiceUpdate, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := m.pending.Track(ProcRICServiceUpdate, txID, m.cfg.ProcedureTimeout, func() {
		m.log.Warnf("[e2ap] RIC Service Update tx=%d: no response within %s (E2AP §8.3.6.4)",
			txID, m.cfg.ProcedureTimeout)
	}); err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// ───── E2 Node Configuration Update (§8.2.6 originator) ───────────

// SendE2NodeConfigUpdate notifies the RIC that the E2 Node's component
// configuration changed (TNL endpoints, F1/E1/NG transport, etc.).
// Minimal version: just announces the TransactionID — extensions in
// the spec (Addition/Update/Removal lists) plug in here when the OAM
// layer populates them.
func (m *Manager) SendE2NodeConfigUpdate() error {
	if !m.Connected() {
		return ErrNotConnected
	}
	req := &e2apgen.E2nodeConfigurationUpdate{}
	txID := m.nextTxID()
	tx := e2apgen.TransactionID(txID)
	req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.E2nodeConfigurationUpdateIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.E2nodeConfigurationUpdateIEsValue{
			Present:       e2apgen.E2nodeConfigurationUpdateIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcE2NodeConfigurationUpdate, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := m.pending.Track(ProcE2NodeConfigurationUpdate, txID, m.cfg.ProcedureTimeout, func() {
		m.log.Warnf("[e2ap] E2 Node Configuration Update tx=%d: no response within %s (E2AP §8.3.9.4)",
			txID, m.cfg.ProcedureTimeout)
	}); err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// ───── E2 Connection Update (§8.2.7 inbound) ──────────────────────

// HandleE2ConnectionUpdate processes a RIC-initiated E2 Connection
// Update and acks. (Setup-failed list and per-connection mods are not
// negotiated by the current DU build; we accept the txID and reply.)
func (m *Manager) HandleE2ConnectionUpdate(streamID uint16, body []byte) error {
	pdu := &e2apgen.E2connectionUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode E2connectionUpdate: %w", err)
	}
	var txID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	m.log.Infof("[e2ap] E2connectionUpdate tx=%d", txID)
	return m.sendE2ConnectionUpdateAck(streamID, txID)
}

func (m *Manager) sendE2ConnectionUpdateAck(streamID uint16, txID int64) error {
	resp := &e2apgen.E2connectionUpdateAcknowledge{}
	tx := e2apgen.TransactionID(txID)
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.E2connectionUpdateAckIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.E2connectionUpdateAckIEsValue{
			Present:       e2apgen.E2connectionUpdateAckIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcE2ConnectionUpdate, CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// ───── E2 Removal (§8.2.9 originator) ─────────────────────────────

// SendE2RemovalRequest issues an orderly E2 Removal toward the RIC.
// Used as the first step of graceful E2 Node shutdown.
func (m *Manager) SendE2RemovalRequest() error {
	if !m.Connected() {
		return nil
	}
	req := &e2apgen.E2RemovalRequest{}
	txID := m.nextTxID()
	tx := e2apgen.TransactionID(txID)
	req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.E2RemovalRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.E2RemovalRequestIEsValue{
			Present:       e2apgen.E2RemovalRequestIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcE2Removal, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := m.pending.Track(ProcE2Removal, txID, m.cfg.ProcedureTimeout, func() {
		m.log.Warnf("[e2ap] E2 Removal tx=%d: no response within %s (E2AP §8.3.11.4)",
			txID, m.cfg.ProcedureTimeout)
	}); err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// ───── Error Indication (§8.2.3) ──────────────────────────────────

// HandleErrorIndication processes a peer Error Indication. The
// information is logged for OAM correlation; no response required.
func (m *Manager) HandleErrorIndication(body []byte) error {
	pdu := &e2apgen.ErrorIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode ErrorIndication: %w", err)
	}
	var (
		hasCause bool
		cause    Cause
		txID     int64 = -1
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdCause):
			if ie.Value.Cause != nil {
				hasCause = true
				cause = decodeCause(ie.Value.Cause)
			}
		case int64(e2apgen.IdTransactionID):
			if ie.Value.TransactionID != nil {
				txID = int64(*ie.Value.TransactionID)
			}
		}
	}
	if hasCause {
		m.log.Warnf("[e2ap] ErrorIndication cause=%v", cause)
	} else {
		m.log.Warnf("[e2ap] ErrorIndication (no cause)")
	}
	// §8.5: an ErrorIndication answering one of our Class-1 requests
	// carries its Transaction ID — fail that pending entry so the
	// requester isn't left waiting for the guard timeout.
	if txID >= 0 {
		if proc, ok := m.pending.FailByTxID(txID); ok {
			m.log.Warnf("[e2ap] ErrorIndication tx=%d failed pending proc=%d", txID, proc)
		}
	}
	return nil
}

// SendErrorIndication originates an Error Indication for an
// undecodable/unexpected PDU.
func (m *Manager) SendErrorIndication(cause Cause) error {
	ei := &e2apgen.ErrorIndication{}
	tx := e2apgen.TransactionID(m.nextTxID())
	ei.ProtocolIEs = append(ei.ProtocolIEs, e2apgen.ErrorIndicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.ErrorIndicationIEsValue{
			Present:       e2apgen.ErrorIndicationIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	c := encodeCause(cause)
	ei.ProtocolIEs = append(ei.ProtocolIEs, e2apgen.ErrorIndicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdCause),
		Criticality: e2apgen.Criticality(CriticalityIgnore),
		Value: e2apgen.ErrorIndicationIEsValue{
			Present: e2apgen.ErrorIndicationIEsValuePresentCause,
			Cause:   &c,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcErrorIndication, CriticalityIgnore, ei)
	if err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}
