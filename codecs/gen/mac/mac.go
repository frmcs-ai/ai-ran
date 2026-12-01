// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mac is a pure-Go NR MAC PDU codec (3GPP TS 38.321): the
// DL/UL-SCH R/F/LCID(/L) subheader + SDU multiplexing (§6.1.2) and the
// Random Access Response — RAR subheader (§6.1.5) + payload (§6.2.3).
//
// It is the Go peer of the O-DU's C MAC codec (odu/c/src/mac/mac_codec.c
// + mac_rar.c): both encode the same octets, so a Go PNF/UE emulator
// (the multi-UE simulator) and the C DU MAC interop byte-for-byte over
// the nFAPI transport — the same C/Go split the nFAPI codec already uses.
//
// Scope: the SDU-multiplexing path (CCCH/DCCH RRC + user data) and the
// RAR. Fixed-size MAC control elements (BSR/PHR/…) are produced/consumed
// only on the C DU side and are treated as opaque terminators here.
package mac

import (
	"encoding/binary"
	"errors"
)

// LCID values (TS 38.321 Tables 6.2.1-1 / 6.2.1-2). Only the ones the
// attach + BSR paths use are named.
const (
	LCIDCCCH    uint8 = 0  // Common Control Channel (Msg3 RRCSetupRequest, Msg4 RRCSetup)
	LCIDSRB1    uint8 = 1  // DCCH SRB1 (Msg5 RRCSetupComplete, RRC signalling)
	LCIDSRB2    uint8 = 2  // DCCH SRB2
	LCIDShortTruncBSR uint8 = 59 // UL-SCH Short Truncated BSR CE (§6.1.3.1)
	LCIDLongTruncBSR  uint8 = 60 // UL-SCH Long Truncated BSR CE
	LCIDShortBSR      uint8 = 61 // UL-SCH Short BSR CE
	LCIDLongBSR       uint8 = 62 // UL-SCH Long BSR CE
	LCIDPadding uint8 = 63 // padding
)

// ─── Buffer Status Report MAC CEs (TS 38.321 §6.1.3.1) ──────────────
//
// A real UE reports its UL buffer to drive the gNB scheduler. These are
// the Go peers of the O-DU's C mac_ce_short_bsr_* / mac_ce_long_bsr_*, so
// a BSR built here decodes byte-identically on the C DU.

// ShortBSREncode builds a Short BSR CE body (§6.1.3.1): one octet,
// LCG(3) | Buffer-Size-index(5). Multiplex it under LCIDShortBSR (a fixed-
// size CE, no L field). Buffer-size index maps to a byte range per
// Table 6.1.3.1-2.
func ShortBSREncode(lcg, bsIndex uint8) []byte {
	return []byte{(lcg&0x07)<<5 | (bsIndex & 0x1F)}
}

// ShortBSRDecode parses a Short BSR CE body. ok is false if too short.
func ShortBSRDecode(b []byte) (lcg, bsIndex uint8, ok bool) {
	if len(b) < 1 {
		return 0, 0, false
	}
	return (b[0] >> 5) & 0x07, b[0] & 0x1F, true
}

// LongBSR is a decoded Long BSR CE (§6.1.3.1): an 8-bit LCG presence
// bitmap followed by one buffer-size index per present LCG (ascending).
type LongBSR struct {
	LCGBitmap uint8
	BSIndex   [8]uint8 // valid where LCGBitmap has the bit set
}

// LongBSREncode builds a Long BSR CE body: bitmap octet then one BS index
// per set LCG bit (low bit = LCG 0). Multiplex under LCIDLongBSR (variable
// size — its subheader carries an L field). Byte-identical to C
// mac_ce_long_bsr_encode.
func (l LongBSR) LongBSREncode() []byte {
	out := []byte{l.LCGBitmap}
	for i := 0; i < 8; i++ {
		if l.LCGBitmap&(1<<uint(i)) != 0 {
			out = append(out, l.BSIndex[i])
		}
	}
	return out
}

// LongBSRDecode parses a Long BSR CE body. ok is false if truncated.
func LongBSRDecode(b []byte) (LongBSR, bool) {
	var l LongBSR
	if len(b) < 1 {
		return l, false
	}
	l.LCGBitmap = b[0]
	p := 1
	for i := 0; i < 8; i++ {
		if l.LCGBitmap&(1<<uint(i)) != 0 {
			if p >= len(b) {
				return l, false
			}
			l.BSIndex[i] = b[p]
			p++
		}
	}
	return l, true
}

// ErrShort is returned when a buffer is too small to hold a subheader
// or its declared SDU.
var ErrShort = errors.New("mac: short PDU")

// lcidIsVariable reports whether an LCID carries a variable-length SDU
// (so its subheader includes an L field). Mirrors the C
// lcid_is_variable: logical channels 0..32 (CCCH + DCCH/DTCH) plus the
// UL Long/Long-Truncated BSR CEs.
func lcidIsVariable(lcid uint8) bool {
	if lcid <= 32 {
		return true
	}
	switch lcid {
	case 62, 60: // UL Long BSR / Long Truncated BSR
		return true
	}
	return false
}

// Element is one (LCID, SDU) pair multiplexed into a MAC PDU.
type Element struct {
	LCID uint8
	SDU  []byte
}

// SubheaderEncode builds one MAC subheader for an SDU of sduLen octets
// (TS 38.321 §6.1.2). Variable-length channels get an R/F/LCID + L
// subheader (8- or 16-bit L per the F bit); everything else is the bare
// 1-octet R/R/LCID form. Byte-identical to C mac_subheader_build.
func SubheaderEncode(lcid uint8, sduLen int) []byte {
	if sduLen <= 0 || !lcidIsVariable(lcid) {
		return []byte{lcid & 0x3f}
	}
	if sduLen > 0xff {
		out := []byte{0x40 | (lcid & 0x3f), 0, 0} // F=1 → 16-bit L
		binary.BigEndian.PutUint16(out[1:3], uint16(sduLen))
		return out
	}
	return []byte{lcid & 0x3f, byte(sduLen)} // F=0 → 8-bit L
}

// PDUEncode multiplexes SDUs into one MAC PDU (TS 38.321 §6.1.2): each
// element becomes its subheader followed by its SDU, in order.
func PDUEncode(elems []Element) []byte {
	out := make([]byte, 0, 64)
	for _, e := range elems {
		out = append(out, SubheaderEncode(e.LCID, len(e.SDU))...)
		out = append(out, e.SDU...)
	}
	return out
}

// PDUParse walks a MAC PDU's variable-length subheaders and returns the
// (LCID, SDU) elements in order (TS 38.321 §6.1.2). Padding (LCID 63),
// a fixed-size subheader (whose length this SDU-path decoder does not
// model), or an exhausted buffer ends parsing.
func PDUParse(pdu []byte) ([]Element, error) {
	var out []Element
	pos := 0
	for pos < len(pdu) {
		lcid := pdu[pos] & 0x3f
		if lcid == LCIDPadding || !lcidIsVariable(lcid) {
			break
		}
		f := (pdu[pos] >> 6) & 0x1
		pos++
		var sduLen int
		if f == 0 {
			if pos >= len(pdu) {
				return out, ErrShort
			}
			sduLen = int(pdu[pos])
			pos++
		} else {
			if pos+2 > len(pdu) {
				return out, ErrShort
			}
			sduLen = int(binary.BigEndian.Uint16(pdu[pos : pos+2]))
			pos += 2
		}
		if pos+sduLen > len(pdu) {
			return out, ErrShort
		}
		out = append(out, Element{LCID: lcid, SDU: append([]byte(nil), pdu[pos:pos+sduLen]...)})
		pos += sduLen
	}
	return out, nil
}

// RAR is a decoded Random Access Response (TS 38.321 §6.2.3).
type RAR struct {
	RAPID         uint8  // from the E/T/RAPID subheader (== detected preamble)
	TimingAdvance uint16 // 12-bit Timing Advance Command
	ULGrant       uint32 // 27-bit UL grant for Msg3
	TempCRNTI     uint16 // Temporary C-RNTI
}

// RAREncode builds a single-RAR MAC PDU: E/T/RAPID subheader (E=0, T=1)
// + 7-octet RAR payload (R | TA(12) | UL-Grant(27) | TC-RNTI(16)).
// Byte-identical to C mac_rar_build. Returns 8 octets.
func RAREncode(r RAR) []byte {
	out := make([]byte, 8)
	out[0] = 0x40 | (r.RAPID & 0x3f) // E=0, T=1, RAPID
	w := (uint64(r.TimingAdvance&0x0fff) << 43) |
		(uint64(r.ULGrant&0x7ffffff) << 16) |
		uint64(r.TempCRNTI)
	out[1] = byte(w >> 48)
	out[2] = byte(w >> 40)
	out[3] = byte(w >> 32)
	out[4] = byte(w >> 24)
	out[5] = byte(w >> 16)
	out[6] = byte(w >> 8)
	out[7] = byte(w)
	return out
}

// RARParse decodes the first RAR subPDU (subheader + 7-octet payload)
// from a DL MAC PDU. ok is false if the buffer is not a RAR (E/T bits or
// length). Backoff-Indicator subheaders (T=0) are skipped.
func RARParse(b []byte) (RAR, bool) {
	for pos := 0; pos+1 <= len(b); {
		h := b[pos]
		e := (h >> 7) & 0x1
		t := (h >> 6) & 0x1
		if t == 0 { // Backoff Indicator subheader: E/T/R/R/BI, 1 octet
			pos++
			if e == 0 {
				return RAR{}, false
			}
			continue
		}
		// RAPID subheader (1 octet) + 7-octet RAR payload.
		if pos+8 > len(b) {
			return RAR{}, false
		}
		p := b[pos+1 : pos+8]
		w := uint64(p[0])<<48 | uint64(p[1])<<40 | uint64(p[2])<<32 |
			uint64(p[3])<<24 | uint64(p[4])<<16 | uint64(p[5])<<8 | uint64(p[6])
		return RAR{
			RAPID:         h & 0x3f,
			TimingAdvance: uint16((w >> 43) & 0x0fff),
			ULGrant:       uint32((w >> 16) & 0x7ffffff),
			TempCRNTI:     uint16(w & 0xffff),
		}, true
	}
	return RAR{}, false
}
