// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package up is the ocu-up Go control-plane bootstrapper.
//
// The user plane lives entirely in the C library (libocuup.a) — GTP-U
// I/O, PDCP, SDAP, NR-U, RoHC, TEID lifecycle, keepalive. This
// package is the cgo entry point the Go process calls at startup to
// bring those subsystems up, and at shutdown to tear them down.
//
// Control-plane callers (E1AP bearer handlers, RRC, F1AP) drive
// per-UE / per-bearer lifecycle through the typed cgo wrappers in
// sibling packages (ocu/internal/pdcp, ocu/internal/sdap) and
// directly via the C surface exposed in up_api.h.
package up

// #cgo CFLAGS: -I${SRCDIR}/../../c/include
// #cgo LDFLAGS: -L${SRCDIR}/../../c/build -locuup -lpthread -lcrypto -lz
//
// #include <stdlib.h>
// #include "up_api.h"
import "C"

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/sdap"
)

var (
	mu          sync.Mutex
	initialized bool
)

// Config bundles the bind parameters the C library needs.
type Config struct {
	CmdRingSlots                  uint32
	EventRingSlots                uint32
	DLInRingSlots                 uint32
	ULOutRingSlots                uint32
	F1URxRingSlots                uint32
	N3RxRingSlots                 uint32
	MaxActiveUEs                  uint32
	RingSlotBytes                 uint32
	MaxUserPlaneSDUBytes          uint32
	TEIDTableEntries              uint32
	TEIDAllocationAttempts        uint32
	PDCPTXSlots                   uint32
	PDCPRXSlots                   uint32
	PDCPControlBitmapBytes        uint32
	PDCPCodecScratchOverheadBytes uint32
	L2DeliveryBatch               uint32
	L2IdleNanoseconds             uint32
	GTPUDatagramBytes             uint32
	SDAPMaxDRBsPerSession         uint32
	PDCPMaxEntitiesPerUE          uint32
	SDAPMaxSessionsPerUE          uint32
	GTPUKeepaliveEnabled          bool
	GTPUKeepalivePollMS           uint32
	GTPUKeepaliveEchoPeriodMS     uint32
	GTPUKeepaliveMissThreshold    uint32
	GTPUKeepaliveMaxPeers         uint32
	// F1UBindAddr is "ip:port". Empty disables F1-U.
	F1UBindAddr string
	// N3BindAddr is "ip:port". Empty disables N3.
	N3BindAddr string
}

// Init brings up the C user-plane runtime. Order:
//
//  1. gnb_up_init            — rings + entity tables.
//  2. gnb_up_launch_workers  — CP-IPC + L2 worker threads.
//  3. gnb_up_f1u_open        — F1-U GTP-U bind (when configured).
//  4. gnb_up_n3_open         — N3 GTP-U bind (when configured).
//
// Idempotent.
func Init(cfg Config) error {
	mu.Lock()
	defer mu.Unlock()
	if initialized {
		runtimeLogger().Debugf("[cuup-runtime] Init ignored: runtime already initialized")
		return nil
	}
	runtimeLogger().Infof("[cuup-runtime] initializing C user plane max_ues=%d ring_slot_bytes=%d max_sdu_bytes=%d f1u_endpoint=%s n3_endpoint=%s keepalive_enabled=%t keepalive_poll_ms=%d keepalive_period_ms=%d keepalive_miss_threshold=%d",
		cfg.MaxActiveUEs, cfg.RingSlotBytes, cfg.MaxUserPlaneSDUBytes, cfg.F1UBindAddr, cfg.N3BindAddr,
		cfg.GTPUKeepaliveEnabled, cfg.GTPUKeepalivePollMS, cfg.GTPUKeepaliveEchoPeriodMS, cfg.GTPUKeepaliveMissThreshold)
	cc := C.gnb_up_config_t{
		cmd_ring_slots:                    C.uint32_t(cfg.CmdRingSlots),
		event_ring_slots:                  C.uint32_t(cfg.EventRingSlots),
		dl_in_ring_slots:                  C.uint32_t(cfg.DLInRingSlots),
		ul_out_ring_slots:                 C.uint32_t(cfg.ULOutRingSlots),
		f1u_rx_ring_slots:                 C.uint32_t(cfg.F1URxRingSlots),
		n3_rx_ring_slots:                  C.uint32_t(cfg.N3RxRingSlots),
		max_active_ues:                    C.uint32_t(cfg.MaxActiveUEs),
		ring_slot_bytes:                   C.uint32_t(cfg.RingSlotBytes),
		max_user_plane_sdu_bytes:          C.uint32_t(cfg.MaxUserPlaneSDUBytes),
		teid_table_entries:                C.uint32_t(cfg.TEIDTableEntries),
		teid_allocation_attempts:          C.uint32_t(cfg.TEIDAllocationAttempts),
		pdcp_tx_slots:                     C.uint32_t(cfg.PDCPTXSlots),
		pdcp_rx_slots:                     C.uint32_t(cfg.PDCPRXSlots),
		pdcp_control_bitmap_bytes:         C.uint32_t(cfg.PDCPControlBitmapBytes),
		pdcp_codec_scratch_overhead_bytes: C.uint32_t(cfg.PDCPCodecScratchOverheadBytes),
		l2_delivery_batch:                 C.uint32_t(cfg.L2DeliveryBatch),
		l2_idle_nanoseconds:               C.uint32_t(cfg.L2IdleNanoseconds),
		gtpu_datagram_bytes:               C.uint32_t(cfg.GTPUDatagramBytes),
		sdap_max_drbs_per_session:         C.uint32_t(cfg.SDAPMaxDRBsPerSession),
		pdcp_max_entities_per_ue:          C.uint32_t(cfg.PDCPMaxEntitiesPerUE),
		sdap_max_sessions_per_ue:          C.uint32_t(cfg.SDAPMaxSessionsPerUE),
		gtpu_keepalive_enabled:            C.uint8_t(boolToUint8(cfg.GTPUKeepaliveEnabled)),
		gtpu_keepalive_poll_ms:            C.uint32_t(cfg.GTPUKeepalivePollMS),
		gtpu_keepalive_echo_period_ms:     C.uint32_t(cfg.GTPUKeepaliveEchoPeriodMS),
		gtpu_keepalive_miss_threshold:     C.uint32_t(cfg.GTPUKeepaliveMissThreshold),
		gtpu_keepalive_max_peers:          C.uint32_t(cfg.GTPUKeepaliveMaxPeers),
	}
	if rc := C.gnb_up_init(&cc); rc != 0 {
		runtimeLogger().Errorf("[cuup-runtime] C user-plane table/ring initialization failed rc=%d", int(rc))
		return fmt.Errorf("up: gnb_up_init rc=%d", int(rc))
	}
	runtimeLogger().Debugf("[cuup-runtime] C user-plane rings initialized cmd=%d event=%d dl=%d ul=%d f1u_rx=%d n3_rx=%d",
		cfg.CmdRingSlots, cfg.EventRingSlots, cfg.DLInRingSlots, cfg.ULOutRingSlots, cfg.F1URxRingSlots, cfg.N3RxRingSlots)
	// The SDAP entity table is sized from the UE table gnb_up_init just
	// created (TS 37.324 §5.1.1 entity per PDU session), and the Go-side
	// establishment gate (sdap.Establish) is armed by the same call. The
	// C runtime only records the DRB ceiling; without this call every
	// E1 Bearer Context Setup fails at SDAP establishment.
	if err := sdap.Init(cfg.SDAPMaxSessionsPerUE, cfg.SDAPMaxDRBsPerSession); err != nil {
		C.gnb_up_shutdown()
		runtimeLogger().Errorf("[cuup-runtime] SDAP entity table initialization failed: %v", err)
		return fmt.Errorf("up: sdap init: %w", err)
	}
	if rc := C.gnb_up_launch_workers(); rc != 0 {
		sdap.Shutdown()
		C.gnb_up_shutdown()
		runtimeLogger().Errorf("[cuup-runtime] C user-plane worker launch failed rc=%d", int(rc))
		return fmt.Errorf("up: gnb_up_launch_workers rc=%d", int(rc))
	}
	runtimeLogger().Debugf("[cuup-runtime] C user-plane workers started")
	if cfg.F1UBindAddr != "" {
		host, port, err := splitHostPort(cfg.F1UBindAddr)
		if err != nil {
			C.gnb_up_shutdown()
			runtimeLogger().Errorf("[cuup-runtime] invalid F1-U bind endpoint=%s: %v", cfg.F1UBindAddr, err)
			return fmt.Errorf("up: F1U bind %q: %w", cfg.F1UBindAddr, err)
		}
		ch := C.CString(host)
		rc := C.gnb_up_f1u_open(ch, C.uint16_t(port))
		C.free(unsafe.Pointer(ch))
		if rc != 0 {
			C.gnb_up_shutdown()
			runtimeLogger().Errorf("[cuup-runtime] F1-U socket open failed endpoint=%s rc=%d", cfg.F1UBindAddr, int(rc))
			return fmt.Errorf("up: gnb_up_f1u_open rc=%d", int(rc))
		}
		runtimeLogger().Infof("[cuup-runtime] F1-U GTP-U socket ready local_endpoint=%s", cfg.F1UBindAddr)
	}
	if cfg.N3BindAddr != "" {
		host, port, err := splitHostPort(cfg.N3BindAddr)
		if err != nil {
			C.gnb_up_f1u_close()
			C.gnb_up_shutdown()
			runtimeLogger().Errorf("[cuup-runtime] invalid N3 bind endpoint=%s: %v", cfg.N3BindAddr, err)
			return fmt.Errorf("up: N3 bind %q: %w", cfg.N3BindAddr, err)
		}
		ch := C.CString(host)
		rc := C.gnb_up_n3_open(ch, C.uint16_t(port))
		C.free(unsafe.Pointer(ch))
		if rc != 0 {
			C.gnb_up_f1u_close()
			C.gnb_up_shutdown()
			runtimeLogger().Errorf("[cuup-runtime] N3 socket open failed endpoint=%s rc=%d", cfg.N3BindAddr, int(rc))
			return fmt.Errorf("up: gnb_up_n3_open rc=%d", int(rc))
		}
		runtimeLogger().Infof("[cuup-runtime] N3 GTP-U socket ready local_endpoint=%s", cfg.N3BindAddr)
	}
	initialized = true
	runtimeLogger().Infof("[cuup-runtime] C user plane ready")
	return nil
}

// Shutdown closes sockets then tears down the C runtime in reverse
// init order.
func Shutdown() {
	mu.Lock()
	defer mu.Unlock()
	if !initialized {
		runtimeLogger().Debugf("[cuup-runtime] Shutdown ignored: runtime is not initialized")
		return
	}
	runtimeLogger().Infof("[cuup-runtime] stopping C user plane")
	C.gnb_up_n3_close()
	C.gnb_up_f1u_close()
	sdap.Shutdown()
	C.gnb_up_shutdown()
	initialized = false
	runtimeLogger().Infof("[cuup-runtime] C user plane stopped")
}

func boolToUint8(v bool) uint8 {
	if v {
		return 1
	}
	return 0
}
