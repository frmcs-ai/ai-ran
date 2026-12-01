// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// SetServedCells installs the gNB-DU served-cells list the F1 Setup
// procedure announces to the CU. Safe to call before or after Start.
func (m *Manager) SetServedCells(list *f1apgen.GNBDUServedCellsList) {
	m.mu.Lock()
	m.servedCells = list
	m.mu.Unlock()
}

// SetAdmissionGate wires the RRM admission gate that Initial UL RRC
// consults before allocating a UE context. Passing nil disables the
// check (every UE admitted) — matches the pre-RRM behaviour.
func (m *Manager) SetAdmissionGate(g AdmissionGate) {
	m.mu.Lock()
	m.gate = g
	m.mu.Unlock()
}

// Config is the slice of YAML config the F1AP package needs.
type Config struct {
	Enable    bool     `yaml:"enable"`
	CU        []string `yaml:"cu"`          // SCTP remote(s) for the CU-CP
	LocalAddr string   `yaml:"local_addr"`  // optional local bind
	// GNBDUID and GNBDUName are the TS 28.541 GNBDUFunction gNBDUId and
	// gNBDUName, read from the O1 datastore; not startup keys.
	GNBDUID   uint64   `yaml:"-"` // TS 38.473 §9.3.1.9 (0..2^36-1)
	GNBDUName string   `yaml:"-"`
	// Local TS 38.472 v19.0.0 clause 7 reserves one stream pair for non-UE
	// signalling and at least one separate pair for UE signalling.
	SCTPStreams uint16                   `yaml:"sctp_streams"`
	SCTPPolicy  sctp.ClientRuntimePolicy `yaml:",inline"`
	// Local TS 38.472 v19.0.0 clause 6: "The gNB-CU and gNB-DU shall support
	// the Diffserv Code Point marking as described in IETF RFC 2474 [4]."
	// Pointer presence makes explicit DSCP zero distinct from missing policy.
	DSCP *uint8 `yaml:"dscp"`
	// Served-cell inputs that are not safely derivable from the SCF
	// frequency-in-kHz representation. They are mandatory local/SMO
	// configuration and are combined with the configured SIB1/radio values
	// before F1 Setup. RRCVersionEnhanced is x.y.z, one octet per component.
	RRCVersionEnhanced []uint8 `yaml:"rrc_version_enhanced"`
	// TS 38.331 MeasurementTimingConfiguration carries the cell-defining SSB
	// frequency, timing offset, and duration. Duration is in subframes.
	// The measurement timing configuration is the NRCellDU ssbFrequency,
	// ssbOffset and ssbDuration of the O1 datastore; not startup keys.
	MeasurementTimingCarrierARFCN      *uint32 `yaml:"-"`
	MeasurementTimingOffset            *uint16 `yaml:"-"`
	MeasurementTimingDurationSubframes *uint8  `yaml:"-"`

	// F1 procedure supervision and queue capacities are local deployment
	// policy, not values fixed by TS 38.473. The normative constraint is in
	// §8.2.3.3: when F1 SETUP FAILURE carries Time To Wait, the DU waits at
	// least that long before retrying the same CU. Every policy value is
	// mandatory; zero is rejected rather than replaced by a code default.
	ProcTimeoutSecs            int `yaml:"proc_timeout_secs"`
	SetupMaxRetries            int `yaml:"setup_max_retries"`
	SetupBackoffSecs           int `yaml:"setup_backoff_secs"`
	SetupBackoffMaxSecs        int `yaml:"setup_backoff_max_secs"`
	SetupMissingTimeToWaitSecs int `yaml:"setup_missing_time_to_wait_secs"`
	FSMQueueEntries            int `yaml:"fsm_queue_entries"`
	UEFSMQueueEntries          int `yaml:"ue_fsm_queue_entries"`
	UECtxSetupTimeoutSecs      int `yaml:"ue_ctx_setup_timeout_secs"`
	UECtxModTimeoutSecs        int `yaml:"ue_ctx_mod_timeout_secs"`
	UECtxReleaseTimeoutSecs    int `yaml:"ue_ctx_release_timeout_secs"`
	GracefulStopWaitSecs       int `yaml:"graceful_stop_wait_secs"`
}

const maxDurationSeconds = int64(math.MaxInt64 / int64(time.Second))

// TS 38.473 v19.3.0 clause 9.3.1.9: gNB-DU ID is INTEGER (0..2^36-1).
const maxGNBDUID = uint64(1<<36 - 1)

// Validate rejects incomplete F1 deployment policy before any SCTP or FSM
// resource is created. TS 38.473 specifies the F1 procedures and protocol
// enum values; it deliberately does not prescribe these local wall-clock or
// queue-capacity choices.
func (c Config) Validate() error {
	var problems []error
	require := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Errorf(format, args...))
		}
	}
	validSeconds := func(v int) bool {
		return v > 0 && int64(v) <= maxDurationSeconds
	}

	require(c.Enable, "f1ap: disabled in config")
	require(len(c.CU) > 0, "f1ap: no CU SCTP endpoint configured")
	for i, endpoint := range c.CU {
		require(strings.TrimSpace(endpoint) != "", "f1ap: cu[%d] is empty", i)
	}
	require(c.GNBDUID <= maxGNBDUID, "f1ap: gnb_du_id must be in 0..2^36-1")
	if err := c.SCTPPolicy.Validate("f1ap"); err != nil {
		problems = append(problems, err)
	}
	require(c.SCTPStreams >= 2, "f1ap: sctp_streams must be at least 2 (TS 38.472 clause 7 non-UE and UE stream pairs)")
	require(c.DSCP != nil, "f1ap: dscp is required")
	if c.DSCP != nil {
		require(*c.DSCP <= 63, "f1ap: dscp must be in 0..63")
	}
	require(validSeconds(c.ProcTimeoutSecs), "f1ap: proc_timeout_secs must be positive and fit time.Duration")
	require(len(c.RRCVersionEnhanced) == 3,
		"f1ap: rrc_version_enhanced must contain exactly [x, y, z]")
	require(c.MeasurementTimingOffset != nil, "f1ap: measurement_timing_offset is required")
	if c.MeasurementTimingOffset != nil {
		require(c.MeasurementTimingCarrierARFCN != nil,
			"f1ap: measurement_timing_carrier_arfcn is required")
		if c.MeasurementTimingCarrierARFCN != nil {
			require(*c.MeasurementTimingCarrierARFCN <= 3279165,
				"f1ap: measurement_timing_carrier_arfcn must be in 0..3279165")
		}
		require(*c.MeasurementTimingOffset <= 159,
			"f1ap: measurement_timing_offset must be in 0..159")
	}
	require(c.MeasurementTimingDurationSubframes != nil,
		"f1ap: measurement_timing_duration_subframes is required")
	if c.MeasurementTimingDurationSubframes != nil {
		require(*c.MeasurementTimingDurationSubframes >= 1 && *c.MeasurementTimingDurationSubframes <= 5,
			"f1ap: measurement_timing_duration_subframes must be in 1..5")
	}
	require(c.SetupMaxRetries > 0, "f1ap: setup_max_retries must be greater than zero")
	require(validSeconds(c.SetupBackoffSecs), "f1ap: setup_backoff_secs must be positive and fit time.Duration")
	require(validSeconds(c.SetupBackoffMaxSecs), "f1ap: setup_backoff_max_secs must be positive and fit time.Duration")
	require(c.SetupBackoffMaxSecs >= c.SetupBackoffSecs,
		"f1ap: setup_backoff_max_secs must be at least setup_backoff_secs")
	require(validSeconds(c.SetupMissingTimeToWaitSecs),
		"f1ap: setup_missing_time_to_wait_secs must be positive and fit time.Duration")
	require(c.FSMQueueEntries > 0, "f1ap: fsm_queue_entries must be greater than zero")
	require(c.UEFSMQueueEntries > 0, "f1ap: ue_fsm_queue_entries must be greater than zero")
	require(validSeconds(c.UECtxSetupTimeoutSecs),
		"f1ap: ue_ctx_setup_timeout_secs must be positive and fit time.Duration")
	require(validSeconds(c.UECtxModTimeoutSecs),
		"f1ap: ue_ctx_mod_timeout_secs must be positive and fit time.Duration")
	require(validSeconds(c.UECtxReleaseTimeoutSecs),
		"f1ap: ue_ctx_release_timeout_secs must be positive and fit time.Duration")
	require(validSeconds(c.GracefulStopWaitSecs),
		"f1ap: graceful_stop_wait_secs must be positive and fit time.Duration")
	return errors.Join(problems...)
}

// Logger is the same minimal contract used by internal/sctp.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
	Debugf(format string, args ...any)
	With(kv ...any) logpkg.Logger
}

// AdmissionGate is the narrow surface the RRM exposes to F1AP. The
// concrete implementation lives in odu/internal/rrm; F1AP depends on
// the interface so the cycle import {f1ap → rrm → ...} stays broken.
type AdmissionGate interface {
	AdmitUE() (admit bool, err error)
	ReleaseUE()
}

// Manager owns one F1AP control association toward the CU-CP. It
// supervises the SCTP client, drives the F1 Setup FSM, dispatches
// inbound PDUs by procedure code, and tracks UE context state.
type Manager struct {
	cfg  Config
	log  Logger
	sctp *sctp.Client
	fsm  *fsm.Machine
	ues  *UETable

	mu            sync.Mutex
	connected     bool
	connectCBs    []func()
	disconnectCBs []func()

	txCounter   uint32                        // per-association transaction counter (mod 256)
	servedCells *f1apgen.GNBDUServedCellsList // optional, populated by SetServedCells
	gate        AdmissionGate                 // optional, populated by SetAdmissionGate

	// pending correlates Class-1 responses by (procedureCode,
	// transactionID) per TS 38.473 §8.1 / §9.3.1.23; timers holds
	// the explicit deployment guard/retry policy shared with the FSM.
	pending *txStore
	timers  ProcTimerConfig

	dlrrcSink        DLRRCHandler
	pagingSink       PagingHandler
	siSink           SIDeliveryHandler
	drbTunnelSink    DRBTunnelHandler
	lastSetupFailure *SetupFailureInfo
	security         *securityRegistry

	// Per-UE FSM table. See uefsm_wiring.go for ueFSM() + the
	// UeEffects implementation.
	ueFSMMu    sync.Mutex
	ueFSMQueue int

	gracefulStopWait time.Duration
	ueFSMs           map[UEID]*fsm.Machine
	ueFSMTimers      UeTimerConfig
}

// New constructs a Manager — not yet started.
func New(cfg Config, log Logger) (*Manager, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{
		cfg:              cfg,
		log:              log,
		ues:              newUETable(),
		ueFSMs:           make(map[UEID]*fsm.Machine),
		ueFSMQueue:       cfg.UEFSMQueueEntries,
		gracefulStopWait: time.Duration(cfg.GracefulStopWaitSecs) * time.Second,
	}
	m.pending = newTxStore()
	m.timers = ProcTimerConfig{
		ResponseTimeout:   time.Duration(cfg.ProcTimeoutSecs) * time.Second,
		MaxRetries:        cfg.SetupMaxRetries,
		BackoffInitial:    time.Duration(cfg.SetupBackoffSecs) * time.Second,
		BackoffMax:        time.Duration(cfg.SetupBackoffMaxSecs) * time.Second,
		MissingTimeToWait: time.Duration(cfg.SetupMissingTimeToWaitSecs) * time.Second,
	}
	m.ueFSMTimers = UeTimerConfig{
		Setup: time.Duration(cfg.UECtxSetupTimeoutSecs) * time.Second,
		Mod:   time.Duration(cfg.UECtxModTimeoutSecs) * time.Second,
		Rel:   time.Duration(cfg.UECtxReleaseTimeoutSecs) * time.Second,
	}
	transport := cfg.SCTPPolicy.ClientConfig(sctp.Config{
		Name: "f1ap", LocalAddr: cfg.LocalAddr, Remote: cfg.CU,
		PPID: PPID, Streams: cfg.SCTPStreams, DSCP: cfg.DSCP,
	})
	client, err := sctp.New(transport, sctpLog{log})
	if err != nil {
		return nil, err
	}
	m.sctp = client
	m.log = logpkg.WithScope(log, func() string {
		return fmt.Sprintf("DU node=%q gnb_du_id=%d peer_role=CU-CP %s", cfg.GNBDUName, cfg.GNBDUID, client.Endpoints())
	})
	m.fsm = newFSM("f1ap", m, m.timers, cfg.FSMQueueEntries)
	return m, nil
}

// OnConnected registers a callback fired each time the F1 Setup
// procedure completes successfully. Safe to call before Start.
func (m *Manager) OnConnected(fn func()) {
	m.mu.Lock()
	m.connectCBs = append(m.connectCBs, fn)
	m.mu.Unlock()
}

// OnDown registers a callback fired each time the F1 association
// goes down (either SCTP loss or setup failure).
func (m *Manager) OnDown(fn func()) {
	m.mu.Lock()
	m.disconnectCBs = append(m.disconnectCBs, fn)
	m.mu.Unlock()
}

// UEs returns the live UE catalogue for observability.
func (m *Manager) UEs() *UETable { return m.ues }

// Start launches the supervised SCTP dialer + FSM event loop. Returns
// immediately; the actual association comes up asynchronously.
//
// EvSCTPUp must fire from the SCTP client's OnUp callback — not
// from the run() goroutine — otherwise F1 Setup gets attempted
// before the dial completes (the first send fails silently, no
// further EvSCTPUp arrives on reconnect, F1 Setup never reaches
// the CU). Same shape as the e2ap fix.
func (m *Manager) Start(ctx context.Context) error {
	m.log.Infof("[f1ap] starting manager: gnb_du_id=%d gnb_du_name=%q local_endpoint=%s cu_paths=%d sctp_streams=%d ppid=%d setup_timeout=%s setup_retries=%d",
		m.cfg.GNBDUID, m.cfg.GNBDUName, m.cfg.LocalAddr, len(m.cfg.CU), m.cfg.SCTPStreams, PPID,
		m.timers.ResponseTimeout, m.timers.MaxRetries)
	m.fsm.Start()
	m.sctp.OnUp(func() { m.fsm.Send(fsm.Event{Type: EvSCTPUp}) })
	m.sctp.OnDown(func(err error) {
		m.log.Warnf("[f1ap] SCTP association lost: cause=%v active_ues=%d pending_transactions=%d; clearing UE and Class-1 state",
			err, m.ues.Count(), m.pending.Stats().Pending)
		m.fsm.Send(fsm.Event{Type: EvSCTPDown})
		m.dropUEsOnAssocLoss()
		// Local fail-closed cleanup: a lost association cannot deliver
		// outcomes for its pending Class-1 transactions.
		m.pending.Clear()
	})
	m.sctp.Start(ctx)
	go m.run(ctx)
	return nil
}

// Stop tears down the manager. Idempotent.
func (m *Manager) Stop() {
	m.log.Infof("[f1ap] stopping manager: connected=%t active_ues=%d pending_transactions=%d",
		m.Connected(), m.ues.Count(), m.pending.Stats().Pending)
	m.fsm.Stop()
	m.sctp.Close()
}

// Connected reports whether the F1 Setup procedure has currently
// completed successfully.
func (m *Manager) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connected
}

// ───── run loop: bridge sctp.Frames into the FSM ──────────────────

func (m *Manager) run(ctx context.Context) {
	// EvSCTPUp now fires from the OnUp callback wired in Start(),
	// not from here. The frames channel still drives RxPDU events.
	frames := m.sctp.Frames()
	for {
		select {
		case <-ctx.Done():
			return
		case f, ok := <-frames:
			if !ok {
				m.log.Warnf("[f1ap] SCTP receive stream closed: manager receive loop exiting")
				return
			}
			pdu, err := DecodePDU(f.Payload)
			if err != nil {
				m.log.Errorf("[f1ap] RX decode failed: stream=%d bytes=%d error=%v; PDU dropped",
					f.StreamID, len(f.Payload), err)
				continue
			}
			m.log.Debugf("[f1ap] RX PDU: procedure=%s(%d) outcome=%s stream=%d bytes=%d",
				procedureName(pdu.ProcedureCode), pdu.ProcedureCode, pduPresentName(pdu.Present), f.StreamID, len(f.Payload))
			m.tracePDU("received", f.StreamID, f.Payload, nil)
			m.dispatch(f.StreamID, pdu)
		}
	}
}

func (m *Manager) dispatch(streamID uint16, pdu *DecodedPDU) {
	m.log.Debugf("[f1ap] dispatch: procedure=%s(%d) outcome=%s stream=%d body_bytes=%d",
		procedureName(pdu.ProcedureCode), pdu.ProcedureCode, pduPresentName(pdu.Present), streamID, len(pdu.Body))
	// Class-1 outcomes must correlate to a pending transaction by
	// (procedureCode, transactionID) — TS 38.473 §8.1/§9.3.1.23. An
	// unknown or stale transaction ID is a logical error: log+count
	// and drop the PDU before it can drive the FSM or handlers.
	if pdu.Present != PresentInitiatingMessage && !m.resolveOutcomeTx(pdu) {
		return
	}

	// Dispatch to the per-procedure handlers first so side data (e.g.
	// the F1 Setup Failure Time To Wait cache, §8.2.3.3) is in place
	// before the FSM — fed below — computes its reaction.
	switch pdu.ProcedureCode {
	case ProcInitialULRRCMessage:
		// Local TS 38.473 v19.3.0 clause 8.4.1 defines this as DU→CU.
		// Receiving it at the DU is a direction error; never create UE state.
		m.log.Warnf("[f1ap] reject unexpected CU-to-DU InitialULRRCMessageTransfer")
	case ProcUEContextSetup:
		if err := m.HandleUEContextSetup(streamID, pdu.Body); err != nil {
			m.log.Errorf("[f1ap] UEContextSetup handling failed: stream=%d error=%v", streamID, err)
		}
	case ProcUEContextRelease:
		if err := m.HandleUEContextRelease(streamID, pdu.Body); err != nil {
			m.log.Errorf("[f1ap] UEContextRelease handling failed: stream=%d error=%v", streamID, err)
		}
	case ProcUEContextModification:
		if err := m.HandleUEContextModification(streamID, pdu.Body); err != nil {
			m.log.Errorf("[f1ap] UEContextModification handling failed: stream=%d error=%v", streamID, err)
		}
	case ProcReset:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleReset(streamID, pdu.Body); err != nil {
				m.log.Errorf("[f1ap] Reset handling failed: stream=%d error=%v", streamID, err)
			}
		} else {
			// Ack for a DU-originated Reset — correlation already
			// resolved above.
			m.log.Infof("[f1ap] Reset acknowledged by CU")
		}
	case ProcGNBCUConfigurationUpdate:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleGNBCUConfigUpdate(streamID, pdu.Body); err != nil {
				m.log.Errorf("[f1ap] GNBCUConfigurationUpdate handling failed: stream=%d error=%v", streamID, err)
			}
		}
	case ProcF1Removal:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleF1Removal(streamID, pdu.Body); err != nil {
				m.log.Errorf("[f1ap] F1Removal handling failed: stream=%d error=%v", streamID, err)
			}
		}
	case ProcDLRRCMessageTransfer:
		if err := m.HandleDLRRCMessage(pdu.Body); err != nil {
			m.log.Errorf("[f1ap] DLRRCMessageTransfer handling failed: stream=%d error=%v", streamID, err)
		}
	case ProcPaging:
		if err := m.HandlePaging(pdu.Body); err != nil {
			m.log.Errorf("[f1ap] Paging handling failed: stream=%d error=%v", streamID, err)
		}
	case ProcSystemInformationDelivery:
		if err := m.HandleSIDelivery(pdu.Body); err != nil {
			m.log.Errorf("[f1ap] SystemInformationDelivery handling failed: stream=%d error=%v", streamID, err)
		}
	case ProcErrorIndication:
		if err := m.HandleErrorIndication(pdu.Body); err != nil {
			m.log.Errorf("[f1ap] ErrorIndication handling failed: stream=%d error=%v", streamID, err)
		}
	case ProcF1Setup:
		if pdu.Present == PresentUnsuccessfulOutcome {
			if err := m.HandleF1SetupFailure(pdu.Body); err != nil {
				m.log.Errorf("[f1ap] F1SetupFailure handling failed: stream=%d error=%v", streamID, err)
			}
		}
	case ProcGNBDUConfigurationUpdate:
		// Outcome of our own §8.2.4 update — correlation already
		// resolved above; the ack needs no further action.
		if pdu.Present == PresentUnsuccessfulOutcome {
			m.log.Warnf("[f1ap] gNB-DU Configuration Update rejected by CU")
		} else {
			m.log.Infof("[f1ap] gNB-DU Configuration Update acknowledged")
		}
	default:
		m.log.Warnf("[f1ap] stream=%d unhandled procedureCode=%d present=%d",
			streamID, pdu.ProcedureCode, pdu.Present)
	}

	// Feed the FSM last so procedure side data (e.g. the Time To
	// Wait cache consulted by setupFailureWaitHint) is populated
	// before the machine reacts.
	m.fsm.Send(fsm.Event{Type: EvRxPDU, Data: map[string]any{"pdu": pdu}})
}

// ───── Class-1 transaction correlation (TS 38.473 §8.1/§9.3.1.23) ─

// resolveOutcomeTx correlates an outcome PDU with its pending
// request. Non-UE-associated procedures the DU originates (F1 Setup,
// gNB-DU Configuration Update, Reset) must carry the Transaction ID
// we allocated on send; anything else (UE-associated outcomes)
// passes through — those correlate by the gNB-CU/DU UE F1AP ID pair
// in the UE-context layer. Returns false when the outcome matches no
// pending transaction — a TS 38.473 §8.1 logical error; the caller
// drops the PDU.
func (m *Manager) resolveOutcomeTx(pdu *DecodedPDU) bool {
	txID, tracked := outcomeTxID(pdu)
	if !tracked {
		return true
	}
	if txID < 0 {
		m.log.Warnf("[f1ap] proc=%d present=%d: outcome missing/undecodable TransactionID — dropped",
			pdu.ProcedureCode, pdu.Present)
		return false
	}
	if !m.pending.Resolve(pdu.ProcedureCode, txID) {
		m.log.Warnf("[f1ap] proc=%d tx=%d: no pending transaction (unknown or stale) — dropped",
			pdu.ProcedureCode, txID)
		return false
	}
	m.log.Debugf("[f1ap] correlated Class-1 outcome: procedure=%s(%d) transaction_id=%d outcome=%s",
		procedureName(pdu.ProcedureCode), pdu.ProcedureCode, txID, pduPresentName(pdu.Present))
	return true
}

// outcomeTxID extracts the Transaction ID from a tracked outcome
// body. Returns (-1, true) when the procedure is tracked but the ID
// can't be decoded, (0, false) when the procedure isn't correlated
// by transaction ID.
func outcomeTxID(pdu *DecodedPDU) (int64, bool) {
	switch pdu.ProcedureCode {
	case ProcF1Setup:
		if pdu.Present == PresentSuccessfulOutcome {
			body := &f1apgen.F1SetupResponse{}
			if err := body.UnmarshalAPER(pdu.Body); err != nil {
				return -1, true
			}
			for _, ie := range body.ProtocolIEs {
				if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
					return int64(*ie.Value.TransactionID), true
				}
			}
			return -1, true
		}
		body := &f1apgen.F1SetupFailure{}
		if err := body.UnmarshalAPER(pdu.Body); err != nil {
			return -1, true
		}
		for _, ie := range body.ProtocolIEs {
			if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
				return int64(*ie.Value.TransactionID), true
			}
		}
		return -1, true
	case ProcGNBDUConfigurationUpdate:
		if pdu.Present == PresentSuccessfulOutcome {
			body := &f1apgen.GNBDUConfigurationUpdateAcknowledge{}
			if err := body.UnmarshalAPER(pdu.Body); err != nil {
				return -1, true
			}
			for _, ie := range body.ProtocolIEs {
				if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
					return int64(*ie.Value.TransactionID), true
				}
			}
			return -1, true
		}
		body := &f1apgen.GNBDUConfigurationUpdateFailure{}
		if err := body.UnmarshalAPER(pdu.Body); err != nil {
			return -1, true
		}
		for _, ie := range body.ProtocolIEs {
			if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
				return int64(*ie.Value.TransactionID), true
			}
		}
		return -1, true
	case ProcReset:
		body := &f1apgen.ResetAcknowledge{}
		if err := body.UnmarshalAPER(pdu.Body); err != nil {
			return -1, true
		}
		for _, ie := range body.ProtocolIEs {
			if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
				return int64(*ie.Value.TransactionID), true
			}
		}
		return -1, true
	}
	return 0, false
}

// TxStats snapshots the Class-1 correlation counters for
// observability.
func (m *Manager) TxStats() TxStats { return m.pending.Stats() }

// ───── effects: FSM hooks ─────────────────────────────────────────
//
// The FSM (fsm.go) declares `effects` with sendF1SetupRequest,
// onConnected, onDisconnected, setupFailureWaitHint and
// onSetupExhausted. The Manager implements all five.

func (m *Manager) onConnected() {
	m.mu.Lock()
	m.connected = true
	m.lastSetupFailure = nil // contract: resets on successful setup
	cbs := append([]func(){}, m.connectCBs...)
	m.mu.Unlock()
	m.log.Infof("[f1ap] F1 Setup completed: gnb_du_id=%d gnb_du_name=%q served_cells=%d sctp_streams=%d active_ues=%d",
		m.cfg.GNBDUID, m.cfg.GNBDUName, servedCellCount(m.servedCells), m.cfg.SCTPStreams, m.ues.Count())
	for _, fn := range cbs {
		fn()
	}
}

// setupFailureWaitHint surfaces the Time To Wait IE from the most
// recent F1 Setup Failure. TS 38.473 §8.2.3.3 requires the received
// value to be a minimum; §9.3.1 defines the TimeToWait enum. When the
// optional IE is absent or reserved, explicit local policy supplies the
// floor instead of a code fallback.
func (m *Manager) setupFailureWaitHint() time.Duration {
	info := m.LastSetupFailure()
	if info == nil || info.TimeToWaitSec <= 0 {
		return m.timers.MissingTimeToWait
	}
	return time.Duration(info.TimeToWaitSec) * time.Second
}

// onSetupExhausted fires once when every allowed F1 Setup attempt
// failed; the FSM parks in ERROR until the SCTP association bounces
// (EvSCTPDown → EvSCTPUp restarts the attempt counter).
func (m *Manager) onSetupExhausted(reason string) {
	m.log.Errorf("[f1ap] F1 Setup abandoned after %d attempts (%s) — awaiting SCTP re-establishment",
		m.timers.MaxRetries+1, reason)
}

func (m *Manager) onDisconnected() {
	m.mu.Lock()
	m.connected = false
	cbs := append([]func(){}, m.disconnectCBs...)
	m.mu.Unlock()
	m.log.Warnf("[f1ap] F1 service unavailable: setup_complete=false active_ues=%d pending_transactions=%d",
		m.ues.Count(), m.pending.Stats().Pending)
	for _, fn := range cbs {
		fn()
	}
}

func servedCellCount(cells *f1apgen.GNBDUServedCellsList) int {
	if cells == nil {
		return 0
	}
	return len(*cells)
}

// Conform to the `effects` interface declared in fsm.go.
var _ effects = (*Manager)(nil)

// ───── plumbing ───────────────────────────────────────────────────

// sctpLog adapts our Logger to the sctp.Logger interface.
type sctpLog struct{ Logger }

func (l sctpLog) Infof(f string, a ...any)  { l.Logger.Infof(f, a...) }
func (l sctpLog) Warnf(f string, a ...any)  { l.Logger.Warnf(f, a...) }
func (l sctpLog) Errorf(f string, a ...any) { l.Logger.Errorf(f, a...) }

// ErrNotConnected surfaces when callers try to send before F1 Setup
// completes.
var ErrNotConnected = errors.New("f1ap: F1 Setup not completed")
