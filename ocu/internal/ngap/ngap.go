// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
)

// Config is the YAML slice the NGAP package needs.
type Config struct {
	Enable      bool      `yaml:"enable"`
	AMFs        []string  `yaml:"amfs"`          // SCTP remotes (one per AMF)
	LocalAddr   string    `yaml:"local_addr"`    // optional bind
	// GlobalGNBID ("<mccmnc>/<gnb-id>/<bit-length>"), NodeName, TALs and
	// PagingDRX are O1 configuration: the GNBCUCPFunction attributes and
	// the vendor-mmt-ocu-extension mmtNgSetupPolicy container
	// (config.ApplyO1Datastore).
	GlobalGNBID string    `yaml:"-"`
	NodeName    string    `yaml:"-"`
	TALs        []TAEntry `yaml:"-"` // supported TA list
	PagingDRX   *int64    `yaml:"-"` // 0=v32, 1=v64, 2=v128, 3=v256
	SCTPStreams uint16    `yaml:"sctp_streams"`
	// NonUEStreamID is deployment-selected from the negotiated stream set.
	// TS 38.412 v19.0.0 clause 7 requires separate stream pairs for non-UE
	// and UE-associated signalling; it does not assign a numeric stream ID.
	NonUEStreamID        *uint16                  `yaml:"non_ue_stream_id"`
	SCTPPolicy           sctp.ClientRuntimePolicy `yaml:",inline"`
	SetupResponseTimeout time.Duration            `yaml:"setup_response_timeout"`
	FSMQueueEntries      int                      `yaml:"fsm_queue_entries"`
	UETimers             UeTimerConfig            `yaml:"ue_timers"`
}

// Logger is the minimal interface (mirrors odu packages).
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
	Debugf(format string, args ...any)
	With(kv ...any) logpkg.Logger
}

// Manager supervises one NGAP association toward the AMF.
//
// Per-UE procedure state (Initial Context Setup §8.3.1, Release
// §8.3.3, Modification §8.3.4 per TS 38.413) lives in libs/fsm
// Machines — one per UE, keyed by RAN-UE-NGAP-ID. The Manager
// implements UeEffects so the FSM can fire bookkeeping callbacks
// (onUeReleased removes the UE; onUeError surfaces guard-timer
// expiry). PDU encoding + sctp send happen in the existing
// methods; after a successful send the Manager posts the
// corresponding Ev* event to drive the FSM.
type Manager struct {
	cfg  Config
	log  Logger
	sctp *sctp.Client
	fsm  *fsm.Machine

	ues  *UETable
	orch Orchestrator

	mu            sync.RWMutex
	connected     bool
	connectCBs    []func()
	disconnectCBs []func()
	overloadOn    bool // last-known AMF overload state (§9.2.6.14/15)

	// Mobility observers (mobility.go): HO-preparation and
	// path-switch outcomes surfaced to the orchestrator.
	hoResultCB   func(HandoverResult)
	pathSwitchCB func(PathSwitchResult)

	// Per-UE FSM table. fsmMu guards fsms; timer/queue policy comes from cfg.
	fsmMu     sync.Mutex
	fsms      map[uint64]*fsm.Machine
	fsmTimers UeTimerConfig

	// FSM error observer — bumped on per-UE ERROR transitions.
	fsmErrMu        sync.Mutex
	fsmErrObs       func()
	ueStreamCounter uint32
}

// UEs exposes the NG UE catalogue.
func (m *Manager) UEs() *UETable { return m.ues }

func New(cfg Config, log Logger) (*Manager, error) {
	if !cfg.Enable {
		return nil, fmt.Errorf("ngap: disabled in config")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{cfg: cfg, log: log, ues: newUETable(), fsms: make(map[uint64]*fsm.Machine), fsmTimers: cfg.UETimers}
	transport := cfg.SCTPPolicy.ClientConfig(sctp.Config{
		Name: "ngap", LocalAddr: cfg.LocalAddr, Remote: cfg.AMFs,
		PPID: PPID, Streams: cfg.SCTPStreams,
	})
	client, err := sctp.New(transport, sctpLog{log})
	if err != nil {
		return nil, err
	}
	m.sctp = client
	m.log = logpkg.WithScope(log, func() string {
		return fmt.Sprintf("CU-CP node=%q gnb=%q peer_role=AMF %s", cfg.NodeName, cfg.GlobalGNBID, client.Endpoints())
	})
	m.fsm = newFSM("ngap", m, cfg.SetupResponseTimeout, cfg.FSMQueueEntries)
	return m, nil
}

// Validate rejects incomplete enabled NGAP deployment policy.
func (cfg Config) Validate() error {
	if !cfg.Enable {
		return nil
	}
	if len(cfg.AMFs) == 0 {
		return fmt.Errorf("ngap: no AMF SCTP endpoint configured")
	}
	if err := cfg.SCTPPolicy.Validate("ngap"); err != nil {
		return err
	}
	if cfg.SCTPStreams < 2 || cfg.SetupResponseTimeout <= 0 || cfg.FSMQueueEntries <= 0 {
		return fmt.Errorf("ngap: sctp_streams must provide separate non-UE and UE stream pairs per local TS 38.412 v19.0.0 clause 7; setup timeout and FSM queue must be positive")
	}
	if cfg.NonUEStreamID == nil || *cfg.NonUEStreamID >= cfg.SCTPStreams {
		return fmt.Errorf("ngap: non_ue_stream_id is required and must be less than sctp_streams")
	}
	if cfg.PagingDRX == nil || *cfg.PagingDRX < 0 || *cfg.PagingDRX > 3 {
		return fmt.Errorf("ngap: paging_drx is required and must be 0..3 per local TS 38.413 v19.3.0 clauses 9.2.6.1 and 9.3.1.90")
	}
	if cfg.GlobalGNBID == "" || len(cfg.TALs) == 0 {
		return fmt.Errorf("ngap: global_gnb_id and at least one supported tracking area are required for NG Setup per local TS 38.413 v19.3.0 clauses 9.2.6.1 and 9.3.4.13")
	}
	for taIndex, ta := range cfg.TALs {
		if len(ta.Slice) == 0 {
			return fmt.Errorf("ngap: tas[%d] must advertise at least one S-NSSAI", taIndex)
		}
		for sliceIndex, snssai := range ta.Slice {
			if snssai.SST == 0 {
				return fmt.Errorf("ngap: tas[%d].slices[%d].sst must be non-zero", taIndex, sliceIndex)
			}
			if snssai.SD != nil && *snssai.SD == [3]byte{0xff, 0xff, 0xff} {
				return fmt.Errorf("ngap: tas[%d].slices[%d].sd must be omitted instead of reserved FFFFFF per local TS 23.003 v19.7.0 clause 28.4.2", taIndex, sliceIndex)
			}
			var sd uint32
			if snssai.SD != nil {
				sd = uint32(snssai.SD[0])<<16 | uint32(snssai.SD[1])<<8 | uint32(snssai.SD[2])
			}
			if err := (slicepkg.Key{SST: snssai.SST, SD: sd, SDPresent: snssai.SD != nil}).Validate(); err != nil {
				return fmt.Errorf("ngap: tas[%d].slices[%d]: %w", taIndex, sliceIndex, err)
			}
		}
	}
	if err := cfg.UETimers.Validate(); err != nil {
		return fmt.Errorf("ngap: UE timers: %w", err)
	}
	return nil
}

func (m *Manager) nonUEStream() uint16 { return *m.cfg.NonUEStreamID }

func (m *Manager) sendUEForRAN(ran uint64, payload []byte) error {
	ctx := m.ues.GetByRAN(ran)
	if ctx == nil {
		return fmt.Errorf("ngap: no UE-associated SCTP binding for RAN UE NGAP ID %d", ran)
	}
	if ctx.StreamID == m.nonUEStream() {
		return fmt.Errorf("ngap: RAN UE NGAP ID %d is bound to configured non-UE stream %d", ran, ctx.StreamID)
	}
	return m.sendLogged(ctx.StreamID, payload)
}

// allocateUEStream selects only from the configured UE-associated stream set.
// Local TS 38.412 v19.0.0 clause 7 requires a UE to stay on one stream until
// association failure/removal or a TNL binding update; the selected value is
// stored in UEContext and reused by all later originators.
func (m *Manager) allocateUEStream() uint16 {
	n := atomic.AddUint32(&m.ueStreamCounter, 1)
	ueCount := uint32(m.cfg.SCTPStreams - 1)
	idx := uint16((n - 1) % ueCount)
	for stream := uint16(0); stream < m.cfg.SCTPStreams; stream++ {
		if stream == m.nonUEStream() {
			continue
		}
		if idx == 0 {
			return stream
		}
		idx--
	}
	panic("ngap: validated SCTP stream set has no UE-associated stream")
}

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

func (m *Manager) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connected
}

func (m *Manager) Start(ctx context.Context) error {
	m.fsm.Start()
	// EvSCTPUp must fire from the SCTP client's OnUp callback —
	// not run() — so NGAP Setup only attempts after the dial to
	// the AMF completes. See odu/internal/e2ap for the same fix.
	m.sctp.OnUp(func() { m.fsm.Send(fsm.Event{Type: EvSCTPUp}) })
	m.sctp.OnDown(func(_ error) {
		m.fsm.Send(fsm.Event{Type: EvSCTPDown})
		// Per-UE FSMs cancel guard timers + release cleanly.
		m.dropUEsOnAssocLoss()
	})
	m.sctp.Start(ctx)
	go m.run(ctx)
	return nil
}

func (m *Manager) Stop() {
	m.fsm.Stop()
	m.sctp.Close()
}

func (m *Manager) run(ctx context.Context) {
	// EvSCTPUp now fires from the OnUp callback wired in Start().
	transportLog := logpkg.Module(m.log, "ngap.transport")
	frames := m.sctp.Frames()
	for {
		select {
		case <-ctx.Done():
			return
		case f, ok := <-frames:
			if !ok {
				transportLog.Warnf("[ngap] SCTP frame stream closed; protocol receive loop stopped")
				return
			}
			pdu, err := DecodePDU(f.Payload)
			if err != nil {
				transportLog.Errorf("[ngap] decode PDU stream=%d bytes=%d: %v", f.StreamID, len(f.Payload), err)
				continue
			}
			transportLog.Debugf("[ngap] PDU received stream=%d procedure_code=%d present=%d body_bytes=%d wire_bytes=%d",
				f.StreamID, pdu.ProcedureCode, pdu.Present, len(pdu.Body), len(f.Payload))
			m.tracePDU("received", f.StreamID, f.Payload, nil)
			m.dispatch(f.StreamID, pdu)
		}
	}
}

func (m *Manager) dispatch(streamID uint16, pdu *DecodedPDU) {
	m.logSetupOutcome(streamID, pdu)
	// Setup PDUs always feed the FSM.
	m.fsm.Send(fsm.Event{Type: EvRxPDU, Data: map[string]any{"pdu": pdu}})
	// UE-associated procedures route to uecontext.go handlers.
	switch pdu.ProcedureCode {
	case ProcInitialContextSetup:
		if err := m.HandleInitialContextSetupRequest(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case ProcDownlinkNASTransport:
		if err := m.HandleDownlinkNASTransport(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case ProcPDUSessionResourceSetup:
		if err := m.HandlePDUSessionResourceSetup(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case ProcUEContextRelease:
		if err := m.HandleUEContextReleaseCommand(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case ProcPDUSessionResourceModify:
		if err := m.HandlePDUSessionResourceModify(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case ProcPDUSessionResourceRelease:
		if err := m.HandlePDUSessionResourceRelease(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdHandoverResourceAllocation):
		if err := m.HandleHandoverRequest(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdPaging):
		if err := m.HandlePaging(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case ProcAMFConfigurationUpdate:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleAMFConfigurationUpdate(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case ProcNGReset:
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleNGReset(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case ProcErrorIndication:
		if err := m.HandleErrorIndication(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case ProcAMFStatusIndication:
		if err := m.HandleAMFStatusIndication(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case ProcRANConfigurationUpdate:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			if err := m.HandleRANConfigurationUpdateAcknowledge(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		case PresentUnsuccessfulOutcome:
			if err := m.HandleRANConfigurationUpdateFailure(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdHandoverPreparation):
		// Source-CU originates HandoverRequired; the AMF responds
		// with HandoverCommand or HandoverPreparationFailure.
		// HandoverRequest (target side) is dispatched separately
		// via IdHandoverResourceAllocation above.
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			if err := m.HandleHandoverCommand(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		case PresentUnsuccessfulOutcome:
			if err := m.HandleHandoverPreparationFailure(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdHandoverNotification):
		if err := m.HandleHandoverNotify(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdPathSwitchRequest):
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			if err := m.HandlePathSwitchRequestAcknowledge(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		case PresentUnsuccessfulOutcome:
			if err := m.HandlePathSwitchRequestFailure(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdHandoverCancel):
		if pdu.Present == PresentSuccessfulOutcome {
			if err := m.HandleHandoverCancelAcknowledge(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdUEContextModification):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleUEContextModificationRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdOverloadStart):
		if err := m.HandleOverloadStart(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdOverloadStop):
		if err := m.HandleOverloadStop(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdRerouteNASRequest):
		if err := m.HandleRerouteNASRequest(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdDownlinkRANConfigurationTransfer):
		if err := m.HandleDownlinkRANConfigurationTransfer(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdTraceStart):
		if err := m.HandleTraceStart(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdDeactivateTrace):
		if err := m.HandleDeactivateTrace(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdWriteReplaceWarning):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleWriteReplaceWarningRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdPWSCancel):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandlePWSCancelRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdUERadioCapabilityCheck):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleUERadioCapabilityCheckRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdUERadioCapabilityIDMapping):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleUERadioCapabilityIDMappingRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdPDUSessionResourceModifyIndication):
		if pdu.Present == PresentSuccessfulOutcome {
			if err := m.HandlePDUSessionResourceModifyConfirm(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdDownlinkRANStatusTransfer):
		if err := m.HandleDownlinkRANStatusTransfer(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdDownlinkRANEarlyStatusTransfer):
		if err := m.HandleDownlinkRANEarlyStatusTransfer(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdUEContextResume):
		if pdu.Present == PresentSuccessfulOutcome {
			if err := m.HandleUEContextResumeResponse(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdUEContextSuspend):
		if pdu.Present == PresentSuccessfulOutcome {
			if err := m.HandleUEContextSuspendResponse(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdRetrieveUEInformation):
		if err := m.HandleRetrieveUEInformation(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdUETNLABindingRelease):
		if err := m.HandleUETNLABindingReleaseRequest(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdAMFCPRelocationIndication):
		if err := m.HandleAMFCPRelocationIndication(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdLocationReportingControl):
		if err := m.HandleLocationReportingControl(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdDownlinkUEAssociatedNRPPaTransport):
		if err := m.HandleDownlinkUEAssociatedNRPPaTransport(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdDownlinkNonUEAssociatedNRPPaTransport):
		if err := m.HandleDownlinkNonUEAssociatedNRPPaTransport(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdBroadcastSessionSetup):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleBroadcastSessionSetupRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdBroadcastSessionModification):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleBroadcastSessionModificationRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdBroadcastSessionRelease):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleBroadcastSessionReleaseRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdMulticastSessionActivation):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleMulticastSessionActivationRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdMulticastSessionDeactivation):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleMulticastSessionDeactivationRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdMulticastSessionUpdate):
		if pdu.Present == PresentInitiatingMessage {
			if err := m.HandleMulticastSessionUpdateRequest(streamID, pdu.Body); err != nil {
				m.log.Warnf("[ngap] %v", err)
			}
		}
	case int64(ngapgen.IdMulticastGroupPaging):
		if err := m.HandleMulticastGroupPaging(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdDistributionSetup):
		if err := m.HandleDistributionSetupRequest(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdDistributionRelease):
		if err := m.HandleDistributionReleaseRequest(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case int64(ngapgen.IdMTCommunicationHandling):
		if err := m.HandleMTCommunicationHandlingRequest(streamID, pdu.Body); err != nil {
			m.log.Warnf("[ngap] %v", err)
		}
	case ProcNGSetup:
		// NG Setup outcome is owned by the association FSM (fed above via
		// EvRxPDU); nothing to route here. Named explicitly so it doesn't
		// trip the "unhandled" warning.
	default:
		m.log.Warnf("[ngap] stream=%d unhandled procedureCode=%d present=%d",
			streamID, pdu.ProcedureCode, pdu.Present)
	}
}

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

// sctpLog adapts our Logger to the sctp.Logger interface.
type sctpLog struct{ Logger }

func (l sctpLog) Infof(f string, a ...any)  { l.Logger.Infof(f, a...) }
func (l sctpLog) Warnf(f string, a ...any)  { l.Logger.Warnf(f, a...) }
func (l sctpLog) Errorf(f string, a ...any) { l.Logger.Errorf(f, a...) }

// ErrNotConnected surfaces when callers try to send before NG Setup
// completes.
var ErrNotConnected = errors.New("ngap: NG Setup not completed")
