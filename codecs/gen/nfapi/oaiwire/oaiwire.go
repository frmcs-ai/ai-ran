// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package oaiwire — OAI/open-nFAPI wire framing for the oai-pnf peer
// profile. Pure codec, no I/O.
//
// The O-DU's internal nFAPI form (8-byte BE header, SCF 0x80–0x89 P7
// message IDs) is what OAI carries *inside* its own framing:
//
//	P5 (SCTP):  10 B header = phy_id u16 | msg_id u16 | length u32 | spare u16
//	            length EXCLUDES the header. TLV bodies, 4-byte aligned.
//	P7 (UDP):   18 B header = phy_id u16 | msg_id u16 | length u32 |
//	            m_segment_sequence u16 | checksum u32 | timestamp u32
//	            length INCLUDES the header.
//
// The P7 checksum is zlib CRC-32 over bytes [0,10), four zero bytes in
// place of the checksum field, then bytes [18,len) — the timestamp is
// NOT covered — with an extra bitwise NOT at the end (open-nFAPI
// nfapi_nr_p7.c:nfapi_nr_calculate_checksum). OAI validates it by
// default and silently drops mismatches.
//
// Wire values verified against golden frames from a live all-OAI
// VNF↔PNF registration capture (testdata/, docs/oai-pnf-interop-delta.md).
package oaiwire

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

const (
	P5HdrLen = 10
	P7HdrLen = 18
)

// ─── Message IDs (open-nFAPI nfapi_nr_interface_scf.h) ─────────────

// PHY config-plane messages, SCF 0-based wire IDs.
const (
	WireParamReq  uint16 = 0x0000
	WireParamRsp  uint16 = 0x0001
	WireConfigReq uint16 = 0x0002
	WireConfigRsp uint16 = 0x0003
	WireStartReq  uint16 = 0x0004
	WireStopReq   uint16 = 0x0005
	WireStopInd   uint16 = 0x0006
	WireErrorInd  uint16 = 0x0007
	WireStartRsp  uint16 = 0x0108 // nFAPIv2 vendor id, sent by OAI's PNF
	WireStopRsp   uint16 = 0x010F
)

// PNF management prologue (nFAPI-specific, phy_id 0 on the wire).
const (
	WirePNFParamReq  uint16 = 0x0100
	WirePNFParamRsp  uint16 = 0x0101
	WirePNFConfigReq uint16 = 0x0102
	WirePNFConfigRsp uint16 = 0x0103
	WirePNFStartReq  uint16 = 0x0104
	WirePNFStartRsp  uint16 = 0x0105
	WirePNFStopReq   uint16 = 0x0106
	WirePNFStopRsp   uint16 = 0x0107
)

// P7 messages OAI adds beyond our 0x80–0x89 set.
const (
	WireDLNodeSync uint16 = 0x0180 // unused by OAI NR
	WireULNodeSync uint16 = 0x0181 // unused by OAI NR
	WireTimingInfo uint16 = 0x0182 // PNF→VNF, every timing period
)

// ─── P5 ID remap (our codecs/gen/nfapi/p5 is 1-based) ──────────────

// p5ToWire maps codecs/gen/nfapi/p5 MsgID* values to SCF wire IDs.
var p5ToWire = map[uint16]uint16{
	0x0001: WireParamReq,
	0x0002: WireParamRsp,
	0x0003: WireConfigReq,
	0x0004: WireConfigRsp,
	0x0005: WireStartReq,
	0x0006: WireStartRsp,
	0x0007: WireStopReq,
	0x0008: WireStopRsp,
	0x0009: WireErrorInd,
}

var wireToP5 = func() map[uint16]uint16 {
	m := make(map[uint16]uint16, len(p5ToWire))
	for k, v := range p5ToWire {
		m[v] = k
	}
	return m
}()

// P5ToWire converts an internal p5 message ID to the SCF wire ID.
func P5ToWire(internal uint16) (uint16, bool) {
	w, ok := p5ToWire[internal]
	return w, ok
}

// P5FromWire converts an SCF wire ID to the internal p5 message ID.
// PNF-management IDs (0x0100–0x0107) have no internal equivalent and
// return ok=false; callers handle them at the profile layer.
func P5FromWire(wire uint16) (uint16, bool) {
	i, ok := wireToP5[wire]
	return i, ok
}

// ─── P5 header ─────────────────────────────────────────────────────

// P5Hdr is the 10-byte OAI P4/P5 header. Length excludes the header.
type P5Hdr struct {
	PhyID  uint16
	MsgID  uint16
	Length uint32
	Spare  uint16
}

// EncodeP5 frames body under an OAI P5 header.
func EncodeP5(phyID, msgID uint16, body []byte) []byte {
	out := make([]byte, P5HdrLen+len(body))
	binary.BigEndian.PutUint16(out[0:], phyID)
	binary.BigEndian.PutUint16(out[2:], msgID)
	binary.BigEndian.PutUint32(out[4:], uint32(len(body)))
	// out[8:10] spare = 0
	copy(out[P5HdrLen:], body)
	return out
}

// DecodeP5 parses an OAI P5 frame, returning the header and body.
func DecodeP5(frame []byte) (P5Hdr, []byte, error) {
	if len(frame) < P5HdrLen {
		return P5Hdr{}, nil, fmt.Errorf("oaiwire: p5 frame too short (%d)", len(frame))
	}
	h := P5Hdr{
		PhyID:  binary.BigEndian.Uint16(frame[0:]),
		MsgID:  binary.BigEndian.Uint16(frame[2:]),
		Length: binary.BigEndian.Uint32(frame[4:]),
		Spare:  binary.BigEndian.Uint16(frame[8:]),
	}
	if int(h.Length) > len(frame)-P5HdrLen {
		return P5Hdr{}, nil, fmt.Errorf("oaiwire: p5 length %d exceeds frame body %d",
			h.Length, len(frame)-P5HdrLen)
	}
	return h, frame[P5HdrLen : P5HdrLen+int(h.Length)], nil
}

// ─── P7 header ─────────────────────────────────────────────────────

// P7Hdr is the 18-byte OAI P7 header. Length includes the header.
type P7Hdr struct {
	PhyID     uint16
	MsgID     uint16
	Length    uint32
	SegSeq    uint16 // more(1) | segment(7) | sequence(8), raw
	Checksum  uint32
	Timestamp uint32
}

// Sequence returns the 8-bit message sequence number.
func (h P7Hdr) Sequence() uint8 { return uint8(h.SegSeq & 0xFF) }

// Segment returns the segment number (0 for unsegmented).
func (h P7Hdr) Segment() uint8 { return uint8((h.SegSeq >> 8) & 0x7F) }

// More reports whether further segments follow.
func (h P7Hdr) More() bool { return h.SegSeq&0x8000 != 0 }

// SegSeqSingle builds the m_segment_sequence field for an unsegmented
// message with the given sequence number.
func SegSeqSingle(seq uint8) uint16 { return uint16(seq) }

// P7Checksum computes the OAI P7 checksum over a fully-assembled
// frame (any current value in the checksum field is ignored).
func P7Checksum(frame []byte) uint32 {
	var zeros [4]byte
	c := crc32.Update(0, crc32.IEEETable, frame[:10])
	c = crc32.Update(c, crc32.IEEETable, zeros[:])
	if len(frame) > P7HdrLen {
		c = crc32.Update(c, crc32.IEEETable, frame[P7HdrLen:])
	}
	return ^c
}

// EncodeP7 wraps an internal 8-byte-header nFAPI frame (as produced by
// the O-DU's C codec: phy_id u16 | msg_id u16 | total_len u32 | body)
// into an OAI 18-byte-header frame, computing the checksum. timestamp
// is the transmit timestamp in the PNF's microsecond domain (0 is
// accepted by OAI when timing feedback is not in use).
func EncodeP7(internal []byte, seq uint8, timestamp uint32) ([]byte, error) {
	if len(internal) < 8 {
		return nil, fmt.Errorf("oaiwire: internal frame too short (%d)", len(internal))
	}
	body := internal[8:]
	out := make([]byte, P7HdrLen+len(body))
	copy(out[0:4], internal[0:4]) // phy_id + msg_id unchanged
	binary.BigEndian.PutUint32(out[4:], uint32(P7HdrLen+len(body)))
	binary.BigEndian.PutUint16(out[8:], SegSeqSingle(seq))
	// checksum written below
	binary.BigEndian.PutUint32(out[14:], timestamp)
	copy(out[P7HdrLen:], body)
	binary.BigEndian.PutUint32(out[10:], P7Checksum(out))
	return out, nil
}

// DecodeP7 parses an OAI P7 frame and re-frames it in the O-DU's
// internal 8-byte-header form. It verifies the checksum when verify
// is true. Segmented messages (More or Segment != 0) are rejected —
// callers count and drop them (none observed from OAI's PNF at our
// MTU, but the header supports them).
func DecodeP7(frame []byte, verify bool) (P7Hdr, []byte, error) {
	if len(frame) < P7HdrLen {
		return P7Hdr{}, nil, fmt.Errorf("oaiwire: p7 frame too short (%d)", len(frame))
	}
	h := P7Hdr{
		PhyID:     binary.BigEndian.Uint16(frame[0:]),
		MsgID:     binary.BigEndian.Uint16(frame[2:]),
		Length:    binary.BigEndian.Uint32(frame[4:]),
		SegSeq:    binary.BigEndian.Uint16(frame[8:]),
		Checksum:  binary.BigEndian.Uint32(frame[10:]),
		Timestamp: binary.BigEndian.Uint32(frame[14:]),
	}
	if int(h.Length) > len(frame) || h.Length < P7HdrLen {
		return P7Hdr{}, nil, fmt.Errorf("oaiwire: p7 length %d vs frame %d", h.Length, len(frame))
	}
	if h.More() || h.Segment() != 0 {
		return h, nil, fmt.Errorf("oaiwire: segmented p7 message (segseq %#04x)", h.SegSeq)
	}
	if verify {
		if got := P7Checksum(frame[:h.Length]); got != h.Checksum {
			return h, nil, fmt.Errorf("oaiwire: p7 checksum mismatch got %#08x want %#08x",
				got, h.Checksum)
		}
	}
	body := frame[P7HdrLen:h.Length]
	internal := make([]byte, 8+len(body))
	copy(internal[0:4], frame[0:4])
	binary.BigEndian.PutUint32(internal[4:], uint32(8+len(body)))
	copy(internal[8:], body)
	return h, internal, nil
}
