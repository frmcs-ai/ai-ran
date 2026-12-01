// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Ph 65 — F1 downlink delivery sink: the missing wire between the
// F1AP handlers (which decode DL RRC / Paging / SI Delivery from the
// CU) and the C data path (which emits them toward the UE). Before
// this, all three were decoded and dropped.
package main

import (
	"fmt"
	"net"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/odu/internal/bridge"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
	"github.com/mmt/mmt-studio-gnb/odu/internal/f1ap"
)

// f1DownlinkSink implements f1ap.DLRRCHandler, f1ap.PagingHandler and
// f1ap.SIDeliveryHandler on top of the bridge cgo surface.
type f1DownlinkSink struct {
	log logpkg.Logger
	// oai: the oai-pnf peer profile is active — route DL RRC through the
	// slot-clocked DL SRB emitter instead of the cmd_ring pipe.
	oai     bool
	crnti   func(duUEID f1ap.UEID) (uint16, bool)
	otherSI map[uint8]siDeliveryTarget
}

// siDeliveryTarget maps every configured SIB type to the one SI message
// containing it. A message containing multiple SIBs still has one DU-C
// storage key and one physical window.
type siDeliveryTarget struct {
	broadcastType uint8
	schedule      bridge.SISchedule
}

// OnDLRRC pushes the CU's RRC container into the DL pipeline on the
// UE's SRB (TS 38.473 §8.4.2 → C MAC/RLC via gnb_up_dl_srb_pdu).
func (s f1DownlinkSink) OnDLRRC(duUEID f1ap.UEID, srbID uint8, container []byte) {
	if s.oai && s.crnti != nil {
		// oai-pnf: the UE is a real OAI UE on SRB1 RLC-AM. Frame + wrap in
		// C and stage for the PNF-clocked DL SRB emitter (see DLSRBRRC).
		if rnti, ok := s.crnti(duUEID); ok {
			if srbID == 0 {
				// SRB 0 = the CU's RRCSetup answering this UE's
				// RRCSetupRequest: it is Msg4, not a connected-mode SRB
				// TB — the MAC must carry it with the Contention
				// Resolution Identity CE on the RA search space
				// (TS 38.321 §5.1.5), so it goes down the Msg4 path.
				if err := bridge.Msg4FromCU(rnti, container); err != nil {
					s.log.Warnf("[main] Msg4 from CU ue=%d: %v", duUEID, err)
					return
				}
				s.log.Infof("[main] Msg4 (CU RRCSetup) → MAC ue=%d c-rnti=%#04x bytes=%d", duUEID, rnti, len(container))
				return
			}
			if err := bridge.DLSRBRRC(uint32(duUEID), rnti, srbID, container); err != nil {
				s.log.Warnf("[main] DL RRC (oai) ue=%d srb=%d: %v", duUEID, srbID, err)
				return
			}
			s.log.Infof("[main] DL RRC → DL SRB emitter ue=%d c-rnti=%#04x srb=%d bytes=%d", duUEID, rnti, srbID, len(container))
			return
		}
		s.log.Warnf("[main] DL RRC (oai) ue=%d: no C-RNTI bound; dropping", duUEID)
		return
	}
	if err := bridge.DLRRCMessage(uint32(duUEID), srbID, container); err != nil {
		s.log.Warnf("[main] DL RRC ue=%d srb=%d: %v", duUEID, srbID, err)
		return
	}
	s.log.Infof("[main] DL RRC → C DL pipe ue=%d srb=%d bytes=%d", duUEID, srbID, len(container))
}

// pagingDRXFrames projects the checked-in F1AP-IEs.asn PagingDRX root enum.
// Extension values are not silently treated as one of the four root choices.
func pagingDRXFrames(pagingDRX int64) (uint16, bool) {
	switch pagingDRX {
	case 0:
		return 32, true
	case 1:
		return 64, true
	case 2:
		return 128, true
	case 3:
		return 256, true
	default:
		return 0, false
	}
}

// OnPaging queues the page for the scheduler (plan_paging_add): it goes
// out in the UE's paging occasion as a PCCH-Message Paging record,
// encoded by the generated RRC codec (bridge.PagingEncoder), under the
// P-RNTI. The UE's own cycle is the Paging DRX when given (absent: the
// cell's default alone decides, TS 38.304 7.1).
func (s f1DownlinkSink) OnPaging(req f1ap.PagingRequest) error {
	drxRF := uint16(0)
	if req.DRX >= 0 {
		f, ok := pagingDRXFrames(req.DRX)
		if !ok {
			return fmt.Errorf("Paging DRX enum %d is outside the checked-in F1AP root", req.DRX)
		}
		drxRF = f
	}
	if !req.HasIndex {
		return fmt.Errorf("Paging carries no UE Identity Index value")
	}
	return bridge.PagingAdd(req.IdentityIndex, drxRF, req.CNIdentity, req.Identity, req.NonThreeGPP)
}

// OnSIDelivery enables periodic BCCH broadcast of the requested SI type.
// Local TS 38.473 v19.3.0 clause 8.6.1 says that, upon the command, the
// gNB-DU shall broadcast the requested SystemInformation messages,
// including Other SI. A type absent from the explicit local schedule fails
// closed; no cadence is invented for the CU's request.
func (s f1DownlinkSink) OnSIDelivery(siType int64, _ []byte) {
	if siType < 1 || siType > 32 {
		return
	}
	target, ok := s.otherSI[uint8(siType)]
	if !ok {
		s.log.Warnf("[main] SI broadcast type=%d requested but is absent from sib.other_si", siType)
		return
	}
	if err := bridge.SIBroadcast(
		target.broadcastType, true, nil, &target.schedule); err != nil {
		s.log.Warnf("[main] SI broadcast type=%d: %v", siType, err)
	}
}

// f1DRBTunnelSink implements f1ap.DRBTunnelHandler: on a DRB setup the DU
// allocates its own F1-U TEID and binds the CU-UP's remote endpoint, so the
// C service_ul path forwards each reassembled UL DRB SDU as a G-PDU on F1-U.
type f1DRBTunnelSink struct {
	log                  logpkg.Logger
	crnti                func(duUEID f1ap.UEID) (uint16, bool)
	logicalChannelPolicy config.DRBLogicalChannelPolicy
	rlcPolicy            config.DRBRLCPolicy
	schedulingRequestID  int64
	f1uEnabled           bool
	f1uPeerPort          uint16
	f1uLocalAddr         []byte
}

func configuredF1UAddress(endpoint string) []byte {
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	if v4 := ip.To4(); v4 != nil {
		return append([]byte(nil), v4...)
	}
	return append([]byte(nil), ip.To16()...)
}

// OnDRBRelease releases a DRB the CU names in DRBs to Be Released (TS 38.473
// 8.3.4): its RLC entity with its logical channel in the scheduler (TS 38.322
// 5.1.3; plan_on_lch_release) and its F1-U tunnel. The LCID is the one
// OnDRBSetup gave it (the logical-channel policy maps DRB to LCID).
func (s f1DRBTunnelSink) OnDRBRelease(duUEID f1ap.UEID, drbID uint8) (uint8, error) {
	lcid, err := s.logicalChannelPolicy.ResolveLCID(drbID)
	if err != nil {
		return 0, fmt.Errorf("logical-channel mapping: %w", err)
	}
	if err := bridge.RRCRLCRelease(uint32(duUEID), lcid); err != nil {
		return 0, fmt.Errorf("release RLC entity: %w", err)
	}
	if err := bridge.TEIDReleaseUEDRB(uint32(duUEID), drbID); err != nil {
		s.log.Warnf("[main] DRB %d F1-U tunnel release (ue=%d): %v", drbID, duUEID, err)
	}
	s.log.Infof("[main] DRB %d (LCID %d) released (ue=%d)", drbID, lcid, duUEID)
	return lcid, nil
}

// OnDRBSetup applies RLC, scheduler QoS, and F1-U state as one fail-closed
// bearer transaction. Local TS 38.473 clause 9.3.1.27 defines the F1 RLC-mode
// domain and local TS 38.322 clause 5.1.1 requires entity establishment on the
// upper-layer request. TS 38.321 clause 5.4.3.1 defines the logical-channel
// priority/PBR/BSD behavior. Actual values come only from validated local
// configuration; unsupported modes and unavailable F1-U are errors.
func (s f1DRBTunnelSink) OnDRBSetup(setup f1ap.DRBSetup) (*f1ap.DRBSetupResult, error) {
	if !s.f1uEnabled {
		return nil, fmt.Errorf("F1-U is disabled by gtpu.f1u_bind_addr")
	}
	if len(s.f1uLocalAddr) != 4 && len(s.f1uLocalAddr) != 16 {
		return nil, fmt.Errorf("F1-U local transport address is invalid")
	}
	if len(setup.Tunnels) != 1 {
		return nil, fmt.Errorf("exactly one F1-U tunnel is supported, got %d", len(setup.Tunnels))
	}
	rnti, ok := s.crnti(setup.DUUEID)
	if !ok {
		return nil, fmt.Errorf("no C-RNTI is bound to DU UE %d", setup.DUUEID)
	}
	lcid, err := s.logicalChannelPolicy.ResolveLCID(setup.DRBID)
	if err != nil {
		return nil, fmt.Errorf("logical-channel mapping: %w", err)
	}
	qos, err := s.logicalChannelPolicy.Resolve(setup.DRBID, setup.FiveQI, setup.GBRDLKbps)
	if err != nil {
		return nil, fmt.Errorf("logical-channel QoS: %w", err)
	}
	var modeName string
	var bridgeMode uint8
	switch setup.RLCMode {
	case f1ap.RLCModeAM:
		modeName, bridgeMode = config.DRBRLCModeAM, bridge.RLCModeAM
	case f1ap.RLCModeUMBidirectional:
		modeName, bridgeMode = config.DRBRLCModeUMBidirectional, bridge.RLCModeUM
	default:
		return nil, fmt.Errorf("F1 RLC mode %s is not implemented by the bidirectional DRB data path", setup.RLCMode.String())
	}
	rlc, err := s.rlcPolicy.Resolve(modeName)
	if err != nil {
		return nil, fmt.Errorf("RLC profile: %w", err)
	}
	radioBearer, err := buildDRBRLCBearer(setup.DRBID, lcid, s.schedulingRequestID, qos, rlc)
	if err != nil {
		return nil, fmt.Errorf("UE RLC bearer configuration: %w", err)
	}
	if err := bridge.RRCRLCEstablish(uint32(setup.DUUEID), lcid, bridgeMode,
		rlc.SNFieldLength, rlc.TReassemblyMS, rlc.TPollRetransmitMS,
		rlc.TStatusProhibitMS, rlc.PollPDU, rlc.PollByteBytes,
		rlc.MaxRetxThreshold); err != nil {
		return nil, fmt.Errorf("establish RLC entity: %w", err)
	}
	runRollback := true
	defer func() {
		if runRollback {
			if releaseErr := bridge.RRCRLCRelease(uint32(setup.DUUEID), lcid); releaseErr != nil {
				s.log.Errorf("[main] DRB %d RLC rollback failed (ue=%d): %v", setup.DRBID, setup.DUUEID, releaseErr)
			}
		}
	}()

	tunnel := setup.Tunnels[0]
	local := bridge.TEIDAlloc(uint32(setup.DUUEID), setup.DRBID)
	if local == 0 {
		return nil, fmt.Errorf("F1-U TEID allocation failed")
	}
	if err := bridge.TEIDBindRemote(local, tunnel.RemoteTEID, tunnel.PeerAddr, s.f1uPeerPort); err != nil {
		if releaseErr := bridge.TEIDRelease(local); releaseErr != nil {
			s.log.Errorf("[main] DRB %d TEID rollback failed (teid=%#x): %v", setup.DRBID, local, releaseErr)
		}
		return nil, fmt.Errorf("bind F1-U remote: %w", err)
	}
	if err := bridge.LCHQoS(uint32(setup.DUUEID), rnti,
		qos.LCID, qos.LCG, qos.Priority, qos.PBRKbps,
		qos.BucketSizeDurationMS, setup.FiveQI, setup.QFI,
		setup.SST, setup.SDPresent, setup.SD); err != nil {
		if releaseErr := bridge.TEIDRelease(local); releaseErr != nil {
			s.log.Errorf("[main] DRB %d TEID rollback failed (teid=%#x): %v", setup.DRBID, local, releaseErr)
		}
		return nil, fmt.Errorf("configure logical-channel QoS: %w", err)
	}
	runRollback = false
	s.log.Infof("[main] DRB %d -> LCID %d configured: mode=%s sn=%d 5QI=%d lcg=%d prio=%d pbr=%dkbps; DU teid=%#x -> CU-UP %s:%d teid=%#x (ue=%d c-rnti=%#04x)",
		setup.DRBID, lcid, modeName, rlc.SNFieldLength, setup.FiveQI, qos.LCG,
		qos.Priority, qos.PBRKbps, local, tunnel.PeerAddr, s.f1uPeerPort,
		tunnel.RemoteTEID, setup.DUUEID, rnti)
	return &f1ap.DRBSetupResult{RLCBearer: *radioBearer, LocalTEID: local, LocalAddr: append([]byte(nil), s.f1uLocalAddr...)}, nil
}
