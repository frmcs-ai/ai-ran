// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdap

// SDAP header codec — TS 37.324 v19.0.0 §6.2 / §6.3.
//
// All SDAP headers are exactly one byte (§6.2.2, HeaderLen):
//
//	§6.2.2.2 DL Data PDU with header:  | RDI(1) | RQI(1) | QFI(6) |
//	§6.2.2.3 UL Data PDU with header:  | D/C(1) | R(1)   | QFI(6) |
//	§6.2.3   End-Marker Control PDU:   | D/C=0  | R(1)   | QFI(6) |
//
// Field semantics (§6.3):
//
//	§6.3.3 D/C — 0 = Control PDU, 1 = Data PDU. Present only in UL
//	       formats; the DL data PDU has no D/C bit (there is no DL
//	       control PDU over Uu).
//	§6.3.4 QFI — 6-bit QoS Flow ID (TS 23.501 §5.7.1.1).
//	§6.3.5 R   — reserved; "set the R field to 0" on TX, "ignore
//	       the R field" on RX.
//	§6.3.6 RQI — 1 = "inform the NAS layer that the RQI is set"
//	       (reflective QoS at NAS level, §5.4).
//	§6.3.7 RDI — 1 = "store the QoS flow to DRB mapping rule"
//	       (reflective QoS flow to DRB mapping, §5.3.2).
//
// This Go codec mirrors ocu/c/src/sdap/sdap_codec.c bit-for-bit so
// control-plane bookkeeping and the C fast path agree on the wire.

import "fmt"

// HeaderLen is the SDAP header size in bytes (§6.2.2: every
// configured SDAP header format is a single octet).
const HeaderLen = 1

// MaxQFI is the largest encodable QoS Flow ID (§6.3.4: 6 bits).
const MaxQFI = 0x3F

const (
	dcBit   = 0x80 // §6.3.3 D/C — MSB of UL formats
	rdiBit  = 0x80 // §6.3.7 RDI — MSB of the DL data format
	rqiBit  = 0x40 // §6.3.6 RQI
	qfiMask = 0x3F // §6.3.4 QFI — low 6 bits
)

// EncodeDLHeader builds the §6.2.2.2 DL Data PDU header octet:
// RDI | RQI | QFI.
func EncodeDLHeader(qfi uint8, rdi, rqi bool) (byte, error) {
	if qfi > MaxQFI {
		return 0, fmt.Errorf("sdap: QFI %d exceeds 6-bit range (§6.3.4)", qfi)
	}
	b := qfi & qfiMask
	if rdi {
		b |= rdiBit
	}
	if rqi {
		b |= rqiBit
	}
	return b, nil
}

// DecodeDLHeader parses the §6.2.2.2 DL Data PDU header octet.
func DecodeDLHeader(b byte) (qfi uint8, rdi, rqi bool) {
	return b & qfiMask, b&rdiBit != 0, b&rqiBit != 0
}

// EncodeULHeader builds the §6.2.2.3 UL Data PDU header octet:
// D/C=1 | R=0 | QFI. R is transmitted as zero per §6.3.5.
func EncodeULHeader(qfi uint8) (byte, error) {
	if qfi > MaxQFI {
		return 0, fmt.Errorf("sdap: QFI %d exceeds 6-bit range (§6.3.4)", qfi)
	}
	return dcBit | (qfi & qfiMask), nil
}

// EncodeEndMarker builds the §6.2.3 End-Marker Control PDU:
// D/C=0 | R=0 | QFI. The PDU is header-only (one octet).
func EncodeEndMarker(qfi uint8) ([]byte, error) {
	if qfi > MaxQFI {
		return nil, fmt.Errorf("sdap: QFI %d exceeds 6-bit range (§6.3.4)", qfi)
	}
	return []byte{qfi & qfiMask}, nil
}

// DecodeULHeader parses the first octet of a UL SDAP PDU and routes
// by D/C (§6.3.3): dataPDU=true for a §6.2.2.3 UL Data PDU,
// dataPDU=false for a §6.2.3 End-Marker Control PDU. The R bit is
// ignored per §6.3.5.
func DecodeULHeader(b byte) (qfi uint8, dataPDU bool) {
	return b & qfiMask, b&dcBit != 0
}
