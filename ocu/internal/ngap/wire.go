// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"encoding/binary"
	"errors"
	"fmt"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// PPID 60 per IANA — used on every NGAP DATA chunk.
const PPID uint32 = 60

// NGAP elementary procedure codes used by the O-CU-CP.
const (
	ProcAMFConfigurationUpdate    = int64(0)
	ProcAMFStatusIndication       = int64(ngapgen.IdAMFStatusIndication)
	ProcRANConfigurationUpdate    = int64(ngapgen.IdRANConfigurationUpdate)
	ProcCellTrafficTrace          = int64(2)
	ProcDeactivateTrace           = int64(3)
	ProcDownlinkNASTransport      = int64(ngapgen.IdDownlinkNASTransport)
	ProcErrorIndication           = int64(ngapgen.IdErrorIndication)
	ProcInitialContextSetup       = int64(14)
	ProcInitialUEMessage          = int64(ngapgen.IdInitialUEMessage)
	ProcNGReset                   = int64(20)
	ProcNGSetup                   = int64(ngapgen.IdNGSetup)
	ProcPDUSessionResourceSetup   = int64(29)
	ProcPDUSessionResourceModify  = int64(28)
	ProcPDUSessionResourceRelease = int64(30)
	ProcUEContextRelease          = int64(41)
	ProcUEContextReleaseRequest   = int64(43)
	ProcUplinkNASTransport        = int64(ngapgen.IdUplinkNASTransport)
)

const (
	CriticalityReject = int64(0)
	CriticalityIgnore = int64(1)
	CriticalityNotify = int64(2)
)

const (
	PresentInitiatingMessage   = ngapgen.NGAPPDUPresentInitiatingMessage
	PresentSuccessfulOutcome   = ngapgen.NGAPPDUPresentSuccessfulOutcome
	PresentUnsuccessfulOutcome = ngapgen.NGAPPDUPresentUnsuccessfulOutcome
)

// APERMarshaler is the per-type interface every asn1go struct implements.
type APERMarshaler interface {
	MarshalAPER() ([]byte, error)
}

// EncodePDU wraps a typed body into the NGAP-PDU envelope.
//
// The envelope is hand-encoded per X.691 APER (aligned) rather than via
// the generated runtime. The generated NGAPPDU/InitiatingMessage types
// carry ProcedureCode/Criticality/Value as raw []byte, and the reflective
// runtime frames each with a length prefix. That round-trips fine between
// two mmt-studio-gnb endpoints (F1/E1/E2 stay on that path), but it is NOT
// spec APER — a foreign AMF reads the ProcedureCode length octet (0x01) as
// the procedureCode itself. NGAP is the only interface that peers with an
// external stack, so the spec wire form is produced here:
//
//	NGAP-PDU ::= CHOICE {                     -- extensible: ext bit + 2-bit index
//	    initiatingMessage   InitiatingMessage,    -- index 0
//	    successfulOutcome   SuccessfulOutcome,     -- index 1
//	    unsuccessfulOutcome UnsuccessfulOutcome,   -- index 2
//	    ... }
//	InitiatingMessage ::= SEQUENCE {          -- not extensible, no OPTIONAL: no preamble
//	    procedureCode ProcedureCode,              -- INTEGER (0..255): one octet
//	    criticality   Criticality,                -- ENUMERATED(reject,ignore,notify): 2 bits
//	    value         <open type> }               -- octet-aligned length determinant + content
func EncodePDU(present int, procedureCode, criticality int64, body APERMarshaler) ([]byte, error) {
	bb, err := body.MarshalAPER()
	if err != nil {
		return nil, fmt.Errorf("ngap: marshal body: %w", err)
	}
	if present < PresentInitiatingMessage || present > PresentUnsuccessfulOutcome {
		return nil, fmt.Errorf("ngap: unsupported PDU present=%d", present)
	}
	if procedureCode < 0 || procedureCode > 255 {
		return nil, fmt.Errorf("ngap: procedureCode %d out of range 0..255", procedureCode)
	}
	if criticality < 0 || criticality > 2 {
		return nil, fmt.Errorf("ngap: criticality %d out of range 0..2", criticality)
	}
	choiceIdx := byte(present - PresentInitiatingMessage) // Present 1/2/3 -> index 0/1/2
	out := make([]byte, 0, len(bb)+8)
	out = append(out, choiceIdx<<5)         // ext(0) | 2-bit choice index, remainder octet pad
	out = append(out, byte(procedureCode))  // INTEGER(0..255) — bare octet, no length prefix
	out = append(out, byte(criticality)<<6) // 2-bit ENUMERATED at the octet's MSBs, remainder pad
	switch l := len(bb); {                   // open-type length determinant (octet-aligned)
	case l < 0x80:
		out = append(out, byte(l))
	case l < 0x4000:
		out = append(out, 0x80|byte(l>>8), byte(l))
	default:
		return nil, fmt.Errorf("ngap: body length %d exceeds 2-octet length determinant", l)
	}
	out = append(out, bb...)
	return out, nil
}

// DecodedPDU is the parsed envelope.
type DecodedPDU struct {
	Present       int
	ProcedureCode int64
	Criticality   int64
	Body          []byte
}

// DecodePDU parses one NGAP-PDU envelope (see EncodePDU for the wire form).
func DecodePDU(raw []byte) (*DecodedPDU, error) {
	if len(raw) < 4 {
		return nil, errors.New("ngap: short frame")
	}
	if raw[0]&0x80 != 0 {
		return nil, errors.New("ngap: NGAP-PDU choice extension not supported")
	}
	idx := int(raw[0]>>5) & 0x03
	present := PresentInitiatingMessage + idx // index 0/1/2 -> Present 1/2/3
	if present > PresentUnsuccessfulOutcome {
		return nil, fmt.Errorf("ngap: bad NGAP-PDU choice index %d", idx)
	}
	d := &DecodedPDU{
		Present:       present,
		ProcedureCode: int64(raw[1]),      // INTEGER(0..255)
		Criticality:   int64(raw[2] >> 6), // 2-bit ENUMERATED
	}
	off := 3
	l := int(raw[off])
	off++
	if l&0x80 != 0 { // long-form length determinant
		if l&0x40 != 0 {
			return nil, errors.New("ngap: fragmented open-type length not supported")
		}
		if off >= len(raw) {
			return nil, errors.New("ngap: truncated open-type length")
		}
		l = (l&0x7f)<<8 | int(raw[off])
		off++
	}
	if off+l > len(raw) {
		return nil, fmt.Errorf("ngap: open-type length %d exceeds frame (%d bytes left)", l, len(raw)-off)
	}
	d.Body = raw[off : off+l]
	return d, nil
}

func encInt(v int64) []byte {
	if v >= 0 && v <= 255 {
		return []byte{byte(v)}
	}
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(v))
	return b[:]
}

func decInt(b []byte) int64 {
	switch len(b) {
	case 1:
		return int64(b[0])
	case 2:
		return int64(binary.BigEndian.Uint16(b))
	case 4:
		return int64(binary.BigEndian.Uint32(b))
	default:
		var v int64
		for _, x := range b {
			v = (v << 8) | int64(x)
		}
		return v
	}
}
