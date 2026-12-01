// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package up

// #cgo CFLAGS: -I${SRCDIR}/../../c/include
// #cgo LDFLAGS: -L${SRCDIR}/../../c/build -locuup -lpthread -lcrypto -lz
//
// #include "up_api.h"
import "C"

// PDCPCounts snapshots the live TS 38.323 §7.1 COUNT state
// (TX_NEXT / RX_NEXT) of one PDCP entity from the C data path —
// the source feeding the E1/Xn counter-check procedures. ok is
// false when no entity is bound for (ueID, rbID).
func PDCPCounts(ueID uint32, rbID uint8) (txNext, rxNext uint32, ok bool) {
	var tx, rx C.uint32_t
	rc := C.gnb_up_pdcp_get_counts(C.uint32_t(ueID), C.uint8_t(rbID), &tx, &rx)
	if rc != 0 {
		return 0, 0, false
	}
	return uint32(tx), uint32(rx), true
}
