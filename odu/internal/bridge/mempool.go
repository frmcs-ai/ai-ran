// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

// #include <stdint.h>
// #include "common/gnb_mempool_sizing.h"
import "C"

// CellSizing mirrors struct gnb_cell_sizing. The gNB boot path
// builds one per cell (pulled straight from cp.Config / ctx.GNBContext
// Policy) and hands it to DimensionMempool to learn how many mbufs
// the data path needs before any packet flows.
type CellSizing struct {
	MaxUEs     uint32
	DRBBudget  uint32
	PRBCeiling uint32
}

// MempoolBreakdown returns the per-stage mbuf holding counts plus
// the total. Exported so the webservice /dataplane page can show
// operators exactly what the pool dimensioning added up to.
type MempoolBreakdown struct {
	RLCInflight uint32
	PDCPReorder uint32
	SchedRings  uint32
	NFAPIRings  uint32
	Margin      uint32
	Total       uint32
}

// DimensionMempool calls gnb_mempool_dimension using the mandatory
// engineering capacities compiled from the selected build profile. The
// result is deterministic on both explicitly selected memory backends.
func DimensionMempool(s CellSizing) MempoolBreakdown {
	cs := C.struct_gnb_cell_sizing{
		max_ues:     C.uint32_t(s.MaxUEs),
		drb_budget:  C.uint32_t(s.DRBBudget),
		prb_ceiling: C.uint32_t(s.PRBCeiling),
	}
	b := C.gnb_mempool_dimension(&cs)
	return MempoolBreakdown{
		RLCInflight: uint32(b.rlc_inflight),
		PDCPReorder: uint32(b.pdcp_reorder),
		SchedRings:  uint32(b.sched_rings),
		NFAPIRings:  uint32(b.nfapi_rings),
		Margin:      uint32(b.margin),
		Total:       uint32(b.total),
	}
}

// MempoolByteBudget reports the approximate memory footprint of a
// pool with the supplied mbuf count, using the selected build profile's
// headroom/dataroom. It does not assume a hugepage reservation.
func MempoolByteBudget(nMbufs uint32) uint64 {
	return uint64(C.gnb_mempool_byte_budget(C.uint32_t(nMbufs)))
}
