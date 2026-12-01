// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

// cgo wrappers for the C nFAPI P7 codec (c/src/nfapi/nfapi_p7.c).
// The C decode path stores pointers that alias the input buffer — we
// copy into Go-owned slices before returning so no Go pointer ever
// crosses the cgo boundary in nested form.

// #include <stdint.h>
// #include <string.h>
// #include "nfapi/nfapi_p7.h"
// #include "nfapi/nfapi_counters.h"
import "C"

import (
	"fmt"
	"unsafe"
)

// NFAPIHdr mirrors struct nfapi_hdr.
type NFAPIHdr struct {
	PhyID         uint16
	MsgID         uint16
	MessageLength uint32
}

// NFAPIDecodeHdr parses the 8-byte common header.
func NFAPIDecodeHdr(buf []byte) (NFAPIHdr, error) {
	if len(buf) < 8 {
		return NFAPIHdr{}, fmt.Errorf("short buffer")
	}
	var h C.struct_nfapi_hdr
	rc := C.nfapi_hdr_decode((*C.uint8_t)(unsafe.Pointer(&buf[0])),
		C.uint32_t(len(buf)), &h)
	if rc != 0 {
		return NFAPIHdr{}, fmt.Errorf("nfapi_hdr_decode: rc=%d", int(rc))
	}
	return NFAPIHdr{
		PhyID:         uint16(h.phy_id),
		MsgID:         uint16(h.msg_id),
		MessageLength: uint32(h.message_length),
	}, nil
}

// nfapiBodyPtr returns (pointer, len) for passing body bytes into C.
// Handles the empty-slice case safely.
func nfapiBodyPtr(body []byte) (unsafe.Pointer, C.uint32_t) {
	if len(body) == 0 {
		return nil, 0
	}
	return unsafe.Pointer(&body[0]), C.uint32_t(len(body))
}

// ─── Slot.ind ──────────────────────────────────────────────────

// NFAPISlotInd mirrors p7.SlotInd.
type NFAPISlotInd struct {
	SFN  uint16
	Slot uint16
}

// NFAPIEncodeSlotInd emits a full 12-byte frame.
func NFAPIEncodeSlotInd(phyID uint16, m NFAPISlotInd) ([]byte, error) {
	var c C.struct_nfapi_slot_ind
	c.sfn = C.uint16_t(m.SFN)
	c.slot = C.uint16_t(m.Slot)
	buf := make([]byte, 32)
	var n C.uint32_t
	rc := C.nfapi_slot_ind_encode(C.uint16_t(phyID), &c,
		(*C.uint8_t)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf)), &n)
	if rc != 0 {
		return nil, fmt.Errorf("nfapi_slot_ind_encode: rc=%d", int(rc))
	}
	return buf[:n], nil
}

// NFAPIDecodeSlotInd parses a Slot.ind body.
func NFAPIDecodeSlotInd(body []byte) (NFAPISlotInd, error) {
	p, n := nfapiBodyPtr(body)
	var c C.struct_nfapi_slot_ind
	rc := C.nfapi_slot_ind_decode((*C.uint8_t)(p), n, &c)
	if rc != 0 {
		return NFAPISlotInd{}, fmt.Errorf("nfapi_slot_ind_decode: rc=%d", int(rc))
	}
	return NFAPISlotInd{SFN: uint16(c.sfn), Slot: uint16(c.slot)}, nil
}

// ─── DL_TTI.req (summary helpers) ──────────────────────────────

// NFAPIDLTTISummary reports just the fixed header fields from a
// DL_TTI.req body — enough to verify C and Go decode identically
// without marshaling the variable-length PDU list across cgo.
type NFAPIDLTTISummary struct {
	SFN      uint16
	Slot     uint16
	NPDUs    uint16
	NGroups  uint8
	PDUTypes []uint16
	PDUSizes []uint16
	PDUBody  [][]byte
}

func NFAPIDecodeDLTTI(body []byte) (NFAPIDLTTISummary, error) {
	p, n := nfapiBodyPtr(body)
	var c C.struct_nfapi_dl_tti_req
	rc := C.nfapi_dl_tti_req_decode((*C.uint8_t)(p), n, &c)
	if rc != 0 {
		return NFAPIDLTTISummary{}, fmt.Errorf("nfapi_dl_tti_req_decode: rc=%d", int(rc))
	}
	out := NFAPIDLTTISummary{
		SFN: uint16(c.sfn), Slot: uint16(c.slot),
		NPDUs: uint16(c.n_pdus), NGroups: uint8(c.n_groups),
	}
	for i := 0; i < int(c.n_pdus); i++ {
		out.PDUTypes = append(out.PDUTypes, uint16(c.pdus[i].pdu_type))
		out.PDUSizes = append(out.PDUSizes, uint16(c.pdus[i].pdu_size))
		sz := int(c.pdus[i].pdu_size)
		buf := make([]byte, sz)
		if sz > 0 {
			C.memcpy(unsafe.Pointer(&buf[0]),
				unsafe.Pointer(c.pdus[i].body), C.size_t(sz))
		}
		out.PDUBody = append(out.PDUBody, buf)
	}
	return out, nil
}

// ─── RX_Data.ind ───────────────────────────────────────────────

type NFAPIRXDataPDU struct {
	Handle uint32
	RNTI   uint16
	HARQID uint8
	Tag    uint8
	Data   []byte
}
type NFAPIRXDataInd struct {
	SFN  uint16
	Slot uint16
	PDUs []NFAPIRXDataPDU
}

func NFAPIDecodeRXDataInd(body []byte) (NFAPIRXDataInd, error) {
	p, n := nfapiBodyPtr(body)
	var c C.struct_nfapi_rx_data_ind
	rc := C.nfapi_rx_data_ind_decode((*C.uint8_t)(p), n, &c)
	if rc != 0 {
		return NFAPIRXDataInd{}, fmt.Errorf("nfapi_rx_data_ind_decode: rc=%d", int(rc))
	}
	out := NFAPIRXDataInd{SFN: uint16(c.sfn), Slot: uint16(c.slot)}
	for i := 0; i < int(c.n_pdus); i++ {
		sz := int(c.pdus[i].pdu_length)
		buf := make([]byte, sz)
		if sz > 0 {
			C.memcpy(unsafe.Pointer(&buf[0]),
				unsafe.Pointer(c.pdus[i].data), C.size_t(sz))
		}
		out.PDUs = append(out.PDUs, NFAPIRXDataPDU{
			Handle: uint32(c.pdus[i].handle),
			RNTI:   uint16(c.pdus[i].rnti),
			HARQID: uint8(c.pdus[i].harq_id),
			Tag:    uint8(c.pdus[i].pdu_tag),
			Data:   buf,
		})
	}
	return out, nil
}

// ─── Observability counters (clinical audit C8) ────────────────

// NFAPIDropsBadHeader returns the count of frames rejected because
// the SCF 222.10.x common header failed to parse.
func NFAPIDropsBadHeader() uint64 { return uint64(C.nfapi_io_drops_bad_header()) }

// NFAPIDropsUnknownID returns the count of frames with a valid
// header whose msg_id was not handled by the dispatch switch.
func NFAPIDropsUnknownID() uint64 { return uint64(C.nfapi_io_drops_unknown_id()) }

// NFAPIDropsLengthMismatch returns the count of frames whose
// MessageLength field disagreed with the ring-buffer slot size.
func NFAPIDropsLengthMismatch() uint64 {
	return uint64(C.nfapi_io_drops_length_mismatch())
}

// NFAPITimingLate counts MAC→PHY slot messages whose target slot had
// already passed when they reached the internal PHY — SCF 222
// §3.4.1 late-message discard.
func NFAPITimingLate() uint64 { return uint64(C.nfapi_io_timing_late()) }

// NFAPITimingEarly counts messages beyond the PHY's scheduling depth.
func NFAPITimingEarly() uint64 { return uint64(C.nfapi_io_timing_early()) }

// NFAPITimingK2Violations counts UL_TTI.req messages closer to their
// target slot than the TS 38.214 §6.1.2.1 k2 floor.
func NFAPITimingK2Violations() uint64 { return uint64(C.nfapi_io_timing_k2_viol()) }

// NFAPIBadNUE counts DL/UL_TTI.req messages whose nUe field exceeds
// the PDU count (§3.4.2/§3.4.3 consistency check).
func NFAPIBadNUE() uint64 { return uint64(C.nfapi_io_bad_n_ue()) }

// NFAPIResetCounters zeroes the drop counters — used by tests.
func NFAPIResetCounters() { C.nfapi_io_reset_counters() }
