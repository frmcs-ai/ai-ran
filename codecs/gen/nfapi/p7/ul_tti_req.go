// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// SCF 222.10.04 §3.4.3 UL_TTI.req PDU type codes.
const (
	ULPDUTypePRACH uint16 = 0
	ULPDUTypePUSCH uint16 = 1
	ULPDUTypePUCCH uint16 = 2
	ULPDUTypeSRS   uint16 = 3
)

type ULTTIPDU struct {
	PDUType uint16
	PDUSize uint16
	Body    []byte
}

// ULTTIReq — SCF 222.10.04 §3.4.3 (MsgID 0x0081). Slot UL schedule.
//
// Wire layout per §3.4.3-1:
//
//	SFN (u16), Slot (u16), nPDUs (u16), nGroups (u8),
//	nUlcch (u8), nUlsch (u8), nRach (u8),
//	nUe (u16), pad (u16),
//	{ PDU × nPDUs } ...
type ULTTIReq struct {
	SFN     uint16
	Slot    uint16
	NGroups uint8
	NULCCH  uint8 // #PUCCH PDUs
	NULSCH  uint8 // #PUSCH PDUs
	NRACH   uint8 // #PRACH PDUs
	NUe     uint16
	PDUs    []ULTTIPDU
}

func (m *ULTTIReq) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U16(m.SFN)
	e.U16(m.Slot)
	e.U16(uint16(len(m.PDUs)))
	e.U8(m.NGroups)
	e.U8(m.NULCCH)
	e.U8(m.NULSCH)
	e.U8(m.NRACH)
	e.U16(m.NUe)
	e.U16(0) /* reserved pad */
	for _, p := range m.PDUs {
		e.U16(p.PDUType)
		e.U16(p.PDUSize)
		e.Bytes8(p.Body)
	}
	return wrapHeader(phyID, MsgIDULTTIReq, e.Buf)
}

func (m *ULTTIReq) Decode(body []byte) error {
	d := runtime.NewDecoder(body)
	var err error
	if m.SFN, err = d.U16(); err != nil {
		return err
	}
	if m.Slot, err = d.U16(); err != nil {
		return err
	}
	n, err := d.U16()
	if err != nil {
		return err
	}
	if m.NGroups, err = d.U8(); err != nil {
		return err
	}
	if m.NULCCH, err = d.U8(); err != nil {
		return err
	}
	if m.NULSCH, err = d.U8(); err != nil {
		return err
	}
	if m.NRACH, err = d.U8(); err != nil {
		return err
	}
	if m.NUe, err = d.U16(); err != nil {
		return err
	}
	if _, err = d.U16(); err != nil {
		return err
	}
	m.PDUs = make([]ULTTIPDU, int(n))
	for i := range m.PDUs {
		var p ULTTIPDU
		if p.PDUType, err = d.U16(); err != nil {
			return err
		}
		if p.PDUSize, err = d.U16(); err != nil {
			return err
		}
		if p.Body, err = d.Slice(int(p.PDUSize)); err != nil {
			return err
		}
		m.PDUs[i] = p
	}
	return nil
}
