// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rlc is a pure-Go NR RLC PDU-header codec (3GPP TS 38.322 §6.2):
// the TMD (§6.2.2.2), UMD (§6.2.2.3) and AMD (§6.2.2.4) data-PDU headers —
// SI / SN / SO framing over a caller-owned SDU or segment.
//
// It is the Go peer of the O-DU's C RLC codec (odu/c/src/rlc/rlc_codec.c):
// both lay out the same octets, so a pure-Go UE/PNF emulator (the multi-UE
// simulator) and the C DU RLC interop byte-for-byte over nFAPI — the same
// C/Go split the MAC and nFAPI codecs already use.
//
// Scope: header framing only (encode/decode the SI/SN/SO octets). The
// receiving-entity state machines (reassembly, reordering, ARQ, STATUS)
// live in the C RLC entities and are the SUT's job — this package never
// holds entity state, exactly as the C rlc_codec.c is pure byte work.
package rlc

import (
	"encoding/binary"
	"errors"
)

// SI is the Segmentation Info field (TS 38.322 Table 6.2.3.4-1).
type SI uint8

const (
	SIComplete SI = 0 // 00 — all bytes of an RLC SDU
	SIFirst    SI = 1 // 01 — first segment of an RLC SDU
	SILast     SI = 2 // 10 — last segment of an RLC SDU
	SIMiddle   SI = 3 // 11 — neither first nor last
)

// UMSNSize / AMSNSize are the RRC-configured SN lengths (§6.2.3.3).
type UMSNSize uint8

const (
	UMSN6  UMSNSize = 6
	UMSN12 UMSNSize = 12
)

type AMSNSize uint8

const (
	AMSN12 AMSNSize = 12
	AMSN18 AMSNSize = 18
)

// Errors mirror the C codec's -EINVAL / -ERANGE / -EBADMSG returns.
var (
	ErrRange = errors.New("rlc: SN out of range for SN size")
	ErrShort = errors.New("rlc: short PDU")
	ErrSI    = errors.New("rlc: SI not valid for this encoder")
)

// ─── TMD (§6.2.2.2) — no header ─────────────────────────────────────

// TMDEncode returns the SDU verbatim (a TMD PDU carries no RLC header).
func TMDEncode(sdu []byte) []byte { return append([]byte(nil), sdu...) }

// TMDDecode returns the SDU carried in a TMD PDU (the PDU itself).
func TMDDecode(pdu []byte) []byte { return pdu }

// ─── UMD (§6.2.2.3) ─────────────────────────────────────────────────

// UMDEncodeComplete builds a UMD PDU for a complete SDU (Figure 6.2.2.3-1,
// SI=00): a single header octet SI(2)=00 | R(6) ahead of the SDU. SN/SO
// absent. Byte-identical to C rlc_umd_encode_complete.
func UMDEncodeComplete(sdu []byte) []byte {
	return append([]byte{0x00}, sdu...)
}

// UMDEncodeFirst builds a first-segment UMD PDU (SI=01, no SO;
// Figures 6.2.2.3-2/-3). snSize selects the 6- or 12-bit SN form.
func UMDEncodeFirst(snSize UMSNSize, sn uint32, data []byte) ([]byte, error) {
	if snSize == UMSN6 {
		if sn > 0x3F {
			return nil, ErrRange
		}
		// Octet 1 = SI(2)=01 | SN(6).
		out := make([]byte, 1+len(data))
		out[0] = byte(SIFirst)<<6 | byte(sn&0x3F)
		copy(out[1:], data)
		return out, nil
	}
	if sn > 0xFFF {
		return nil, ErrRange
	}
	// Octet 1 = SI(2)=01 | R(2) | SN[11:8]; octet 2 = SN[7:0].
	out := make([]byte, 2+len(data))
	out[0] = byte(SIFirst)<<6 | byte((sn>>8)&0x0F)
	out[1] = byte(sn & 0xFF)
	copy(out[2:], data)
	return out, nil
}

// UMDEncodeWithSO builds a middle (SI=11) or last (SI=10) segment UMD PDU
// carrying a Segment Offset (Figures 6.2.2.3-4/-5). Returns ErrSI unless
// si is SILast or SIMiddle.
func UMDEncodeWithSO(snSize UMSNSize, si SI, sn uint32, so uint16, data []byte) ([]byte, error) {
	if si != SILast && si != SIMiddle {
		return nil, ErrSI
	}
	if snSize == UMSN6 {
		if sn > 0x3F {
			return nil, ErrRange
		}
		// Octet 1 = SI(2) | SN(6); octets 2-3 = SO.
		out := make([]byte, 3+len(data))
		out[0] = byte(si)<<6 | byte(sn&0x3F)
		binary.BigEndian.PutUint16(out[1:3], so)
		copy(out[3:], data)
		return out, nil
	}
	if sn > 0xFFF {
		return nil, ErrRange
	}
	// Octet 1 = SI(2) | R(2) | SN[11:8]; octet 2 = SN[7:0]; octets 3-4 = SO.
	out := make([]byte, 4+len(data))
	out[0] = byte(si)<<6 | byte((sn>>8)&0x0F)
	out[1] = byte(sn & 0xFF)
	binary.BigEndian.PutUint16(out[2:4], so)
	copy(out[4:], data)
	return out, nil
}

// UMHeader is a decoded UMD PDU header.
type UMHeader struct {
	SI     SI
	HasSN  bool // SI != 00
	HasSO  bool // SI == 10 or 11
	SN     uint32
	SO     uint16
	HdrLen int
}

// UMDDecode parses a UMD PDU header (all five §6.2.2.3 figures) and returns
// the header plus the data that follows. Byte-identical to C rlc_umd_decode.
func UMDDecode(snSize UMSNSize, pdu []byte) (UMHeader, []byte, error) {
	var h UMHeader
	if len(pdu) < 1 {
		return h, nil, ErrShort
	}
	h.SI = SI((pdu[0] >> 6) & 0x3)
	h.HasSN = h.SI != SIComplete
	h.HasSO = h.SI == SILast || h.SI == SIMiddle

	switch {
	case h.SI == SIComplete:
		h.HdrLen = 1
	case snSize == UMSN6:
		h.SN = uint32(pdu[0] & 0x3F)
		if h.HasSO {
			if len(pdu) < 3 {
				return h, nil, ErrShort
			}
			h.SO = binary.BigEndian.Uint16(pdu[1:3])
			h.HdrLen = 3
		} else {
			h.HdrLen = 1
		}
	default: // UMSN12
		if len(pdu) < 2 {
			return h, nil, ErrShort
		}
		h.SN = uint32(pdu[0]&0x0F)<<8 | uint32(pdu[1])
		if h.HasSO {
			if len(pdu) < 4 {
				return h, nil, ErrShort
			}
			h.SO = binary.BigEndian.Uint16(pdu[2:4])
			h.HdrLen = 4
		} else {
			h.HdrLen = 2
		}
	}
	if len(pdu) < h.HdrLen {
		return h, nil, ErrShort
	}
	return h, pdu[h.HdrLen:], nil
}

// ─── AMD (§6.2.2.4) ─────────────────────────────────────────────────

// AMHeader is an AMD Data-PDU header (D/C must be true for a data PDU).
type AMHeader struct {
	DC    bool // §6.2.3.6 — true (Data PDU)
	P     bool // §6.2.3.7 — polling bit
	SI    SI
	HasSO bool
	SN    uint32
	SO    uint16
	HdrLen int
}

// AMDEncode builds an AMD Data PDU (Figures 6.2.2.4-1..-4). SO is included
// iff SI is SILast/SIMiddle. Byte-identical to C rlc_amd_encode.
func AMDEncode(snSize AMSNSize, h AMHeader, data []byte) ([]byte, error) {
	if !h.DC {
		return nil, ErrSI
	}
	hasSO := h.SI == SILast || h.SI == SIMiddle
	var dc, p byte
	if h.DC {
		dc = 1
	}
	if h.P {
		p = 1
	}
	if snSize == AMSN12 {
		if h.SN > 0xFFF {
			return nil, ErrRange
		}
		hdr := 2
		if hasSO {
			hdr = 4
		}
		out := make([]byte, hdr+len(data))
		// Octet 1 = D/C | P | SI(2) | SN[11:8]; octet 2 = SN[7:0].
		out[0] = dc<<7 | p<<6 | byte(h.SI&0x3)<<4 | byte((h.SN>>8)&0x0F)
		out[1] = byte(h.SN & 0xFF)
		if hasSO {
			binary.BigEndian.PutUint16(out[2:4], h.SO)
		}
		copy(out[hdr:], data)
		return out, nil
	}
	if h.SN > 0x3FFFF {
		return nil, ErrRange
	}
	hdr := 3
	if hasSO {
		hdr = 5
	}
	out := make([]byte, hdr+len(data))
	// Octet 1 = D/C | P | SI(2) | R(2) | SN[17:16]; octets 2-3 = SN[15:0].
	out[0] = dc<<7 | p<<6 | byte(h.SI&0x3)<<4 | byte((h.SN>>16)&0x03)
	out[1] = byte((h.SN >> 8) & 0xFF)
	out[2] = byte(h.SN & 0xFF)
	if hasSO {
		binary.BigEndian.PutUint16(out[3:5], h.SO)
	}
	copy(out[hdr:], data)
	return out, nil
}

// AMDDecode parses an AMD Data-PDU header + the data that follows. Returns
// ErrShort if D/C=0 (a Control PDU — decode STATUS separately). Byte-
// identical to C rlc_amd_decode.
func AMDDecode(snSize AMSNSize, pdu []byte) (AMHeader, []byte, error) {
	var h AMHeader
	if len(pdu) < 2 {
		return h, nil, ErrShort
	}
	h.DC = (pdu[0]>>7)&0x1 == 1
	if !h.DC {
		return h, nil, ErrShort // Control PDU
	}
	h.P = (pdu[0]>>6)&0x1 == 1
	h.SI = SI((pdu[0] >> 4) & 0x3)
	h.HasSO = h.SI == SILast || h.SI == SIMiddle

	if snSize == AMSN12 {
		h.SN = uint32(pdu[0]&0x0F)<<8 | uint32(pdu[1])
		if h.HasSO {
			if len(pdu) < 4 {
				return h, nil, ErrShort
			}
			h.SO = binary.BigEndian.Uint16(pdu[2:4])
			h.HdrLen = 4
		} else {
			h.HdrLen = 2
		}
	} else {
		if len(pdu) < 3 {
			return h, nil, ErrShort
		}
		h.SN = uint32(pdu[0]&0x03)<<16 | uint32(pdu[1])<<8 | uint32(pdu[2])
		if h.HasSO {
			if len(pdu) < 5 {
				return h, nil, ErrShort
			}
			h.SO = binary.BigEndian.Uint16(pdu[3:5])
			h.HdrLen = 5
		} else {
			h.HdrLen = 3
		}
	}
	if len(pdu) < h.HdrLen {
		return h, nil, ErrShort
	}
	return h, pdu[h.HdrLen:], nil
}
