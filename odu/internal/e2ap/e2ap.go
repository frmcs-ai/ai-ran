// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"context"
	"errors"
	"fmt"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"strings"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// RANFunction binds an explicitly configured RAN function ID to one service
// model and the OID/revision advertised in E2 Setup Request.
type RANFunction struct {
	ServiceModel string  `yaml:"service_model"`
	ID           *uint16 `yaml:"id"`
	OID          string  `yaml:"oid"`
	Description  string  `yaml:"description"`
	Revision     *uint16 `yaml:"revision"`
	Definition   []byte  `yaml:"definition"`
}

// KPMHeaderConfig supplies the optional identity fields carried in
// E2SM-KPM-IndicationHeader-Format1. They are required by this deployment
// policy so emitted telemetry never advertises a compiled-in product identity.
type KPMHeaderConfig struct {
	SenderName string `yaml:"sender_name"`
	SenderType string `yaml:"sender_type"`
	VendorName string `yaml:"vendor_name"`
}

// FunctionID returns the configured ID without treating an omitted key as zero.
func (f RANFunction) FunctionID() (uint16, bool) {
	if f.ID == nil {
		return 0, false
	}
	return *f.ID, true
}

// Config is the slice of YAML the E2AP package needs.
type Config struct {
	Enable                      bool                     `yaml:"enable"`
	RIC                         []string                 `yaml:"ric"`
	LocalAddr                   string                   `yaml:"local_addr"`
	// GlobalE2NodeID and GNBIDBits are derived from the GNBDUFunction and
	// NRCellDU identities of the O1 datastore; not startup keys.
	GlobalE2NodeID              string                   `yaml:"-"`
	GNBIDBits                   *uint8                   `yaml:"-"`
	SCTPStreams                 uint16                   `yaml:"sctp_streams"`
	SCTPPolicy                  sctp.ClientRuntimePolicy `yaml:",inline"`
	KPMHeader                   KPMHeaderConfig          `yaml:"kpm_header"`
	ProcedureTimeout            time.Duration            `yaml:"procedure_timeout"`
	FSMQueueEntries             int                      `yaml:"fsm_queue_entries"`
	SubscriptionTimeout         time.Duration            `yaml:"subscription_timeout"`
	SubscriptionDeleteTimeout   time.Duration            `yaml:"subscription_delete_timeout"`
	SubscriptionFSMQueueEntries int                      `yaml:"subscription_fsm_queue_entries"`
	GracefulStopWait            time.Duration            `yaml:"graceful_stop_wait"`
	SetupMissingTimeToWait      time.Duration            `yaml:"setup_missing_time_to_wait"`
	RANFunctions                []RANFunction            `yaml:"ran_functions"`
}

// Identity parses the configured node identity with its explicit gNB-ID width.
func (c Config) Identity() (E2NodeIdentity, error) {
	if c.GNBIDBits == nil {
		return E2NodeIdentity{}, fmt.Errorf("e2ap: gnb_id_bits is required")
	}
	return ParseE2NodeIdentity(c.GlobalE2NodeID, *c.GNBIDBits)
}

// RANFunctionID resolves a service model to its configured function ID.
func (c Config) RANFunctionID(serviceModel string) (uint16, bool) {
	for _, fn := range c.RANFunctions {
		if fn.ServiceModel == serviceModel {
			return fn.FunctionID()
		}
	}
	return 0, false
}

// Validate rejects incomplete E2 deployment policy before SCTP is created.
func (c Config) Validate() error {
	var problems []error
	require := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Errorf(format, args...))
		}
	}
	require(c.Enable, "e2ap: disabled in config")
	require(len(c.RIC) > 0, "e2ap: no RIC SCTP endpoint configured")
	require(strings.TrimSpace(c.GlobalE2NodeID) != "", "e2ap: global_e2_node_id is required")
	require(c.GNBIDBits != nil, "e2ap: gnb_id_bits is required")
	require(c.SCTPStreams > 0, "e2ap: sctp_streams must be greater than zero")
	if err := c.SCTPPolicy.Validate("e2ap"); err != nil {
		problems = append(problems, err)
	}
	require(c.ProcedureTimeout > 0, "e2ap: procedure_timeout must be greater than zero")
	require(c.FSMQueueEntries > 0, "e2ap: fsm_queue_entries must be greater than zero")
	require(c.SubscriptionTimeout > 0, "e2ap: subscription_timeout must be greater than zero")
	require(c.SubscriptionDeleteTimeout > 0, "e2ap: subscription_delete_timeout must be greater than zero")
	require(c.SubscriptionFSMQueueEntries > 0, "e2ap: subscription_fsm_queue_entries must be greater than zero")
	require(c.GracefulStopWait > 0, "e2ap: graceful_stop_wait must be greater than zero")
	require(c.SetupMissingTimeToWait > 0, "e2ap: setup_missing_time_to_wait must be greater than zero")
	if c.GNBIDBits != nil {
		// These bounds come from the checked-in generated ASN.1 binding. They are
		// codec/peer-profile validation, not a local E2AP compliance claim; see
		// the compliance status in doc.go.
		require(*c.GNBIDBits >= 22 && *c.GNBIDBits <= 32,
			"e2ap: gnb_id_bits must be in 22..32")
		if _, err := c.Identity(); err != nil {
			problems = append(problems, err)
		}
	}
	require(len(c.RANFunctions) > 0, "e2ap: ran_functions is required")
	ids := make(map[uint16]struct{}, len(c.RANFunctions))
	models := make(map[string]struct{}, len(c.RANFunctions))
	for i, fn := range c.RANFunctions {
		model := strings.ToLower(strings.TrimSpace(fn.ServiceModel))
		switch model {
		case "kpm", "rc", "ni":
		default:
			require(false, "e2ap: ran_functions[%d].service_model %q is unsupported", i, fn.ServiceModel)
		}
		require(model != "", "e2ap: ran_functions[%d].service_model is required", i)
		require(strings.TrimSpace(fn.OID) != "", "e2ap: ran_functions[%d].oid is required", i)
		require(fn.Revision != nil, "e2ap: ran_functions[%d].revision is required", i)
		id, ok := fn.FunctionID()
		require(ok, "e2ap: ran_functions[%d].id is required", i)
		if ok {
			require(id <= 4095, "e2ap: ran_functions[%d].id must be in 0..4095", i)
			if _, duplicate := ids[id]; duplicate {
				require(false, "e2ap: duplicate RAN function id %d", id)
			}
			ids[id] = struct{}{}
		}
		if _, duplicate := models[model]; duplicate {
			require(false, "e2ap: duplicate service_model %q", model)
		}
		models[model] = struct{}{}
	}
	if _, configured := models["kpm"]; configured {
		// Checked-in codecs/api/asn1/e2sm-kpm/E2SM-KPM-IEs.asn defines
		// senderName SIZE(0..400), senderType SIZE(0..8), and vendorName
		// SIZE(0..32). This node requires non-empty configured identities.
		require(strings.TrimSpace(c.KPMHeader.SenderName) != "" && len(c.KPMHeader.SenderName) <= 400,
			"e2ap: kpm_header.sender_name must contain 1..400 bytes")
		require(strings.TrimSpace(c.KPMHeader.SenderType) != "" && len(c.KPMHeader.SenderType) <= 8,
			"e2ap: kpm_header.sender_type must contain 1..8 bytes")
		require(strings.TrimSpace(c.KPMHeader.VendorName) != "" && len(c.KPMHeader.VendorName) <= 32,
			"e2ap: kpm_header.vendor_name must contain 1..32 bytes")
	}
	return errors.Join(problems...)
}

// Logger is the minimal logger contract.
type Logger = logpkg.Logger

// Manager supervises the E2 association and routes inbound PDUs to
// the appropriate per-procedure handler (subscription, control, etc).
type Manager struct {
	cfg  Config
	log  Logger
	sctp *sctp.Client
	fsm  *fsm.Machine

	subs       *SubscriptionTable
	indSources *sourceRegistry
	controls   *controlRegistry
	indSN      uint32
	txCounter  uint32

	// pending correlates Class-1 responses by (procedureCode,
	// transactionID) per O-RAN.WG3.E2AP §9.2.33 — same pattern as
	// odu/internal/f1ap.
	pending *txStore

	mu            sync.Mutex
	connected     bool
	connectCBs    []func()
	disconnectCBs []func()

	lastSetupFailure *SetupFailureInfo

	// Per-subscription FSM table. See subfsm_wiring.go.
	subFSMMu           sync.Mutex
	subFSMs            map[uint64]*fsm.Machine
	subFSMTimers       SubTimerConfig
	subFSMQueueEntries int
}

// New constructs an unstarted Manager.
func New(cfg Config, log Logger) (*Manager, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{
		cfg:        cfg,
		log:        log,
		subs:       newSubscriptionTable(),
		indSources: newSourceRegistry(),
		controls:   newControlRegistry(),
		subFSMs:    make(map[uint64]*fsm.Machine),
		subFSMTimers: SubTimerConfig{
			Subscription: cfg.SubscriptionTimeout,
			Delete:       cfg.SubscriptionDeleteTimeout,
		},
		subFSMQueueEntries: cfg.SubscriptionFSMQueueEntries,
		pending:            newTxStore(),
	}
	transport := cfg.SCTPPolicy.ClientConfig(sctp.Config{
		Name: "e2ap", LocalAddr: cfg.LocalAddr, Remote: cfg.RIC,
		PPID: PPID, Streams: cfg.SCTPStreams,
	})
	client, err := sctp.New(transport, sctpLog{log})
	if err != nil {
		return nil, err
	}
	m.sctp = client
	m.log = logpkg.WithScope(log, func() string {
		return fmt.Sprintf("DU E2-node global_id=%q peer_role=RIC %s", cfg.GlobalE2NodeID, client.Endpoints())
	})
	m.fsm = newFSM("e2ap", m, cfg.ProcedureTimeout, cfg.FSMQueueEntries)
	return m, nil
}

// OnConnected registers a callback fired when E2 Setup completes.
func (m *Manager) OnConnected(fn func()) {
	m.mu.Lock()
	m.connectCBs = append(m.connectCBs, fn)
	m.mu.Unlock()
}

// OnDown registers a callback fired when the association drops.
func (m *Manager) OnDown(fn func()) {
	m.mu.Lock()
	m.disconnectCBs = append(m.disconnectCBs, fn)
	m.mu.Unlock()
}

// Subscriptions returns the active subscription catalogue.
func (m *Manager) Subscriptions() *SubscriptionTable { return m.subs }

// Connected reports whether E2 Setup has currently completed.
func (m *Manager) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connected
}

// Start spins the supervisor + FSM. Returns immediately.
func (m *Manager) Start(ctx context.Context) error {
	m.fsm.Start()
	// Hook the SCTP up/down events to FSM transitions BEFORE
	// starting the client — otherwise the first OnUp fires before
	// the callback is registered when the dial succeeds immediately
	// (rare but observed on loopback). Pushing EvSCTPUp from the
	// callback is the only correct trigger: firing it once at the
	// top of run() before SCTP is actually established means the
	// FSM tries to send E2 Setup over a not-yet-connected socket,
	// the send fails silently, and no subsequent EvSCTPUp ever
	// arrives on later reconnects — so E2 Setup never reaches the
	// RIC.
	m.sctp.OnUp(func() { m.fsm.Send(fsm.Event{Type: EvSCTPUp}) })
	m.sctp.OnDown(func(_ error) {
		m.fsm.Send(fsm.Event{Type: EvSCTPDown})
		m.dropSubsOnAssocLoss()
		// Signalling-connection loss aborts every pending Class-1
		// transaction.
		m.pending.Clear()
	})
	m.sctp.Start(ctx)
	go m.run(ctx)
	return nil
}

// Stop tears down.
func (m *Manager) Stop() {
	m.fsm.Stop()
	m.sctp.Close()
}

// ───── run loop ──────────────────────────────────────────────────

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
				return
			}
			pdu, err := DecodePDU(f.Payload)
			if err != nil {
				m.log.Warnf("[e2ap] decode error: %v", err)
				continue
			}
			m.tracePDU("received", f.StreamID, f.Payload, nil)
			m.dispatch(f.StreamID, pdu)
		}
	}
}

func (m *Manager) dispatch(streamID uint16, pdu *DecodedPDU) {
	// Class-1 outcomes must correlate to a pending transaction by
	// (procedureCode, transactionID) — O-RAN.WG3.E2AP §9.2.33. An
	// unknown or stale transaction ID is a logical error: log,
	// count and drop the PDU before it can drive the FSM or the
	// handlers. RIC-originated procedures (subscription, control)
	// correlate by RICRequestID in their own tables instead.
	if pdu.Present != PresentInitiatingMessage && !m.resolveOutcomeTx(pdu) {
		return
	}

	// Setup PDUs always feed the FSM first.
	m.fsm.Send(fsm.Event{Type: EvRxPDU, Data: map[string]any{"pdu": pdu}})

	// Then per-procedure handlers for everything else.
	switch pdu.ProcedureCode {
	case ProcRICSubscription:
		if err := m.handleSubscriptionRequest(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e2ap] %v", err)
		}
	case ProcRICSubscriptionDelete:
		if err := m.handleSubscriptionDelete(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e2ap] %v", err)
		}
	case ProcRICSubscriptionModification:
		if err := m.handleSubscriptionModification(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e2ap] %v", err)
		}
	case ProcRICControl:
		if err := m.handleControlRequest(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e2ap] %v", err)
		}
	case ProcReset:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleReset(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e2ap] %v", err)
			}
		} else {
			// Response to a node-originated Reset — correlation
			// already resolved above.
			m.log.Infof("[e2ap] Reset acknowledged by RIC")
		}
	case ProcRICServiceQuery:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleRICServiceQuery(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e2ap] %v", err)
			}
		}
	case ProcE2ConnectionUpdate:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleE2ConnectionUpdate(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e2ap] %v", err)
			}
		}
	case ProcErrorIndication:
		if err := m.HandleErrorIndication(pdu.Body); err != nil {
			m.log.Warnf("[e2ap] %v", err)
		}
	case ProcE2Setup:
		if pdu.Present == PresentUnsuccessfulOutcome {
			if err := m.HandleE2SetupFailure(pdu.Body); err != nil {
				m.log.Warnf("[e2ap] %v", err)
			}
		}
	case ProcE2Removal:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleE2RemovalRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e2ap] %v", err)
			}
		} else if pdu.Present == PresentSuccessfulOutcome {
			m.log.Infof("[e2ap] E2 Removal acknowledged by RIC")
		} else {
			m.log.Warnf("[e2ap] E2 Removal rejected by RIC")
		}
	case ProcRICServiceUpdate:
		if pdu.Present == PresentSuccessfulOutcome {
			m.log.Infof("[e2ap] RIC Service Update acknowledged")
		} else {
			m.log.Warnf("[e2ap] RIC Service Update rejected")
		}
	case ProcE2NodeConfigurationUpdate:
		if pdu.Present == PresentSuccessfulOutcome {
			m.log.Infof("[e2ap] E2 Node Configuration Update acknowledged")
		} else {
			m.log.Warnf("[e2ap] E2 Node Configuration Update rejected")
		}
	default:
		m.log.Warnf("[e2ap] stream=%d unhandled procedureCode=%d present=%d",
			streamID, pdu.ProcedureCode, pdu.Present)
	}
}

// ───── FSM effects ───────────────────────────────────────────────

func (m *Manager) onConnected() {
	m.mu.Lock()
	m.connected = true
	cbs := append([]func(){}, m.connectCBs...)
	m.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

func (m *Manager) onDisconnected() {
	m.mu.Lock()
	m.connected = false
	cbs := append([]func(){}, m.disconnectCBs...)
	m.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

var _ effects = (*Manager)(nil)

// ───── plumbing ───────────────────────────────────────────────────

type sctpLog struct{ Logger }

func (l sctpLog) Infof(f string, a ...any)  { l.Logger.Infof(f, a...) }
func (l sctpLog) Warnf(f string, a ...any)  { l.Logger.Warnf(f, a...) }
func (l sctpLog) Errorf(f string, a ...any) { l.Logger.Errorf(f, a...) }

// ErrNotConnected surfaces when callers try to send before E2 Setup
// completes.
var ErrNotConnected = errors.New("e2ap: E2 Setup not completed")
