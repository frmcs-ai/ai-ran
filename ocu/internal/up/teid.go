// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package up

// #cgo CFLAGS: -I${SRCDIR}/../../c/include
// #cgo LDFLAGS: -L${SRCDIR}/../../c/build -locuup -lpthread -lcrypto -lz
//
// #include <stdlib.h>
// #include "up_api.h"
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// TEIDInvalid is the sentinel returned by AllocTEID on failure.
const TEIDInvalid uint32 = 0

// AllocTEID asks the C runtime for a fresh F1-U TEID bound to
// (ue, drb). Returns TEIDInvalid on full / dup.
func AllocTEID(ueID uint32, drbID uint8) uint32 {
	return uint32(C.gnb_up_teid_alloc(C.uint32_t(ueID), C.uint8_t(drbID)))
}

// BindRemoteTEID records the peer-side TEID + addr discovered from
// F1AP UEContextSetup (DU's UL TEID is the CU-UP's DL TEID).
func BindRemoteTEID(localTEID, remoteTEID uint32, peerAddr string, peerPort uint16) error {
	if peerAddr == "" {
		return errors.New("up: BindRemoteTEID: empty peer addr")
	}
	c := C.CString(peerAddr)
	defer C.free(unsafe.Pointer(c))
	rc := C.gnb_up_teid_bind_remote(
		C.uint32_t(localTEID), C.uint32_t(remoteTEID),
		c, C.uint16_t(peerPort))
	if rc != 0 {
		return fmt.Errorf("up: gnb_up_teid_bind_remote rc=%d", int(rc))
	}
	return nil
}

// SetTEIDQFI stamps the given QFI on every outbound DL G-PDU for
// this TEID via the PDU Session Container extension header. Pass
// 0xFF to disable.
func SetTEIDQFI(localTEID uint32, qfi uint8) error {
	rc := C.gnb_up_teid_set_qfi(C.uint32_t(localTEID), C.uint8_t(qfi))
	if rc != 0 {
		return fmt.Errorf("up: gnb_up_teid_set_qfi rc=%d", int(rc))
	}
	return nil
}

// ReleaseTEID drops one local TEID binding (UE Context Release).
func ReleaseTEID(localTEID uint32) error {
	rc := C.gnb_up_teid_release(C.uint32_t(localTEID))
	if rc != 0 {
		return fmt.Errorf("up: gnb_up_teid_release rc=%d", int(rc))
	}
	return nil
}
