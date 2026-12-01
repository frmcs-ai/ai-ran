// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

// The scheduler's RRC seam for paging (plan.h plan_rrc_api, through
// up_api.h gnb_up_set_paging_encoder): a Paging message encoded by the
// generated RRC codec. A file with an //export may only declare in its
// preamble, so it names plain C types; paging.go registers it.

/*
#include <stdint.h>
*/
import "C"

import (
	"unsafe"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// One flat record: id_type, the 6 identity octets (most significant
// first), non3gpp (up_api.h gnb_up_paging_encoder_fn).
const pagingFlatBytes = 8

// TS 38.331: "NG-5G-S-TMSI ::= BIT STRING (SIZE (48))" and
// "I-RNTI-Value ::= BIT STRING (SIZE (40))".
var pagingIDBits = map[byte]uint64{0: 48, 1: 40}

// encodePaging builds the PCCH-Message: one Paging whose pagingRecordList
// holds the records, each with its ue-Identity and, for non-3GPP access,
// accessType non3GPP.
func encodePaging(flat []byte, n int) ([]byte, error) {
	list := make(rrcgen.PagingRecordList, 0, n)
	for i := 0; i < n; i++ {
		f := flat[i*pagingFlatBytes : (i+1)*pagingFlatBytes]
		bits, ok := pagingIDBits[f[0]]
		if !ok {
			return nil, errPagingIDType
		}
		id := append([]byte(nil), f[1:1+bits/8]...)
		var ue rrcgen.PagingUEIdentity
		if f[0] == 0 {
			v := rrcgen.NG5GSTMSI(runtime.BitString{Bytes: id, BitLength: bits})
			ue.Present, ue.Ng5GSTMSI = rrcgen.PagingUEIdentityPresentNg5GSTMSI, &v
		} else {
			v := rrcgen.IRNTIValue(runtime.BitString{Bytes: id, BitLength: bits})
			ue.Present, ue.FullIRNTI = rrcgen.PagingUEIdentityPresentFullIRNTI, &v
		}
		rec := rrcgen.PagingRecord{UeIdentity: ue}
		if f[1+6] != 0 {
			non3gpp := int64(0) // accessType ENUMERATED {non3GPP}
			rec.AccessType = &non3gpp
		}
		list = append(list, rec)
	}
	msg := rrcgen.PCCHMessage{Message: rrcgen.PCCHMessageType{
		Present: rrcgen.PCCHMessageTypePresentC1,
		C1: &rrcgen.PCCHMessageTypeC1{
			Present: rrcgen.PCCHMessageTypeC1PresentPaging,
			Paging:  &rrcgen.Paging{PagingRecordList: &list},
		},
	}}
	return msg.MarshalUPER()
}

type pagingError string

func (e pagingError) Error() string { return string(e) }

const errPagingIDType = pagingError("paging record: identity type is neither 5G-S-TMSI nor full I-RNTI")

//export oduPagingEncode
func oduPagingEncode(flat *C.uint8_t, n C.uint, out *C.uint8_t, capacity C.uint32_t, outLen *C.uint32_t) C.int {
	if flat == nil || out == nil || outLen == nil || n == 0 || n > 32 {
		return -22 // -EINVAL
	}
	in := unsafe.Slice((*byte)(unsafe.Pointer(flat)), int(n)*pagingFlatBytes)
	pdu, err := encodePaging(in, int(n))
	if err != nil {
		return -22
	}
	if len(pdu) > int(capacity) {
		return -7 // -E2BIG
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(out)), int(capacity)), pdu)
	*outLen = C.uint32_t(len(pdu))
	return 0
}
