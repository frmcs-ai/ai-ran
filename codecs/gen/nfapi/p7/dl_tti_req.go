// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// SCF 222.10.04 §3.4.2 DL_TTI.req PDU type codes.
const (
	DLPDUTypePDCCH uint16 = 0
	DLPDUTypePDSCH uint16 = 1
	DLPDUTypeCSIRS uint16 = 2
	DLPDUTypeSSB   uint16 = 3
)

// DLTTIPDU represents one entry in DL_TTI.req. SCF 222.10.04 §3.4.2 —
// we keep the PDU-type + a body blob so the per-type fine-grained
// structs can be versioned without touching this codec.
type DLTTIPDU struct {
	PDUType    uint16
	PDUSize    uint16
	Body       []byte // per-type fixed layout (PDCCH/PDSCH/CSI-RS/SSB)
}

// DLTTIReq — SCF 222.10.04 §3.4.2 (MsgID 0x0080). Carries the slot's
// DL schedule: PDCCH / PDSCH / CSI-RS / SSB PDUs.
//
// Wire layout per §3.4.2-1:
//
//	SFN (u16), Slot (u16), nGroups (u8), pad (u8),
//	nPDUs (u16), nUe (u16),
//	{ PDU × nPDUs } ...
//
// UE grouping (nGroups × PDU-index lists) is modelled opaquely as an
// extra byte blob so callers can pass through the PHY's expected
// payload without this codec knowing the per-group layout.
type DLTTIReq struct {
	SFN     uint16
	Slot    uint16
	NGroups uint8 // nGroup
	NUe     uint16
	PDUs    []DLTTIPDU
}

func (m *DLTTIReq) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U16(m.SFN)
	e.U16(m.Slot)
	e.U8(m.NGroups)
	e.U8(0) /* reserved pad */
	if len(m.PDUs) > 0xFFFF {
		panic("DL_TTI.req: too many PDUs")
	}
	e.U16(uint16(len(m.PDUs)))
	e.U16(m.NUe)
	for _, p := range m.PDUs {
		e.U16(p.PDUType)
		e.U16(p.PDUSize)
		e.Bytes8(p.Body)
	}
	return wrapHeader(phyID, MsgIDDLTTIReq, e.Buf)
}

func (m *DLTTIReq) Decode(body []byte) error {
	d := runtime.NewDecoder(body)
	var err error
	if m.SFN, err = d.U16(); err != nil {
		return err
	}
	if m.Slot, err = d.U16(); err != nil {
		return err
	}
	if m.NGroups, err = d.U8(); err != nil {
		return err
	}
	if _, err = d.U8(); err != nil {
		return err
	}
	n, err := d.U16()
	if err != nil {
		return err
	}
	if m.NUe, err = d.U16(); err != nil {
		return err
	}
	m.PDUs = make([]DLTTIPDU, int(n))
	for i := range m.PDUs {
		var p DLTTIPDU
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
