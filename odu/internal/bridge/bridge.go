// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

// #cgo CFLAGS: -I${SRCDIR}/../../c/include
// #cgo LDFLAGS: -L${SRCDIR}/../../c/build -loduup -lpthread -lm
// #include <stdint.h>
// #include <stdlib.h>
// #include "up_api.h"
// #include "events.h"
// #include "common.h"
// #include "rlc.h"
// #include "mac.h"
// #include "gtp.h"
// #include "gnb_cell.h"
// #include "nfapi/nfapi_p7.h"
import "C"

import (
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/mmt/mmt-studio-gnb/odu/internal/sib"
)

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Config is handed to C at init.
type Config struct {
	MaxUEs         uint32
	HARQProcesses  uint32
	RALoadWindowMS uint32
	// Ring depths are deployment values and must be non-zero powers of two.
	CmdRingSlots   uint32
	EventRingSlots uint32

	SlotRingSlots             uint32
	F1URxRingSlots            uint32
	L2MaxCatchupSlots         uint16
	WorkerIdleSleepUS         uint32
	ShutdownDrainTimeoutMS    uint32
	ShutdownDrainPollUS       uint32
	F1UDDDSPeriodMS           uint32
	F1UDesiredBufferBytes     uint32
	GTPKeepaliveEnabled       bool
	GTPKeepalivePollMS        uint32
	GTPKeepaliveEchoPeriodMS  uint32
	GTPKeepaliveMissThreshold uint32
	// External nFAPI P7 transport (SCF 222.10 §4.2). When NFAPIExternal
	// is set the C nFAPI I/O thread bridges tx_ring/rx_ring to a real
	// PHY/PNF over UDP at NFAPIPeerAddr:NFAPIPeerPort, binding on
	// NFAPIBindAddr:NFAPIBindPort. When false, the explicitly configured
	// internal-PHY simulator consumes the same typed P7 frames.
	NFAPIExternal bool
	NFAPIPeerAddr string
	NFAPIPeerPort uint16
	NFAPIBindAddr string
	NFAPIBindPort uint16

	// NFAPIOAIProfile switches the external P7 seam to the oai-pnf
	// peer dialect: frames are re-framed to OAI's 18-byte header
	// (sequence + checksum + timestamp) on egress and unwrapped on
	// ingress, TIMING_INFO is absorbed, and SLOT.indication from the
	// PNF drives the L2 slot clock (docs/oai-pnf-profile-design.md §3).
	NFAPIOAIProfile bool
	// Peer PHY capabilities are explicit deployment choices. False is a valid
	// fail-closed choice; the typed config boundary separately proves that all
	// three keys were present.
	NFAPIPhySupportsSRS        bool
	NFAPIPhySupportsCSIRS      bool
	NFAPIPhySupportsPRS        bool
	NFAPIPhySupportsPUCCH      bool
	NFAPIPhySupportsUCIOnPUSCH bool
	NFAPIPhySupportsDFTSOFDM   bool
	NFAPIPhyPUSCHMaxPTRSPorts  int64
	// Local diagnostic cadence. Zero disables the corresponding log stream.
	OAIStatsLogPeriodFrames  uint16
	EmitTimingLogEveryErrors uint32

	// MAC-vs-OTA timing and window are required for every profile: on
	// SLOT.indication N the MAC schedules N + SlotAdvance. The C layer has
	// no deployment timing defaults.
	NFAPISlotAdvance          uint16
	NFAPITimingWindow         uint8
	NFAPIPhyID                uint16
	NFAPIInternalMu           uint8
	NFAPIInternalULK2Min      uint16
	NFAPIInternalPendingSlots uint16
}

// Init initialises the C user plane. Allocates CP<->UP rings and the
// UP->CP eventfd. Must be called exactly once before LaunchWorkers.
func Init(cfg Config) error {
	if cfg.MaxUEs == 0 || cfg.HARQProcesses == 0 || cfg.RALoadWindowMS == 0 {
		return fmt.Errorf("bridge: max UEs, HARQ processes, and RA load window are required")
	}
	if !powerOfTwo(cfg.CmdRingSlots) || !powerOfTwo(cfg.EventRingSlots) {
		return fmt.Errorf("bridge: cmd/event ring slots must be non-zero powers of two")
	}
	if cfg.NFAPIOAIProfile && !powerOfTwo(cfg.SlotRingSlots) {
		return fmt.Errorf("bridge: slot ring slots must be a non-zero power of two for oai-pnf")
	}
	if cfg.NFAPIPhyID == 0 {
		return fmt.Errorf("bridge: nfapi phy ID must be non-zero")
	}
	if cfg.NFAPIInternalMu > 4 {
		return fmt.Errorf("bridge: internal-PHY numerology must be in [0,4]")
	}
	if cfg.NFAPITimingWindow == 0 {
		return fmt.Errorf("bridge: nfapi timing window must be non-zero")
	}
	if cfg.NFAPISlotAdvance == 0 || cfg.NFAPISlotAdvance >= uint16(cfg.NFAPITimingWindow) {
		return fmt.Errorf("bridge: nfapi slot advance must be in [1,timing window)")
	}
	if cfg.OAIStatsLogPeriodFrames > 1024 {
		return fmt.Errorf("bridge: OAI stats log period must be zero or in [1,1024] frames")
	}
	if cfg.NFAPIInternalULK2Min > uint16(cfg.NFAPITimingWindow) {
		return fmt.Errorf("bridge: internal-PHY K2 exceeds timing window")
	}
	if cfg.NFAPIExternal && cfg.NFAPIInternalPendingSlots != 0 {
		return fmt.Errorf("bridge: internal-PHY pending slots must be zero for external P7")
	}
	if !cfg.NFAPIExternal && cfg.NFAPIInternalPendingSlots == 0 {
		return fmt.Errorf("bridge: internal-PHY pending capacity must be non-zero")
	}
	if !powerOfTwo(cfg.F1URxRingSlots) {
		return fmt.Errorf("bridge: F1-U RX ring slots must be a non-zero power of two")
	}
	if cfg.L2MaxCatchupSlots == 0 || cfg.L2MaxCatchupSlots > 1024 {
		return fmt.Errorf("bridge: L2 max catch-up slots must be in [1,1024]")
	}
	if cfg.WorkerIdleSleepUS == 0 || cfg.WorkerIdleSleepUS > 1_000_000 {
		return fmt.Errorf("bridge: worker idle sleep must be in [1,1000000] us")
	}
	if cfg.ShutdownDrainTimeoutMS == 0 || cfg.ShutdownDrainTimeoutMS > 60_000 {
		return fmt.Errorf("bridge: shutdown drain timeout must be in [1,60000] ms")
	}
	if cfg.ShutdownDrainPollUS == 0 || cfg.ShutdownDrainPollUS > 1_000_000 ||
		uint64(cfg.ShutdownDrainPollUS) > uint64(cfg.ShutdownDrainTimeoutMS)*1000 {
		return fmt.Errorf("bridge: shutdown drain poll must be in [1,1000000] us and not exceed the timeout")
	}
	if cfg.F1UDDDSPeriodMS == 0 || cfg.F1UDDDSPeriodMS > 60_000 {
		return fmt.Errorf("bridge: F1-U DDDS period must be in [1,60000] ms")
	}
	if cfg.F1UDesiredBufferBytes == 0 {
		return fmt.Errorf("bridge: F1-U desired buffer must be non-zero")
	}
	if cfg.GTPKeepaliveEnabled {
		if cfg.GTPKeepalivePollMS == 0 || cfg.GTPKeepalivePollMS > 60_000 ||
			cfg.GTPKeepaliveEchoPeriodMS < 60_000 || cfg.GTPKeepaliveEchoPeriodMS > 86_400_000 ||
			cfg.GTPKeepaliveMissThreshold == 0 || cfg.GTPKeepaliveMissThreshold > 255 {
			return fmt.Errorf("bridge: enabled GTP-U keepalive requires poll 1..60000 ms, echo 60000..86400000 ms, and miss threshold 1..255")
		}
	} else if cfg.GTPKeepalivePollMS != 0 || cfg.GTPKeepaliveEchoPeriodMS != 0 || cfg.GTPKeepaliveMissThreshold != 0 {
		return fmt.Errorf("bridge: disabled GTP-U keepalive requires zero poll, echo period, and miss threshold")
	}
	if cfg.NFAPIExternal {
		if net.ParseIP(cfg.NFAPIBindAddr) == nil || net.ParseIP(cfg.NFAPIPeerAddr) == nil {
			return fmt.Errorf("bridge: external nFAPI bind and peer addresses must be IP literals")
		}
		if cfg.NFAPIBindPort == 0 || cfg.NFAPIPeerPort == 0 {
			return fmt.Errorf("bridge: external nFAPI bind and peer ports must be non-zero")
		}
		if len(cfg.NFAPIBindAddr) > 45 || len(cfg.NFAPIPeerAddr) > 45 {
			return fmt.Errorf("bridge: external nFAPI address exceeds 45 bytes")
		}
	}
	cc := C.gnb_up_config_t{
		max_ues:                         C.uint32_t(cfg.MaxUEs),
		harq_processes:                  C.uint32_t(cfg.HARQProcesses),
		ra_load_window_ms:               C.uint32_t(cfg.RALoadWindowMS),
		cmd_ring_slots:                  C.uint32_t(cfg.CmdRingSlots),
		event_ring_slots:                C.uint32_t(cfg.EventRingSlots),
		nfapi_slot_ring_slots:           C.uint32_t(cfg.SlotRingSlots),
		f1u_rx_ring_slots:               C.uint32_t(cfg.F1URxRingSlots),
		l2_max_catchup_slots:            C.uint16_t(cfg.L2MaxCatchupSlots),
		worker_idle_sleep_us:            C.uint32_t(cfg.WorkerIdleSleepUS),
		shutdown_drain_timeout_ms:       C.uint32_t(cfg.ShutdownDrainTimeoutMS),
		shutdown_drain_poll_us:          C.uint32_t(cfg.ShutdownDrainPollUS),
		f1u_ddds_period_ms:              C.uint32_t(cfg.F1UDDDSPeriodMS),
		f1u_desired_buffer_bytes:        C.uint32_t(cfg.F1UDesiredBufferBytes),
		gtp_keepalive_enabled:           C.uint8_t(boolToInt(cfg.GTPKeepaliveEnabled)),
		gtp_keepalive_poll_ms:           C.uint32_t(cfg.GTPKeepalivePollMS),
		gtp_keepalive_echo_period_ms:    C.uint32_t(cfg.GTPKeepaliveEchoPeriodMS),
		gtp_keepalive_miss_threshold:    C.uint32_t(cfg.GTPKeepaliveMissThreshold),
		nfapi_timing_window:             C.uint8_t(cfg.NFAPITimingWindow),
		nfapi_slot_advance:              C.uint16_t(cfg.NFAPISlotAdvance),
		nfapi_phy_id:                    C.uint16_t(cfg.NFAPIPhyID),
		nfapi_internal_mu:               C.uint8_t(cfg.NFAPIInternalMu),
		nfapi_internal_ul_k2_min:        C.uint16_t(cfg.NFAPIInternalULK2Min),
		nfapi_internal_pending_entries:  C.uint16_t(cfg.NFAPIInternalPendingSlots),
		nfapi_phy_supports_srs:          C.uint8_t(boolToInt(cfg.NFAPIPhySupportsSRS)),
		nfapi_phy_supports_csi_rs:       C.uint8_t(boolToInt(cfg.NFAPIPhySupportsCSIRS)),
		nfapi_phy_supports_prs:          C.uint8_t(boolToInt(cfg.NFAPIPhySupportsPRS)),
		nfapi_phy_supports_pucch:        C.uint8_t(boolToInt(cfg.NFAPIPhySupportsPUCCH)),
		nfapi_phy_supports_uci_on_pusch: C.uint8_t(boolToInt(cfg.NFAPIPhySupportsUCIOnPUSCH)),
		nfapi_phy_supports_dfts_ofdm:    C.uint8_t(boolToInt(cfg.NFAPIPhySupportsDFTSOFDM)),
		nfapi_phy_pusch_max_ptrs_ports:  C.uint8_t(cfg.NFAPIPhyPUSCHMaxPTRSPorts),
		oai_stats_log_period_frames:     C.uint16_t(cfg.OAIStatsLogPeriodFrames),
		emit_timing_log_every_errors:    C.uint32_t(cfg.EmitTimingLogEveryErrors),
	}
	if cfg.NFAPIExternal {
		cc.nfapi_external = 1
		cc.nfapi_bind_port = C.uint16_t(cfg.NFAPIBindPort)
		cc.nfapi_peer_port = C.uint16_t(cfg.NFAPIPeerPort)
		for i := 0; i < len(cfg.NFAPIBindAddr); i++ {
			cc.nfapi_bind_addr[i] = C.char(cfg.NFAPIBindAddr[i])
		}
		for i := 0; i < len(cfg.NFAPIPeerAddr); i++ {
			cc.nfapi_peer_addr[i] = C.char(cfg.NFAPIPeerAddr[i])
		}
		if cfg.NFAPIOAIProfile {
			cc.nfapi_oai_profile = 1
			cc.nfapi_timing_window = C.uint8_t(cfg.NFAPITimingWindow)
		}
		// Fixed-size address arrays retain a trailing
		// byte NUL — the array is zero-initialised by the struct
	}
	rc := C.gnb_up_init(&cc)
	if rc != 0 {
		return fmt.Errorf("gnb_up_init: rc=%d", int(rc))
	}
	alive.Store(true)
	return nil
}

// LaunchWorkers spawns the C CP-IPC worker pthread.
func LaunchWorkers() error {
	rc := C.gnb_up_launch_workers()
	if rc != 0 {
		return fmt.Errorf("gnb_up_launch_workers: rc=%d", int(rc))
	}
	return nil
}

func powerOfTwo(v uint32) bool { return v != 0 && v&(v-1) == 0 }

// Shutdown stops the worker thread and tears down rings.
func Shutdown() {
	alive.Store(false)
	C.gnb_up_shutdown()
}

// alive tracks whether the C runtime is between Init and Shutdown —
// the data-path leg of the aggregated /healthz (Ph 68).
var alive atomic.Bool

// Alive reports whether the C data-path runtime is up.
func Alive() bool { return alive.Load() }

// eventFD returns the eventfd the drain goroutine blocks on.
func eventFD() int {
	return int(C.gnb_up_event_fd())
}

// drainOne pulls one event off the UP->CP ring into buf.
// Returns nLen, ok; ok=false means ring was empty.
func drainOne(buf []byte) (uint32, bool) {
	if len(buf) == 0 {
		return 0, false
	}
	var out C.uint32_t
	rc := C.gnb_up_event_drain(
		unsafe.Pointer(&buf[0]),
		C.uint32_t(len(buf)),
		&out,
	)
	if rc != 0 {
		return 0, false
	}
	return uint32(out), true
}

// Ping enqueues CMD_PING. The CP-IPC worker will post an EV_PONG with
// the same nonce onto the event ring; the drain goroutine will then
// dispatch it.
func Ping(nonce uint32) error {
	rc := C.gnb_up_ping(C.uint32_t(nonce))
	if rc != 0 {
		return fmt.Errorf("gnb_up_ping: rc=%d", int(rc))
	}
	return nil
}

// UEContextSetup enqueues a CP->UP command to create a UE context.
// Acknowledgment arrives as an EV_UE_CONTEXT_SETUP_COMPLETE event on
// the drain goroutine with the matching ue_id and a result code
// (0 success, -EEXIST if already active, -E2BIG if cfg too large).
//
// cfg is copied by C before this call returns — safe to mutate the
// slice afterwards.
func UEContextSetup(ueID uint32, cfg []byte) error {
	var p unsafe.Pointer
	if len(cfg) > 0 {
		p = unsafe.Pointer(&cfg[0])
	}
	rc := C.gnb_up_ue_context_setup(C.uint32_t(ueID), p, C.size_t(len(cfg)))
	if rc != 0 {
		return fmt.Errorf("gnb_up_ue_context_setup: rc=%d", int(rc))
	}
	return nil
}

// UEContextRelease enqueues a CP->UP command to tear down a UE
// context. Ack arrives as EV_UE_CONTEXT_RELEASE_COMPLETE.
func UEContextRelease(ueID uint32) error {
	rc := C.gnb_up_ue_context_release(C.uint32_t(ueID))
	if rc != 0 {
		return fmt.Errorf("gnb_up_ue_context_release: rc=%d", int(rc))
	}
	ueStatsDrop(ueID)
	return nil
}

// NFAPITX injects one complete typed SCF P7 frame for codec/transport
// tests. Production producers use the same eight-octet-header encoders.
func NFAPITX(frame []byte) error {
	var p unsafe.Pointer
	if len(frame) > 0 {
		p = unsafe.Pointer(&frame[0])
	}
	rc := C.gnb_up_nfapi_tx(p, C.size_t(len(frame)))
	if rc != 0 {
		return fmt.Errorf("gnb_up_nfapi_tx: rc=%d", int(rc))
	}
	return nil
}

// DLSDU injects a downlink SDU into the L2 pipeline:
// PDCP -> RLC -> MAC -> typed nFAPI. In internal-PHY mode the resulting
// TX_Data.req produces a typed RX_Data.ind for test observation.
func DLSDU(ueID uint32, drbID, lcid uint8, sdu []byte) error {
	var p unsafe.Pointer
	if len(sdu) > 0 {
		p = unsafe.Pointer(&sdu[0])
	}
	rc := C.gnb_up_dl_sdu(
		C.uint32_t(ueID),
		C.uint8_t(drbID),
		C.uint8_t(lcid),
		p,
		C.size_t(len(sdu)),
	)
	if rc != 0 {
		return fmt.Errorf("gnb_up_dl_sdu: rc=%d", int(rc))
	}
	noteDLSDU(ueID, len(sdu))
	return nil
}

// HARQFeedback injects a simulated HARQ ACK or NACK for the given
// (ueID, pid). ACK clears the L2 worker's HARQ soft buffer; NACK
// replays the stashed TB through the selected typed P7 transport.
func HARQFeedback(ueID uint32, pid uint8, nack bool) error {
	n := C.int(0)
	if nack {
		n = 1
	}
	rc := C.gnb_up_harq_feedback(C.uint32_t(ueID), C.uint8_t(pid), n)
	if rc != 0 {
		return fmt.Errorf("gnb_up_harq_feedback: rc=%d", int(rc))
	}
	return nil
}

// CQIReport injects a UCI CQI report (0..15) for the given UE. The
// L2 worker feeds it into the PF scheduler's pop-order bias and into
// the slot scheduler's CQI→MCS→TBS sizing (TS 38.214 §5.2.2 /
// §5.1.3.1), so subsequent DL TBs for this UE reflect the new link
// quality.
func CQIReport(ueID uint32, cqi uint8) error {
	rc := C.gnb_up_cqi_report(C.uint32_t(ueID), C.uint8_t(cqi))
	if rc != 0 {
		return fmt.Errorf("gnb_up_cqi_report: rc=%d", int(rc))
	}
	return nil
}

// RLCMode values for RRCRLCEstablish.
const (
	RLCModeTM uint8 = 0
	RLCModeUM uint8 = 1
	RLCModeAM uint8 = 2
)

// RRCRLCEstablish queues a CMD_RLC_ESTABLISH on the CP->UP ring, which
// the CP-IPC worker dispatches to the entity table (TS 38.322 §5.1.1).
// For UM, set sn_size ∈ {6, 12}; for AM, {12, 18}. Unused timers/params
// may be 0. Called by the Go RRC FSM after RRCReconfiguration.
func RRCRLCEstablish(ueID uint32, lcid, mode, snSize uint8,
	tReassemblyMs, tPollRetransmitMs, tStatusProhibitMs,
	pollPDU, pollByte, maxRetx uint32) error {
	rc := C.gnb_up_rlc_establish(C.uint32_t(ueID), C.uint8_t(lcid),
		C.uint8_t(mode), C.uint8_t(snSize),
		C.uint32_t(tReassemblyMs), C.uint32_t(tPollRetransmitMs),
		C.uint32_t(tStatusProhibitMs),
		C.uint32_t(pollPDU), C.uint32_t(pollByte), C.uint32_t(maxRetx))
	if rc != 0 {
		return fmt.Errorf("gnb_up_rlc_establish: rc=%d", int(rc))
	}
	return nil
}

// RRCRLCReestablish — §5.1.2. Called on RRCReconfiguration when the
// RLC entity must discard buffers and reset state.
func RRCRLCReestablish(ueID uint32, lcid uint8) error {
	rc := C.gnb_up_rlc_reestablish(C.uint32_t(ueID), C.uint8_t(lcid))
	if rc != 0 {
		return fmt.Errorf("gnb_up_rlc_reestablish: rc=%d", int(rc))
	}
	return nil
}

// RRCRLCRelease — §5.1.3.
func RRCRLCRelease(ueID uint32, lcid uint8) error {
	rc := C.gnb_up_rlc_release(C.uint32_t(ueID), C.uint8_t(lcid))
	if rc != 0 {
		return fmt.Errorf("gnb_up_rlc_release: rc=%d", int(rc))
	}
	return nil
}

// InjectULTB simulates the PHY delivering an uplink MAC TB for the
// given (ue_id, drb_id) pair. The L2 worker UL path demultiplexes the
// MAC subheader, parses the RLC UMD PDU, and recovers the PDCP SDU,
// which surfaces on the drain goroutine as an EV_UL_SDU event.
//
// tb is a MAC PDU with the same on-wire layout the DL builder
// produces (R/F/LCID subheader + L + body).
func InjectULTB(ueID uint32, drbID uint8, tb []byte) error {
	var p unsafe.Pointer
	if len(tb) > 0 {
		p = unsafe.Pointer(&tb[0])
	}
	rc := C.gnb_up_inject_ul_tb(
		C.uint32_t(ueID),
		C.uint8_t(drbID),
		p,
		C.size_t(len(tb)),
	)
	if rc != 0 {
		return fmt.Errorf("gnb_up_inject_ul_tb: rc=%d", int(rc))
	}
	return nil
}

// SRBReassembleUL runs one uplink SRB (DCCH) AMD PDU through the C
// RLC-AM entity for (ueID, lcid), synchronously in the caller's
// goroutine (no cmd_ring/l2_worker round-trip). It returns the
// reassembled RRC container (AMD header stripped, ready for F1 UL RRC
// Message Transfer) and, when the receiving AM entity owes one
// (§5.3.4), the STATUS PDU to send downlink so the UE's ARQ closes.
// Either slice may be empty (a duplicate/out-of-window PDU delivers no
// SDU; a PDU that needs no STATUS returns none).
func SRBReassembleUL(ueID uint32, lcid uint8, pdu []byte) (sdu, status []byte, err error) {
	sduBuf := make([]byte, 2048)
	statusBuf := make([]byte, 256)
	var sduLen, statusLen C.uint32_t
	var pp unsafe.Pointer
	if len(pdu) > 0 {
		pp = unsafe.Pointer(&pdu[0])
	}
	rc := C.gnb_up_srb_ul_reassemble(
		C.uint32_t(ueID), C.uint8_t(lcid),
		pp, C.size_t(len(pdu)),
		unsafe.Pointer(&sduBuf[0]), C.size_t(len(sduBuf)), &sduLen,
		unsafe.Pointer(&statusBuf[0]), C.size_t(len(statusBuf)), &statusLen,
	)
	if rc != 0 {
		return nil, nil, fmt.Errorf("gnb_up_srb_ul_reassemble: rc=%d", int(rc))
	}
	if sduLen > 0 {
		sdu = append([]byte(nil), sduBuf[:sduLen]...)
	}
	if statusLen > 0 {
		status = append([]byte(nil), statusBuf[:statusLen]...)
	}
	return sdu, status, nil
}

// ─── RLC codec + entity surface (TS 38.322) ─────────────────────────

// RLC SI values from TS 38.322 Table 6.2.3.4-1.
const (
	RLCSIComplete uint8 = 0 // 00
	RLCSIFirst    uint8 = 1 // 01
	RLCSILast     uint8 = 2 // 10
	RLCSIMiddle   uint8 = 3 // 11
)

// RLCTMDEncode — §6.2.2.2 (no header).
func RLCTMDEncode(sdu []byte) ([]byte, error) {
	out := make([]byte, len(sdu))
	var n C.uint32_t
	var p unsafe.Pointer
	if len(sdu) > 0 {
		p = unsafe.Pointer(&sdu[0])
	}
	rc := C.rlc_tmd_encode((*C.uint8_t)(p), C.uint32_t(len(sdu)),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("rlc_tmd_encode: rc=%d", int(rc))
	}
	return out[:n], nil
}

// RLCUMDEncodeComplete — §6.2.2.3 Figure 6.2.2.3-1 (SI=00).
func RLCUMDEncodeComplete(sdu []byte) ([]byte, error) {
	out := make([]byte, 1+len(sdu))
	var n C.uint32_t
	var p unsafe.Pointer
	if len(sdu) > 0 {
		p = unsafe.Pointer(&sdu[0])
	}
	rc := C.rlc_umd_encode_complete((*C.uint8_t)(p), C.uint32_t(len(sdu)),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("rlc_umd_encode_complete: rc=%d", int(rc))
	}
	return out[:n], nil
}

// RLCUMDEncodeFirst — §6.2.2.3 Figure 6.2.2.3-2/3 (SI=01, no SO).
func RLCUMDEncodeFirst(sn12bit bool, sn uint32, data []byte) ([]byte, error) {
	snSize := C.enum_rlc_um_sn_size(C.RLC_UM_SN6)
	if sn12bit {
		snSize = C.enum_rlc_um_sn_size(C.RLC_UM_SN12)
	}
	out := make([]byte, 2+len(data))
	var n C.uint32_t
	var p unsafe.Pointer
	if len(data) > 0 {
		p = unsafe.Pointer(&data[0])
	}
	rc := C.rlc_umd_encode_first(snSize, C.uint32_t(sn),
		(*C.uint8_t)(p), C.uint32_t(len(data)),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("rlc_umd_encode_first: rc=%d", int(rc))
	}
	return out[:n], nil
}

// RLCUMDEncodeWithSO — §6.2.2.3 Figure 6.2.2.3-4/5 (SI=10 or 11).
func RLCUMDEncodeWithSO(sn12bit bool, si uint8, sn uint32, so uint16, data []byte) ([]byte, error) {
	snSize := C.enum_rlc_um_sn_size(C.RLC_UM_SN6)
	if sn12bit {
		snSize = C.enum_rlc_um_sn_size(C.RLC_UM_SN12)
	}
	out := make([]byte, 4+len(data))
	var n C.uint32_t
	var p unsafe.Pointer
	if len(data) > 0 {
		p = unsafe.Pointer(&data[0])
	}
	rc := C.rlc_umd_encode_with_so(snSize, C.enum_rlc_si(si),
		C.uint32_t(sn), C.uint16_t(so),
		(*C.uint8_t)(p), C.uint32_t(len(data)),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("rlc_umd_encode_with_so: rc=%d", int(rc))
	}
	return out[:n], nil
}

// RLCUMHdr is the parsed UMD header returned by RLCUMDDecode.
type RLCUMHdr struct {
	SI     uint8
	HasSN  bool
	HasSO  bool
	SN     uint32
	SO     uint16
	HdrLen uint32
}

func RLCUMDDecode(sn12bit bool, pdu []byte) (RLCUMHdr, []byte, error) {
	var r RLCUMHdr
	if len(pdu) == 0 {
		return r, nil, fmt.Errorf("empty UMD PDU")
	}
	snSize := C.enum_rlc_um_sn_size(C.RLC_UM_SN6)
	if sn12bit {
		snSize = C.enum_rlc_um_sn_size(C.RLC_UM_SN12)
	}
	var h C.struct_rlc_um_hdr
	var d *C.uint8_t
	var dlen C.uint32_t
	rc := C.rlc_umd_decode(snSize,
		(*C.uint8_t)(unsafe.Pointer(&pdu[0])), C.uint32_t(len(pdu)),
		&h, &d, &dlen)
	if rc != 0 {
		return r, nil, fmt.Errorf("rlc_umd_decode: rc=%d", int(rc))
	}
	r.SI = uint8(h.si)
	r.HasSN = h.has_sn != 0
	r.HasSO = h.has_so != 0
	r.SN = uint32(h.sn)
	r.SO = uint16(h.so)
	r.HdrLen = uint32(h.hdr_len)
	return r, C.GoBytes(unsafe.Pointer(d), C.int(dlen)), nil
}

// RLCAMHdr is the parsed AMD header.
type RLCAMHdr struct {
	DC     bool
	P      bool
	SI     uint8
	HasSO  bool
	SN     uint32
	SO     uint16
	HdrLen uint32
}

// RLCAMDEncode builds an AMD PDU per §6.2.2.4.
func RLCAMDEncode(sn18bit bool, h RLCAMHdr, data []byte) ([]byte, error) {
	snSize := C.enum_rlc_am_sn_size(C.RLC_AM_SN12)
	if sn18bit {
		snSize = C.enum_rlc_am_sn_size(C.RLC_AM_SN18)
	}
	out := make([]byte, 5+len(data))
	var n C.uint32_t
	var p unsafe.Pointer
	if len(data) > 0 {
		p = unsafe.Pointer(&data[0])
	}
	var ch C.struct_rlc_am_hdr
	ch.dc = C.int(boolToInt(h.DC))
	ch.p = C.int(boolToInt(h.P))
	ch.si = C.enum_rlc_si(h.SI)
	ch.has_so = C.int(boolToInt(h.HasSO))
	ch.sn = C.uint32_t(h.SN)
	ch.so = C.uint16_t(h.SO)
	rc := C.rlc_amd_encode(snSize, &ch,
		(*C.uint8_t)(p), C.uint32_t(len(data)),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("rlc_amd_encode: rc=%d", int(rc))
	}
	return out[:n], nil
}

func RLCAMDDecode(sn18bit bool, pdu []byte) (RLCAMHdr, []byte, error) {
	var r RLCAMHdr
	if len(pdu) == 0 {
		return r, nil, fmt.Errorf("empty AMD PDU")
	}
	snSize := C.enum_rlc_am_sn_size(C.RLC_AM_SN12)
	if sn18bit {
		snSize = C.enum_rlc_am_sn_size(C.RLC_AM_SN18)
	}
	var h C.struct_rlc_am_hdr
	var d *C.uint8_t
	var dlen C.uint32_t
	rc := C.rlc_amd_decode(snSize,
		(*C.uint8_t)(unsafe.Pointer(&pdu[0])), C.uint32_t(len(pdu)),
		&h, &d, &dlen)
	if rc != 0 {
		return r, nil, fmt.Errorf("rlc_amd_decode: rc=%d", int(rc))
	}
	r.DC = h.dc != 0
	r.P = h.p != 0
	r.SI = uint8(h.si)
	r.HasSO = h.has_so != 0
	r.SN = uint32(h.sn)
	r.SO = uint16(h.so)
	r.HdrLen = uint32(h.hdr_len)
	return r, C.GoBytes(unsafe.Pointer(d), C.int(dlen)), nil
}

// RLCNack is one NACK entry in a STATUS PDU.
type RLCNack struct {
	NackSN    uint32
	HasSO     bool
	SOStart   uint16
	SOEnd     uint16
	HasRange  bool
	NackRange uint8
}

// RLCStatusEncode builds a STATUS PDU per §6.2.2.5.
func RLCStatusEncode(sn18bit bool, ackSN uint32, nacks []RLCNack) ([]byte, error) {
	snSize := C.enum_rlc_am_sn_size(C.RLC_AM_SN12)
	if sn18bit {
		snSize = C.enum_rlc_am_sn_size(C.RLC_AM_SN18)
	}
	cn := make([]C.struct_rlc_nack, len(nacks))
	for i, n := range nacks {
		cn[i].nack_sn = C.uint32_t(n.NackSN)
		cn[i].has_so = C.int(boolToInt(n.HasSO))
		cn[i].so_start = C.uint16_t(n.SOStart)
		cn[i].so_end = C.uint16_t(n.SOEnd)
		cn[i].has_range = C.int(boolToInt(n.HasRange))
		cn[i].nack_range = C.uint8_t(n.NackRange)
	}
	out := make([]byte, 256+16*len(nacks))
	var nout C.uint32_t
	var p *C.struct_rlc_nack
	if len(cn) > 0 {
		p = (*C.struct_rlc_nack)(unsafe.Pointer(&cn[0]))
	}
	rc := C.rlc_status_encode_full(snSize, C.uint32_t(ackSN),
		p, C.uint32_t(len(cn)),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &nout)
	if rc != 0 {
		return nil, fmt.Errorf("rlc_status_encode_full: rc=%d", int(rc))
	}
	return out[:nout], nil
}

func RLCStatusDecode(sn18bit bool, pdu []byte) (uint32, []RLCNack, error) {
	if len(pdu) == 0 {
		return 0, nil, fmt.Errorf("empty STATUS PDU")
	}
	snSize := C.enum_rlc_am_sn_size(C.RLC_AM_SN12)
	if sn18bit {
		snSize = C.enum_rlc_am_sn_size(C.RLC_AM_SN18)
	}
	cn := make([]C.struct_rlc_nack, 64)
	var ackSN C.uint32_t
	var n C.uint32_t
	rc := C.rlc_status_decode_full(snSize,
		(*C.uint8_t)(unsafe.Pointer(&pdu[0])), C.uint32_t(len(pdu)),
		&ackSN, (*C.struct_rlc_nack)(unsafe.Pointer(&cn[0])),
		C.uint32_t(len(cn)), &n)
	if rc != 0 {
		return 0, nil, fmt.Errorf("rlc_status_decode_full: rc=%d", int(rc))
	}
	out := make([]RLCNack, int(n))
	for i := 0; i < int(n); i++ {
		out[i] = RLCNack{
			NackSN:    uint32(cn[i].nack_sn),
			HasSO:     cn[i].has_so != 0,
			SOStart:   uint16(cn[i].so_start),
			SOEnd:     uint16(cn[i].so_end),
			HasRange:  cn[i].has_range != 0,
			NackRange: uint8(cn[i].nack_range),
		}
	}
	return uint32(ackSN), out, nil
}

// ─── RLC entity surface ─────────────────────────────────────────────

// RLCEntity is an opaque handle to a per-(UE, LCID) TM/UM/AM entity.
type RLCEntity struct{ c *C.struct_rlc_entity }

// RLCEntityNewTM / NewUM / NewAM — §5.1.1 establishment.
func RLCEntityNewTM() *RLCEntity {
	var cfg C.struct_rlc_entity_config
	cfg.mode = C.RLC_MODE_TM
	return &RLCEntity{c: C.rlc_entity_establish(&cfg)}
}

// RLCUMInitMode selects the §5.1.1/§7.1 initial state for a UM RX
// entity. NORMAL for Uu; SIDELINK_BCAST for NR sidelink groupcast/
// broadcast or SL-SRB4; MBS for MCCH/MTCH.
const (
	RLCUMInitNormal        uint8 = 0
	RLCUMInitSidelinkBcast uint8 = 1
	RLCUMInitMBS           uint8 = 2
)

// RLCUpperLayer selects the entity's upper-layer identity (affects
// max data-field gating per §6.2.3.2 NOTE).
const (
	RLCUpperPDCP uint8 = 0
	RLCUpperBAP  uint8 = 1
	RLCUpperSRAP uint8 = 2
)

// RLCEntityNewUMEx is the extended UM constructor exposing init_mode,
// upper-layer, and multi-path index (R17/R18 features).
func RLCEntityNewUMEx(sn12bit bool, tReassemblyMs uint64,
	initMode, upperLayer, pathIdx uint8) *RLCEntity {
	var cfg C.struct_rlc_entity_config
	cfg.mode = C.RLC_MODE_UM
	if sn12bit {
		cfg.um.sn_size = C.RLC_UM_SN12
	} else {
		cfg.um.sn_size = C.RLC_UM_SN6
	}
	cfg.um.t_reassembly_ms = C.uint64_t(tReassemblyMs)
	cfg.um.init_mode = C.enum_rlc_um_init_mode(initMode)
	cfg.upper_layer = C.enum_rlc_upper_layer(upperLayer)
	cfg.multi_path_index = C.uint8_t(pathIdx)
	return &RLCEntity{c: C.rlc_entity_establish(&cfg)}
}

func RLCEntityNewUM(sn12bit bool, tReassemblyMs uint64) *RLCEntity {
	var cfg C.struct_rlc_entity_config
	cfg.mode = C.RLC_MODE_UM
	if sn12bit {
		cfg.um.sn_size = C.RLC_UM_SN12
	} else {
		cfg.um.sn_size = C.RLC_UM_SN6
	}
	cfg.um.t_reassembly_ms = C.uint64_t(tReassemblyMs)
	return &RLCEntity{c: C.rlc_entity_establish(&cfg)}
}

// RLCEntityNewAMWithRxDiscard is the full AM constructor including
// t-RxDiscard (§5.2.3.2.5). The shorter RLCEntityNewAM leaves it at 0
// (disabled).
func RLCEntityNewAMWithRxDiscard(sn18bit bool,
	tReassemblyMs, tPollRetxMs, tStatusProhibitMs, tRxDiscardMs uint64,
	pollPDU, pollByte, maxRetx uint32) *RLCEntity {
	var cfg C.struct_rlc_entity_config
	cfg.mode = C.RLC_MODE_AM
	if sn18bit {
		cfg.am.sn_size = C.RLC_AM_SN18
	} else {
		cfg.am.sn_size = C.RLC_AM_SN12
	}
	cfg.am.t_reassembly_ms = C.uint64_t(tReassemblyMs)
	cfg.am.t_poll_retransmit_ms = C.uint64_t(tPollRetxMs)
	cfg.am.t_status_prohibit_ms = C.uint64_t(tStatusProhibitMs)
	cfg.am.t_rx_discard_ms = C.uint64_t(tRxDiscardMs)
	cfg.am.poll_pdu = C.uint32_t(pollPDU)
	cfg.am.poll_byte = C.uint32_t(pollByte)
	cfg.am.max_retx_threshold = C.uint32_t(maxRetx)
	return &RLCEntity{c: C.rlc_entity_establish(&cfg)}
}

func RLCEntityNewAM(sn18bit bool, tReassemblyMs, tPollRetxMs, tStatusProhibitMs uint64,
	pollPDU, pollByte, maxRetx uint32) *RLCEntity {
	var cfg C.struct_rlc_entity_config
	cfg.mode = C.RLC_MODE_AM
	if sn18bit {
		cfg.am.sn_size = C.RLC_AM_SN18
	} else {
		cfg.am.sn_size = C.RLC_AM_SN12
	}
	cfg.am.t_reassembly_ms = C.uint64_t(tReassemblyMs)
	cfg.am.t_poll_retransmit_ms = C.uint64_t(tPollRetxMs)
	cfg.am.t_status_prohibit_ms = C.uint64_t(tStatusProhibitMs)
	cfg.am.poll_pdu = C.uint32_t(pollPDU)
	cfg.am.poll_byte = C.uint32_t(pollByte)
	cfg.am.max_retx_threshold = C.uint32_t(maxRetx)
	return &RLCEntity{c: C.rlc_entity_establish(&cfg)}
}

func (e *RLCEntity) Release()     { C.rlc_entity_release(e.c); e.c = nil }
func (e *RLCEntity) Reestablish() { C.rlc_entity_reestablish(e.c) }

// TXFormPDU drives one PDU out under pdu_budget, returning bytes
// consumed, whether this is the last segment, and the PDU bytes.
func (e *RLCEntity) TXFormPDU(nowMs uint64, sdu []byte, offset, budget uint32) (pdu []byte, consumed uint32, last bool, err error) {
	out := make([]byte, budget+16)
	var cOut C.uint32_t
	var cConsumed C.uint32_t
	var cLast C.int
	var p unsafe.Pointer
	if len(sdu) > 0 {
		p = unsafe.Pointer(&sdu[0])
	}
	rc := C.rlc_entity_tx_form_pdu(e.c, C.uint64_t(nowMs),
		(*C.uint8_t)(p), C.uint32_t(len(sdu)),
		C.uint32_t(offset), C.uint32_t(budget),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)),
		&cOut, &cConsumed, &cLast)
	if rc != 0 {
		return nil, 0, false, fmt.Errorf("rlc_entity_tx_form_pdu: rc=%d", int(rc))
	}
	return out[:cOut], uint32(cConsumed), cLast != 0, nil
}

// RXDelivered is what RXPush / Tick returns to the caller.
type RXDelivered struct {
	SN        uint32
	Segmented bool
	SDU       []byte
}

func (e *RLCEntity) RXPush(nowMs uint64, pdu []byte) (delivered []RXDelivered, statusTriggered bool, err error) {
	return e.rxCollect(nowMs, pdu /*isTick=*/, false)
}

func (e *RLCEntity) Tick(nowMs uint64) (delivered []RXDelivered, statusTriggered bool, err error) {
	return e.rxCollect(nowMs, nil /*isTick=*/, true)
}

func (e *RLCEntity) rxCollect(nowMs uint64, pdu []byte, isTick bool) ([]RXDelivered, bool, error) {
	const cap = 32
	buf := make([]C.struct_rlc_delivered_sdu, cap)
	var n C.uint32_t
	var trig C.int
	var rc C.int
	if isTick {
		rc = C.rlc_entity_tick(e.c, C.uint64_t(nowMs),
			(*C.struct_rlc_delivered_sdu)(unsafe.Pointer(&buf[0])),
			C.uint32_t(cap), &n, &trig)
	} else {
		var p unsafe.Pointer
		if len(pdu) > 0 {
			p = unsafe.Pointer(&pdu[0])
		}
		rc = C.rlc_entity_rx_push(e.c, C.uint64_t(nowMs),
			(*C.uint8_t)(p), C.uint32_t(len(pdu)),
			(*C.struct_rlc_delivered_sdu)(unsafe.Pointer(&buf[0])),
			C.uint32_t(cap), &n, &trig)
	}
	if rc != 0 {
		return nil, false, fmt.Errorf("rlc rx_push/tick: rc=%d", int(rc))
	}
	out := make([]RXDelivered, int(n))
	for i := 0; i < int(n); i++ {
		length := int(buf[i].len)
		s := make([]byte, length)
		for j := 0; j < length; j++ {
			s[j] = byte(buf[i].sdu[j])
		}
		out[i] = RXDelivered{
			SN:        uint32(buf[i].sn),
			Segmented: buf[i].segmented != 0,
			SDU:       s,
		}
	}
	return out, trig != 0, nil
}

func (e *RLCEntity) BuildStatus(nowMs uint64) ([]byte, error) {
	out := make([]byte, 1024)
	var n C.uint32_t
	rc := C.rlc_entity_build_status(e.c, C.uint64_t(nowMs),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("rlc_entity_build_status: rc=%d", int(rc))
	}
	return out[:n], nil
}

// RXStatus feeds a received STATUS PDU. Returns the list of SDU SNs
// that the peer positively acknowledged (§4.3.1 delivery indication),
// and rlf=true when RETX_COUNT hit maxRetxThreshold for any SDU.
func (e *RLCEntity) RXStatus(nowMs uint64, pdu []byte) (delivered []uint32, rlf bool, err error) {
	var r C.int
	var p unsafe.Pointer
	if len(pdu) > 0 {
		p = unsafe.Pointer(&pdu[0])
	}
	const deliveredCap = 64
	deliveredBuf := make([]C.uint32_t, deliveredCap)
	var n C.uint32_t
	rc := C.rlc_entity_rx_status(e.c, C.uint64_t(nowMs),
		(*C.uint8_t)(p), C.uint32_t(len(pdu)),
		(*C.uint32_t)(unsafe.Pointer(&deliveredBuf[0])),
		C.uint32_t(deliveredCap), &n, &r)
	if rc != 0 {
		return nil, false, fmt.Errorf("rlc_entity_rx_status: rc=%d", int(rc))
	}
	if n > 0 {
		delivered = make([]uint32, int(n))
		for i := 0; i < int(n); i++ {
			delivered[i] = uint32(deliveredBuf[i])
		}
	}
	return delivered, r != 0, nil
}

// DiscardSDU asks RLC to discard the upper-layer RLC SDU identified by
// SN (§5.4). AM-only; UM/TM return nil (the upper-layer queue lives at
// PDCP in this design).
func (e *RLCEntity) DiscardSDU(sn uint32) error {
	rc := C.rlc_entity_tx_discard_sdu(e.c, C.uint32_t(sn))
	if rc != 0 {
		return fmt.Errorf("rlc_entity_tx_discard_sdu: rc=%d", int(rc))
	}
	return nil
}

// DataVolume returns RLC-side pending bytes (§5.5) — used by MAC BSR.
func (e *RLCEntity) DataVolume() uint32 {
	return uint32(C.rlc_entity_tx_data_volume(e.c))
}

// DataVolumeDelayCritical returns bytes flagged delay-critical (R16+
// §5.5) for MAC single-entry delay-BSR.
func (e *RLCEntity) DataVolumeDelayCritical() uint32 {
	return uint32(C.rlc_entity_tx_data_volume_delay_critical(e.c))
}

// DataVolumeDSR returns bytes at or below `tier` for multi-entry delay
// status reporting (R17+ §5.5).
func (e *RLCEntity) DataVolumeDSR(tier uint8) uint32 {
	return uint32(C.rlc_entity_tx_data_volume_dsr(e.c, C.uint8_t(tier)))
}

// SetSDUAttrs annotates a queued AM SDU with delay-critical + DSR tier.
func (e *RLCEntity) SetSDUAttrs(sn uint32, delayCritical bool, dsrTier uint8) error {
	dc := C.uint8_t(0)
	if delayCritical {
		dc = 1
	}
	rc := C.rlc_entity_tx_set_sdu_attrs(e.c, C.uint32_t(sn), dc, C.uint8_t(dsrTier))
	if rc != 0 {
		return fmt.Errorf("rlc_entity_tx_set_sdu_attrs: rc=%d", int(rc))
	}
	return nil
}

// RemainingTimePoll is the R19 XR PDCP→RLC indication that the
// remaining-time threshold has been met for an SDU (§5.3.3.2).
func (e *RLCEntity) RemainingTimePoll(sn uint32) error {
	rc := C.rlc_entity_tx_remaining_time_poll(e.c, C.uint32_t(sn))
	if rc != 0 {
		return fmt.Errorf("rlc_entity_tx_remaining_time_poll: rc=%d", int(rc))
	}
	return nil
}

// RemainingTimeRetx is the R19 XR PDCP→RLC indication that an
// already-submitted SDU must be reconsidered for retransmission
// (§5.3.2).
func (e *RLCEntity) RemainingTimeRetx(sn uint32) error {
	rc := C.rlc_entity_tx_remaining_time_retx(e.c, C.uint32_t(sn))
	if rc != 0 {
		return fmt.Errorf("rlc_entity_tx_remaining_time_retx: rc=%d", int(rc))
	}
	return nil
}

// LTMCellSwitch notifies the RLC entity of an R18.1 L1/L2-triggered
// mobility cell switch; RETX_COUNT is reset for in-flight SDUs while
// buffers and SN state persist.
func (e *RLCEntity) LTMCellSwitch() {
	C.rlc_entity_tx_ltm_cell_switch(e.c)
}

// UpperLayer returns the entity's upper-layer identity (§4.2.1).
func (e *RLCEntity) UpperLayer() uint8 {
	return uint8(C.rlc_entity_upper_layer(e.c))
}

// PathIndex returns the multi-path relay routing index (R18.2).
func (e *RLCEntity) PathIndex() uint8 {
	return uint8(C.rlc_entity_path_index(e.c))
}

// ─── NR sidelink entity table (§5.1.1 groupcast/broadcast + SL-SRB4) ──

// RLCEntityNewSLRxUM establishes a receiving UM RLC entity for NR
// sidelink groupcast / broadcast / SL-SRB4. Keyed by (srcL2ID, dstL2ID,
// lcid). The returned entity defers state-variable init until the
// first SN-bearing UMD arrives (§7.1 RX_Next_Reassembly note).
func RLCEntityNewSLRxUM(srcL2ID, dstL2ID uint32, lcid uint8,
	tReassemblyMs uint64) *RLCEntity {
	var cfg C.struct_rlc_entity_config
	cfg.mode = C.RLC_MODE_UM
	cfg.um.sn_size = C.RLC_UM_SN12
	cfg.um.t_reassembly_ms = C.uint64_t(tReassemblyMs)
	cfg.um.init_mode = C.RLC_UM_INIT_SIDELINK_BCAST
	c := C.rlc_ent_sl_establish(C.uint32_t(srcL2ID), C.uint32_t(dstL2ID),
		C.uint8_t(lcid), &cfg)
	return &RLCEntity{c: c}
}

// RLCEntitySLFind returns the SL entity for the given triple or nil.
func RLCEntitySLFind(srcL2ID, dstL2ID uint32, lcid uint8) *RLCEntity {
	c := C.rlc_ent_sl_find(C.uint32_t(srcL2ID), C.uint32_t(dstL2ID),
		C.uint8_t(lcid))
	if c == nil {
		return nil
	}
	return &RLCEntity{c: c}
}

// RLCEntitySLRelease releases the SL entity. The handle returned by
// RLCEntityNewSLRxUM / Find must not be used after release — the
// table owns the lifetime.
func RLCEntitySLRelease(srcL2ID, dstL2ID uint32, lcid uint8) error {
	rc := C.rlc_ent_sl_release(C.uint32_t(srcL2ID), C.uint32_t(dstL2ID),
		C.uint8_t(lcid))
	if rc != 0 {
		return fmt.Errorf("rlc_ent_sl_release: rc=%d", int(rc))
	}
	return nil
}

// ─── MAC codec + entity (TS 38.321 v19.2.0) ───────────────────────

// MAC LCID constants used by tests.
const (
	MACLCIDCCCH uint8 = 0
	// MACLCIDULCCCH48 is the 48-bit CCCH (TS 38.321 Table 6.2.1-2,
	// LCID 52) that a real UE uses for Msg3 RRCSetupRequest —
	// fixed 6-octet SDU, no length field. (ue-sim uses LCID 0.)
	MACLCIDULCCCH48 uint8 = 52
	// DL-SCH CE LCIDs per TS 38.321 Table 6.2.1-1 (historical note:
	// these were shifted −2 until the spec-conformance fix; the C
	// header mac_codec.h is the source of truth).
	MACLCIDDLUECntResID    uint8 = 62
	MACLCIDDLTAC           uint8 = 61
	MACLCIDDLDRXCmd        uint8 = 60
	MACLCIDDLLongDRXCmd    uint8 = 59
	MACLCIDDLSCellAct1     uint8 = 58
	MACLCIDDLSCellAct4     uint8 = 57
	MACLCIDDLRecoBitRate   uint8 = 47
	MACLCIDULLongBSR       uint8 = 62
	MACLCIDULShortBSR      uint8 = 61
	MACLCIDULLongTruncBSR  uint8 = 60
	MACLCIDULShortTruncBSR uint8 = 59
	MACLCIDULCRNTI         uint8 = 58
	MACLCIDULSinglePHR     uint8 = 57
	// TS 38.321 Table 6.2.1-2 gives UL-SCH codepoint 56 to "Multiple
	// Entry PHR (one octet Ci)" and 54 to "Multiple Entry PHR (four
	// octets Ci)". Both are variable-size CEs, so their subheader
	// carries an L field. This was named MACLCIDULDuplicationAct and
	// declared a 1-octet fixed body below -- Duplication
	// Activation/Deactivation is codepoint 56 of Table 6.2.1-1, the
	// DL-SCH table, and is DL-only. mac_codec.h carries the same
	// correction on the C side.
	MACLCIDULMultiPHR1 uint8 = 56
	MACLCIDULMultiPHR4 uint8 = 54
	MACLCIDPadding     uint8 = 63
)

// MAC direction for demux.
const (
	MACDirDL uint8 = 0
	MACDirUL uint8 = 1
)

// MACSubheaderBuild — §6.1.2 encode one subheader.
func MACSubheaderBuild(lcid uint8, sduLen uint32) ([]byte, error) {
	buf := make([]byte, 4)
	rc := C.mac_subheader_build(C.uint16_t(lcid), C.uint32_t(sduLen),
		(*C.uint8_t)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf)))
	if rc < 0 {
		return nil, fmt.Errorf("mac_subheader_build: rc=%d", int(rc))
	}
	return buf[:rc], nil
}

// MACTBElem is one (lcid, sdu) pair for TB assembly.
type MACTBElem struct {
	LCID uint8
	SDU  []byte
}

// MACPDUBuild — §6.1.2 full TB assembly. Implemented on the Go side
// using the C subheader encoder to avoid nested-Go-pointer cgo rules.
func MACPDUBuild(elems []MACTBElem, tbSize uint32) ([]byte, error) {
	out := make([]byte, tbSize)
	pos := uint32(0)
	for _, e := range elems {
		sh, err := MACSubheaderBuild(e.LCID, uint32(len(e.SDU)))
		if err != nil {
			return nil, err
		}
		if pos+uint32(len(sh))+uint32(len(e.SDU)) > tbSize {
			return nil, fmt.Errorf("mac_pdu_build: no space")
		}
		copy(out[pos:], sh)
		pos += uint32(len(sh))
		if len(e.SDU) > 0 {
			copy(out[pos:], e.SDU)
			pos += uint32(len(e.SDU))
		}
	}
	// Append a padding subheader + zero bytes for the remainder.
	if pos < tbSize {
		sh, err := MACSubheaderBuild(MACLCIDPadding, 0)
		if err != nil {
			return nil, err
		}
		if pos+uint32(len(sh)) <= tbSize {
			copy(out[pos:], sh)
			pos += uint32(len(sh))
			for pos < tbSize {
				out[pos] = 0
				pos++
			}
		}
	}
	return out[:pos], nil
}

// MACPDUParse — §6.1.2 demux; returns list of (lcid, sdu) in order.
type MACTBResult struct {
	LCID uint8
	SDU  []byte
}

// Go-side demux: walk subheaders manually for portability across Go/C
// callback boundaries.
func MACPDUParse(dir uint8, tb []byte) ([]MACTBResult, error) {
	var out []MACTBResult
	pos := uint32(0)
	for pos < uint32(len(tb)) {
		var lcid C.uint8_t
		var sduLen, shLen C.uint32_t
		rc := C.mac_subheader_parse(
			(*C.uint8_t)(unsafe.Pointer(&tb[pos])),
			C.uint32_t(uint32(len(tb))-pos),
			&lcid, &sduLen, &shLen)
		if rc != 0 {
			return nil, fmt.Errorf("mac_subheader_parse: rc=%d", int(rc))
		}
		pos += uint32(shLen)
		if uint8(lcid) == MACLCIDPadding {
			break
		}
		// The C mac_subheader_parse is the direction-less form, which
		// reads an L field only for the codepoints that are variable in
		// BOTH directions. The two Multiple Entry PHR codepoints are
		// variable on UL-SCH only, so their length is not recoverable
		// here. Say so rather than framing the rest of the TB from a
		// body length nothing measured.
		if dir == MACDirUL &&
			(uint8(lcid) == MACLCIDULMultiPHR1 || uint8(lcid) == MACLCIDULMultiPHR4) {
			return nil, fmt.Errorf("multiple entry PHR (lcid=%d) is variable-size "+
				"on UL-SCH (TS 38.321 Table 6.2.1-2) and this parser cannot "+
				"read its L field", uint8(lcid))
		}
		bl := uint32(sduLen)
		if bl == 0 {
			// fixed-size body length
			bl = macFixedCELen(dir, uint8(lcid))
		}
		if pos+bl > uint32(len(tb)) {
			return nil, fmt.Errorf("truncated TB")
		}
		body := make([]byte, bl)
		copy(body, tb[pos:pos+bl])
		out = append(out, MACTBResult{LCID: uint8(lcid), SDU: body})
		pos += bl
	}
	return out, nil
}

func macFixedCELen(dir, lcid uint8) uint32 {
	if dir == MACDirUL {
		switch lcid {
		case MACLCIDULCCCH48:
			return 6 // 48-bit CCCH SDU (RRCSetupRequest)
		case MACLCIDULCRNTI:
			return 2
		case MACLCIDULShortBSR, MACLCIDULShortTruncBSR:
			return 1
		case MACLCIDULSinglePHR:
			return 2
		}
		return 0
	}
	switch lcid {
	case MACLCIDDLUECntResID:
		return 6
	case MACLCIDDLTAC:
		return 1
	case MACLCIDDLDRXCmd, MACLCIDDLLongDRXCmd:
		return 0
	case MACLCIDDLSCellAct1:
		return 1
	case MACLCIDDLSCellAct4:
		return 4
	case MACLCIDDLRecoBitRate:
		return 2
	}
	return 0
}

// ─── MAC CE encoders ────────────────────────────────────────────

// MACBSRBytes maps a Short BSR 5-bit buffer-size index to bytes
// (TS 38.321 Table 6.1.3.1-1) via the C table the scheduler uses, so
// Go consumers (the E3 data lake) agree with ul_bs_report exactly.
func MACBSRBytes(index uint8) uint32 {
	return uint32(C.mac_lcp_bs_bytes(C.uint8_t(index)))
}

// MACBSRBytesLong is the Long BSR 8-bit twin (Table 6.1.3.1-2).
func MACBSRBytesLong(index uint8) uint32 {
	return uint32(C.mac_lcp_bs_bytes_long(C.uint8_t(index)))
}

func MACCEShortBSREncode(lcg, bsIndex uint8) ([]byte, error) {
	out := make([]byte, 1)
	var n C.uint32_t
	rc := C.mac_ce_short_bsr_encode(C.uint8_t(lcg), C.uint8_t(bsIndex),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("mac_ce_short_bsr_encode: rc=%d", int(rc))
	}
	return out[:n], nil
}

func MACCECRNTIEncode(cRNTI uint16) ([]byte, error) {
	out := make([]byte, 2)
	var n C.uint32_t
	rc := C.mac_ce_c_rnti_encode(C.uint16_t(cRNTI),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("mac_ce_c_rnti_encode: rc=%d", int(rc))
	}
	return out[:n], nil
}

func MACCEContResIDEncode(id [6]byte) ([]byte, error) {
	out := make([]byte, 6)
	var n C.uint32_t
	rc := C.mac_ce_cont_res_id_encode((*C.uint8_t)(unsafe.Pointer(&id[0])),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("mac_ce_cont_res_id_encode: rc=%d", int(rc))
	}
	return out[:n], nil
}

func MACCETACEncode(tagID, taCmd uint8) ([]byte, error) {
	out := make([]byte, 1)
	var n C.uint32_t
	rc := C.mac_ce_timing_advance_encode(C.uint8_t(tagID), C.uint8_t(taCmd),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("mac_ce_timing_advance_encode: rc=%d", int(rc))
	}
	return out[:n], nil
}

func MACCEPHREncode(ph, pCmax uint8) ([]byte, error) {
	out := make([]byte, 2)
	var n C.uint32_t
	rc := C.mac_ce_single_phr_encode(C.uint8_t(ph), C.uint8_t(pCmax),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("mac_ce_single_phr_encode: rc=%d", int(rc))
	}
	return out[:n], nil
}

// ─── HARQ entity ────────────────────────────────────────────────

// MACHarqEntity is an opaque handle.
type MACHarqEntity struct{ c *C.struct_mac_harq_entity }

func MACHarqEntityNew() *MACHarqEntity {
	c := (*C.struct_mac_harq_entity)(C.calloc(1, C.sizeof_struct_mac_harq_entity))
	C.mac_harq_entity_init(c)
	return &MACHarqEntity{c: c}
}

func (e *MACHarqEntity) Free() { C.free(unsafe.Pointer(e.c)); e.c = nil }

func (e *MACHarqEntity) NewTxCheck(dir uint8, pid, rcvdNDI uint8) int {
	return int(C.mac_harq_new_tx_check(e.c, C.enum_mac_harq_dir(dir),
		C.uint8_t(pid), C.uint8_t(rcvdNDI)))
}

func (e *MACHarqEntity) Store(dir uint8, pid, ndi uint8, tb []byte) error {
	var p unsafe.Pointer
	if len(tb) > 0 {
		p = unsafe.Pointer(&tb[0])
	}
	rc := C.mac_harq_tb_store(e.c, C.enum_mac_harq_dir(dir),
		C.uint8_t(pid), C.uint8_t(ndi),
		(*C.uint8_t)(p), C.uint32_t(len(tb)))
	if rc != 0 {
		return fmt.Errorf("mac_harq_tb_store: rc=%d", int(rc))
	}
	return nil
}

func (e *MACHarqEntity) Fetch(dir uint8, pid uint8) ([]byte, error) {
	out := make([]byte, 8192)
	var n C.uint32_t
	rc := C.mac_harq_tb_fetch(e.c, C.enum_mac_harq_dir(dir), C.uint8_t(pid),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("mac_harq_tb_fetch: rc=%d", int(rc))
	}
	return out[:n], nil
}

func (e *MACHarqEntity) DLAck(pid uint8) error {
	rc := C.mac_harq_dl_ack(e.c, C.uint8_t(pid))
	if rc != 0 {
		return fmt.Errorf("mac_harq_dl_ack: rc=%d", int(rc))
	}
	return nil
}
func (e *MACHarqEntity) DLNack(pid uint8) error {
	rc := C.mac_harq_dl_nack(e.c, C.uint8_t(pid))
	if rc != 0 {
		return fmt.Errorf("mac_harq_dl_nack: rc=%d", int(rc))
	}
	return nil
}

func (e *MACHarqEntity) CurrentIRV(dir, pid uint8) uint8 {
	return uint8(C.mac_harq_current_irv(e.c, C.enum_mac_harq_dir(dir),
		C.uint8_t(pid)))
}

// ─── LCP state ──────────────────────────────────────────────────

type MACLCPState struct{ c *C.struct_mac_lcp_state }

func MACLCPNew() *MACLCPState {
	c := (*C.struct_mac_lcp_state)(C.calloc(1, C.sizeof_struct_mac_lcp_state))
	C.mac_lcp_init(c)
	return &MACLCPState{c: c}
}
func (s *MACLCPState) Free() { C.free(unsafe.Pointer(s.c)); s.c = nil }

func (s *MACLCPState) AddLCH(lcid, prio, lcg uint8, pbrBytesMs, bsdMs uint32) error {
	rc := C.mac_lcp_add_lch(s.c, C.uint8_t(lcid), C.uint8_t(prio),
		C.uint8_t(lcg), C.uint32_t(pbrBytesMs), C.uint32_t(bsdMs))
	if rc != 0 {
		return fmt.Errorf("mac_lcp_add_lch: rc=%d", int(rc))
	}
	return nil
}
func (s *MACLCPState) SetPending(lcid uint8, pending uint32) error {
	rc := C.mac_lcp_set_pending(s.c, C.uint8_t(lcid), C.uint32_t(pending))
	if rc != 0 {
		return fmt.Errorf("mac_lcp_set_pending: rc=%d", int(rc))
	}
	return nil
}
func (s *MACLCPState) Tick(nowMs uint64) { C.mac_lcp_tick(s.c, C.uint64_t(nowMs)) }

type MACLCPAlloc struct {
	LCID  uint8
	Bytes uint32
}

func (s *MACLCPState) Allocate(grantBytes uint32) ([]MACLCPAlloc, error) {
	const cap = 32
	buf := make([]C.struct_mac_lcp_alloc, cap)
	var n C.uint32_t
	rc := C.mac_lcp_allocate(s.c, C.uint32_t(grantBytes),
		(*C.struct_mac_lcp_alloc)(unsafe.Pointer(&buf[0])),
		C.uint32_t(cap), &n)
	if rc != 0 {
		return nil, fmt.Errorf("mac_lcp_allocate: rc=%d", int(rc))
	}
	out := make([]MACLCPAlloc, int(n))
	for i := 0; i < int(n); i++ {
		out[i] = MACLCPAlloc{LCID: uint8(buf[i].lcid), Bytes: uint32(buf[i].bytes)}
	}
	return out, nil
}

func (s *MACLCPState) BuildBSR(truncated bool) (pdu []byte, lcid uint8, err error) {
	out := make([]byte, 16)
	var n C.uint32_t
	var cLCID C.uint8_t
	tr := C.int(0)
	if truncated {
		tr = 1
	}
	rc := C.mac_lcp_build_bsr(s.c, tr,
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n, &cLCID)
	if rc != 0 {
		return nil, 0, fmt.Errorf("mac_lcp_build_bsr: rc=%d", int(rc))
	}
	return out[:n], uint8(cLCID), nil
}

func (s *MACLCPState) SRPending() bool  { return C.mac_lcp_sr_pending(s.c) != 0 }
func (s *MACLCPState) BSRPending() bool { return C.mac_lcp_bsr_pending(s.c) != 0 }
func (s *MACLCPState) SRSent()          { C.mac_lcp_sr_sent(s.c) }
func (s *MACLCPState) SRFailed() bool   { return C.mac_lcp_sr_failed(s.c) != 0 }
func (s *MACLCPState) ConfigSR(srTransMax uint32) {
	C.mac_lcp_config_sr(s.c, C.uint32_t(srTransMax))
}
func (s *MACLCPState) ConfigTimers(periodicMs, retxMs uint32) {
	C.mac_lcp_config_timers(s.c, C.uint32_t(periodicMs), C.uint32_t(retxMs))
}
func (s *MACLCPState) TriggerPaddingBSR() { C.mac_lcp_trigger_padding_bsr(s.c) }
func (s *MACLCPState) BSRTransmitted(nowMs uint64) {
	C.mac_lcp_bsr_transmitted(s.c, C.uint64_t(nowMs))
}
func (s *MACLCPState) PHRTrigger()      { C.mac_lcp_phr_trigger(s.c) }
func (s *MACLCPState) PHRPending() bool { return C.mac_lcp_phr_pending(s.c) != 0 }

// MACLCPBSIndexLong is the 8-bit Long BSR BS-index (§6.1.3.1 Table 6.1.3.1-2).
func MACLCPBSIndexLong(bytes uint32) uint8 {
	return uint8(C.mac_lcp_bs_index_long(C.uint32_t(bytes)))
}

// ─── RA entity ─────────────────────────────────────────────────

type MACRAEntity struct{ c *C.struct_mac_ra_entity }

type MACRAConfig struct {
	FourStep      bool
	PreambleTxMax uint8
	RARWindowMs   uint8
	MSGBWindowMs  uint8
	ContResTmrMs  uint8
}

func MACRANew(cfg MACRAConfig) *MACRAEntity {
	c := (*C.struct_mac_ra_entity)(C.calloc(1, C.sizeof_struct_mac_ra_entity))
	var cc C.struct_mac_ra_config
	if cfg.FourStep {
		cc._type = C.MAC_RA_TYPE_4STEP
	} else {
		cc._type = C.MAC_RA_TYPE_2STEP
	}
	cc.preamble_tx_max = C.uint8_t(cfg.PreambleTxMax)
	cc.rar_window_ms = C.uint8_t(cfg.RARWindowMs)
	cc.msgb_window_ms = C.uint8_t(cfg.MSGBWindowMs)
	cc.cont_res_timer_ms = C.uint8_t(cfg.ContResTmrMs)
	C.mac_ra_init(c, &cc)
	return &MACRAEntity{c: c}
}
func (r *MACRAEntity) Free() { C.free(unsafe.Pointer(r.c)); r.c = nil }

func (r *MACRAEntity) Start(nowMs uint64) (preamble uint8, raRNTI uint16, err error) {
	var p C.uint8_t
	var rnti C.uint16_t
	rc := C.mac_ra_start(r.c, C.uint64_t(nowMs), &p, &rnti)
	if rc != 0 {
		return 0, 0, fmt.Errorf("mac_ra_start: rc=%d", int(rc))
	}
	return uint8(p), uint16(rnti), nil
}
func (r *MACRAEntity) OnRAR(tempCRNTI uint16, taCmd uint8, nowMs uint64) error {
	rc := C.mac_ra_on_rar(r.c, C.uint16_t(tempCRNTI), C.uint8_t(taCmd),
		C.uint64_t(nowMs))
	if rc != 0 {
		return fmt.Errorf("mac_ra_on_rar: rc=%d", int(rc))
	}
	return nil
}
func (r *MACRAEntity) OnPDCCHCRNTI(cRNTI uint16) int {
	return int(C.mac_ra_on_pdcch_c_rnti(r.c, C.uint16_t(cRNTI)))
}
func (r *MACRAEntity) TAValid() bool { return C.mac_ra_ta_valid(r.c) != 0 }
func (r *MACRAEntity) TACmd() uint8  { return uint8(C.mac_ra_ta_cmd(r.c)) }
func (r *MACRAEntity) Tick(nowMs uint64) {
	C.mac_ra_tick(r.c, C.uint64_t(nowMs))
}
func (r *MACRAEntity) SetContResID(id [6]byte) {
	C.mac_ra_set_cont_res_id(r.c, (*C.uint8_t)(unsafe.Pointer(&id[0])))
}
func (r *MACRAEntity) OnContRes(id [6]byte) int {
	return int(C.mac_ra_on_cont_res(r.c, (*C.uint8_t)(unsafe.Pointer(&id[0]))))
}
func (r *MACRAEntity) State() int {
	return int(C.mac_ra_state_of(r.c))
}

// MAC RA state enum mirror.
const (
	MACRAIdle        = 0
	MACRAPreambleTx  = 1
	MACRAWaitRAR     = 2
	MACRAWaitMSGB    = 3
	MACRAMsg3Tx      = 4
	MACRAWaitContRes = 5
	MACRASuccess     = 6
	MACRAFailed      = 7
)

// ─── DRX ────────────────────────────────────────────────────────

type MACDRXState struct{ c *C.struct_mac_drx_state }
type MACDRXConfig struct {
	OnDurationMs      uint32
	InactivityMs      uint32
	RetxTimerMs       uint32
	ShortCycleMs      uint32
	ShortCycleTimerMs uint32
	LongCycleMs       uint32
	StartOffsetMs     uint32
}

func MACDRXNew(cfg MACDRXConfig, nowMs uint64) *MACDRXState {
	c := (*C.struct_mac_drx_state)(C.calloc(1, C.sizeof_struct_mac_drx_state))
	var cc C.struct_mac_drx_config
	cc.on_duration_ms = C.uint32_t(cfg.OnDurationMs)
	cc.inactivity_ms = C.uint32_t(cfg.InactivityMs)
	cc.retx_timer_ms = C.uint32_t(cfg.RetxTimerMs)
	cc.short_cycle_ms = C.uint32_t(cfg.ShortCycleMs)
	cc.short_cycle_timer_ms = C.uint32_t(cfg.ShortCycleTimerMs)
	cc.long_cycle_ms = C.uint32_t(cfg.LongCycleMs)
	cc.start_offset_ms = C.uint32_t(cfg.StartOffsetMs)
	C.mac_drx_init(c, &cc, C.uint64_t(nowMs))
	return &MACDRXState{c: c}
}
func (d *MACDRXState) Free()                   { C.free(unsafe.Pointer(d.c)); d.c = nil }
func (d *MACDRXState) PDCCHNewTx(nowMs uint64) { C.mac_drx_pdcch_new_tx(d.c, C.uint64_t(nowMs)) }
func (d *MACDRXState) HARQNack(nowMs uint64, pid uint8) {
	C.mac_drx_harq_nack(d.c, C.uint64_t(nowMs), C.uint8_t(pid))
}
func (d *MACDRXState) HARQAck(pid uint8) { C.mac_drx_harq_ack(d.c, C.uint8_t(pid)) }
func (d *MACDRXState) RAContResTimer(running bool) {
	r := C.int(0)
	if running {
		r = 1
	}
	C.mac_drx_ra_cont_res_timer(d.c, r)
}
func (d *MACDRXState) RAResponseWindow(running bool) {
	r := C.int(0)
	if running {
		r = 1
	}
	C.mac_drx_ra_response_window(d.c, r)
}
func (d *MACDRXState) MSGBResponseTimer(running bool) {
	r := C.int(0)
	if running {
		r = 1
	}
	C.mac_drx_msgb_response(d.c, r)
}
func (d *MACDRXState) Tick(nowMs uint64) { C.mac_drx_tick(d.c, C.uint64_t(nowMs)) }
func (d *MACDRXState) ActiveTime(nowMs uint64) bool {
	return C.mac_drx_active_time(d.c, C.uint64_t(nowMs)) != 0
}

// ─── MCS/TBS helpers ────────────────────────────────────────────

func MACMCSFromCQI(cqi uint8) uint8 { return uint8(C.mac_mcs_from_cqi(C.uint8_t(cqi))) }
func MACTBSCompute(mcs uint8, nPRB, nREPerPRB uint32, layers uint8) uint32 {
	return uint32(C.mac_tbs_compute(C.uint8_t(mcs), C.uint32_t(nPRB),
		C.uint32_t(nREPerPRB), C.uint8_t(layers)))
}

// ─── MAC entity + lifecycle ────────────────────────────────────

func RRCMACEstablish(ueID uint32, cRNTI uint16) error {
	rc := C.gnb_up_mac_establish(C.uint32_t(ueID), C.uint16_t(cRNTI))
	if rc != 0 {
		return fmt.Errorf("gnb_up_mac_establish: rc=%d", int(rc))
	}
	return nil
}
func RRCMACReset(ueID uint32) error {
	rc := C.gnb_up_mac_reset(C.uint32_t(ueID))
	if rc != 0 {
		return fmt.Errorf("gnb_up_mac_reset: rc=%d", int(rc))
	}
	return nil
}
func RRCMACRelease(ueID uint32) error {
	rc := C.gnb_up_mac_release(C.uint32_t(ueID))
	if rc != 0 {
		return fmt.Errorf("gnb_up_mac_release: rc=%d", int(rc))
	}
	return nil
}

// GTPEncodeGPDU builds a GTP-U G-PDU (TS 29.281 §5.1, message_type
// 0xFF) wrapping `tPDU` with the given TEID. Header is 8 bytes,
// no optional S/E/PN fields.
func GTPEncodeGPDU(teid uint32, tPDU []byte) ([]byte, error) {
	out := make([]byte, 12+len(tPDU))
	var n C.uint32_t
	var p unsafe.Pointer
	if len(tPDU) > 0 {
		p = unsafe.Pointer(&tPDU[0])
	}
	rc := C.gtp_encode_gpdu(
		C.uint32_t(teid),
		(*C.uint8_t)(p), C.uint32_t(len(tPDU)),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.uint32_t(len(out)), &n,
	)
	if rc != 0 {
		return nil, fmt.Errorf("gtp_encode_gpdu: rc=%d", int(rc))
	}
	return out[:n], nil
}

// ─── F1-U GTP-U socket + TEID management (DU side) ──────────────────
//
// These mirror the CU-UP's ocu/internal/up wrappers. The DU opens its
// F1-U socket toward the CU-UP, allocates a local (DL) TEID per DRB, and
// binds the CU-UP's remote (UL) TEID + address discovered from the F1AP UE
// Context Modification. service_ul then forwards each reassembled UL DRB
// SDU as a G-PDU on the tunnel (teid_lookup_by_ue_drb → gtp_socket_send).

// F1UOpen brings up the DU's F1-U GTP-U socket bound to bindAddr:bindPort
// (toward the CU-UP). Idempotent-ish: the C side returns -EALREADY if the
// socket is already open.
func F1UOpen(bindAddr string, bindPort uint16) error {
	c := C.CString(bindAddr)
	defer C.free(unsafe.Pointer(c))
	rc := C.gnb_up_f1u_open(c, C.uint16_t(bindPort))
	if rc != 0 {
		return fmt.Errorf("gnb_up_f1u_open(%s:%d): rc=%d", bindAddr, bindPort, int(rc))
	}
	return nil
}

// TEIDAlloc allocates a fresh local F1-U TEID bound to (ueID, drbID) —
// the DU's own DL TEID, advertised back to the CU in the F1 response.
func TEIDAlloc(ueID uint32, drbID uint8) uint32 {
	return uint32(C.gnb_up_teid_alloc(C.uint32_t(ueID), C.uint8_t(drbID)))
}

// TEIDBindRemote records the CU-UP-side (UL) TEID + address for a local
// TEID, from the F1AP UEContextModification's ULUPTNLInformation.
func TEIDBindRemote(localTEID, remoteTEID uint32, peerAddr string, peerPort uint16) error {
	c := C.CString(peerAddr)
	defer C.free(unsafe.Pointer(c))
	rc := C.gnb_up_teid_bind_remote(
		C.uint32_t(localTEID), C.uint32_t(remoteTEID), c, C.uint16_t(peerPort))
	if rc != 0 {
		return fmt.Errorf("gnb_up_teid_bind_remote: rc=%d", int(rc))
	}
	return nil
}

// TEIDReleaseUEDRB releases the F1-U tunnel of a UE's DRB (F1AP DRB to
// Be Released, TS 38.473 8.3.4).
func TEIDReleaseUEDRB(ueID uint32, drbID uint8) error {
	if rc := C.gnb_up_teid_release_ue_drb(C.uint32_t(ueID), C.uint8_t(drbID)); rc != 0 {
		return fmt.Errorf("gnb_up_teid_release_ue_drb: rc=%d", int(rc))
	}
	return nil
}

// TEIDRelease rolls back one locally allocated F1-U tunnel. DRB setup uses it
// when a later step fails so F1 never leaves a half-configured bearer behind.
func TEIDRelease(localTEID uint32) error {
	rc := C.gnb_up_teid_release(C.uint32_t(localTEID))
	if rc != 0 {
		return fmt.Errorf("gnb_up_teid_release: rc=%d", int(rc))
	}
	return nil
}

// GTPDecoded is what GTPDecode returns.
type GTPDecoded struct {
	MessageType uint8
	TEID        uint32
	FlagE       bool
	FlagS       bool
	FlagPN      bool
	SeqNum      uint16
	NPDUNumber  uint8
	NextExtType uint8
	Payload     []byte
}

// GTPDecode parses a GTP-U PDU.
func GTPDecode(pdu []byte) (*GTPDecoded, error) {
	if len(pdu) == 0 {
		return nil, fmt.Errorf("empty GTP-U PDU")
	}
	var h C.struct_gtp_u_hdr
	var pay *C.uint8_t
	var pn C.uint32_t
	rc := C.gtp_decode(
		(*C.uint8_t)(unsafe.Pointer(&pdu[0])), C.uint32_t(len(pdu)),
		&h, &pay, &pn,
	)
	if rc != 0 {
		return nil, fmt.Errorf("gtp_decode: rc=%d", int(rc))
	}
	return &GTPDecoded{
		MessageType: uint8(h.message_type),
		TEID:        uint32(h.teid),
		FlagE:       h.flag_e != 0,
		FlagS:       h.flag_s != 0,
		FlagPN:      h.flag_pn != 0,
		SeqNum:      uint16(h.seq_num),
		NPDUNumber:  uint8(h.n_pdu_number),
		NextExtType: uint8(h.next_ext_type),
		Payload:     C.GoBytes(unsafe.Pointer(pay), C.int(pn)),
	}, nil
}

// DLRRCMessage forwards an F1AP DL RRC MESSAGE TRANSFER (TS 38.473
// §8.4) payload down through the C MAC layer. The PDU is opaque from
// the bridge's perspective — the C side maps (ue_id, srb_id) onto
// the right RLC-AM/UM context and lets the MAC scheduler pick it up.
func DLRRCMessage(ueID uint32, srbID uint8, pdu []byte) error {
	var p unsafe.Pointer
	if len(pdu) > 0 {
		p = unsafe.Pointer(&pdu[0])
	}
	rc := C.gnb_up_dl_srb_pdu(
		C.uint32_t(ueID),
		C.uint8_t(srbID),
		p,
		C.size_t(len(pdu)),
	)
	if rc != 0 {
		return fmt.Errorf("gnb_up_dl_srb_pdu: rc=%d", int(rc))
	}
	noteDLRRC(ueID, len(pdu))
	return nil
}

// SetContentionID records a UE's Contention Resolution Identity (the
// 6-octet Msg3 CCCH SDU) against its C-RNTI, for the oai-pnf profile's
// golden-Msg4 splice. No-op-safe: len(id) must be 6.
func SetContentionID(cRNTI uint16, id []byte) error {
	if len(id) != 6 {
		return fmt.Errorf("contention id must be 6 bytes, got %d", len(id))
	}
	C.gnb_up_set_contention_id(C.uint16_t(cRNTI),
		(*C.uint8_t)(unsafe.Pointer(&id[0])))
	return nil
}

// MIBTable installs the codec-generated MIB table: 64 BCCH-BCH-Message
// UPER encodings (3 bytes each), one per systemFrameNumber value, from
// odu/internal/sib BuildMIBTable. The C broadcaster indexes it by the
// transmit frame's six SFN MSBs, so the live SFN is carried in the
// codec-generated bytes with no bit-splicing on the emission path.
func MIBTable(tbl []byte) error {
	if len(tbl) != 64*3 {
		return fmt.Errorf("MIB table must be %d bytes, got %d", 64*3, len(tbl))
	}
	rc := C.gnb_up_mib_table(unsafe.Pointer(&tbl[0]))
	if rc != 0 {
		return fmt.Errorf("gnb_up_mib_table: rc=%d", int(rc))
	}
	return nil
}

// LCHQoS configures a logical channel's QoS in the MAC scheduler (LCP
// priority / PBR / BSD + 5QI / QFI) and, for a DRB, the S-NSSAI of its
// F1 DRB Information (sst 0 = none): the RRM slice policy entry the UE's
// PRBs are counted against. pbrKbps 0xffffffff = infinite.
func LCHQoS(ueID uint32, cRNTI uint16, lcid, lcg, prio uint8, pbrKbps uint32, bsdMs uint16, fiveQI uint8, qfi uint32,
	sst uint8, sdPresent bool, sd uint32) error {
	rc := C.gnb_up_lch_qos(C.uint32_t(ueID), C.uint16_t(cRNTI),
		C.uint8_t(lcid), C.uint8_t(lcg), C.uint8_t(prio),
		C.uint32_t(pbrKbps), C.uint16_t(bsdMs), C.uint8_t(fiveQI), C.uint32_t(qfi),
		C.uint8_t(sst), C.uint8_t(boolToInt(sdPresent)), C.uint32_t(sd))
	if rc != 0 {
		return fmt.Errorf("gnb_up_lch_qos: rc=%d", int(rc))
	}
	return nil
}

// SlicePolicy is one RRMPolicyRatio member for the scheduler (TS 28.541
// RRMPolicyRatio with resourceType PRB / PRB_DL / PRB_UL): the S-NSSAI and
// the max / min / dedicated ratios per direction, in percent of the grid.
type SlicePolicy struct {
	SST                                uint8
	SDPresent                          bool
	SD                                 uint32
	DLMaxPct, DLMinPct, DLDedicatedPct uint8
	ULMaxPct, ULMinPct, ULDedicatedPct uint8
	// The RRMPolicyRBAlloc segment per direction, carrier PRBs (count 0: none).
	DLRBStart, DLRBCount, ULRBStart, ULRBCount uint16
}

// The slice policy in force, as the scheduler took it.
var (
	slicePolicyMu  sync.Mutex
	slicePolicyNow []SlicePolicy
)

// ApplySlicePolicy installs the cell's RRM slice policy in the scheduler
// (odu/c/include/sched/gnb_slice.h); an empty list clears it. The C side
// validates the ratios and their sums and refuses the whole list.
func ApplySlicePolicy(entries []SlicePolicy) error {
	slicePolicyMu.Lock()
	defer slicePolicyMu.Unlock()
	if err := applySlicePolicy(entries); err != nil {
		return err
	}
	slicePolicyNow = append([]SlicePolicy(nil), entries...)
	return nil
}

// UpdateSlicePolicy sets the entries of the given S-NSSAIs in the policy in
// force, adding those it does not hold, and installs the result: the
// scheduler takes all of it or none (the policy in force stays).
func UpdateSlicePolicy(entries []SlicePolicy) error {
	slicePolicyMu.Lock()
	defer slicePolicyMu.Unlock()
	next := append([]SlicePolicy(nil), slicePolicyNow...)
	for _, e := range entries {
		i := 0
		for ; i < len(next); i++ {
			if next[i].SST == e.SST && next[i].SDPresent == e.SDPresent && next[i].SD == e.SD {
				break
			}
		}
		if i == len(next) {
			next = append(next, e)
		} else {
			// A ratio update (the RIC's) leaves the O1 RB segment in place.
			if e.DLRBCount == 0 && e.ULRBCount == 0 {
				e.DLRBStart, e.DLRBCount, e.ULRBStart, e.ULRBCount = next[i].DLRBStart, next[i].DLRBCount, next[i].ULRBStart, next[i].ULRBCount
			}
			next[i] = e
		}
	}
	if err := applySlicePolicy(next); err != nil {
		return err
	}
	slicePolicyNow = next
	return nil
}

func applySlicePolicy(entries []SlicePolicy) error {
	if len(entries) > int(C.GNB_SLICE_MAX) {
		return fmt.Errorf("slice policy: %d entries, this build carries %d", len(entries), int(C.GNB_SLICE_MAX))
	}
	if len(entries) == 0 {
		if rc := C.gnb_up_slice_policy_set(nil, 0); rc != 0 {
			return fmt.Errorf("gnb_up_slice_policy_set: rc=%d", int(rc))
		}
		return nil
	}
	list := make([]C.struct_gnb_slice_policy, len(entries))
	for i, e := range entries {
		list[i].sst = C.uint8_t(e.SST)
		list[i].sd_present = C.uint8_t(boolToInt(e.SDPresent))
		list[i].sd = C.uint32_t(e.SD)
		list[i].dl_max_pct, list[i].dl_min_pct, list[i].dl_dedicated_pct = C.uint8_t(e.DLMaxPct), C.uint8_t(e.DLMinPct), C.uint8_t(e.DLDedicatedPct)
		list[i].ul_max_pct, list[i].ul_min_pct, list[i].ul_dedicated_pct = C.uint8_t(e.ULMaxPct), C.uint8_t(e.ULMinPct), C.uint8_t(e.ULDedicatedPct)
		list[i].dl_rb_start, list[i].dl_rb_count = C.uint16_t(e.DLRBStart), C.uint16_t(e.DLRBCount)
		list[i].ul_rb_start, list[i].ul_rb_count = C.uint16_t(e.ULRBStart), C.uint16_t(e.ULRBCount)
	}
	if rc := C.gnb_up_slice_policy_set(&list[0], C.unsigned(len(list))); rc != 0 {
		return fmt.Errorf("gnb_up_slice_policy_set: rc=%d (a ratio above 100, dedicated > min > max, or sums above 100)", int(rc))
	}
	return nil
}

// ULRxNote tells the scheduler a UL PUSCH was received for the C-RNTI so it
// consumes the UE's demand and advances its UL HARQ process.
func ULRxNote(cRNTI uint16, bytes uint32, crcOK bool) {
	ok := C.int(0)
	if crcOK {
		ok = 1
	}
	C.gnb_up_ul_rx_note(C.uint16_t(cRNTI), C.uint32_t(bytes), ok)
}

// Msg4FromCU hands the CU's RRCSetup (F1AP DL RRC Message Transfer,
// SRB 0) to the L2 worker as this UE's Msg4 payload — the DU transmits
// what the CU built (TS 38.473 §8.4.2), with the Contention Resolution
// Identity MAC CE the DU recorded from Msg3 (TS 38.321 §5.1.5).
func Msg4FromCU(cRNTI uint16, rrc []byte) error {
	if len(rrc) == 0 {
		return fmt.Errorf("bridge: empty Msg4 RRC")
	}
	rc := C.gnb_up_msg4_from_cu(C.uint16_t(cRNTI),
		unsafe.Pointer(&rrc[0]), C.size_t(len(rrc)))
	if rc != 0 {
		return fmt.Errorf("gnb_up_msg4_from_cu: rc=%d", int(rc))
	}
	return nil
}

// DLSRBRRC delivers a CU-originated SRB RRC PDU to the UE over the oai-pnf
// connected-mode DL path: C PDCP-frames it (SRB PDCP Data PDU), wraps it in
// an RLC-AM AMD PDU via the per-(UE,LCID) DL AM entity, and stages it for
// the l2_worker slot-loop emitter (PDCCH C-RNTI + PDSCH). Bypasses the
// cmd_ring path used by DLRRCMessage, which is starved in that profile.
func DLSRBRRC(ueID uint32, cRNTI uint16, srbID uint8, rrc []byte) error {
	if len(rrc) == 0 {
		return nil
	}
	rc := C.gnb_up_dl_srb_rrc(C.uint32_t(ueID), C.uint16_t(cRNTI), C.uint8_t(srbID),
		unsafe.Pointer(&rrc[0]), C.size_t(len(rrc)))
	if rc != 0 {
		return fmt.Errorf("gnb_up_dl_srb_rrc: rc=%d", int(rc))
	}
	return nil
}

// SetPendingDLSRB stages a downlink SRB PDU (e.g. an RLC-AM STATUS ACK)
// for the l2_worker slot loop to emit as PDCCH(C-RNTI)+PDSCH toward the
// PNF/UE (oai-pnf connected-mode DL). Consumed once, on the next frame.
func SetPendingDLSRB(cRNTI uint16, lcid uint8, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	rc := C.gnb_up_set_pending_dl_srb(C.uint16_t(cRNTI), C.uint8_t(lcid),
		unsafe.Pointer(&data[0]), C.size_t(len(data)))
	if rc != 0 {
		return fmt.Errorf("gnb_up_set_pending_dl_srb: rc=%d", int(rc))
	}
	return nil
}

// SISchedule is the physical TS 38.331 SI-window tuple installed in DU-C.
// Values are deliberately not ASN.1 enumeration indexes.
type SISchedule struct {
	PeriodicityRF     uint16
	WindowPosition    uint16
	WindowLengthSlots uint16
	SlotsPerFrame     uint16
}

func (s SISchedule) validate() error {
	switch s.PeriodicityRF {
	case 8, 16, 32, 64, 128, 256, 512:
	default:
		return fmt.Errorf("periodicity_rf=%d is not a physical rf8..rf512 value", s.PeriodicityRF)
	}
	if s.WindowPosition < 1 || s.WindowPosition > 256 {
		return fmt.Errorf("window_position=%d must be in 1..256", s.WindowPosition)
	}
	switch s.WindowLengthSlots {
	case 5, 10, 20, 40, 80, 160, 320, 640, 1280:
	default:
		return fmt.Errorf(
			"window_length_slots=%d is unsupported by the active mu=0..3 cell",
			s.WindowLengthSlots)
	}
	switch s.SlotsPerFrame {
	case 10, 20, 40, 80:
	default:
		return fmt.Errorf("slots_per_frame=%d must be one of 10,20,40,80", s.SlotsPerFrame)
	}
	x := uint32(s.WindowPosition-1) * uint32(s.WindowLengthSlots)
	periodSlots := uint32(s.PeriodicityRF) * uint32(s.SlotsPerFrame)
	if x/uint32(s.SlotsPerFrame) >= uint32(s.PeriodicityRF) ||
		x+uint32(s.WindowLengthSlots) > periodSlots {
		return fmt.Errorf(
			"window position %d and length %d do not fit rf%d at %d slots/frame",
			s.WindowPosition, s.WindowLengthSlots,
			s.PeriodicityRF, s.SlotsPerFrame)
	}
	return nil
}

// SIBroadcast stores an SI payload/schedule and toggles its periodic BCCH
// broadcast. Local TS 38.473 v19.3.0 clause 8.6.1 says the System
// Information Delivery procedure commands the gNB-DU to broadcast the
// requested SystemInformation messages including Other SI. For types 2..32,
// DU-C requires the exact four-field schedule whenever a payload is stored or
// broadcast is enabled; it applies that schedule before payload and enable.
// Type 1 is the separately timed SIB1 store and therefore takes nil.
func SIBroadcast(
	siType uint8,
	enable bool,
	payload []byte,
	schedule *SISchedule,
) error {
	if siType < 1 || siType > 32 {
		return fmt.Errorf("si_type=%d must be in 1..32", siType)
	}
	if siType == 1 {
		if schedule != nil {
			return fmt.Errorf("SIB1 uses its configured SSB/SIB1 cadence, not an Other-SI schedule")
		}
	} else if (enable || len(payload) > 0) && schedule == nil {
		return fmt.Errorf("Other SI type %d requires its configured SIB1 schedule", siType)
	}
	if schedule != nil {
		if err := schedule.validate(); err != nil {
			return fmt.Errorf("Other SI type %d schedule: %w", siType, err)
		}
	}
	var p unsafe.Pointer
	if len(payload) > 0 {
		p = unsafe.Pointer(&payload[0])
	}
	var cSchedule *C.struct_gnb_si_schedule
	if schedule != nil {
		c := &C.struct_gnb_si_schedule{
			periodicity_rf:      C.uint16_t(schedule.PeriodicityRF),
			window_position:     C.uint16_t(schedule.WindowPosition),
			window_length_slots: C.uint16_t(schedule.WindowLengthSlots),
			slots_per_frame:     C.uint16_t(schedule.SlotsPerFrame),
		}
		cSchedule = c
	}
	en := C.int(0)
	if enable {
		en = 1
	}
	rc := C.gnb_up_si_broadcast(
		C.uint8_t(siType), en, p, C.size_t(len(payload)), cSchedule)
	if rc != 0 {
		return fmt.Errorf("gnb_up_si_broadcast: rc=%d", int(rc))
	}
	return nil
}

// PlanBCCH hands the scheduler SIB1's paging plan and other-SI search
// space (plan_cfg.paging / .other_si) before the cell's scheduler starts.
// X, the PDCCH monitoring occasions per SS/PBCH block in a PO, is 1: this
// SIB1 carries no nrofPDCCH-MonitoringOccasionPerSSB-InPO.
func PlanBCCH(b sib.PlanBCCH) error {
	if len(b.PagingFirstMO) > 4 {
		return fmt.Errorf("plan BCCH: %d first paging monitoring occasions, at most 4", len(b.PagingFirstMO))
	}
	pg := C.struct_plan_paging_cfg{
		default_cycle_rf: C.uint16_t(b.PagingCycleRF), n_divisor: C.uint8_t(b.PagingN),
		pf_offset: C.uint8_t(b.PagingPFOffset), ns: C.uint8_t(b.PagingNs),
		n_first_mo: C.uint8_t(len(b.PagingFirstMO)), mo_per_ssb: 1,
		search_space_id: C.uint8_t(b.PagingSS),
		ss_period_slots: C.uint16_t(b.SSPeriodSlots), ss_offset_slots: C.uint16_t(b.SSOffsetSlots),
		mod_period_rf: C.uint16_t(b.ModPeriodRF),
	}
	for i, v := range b.PagingFirstMO {
		pg.first_mo[i] = C.uint16_t(v)
	}
	osi := C.struct_plan_other_si_cfg{
		set: 1, search_space_id: C.uint8_t(b.OtherSISS),
		ss_period_slots: C.uint16_t(b.SSPeriodSlots), ss_offset_slots: C.uint16_t(b.SSOffsetSlots),
	}
	if rc := C.gnb_up_plan_bcch(&pg, &osi); rc != 0 {
		return fmt.Errorf("gnb_up_plan_bcch: rc=%d", int(rc))
	}
	return nil
}

// UEContextModify enqueues a delta on the CP->UP ring (TS 38.473
// §8.3.2 UE Context Modification). The C side validates against the
// existing context; ack arrives as EV_UE_CONTEXT_MODIFY_COMPLETE.
func UEContextModify(ueID uint32, delta []byte) error {
	var p unsafe.Pointer
	if len(delta) > 0 {
		p = unsafe.Pointer(&delta[0])
	}
	rc := C.gnb_up_ue_context_modify(C.uint32_t(ueID), p, C.size_t(len(delta)))
	if rc != 0 {
		return fmt.Errorf("gnb_up_ue_context_modify: rc=%d", int(rc))
	}
	return nil
}

// CellConfig pushes a cell-level config blob down to the C side. The
// MAC/scheduler consult it for served cell parameters; the bridge
// treats it as opaque bytes so the YANG-typed callers (config and
// NETCONF edit-config) can choose their own serialisation.
func CellConfig(cellID uint32, cfg []byte) error {
	var p unsafe.Pointer
	if len(cfg) > 0 {
		p = unsafe.Pointer(&cfg[0])
	}
	rc := C.gnb_up_cell_config(C.uint32_t(cellID), p, C.size_t(len(cfg)))
	if rc != 0 {
		return fmt.Errorf("gnb_up_cell_config: rc=%d", int(rc))
	}
	return nil
}

// LiveSFNSlot is the MAC's current radio time: the SFN/slot of the latest
// SLOT.indication the L2 worker processed. ok is false before the PNF clock
// runs. The DU stamps every log record with it; the MAC knows no other time.
func LiveSFNSlot() (sfn, slot uint16, ok bool) {
	var cSFN, cSlot C.uint16_t
	if C.gnb_up_live_sfn_slot(&cSFN, &cSlot) != 0 {
		return 0, 0, false
	}
	return uint16(cSFN), uint16(cSlot), true
}
