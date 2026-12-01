// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// ULDCIEntry — one PDCCH carrying an UL DCI.
type ULDCIEntry struct {
	PDUType uint16 // 0 = PDCCH PDU for UL
	PDUSize uint16
	Body    []byte // opaque PDCCH PDU structure
}

// ULDCIReq — SCF 222.10.04 §3.4.4 (MsgID 0x0083).
type ULDCIReq struct {
	SFN     uint16
	Slot    uint16
	Entries []ULDCIEntry
}

func (m *ULDCIReq) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U16(m.SFN)
	e.U16(m.Slot)
	e.U16(uint16(len(m.Entries)))
	e.U16(0) /* reserved pad */
	for _, p := range m.Entries {
		e.U16(p.PDUType)
		e.U16(p.PDUSize)
		e.Bytes8(p.Body)
	}
	return wrapHeader(phyID, MsgIDULDCIReq, e.Buf)
}

func (m *ULDCIReq) Decode(body []byte) error {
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
	if _, err = d.U16(); err != nil {
		return err
	}
	m.Entries = make([]ULDCIEntry, int(n))
	for i := range m.Entries {
		var p ULDCIEntry
		if p.PDUType, err = d.U16(); err != nil {
			return err
		}
		if p.PDUSize, err = d.U16(); err != nil {
			return err
		}
		if p.Body, err = d.Slice(int(p.PDUSize)); err != nil {
			return err
		}
		m.Entries[i] = p
	}
	return nil
}
