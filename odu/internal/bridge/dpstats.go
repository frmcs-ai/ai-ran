// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

// #include <stdint.h>
// #include "up_api.h"
import "C"

import (
	"context"
	"time"
)

// DPStats is the consolidated data-path counter snapshot the C L2 /
// GTP / nFAPI path maintains. Field names use the local PM/E2SM-KPM
// registry convention (camelCase, dot-scoped) so they land in PM and
// E2SM indications unchanged.
type DPStats struct {
	// F1-U GTP-U (the DU's N3-equivalent user-plane transport).
	GTPRxGPDU      uint64 // drb.f1u.rxGpdu
	GTPRxBytes     uint64 // drb.f1u.rxBytes
	GTPTxPackets   uint64 // drb.f1u.txPackets
	GTPTxBytes     uint64 // drb.f1u.txBytes
	GTPDecodeErr   uint64 // drb.f1u.decodeErr
	GTPUnknownTEID uint64 // drb.f1u.unknownTeid
	GTPEndMarker   uint64 // drb.f1u.endMarker

	// nFAPI P7 timing / consistency (SCF 222 §3.4).
	NFAPITimingLate     uint64 // nfapi.p7.timingLate
	NFAPITimingEarly    uint64 // nfapi.p7.timingEarly
	NFAPITimingK2       uint64 // nfapi.p7.k2Violations
	NFAPIBadNUE         uint64 // nfapi.p7.badNUe
	NFAPIDropUnknown    uint64 // nfapi.p7.dropUnknownId
	NFAPIExternalTXFail uint64 // nfapi.p7.externalTxFail

	// Scheduler core / RLC robustness.
	SchedUEs       uint64 // mac.sched.ues
	SchedUERejects uint64 // mac.sched.ueRejects
	SchedDrops     uint64 // mac.sched.queueDrops
	RLCEntRejects  uint64 // rlc.ent.fullRejects

	// F1 downlink delivery currently implemented on air (DL SRB / BCCH).
	DLSRBTx     uint64 // mac.dlsrb.txTB
	BCCHTx      uint64 // mac.bcch.txTB
	SINoPayload uint64 // mac.bcch.noPayload

	// Previously-silent hot-path losses.
	TXRingDrops    uint64 // l2.txRing.drops
	ULOutRingDrops uint64 // l2.ulOutRing.drops
	ULRLCPushFail  uint64 // rlc.ul.pushFail
	DDDSSendFail   uint64 // drb.f1u.dddsSendFail
}

// DataPathStats reads the current C-side data-path counters.
func DataPathStats() DPStats {
	var raw [C.GNB_UP_DP_STATS_FIELDS]C.uint64_t
	C.gnb_up_stats_dp(&raw[0])
	return DPStats{
		GTPRxGPDU:           uint64(raw[C.DP_GTP_RX_GPDU]),
		GTPRxBytes:          uint64(raw[C.DP_GTP_RX_BYTES]),
		GTPTxPackets:        uint64(raw[C.DP_GTP_TX_PACKETS]),
		GTPTxBytes:          uint64(raw[C.DP_GTP_TX_BYTES]),
		GTPDecodeErr:        uint64(raw[C.DP_GTP_DECODE_ERR]),
		GTPUnknownTEID:      uint64(raw[C.DP_GTP_UNKNOWN_TEID]),
		GTPEndMarker:        uint64(raw[C.DP_GTP_END_MARKER]),
		NFAPITimingLate:     uint64(raw[C.DP_NFAPI_TIMING_LATE]),
		NFAPITimingEarly:    uint64(raw[C.DP_NFAPI_TIMING_EARLY]),
		NFAPITimingK2:       uint64(raw[C.DP_NFAPI_TIMING_K2]),
		NFAPIBadNUE:         uint64(raw[C.DP_NFAPI_BAD_NUE]),
		NFAPIDropUnknown:    uint64(raw[C.DP_NFAPI_DROP_UNKNOWN]),
		NFAPIExternalTXFail: uint64(raw[C.DP_NFAPI_EXTERNAL_TX_FAIL]),
		SchedUEs:            uint64(raw[C.DP_SCHED_UES]),
		SchedUERejects:      uint64(raw[C.DP_SCHED_UE_REJECTS]),
		SchedDrops:          uint64(raw[C.DP_SCHED_DROPS]),
		RLCEntRejects:       uint64(raw[C.DP_RLC_ENT_REJECTS]),
		DLSRBTx:             uint64(raw[C.DP_DL_SRB_TX]),
		BCCHTx:              uint64(raw[C.DP_BCCH_TX]),
		SINoPayload:         uint64(raw[C.DP_SI_NO_PAYLOAD]),
		TXRingDrops:         uint64(raw[C.DP_TX_RING_DROPS]),
		ULOutRingDrops:      uint64(raw[C.DP_ULOUT_RING_DROPS]),
		ULRLCPushFail:       uint64(raw[C.DP_UL_RLC_PUSH_FAIL]),
		DDDSSendFail:        uint64(raw[C.DP_DDDS_SEND_FAIL]),
	}
}

// FoldInto writes every field into the PM gauge registry under its
// local registry name, so a single Counters.Sample() surfaces the C
// data-path counters alongside the Go-published ones.
func (s DPStats) FoldInto(c *Counters) {
	if c == nil {
		return
	}
	c.Set("drb.f1u.rxGpdu", int64(s.GTPRxGPDU))
	c.Set("drb.f1u.rxBytes", int64(s.GTPRxBytes))
	c.Set("drb.f1u.txPackets", int64(s.GTPTxPackets))
	c.Set("drb.f1u.txBytes", int64(s.GTPTxBytes))
	c.Set("drb.f1u.decodeErr", int64(s.GTPDecodeErr))
	c.Set("drb.f1u.unknownTeid", int64(s.GTPUnknownTEID))
	c.Set("drb.f1u.endMarker", int64(s.GTPEndMarker))
	c.Set("nfapi.p7.timingLate", int64(s.NFAPITimingLate))
	c.Set("nfapi.p7.timingEarly", int64(s.NFAPITimingEarly))
	c.Set("nfapi.p7.k2Violations", int64(s.NFAPITimingK2))
	c.Set("nfapi.p7.badNUe", int64(s.NFAPIBadNUE))
	c.Set("nfapi.p7.dropUnknownId", int64(s.NFAPIDropUnknown))
	c.Set("nfapi.p7.externalTxFail", int64(s.NFAPIExternalTXFail))
	c.Set("mac.sched.ues", int64(s.SchedUEs))
	c.Set("mac.sched.ueRejects", int64(s.SchedUERejects))
	c.Set("mac.sched.queueDrops", int64(s.SchedDrops))
	c.Set("rlc.ent.fullRejects", int64(s.RLCEntRejects))
	c.Set("mac.dlsrb.txTB", int64(s.DLSRBTx))
	c.Set("mac.bcch.txTB", int64(s.BCCHTx))
	c.Set("mac.bcch.noPayload", int64(s.SINoPayload))
	c.Set("l2.txRing.drops", int64(s.TXRingDrops))
	c.Set("l2.ulOutRing.drops", int64(s.ULOutRingDrops))
	c.Set("rlc.ul.pushFail", int64(s.ULRLCPushFail))
	c.Set("drb.f1u.dddsSendFail", int64(s.DDDSSendFail))
}

// StartDPStatsBridge polls the C data-path counters every `period`
// and folds them into `c`, so PM (and any E2SM consumer of the same
// registry) sees live user-plane counters. Runs until ctx is done.
// A poll happens immediately so counters are populated before the
// first PM tick. A non-positive period leaves the bridge disabled; startup
// validation owns the required PM period.
func StartDPStatsBridge(ctx context.Context, c *Counters, period time.Duration) {
	if c == nil {
		return
	}
	if period <= 0 {
		return
	}
	go func() {
		DataPathStats().FoldInto(c)
		t := time.NewTicker(period)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				DataPathStats().FoldInto(c)
			}
		}
	}()
}
