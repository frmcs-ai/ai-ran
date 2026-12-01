// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package pdcp is a pure-Go NR PDCP data-PDU header codec (3GPP TS 38.323
// §6.2.2): the SRB (§6.2.2.1) and DRB/MRB 12-/18-bit SN (§6.2.2.2/-.3)
// Data-PDU headers — D/C + SN framing with an optional 32-bit MAC-I.
//
// It is the Go peer of the CU-UP's C PDCP codec (ocu/c/src/pdcp/pdcp_codec.c
// pdcp_data_encode/decode): both lay out the same octets, so a pure-Go UE
// emulator's PDCP tx/rx interops byte-for-byte with the C CU-UP PDCP.
//
// Scope: the header framing only. Ciphering, integrity, reordering and
// ROHC are the receiving entity's job and live in the C PDCP entity
// (pdcp_crypto/integrity/reorder/rohc) — this package never holds entity
// state or keys, exactly as the C pdcp_codec.c is pure byte work. The
// sidelink figures (§6.2.2.4-.7) are out of scope for the emulator.
package pdcp

import "errors"

// SNSize is the RRC-configured PDCP SN length (§6.3.2). 12-bit covers
// SRBs and UM/AM DRBs; 18-bit is UM/AM DRBs only.
type SNSize uint8

const (
	SN12 SNSize = 12
	SN18 SNSize = 18
)

var (
	ErrRange = errors.New("pdcp: SN out of range for SN size")
	ErrShort = errors.New("pdcp: short PDU")
)

func snMask(sz SNSize) uint32 {
	if sz == SN18 {
		return 0x3FFFF
	}
	return 0xFFF
}

// DRBEncode builds a DRB/MRB Data PDU (§6.2.2.2 for SN12, §6.2.2.3 for
// SN18): D/C=1 in the top bit, the SN, then data, then MAC-I if non-nil
// (a 4-byte trailer). Byte-identical to C pdcp_data_encode for
// PDCP_PDU_DRB_MRB_SN12 / _SN18.
func DRBEncode(snSize SNSize, sn uint32, data, macI []byte) ([]byte, error) {
	if sn > snMask(snSize) {
		return nil, ErrRange
	}
	var hdr []byte
	if snSize == SN12 {
		// Oct 1: D/C(1)=1 | R(3) | SN[11:8]; Oct 2: SN[7:0].
		hdr = []byte{0x80 | byte((sn>>8)&0x0F), byte(sn & 0xFF)}
	} else {
		// Oct 1: D/C=1 | R(5) | SN[17:16]; Oct 2: SN[15:8]; Oct 3: SN[7:0].
		hdr = []byte{0x80 | byte((sn>>16)&0x03), byte((sn >> 8) & 0xFF), byte(sn & 0xFF)}
	}
	out := make([]byte, 0, len(hdr)+len(data)+len(macI))
	out = append(out, hdr...)
	out = append(out, data...)
	out = append(out, macI...) // MAC-I trailer (present iff non-nil)
	return out, nil
}

// SRBEncode builds an SRB Data PDU (§6.2.2.1): a 12-bit SN (no D/C bit)
// plus the mandatory 4-byte MAC-I trailer.
func SRBEncode(sn uint32, data []byte, macI [4]byte) ([]byte, error) {
	if sn > 0xFFF {
		return nil, ErrRange
	}
	// Oct 1: R(4) | SN[11:8]; Oct 2: SN[7:0].
	out := make([]byte, 0, 2+len(data)+4)
	out = append(out, byte((sn>>8)&0x0F), byte(sn&0xFF))
	out = append(out, data...)
	out = append(out, macI[:]...)
	return out, nil
}

// Header is a decoded PDCP data-PDU header.
type Header struct {
	SN     uint32
	DC     bool   // true = Data PDU (DRB); SRB PDUs carry no D/C bit
	MACI   []byte // 4 bytes when present, else nil
	HdrLen int
}

// DRBDecode parses a DRB/MRB Data PDU header and returns the header plus
// the SDU data (excluding the MAC-I trailer when expectMACI is set).
// Byte-identical to C pdcp_data_decode for the DRB kinds.
func DRBDecode(snSize SNSize, expectMACI bool, pdu []byte) (Header, []byte, error) {
	var h Header
	if snSize == SN12 {
		if len(pdu) < 2 {
			return h, nil, ErrShort
		}
		h.DC = pdu[0]&0x80 != 0
		h.SN = uint32(pdu[0]&0x0F)<<8 | uint32(pdu[1])
		h.HdrLen = 2
	} else {
		if len(pdu) < 3 {
			return h, nil, ErrShort
		}
		h.DC = pdu[0]&0x80 != 0
		h.SN = uint32(pdu[0]&0x03)<<16 | uint32(pdu[1])<<8 | uint32(pdu[2])
		h.HdrLen = 3
	}
	return splitTrailer(h, pdu, expectMACI)
}

// SRBDecode parses an SRB Data PDU header (12-bit SN + mandatory MAC-I).
func SRBDecode(pdu []byte) (Header, []byte, error) {
	var h Header
	if len(pdu) < 2 {
		return h, nil, ErrShort
	}
	h.SN = uint32(pdu[0]&0x0F)<<8 | uint32(pdu[1])
	h.HdrLen = 2
	return splitTrailer(h, pdu, true)
}

func splitTrailer(h Header, pdu []byte, expectMACI bool) (Header, []byte, error) {
	body := pdu[h.HdrLen:]
	if expectMACI {
		if len(body) < 4 {
			return h, nil, ErrShort
		}
		h.MACI = body[len(body)-4:]
		body = body[:len(body)-4]
	}
	return h, body, nil
}
