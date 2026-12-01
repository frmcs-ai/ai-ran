// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include <stdint.h>
#include "up_api.h"
#include "plan/plan.h"
*/
import "C"

import (
	"fmt"
	"time"
)

// The RIC / E3 / dApp controls end in the scheduler (plan.h, "RIC / E3 /
// dApp control"): each call runs on the scheduler's thread and returns its
// verdict; a lease with a validity ends there too.

func validityMS(d time.Duration) (C.uint32_t, error) {
	if d < 0 {
		return 0, fmt.Errorf("validity %v is negative", d)
	}
	ms := d.Milliseconds()
	if ms > int64(^uint32(0)) {
		return 0, fmt.Errorf("validity %v exceeds %d ms", d, ^uint32(0))
	}
	return C.uint32_t(ms), nil
}

// LCHPrioritySet gives a UE's logical channel a LogicalChannelConfig
// priority, 1 (highest) .. 16 (TS 38.331), for validity (0: until changed);
// priority 0 gives the configured one back.
func LCHPrioritySet(ueID uint32, lcid, priority uint8, validity time.Duration) error {
	v, err := validityMS(validity)
	if err != nil {
		return err
	}
	if rc := C.gnb_up_lch_priority_set(C.uint32_t(ueID), C.uint8_t(lcid), C.uint8_t(priority), v); rc != 0 {
		return fmt.Errorf("scheduler refused priority %d for UE %d LCID %d: rc=%d", priority, ueID, lcid, int(rc))
	}
	return nil
}

// PRBCeilingSet caps UE-data PRBs per slot, both directions, for validity
// (0: until changed); 0 lifts the ceiling; a new one replaces the one in
// force.
func PRBCeilingSet(maxPRB uint16, validity time.Duration) error {
	v, err := validityMS(validity)
	if err != nil {
		return err
	}
	if rc := C.gnb_up_prb_ceiling_set(C.uint16_t(maxPRB), v); rc != 0 {
		return fmt.Errorf("scheduler refused a PRB ceiling of %d: rc=%d", maxPRB, int(rc))
	}
	return nil
}

// PRBCeilingNow is the ceiling in force (0: none), as the scheduler reports it.
func PRBCeilingNow() uint16 { return uint16(C.gnb_up_prb_ceiling_now()) }

// UEKPI is what the scheduler measured for one UE (plan.h struct
// plan_ue_kpi): data PDSCHs / PUSCHs, not Msg4 / Msg3; bytes are the
// transport-block sizes of new transmissions, PRBs and counts include
// retransmissions.
type UEKPI struct {
	CRNTI                          uint16
	DLTBs, DLRetx, DLBytes, DLPRBs uint64
	ULTBs, ULRetx, ULBytes, ULPRBs uint64
	HARQAck, HARQNack              uint64
	CQI, RI                        uint8
	DLMCS, ULMCS                   uint8
	OuterLoopOffsetQ4              int32
	DLQueuedBytes                  uint32
}

// UEKPIOf reads the scheduler's measurements of one UE.
func UEKPIOf(ueID uint32) (UEKPI, error) {
	var k C.struct_plan_ue_kpi
	if rc := C.gnb_up_ue_kpi(C.uint32_t(ueID), &k); rc != 0 {
		return UEKPI{}, fmt.Errorf("gnb_up_ue_kpi ue=%d: rc=%d", ueID, int(rc))
	}
	return UEKPI{
		CRNTI: uint16(k.c_rnti),
		DLTBs: uint64(k.dl_tbs), DLRetx: uint64(k.dl_retx), DLBytes: uint64(k.dl_bytes), DLPRBs: uint64(k.dl_prbs),
		ULTBs: uint64(k.ul_tbs), ULRetx: uint64(k.ul_retx), ULBytes: uint64(k.ul_bytes), ULPRBs: uint64(k.ul_prbs),
		HARQAck: uint64(k.harq_ack), HARQNack: uint64(k.harq_nack),
		CQI: uint8(k.cqi), RI: uint8(k.ri), DLMCS: uint8(k.dl_mcs), ULMCS: uint8(k.ul_mcs),
		OuterLoopOffsetQ4: int32(k.ol_offset_q4), DLQueuedBytes: uint32(k.dl_queued_bytes),
	}, nil
}
