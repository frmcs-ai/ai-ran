// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// Role distinguishes which side of the E1 association this manager
// runs. CU-CP dials one or more CU-UPs and originates the GNBCUCPE1
// Setup; CU-UP dials its peer CU-CP and originates GNBCUUPE1Setup.
type Role uint8

const (
	RoleCUCP Role = iota
	RoleCUUP
)

// Config — YAML slice for E1AP. Role chooses CU-CP vs CU-UP semantics.
type Config struct {
	Enable               bool                     `yaml:"enable"`
	Role                 Role                     `yaml:"role"`   // 0=cu-cp, 1=cu-up
	CUUPs                []string                 `yaml:"cu_ups"` // CU-CP: SCTP remotes
	CUCP                 []string                 `yaml:"cu_cp"`  // CU-UP: SCTP remote (single endpoint)
	LocalAddr            string                   `yaml:"local_addr"`
	// Identities and E1 Setup content are O1 configuration
	// (config.ApplyO1Datastore): GNBCUCPName is the GNBCUCPFunction
	// gNBCUName; GNBCUUPID the GNBCUUPFunction gNBCUUPId; GNBCUUPName and
	// CNSupport the vendor-mmt-ocu-extension mmtE1SetupPolicy container.
	GNBCUCPName          string                   `yaml:"-"` // CU-CP role
	GNBCUUPID            uint64                   `yaml:"-"` // CU-UP role (mandatory in setup)
	GNBCUUPName          string                   `yaml:"-"` // CU-UP role
	CNSupport            string                   `yaml:"-"` // CU-UP role: epc, 5gc, or both
	SCTPStreams          uint16                   `yaml:"sctp_streams"`
	SCTPPolicy           sctp.ClientRuntimePolicy `yaml:",inline"`
	SetupResponseTimeout time.Duration            `yaml:"setup_response_timeout"`
	FSMQueueEntries      int                      `yaml:"fsm_queue_entries"`
	BearerTimers         BearerTimerConfig        `yaml:"bearer_timers"`
}

type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
	Debugf(format string, args ...any)
	With(kv ...any) logpkg.Logger
}

// Manager supervises one E1AP association toward a CU-UP.
//
// Two transport modes live behind one Manager:
//
//   - RoleCUUP — dials the peer CU-CP (sctp.Client). Originates
//     GNB-CU-UP E1 Setup Request.
//   - RoleCUCP — listens for CU-UP connections (sctp.Server) per
//     TS 37.483 §8.2.3.1 ("If the gNB-CU-UP initiates the first
//     TNL association, it shall also initiate the gNB-CU-UP E1
//     Setup procedure"). Passive: waits for the inbound setup
//     request and responds. Multiple CU-UPs are supported: each is
//     registered in the cuups table against the actual association
//     that carried its E1 Setup, bearers are keyed by owning CU-UP
//     (RemoveByCUUP on drop), and SendBearerContext*Via targets a
//     specific peer. Every server-side request and reply carries an
//     explicit association identity.
//
// All outbound sends go through m.send() which routes to the
// right transport so the rest of the package stays oblivious.
type Manager struct {
	cfg  Config
	log  Logger
	sctp *sctp.Client // RoleCUUP only
	srv  *sctp.Server // RoleCUCP only
	fsm  *fsm.Machine

	bearers   *BearerTable
	cuups     *CUUPTable // CU-CP: connected CU-UP peers by assoc
	cuup      CUUPHandler
	txCounter uint32

	usageMu sync.RWMutex
	usage   DataUsageReportConsumer

	mu        sync.Mutex
	connected bool

	// Per-bearer FSM table. Timer/queue policy comes from cfg.
	bearerFSMMu  sync.Mutex
	bearerFSMs   map[UEID]*fsm.Machine
	bearerTimers BearerTimerConfig

	// Release callback for upper-layer cleanup (URLLC PDCP
	// duplication policy, orchestrator UERecord). See
	// OnBearerReleased.
	releaseMu sync.Mutex
	releaseCB func(UEID)

	// Per-Manager connect/disconnect callbacks fired from E1
	// Setup completion / association drop. Guarded by m.mu.
	connectCBs    []func()
	disconnectCBs []func()

	// dlDataNotifyCB fires on §8.3.7 DL Data Notification to trigger
	// RAN paging. Guarded by m.mu.
	dlDataNotifyCB func(cucpUEID uint64, nSessions int)

	// bearerSetupCB fires when BearerContextSetupResponse delivers
	// the CU-UP's per-DRB F1-U UL tunnels (§9.3.3.2) — the E1→F1
	// DRB-setup handoff. Guarded by m.mu.
	bearerSetupCB        func(cucp UEID, tunnels []F1UTunnel)
	bearerModificationCB func(cucp UEID)

	// counterCheckCB fires on §8.3.9 gNB-CU-UP Counter Check with
	// the live per-DRB PDCP COUNTs. Guarded by m.mu.
	counterCheckCB func(cucp UEID, drbs []DRBCount)

	// FSM error observer — bumped on per-bearer ERROR transitions.
	fsmErrMu  sync.Mutex
	fsmErrObs func()
}

// Bearers exposes the bearer-context table for observability.
func (m *Manager) Bearers() *BearerTable { return m.bearers }

func New(cfg Config, log Logger) (*Manager, error) {
	if !cfg.Enable {
		return nil, fmt.Errorf("e1ap: disabled in config")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{cfg: cfg, log: log, bearers: newBearerTable(), cuups: newCUUPTable(), bearerFSMs: make(map[UEID]*fsm.Machine), bearerTimers: cfg.BearerTimers}
	switch cfg.Role {
	case RoleCUCP:
		transport := cfg.SCTPPolicy.ServerRuntimePolicy.ServerConfig(sctp.ServerConfig{
			Name: "e1ap-cucp", BindAddr: cfg.LocalAddr, PPID: PPID, Streams: cfg.SCTPStreams,
		})
		srv, err := sctp.NewServer(transport, sctpLog{log})
		if err != nil {
			return nil, err
		}
		m.srv = srv
		m.log = logpkg.WithScope(log, func() string {
			return fmt.Sprintf("CU-CP node=%q E1_listener=%q peer_role=CU-UP", cfg.GNBCUCPName, cfg.LocalAddr)
		})
	case RoleCUUP:
		transport := cfg.SCTPPolicy.ClientConfig(sctp.Config{Name: "e1ap-cuup", LocalAddr: cfg.LocalAddr, Remote: cfg.CUCP, PPID: PPID, Streams: cfg.SCTPStreams})
		client, err := sctp.New(transport, sctpLog{log})
		if err != nil {
			return nil, err
		}
		m.sctp = client
		m.log = logpkg.WithScope(log, func() string {
			return fmt.Sprintf("CU-UP node=%q gnb_cuup_id=%d peer_role=CU-CP %s", cfg.GNBCUUPName, cfg.GNBCUUPID, client.Endpoints())
		})
	}
	m.fsm = newFSM(roleName(cfg.Role), m, cfg.SetupResponseTimeout, cfg.FSMQueueEntries)
	return m, nil
}

// Validate rejects incomplete enabled E1AP deployment policy.
func (cfg Config) Validate() error {
	if !cfg.Enable {
		return nil
	}
	if cfg.SCTPStreams == 0 || cfg.SetupResponseTimeout <= 0 || cfg.FSMQueueEntries <= 0 {
		return fmt.Errorf("e1ap: SCTP streams, setup timeout, and FSM queue must be positive")
	}
	if err := cfg.BearerTimers.Validate(); err != nil {
		return fmt.Errorf("e1ap: bearer timers: %w", err)
	}
	switch cfg.Role {
	case RoleCUCP:
		if cfg.LocalAddr == "" {
			return fmt.Errorf("e1ap: cu-cp role requires local_addr (bind)")
		}
		if err := cfg.SCTPPolicy.ServerRuntimePolicy.Validate("e1ap"); err != nil {
			return err
		}
	case RoleCUUP:
		if len(cfg.CUCP) == 0 {
			return fmt.Errorf("e1ap: cu-up role requires cu_cp")
		}
		if cfg.GNBCUUPID == 0 {
			return fmt.Errorf("e1ap: cu-up role requires non-zero gnb_cuup_id")
		}
		if _, err := parseCNSupport(cfg.CNSupport); err != nil {
			return err
		}
		if err := cfg.SCTPPolicy.Validate("e1ap"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("e1ap: unknown role %d", cfg.Role)
	}
	return nil
}

// parseCNSupport maps explicit deployment policy onto the checked-in local
// ASN.1 source codecs/api/asn1/e1ap/E1AP-IEs.asn, whose exact declaration is:
// "CNSupport ::= ENUMERATED { c-epc, c-5gc, both, ... }".
func parseCNSupport(value string) (e1apgen.CNSupport, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "epc":
		return e1apgen.CNSupport_CEpc, nil
	case "5gc":
		return e1apgen.CNSupport_C5gc, nil
	case "both":
		return e1apgen.CNSupport_Both, nil
	default:
		return 0, fmt.Errorf("e1ap: cn_support must be one of epc, 5gc, both")
	}
}

func roleName(r Role) string {
	if r == RoleCUCP {
		return "e1ap-cucp"
	}
	return "e1ap-cuup"
}

// send routes an outbound frame over the CU-UP client's configured
// association. CU-CP callers must use sendTo with an explicit peer.
func (m *Manager) send(streamID uint16, payload []byte) error {
	return m.sendTo(0, streamID, payload)
}

// sendTo routes to a specific CU-UP association in the CU-CP role.
// A zero server association is rejected; implicit peer selection is
// never permitted. The CU-UP client has one configured association.
func (m *Manager) sendTo(assoc sctp.AssocID, streamID uint16, payload []byte) error {
	if m.cfg.Role == RoleCUCP {
		if assoc == 0 {
			return fmt.Errorf("e1ap: CU-CP send requires an explicit CU-UP association")
		}
		if m.srv == nil {
			return fmt.Errorf("e1ap: CU-CP server transport is not initialized")
		}
		err := m.srv.SendTo(assoc, streamID, payload)
		m.tracePDU("queued", assoc, streamID, payload, err)
		return err
	}
	if m.sctp == nil {
		return fmt.Errorf("e1ap: CU-UP client transport is not initialized")
	}
	err := m.sctp.Send(streamID, payload)
	m.tracePDU("queued", assoc, streamID, payload, err)
	return err
}

// replyTo binds a server-side response to the association that carried
// the request. In the CU-UP role the configured client association is
// the only possible peer.
func (m *Manager) replyTo(assoc sctp.AssocID, streamID uint16, payload []byte) error {
	if m.cfg.Role == RoleCUCP {
		return m.sendTo(assoc, streamID, payload)
	}
	return m.send(streamID, payload)
}

// sendToCUUP selects only a registered CU-UP. With more than one peer,
// callers must use a sender that accepts an explicit CU-UP ID.
func (m *Manager) sendToCUUP(cuupID uint64, streamID uint16, payload []byte) error {
	target, err := m.pickSetupTarget(cuupID)
	if err != nil {
		return err
	}
	return m.sendTo(target, streamID, payload)
}

// pickSetupTarget selects the CU-UP association a new bearer context
// should be set up on. cuupID==0 auto-selects the sole connected
// CU-UP; with several connected the caller must name one (via the
// *Via senders) rather than have the bearer land on the last speaker.
func (m *Manager) pickSetupTarget(cuupID uint64) (sctp.AssocID, error) {
	if m.cfg.Role != RoleCUCP {
		return 0, nil // client send
	}
	if m.cuups == nil {
		return 0, fmt.Errorf("e1ap: CU-UP registry is not initialized")
	}
	if cuupID != 0 {
		if cu := m.cuups.FindByID(cuupID); cu != nil {
			return cu.Assoc, nil
		}
		return 0, fmt.Errorf("e1ap: no CU-UP with id %d connected", cuupID)
	}
	if cu, ok := m.cuups.Sole(); ok {
		return cu.Assoc, nil
	}
	if n := m.cuups.Count(); n > 1 {
		return 0, fmt.Errorf("e1ap: %d CU-UPs connected — specify a target via SendBearerContext*Via", n)
	}
	return 0, fmt.Errorf("e1ap: no registered CU-UP available")
}

func (m *Manager) Start(ctx context.Context) error {
	m.fsm.Start()
	if m.cfg.Role == RoleCUCP {
		// Server mode: OnUp(assoc) records the new peer + lets the
		// FSM observe SCTPUp. The CU-CP is passive — the FSM stays
		// in StateDown until the CU-UP's Setup Request arrives via
		// dispatch, which marks connected via onConnected().
		m.srv.OnUp(func(a sctp.AssocID) {
			m.fsm.Send(fsm.Event{Type: EvSCTPUp})
		})
		m.srv.OnDrop(func(a sctp.AssocID) {
			// Tear down only the bearers owned by the CU-UP that
			// left; peers on other associations keep serving.
			if cu := m.cuups.Drop(a); cu != nil {
				for _, cucp := range m.bearers.RemoveByCUUP(a) {
					m.bearerFSM(cucp).Send(fsm.Event{Type: EvE1AssocLost})
				}
				m.log.Infof("[e1ap] CU-UP assoc=%d id=%d dropped; %d CU-UP(s) remain",
					a, cu.ID, m.cuups.Count())
			}
			// The application-level association is down only when the
			// last CU-UP has gone.
			if m.cuups.Count() == 0 {
				m.fsm.Send(fsm.Event{Type: EvSCTPDown})
			}
		})
		if err := m.srv.Start(ctx); err != nil {
			return err
		}
		go m.run(ctx)
		return nil
	}
	// Client mode. EvSCTPUp must fire from OnUp — see e2ap race
	// fix for context.
	m.sctp.OnUp(func() { m.fsm.Send(fsm.Event{Type: EvSCTPUp}) })
	m.sctp.OnDown(func(_ error) {
		m.fsm.Send(fsm.Event{Type: EvSCTPDown})
		m.dropBearersOnAssocLoss()
	})
	m.sctp.Start(ctx)
	go m.run(ctx)
	return nil
}

func (m *Manager) Stop() {
	m.fsm.Stop()
	if m.cfg.Role == RoleCUCP {
		m.srv.Close()
		return
	}
	m.sctp.Close()
}

func (m *Manager) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connected
}

// ConnectedCUUPCount reports how many CU-UP peers have completed the
// GNBCUUPE1Setup procedure. It intentionally does not expose the mutable
// peer table to callers that only need operational state.
func (m *Manager) ConnectedCUUPCount() int {
	if m.cuups == nil {
		return 0
	}
	return m.cuups.Count()
}

func (m *Manager) run(ctx context.Context) {
	// EvSCTPUp now fires from the OnUp callback wired in Start().
	// Server and client surface frames as different channel types,
	// so we have two near-identical loops.
	if m.cfg.Role == RoleCUCP {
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
					m.log.Warnf("[e1ap] decode: %v", err)
					continue
				}
				m.tracePDU("received", af.Assoc, af.Frame.StreamID, af.Frame.Payload, nil)
				m.fsm.Send(fsm.Event{Type: EvRxPDU, Data: map[string]any{"pdu": pdu}})
				m.dispatch(af.Assoc, af.Frame.StreamID, pdu)
			}
		}
	}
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
				m.log.Warnf("[e1ap] decode: %v", err)
				continue
			}
			m.tracePDU("received", 0, f.StreamID, f.Payload, nil)
			m.fsm.Send(fsm.Event{Type: EvRxPDU, Data: map[string]any{"pdu": pdu}})
			m.dispatch(0, f.StreamID, pdu)
		}
	}
}

// dispatch routes inbound non-Setup PDUs to per-procedure handlers.
// The Bearer Context procedures are direction-asymmetric: CU-CP sees
// the Response/Failure side, CU-UP sees the Request/Command side.
func (m *Manager) dispatch(assoc sctp.AssocID, streamID uint16, pdu *DecodedPDU) {
	switch pdu.ProcedureCode {
	case ProcBearerContextSetup:
		switch pdu.Present {
		case PresentInitiatingMessage:
			if m.cfg.Role == RoleCUUP {
				m.handleBearerContextSetupRequest(streamID, pdu.Body)
			}
		case PresentSuccessfulOutcome:
			m.handleBearerContextSetupResponse(streamID, pdu.Body)
		case PresentUnsuccessfulOutcome:
			m.handleBearerContextSetupFailure(streamID, pdu.Body)
		}
	case ProcBearerContextModification:
		switch pdu.Present {
		case PresentInitiatingMessage:
			if m.cfg.Role == RoleCUUP {
				m.handleBearerContextModificationRequest(streamID, pdu.Body)
			}
		case PresentSuccessfulOutcome:
			m.handleBearerContextModificationResponse(streamID, pdu.Body)
		case PresentUnsuccessfulOutcome:
			m.handleBearerContextModificationFailure(streamID, pdu.Body)
		}
	case ProcBearerContextRelease:
		switch pdu.Present {
		case PresentInitiatingMessage:
			if m.cfg.Role == RoleCUUP {
				m.handleBearerContextReleaseCommand(streamID, pdu.Body)
			}
		case PresentSuccessfulOutcome:
			m.handleBearerContextReleaseComplete(streamID, pdu.Body)
		}
	case ProcBearerContextReleaseReq:
		m.handleBearerContextReleaseRequest(streamID, pdu.Body)
	case ProcBearerInactivityNotify:
		m.log.Infof("[e1ap] Bearer Context Inactivity Notification stream=%d", streamID)
	case ProcReset:
		switch pdu.Present {
		case PresentInitiatingMessage:
			m.handleReset(assoc, streamID, pdu.Body)
		case PresentSuccessfulOutcome:
			m.log.Infof("[e1ap] Reset Acknowledge stream=%d", streamID)
		}
	case ProcGNBCUCPE1Setup:
		if pdu.Present == PresentInitiatingMessage && m.cfg.Role == RoleCUUP {
			m.handleGNBCUCPE1SetupRequest(streamID, pdu.Body)
		}
	case ProcGNBCUUPE1Setup:
		if pdu.Present == PresentInitiatingMessage && m.cfg.Role == RoleCUCP {
			m.handleGNBCUUPE1SetupRequest(assoc, streamID, pdu.Body)
		}
	case ProcGNBCUCPConfigurationUpdate:
		switch pdu.Present {
		case PresentInitiatingMessage:
			if m.cfg.Role == RoleCUUP {
				m.handleGNBCUCPConfigurationUpdate(streamID, pdu.Body)
			}
		case PresentSuccessfulOutcome:
			m.log.Infof("[e1ap] CU-CP Configuration Update Acknowledge stream=%d", streamID)
		}
	case ProcGNBCUUPConfigurationUpdate:
		switch pdu.Present {
		case PresentInitiatingMessage:
			if m.cfg.Role == RoleCUCP {
				m.handleGNBCUUPConfigurationUpdate(assoc, streamID, pdu.Body)
			}
		case PresentSuccessfulOutcome:
			m.log.Infof("[e1ap] CU-UP Configuration Update Acknowledge stream=%d", streamID)
		}
	case ProcDataUsageReport:
		m.handleDataUsageReport(streamID, pdu.Body)
	case ProcGNBCUUPStatusIndication:
		m.handleStatusIndication(streamID, pdu.Body)
	case ProcErrorIndication:
		m.log.Warnf("[e1ap] ErrorIndication stream=%d", streamID)
	case ProcBearerContextModificationRequired:
		if err := m.HandleBearerContextModificationRequired(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e1ap] %v", err)
		}
	case ProcGNBCUUPCounterCheck:
		if pdu.Present == PresentInitiatingMessage && m.cfg.Role == RoleCUCP {
			m.handleGNBCUUPCounterCheckRequest(streamID, pdu.Body)
		}
	case ProcDLDataNotification:
		if err := m.HandleDLDataNotification(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e1ap] %v", err)
		}
	case ProcULDataNotification:
		if err := m.HandleULDataNotification(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e1ap] %v", err)
		}
	case ProcMRDCDataUsageReport:
		if err := m.HandleMRDCDataUsageReport(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e1ap] %v", err)
		}
	case ProcCellTrafficTrace:
		if err := m.HandleCellTrafficTrace(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e1ap] %v", err)
		}
	case ProcResourceStatusReporting:
		if err := m.HandleResourceStatusUpdate(streamID, pdu.Body); err != nil {
			m.log.Warnf("[e1ap] %v", err)
		}
	case ProcIABUPTNLAddressUpdate:
		if pdu.Present == PresentInitiatingMessage && m.cfg.Role == RoleCUUP {
			if err := m.HandleIABUPTNLAddressUpdate(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e1ap] %v", err)
			}
		}
	case ProcIABPSKNotification:
		if m.cfg.Role == RoleCUCP {
			if err := m.HandleIABPSKNotification(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e1ap] %v", err)
			}
		}
	case ProcBCBearerContextSetup:
		if pdu.Present == PresentInitiatingMessage && m.cfg.Role == RoleCUUP {
			if err := m.HandleBCBearerContextSetupRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e1ap] %v", err)
			}
		}
	case ProcBCBearerContextModification:
		if pdu.Present == PresentInitiatingMessage && m.cfg.Role == RoleCUUP {
			if err := m.HandleBCBearerContextModificationRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e1ap] %v", err)
			}
		}
	case ProcBCBearerContextModificationReq:
		if pdu.Present == PresentInitiatingMessage && m.cfg.Role == RoleCUCP {
			if err := m.HandleBCBearerContextModificationRequired(assoc, streamID, pdu.Body); err != nil {
				m.log.Warnf("[e1ap] %v", err)
			}
		}
	case ProcBCBearerContextRelease:
		if pdu.Present == PresentInitiatingMessage && m.cfg.Role == RoleCUUP {
			if err := m.HandleBCBearerContextReleaseCommand(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e1ap] %v", err)
			}
		}
	case ProcBCBearerContextReleaseRequest:
		if m.cfg.Role == RoleCUCP {
			if err := m.HandleBCBearerContextReleaseRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[e1ap] %v", err)
			}
		}
	default:
		m.log.Warnf("[e1ap] stream=%d unhandled procedureCode=%d present=%d",
			streamID, pdu.ProcedureCode, pdu.Present)
	}
}

// sendE1SetupRequest originates the role-appropriate setup PDU.
// FSM wires this as the EvSCTPUp effect; the package keeps a single
// effect for both roles.
//
// Per TS 37.483 §8.2.3.1 the CU-UP initiates the E1 association —
// the CU-CP just receives the inbound setup request and responds
// (the dispatch path picks that up via ProcGNBCUUPE1Setup). So for
// the CU-CP role this is a deliberate no-op; onConnected fires
// from the inbound-setup handler instead. The optional CU-CP-
// initiated GNB-CU-CP E1 Setup procedure (TS 37.483 §8.2.4) is a
// separate reconfiguration message, not part of the initial
// association.
func (m *Manager) sendE1SetupRequest() error {
	if m.cfg.Role == RoleCUCP {
		return nil
	}
	return m.sendGNBCUUPE1SetupRequest()
}

func (m *Manager) sendGNBCUCPE1SetupRequest() error {
	txID := e1apgen.TransactionID(atomic.AddUint32(&m.txCounter, 1) % 256)
	req := &e1apgen.GNBCUCPE1SetupRequest{}
	req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.GNBCUCPE1SetupRequestIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdTransactionID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.GNBCUCPE1SetupRequestIEsValue{
			Present:       e1apgen.GNBCUCPE1SetupRequestIEsValuePresentTransactionID,
			TransactionID: &txID,
		},
	})
	if m.cfg.GNBCUCPName != "" {
		n := e1apgen.GNBCUCPName(m.cfg.GNBCUCPName)
		req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.GNBCUCPE1SetupRequestIEsEntry{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPName),
			Criticality: e1apgen.Criticality(CriticalityIgnore),
			Value: e1apgen.GNBCUCPE1SetupRequestIEsValue{
				Present:     e1apgen.GNBCUCPE1SetupRequestIEsValuePresentGNBCUCPName,
				GNBCUCPName: &n,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcGNBCUCPE1Setup, CriticalityReject, req)
	if err != nil {
		return err
	}
	return m.sendToCUUP(0, 0, enc)
}

func (m *Manager) sendGNBCUUPE1SetupRequest() error {
	txID := e1apgen.TransactionID(atomic.AddUint32(&m.txCounter, 1) % 256)
	req := &e1apgen.GNBCUUPE1SetupRequest{}
	req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.GNBCUUPE1SetupRequestIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdTransactionID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.GNBCUUPE1SetupRequestIEsValue{
			Present:       e1apgen.GNBCUUPE1SetupRequestIEsValuePresentTransactionID,
			TransactionID: &txID,
		},
	})
	upID := e1apgen.GNBCUUPID(int64(m.cfg.GNBCUUPID))
	req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.GNBCUUPE1SetupRequestIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.GNBCUUPE1SetupRequestIEsValue{
			Present:   e1apgen.GNBCUUPE1SetupRequestIEsValuePresentGNBCUUPID,
			GNBCUUPID: &upID,
		},
	})
	if m.cfg.GNBCUUPName != "" {
		n := e1apgen.GNBCUUPName(m.cfg.GNBCUUPName)
		req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.GNBCUUPE1SetupRequestIEsEntry{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPName),
			Criticality: e1apgen.Criticality(CriticalityIgnore),
			Value: e1apgen.GNBCUUPE1SetupRequestIEsValue{
				Present:     e1apgen.GNBCUUPE1SetupRequestIEsValuePresentGNBCUUPName,
				GNBCUUPName: &n,
			},
		})
	}
	cn, err := parseCNSupport(m.cfg.CNSupport)
	if err != nil {
		return err
	}
	req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.GNBCUUPE1SetupRequestIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdCNSupport),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.GNBCUUPE1SetupRequestIEsValue{
			Present:   e1apgen.GNBCUUPE1SetupRequestIEsValuePresentCNSupport,
			CNSupport: &cn,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcGNBCUUPE1Setup, CriticalityReject, req)
	if err != nil {
		return err
	}
	err = m.send(0, enc)
	if err != nil {
		m.log.Warnf("GNBCUUPE1SetupRequest TX queue rejected from=CU-UP to=CU-CP transaction_id=%d gnb_cuup_id=%d cause=%v", txID, m.cfg.GNBCUUPID, err)
		return err
	}
	logpkg.Module(m.log, "e1ap.setup").Infof("GNBCUUPE1SetupRequest TX queued from=CU-UP to=CU-CP transaction_id=%d gnb_cuup_id=%d node_name=%q cn_support=%s stream=0 wire_bytes=%d response_guard=%s next=await-E1-Setup-outcome", txID, m.cfg.GNBCUUPID, m.cfg.GNBCUUPName, cn.String(), len(enc), m.cfg.SetupResponseTimeout)
	return nil
}

func (m *Manager) onConnected() {
	m.mu.Lock()
	m.connected = true
	cbs := append([]func(){}, m.connectCBs...)
	m.mu.Unlock()
	logpkg.Module(m.log, "e1ap.setup").Infof("E1 Setup accepted local_role=%s state=connected next=bearer-procedures-enabled", m.cfg.Role)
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

// OnConnected / OnDown register callbacks fired on the
// corresponding E1AP setup completion / association drop. Safe to
// call before Start.
func (m *Manager) OnConnected(fn func()) {
	m.mu.Lock()
	m.connectCBs = append(m.connectCBs, fn)
	m.mu.Unlock()
}
func (m *Manager) OnDown(fn func()) {
	m.mu.Lock()
	m.disconnectCBs = append(m.disconnectCBs, fn)
	m.mu.Unlock()
}

// OnDLDataNotification registers a callback fired when the CU-UP
// reports DL data for an idle UE (§8.3.7). The CU-CP uses this to
// trigger RAN paging. cucpUEID is the CU-CP UE E1AP ID; nSessions is
// the number of PDU sessions with pending DL data. Safe to call
// before Start.
func (m *Manager) OnDLDataNotification(fn func(cucpUEID uint64, nSessions int)) {
	m.mu.Lock()
	m.dlDataNotifyCB = fn
	m.mu.Unlock()
}

var _ effects = (*Manager)(nil)

type sctpLog struct{ Logger }

func (l sctpLog) Infof(f string, a ...any)  { l.Logger.Infof(f, a...) }
func (l sctpLog) Warnf(f string, a ...any)  { l.Logger.Warnf(f, a...) }
func (l sctpLog) Errorf(f string, a ...any) { l.Logger.Errorf(f, a...) }

var ErrNotConnected = errors.New("e1ap: E1 Setup not completed")
