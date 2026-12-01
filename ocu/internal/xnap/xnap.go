// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// PeerConfig is one configured Xn peer (another gNB).
type PeerConfig struct {
	Name    string `yaml:"name"`
	GNBID   int64  `yaml:"gnb_id"`
	Addr    string `yaml:"addr"` // "host:port"
	Enabled bool   `yaml:"enabled"`
}

// Config is the YAML slice for XnAP.
type Config struct {
	Enable    bool   `yaml:"enable"`
	LocalAddr string `yaml:"local_addr"`
	// UPTransportAddr is the routable IP advertised in SN-side NG-U/SCG
	// tunnel endpoints. It is mandatory when an enabled peer can exercise
	// dual connectivity. This is local deployment policy; the matching
	// XnAP normative specification is not checked in under specs/.
	UPTransportAddr      string                   `yaml:"up_transport_addr"`
	GlobalGNBID          string                   `yaml:"-"` // <mccmnc>/<gnb-id>/<bit-length>, from the O1 tree
	Peers                []PeerConfig             `yaml:"peers"`
	SCTPStreams          uint16                   `yaml:"sctp_streams"`
	SCTPPolicy           sctp.ClientRuntimePolicy `yaml:",inline"`
	SetupResponseTimeout time.Duration            `yaml:"setup_response_timeout"`
	FSMQueueEntries      int                      `yaml:"fsm_queue_entries"`
	HandoverTimers       HOTimerConfig            `yaml:"handover_timers"`
}

type Logger = logpkg.Logger

// Peer is one supervised XnAP association toward a specific peer gNB.
type Peer struct {
	cfg      PeerConfig
	globalID string
	log      Logger
	sctp     *sctp.Client
	fsm      *fsm.Machine

	nextTargetUEID atomic.Uint32
	nextTEID       atomic.Uint32 // SN-side NG-U/SCG GTP-U TEID allocator

	upTransportAddr []byte   // validated configured address advertised in UP tunnels
	dc              *dcTable // dual-connectivity UE contexts (SN side)

	mu        sync.Mutex
	connected bool

	// Per-UE handover FSM table. See hofsm_wiring.go.
	hoFSMMu     sync.Mutex
	hoFSMs      map[hoKey]*fsm.Machine
	hoFSMTimers HOTimerConfig
	// URLLC preservation: per-UE flow snapshot the source side
	// staged for hand-off. The snapshot lives until the handover
	// completes or aborts.
	hoFlows map[int64]HOFlowSnapshot

	// Connect/disconnect callbacks fired from Xn Setup completion
	// / association drop. Guarded by p.mu.
	connectCBs    []func()
	disconnectCBs []func()

	// TS 38.423 §8.3.8 counter check: local COUNT resolver and mismatch
	// observer. Guarded by p.mu.
	countSource       PDCPCountSource
	counterMismatchCB func(snUEID uint32, drbID uint8)

	// Per-peer handover observers — see SetHOObservers.
	hoObsMu sync.Mutex
	hoObs   HOObservers

	// TS 38.423 clause 8.2.8 HandoverSuccess observer used by cho.Manager to
	// bridge inbound §8.2.8 PDUs into Execute (cancel siblings).
	// Guarded by p.mu since it's set from main.go and read from
	// the SCTP dispatch goroutine.
	hoSuccessObs func(srcXnUEID, tgtXnUEID int64)
}

// PeerManager fans out per-peer Managers. Caller iterates configured
// peers and calls AddPeer for each; Start/Stop drive every peer.
type PeerManager struct {
	cfg   Config
	log   Logger
	peers []*Peer
}

func NewPeerManager(cfg Config, log Logger) (*PeerManager, error) {
	if !cfg.Enable {
		return nil, fmt.Errorf("xnap: disabled in config")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	pm := &PeerManager{cfg: cfg, log: log}
	for _, p := range cfg.Peers {
		if !p.Enabled {
			continue
		}
		peer, err := newPeer(p, cfg, log)
		if err != nil {
			return nil, fmt.Errorf("xnap: peer %s: %w", p.Name, err)
		}
		pm.peers = append(pm.peers, peer)
	}
	return pm, nil
}

// Validate rejects incomplete enabled XnAP deployment policy.
func (cfg Config) Validate() error {
	if !cfg.Enable {
		return nil
	}
	if cfg.SCTPStreams == 0 || cfg.SetupResponseTimeout <= 0 || cfg.FSMQueueEntries <= 0 {
		return fmt.Errorf("xnap: SCTP streams, setup timeout, and FSM queue must be positive")
	}
	if err := cfg.SCTPPolicy.Validate("xnap"); err != nil {
		return err
	}
	if err := cfg.HandoverTimers.Validate(); err != nil {
		return fmt.Errorf("xnap: handover timers: %w", err)
	}
	hasEnabledPeer := false
	names := make(map[string]struct{}, len(cfg.Peers))
	gnbIDs := make(map[int64]struct{}, len(cfg.Peers))
	for _, p := range cfg.Peers {
		if p.Enabled && (p.Name == "" || p.Addr == "" || p.GNBID <= 0) {
			return fmt.Errorf("xnap: enabled peer requires name, positive gnb_id, and addr")
		}
		if p.Enabled {
			if _, exists := names[p.Name]; exists {
				return fmt.Errorf("xnap: duplicate enabled peer name %q", p.Name)
			}
			if _, exists := gnbIDs[p.GNBID]; exists {
				return fmt.Errorf("xnap: duplicate enabled peer gnb_id %d", p.GNBID)
			}
			names[p.Name] = struct{}{}
			gnbIDs[p.GNBID] = struct{}{}
			hasEnabledPeer = true
		}
	}
	if !hasEnabledPeer {
		return fmt.Errorf("xnap: enabled service requires at least one enabled peer")
	}
	if hasEnabledPeer {
		ip := net.ParseIP(strings.TrimSpace(cfg.UPTransportAddr))
		if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
			return fmt.Errorf("xnap: enabled peer requires a routable up_transport_addr IP")
		}
	}
	return nil
}

func (pm *PeerManager) Start(ctx context.Context) error {
	for _, p := range pm.peers {
		if err := p.start(ctx); err != nil {
			pm.log.Warnf("[xnap] peer %s start: %v", p.cfg.Name, err)
		}
	}
	return nil
}

// Peers returns the live per-peer table. Used by main.go to wire
// per-peer counter callbacks.
func (pm *PeerManager) Peers() []*Peer {
	if pm == nil {
		return nil
	}
	out := make([]*Peer, len(pm.peers))
	copy(out, pm.peers)
	return out
}

// PeerByName looks up a peer by its configured name. Returns nil
// if no peer with that name exists. Used by cho.Manager via the
// XnAPDispatcher adapter.
func (pm *PeerManager) PeerByName(name string) *Peer {
	if pm == nil {
		return nil
	}
	for _, p := range pm.peers {
		if p.cfg.Name == name {
			return p
		}
	}
	return nil
}

// PeerByGNBID resolves the operator-configured target identity used by
// E2SM-RC mobility control. It never selects a positional peer.
func (pm *PeerManager) PeerByGNBID(gnbID int64) *Peer {
	if pm == nil || gnbID <= 0 {
		return nil
	}
	for _, p := range pm.peers {
		if p.cfg.GNBID == gnbID {
			return p
		}
	}
	return nil
}

func (pm *PeerManager) Stop() {
	for _, p := range pm.peers {
		p.stop()
	}
}

// ───── per-peer ───────────────────────────────────────────────────

func newPeer(peerCfg PeerConfig, cfg Config, log Logger) (*Peer, error) {
	if peerCfg.Addr == "" {
		return nil, errors.New("xnap: peer addr required")
	}
	ip := net.ParseIP(strings.TrimSpace(cfg.UPTransportAddr))
	if ip == nil {
		return nil, errors.New("xnap: up_transport_addr must be an IP address")
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	} else {
		ip = ip.To16()
	}
	p := &Peer{cfg: peerCfg, globalID: cfg.GlobalGNBID, log: log, upTransportAddr: append([]byte(nil), ip...), dc: newDCTable(), hoFSMTimers: cfg.HandoverTimers}
	transport := cfg.SCTPPolicy.ClientConfig(sctp.Config{
		Name: "xnap-" + peerCfg.Name, LocalAddr: cfg.LocalAddr,
		Remote: []string{peerCfg.Addr}, PPID: PPID, Streams: cfg.SCTPStreams,
	})
	client, err := sctp.New(transport, sctpLog{log})
	if err != nil {
		return nil, err
	}
	p.sctp = client
	p.log = logpkg.WithScope(log, func() string {
		return fmt.Sprintf("gNB global_gnb_id=%q configured_peer=%q peer_gnb_id=%d %s", cfg.GlobalGNBID, peerCfg.Name, peerCfg.GNBID, client.Endpoints())
	})
	p.fsm = newFSM("xnap-"+peerCfg.Name, p, cfg.SetupResponseTimeout, cfg.FSMQueueEntries)
	return p, nil
}

func (p *Peer) start(ctx context.Context) error {
	p.fsm.Start()
	// EvSCTPUp via OnUp — same fix shape as e2ap/f1ap/ngap/e1ap.
	p.sctp.OnUp(func() { p.fsm.Send(fsm.Event{Type: EvSCTPUp}) })
	p.sctp.OnDown(func(_ error) { p.fsm.Send(fsm.Event{Type: EvSCTPDown}) })
	p.sctp.Start(ctx)
	go p.run(ctx)
	return nil
}

func (p *Peer) stop() {
	p.fsm.Stop()
	p.sctp.Close()
}

func (p *Peer) run(ctx context.Context) {
	// EvSCTPUp now fires from the OnUp callback wired in start().
	frames := p.sctp.Frames()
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
				p.log.Warnf("[xnap-%s] decode: %v", p.cfg.Name, err)
				continue
			}
			p.tracePDU("received", f.StreamID, f.Payload, nil)
			p.fsm.Send(fsm.Event{Type: EvRxPDU, Data: map[string]any{"pdu": pdu}})
			p.dispatch(f.StreamID, pdu)
		}
	}
}

func (p *Peer) dispatch(streamID uint16, pdu *DecodedPDU) {
	switch pdu.ProcedureCode {
	case ProcHandoverPreparation:
		switch pdu.Present {
		case PresentInitiatingMessage:
			p.handleHandoverRequest(streamID, pdu.Body)
		case PresentSuccessfulOutcome:
			p.handleHandoverRequestAck(streamID, pdu.Body)
		case PresentUnsuccessfulOutcome:
			p.handleHandoverRequestFailure(streamID, pdu.Body)
		}
	case ProcSNStatusTransfer:
		p.handleSNStatusTransfer(streamID, pdu.Body)
	case ProcXnUEContextRelease:
		p.handleXnUEContextRelease(streamID, pdu.Body)
	case ProcHandoverCancel:
		p.log.Infof("[xnap-%s] HandoverCancel stream=%d", p.cfg.Name, streamID)
	case ProcHandoverSuccess:
		p.handleHandoverSuccess(streamID, pdu.Body)
	case ProcRANPaging:
		p.handleRANPaging(streamID, pdu.Body)
	case ProcXnRemoval:
		switch pdu.Present {
		case PresentInitiatingMessage:
			p.handleXnRemovalRequest(streamID, pdu.Body)
		case PresentSuccessfulOutcome:
			p.log.Infof("[xnap-%s] Xn Removal Response stream=%d", p.cfg.Name, streamID)
		}
	case ProcActivityNotification:
		p.handleActivityNotification(streamID, pdu.Body)
	case ProcNGRANNodeConfigUpdate:
		switch pdu.Present {
		case PresentInitiatingMessage:
			p.handleNGRANNodeConfigurationUpdate(streamID, pdu.Body)
		case PresentSuccessfulOutcome:
			p.log.Infof("[xnap-%s] NG-RAN Node Configuration Update Acknowledge stream=%d", p.cfg.Name, streamID)
		}
	case ProcReset:
		switch pdu.Present {
		case PresentInitiatingMessage:
			if err := p.HandleReset(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		case PresentSuccessfulOutcome:
			if err := p.HandleResetResponse(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		}
	case ProcErrorIndication:
		if err := p.HandleErrorIndication(streamID, pdu.Body); err != nil {
			p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
		}
	case ProcCellActivation:
		if pdu.Present == PresentInitiatingMessage {
			if err := p.HandleCellActivationRequest(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		}
	case ProcNotificationControl:
		if err := p.HandleNotificationControlIndication(streamID, pdu.Body); err != nil {
			p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
		}
	case ProcRetrieveUEContext:
		if pdu.Present == PresentInitiatingMessage {
			if err := p.HandleRetrieveUEContextRequest(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		}
	case ProcXnUAddressIndication:
		if err := p.HandleXnUAddressIndication(streamID, pdu.Body); err != nil {
			p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
		}
	case ProcRRCTransfer:
		if err := p.HandleRRCTransfer(streamID, pdu.Body); err != nil {
			p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
		}
	case ProcSNAdditionPreparation:
		if pdu.Present == PresentInitiatingMessage {
			if err := p.HandleSNodeAdditionRequest(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		}
	case ProcSNReconfigurationCompletion:
		if err := p.HandleSNodeReconfigurationComplete(streamID, pdu.Body); err != nil {
			p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
		}
	case ProcMNInitSNModificationPrep:
		if pdu.Present == PresentInitiatingMessage {
			if err := p.HandleSNodeModificationRequest(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		}
	case ProcSNInitSNModificationPrep:
		if pdu.Present == PresentInitiatingMessage {
			if err := p.HandleSNodeModificationRequired(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		}
	case ProcMNInitSNRelease:
		if pdu.Present == PresentInitiatingMessage {
			if err := p.HandleSNodeReleaseRequest(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		}
	case ProcSNInitSNRelease:
		if pdu.Present == PresentInitiatingMessage {
			if err := p.HandleSNodeReleaseRequired(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		}
	case ProcSNCounterCheck:
		if err := p.HandleSNodeCounterCheckRequest(streamID, pdu.Body); err != nil {
			p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
		}
	case ProcSNChange:
		if pdu.Present == PresentInitiatingMessage {
			if err := p.HandleSNodeChangeRequired(streamID, pdu.Body); err != nil {
				p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
			}
		}
	case ProcRetrieveUEContextConfirm:
		if err := p.HandleRetrieveUEContextConfirm(streamID, pdu.Body); err != nil {
			p.log.Warnf("[xnap-%s] %v", p.cfg.Name, err)
		}
	default:
		p.log.Warnf("[xnap-%s] stream=%d unhandled procedureCode=%d present=%d",
			p.cfg.Name, streamID, pdu.ProcedureCode, pdu.Present)
	}
}

func (p *Peer) Connected() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.connected
}

func (p *Peer) onConnected() {
	p.mu.Lock()
	p.connected = true
	cbs := append([]func(){}, p.connectCBs...)
	p.mu.Unlock()
	p.log.Infof("[xnap-%s] Xn Setup complete", p.cfg.Name)
	for _, fn := range cbs {
		fn()
	}
}

func (p *Peer) onDisconnected() {
	p.mu.Lock()
	p.connected = false
	cbs := append([]func(){}, p.disconnectCBs...)
	p.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

// OnConnected / OnDown register per-peer callbacks.
func (p *Peer) OnConnected(fn func()) {
	p.mu.Lock()
	p.connectCBs = append(p.connectCBs, fn)
	p.mu.Unlock()
}
func (p *Peer) OnDown(fn func()) {
	p.mu.Lock()
	p.disconnectCBs = append(p.disconnectCBs, fn)
	p.mu.Unlock()
}

// sendXnSetupRequest builds a minimal XnSetupRequest with just the
// mandatory GlobalNGRANNodeID. TA support / served-cell info land
// later from the cell-config layer.
func (p *Peer) sendXnSetupRequest() error {
	if p.globalID == "" {
		return errors.New("xnap: GlobalGNBID required")
	}
	id, err := parseGlobalGNBID(p.globalID)
	if err != nil {
		return err
	}
	bs := bitStringFromUint(id.GNBID, id.GNBIDLen)
	nodeID := &xnapgen.GlobalNGRANNodeID{
		Present: xnapgen.GlobalNGRANNodeIDPresentGNB,
		GNB: &xnapgen.GlobalgNBID{
			PlmnId: xnapgen.PLMNIdentity(id.PLMN[:]),
			GnbId: xnapgen.GNBIDChoice{
				Present: xnapgen.GNBIDChoicePresentGnbID,
				GnbID:   &bs,
			},
		},
	}
	req := &xnapgen.XnSetupRequest{}
	req.ProtocolIEs = append(req.ProtocolIEs, xnapgen.XnSetupRequestIEsEntry{
		Id:          xnapgen.ProtocolIEID(xnapgen.IdGlobalNGRANNodeID),
		Criticality: xnapgen.Criticality(CriticalityReject),
		Value: xnapgen.XnSetupRequestIEsValue{
			Present:           xnapgen.XnSetupRequestIEsValuePresentGlobalNGRANNodeID,
			GlobalNGRANNodeID: nodeID,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcXnSetup, CriticalityReject, req)
	if err != nil {
		return err
	}
	return p.sendLogged(0, enc)
}

// ───── helpers ───────────────────────────────────────────────────

type globalID struct {
	PLMN     [3]byte
	GNBID    uint64
	GNBIDLen uint8
}

func parseGlobalGNBID(s string) (globalID, error) {
	var id globalID
	if s == "" {
		return id, errors.New("xnap: empty GlobalGNBID")
	}
	// Reuse the same encoding as ngap/ies.go via a local copy to avoid
	// cross-package coupling. Bit length is mandatory deployment input.
	parts := strings.Split(s, "/")
	if len(parts) != 3 {
		return id, errors.New("xnap: GlobalGNBID must be <mccmnc>/<gnb-id>/<bit-length>")
	}
	plmn, err := encodePLMN(parts[0])
	if err != nil {
		return id, err
	}
	id.PLMN = plmn
	v, err := parseUint(parts[1])
	if err != nil {
		return id, err
	}
	bits, err := parseUint(parts[2])
	if err != nil || bits < 22 || bits > 32 {
		return id, fmt.Errorf("xnap: gNB-ID bit length must be in 22..32")
	}
	if v >= uint64(1)<<bits {
		return id, fmt.Errorf("xnap: gNB-ID %d does not fit in %d bits", v, bits)
	}
	id.GNBID = v
	id.GNBIDLen = uint8(bits)
	return id, nil
}

func parseUint(s string) (uint64, error) {
	var v uint64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("xnap: bad uint %q", s)
		}
		v = v*10 + uint64(c-'0')
	}
	return v, nil
}

func encodePLMN(s string) ([3]byte, error) {
	var out [3]byte
	if len(s) == 5 {
		s = s[:3] + "f" + s[3:]
	}
	if len(s) != 6 {
		return out, fmt.Errorf("xnap: PLMN must be 5 or 6 digits, got %q", s)
	}
	d := make([]byte, 6)
	for i, c := range []byte(s) {
		switch {
		case c >= '0' && c <= '9':
			d[i] = c - '0'
		case c == 'f' || c == 'F':
			d[i] = 0xf
		default:
			return out, fmt.Errorf("xnap: PLMN non-hex char at pos %d", i)
		}
	}
	out[0] = d[1]<<4 | d[0]
	out[1] = d[3]<<4 | d[2]
	out[2] = d[5]<<4 | d[4]
	return out, nil
}

func bitStringFromUint(v uint64, bits uint8) runtime.BitString {
	if bits == 0 {
		return runtime.BitString{}
	}
	nbytes := (int(bits) + 7) / 8
	out := make([]byte, nbytes)
	shift := uint(nbytes*8) - uint(bits)
	v <<= shift
	for i := 0; i < nbytes; i++ {
		out[nbytes-1-i] = byte(v >> (8 * uint(i)))
	}
	return runtime.BitString{Bytes: out, BitLength: uint64(bits)}
}

type sctpLog struct{ Logger }

func (l sctpLog) Infof(f string, a ...any)  { l.Logger.Infof(f, a...) }
func (l sctpLog) Warnf(f string, a ...any)  { l.Logger.Warnf(f, a...) }
func (l sctpLog) Errorf(f string, a ...any) { l.Logger.Errorf(f, a...) }
