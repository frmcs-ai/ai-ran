// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package e2ap is the O-CU-CP side of E2AP toward the Near-RT RIC.
// Mirrors odu/internal/e2ap in structure but advertises a CU-shape
// Global E2 Node ID and CU-relevant E2 Node Component (NGc).
//
// This package is intentionally smaller than the DU variant — CU-side
// service model handling (KPM cell counters, RC handover triggers)
// arrives in subsequent commits as the corresponding SM packages grow
// in. For now, the Manager performs E2 Setup, advertises configured
// RAN functions, and logs inbound subscription/control/indication PDUs.
//
// Local authorities are the version-pinned E2GAP, E2AP, and E2SM documents in
// specs/oran/wg3/e2. Clause labels describe implemented protocol coverage and
// do not by themselves certify complete E2 support.
// Runtime timings, capacities, stream counts, and identity width are explicit
// local/SMO configuration.
package e2ap

import (
	"context"
	"errors"
	"fmt"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// RANFunction is the CU's advertised slot in the E2 Setup
// RANfunctionsList. Mirrors odu/internal/e2ap.RANFunction.
type RANFunction struct {
	ID          *uint16 `yaml:"id"`
	OID         string  `yaml:"oid"`
	Description string  `yaml:"description"`
	Revision    *uint16 `yaml:"revision"`
	Definition  []byte  `yaml:"definition"`
}

// Values returns both configured wire values without treating omission as zero.
func (f RANFunction) Values() (uint16, uint16, bool) {
	if f.ID == nil || f.Revision == nil {
		return 0, 0, false
	}
	return *f.ID, *f.Revision, true
}

// Config is the slice of YAML the CU E2AP package needs.
type Config struct {
	Enable              bool                     `yaml:"enable"`
	RIC                 []string                 `yaml:"ric"`               // SCTP remote(s) for Near-RT RIC
	LocalAddr           string                   `yaml:"local_addr"`        // optional bind
	GlobalE2NodeID      string                   `yaml:"-"` // "<mccmnc>/<gnb-id>", from the O1 tree (config.ApplyO1Datastore)
	RANFunctions        []RANFunction            `yaml:"ran_functions"`
	GNBIDBits           *uint8                   `yaml:"-"` // gNBIdLength, from the O1 tree
	SCTPStreams         uint16                   `yaml:"sctp_streams"`
	SCTPPolicy          sctp.ClientRuntimePolicy `yaml:",inline"`
	ProcedureTimeout    time.Duration            `yaml:"procedure_timeout"`
	FSMQueueEntries     int                      `yaml:"fsm_queue_entries"`
	KPMIndicationPeriod time.Duration            `yaml:"kpm_indication_period"`
}

// Logger contract — same shape used elsewhere.

// Identity resolves the configured E2 node identity and explicit bit width.
func (c Config) Identity() (E2NodeIdentity, error) {
	if c.GNBIDBits == nil {
		return E2NodeIdentity{}, fmt.Errorf("e2ap: gnb_id_bits is required")
	}
	return parseE2NodeIdentity(c.GlobalE2NodeID, *c.GNBIDBits)
}

// Validate rejects incomplete E2 deployment policy before SCTP is created.
// Protocol behavior follows the local O-RAN corpus; timing, capacity,
// identity-width, and function-list values remain deployment policy.
func (c Config) Validate() error {
	var problems []error
	require := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Errorf(format, args...))
		}
	}
	require(c.Enable, "e2ap: disabled in config")
	require(len(c.RIC) > 0, "e2ap: no RIC SCTP endpoint configured")
	for i, endpoint := range c.RIC {
		require(strings.TrimSpace(endpoint) != "", "e2ap: ric[%d] is empty", i)
	}
	require(strings.TrimSpace(c.GlobalE2NodeID) != "", "e2ap: global_e2_node_id is required")
	require(c.GNBIDBits != nil, "e2ap: gnb_id_bits is required")
	if c.GNBIDBits != nil {
		if _, err := c.Identity(); err != nil {
			problems = append(problems, err)
		}
	}
	require(c.SCTPStreams > 0, "e2ap: sctp_streams must be greater than zero")
	if err := c.SCTPPolicy.Validate("e2ap"); err != nil {
		problems = append(problems, err)
	}
	require(c.ProcedureTimeout > 0, "e2ap: procedure_timeout must be greater than zero")
	require(c.FSMQueueEntries > 0, "e2ap: fsm_queue_entries must be greater than zero")
	require(c.KPMIndicationPeriod > 0, "e2ap: kpm_indication_period must be greater than zero")
	require(len(c.RANFunctions) > 0, "e2ap: ran_functions is required")
	ids := make(map[uint16]struct{}, len(c.RANFunctions))
	for i, fn := range c.RANFunctions {
		require(strings.TrimSpace(fn.OID) != "", "e2ap: ran_functions[%d].oid is required", i)
		id, _, ok := fn.Values()
		require(ok, "e2ap: ran_functions[%d].id and revision are required", i)
		if ok {
			if _, duplicate := ids[id]; duplicate {
				require(false, "e2ap: duplicate RAN function id %d", id)
			}
			ids[id] = struct{}{}
		}
	}
	return errors.Join(problems...)
}

type Logger = logpkg.Logger

// Manager supervises the E2 association toward the Near-RT RIC.
type Manager struct {
	cfg  Config
	log  Logger
	sctp *sctp.Client
	fsm  *fsm.Machine

	txCounter uint32
	fns       fnList

	smMu       sync.RWMutex
	smHandlers map[uint16]ServiceModelHandler

	mu            sync.Mutex
	connected     atomic.Bool
	connectCBs    []func()
	disconnectCBs []func()
}

// New constructs an unstarted Manager.
func New(cfg Config, log Logger) (*Manager, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{cfg: cfg, log: log}
	transport := cfg.SCTPPolicy.ClientConfig(sctp.Config{
		Name: "ocu-e2ap", LocalAddr: cfg.LocalAddr, Remote: cfg.RIC,
		PPID: PPID, Streams: cfg.SCTPStreams,
	})
	client, err := sctp.New(transport, sctpLog{log})
	if err != nil {
		return nil, err
	}
	m.sctp = client
	m.log = logpkg.WithScope(log, func() string {
		return fmt.Sprintf("E2-node global_id=%q peer_role=RIC %s", cfg.GlobalE2NodeID, client.Endpoints())
	})
	m.fsm = newFSM("ocu-e2ap", m, cfg.ProcedureTimeout, cfg.FSMQueueEntries)
	m.fns.set(cfg.RANFunctions)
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

// Connected reports whether E2 Setup has currently completed.
func (m *Manager) Connected() bool { return m.connected.Load() }

func (m *Manager) Start(ctx context.Context) error {
	m.fsm.Start()
	// EvSCTPUp must fire from the SCTP OnUp callback — not from the
	// run() goroutine — otherwise E2 Setup gets attempted before
	// the dial completes (the very first attempt fails silently,
	// no further EvSCTPUp arrives on reconnect, so E2 Setup never
	// reaches the RIC). See odu/internal/e2ap for the same wiring.
	m.sctp.OnUp(func() { m.fsm.Send(fsm.Event{Type: EvSCTPUp}) })
	m.sctp.OnDown(func(_ error) { m.fsm.Send(fsm.Event{Type: EvSCTPDown}) })
	m.sctp.Start(ctx)
	go m.run(ctx)
	return nil
}

func (m *Manager) Stop() {
	m.fsm.Stop()
	m.sctp.Close()
}

func (m *Manager) run(ctx context.Context) {
	// EvSCTPUp now fires from the OnUp callback wired in Start(),
	// not from here.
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
	m.fsm.Send(fsm.Event{Type: EvRxPDU, Data: map[string]any{"pdu": pdu}})

	switch pdu.ProcedureCode {
	case ProcRICSubscription:
		m.handleSubscriptionRequest(streamID, pdu.Body)
	case ProcRICSubscriptionDelete:
		m.handleSubscriptionDelete(streamID, pdu.Body)
	case ProcRICSubscriptionModification:
		m.handleSubscriptionModification(streamID, pdu.Body)
	case ProcRICControl:
		m.handleControlRequest(streamID, pdu.Body)
	case ProcRICServiceQuery:
		m.handleServiceQuery(streamID, pdu.Body)
	case ProcReset:
		if pdu.Present == PresentInitiatingMessage {
			m.handleReset(streamID, pdu.Body)
		}
	case ProcErrorIndication:
		m.log.Warnf("[e2ap] ErrorIndication stream=%d", streamID)
	case ProcE2Setup:
		// Setup Response / Failure is consumed by the FSM via the
		// EvRxPDU dispatched above. No-op here so the dispatcher
		// doesn't log a spurious "unhandled procedureCode=1"
		// warning every E2 Setup Response.
	case ProcE2Removal:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleE2RemovalRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e2ap] %v", err)
			}
		}
	default:
		m.log.Warnf("[e2ap] stream=%d unhandled procedureCode=%d present=%d",
			streamID, pdu.ProcedureCode, pdu.Present)
	}
}

// ───── effects ───────────────────────────────────────────────────

func (m *Manager) onConnected() {
	m.connected.Store(true)
	m.mu.Lock()
	cbs := append([]func(){}, m.connectCBs...)
	m.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

func (m *Manager) onDisconnected() {
	m.connected.Store(false)
	m.mu.Lock()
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

var ErrNotConnected = errors.New("e2ap: E2 Setup not completed")
