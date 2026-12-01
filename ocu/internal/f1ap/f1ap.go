// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package f1ap implements the CU-CP side of F1AP (TS 38.473).
// Mirrors odu/internal/f1ap structurally; differs only in role:
//
//   - listener (not dialer)
//   - F1 Setup responder (not requester)
//   - originator of UE Context Setup / Release / Modification
//   - originator of DL RRC Message Transfer
//   - handler of Initial UL RRC Message Transfer and UL RRC Message
//     Transfer from the DU
//
// The wire envelope and codec are identical to the DU side — both
// import codecs/gen/f1ap.
package f1ap

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// Config — slice of YAML config owned by the F1AP CU package.
type Config struct {
	Enable    bool   `yaml:"enable"`
	BindAddr  string `yaml:"bind_addr"`   // "ip:port" — CU is the listener
	GNBCUName string `yaml:"-"` // GNBCUCPFunction gNBCUName, from the O1 tree
	GNBCUID   uint64 `yaml:"-"` // GNBCUCPFunction gNBId, from the O1 tree
	// RRCVersionEnhanced is the explicitly configured x.y.z version carried in
	// Latest RRC Version Enhanced. Local TS 38.473 v19.3.0 clause 9.3.1.70
	// requires exactly three octets.
	RRCVersionEnhanced []uint8 `yaml:"rrc_version_enhanced"`
	// Local TS 38.472 v19.0.0 clause 7 requires separate non-UE and UE
	// stream pairs, so an enabled F1 association requires at least two.
	SCTPStreams uint16                   `yaml:"sctp_streams"`
	SCTPPolicy  sctp.ServerRuntimePolicy `yaml:",inline"`
	// Local TS 38.472 v19.0.0 clause 6: "The gNB-CU and gNB-DU shall support
	// the Diffserv Code Point marking as described in IETF RFC 2474 [4]."
	// Pointer presence makes explicit DSCP zero distinct from missing policy.
	DSCP     *uint8        `yaml:"dscp"`
	UETimers UeTimerConfig `yaml:"ue_timers"`
}

// Logger is the minimal logger contract (mirrors other packages).
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
	Debugf(format string, args ...any)
	With(kv ...any) logpkg.Logger
}

// Manager owns the F1AP CU-side endpoint. One SCTP listener accepts
// every DU; per-association state is tracked by DUTable + UETable.
//
// Per-UE procedure state (UE Context Setup/Modification/Release per
// TS 38.473 §8.3) lives in libs/fsm Machines — one per UE, keyed by
// CU UE F1AP ID. The Manager implements UeEffects so the FSM can
// fire bookkeeping callbacks (onUeReleased drops the UE from the
// table; onUeError surfaces guard-timer expiry). PDU encoding +
// SCTP send still happens in the Manager's SendXxx methods; after
// a successful send the Manager posts the corresponding EvUeCtx*
// event to drive the FSM.
type Manager struct {
	cfg Config
	log Logger
	srv *sctp.Server

	dus *DUTable
	ues *UETable

	rrc RRCAdapter

	mu        sync.RWMutex
	txCounter uint32 // mod-256 per-PDU transaction id
	connected atomic.Bool

	connCBs         []func(sctp.AssocID, *DUState)
	disconnCBs      []func(sctp.AssocID)
	ueModCompleteCB func(UEID, []DLTunnel)

	// Per-UE FSM state. See uefsm_wiring.go for ueFSM() + the
	// UeEffects implementation. Timer/queue policy comes from cfg.
	fsmMu              sync.Mutex
	fsms               map[UEID]*fsm.Machine
	fsmTimers          UeTimerConfig
	rrcVersionEnhanced []uint8

	// FSM error observer — bumped each time a per-UE FSM lands
	// in ERROR. Wired by main.go to cpcounters.
	fsmErrMu  sync.Mutex
	fsmErrObs func()
}

// OnUEContextModificationComplete registers the upper-layer continuation for
// a successful DU UE Context Modification. The callback is invoked after the
// per-UE F1 state machine accepts the successful outcome.
func (m *Manager) OnUEContextModificationComplete(fn func(UEID, []DLTunnel)) {
	m.mu.Lock()
	m.ueModCompleteCB = fn
	m.mu.Unlock()
}

func (m *Manager) snapshotUEContextModificationComplete() func(UEID, []DLTunnel) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.ueModCompleteCB
}

func New(cfg Config, log Logger) (*Manager, error) {
	if !cfg.Enable {
		return nil, errors.New("f1ap: disabled in config")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	transport := cfg.SCTPPolicy.ServerConfig(sctp.ServerConfig{
		Name: "ocu-f1ap", BindAddr: cfg.BindAddr,
		PPID: PPID, Streams: cfg.SCTPStreams, DSCP: cfg.DSCP,
	})
	srv, err := sctp.NewServer(transport, sctpLog{log})
	if err != nil {
		return nil, err
	}
	return &Manager{
		cfg: cfg,
		log: logpkg.WithScope(log, func() string {
			return fmt.Sprintf("CU-CP node=%q F1_listener=%q peer_role=DU", cfg.GNBCUName, cfg.BindAddr)
		}),
		srv:                srv,
		dus:                newDUTable(),
		ues:                newUETable(),
		fsms:               make(map[UEID]*fsm.Machine),
		fsmTimers:          cfg.UETimers,
		rrcVersionEnhanced: append([]uint8(nil), cfg.RRCVersionEnhanced...),
	}, nil
}

// Validate rejects incomplete enabled F1AP deployment policy.
func (cfg Config) Validate() error {
	if !cfg.Enable {
		return nil
	}
	if cfg.BindAddr == "" {
		return errors.New("f1ap: BindAddr required")
	}
	if cfg.SCTPStreams < 2 {
		return errors.New("f1ap: sctp_streams must be at least 2 (TS 38.472 clause 7 non-UE and UE stream pairs)")
	}
	if err := cfg.SCTPPolicy.Validate("f1ap"); err != nil {
		return err
	}
	if cfg.DSCP == nil {
		return errors.New("f1ap: dscp is required")
	}
	if *cfg.DSCP > 63 {
		return errors.New("f1ap: dscp must be in 0..63")
	}
	if len(cfg.RRCVersionEnhanced) != 3 {
		return errors.New("f1ap: rrc_version_enhanced must contain exactly [x, y, z] per TS 38.473 clause 9.3.1.70")
	}
	if err := cfg.UETimers.Validate(); err != nil {
		return fmt.Errorf("f1ap: UE timers: %w", err)
	}
	return nil
}

// DUs returns the connected-DU catalogue.
func (m *Manager) DUs() *DUTable { return m.dus }

// UEs returns the live UE catalogue.
func (m *Manager) UEs() *UETable { return m.ues }

// OnDUConnected registers a callback fired each time an F1 Setup
// procedure completes successfully for a fresh association.
func (m *Manager) OnDUConnected(fn func(sctp.AssocID, *DUState)) {
	m.mu.Lock()
	m.connCBs = append(m.connCBs, fn)
	m.mu.Unlock()
}

// OnDUDisconnected registers a callback fired when a DU association
// goes away.
func (m *Manager) OnDUDisconnected(fn func(sctp.AssocID)) {
	m.mu.Lock()
	m.disconnCBs = append(m.disconnCBs, fn)
	m.mu.Unlock()
}

func (m *Manager) Start(ctx context.Context) error {
	m.srv.OnDrop(m.dropAssoc)
	if err := m.srv.Start(ctx); err != nil {
		return err
	}
	go m.run(ctx)
	return nil
}

func (m *Manager) Stop() { m.srv.Close() }

// Connected reports whether at least one F1 Setup has completed.
func (m *Manager) Connected() bool { return m.connected.Load() }

func (m *Manager) run(ctx context.Context) {
	frames := m.srv.Frames()
	for {
		select {
		case <-ctx.Done():
			return
		case af, ok := <-frames:
			if !ok {
				return
			}
			pdu, err := DecodePDU(af.Frame.Payload)
			if err != nil {
				m.log.Warnf("[f1ap] decode error from assoc %d: %v", af.Assoc, err)
				continue
			}
			m.tracePDU("received", af.Assoc, af.Frame.StreamID, af.Frame.Payload, nil)
			m.dispatch(af.Assoc, af.Frame.StreamID, pdu)
		}
	}
}

func (m *Manager) dispatch(assoc sctp.AssocID, streamID uint16, pdu *DecodedPDU) {
	switch pdu.ProcedureCode {
	case ProcF1Setup:
		if pdu.Present == PresentInitiatingMessage {
			m.handleF1SetupRequest(assoc, streamID, pdu.Body)
		}
	case ProcInitialULRRCMessage:
		m.handleInitialULRRCMessage(assoc, streamID, pdu.Body)
	case ProcULRRCMessageTransfer:
		m.handleULRRCMessageTransfer(assoc, streamID, pdu.Body)
	case ProcUEContextSetup:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			m.handleUEContextSetupResponse(assoc, pdu.Body)
		case PresentUnsuccessfulOutcome:
			m.handleUEContextSetupFailure(assoc, pdu.Body)
		}
	case ProcUEContextRelease:
		if pdu.Present == PresentSuccessfulOutcome {
			m.handleUEContextReleaseComplete(assoc, pdu.Body)
		}
	case ProcUEContextModification:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			m.handleUEContextModificationResponse(assoc, pdu.Body)
		case PresentUnsuccessfulOutcome:
			m.handleUEContextModificationFailure(assoc, pdu.Body)
		}
	case ProcUEContextReleaseRequest:
		m.handleUEContextReleaseRequest(assoc, streamID, pdu.Body)
	case ProcUEContextModificationRequired:
		m.handleUEContextModificationRequired(assoc, streamID, pdu.Body)
	case ProcGNBDUConfigurationUpdate:
		m.handleGNBDUConfigurationUpdate(assoc, streamID, pdu.Body)
	case ProcGNBCUConfigurationUpdate:
		// We originate this; the Acknowledge or Failure comes back
		// here. Both have structured IE lists worth logging via
		// the dedicated handlers (per TS 38.473 §8.2.5).
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			if err := m.HandleGNBCUConfigurationUpdateAcknowledge(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		case PresentUnsuccessfulOutcome:
			if err := m.HandleGNBCUConfigurationUpdateFailure(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcReset:
		switch pdu.Present {
		case PresentInitiatingMessage:
			m.handleResetRequest(assoc, streamID, pdu.Body)
		case PresentSuccessfulOutcome:
			m.log.Infof("[f1ap] Reset Acknowledge from assoc %d", assoc)
		}
	case ProcF1Removal:
		switch pdu.Present {
		case PresentInitiatingMessage:
			m.handleF1RemovalRequest(assoc, streamID, pdu.Body)
		case PresentSuccessfulOutcome:
			m.log.Infof("[f1ap] F1 Removal Response from assoc %d", assoc)
		}
	case ProcErrorIndication:
		// Class-2 — TS 38.473 §8.2.2 Error Indication. Decode the body so the cause
		// + criticality-diagnostics IEs land in the log instead of
		// just "ErrorIndication from assoc N".
		if err := m.HandleErrorIndication(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcUEInactivityNotification:
		if err := m.HandleUEInactivityNotification(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcNotify:
		if err := m.HandleNotify(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcRRCDeliveryReport:
		if err := m.HandleRRCDeliveryReport(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcGNBDUStatusIndication:
		if err := m.HandleGNBDUStatusIndication(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcWriteReplaceWarning:
		if pdu.Present == PresentSuccessfulOutcome {
			if err := m.HandleWriteReplaceWarningResponse(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcPWSCancel:
		if pdu.Present == PresentSuccessfulOutcome {
			if err := m.HandlePWSCancelResponse(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcPWSRestartIndication:
		if err := m.HandlePWSRestartIndication(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcPWSFailureIndication:
		if err := m.HandlePWSFailureIndication(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcCellTrafficTrace:
		if err := m.HandleCellTrafficTrace(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcGNBDUResourceCoordination:
		if pdu.Present == PresentSuccessfulOutcome {
			if err := m.HandleGNBDUResourceCoordinationResponse(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcResourceStatusReporting:
		if err := m.HandleResourceStatusUpdate(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcReferenceTimeInformationReport:
		if err := m.HandleReferenceTimeInformationReport(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcAccessAndMobilityIndication:
		if err := m.HandleAccessAndMobilityIndication(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcPositioningMeasurementExchange:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandlePositioningMeasurementRequest(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcPositioningAssistanceInfoControl:
		if err := m.HandlePositioningAssistanceInformationControl(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcPositioningAssistanceInfoFeedback:
		if err := m.HandlePositioningAssistanceInformationFeedback(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcPositioningMeasurementReport:
		if err := m.HandlePositioningMeasurementReport(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcPositioningMeasurementAbort:
		if err := m.HandlePositioningMeasurementAbort(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcPositioningMeasurementFailureInd:
		if err := m.HandlePositioningMeasurementFailureIndication(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcPositioningMeasurementUpdate:
		if err := m.HandlePositioningMeasurementUpdate(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcTRPInformationExchange:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleTRPInformationRequest(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcPositioningInformationExchange:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandlePositioningInformationRequest(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcPositioningActivation:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandlePositioningActivationRequest(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcPositioningDeactivation:
		if err := m.HandlePositioningDeactivation(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcPositioningInformationUpdate:
		if err := m.HandlePositioningInformationUpdate(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcECIDMeasurementInitiation:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleECIDMeasurementInitiationRequest(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcECIDMeasurementFailureIndication:
		if err := m.HandleECIDMeasurementFailureIndication(assoc, streamID, pdu.Body); err != nil {
			m.log.Warnf("[f1ap] %v", err)
		}
	case ProcBAPMappingConfiguration:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleBAPMappingConfiguration(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcIABTNLAddressAllocation:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleIABTNLAddressRequest(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	case ProcIABUPConfigurationUpdate:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleIABUPConfigurationUpdateRequest(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[f1ap] %v", err)
			}
		}
	default:
		m.log.Warnf("[f1ap] assoc %d unhandled procedureCode=%d", assoc, pdu.ProcedureCode)
	}
}

// nextTxID returns the next monotonic transaction ID (0..255).
func (m *Manager) nextTxID() int64 {
	return int64(atomic.AddUint32(&m.txCounter, 1) % 256)
}

func (m *Manager) fireDUConnected(assoc sctp.AssocID, du *DUState) {
	m.mu.RLock()
	cbs := make([]func(sctp.AssocID, *DUState), len(m.connCBs))
	copy(cbs, m.connCBs)
	m.mu.RUnlock()
	for _, fn := range cbs {
		fn(assoc, du)
	}
}

func (m *Manager) fireDUDisconnected(assoc sctp.AssocID) {
	m.mu.RLock()
	cbs := make([]func(sctp.AssocID), len(m.disconnCBs))
	copy(cbs, m.disconnCBs)
	m.mu.RUnlock()
	for _, fn := range cbs {
		fn(assoc)
	}
}

// RRCAdapter is the contract the RRC layer exposes to F1AP — F1AP
// calls HandleULMessage on Initial UL / UL RRC Message Transfer, and
// the RRC layer drives DL via SetSendDL which closes over Manager.
type RRCAdapter interface {
	HandleULMessage(ueID uint32, srbID uint8, container []byte) bool
}

// SetRRC binds the RRC layer. F1AP forwards UL RRC containers to it
// and exposes SendDLRRCMessageTransfer for the RRC layer's DL path.
func (m *Manager) SetRRC(r RRCAdapter) {
	m.rrc = r
}

// ErrNoDU is returned by control originators when the target DU
// association isn't connected.
var ErrNoDU = fmt.Errorf("f1ap: no such DU association")

// sctpLog adapts our Logger to the sctp.Logger interface.
type sctpLog struct{ Logger }

func (l sctpLog) Infof(f string, a ...any)  { l.Logger.Infof(f, a...) }
func (l sctpLog) Warnf(f string, a ...any)  { l.Logger.Warnf(f, a...) }
func (l sctpLog) Errorf(f string, a ...any) { l.Logger.Errorf(f, a...) }
