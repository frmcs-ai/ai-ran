// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include "up_api.h"
#include "common/gnb_capacity.h"
*/
import "C"

// SetMaxUEs sets the cell's configured UE capacity in the C data path.
//
// Every per-UE table there -- the scheduler, MAC and RLC entities, the
// Msg4 queue, the DL SRB queue -- derives from this one value. Before
// it existed they each carried their own constant, and the smallest
// (eight queued Msg4s) bound the cell without appearing in any log.
//
// Returns the capacity actually in force. The C side clamps to the
// build's compile-time ceiling, so a caller asking for more than the
// static tables can hold gets the ceiling back rather than a cell that
// admits UEs it cannot serve. Callers should compare and complain.
func SetMaxUEs(n int32) int32 {
	if n < 0 {
		n = 0
	}
	return int32(C.l2_set_max_ues(C.uint(n)))
}

// MaxUEs is the cell capacity currently in force in the C data path.
//
// Exposed mainly so callers and tests can derive a valid UE id rather
// than assuming one. Hardcoded ids are how a capacity change turns into
// an unrelated-looking failure: a HARQ test used ue 88 and started
// reporting "no retx TB" when the UE table stopped being 1024 entries,
// because an out-of-range stash and a refused one look the same from
// Go.
func MaxUEs() int32 { return int32(C.gnb_capacity_max_ues()) }
