// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"
	"sync/atomic"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// This file implements the maintenance-class F1AP procedures that the
// DU originates or handles in addition to the UE-context procedures.
// Spec §-numbers verified against TS 38.473 v19.3.0
// (specs/3gpp/ran/ts_138473v190300p__F1AP.pdf):
//
//   * Reset / ResetAcknowledge          (TS 38.473 §8.2.1)
//   * F1 Setup Failure (inbound)        (TS 38.473 §8.2.3.3)
//   * gNB-DU Configuration Update       (TS 38.473 §8.2.4)
//   * gNB-CU Configuration Update (in)  (TS 38.473 §8.2.5)
//   * Error Indication                  (TS 38.473 §8.2.2)
//   * UE Context Release Request        (TS 38.473 §8.3.2 — gNB-DU initiated)
//   * UE Context Modification Required  (TS 38.473 §8.3.5)
//   * System Information Delivery       (TS 38.473 §8.6.1)
//   * Paging                            (TS 38.473 §8.7.1)
//   * F1 Removal                        (TS 38.473 §8.2.8)
//   * DL RRC Message Transfer (inbound) (TS 38.473 §8.4.2)
//   * UL RRC Message Transfer (origin.) (TS 38.473 §8.4.3)

// DLRRCHandler receives DL RRC containers the CU pushed to the DU on a
// given UE / SRB. Concrete plumbing lives outside the f1ap package
// (the bridge layer delivers the container down to the radio).
type DLRRCHandler interface {
	OnDLRRC(duUEID UEID, srbID uint8, rrcContainer []byte)
}

// PagingRequest is one F1AP Paging as the DU pages with it (TS 38.473
// 8.7): the UE Identity Index value (TS 38.304 7.1 UE_ID, 10 bits), the
// Paging DRX root enum (-1 absent), the Paging Identity (the CN one: a
// 5G-S-TMSI of 48 bits; the RAN one: a full I-RNTI of 40 bits, most
// significant octet first) and the Paging Origin (non-3GPP).
type PagingRequest struct {
	IdentityIndex uint16
	HasIndex      bool
	DRX           int64
	CNIdentity    bool
	Identity      []byte
	NonThreeGPP   bool
}

// PagingHandler is invoked when the CU delivers a Paging message; the
// DU broadcasts the paging record on the cell(s) named by the IE.
type PagingHandler interface {
	OnPaging(req PagingRequest) error
}

// SIDeliveryHandler is invoked when the CU pushes a System Information
// container the DU must broadcast.
type SIDeliveryHandler interface {
	OnSIDelivery(siType int64, container []byte)
}

// DRBTunnel is one CU-UP F1-U endpoint from UL UP TNL Information To Be Setup.
type DRBTunnel struct {
	RemoteTEID uint32
	PeerAddr   string
}

// DRBSetup is the complete, validated F1 input for one DRB. Keeping the RLC,
// QoS, and tunnel data in one call lets the DU reject the procedure rather
// than acknowledge a partially configured bearer.
type DRBSetup struct {
	DUUEID      UEID
	DRBID       uint8
	RLCMode     f1apgen.RLCMode
	FiveQI      uint8
	ARPPriority uint8
	GBRDLKbps   uint32
	QFI         uint32
	// The S-NSSAI of the DRB Information (TS 23.003 28.4.2: SST, SD
	// present or absent), the RRM slice the scheduler counts the UE's
	// PRBs against.
	SST       uint8
	SDPresent bool
	SD        uint32
	Tunnels   []DRBTunnel
}

// RLC Mode values are the generated ASN.1 enumerators from local
// TS 38.473 V19.3.0 clause 9.3.1.27. Re-exporting the supported pair keeps
// application code from embedding unexplained integer codepoints.
const (
	RLCModeAM              = f1apgen.RLCMode_RlcAm
	RLCModeUMBidirectional = f1apgen.RLCMode_RlcUmBidirectional
)

// DRBTunnelHandler applies one complete DRB setup transaction. TS 38.473
// clause 9.3.1.27 supplies the mandatory RLC mode, while DRB-Information and
// UL UP TNL Information supply scheduler QoS and F1-U state.
type DRBTunnelHandler interface {
	OnDRBSetup(DRBSetup) (*DRBSetupResult, error)
	// OnDRBRelease releases one DRB of the UE (TS 38.473 8.3.4 DRB to Be
	// Released): its RLC entity, its logical channel in the scheduler and
	// its F1-U tunnel. It returns the LCID the DU had given it, for the
	// UE's rlc-BearerToReleaseList.
	OnDRBRelease(duUEID UEID, drbID uint8) (lcid uint8, err error)
}

// DRBSetupResult is the DU-owned state returned in the successful F1
// UEContextModificationResponse. TS 38.473 clause 9.3.1.37 requires the DU's
// DL UP tunnel so CU-UP can address downlink packets; it is not inferred from
// the request's opposite-direction tunnel.
type DRBSetupResult struct {
	RLCBearer rrcgen.RLCBearerConfig
	LocalTEID uint32
	LocalAddr []byte
}

// SetDRBTunnelHandler binds the DRB F1-U tunnel-setup sink.
func (m *Manager) SetDRBTunnelHandler(h DRBTunnelHandler) {
	m.mu.Lock()
	m.drbTunnelSink = h
	m.mu.Unlock()
}

// SetDLRRCHandler binds the DL RRC delivery sink. Passing nil disables
// further delivery (the PDU is acknowledged at the F1 layer only).
func (m *Manager) SetDLRRCHandler(h DLRRCHandler) {
	m.mu.Lock()
	m.dlrrcSink = h
	m.mu.Unlock()
}

// SetPagingHandler binds the Paging delivery sink.
func (m *Manager) SetPagingHandler(h PagingHandler) {
	m.mu.Lock()
	m.pagingSink = h
	m.mu.Unlock()
}

// SetSIDeliveryHandler binds the System Information delivery sink.
func (m *Manager) SetSIDeliveryHandler(h SIDeliveryHandler) {
	m.mu.Lock()
	m.siSink = h
	m.mu.Unlock()
}

// nextTxID returns a fresh transaction identifier (0..255, monotonic
// mod 256 per association lifetime).
func (m *Manager) nextTxID() int64 {
	return int64(atomic.AddUint32(&m.txCounter, 1) % 256)
}

// ───── Reset (§8.2.1) ─────────────────────────────────────────────

// HandleReset processes a peer-initiated Reset (TS 38.473 §8.2.1.2).
// The DU clears all UE state (the spec mandates this for Reset with
// resetAll) and emits ResetAcknowledge.
func (m *Manager) HandleReset(streamID uint16, body []byte) error {
	pdu := &f1apgen.Reset{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode Reset: %w", err)
	}
	var txID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	// Wipe UE state — Reset semantics drop everything associated.
	droppedUEs := m.ues.Count()
	m.ues.Reset()
	m.log.Warnf("[f1ap] Reset received: transaction_id=%d stream=%d dropped_ues=%d; UE table cleared",
		txID, streamID, droppedUEs)
	return m.sendResetAcknowledge(streamID, txID)
}

func (m *Manager) sendResetAcknowledge(streamID uint16, txID int64) error {
	ack := &f1apgen.ResetAcknowledge{}
	tx := f1apgen.TransactionID(txID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, f1apgen.ResetAcknowledgeIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.ResetAcknowledgeIEsValue{
			Present:       f1apgen.ResetAcknowledgeIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcReset, CriticalityReject, ack)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// SendReset originates a Reset toward the CU.
func (m *Manager) SendReset(cause Cause) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	req := &f1apgen.Reset{}
	txID := m.nextTxID()
	tx := f1apgen.TransactionID(txID)
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.ResetIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.ResetIEsValue{
			Present:       f1apgen.ResetIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	c := encodeCause(cause)
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.ResetIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdCause),
		Criticality: f1apgen.Criticality(CriticalityIgnore),
		Value: f1apgen.ResetIEsValue{
			Present: f1apgen.ResetIEsValuePresentCause,
			Cause:   &c,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcReset, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := m.pending.Track(ProcReset, txID, m.timers.ResponseTimeout, func() {
		m.log.Warnf("[f1ap] Reset tx=%d: no acknowledge within %s (TS 38.473 §8.2.1.4)",
			txID, m.timers.ResponseTimeout)
	}); err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// ───── F1 Setup Failure (inbound, §8.2.3.3) ───────────────────────

// LastSetupFailure surfaces the most recently decoded F1 Setup
// Failure cause. Resets to zero value on the next successful setup.
type SetupFailureInfo struct {
	TransactionID int64
	Cause         Cause
	TimeToWaitSec int
}

// HandleF1SetupFailure decodes a peer F1 Setup Failure into a
// SetupFailureInfo and caches it for retrieval via LastSetupFailure.
func (m *Manager) HandleF1SetupFailure(body []byte) error {
	pdu := &f1apgen.F1SetupFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode F1SetupFailure: %w", err)
	}
	info := SetupFailureInfo{}
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdTransactionID):
			if ie.Value.TransactionID != nil {
				info.TransactionID = int64(*ie.Value.TransactionID)
			}
		case int64(f1apgen.IdCause):
			if ie.Value.Cause != nil {
				info.Cause = decodeCause(ie.Value.Cause)
			}
		case int64(f1apgen.IdTimeToWait):
			if ie.Value.TimeToWait != nil {
				info.TimeToWaitSec = timeToWaitSeconds(*ie.Value.TimeToWait)
			}
		}
	}
	m.mu.Lock()
	m.lastSetupFailure = &info
	m.mu.Unlock()
	m.log.Warnf("[f1ap] F1SetupFailure tx=%d cause=%v ttw=%ds",
		info.TransactionID, info.Cause, info.TimeToWaitSec)
	return nil
}

// LastSetupFailure returns the cached F1 Setup Failure info, or nil
// if the most recent setup succeeded.
func (m *Manager) LastSetupFailure() *SetupFailureInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastSetupFailure == nil {
		return nil
	}
	out := *m.lastSetupFailure
	return &out
}

func timeToWaitSeconds(v f1apgen.TimeToWait) int {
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

// ───── gNB-DU Configuration Update (originator, §8.2.4) ──────────

// SendGNBDUConfigUpdate notifies the CU about served-cell list
// changes. The full IE catalogue (ServedCellsToAdd/Modify/Delete) is
// deferred to higher layers — this helper sends the minimum legal PDU
// with just TransactionID, suitable as a poke after an OAM cell change.
func (m *Manager) SendGNBDUConfigUpdate() error {
	if !m.Connected() {
		return ErrNotConnected
	}
	req := &f1apgen.GNBDUConfigurationUpdate{}
	txID := m.nextTxID()
	tx := f1apgen.TransactionID(txID)
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.GNBDUConfigurationUpdateIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.GNBDUConfigurationUpdateIEsValue{
			Present:       f1apgen.GNBDUConfigurationUpdateIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcGNBDUConfigurationUpdate, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := m.pending.Track(ProcGNBDUConfigurationUpdate, txID, m.timers.ResponseTimeout, func() {
		m.log.Warnf("[f1ap] gNB-DU Configuration Update tx=%d: no response within %s (TS 38.473 §8.2.4.4)",
			txID, m.timers.ResponseTimeout)
	}); err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// ───── gNB-CU Configuration Update (inbound, §8.2.5) ─────────────

// HandleGNBCUConfigUpdate processes a peer-initiated CU config update.
// We accept blanket and reply with Acknowledge.
func (m *Manager) HandleGNBCUConfigUpdate(streamID uint16, body []byte) error {
	pdu := &f1apgen.GNBCUConfigurationUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode GNBCUConfigurationUpdate: %w", err)
	}
	var txID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	m.log.Infof("[f1ap] gNB-CU Configuration Update tx=%d", txID)
	return m.sendGNBCUConfigUpdateAck(streamID, txID)
}

func (m *Manager) sendGNBCUConfigUpdateAck(streamID uint16, txID int64) error {
	ack := &f1apgen.GNBCUConfigurationUpdateAcknowledge{}
	tx := f1apgen.TransactionID(txID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, f1apgen.GNBCUConfigurationUpdateAcknowledgeIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.GNBCUConfigurationUpdateAcknowledgeIEsValue{
			Present:       f1apgen.GNBCUConfigurationUpdateAcknowledgeIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcGNBCUConfigurationUpdate, CriticalityReject, ack)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// ───── Error Indication (§8.2.2) ─────────────────────────────────

// HandleErrorIndication processes a peer Error Indication. The
// information is logged for OAM correlation; no response is required.
func (m *Manager) HandleErrorIndication(body []byte) error {
	pdu := &f1apgen.ErrorIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode ErrorIndication: %w", err)
	}
	var (
		duUEID, cuUEID UEID
		hasCause       bool
		cause          Cause
		txID           int64 = -1
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdTransactionID):
			if ie.Value.TransactionID != nil {
				txID = int64(*ie.Value.TransactionID)
			}
		case int64(f1apgen.IdGNBDUUEF1APID):
			if ie.Value.GNBDUUEF1APID != nil {
				duUEID = UEID(int64(*ie.Value.GNBDUUEF1APID))
			}
		case int64(f1apgen.IdGNBCUUEF1APID):
			if ie.Value.GNBCUUEF1APID != nil {
				cuUEID = UEID(int64(*ie.Value.GNBCUUEF1APID))
			}
		case int64(f1apgen.IdCause):
			if ie.Value.Cause != nil {
				hasCause = true
				cause = decodeCause(ie.Value.Cause)
			}
		}
	}
	var eventLog logpkg.Logger
	if duUEID != 0 {
		eventLog = m.ueLoggerByID(duUEID, nil, nil)
	} else {
		eventLog = m.log.With("peer_cu_ue_f1ap_id", uint32(cuUEID))
	}
	if hasCause {
		eventLog.Warnf("[f1ap] Error Indication received: transaction_id=%d cause=%v", txID, cause)
	} else {
		eventLog.Warnf("[f1ap] Error Indication received: transaction_id=%d cause=absent", txID)
	}
	// §8.2.2: an ErrorIndication answering one of our Class-1
	// requests carries its Transaction ID — fail that pending entry
	// so the requester isn't left waiting for the guard timeout.
	if txID >= 0 {
		if proc, ok := m.pending.FailByTxID(txID); ok {
			eventLog.Warnf("[f1ap] Error Indication failed pending Class-1 transaction: transaction_id=%d procedure=%s(%d)",
				txID, procedureName(proc), proc)
		}
	}
	return nil
}

// SendErrorIndication originates an Error Indication toward the CU
// for an undecodable / unexpected PDU.
func (m *Manager) SendErrorIndication(duUEID, cuUEID UEID, cause Cause) error {
	ei := &f1apgen.ErrorIndication{}
	tx := f1apgen.TransactionID(m.nextTxID())
	ei.ProtocolIEs = append(ei.ProtocolIEs, f1apgen.ErrorIndicationIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.ErrorIndicationIEsValue{
			Present:       f1apgen.ErrorIndicationIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	if duUEID != 0 {
		du := f1apgen.GNBDUUEF1APID(int64(duUEID))
		ei.ProtocolIEs = append(ei.ProtocolIEs, f1apgen.ErrorIndicationIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.ErrorIndicationIEsValue{
				Present:       f1apgen.ErrorIndicationIEsValuePresentGNBDUUEF1APID,
				GNBDUUEF1APID: &du,
			},
		})
	}
	if cuUEID != 0 {
		cu := f1apgen.GNBCUUEF1APID(int64(cuUEID))
		ei.ProtocolIEs = append(ei.ProtocolIEs, f1apgen.ErrorIndicationIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.ErrorIndicationIEsValue{
				Present:       f1apgen.ErrorIndicationIEsValuePresentGNBCUUEF1APID,
				GNBCUUEF1APID: &cu,
			},
		})
	}
	c := encodeCause(cause)
	ei.ProtocolIEs = append(ei.ProtocolIEs, f1apgen.ErrorIndicationIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdCause),
		Criticality: f1apgen.Criticality(CriticalityIgnore),
		Value: f1apgen.ErrorIndicationIEsValue{
			Present: f1apgen.ErrorIndicationIEsValuePresentCause,
			Cause:   &c,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcErrorIndication, CriticalityIgnore, ei)
	if err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// ───── UE Context Release Request (DU-initiated, §8.3.2) ─────────

// SendUEContextReleaseRequest asks the CU to release the named UE.
// Typical triggers: prolonged inactivity, radio-link failure, OAM
// shutdown of a cell carrying the UE.
func (m *Manager) SendUEContextReleaseRequest(duUEID UEID, cause Cause) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	ctx := m.ues.Get(duUEID)
	if ctx == nil {
		return fmt.Errorf("f1ap: SendUEContextReleaseRequest unknown DU UE %d", duUEID)
	}
	req := &f1apgen.UEContextReleaseRequest{}
	du := f1apgen.GNBDUUEF1APID(int64(duUEID))
	cu := f1apgen.GNBCUUEF1APID(int64(ctx.CUUE))
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextReleaseRequestIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextReleaseRequestIEsValue{
			Present:       f1apgen.UEContextReleaseRequestIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cu,
		},
	})
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextReleaseRequestIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextReleaseRequestIEsValue{
			Present:       f1apgen.UEContextReleaseRequestIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &du,
		},
	})
	c := encodeCause(cause)
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextReleaseRequestIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdCause),
		Criticality: f1apgen.Criticality(CriticalityIgnore),
		Value: f1apgen.UEContextReleaseRequestIEsValue{
			Present: f1apgen.UEContextReleaseRequestIEsValuePresentCause,
			Cause:   &c,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcUEContextReleaseRequest, CriticalityReject, req)
	if err != nil {
		m.ueLogger(ctx, nil, nil).Errorf("[f1ap] UE Context Release Request encode failed: cause=%v error=%v", cause, err)
		return err
	}
	ueLog := m.ueLogger(ctx, nil, nil)
	ueLog.Debugf("[f1ap] TX UE Context Release Request: stream=%d bytes=%d cause=%v", ctx.StreamID, len(enc), cause)
	if err := m.sendLogged(ctx.StreamID, enc); err != nil {
		ueLog.Errorf("[f1ap] UE Context Release Request send failed: stream=%d bytes=%d cause=%v error=%v",
			ctx.StreamID, len(enc), cause, err)
		return err
	}
	ueLog.Infof("[f1ap] UE Context Release requested: cause=%v", cause)
	return nil
}

// ───── UE Context Modification Required (DU-initiated, §8.3.5) ───

// SendUEContextModificationRequired asks the CU to modify the named
// UE context (typical trigger: DU detects a DRB measurement degrade).
func (m *Manager) SendUEContextModificationRequired(duUEID UEID, cause Cause) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	ctx := m.ues.Get(duUEID)
	if ctx == nil {
		return fmt.Errorf("f1ap: SendUEContextModificationRequired unknown DU UE %d", duUEID)
	}
	req := &f1apgen.UEContextModificationRequired{}
	du := f1apgen.GNBDUUEF1APID(int64(duUEID))
	cu := f1apgen.GNBCUUEF1APID(int64(ctx.CUUE))
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextModificationRequiredIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextModificationRequiredIEsValue{
			Present:       f1apgen.UEContextModificationRequiredIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cu,
		},
	})
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextModificationRequiredIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextModificationRequiredIEsValue{
			Present:       f1apgen.UEContextModificationRequiredIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &du,
		},
	})
	c := encodeCause(cause)
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextModificationRequiredIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdCause),
		Criticality: f1apgen.Criticality(CriticalityIgnore),
		Value: f1apgen.UEContextModificationRequiredIEsValue{
			Present: f1apgen.UEContextModificationRequiredIEsValuePresentCause,
			Cause:   &c,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcUEContextModificationRequired, CriticalityReject, req)
	if err != nil {
		m.ueLogger(ctx, nil, nil).Errorf("[f1ap] UE Context Modification Required encode failed: cause=%v error=%v", cause, err)
		return err
	}
	ueLog := m.ueLogger(ctx, nil, nil)
	ueLog.Debugf("[f1ap] TX UE Context Modification Required: stream=%d bytes=%d cause=%v", ctx.StreamID, len(enc), cause)
	if err := m.sendLogged(ctx.StreamID, enc); err != nil {
		ueLog.Errorf("[f1ap] UE Context Modification Required send failed: stream=%d bytes=%d cause=%v error=%v",
			ctx.StreamID, len(enc), cause, err)
		return err
	}
	ueLog.Infof("[f1ap] UE Context Modification requested: cause=%v", cause)
	return nil
}

// ───── UL RRC Message Transfer (DU → CU, §8.4.3) ─────────────────

// SendULRRCMessage builds and transmits an UL RRC Message Transfer.
// The DU calls this for every UE UL RRC container received from the
// radio after Initial UL RRC has bound a UE context.
func (m *Manager) SendULRRCMessage(duUEID UEID, srbID uint8, rrcContainer []byte) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	ctx := m.ues.Get(duUEID)
	if ctx == nil {
		return fmt.Errorf("f1ap: SendULRRCMessage unknown DU UE %d", duUEID)
	}
	return m.sendULRRC(ctx, srbID, rrcContainer)
}

// sendULRRC builds and transmits a UL RRC Message Transfer for an
// already-registered UE context. Split out from SendULRRCMessage so the
// nFAPI-drain path (SendULRRCByCRNTI) can reach it without the manager
// F1-Setup-complete gate — the same latitude the Initial UL RRC and DL
// RRC paths take, since the UE-associated SCTP stream is demonstrably
// live once Msg3/Msg4 have flowed on it.
func (m *Manager) sendULRRC(ctx *UEContext, srbID uint8, rrcContainer []byte) error {
	pdu := &f1apgen.ULRRCMessageTransfer{}
	cu := f1apgen.GNBCUUEF1APID(int64(ctx.CUUE))
	du := f1apgen.GNBDUUEF1APID(int64(ctx.UEID))
	srb := f1apgen.SRBID(int64(srbID))
	cont := f1apgen.RRCContainer(rrcContainer)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.ULRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.ULRRCMessageTransferIEsValue{
			Present:       f1apgen.ULRRCMessageTransferIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cu,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.ULRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.ULRRCMessageTransferIEsValue{
			Present:       f1apgen.ULRRCMessageTransferIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &du,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.ULRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdSRBID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.ULRRCMessageTransferIEsValue{
			Present: f1apgen.ULRRCMessageTransferIEsValuePresentSRBID,
			SRBID:   &srb,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.ULRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdRRCContainer),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.ULRRCMessageTransferIEsValue{
			Present:      f1apgen.ULRRCMessageTransferIEsValuePresentRRCContainer,
			RRCContainer: &cont,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcULRRCMessageTransfer, CriticalityReject, pdu)
	if err != nil {
		m.ueLogger(ctx, &srbID, nil).Errorf("[f1ap] UL RRC Message Transfer encode failed: rrc_bytes=%d error=%v",
			len(rrcContainer), err)
		return err
	}
	ueLog := m.ueLogger(ctx, &srbID, nil)
	if err := m.sendLogged(ctx.StreamID, enc); err != nil {
		ueLog.Errorf("[f1ap] UL RRC Message Transfer send failed: stream=%d pdu_bytes=%d rrc_bytes=%d error=%v",
			ctx.StreamID, len(enc), len(rrcContainer), err)
		return err
	}
	ueLog.Debugf("[f1ap] TX UL RRC Message Transfer: stream=%d pdu_bytes=%d rrc_bytes=%d",
		ctx.StreamID, len(enc), len(rrcContainer))
	return nil
}

// SendULRRCByCRNTI routes a UL DCCH RRC container to the CU keyed on the
// UE's radio C-RNTI. The nFAPI drain sees SRB1/2 (LCID 1/2) traffic
// tagged only by C-RNTI — it has no F1AP UE ID at hand — so this
// resolves the UE context first, then originates a UL RRC Message
// Transfer. Used to carry Msg5 (RRCSetupComplete + the NAS Registration
// Request) up to the CU.
func (m *Manager) SendULRRCByCRNTI(cRNTI uint16, srbID uint8, rrcContainer []byte) error {
	ctx := m.ues.ByCRNTI(cRNTI)
	if ctx == nil {
		return fmt.Errorf("f1ap: no UE context for c-rnti %#04x", cRNTI)
	}
	return m.sendULRRC(ctx, srbID, rrcContainer)
}

// CRNTIByUEID resolves the radio C-RNTI bound to a gNB-DU UE F1AP ID —
// the inverse of UEIDByCRNTI, for DL paths that must address the UE on
// the air (oai-pnf connected-mode DL SRB). Returns false if unknown.
func (m *Manager) CRNTIByUEID(duUEID UEID) (uint16, bool) {
	ctx := m.ues.Get(duUEID)
	if ctx == nil {
		return 0, false
	}
	return ctx.CRNTI, true
}

// UEIDByCRNTI resolves the C-side ue_id (gNB-DU UE F1AP ID) bound to a
// radio C-RNTI, so the nFAPI drain can address DRB user-plane data — which
// like SRB traffic is tagged only by C-RNTI — into the C data path
// (bridge.InjectULTB). Returns false when no UE context is bound yet.
func (m *Manager) UEIDByCRNTI(cRNTI uint16) (uint32, bool) {
	ctx := m.ues.ByCRNTI(cRNTI)
	if ctx == nil {
		return 0, false
	}
	return uint32(ctx.UEID), true
}

// ───── DL RRC Message Transfer (CU → DU, §8.4.2) ─────────────────

// HandleDLRRCMessage decodes a CU-initiated DL RRC container and
// pushes it to the registered DLRRCHandler (typically the bridge).
func (m *Manager) HandleDLRRCMessage(body []byte) error {
	pdu := &f1apgen.DLRRCMessageTransfer{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode DLRRCMessageTransfer: %w", err)
	}
	var (
		duUEID  UEID
		srbID   uint8
		payload []byte
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdGNBDUUEF1APID):
			if ie.Value.GNBDUUEF1APID != nil {
				duUEID = UEID(int64(*ie.Value.GNBDUUEF1APID))
			}
		case int64(f1apgen.IdSRBID):
			if ie.Value.SRBID != nil {
				srbID = uint8(int64(*ie.Value.SRBID))
			}
		case int64(f1apgen.IdRRCContainer):
			if ie.Value.RRCContainer != nil {
				payload = []byte(*ie.Value.RRCContainer)
			}
		}
	}
	m.mu.Lock()
	sink := m.dlrrcSink
	m.mu.Unlock()
	ueLog := m.ueLoggerByID(duUEID, &srbID, nil)
	ueLog.Debugf("[f1ap] RX DL RRC Message Transfer: rrc_bytes=%d", len(payload))
	if sink != nil {
		sink.OnDLRRC(duUEID, srbID, payload)
	} else {
		ueLog.Errorf("[f1ap] DL RRC delivery failed: rrc_bytes=%d reason=no-radio-handler", len(payload))
	}
	return nil
}

// ───── Paging (§8.7.1) ───────────────────────────────────────────

// HandlePaging decodes a CU-initiated Paging message and forwards it
// to the registered PagingHandler.
func (m *Manager) HandlePaging(body []byte) error {
	pdu := &f1apgen.Paging{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode Paging: %w", err)
	}
	var (
		ueIdx []byte
		req   = PagingRequest{DRX: -1}
	)
	for _, ie := range pdu.ProtocolIEs {
		switch ie.Value.Present {
		case f1apgen.PagingIEsValuePresentUEIdentityIndexValue:
			if ie.Value.UEIdentityIndexValue != nil &&
				ie.Value.UEIdentityIndexValue.IndexLength10 != nil {
				bs := ie.Value.UEIdentityIndexValue.IndexLength10
				ueIdx = append([]byte(nil), bs.Bytes...)
				// BIT STRING (SIZE (10)), most significant bit first.
				var v uint64
				for _, b := range bs.Bytes {
					v = v<<8 | uint64(b)
				}
				if bs.BitLength == 10 && len(bs.Bytes) == 2 {
					req.IdentityIndex, req.HasIndex = uint16(v>>6), true
				}
			}
		case f1apgen.PagingIEsValuePresentPagingOrigin:
			req.NonThreeGPP = ie.Value.PagingOrigin != nil
		case f1apgen.PagingIEsValuePresentPagingIdentity:
			// §9.3.1.62 PagingIdentity — derive the 10-bit paging
			// index when UEIdentityIndexValue is absent:
			//   CN paging: 5G-S-TMSI mod 1024 (TS 38.304 §7.1)
			//   RAN paging: low 10 bits of the I-RNTI (stack
			//   convention, mirrors the CU's Ph 59 allocation)
			if ueIdx != nil || ie.Value.PagingIdentity == nil {
				break
			}
			pi := ie.Value.PagingIdentity
			var v uint64
			var got bool
			switch {
			case pi.RANUEPagingIdentity != nil:
				for _, b := range pi.RANUEPagingIdentity.IRNTI.Bytes {
					v = v<<8 | uint64(b)
				}
				req.Identity = append([]byte(nil), pi.RANUEPagingIdentity.IRNTI.Bytes...)
				got = true
			case pi.CNUEPagingIdentity != nil &&
				pi.CNUEPagingIdentity.FiveGSTMSI != nil:
				for _, b := range pi.CNUEPagingIdentity.FiveGSTMSI.Bytes {
					v = v<<8 | uint64(b)
				}
				req.Identity = append([]byte(nil), pi.CNUEPagingIdentity.FiveGSTMSI.Bytes...)
				req.CNIdentity = true
				got = true
			}
			if got && !req.HasIndex {
				idx := uint16(v % 1024)
				ueIdx = []byte{byte(idx >> 8), byte(idx)}
				req.IdentityIndex, req.HasIndex = idx, true
			}
		case f1apgen.PagingIEsValuePresentPagingDRX:
			if ie.Value.PagingDRX != nil {
				req.DRX = int64(*ie.Value.PagingDRX)
			}
		}
	}
	m.mu.Lock()
	sink := m.pagingSink
	m.mu.Unlock()
	if sink != nil {
		if err := sink.OnPaging(req); err != nil {
			return fmt.Errorf("f1ap: deliver Paging to radio: %w", err)
		}
	} else {
		return fmt.Errorf("f1ap: Paging radio handler is not configured")
	}
	m.log.Infof("[f1ap] Paging idx=%d-bytes drx=%d", len(ueIdx), req.DRX)
	return nil
}

// ───── System Information Delivery Command (§8.6.1) ──────────────

// HandleSIDelivery decodes a SystemInformationDeliveryCommand. The
// container is forwarded to the registered SIDeliveryHandler, which
// is responsible for actually broadcasting on the indicated SIB.
func (m *Manager) HandleSIDelivery(body []byte) error {
	pdu := &f1apgen.SystemInformationDeliveryCommand{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode SystemInformationDeliveryCommand: %w", err)
	}
	m.mu.Lock()
	sink := m.siSink
	m.mu.Unlock()
	// §9.2.10 — extract the SItype list; the SI payload itself is
	// DU-resident (§8.6.1: the command names WHICH other-SI to
	// broadcast, not its content). One sink call per requested type.
	var types []int64
	for _, ie := range pdu.ProtocolIEs {
		if ie.Value.Present == f1apgen.SystemInformationDeliveryCommandIEsValuePresentSItypeList &&
			ie.Value.SItypeList != nil {
			for _, item := range *ie.Value.SItypeList {
				types = append(types, int64(item.SItype))
			}
		}
	}
	if sink != nil {
		for _, t := range types {
			sink.OnSIDelivery(t, nil)
		}
	}
	m.log.Infof("[f1ap] SystemInformationDeliveryCommand types=%v", types)
	return nil
}

// ───── F1 Removal (§8.2.8) ───────────────────────────────────────

// HandleF1Removal processes a peer F1 Removal Request and replies
// with F1 Removal Response.
func (m *Manager) HandleF1Removal(streamID uint16, body []byte) error {
	pdu := &f1apgen.F1RemovalRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode F1RemovalRequest: %w", err)
	}
	var txID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	m.log.Infof("[f1ap] F1 Removal Request tx=%d", txID)
	return m.sendF1RemovalResponse(streamID, txID)
}

func (m *Manager) sendF1RemovalResponse(streamID uint16, txID int64) error {
	resp := &f1apgen.F1RemovalResponse{}
	tx := f1apgen.TransactionID(txID)
	resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.F1RemovalResponseIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.F1RemovalResponseIEsValue{
			Present:       f1apgen.F1RemovalResponseIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcF1Removal, CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// SendF1RemovalRequest originates an orderly F1 Removal toward the
// CU, used as the first step of a graceful DU shutdown.
func (m *Manager) SendF1RemovalRequest() error {
	if !m.Connected() {
		return nil
	}
	req := &f1apgen.F1RemovalRequest{}
	tx := f1apgen.TransactionID(m.nextTxID())
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.F1RemovalRequestIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.F1RemovalRequestIEsValue{
			Present:       f1apgen.F1RemovalRequestIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcF1Removal, CriticalityReject, req)
	if err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}
