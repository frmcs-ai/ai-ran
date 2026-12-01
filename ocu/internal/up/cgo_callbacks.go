// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build cgo

// cgo_callbacks.go exports the C-side counter callback symbols
// declared in include/mmt_up_counters.h. Each one is a single
// atomic add on the bound *Counters. The binding lives in a
// package-level pointer set via SetCgoCountersTarget — called
// once at boot from ocu-up/main.go after upCounters is built.
//
// Thread-safety: every export uses atomic adds, safe from any
// C thread. The package-level pointer is set once before the C
// user-plane is started; subsequent reads see a stable value.
//
// Build constraint: cgo is required (default for standard
// builds). When CGO_ENABLED=0 these symbols are omitted and the
// C side falls back to its own no-op hooks.
package up

/*
#include <stdint.h>
*/
import "C"

import (
	"fmt"
	"sync/atomic"
	"syscall"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

const (
	upLifecycleUESetup         = 1
	upLifecycleUERelease       = 2
	upLifecyclePDCPEstablish   = 10
	upLifecyclePDCPReestablish = 11
	upLifecyclePDCPSuspend     = 12
	upLifecyclePDCPRelease     = 13
	upLifecycleSDAPEstablish   = 20
	upLifecycleSDAPRelease     = 21
)

// cgoTarget is the *Counters the C side bumps. Set at boot via
// SetCgoCountersTarget; nil before that (callbacks no-op).
var cgoTarget atomic.Pointer[Counters]

// SetCgoCountersTarget binds the Counters instance the C-side
// callbacks will mutate. Call once from main after the Counters
// struct is constructed and before the C user-plane is started.
// Calling again replaces the binding; calling with nil unbinds.
func SetCgoCountersTarget(c *Counters) { cgoTarget.Store(c) }

//export mmt_up_on_n3_rx
func mmt_up_on_n3_rx(n C.uint64_t) {
	if c := cgoTarget.Load(); c != nil {
		c.OnN3RxPacket(uint64(n))
	}
}

//export mmt_up_on_n3_tx
func mmt_up_on_n3_tx(n C.uint64_t) {
	if c := cgoTarget.Load(); c != nil {
		c.OnN3TxPacket(uint64(n))
	}
}

//export mmt_up_on_f1u_rx
func mmt_up_on_f1u_rx(n C.uint64_t) {
	if c := cgoTarget.Load(); c != nil {
		c.OnF1URxPacket(uint64(n))
	}
}

//export mmt_up_on_f1u_tx
func mmt_up_on_f1u_tx(n C.uint64_t) {
	if c := cgoTarget.Load(); c != nil {
		c.OnF1UTxPacket(uint64(n))
	}
}

//export mmt_up_on_ul_path
func mmt_up_on_ul_path(stage C.uint32_t, ue C.uint32_t, drb C.uint8_t, teid C.uint32_t, bytes C.uint32_t, rc C.int32_t) {
	stageID, ueID, drbID := uint32(stage), uint32(ue), uint8(drb)
	stageName := map[uint32]string{
		1: "f1u-ingress-enqueue",
		2: "f1u-teid-lookup",
		3: "pdcp-sdap-ul-transform",
		4: "n3-egress",
		5: "f1u-delivery-status", // TS 38.425 5.5.2.2, the DU's frame in the NR RAN Container
		6: "f1u-container-only",  // TS 29.281 5.2.2.6, a G-PDU without a T-PDU
	}[stageID]
	if stageName == "" {
		stageName = fmt.Sprintf("unknown-%d", stageID)
	}
	log := logpkg.Module(runtimeLogger(), "cuup.datapath").With(
		"stage", stageName,
		"teid", fmt.Sprintf("0x%08x", uint32(teid)),
		"packet_bytes", fmt.Sprint(uint32(bytes)),
		"result", fmt.Sprint(int32(rc)),
	)
	if ueID != 0 {
		ctx := logpkg.EventContext{UEID: fmt.Sprintf("cuup-%d", ueID)}
		var err error
		log, err = logpkg.WithContext(log, ctx)
		if err != nil {
			log = logpkg.Module(runtimeLogger(), "cuup.datapath")
		}
		log = log.With("drb_id", fmt.Sprint(drbID), "stage", stageName,
			"teid", fmt.Sprintf("0x%08x", uint32(teid)),
			"packet_bytes", fmt.Sprint(uint32(bytes)), "result", fmt.Sprint(int32(rc)))
	}
	result := int32(rc)
	if result < 0 {
		reason := ""
		if stageID == 3 && result == -int32(syscall.EBADMSG) {
			// TS 38.323 5.8: the receiving PDCP entity discards a PDU whose
			// integrity verification fails. On the rig this is the UE
			// sending a PDU without a MAC-I (or with a wrong one) on a DRB
			// whose CU-UP entity was established with an integrity algorithm.
			reason = " reason=pdcp-integrity-verification-failed (TS 38.323 5.8: PDU discarded)"
		}
		log.Warnf("[cuup-datapath] uplink stage failed stage=%s teid=%#x bytes=%d rc=%d%s", stageName, uint32(teid), uint32(bytes), result, reason)
		return
	}
	if stageID == 3 && result == 0 {
		log.Warnf("[cuup-datapath] PDCP accepted no SDU stage=%s teid=%#x bytes=%d delivered=0", stageName, uint32(teid), uint32(bytes))
		return
	}
	log.Debugf("[cuup-datapath] uplink stage completed stage=%s teid=%#x bytes=%d result=%d", stageName, uint32(teid), uint32(bytes), result)
}

//export mmt_up_on_pdcp_sdu_dl
func mmt_up_on_pdcp_sdu_dl(n C.uint64_t) {
	if c := cgoTarget.Load(); c != nil {
		c.OnPdcpSDUDl(uint64(n))
	}
}

//export mmt_up_on_pdcp_sdu_ul
func mmt_up_on_pdcp_sdu_ul(n C.uint64_t) {
	if c := cgoTarget.Load(); c != nil {
		c.OnPdcpSDUUl(uint64(n))
	}
}

//export mmt_up_on_pdcp_mac_failure
func mmt_up_on_pdcp_mac_failure(n C.uint64_t) {
	if c := cgoTarget.Load(); c != nil {
		c.OnPdcpMACFailure(uint64(n))
	}
	runtimeLogger().Warnf("[pdcp] integrity verification failures reported count=%d", uint64(n))
}

//export mmt_up_on_gtpu_keepalive_miss
func mmt_up_on_gtpu_keepalive_miss() {
	if c := cgoTarget.Load(); c != nil {
		c.OnGTPUKeepaliveMiss()
	}
	runtimeLogger().Warnf("[gtpu] peer keepalive missed")
}

//export mmt_up_on_lifecycle
func mmt_up_on_lifecycle(event C.uint32_t, ue C.uint32_t, bearer C.uint8_t, session C.uint32_t, rc C.int32_t) {
	eventID, ueID, bearerID, sessionID, result := uint32(event), uint32(ue), uint8(bearer), uint32(session), int32(rc)
	completeLifecycle(eventID, ueID, result)
	module, procedure := "cuup.runtime", "unknown"
	switch eventID {
	case upLifecycleUESetup:
		procedure = "ue-context-setup"
	case upLifecycleUERelease:
		procedure = "ue-context-release"
	case upLifecyclePDCPEstablish:
		module, procedure = "pdcp.lifecycle", "establish"
	case upLifecyclePDCPReestablish:
		module, procedure = "pdcp.lifecycle", "re-establish"
	case upLifecyclePDCPSuspend:
		module, procedure = "pdcp.lifecycle", "suspend"
	case upLifecyclePDCPRelease:
		module, procedure = "pdcp.lifecycle", "release"
	case upLifecycleSDAPEstablish:
		module, procedure = "sdap.lifecycle", "establish"
	case upLifecycleSDAPRelease:
		module, procedure = "sdap.lifecycle", "release"
	}
	// This callback reports an in-process CU-UP lifecycle operation, not a
	// transport association. Do not attach the reserved association procedure
	// field by itself: the observability/v2 contract requires event, interface,
	// state and transport whenever an association object is present. The
	// procedure remains explicit in the module and message for filtering.
	base := logpkg.Module(runtimeLogger(), module)
	ctx := logpkg.EventContext{UEID: fmt.Sprintf("cuup-%d", ueID)}
	if sessionID <= 255 && sessionID != 0 {
		pduSessionID := uint8(sessionID)
		ctx.PDUSessionID = &pduSessionID
	}
	log, err := logpkg.WithContext(base, ctx)
	if err != nil {
		log = base
	}
	if bearerID != 0 {
		log = log.With("radio_bearer_id", fmt.Sprint(bearerID))
	}
	if result == 0 {
		log.Infof("[cuup-runtime] C lifecycle completed procedure=%s rc=0", procedure)
		return
	}
	if result == -38 { // Linux ENOSYS: command is intentionally not implemented.
		log.Warnf("[cuup-runtime] C lifecycle unsupported procedure=%s rc=%d", procedure, result)
		return
	}
	log.Errorf("[cuup-runtime] C lifecycle failed procedure=%s rc=%d", procedure, result)
}
