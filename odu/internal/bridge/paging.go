// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include <stdint.h>
#include "up_api.h"
// oduPagingEncode (paging_encode.go), as cgo exports it.
extern int oduPagingEncode(uint8_t *flat, unsigned int n, uint8_t *out, uint32_t capacity, uint32_t *outLen);

static int odu_paging_encoder(const uint8_t *flat, unsigned n, uint8_t *out, uint32_t cap, uint32_t *len)
{
    return oduPagingEncode((uint8_t *)flat, n, out, cap, len);
}
static void odu_register_paging_encoder(void) { gnb_up_set_paging_encoder(odu_paging_encoder); }
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// RegisterPagingEncoder gives the scheduler its RRC Paging encoder
// (oduPagingEncode, the generated codec) before the cell starts.
func RegisterPagingEncoder() {
	C.odu_register_paging_encoder()
}

// PagingAdd queues an F1AP Paging for the scheduler (up_api.h
// gnb_up_paging_add): the UE Identity Index value, the UE's paging
// cycle in radio frames (0: none), the Paging Identity - a 5G-S-TMSI
// (cn, 6 octets) or a full I-RNTI (5 octets) - and the access type.
func PagingAdd(identityIndex, drxRF uint16, cn bool, identity []byte, nonThreeGPP bool) error {
	kind, want := C.uint8_t(1), 5
	if cn {
		kind, want = 0, 6
	}
	if len(identity) != want {
		return fmt.Errorf("paging identity: %d octets, the %s has %d", len(identity),
			map[bool]string{true: "5G-S-TMSI", false: "full I-RNTI"}[cn], want)
	}
	n3 := C.uint8_t(0)
	if nonThreeGPP {
		n3 = 1
	}
	rc := C.gnb_up_paging_add(C.uint16_t(identityIndex), C.uint16_t(drxRF), kind,
		(*C.uint8_t)(unsafe.Pointer(&identity[0])), C.uint32_t(len(identity)), n3)
	if rc != 0 {
		return fmt.Errorf("gnb_up_paging_add: rc=%d", int(rc))
	}
	return nil
}
