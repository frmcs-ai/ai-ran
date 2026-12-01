// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package nfapi — the P5 configuration-plane VNF for the oai-pnf peer
// profile (docs/oai-pnf-profile-design.md §2).
//
// The O-DU never had a P5: the ue-sim peer skips config-plane bring-up
// entirely. OAI's PNF (the real OAI PHY) will not run P7 until a VNF
// walks it through the nFAPI prologue and the SCF PHY ladder:
//
//	PNF ── SCTP connect ──► us (listener, OAI default :50001)
//	 ◄─ PNF_PARAM.req ── │ ── PNF_PARAM.rsp ─►    (phy_id 0)
//	 ◄─ PNF_CONFIG.req ─ │ ── PNF_CONFIG.rsp ►
//	 ◄─ PNF_START.req ── │ ── PNF_START.rsp ─►
//	 ◄─ PARAM.req ────── │ ── PARAM.rsp ─────►    (phy_id 1)
//	 ◄─ CONFIG.req ───── │ ── CONFIG.rsp ────►    (cell config TLVs +
//	 ◄─ START.req ────── │ ── START.rsp(0x108)►    our P7 addr/port)
//	                (P7 UDP flows begin)
//
// (Arrows above show our transmit direction on the left column: we are
// the requester for every message; the PNF responds.)
//
// CONFIG.request is BUILT from the active cell parameters by
// generated code (config_request_gen.go, emitted by nfapigen from
// codecs/tools/nfapigen/definitions/p5_config.json). Nothing is
// replayed or patched.
package nfapi

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"time"

	"github.com/mmt/mmt-studio-gnb/codecs/gen/nfapi/oaiwire"
	"github.com/mmt/mmt-studio-gnb/codecs/gen/nfapi/transport"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
)

// Config parameterizes the P5 VNF.
type Config struct {
	// ListenAddr is where we accept the PNF's SCTP association
	// (OAI default "127.0.0.1:50001").
	ListenAddr      string
	MaxAssociations int
	PPID            uint32
	// P7VNFAddr/P7VNFPort tell the PNF where to send P7 (must match
	// the C data path's UDP bind); they become CONFIG.request TLVs.
	P7VNFAddr string
	P7VNFPort uint16
	PhyID     uint16
	PNFPhyID  uint16

	// PNFPhyConfig is the deployment-owned PNF_CONFIG.request PHY/RF mapping.
	PNFPhyConfig []byte

	// OAI legacy CONFIG.request peer policy.
	BCHPayloadFlag  uint8
	MIB             uint32
	BeamIDs         []uint8
	RSSIMeasurement uint8
	VendorTagF002   uint32
	VendorTagA002   uint8

	// Cell is the complete, validated physical-cell model. There is no
	// reference-cell fallback in the nFAPI layer.
	Cell cell.Params

	// Timing values belong to the nFAPI transport profile rather than
	// the physical-cell model and are written directly to CONFIG.request.
	TimingWindow     uint8
	TimingInfoMode   uint8
	TimingInfoPeriod uint8

	ResponseTimeout      time.Duration
	StartResponseTimeout time.Duration
}

// Manager runs the P5 plane: one listener, one PNF association at a
// time, re-armed on disconnect (OAI requires a VNF restart when the
// PNF stops; re-arming keeps the lab loop cheap in the other order).
type Manager struct {
	cfg Config
	log logpkg.Logger

	onRunning func()
	connected atomic.Bool
	running   atomic.Bool

	cancel context.CancelFunc
	done   chan struct{}
}

// New builds a Manager.
func New(cfg Config, log logpkg.Logger) (*Manager, error) {
	if cfg.ListenAddr == "" {
		return nil, fmt.Errorf("nfapi: empty P5 listen addr")
	}
	if err := validateResolvedCell(cfg.Cell); err != nil {
		return nil, err
	}
	if cfg.ResponseTimeout <= 0 {
		return nil, fmt.Errorf("nfapi: response timeout must be greater than zero")
	}
	if cfg.StartResponseTimeout <= 0 {
		return nil, fmt.Errorf("nfapi: START response timeout must be greater than zero")
	}
	if cfg.PhyID == 0 {
		return nil, fmt.Errorf("nfapi: PHY ID must be non-zero")
	}
	if len(cfg.PNFPhyConfig) == 0 {
		return nil, fmt.Errorf("nfapi: empty PNF PHY configuration")
	}
	if net.ParseIP(cfg.P7VNFAddr) == nil || net.ParseIP(cfg.P7VNFAddr).To4() == nil {
		return nil, fmt.Errorf("nfapi: bad P7 VNF addr %q", cfg.P7VNFAddr)
	}
	if cfg.P7VNFPort == 0 {
		return nil, fmt.Errorf("nfapi: bad P7 VNF port 0")
	}
	if cfg.TimingWindow < 2 || cfg.TimingInfoPeriod == 0 {
		return nil, fmt.Errorf("nfapi: invalid timing policy window=%d period=%d", cfg.TimingWindow, cfg.TimingInfoPeriod)
	}
	// Local specs/nfapi/SCF225_5G_nFAPI_specification_1.0.txt,
	// Table 3-20: timing-info-mode defines only bit 0 (periodic) and bit 1
	// (aperiodic); bits 2..7 are reserved.
	if cfg.TimingInfoMode&^uint8(0x03) != 0 {
		return nil, fmt.Errorf("nfapi: timing info mode %#x sets reserved bits", cfg.TimingInfoMode)
	}

	if cfg.BCHPayloadFlag > 1 || cfg.RSSIMeasurement > 1 {
		return nil, fmt.Errorf("nfapi: BCH payload and RSSI flags must be 0 or 1")
	}
	if len(cfg.BeamIDs) == 0 || len(cfg.BeamIDs) > 64 {
		return nil, fmt.Errorf("nfapi: beam_ids must contain 1..64 entries")
	}
	return &Manager{cfg: cfg, log: log, done: make(chan struct{})}, nil
}

func validateResolvedCell(c cell.Params) error {
	// The current OAI P5 profile emits one PRACH FD-occasion group. A
	// larger scalar without repeated groups would configure an incomplete
	// SCF prach_config table, so fail closed until the codec models them.
	if c.NumPRACHFdOccasions != 1 {
		return fmt.Errorf("nfapi: resolved cell has %d PRACH FD occasions; the OAI P5 profile supports exactly 1", c.NumPRACHFdOccasions)
	}

	// This adapter supports the short, unrestricted L_RA=139 profile only.
	// TS 38.211 clause 6.3.3.1 orders the logical roots consecutively;
	// local SCF 222.10.00 Table 3.3.2.4-6 requires at least one unused
	// uint16 root per FD occasion for noise estimation.
	const l139LogicalRoots = 138
	if c.PRACHSequenceLength != 1 || c.RestrictedSetConfig != 0 {
		return fmt.Errorf("nfapi: unused-root projection requires short unrestricted L139 PRACH")
	}
	if c.PRACHRootSequenceIndex >= l139LogicalRoots {
		return fmt.Errorf("nfapi: L139 root start %d is outside 0..%d", c.PRACHRootSequenceIndex, l139LogicalRoots-1)
	}
	if c.NumRootSequences == 0 || int(c.NumRootSequences) >= l139LogicalRoots {
		return fmt.Errorf("nfapi: invalid used L139 root count %d", c.NumRootSequences)
	}
	if got, want := len(c.UnusedRootSequences), l139LogicalRoots-int(c.NumRootSequences); got != want {
		return fmt.Errorf("nfapi: unused-root list has %d entries, want complete complement of %d", got, want)
	}
	firstUnused := (c.PRACHRootSequenceIndex + uint16(c.NumRootSequences)) % l139LogicalRoots
	for i, root := range c.UnusedRootSequences {
		want := (firstUnused + uint16(i)) % l139LogicalRoots
		if root != want {
			return fmt.Errorf("nfapi: unused-root list[%d]=%d, want complementary L139 root %d", i, root, want)
		}
	}

	wantSymbols := cell.MaxSlots * cell.SymbolsPerSlot
	if len(c.SlotConfig) != wantSymbols {
		return fmt.Errorf("nfapi: resolved cell SlotConfig has %d symbols, want %d (80 slots x 14)", len(c.SlotConfig), wantSymbols)
	}
	if c.SlotsPerPeriod == 0 || int(c.SlotsPerPeriod) != len(c.SlotDir) {
		return fmt.Errorf("nfapi: resolved cell SlotsPerPeriod=%d but SlotDir has %d entries", c.SlotsPerPeriod, len(c.SlotDir))
	}
	if c.SlotsPerFrame <= 0 || c.SlotsPerFrame > cell.MaxSlots {
		return fmt.Errorf("nfapi: resolved cell SlotsPerFrame=%d is outside 1..%d", c.SlotsPerFrame, cell.MaxSlots)
	}
	for i, direction := range c.SlotDir {
		if direction > cell.SlotFlexible {
			return fmt.Errorf("nfapi: resolved cell SlotDir[%d]=%d is not DL, UL, or flexible", i, direction)
		}
	}
	for i, direction := range c.SlotConfig {
		if direction > cell.SlotFlexible {
			return fmt.Errorf("nfapi: resolved cell SlotConfig[%d]=%d is not DL, UL, or flexible", i, direction)
		}
	}
	return nil
}

// OnRunning registers the callback fired when the PHY ladder completes
// (START.response received — P7 may now flow).
func (m *Manager) OnRunning(fn func()) { m.onRunning = fn }

// Connected and Running report separate transport and successful-PHY-start
// observations. Local SCF225 §2.1.2.1: "Successful completion of the P5 PHY
// START procedure is indicated by a START.response message with Error Code
// set to OK". They do not imply fresh P7 timing or UE service.
func (m *Manager) Connected() bool { return m.connected.Load() }
func (m *Manager) Running() bool   { return m.running.Load() }

// Start listens and serves PNF associations until ctx ends.
func (m *Manager) Start(ctx context.Context) error {
	if m.cfg.MaxAssociations != 1 {
		return fmt.Errorf("nfapi: exactly one configured P5 association is required")
	}
	if m.cfg.PPID == 0 {
		return fmt.Errorf("nfapi: configured P5 PPID is required")
	}
	lis, err := transport.ListenSCTP(m.cfg.ListenAddr, m.cfg.PPID, m.cfg.MaxAssociations)
	if err != nil {
		return fmt.Errorf("nfapi: p5 listen %s: %w", m.cfg.ListenAddr, err)
	}
	ctx, m.cancel = context.WithCancel(ctx)
	m.log.Infof("[p5] VNF listening on %s (oai-pnf profile)", m.cfg.ListenAddr)

	go func() {
		defer close(m.done)
		defer lis.Close()
		for ctx.Err() == nil {
			conn, err := lis.Accept(ctx, m.cfg.PPID)
			if err != nil {
				if ctx.Err() == nil {
					m.log.Errorf("[p5] accept: %v", err)
				}
				return
			}
			ppid, streams := m.cfg.PPID, uint16(1)
			upLog, logErr := logpkg.WithAssociation(m.log, logpkg.AssociationContext{
				Event: "association-state", Interface: "nfapi-p5", State: "connected", Transport: "sctp",
				Procedure: "PNF-PHY-startup", LocalEndpoint: m.cfg.ListenAddr,
				PeerNode: "oai-pnf", PPID: &ppid, Streams: &streams,
			})
			if logErr != nil {
				m.log.Errorf("[p5] association log context: %v", logErr)
				conn.Close()
				return
			}
			upLog.Infof("PNF association connected: VNF accepted SCTP; pnf_phy_id=%d phy_id=%d p7_vnf=%s:%d response_timeout=%s start_response_timeout=%s",
				m.cfg.PNFPhyID, m.cfg.PhyID, m.cfg.P7VNFAddr, m.cfg.P7VNFPort, m.cfg.ResponseTimeout, m.cfg.StartResponseTimeout)
			if err := m.runSession(ctx, conn); err != nil && ctx.Err() == nil {
				downLog, logErr := logpkg.WithAssociation(m.log, logpkg.AssociationContext{
					Event: "association-state", Interface: "nfapi-p5", State: "down", Transport: "sctp",
					Procedure: "PNF-PHY-startup", LocalEndpoint: m.cfg.ListenAddr,
					PeerNode: "oai-pnf", PPID: &ppid, Streams: &streams,
				})
				if logErr != nil {
					m.log.Errorf("[p5] association log context: %v", logErr)
				} else {
					downLog.Warnf("PNF association down: session ended; pnf_phy_id=%d phy_id=%d cause=%v", m.cfg.PNFPhyID, m.cfg.PhyID, err)
				}
			}
			conn.Close()
		}
	}()
	return nil
}

// Stop tears the manager down.
func (m *Manager) Stop() {
	if m.cancel != nil {
		m.cancel()
		<-m.done
	}
}

// link is the subset of transport.Link the session needs; *SCTPConn
// satisfies it, and tests drive a fake PNF over transport.NewPair.
type link interface {
	Send([]byte) error
	Recv(ctx context.Context) ([]byte, error)
	Close() error
}

func (m *Manager) runSession(ctx context.Context, conn link) error {
	m.connected.Store(true)
	m.running.Store(false)
	defer func() { m.running.Store(false); m.connected.Store(false) }()
	type step struct {
		name    string
		phyID   uint16
		req     uint16
		body    func() ([]byte, error)
		rsp     uint16
		timeout time.Duration // 0 = cfg.ResponseTimeout
	}
	static := func(b []byte) func() ([]byte, error) {
		return func() ([]byte, error) { return b, nil }
	}
	steps := []step{
		{"pnf_param", m.cfg.PNFPhyID, oaiwire.WirePNFParamReq, static(nil), oaiwire.WirePNFParamRsp, 0},
		{"pnf_config", m.cfg.PNFPhyID, oaiwire.WirePNFConfigReq, func() ([]byte, error) {
			return BuildPNFConfigRequest(PNFConfigParams{PHYConfig: m.cfg.PNFPhyConfig}), nil
		}, oaiwire.WirePNFConfigRsp, 0},
		{"pnf_start", m.cfg.PNFPhyID, oaiwire.WirePNFStartReq, static(nil), oaiwire.WirePNFStartRsp, 0},
		{"param", m.cfg.PhyID, oaiwire.WireParamReq, static(nil), oaiwire.WireParamRsp, 0},
		{"config", m.cfg.PhyID, oaiwire.WireConfigReq, m.buildConfigBody, oaiwire.WireConfigRsp, 0},
		// OAI's PNF sends START.response only after its RU/L1 is fully
		// up, gated by a sync poll with 5-SECOND usleep granularity
		// (nfapi_pnf.c "waiting for OAI to be started") — so the
		// response arrives ≥5 s after START.request by construction.
		// Tearing the association down early re-ladders a
		// half-initialized PHY, so wait generously.
		{"start", m.cfg.PhyID, oaiwire.WireStartReq, static(nil), oaiwire.WireStartRsp, m.cfg.StartResponseTimeout},
	}

	for _, s := range steps {
		started := time.Now()
		body, err := s.body()
		if err != nil {
			m.log.Errorf("[p5] request build failed from=DU-VNF to=OAI-PNF step=%s phy_id=%d request_msg_id=0x%04x cause=%v", s.name, s.phyID, s.req, err)
			return fmt.Errorf("%s: build: %w", s.name, err)
		}
		if err := conn.Send(oaiwire.EncodeP5(s.phyID, s.req, body)); err != nil {
			m.log.Warnf("[p5] request send failed from=DU-VNF to=OAI-PNF step=%s phy_id=%d request_msg_id=0x%04x body_bytes=%d cause=%v", s.name, s.phyID, s.req, len(body), err)
			return fmt.Errorf("%s: send: %w", s.name, err)
		}
		to := s.timeout
		if to <= 0 {
			to = m.cfg.ResponseTimeout
		}
		m.log.Infof("[p5] request submitted from=DU-VNF to=OAI-PNF step=%s phy_id=%d request_msg_id=0x%04x body_bytes=%d expected_response=0x%04x response_guard=%s", s.name, s.phyID, s.req, len(body), s.rsp, to)
		if err := m.awaitP5(ctx, conn, s.rsp, to); err != nil {
			m.log.Warnf("[p5] procedure failed from=OAI-PNF to=DU-VNF step=%s phy_id=%d expected_response=0x%04x elapsed=%s response_guard=%s cause=%v impact=PHY-startup-incomplete", s.name, s.phyID, s.rsp, time.Since(started), to, err)
			return fmt.Errorf("%s: %w", s.name, err)
		}
		m.log.Infof("[p5] procedure complete from=OAI-PNF to=DU-VNF step=%s phy_id=%d request_msg_id=0x%04x response_msg_id=0x%04x request_body_bytes=%d response_guard=%s elapsed=%s",
			s.name, s.phyID, s.req, s.rsp, len(body), to, time.Since(started))
	}

	m.log.Infof("[p5] PHY RUNNING: complete PNF_PARAM→PNF_CONFIG→PNF_START→PARAM→CONFIG→START ladder accepted; phy_id=%d pnf_phy_id=%d p7_vnf=%s:%d timing_window=%d timing_mode=%#02x timing_period=%d",
		m.cfg.PhyID, m.cfg.PNFPhyID, m.cfg.P7VNFAddr, m.cfg.P7VNFPort,
		m.cfg.TimingWindow, m.cfg.TimingInfoMode, m.cfg.TimingInfoPeriod)
	if m.onRunning != nil {
		m.onRunning()
	}
	m.running.Store(true)

	// Stay on the association for ERROR.ind / STOP.ind until it drops.
	for {
		frame, err := conn.Recv(ctx)
		if err != nil {
			return err
		}
		// link.Recv must never represent peer close as an empty frame.
		// Keep this defensive check at the protocol boundary as well as
		// SCTPConn: otherwise a broken link spins and floods operational
		// logs with an undecodable-frame warning after the PNF exits.
		if len(frame) == 0 {
			return io.ErrUnexpectedEOF
		}
		h, body, err := oaiwire.DecodeP5(frame)
		if err != nil {
			m.log.Warnf("[p5] undecodable frame post-start: %v", err)
			continue
		}
		switch h.MsgID {
		case oaiwire.WireStopInd:
			m.running.Store(false)
			m.log.Warnf("[p5] STOP.indication received from=OAI-PNF to=DU-VNF; radio readiness withdrawn")
		case oaiwire.WireErrorInd:
			m.running.Store(false)
			m.log.Errorf("[p5] ERROR.indication body=%x", body)
		default:
			m.log.Infof("[p5] post-start msg 0x%04x len %d", h.MsgID, h.Length)
		}
	}
}

// awaitP5 reads until the wanted response arrives, tolerating
// interleaved messages, bounded by the given timeout.
func (m *Manager) awaitP5(ctx context.Context, conn link, want uint16, timeout time.Duration) error {
	deadline, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		frame, err := conn.Recv(deadline)
		if err != nil {
			return fmt.Errorf("await 0x%04x: %w", want, err)
		}
		h, body, err := oaiwire.DecodeP5(frame)
		if err != nil {
			m.log.Warnf("[p5] undecodable frame: %v", err)
			continue
		}
		switch h.MsgID {
		case want:
			return nil
		case oaiwire.WireErrorInd:
			return fmt.Errorf("await 0x%04x: ERROR.indication body=%x", want, body)
		default:
			m.log.Debugf("[p5] skipping msg 0x%04x while awaiting 0x%04x", h.MsgID, want)
		}
	}
}

// buildConfigBody builds CONFIG.request from the resolved cell plus the
// manager-owned nFAPI transport and timing parameters. Nothing is replayed,
// patched, defaulted, or partially overlaid.
func (m *Manager) buildConfigBody() ([]byte, error) {
	if net.ParseIP(m.cfg.P7VNFAddr) == nil || net.ParseIP(m.cfg.P7VNFAddr).To4() == nil {
		return nil, fmt.Errorf("bad P7 VNF addr %q", m.cfg.P7VNFAddr)
	}
	if m.cfg.P7VNFPort == 0 {
		return nil, fmt.Errorf("bad P7 VNF port 0")
	}
	c, err := m.CellParams()
	if err != nil {
		return nil, err
	}
	c.P7VNFAddr = m.cfg.P7VNFAddr
	c.P7VNFPort = m.cfg.P7VNFPort
	c.TimingWindow = m.cfg.TimingWindow
	c.TimingInfoMode = m.cfg.TimingInfoMode
	c.TimingInfoPeriod = m.cfg.TimingInfoPeriod
	// The cell the PHY is told to run, in the units of the TLVs (kHz, MHz,
	// enums): the DL frequency here is the carrier the L1 tunes to and the
	// value a test UE must be started on; the rest is what SIB1 must agree
	// with (CheckAgainstSIB1).
	if m.log != nil {
		m.log.Infof("[p5] CONFIG.request cell from=DU-VNF to=OAI-PNF dl_frequency_khz=%d dl_bandwidth_mhz=%d ul_frequency_khz=%d ul_bandwidth_mhz=%d dl_grid_size=%d scs_common=%d phy_cell_id=%d frame_duplex_type=%d tdd_period=%d ssb_offset_point_a=%d ssb_period=%d ssb_subcarrier_offset=%d bch_payload_flag=%d prach_config_index=%d prach_root_sequence_index=%d prach_zero_corr_conf=%d num_prach_fd_occasions=%d num_tx_ant=%d num_rx_ant=%d p7_vnf=%s:%d timing_window=%d",
			c.DLFrequencyKHz, c.DLBandwidthMHz, c.ULFrequencyKHz, c.ULBandwidthMHz, c.DLGridSize, c.SCSCommon, c.PhysCellID, c.FrameDuplexType, c.TDDPeriod, c.SSBOffsetPointA, c.SSBPeriod, c.SSBSubcarrierOffset, c.BCHPayloadFlag, c.PRACHConfigIndex, c.PRACHRootSequenceIndex, c.PRACHZeroCorrConf, c.NumPRACHFdOccasions, c.NumTxAnt, c.NumRxAnt, c.P7VNFAddr, c.P7VNFPort, c.TimingWindow)
	}
	return BuildConfigRequest(c), nil
}

// CellParams returns the exact cell-owned parameters this manager places in
// CONFIG.request, before manager-owned transport and timing fields are added.
func (m *Manager) CellParams() (CellParams, error) {
	c, err := CellParamsFrom(m.cfg.Cell)
	if err != nil {
		return CellParams{}, err
	}
	c.BCHPayloadFlag = m.cfg.BCHPayloadFlag
	c.MIB = m.cfg.MIB
	c.BeamIDs = append([]uint8(nil), m.cfg.BeamIDs...)
	c.RSSIMeasurement = m.cfg.RSSIMeasurement
	c.VendorTagF002 = m.cfg.VendorTagF002
	c.VendorTagA002 = m.cfg.VendorTagA002
	return c, nil
}

// CheckAgainstSIB1 reports the RACH parameters where the PHY was
// configured differently from what SIB1 tells the UE.
//
// bridge.CheckRACHConfig covers SIB1 against the C SCHEDULER. This
// covers SIB1 against the PHY, which is a different copy and was the
// one nothing checked.
func (m *Manager) CheckAgainstSIB1(toUE map[string]int64) []string {
	c, err := m.CellParams()
	if err != nil {
		return []string{err.Error()}
	}
	var bad []string
	cmp := func(name string, ue, phy int64) {
		if ue != phy {
			bad = append(bad, fmt.Sprintf(
				"%s: SIB1 tells the UE %d, the CONFIG.request gives the "+
					"PHY %d", name, ue, phy))
		}
	}
	cmp("prach-ConfigurationIndex", toUE["prach-config-index"],
		int64(c.PRACHConfigIndex))
	cmp("zeroCorrelationZoneConfig", toUE["zero-corr-zone"],
		int64(c.PRACHZeroCorrConf))
	cmp("prach-RootSequenceIndex", toUE["root-sequence-index"],
		int64(c.PRACHRootSequenceIndex))
	cmp("restrictedSetConfig", toUE["restricted-set-config"],
		int64(c.RestrictedSetConfig))
	cmp("msg1-SubcarrierSpacing", toUE["msg1-scs"],
		int64(c.PRACHSubCSpacing))

	// numRootSequences is not signalled to the UE -- the UE derives it
	// from zeroCorrelationZoneConfig. So the check is that OUR value is
	// the one that derivation produces: if it is not, the PHY builds a
	// different set of sequences from the ones the UE transmits, and
	// over rfsim there is no channel to blame for the mismatch.
	if c.PRACHSequenceLength != 0 {
		if want := NumRootSequences(int(toUE["zero-corr-zone"]), 139); want > 0 &&
			int(c.NumRootSequences) != want {
			bad = append(bad, fmt.Sprintf(
				"numRootSequences: the PHY is given %d, but "+
					"zeroCorrelationZoneConfig %d needs %d "+
					"(TS 38.211 6.3.3.1); the two ends would build "+
					"different preamble sequences",
				c.NumRootSequences, toUE["zero-corr-zone"], want))
		}
	}
	return bad
}
