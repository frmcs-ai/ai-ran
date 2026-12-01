// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include "up_api.h"
*/
import "C"

// SRSlotOffset is the scheduling-request occasion offset, in slots, that
// the scheduler arms.
//
// TS 38.213 9.2.4 puts the occasion at the slots where
//
//	(n_f * N_slot^frame,mu + n_s,f - SR_OFFSET) mod SR_PERIODICITY == 0
//
// and TS 38.331 makes the offset dedicated configuration. It is read back
// out of the scheduler rather than taken from the config struct here so
// that what the RRCSetup signals is literally what the scheduler holds:
// a push that never landed shows up as a disagreement instead of as a
// gNB listening on a slot it never told the UE about.
func SRSlotOffset() uint16 {
	return uint16(C.l2_sr_offset())
}

// SROffsetFor is the SR occasion offset the scheduler gave the UE with
// this C-RNTI when it reserved its PUCCH resource: the configured offset
// while that slot has room for the SR PUCCHs, then the next uplink slot of
// the period (per UE, TS 38.331 SchedulingRequestResourceConfig). Before
// the reservation, the configured one.
func SROffsetFor(cRNTI uint16) uint16 {
	return uint16(C.l2_sr_offset_for(C.uint16_t(cRNTI)))
}

// SRPeriodSlots is the periodicity those offsets are taken modulo.
func SRPeriodSlots() uint16 { return uint16(C.l2_sr_period_slots()) }

// CSIReportOffsetSlots is the periodic CSI report occasion offset the
// scheduler arms, read back for the same reason as SRSlotOffset.
func CSIReportOffsetSlots() uint16 {
	return uint16(C.l2_csi_report_offset())
}

// CSIReportOffsetSlotsFor and PUCCHFormat2PRBFor are the per-UE values
// of the dedicated configuration as the scheduler derives them from the
// C-RNTI: the UE's periodic CSI report occasion and its PUCCH format-2
// block. PUCCH format 2 has no multiplexing between UEs (TS 38.211
// 6.3.2.5), so the scheduler spreads the UEs over blocks and uplink slots
// and the RRC configuration carries exactly what it arms.
func CSIReportOffsetSlotsFor(cRNTI uint16) uint16 {
	return uint16(C.l2_csi_report_offset_for(C.uint16_t(cRNTI)))
}

func PUCCHFormat2PRBFor(cRNTI uint16) uint16 {
	return uint16(C.l2_pucch_f2_prb_for(C.uint16_t(cRNTI)))
}

// PUCCHFormat0CSFor is the initialCyclicShift of the UE's format-0
// resource: the shift the scheduler assigned when it admitted the UE, so
// no two admitted UEs hold the same one. ok is false when the C-RNTI
// holds none (the scheduler did not admit it).
func PUCCHFormat0CSFor(cRNTI uint16) (cs int64, ok bool) {
	v := int(C.l2_pucch_f0_cs_for(C.uint16_t(cRNTI)))
	return int64(v), v >= 0
}

// PUCCHFormat0PRBFor is the PRB of the UE's format-0 resource: the block
// of the pool the scheduler gave it beside its cyclic shift. A UE on a
// format-1 resource, or holding none, gets the pool's first PRB
// (fallback), which is where format 1 lives.
func PUCCHFormat0PRBFor(cRNTI uint16, fallback int64) int64 {
	v := int(C.l2_pucch_f0_prb_for(C.uint16_t(cRNTI)))
	if v < 0 {
		return fallback
	}
	return int64(v)
}

// PUCCHFormat1OCCFor is the timeDomainOCC of the UE's format-1 resource:
// beside the cyclic shift, what tells its transmission from another UE's
// on the same resource block (TS 38.211 6.3.2.4.1). ok is false when the
// cell's resource set 0 holds a format-0 resource, or the UE holds none.
func PUCCHFormat1OCCFor(cRNTI uint16) (occ int64, ok bool) {
	v := int(C.l2_pucch_f1_occ_for(C.uint16_t(cRNTI)))
	return int64(v), v >= 0
}
