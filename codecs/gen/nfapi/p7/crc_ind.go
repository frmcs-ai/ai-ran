// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// CRCEntry — one PUSCH CRC result.
type CRCEntry struct {
	Handle       uint32
	RNTI         uint16
	HARQID       uint8
	TBCRCStatus  uint8  // 0 = TB CRC OK, 1 = CB CRC OK, 2 = TB CRC FAIL, 3 = CB CRC FAIL
	NumCB        uint16 // #CBs reported (0 if only TB-level)
	CBCRCStatus  []byte // per-CB bits (bit i = CB i, 0=OK 1=FAIL); len = ceil(NumCB/8)
	UlCQI        uint8  // quantised UL CQI
	TimingAdv    uint16 // N_TA
	RSSI         uint16
}

// CRCInd — SCF 222.10.04 §3.4.8 (MsgID 0x0086).
type CRCInd struct {
	SFN     uint16
	Slot    uint16
	Entries []CRCEntry
}

func (m *CRCInd) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U16(m.SFN)
	e.U16(m.Slot)
	e.U16(uint16(len(m.Entries)))
	e.U16(0)
	for _, p := range m.Entries {
		e.U32(p.Handle)
		e.U16(p.RNTI)
		e.U8(p.HARQID)
		e.U8(p.TBCRCStatus)
		e.U16(p.NumCB)
		cbLen := uint16((p.NumCB + 7) / 8)
		e.U16(cbLen)
		if int(cbLen) != len(p.CBCRCStatus) {
			panic("CRCEntry: CBCRCStatus length mismatch")
		}
		e.Bytes8(p.CBCRCStatus)
		// Pad CB bitmap to 4-byte alignment.
		for len(e.Buf)%4 != 0 {
			e.U8(0)
		}
		e.U8(p.UlCQI)
		e.U8(0)
		e.U16(p.TimingAdv)
		e.U16(p.RSSI)
		e.U16(0)
	}
	return wrapHeader(phyID, MsgIDCRCInd, e.Buf)
}

func (m *CRCInd) Decode(body []byte) error {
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
	m.Entries = make([]CRCEntry, int(n))
	for i := range m.Entries {
		var p CRCEntry
		if p.Handle, err = d.U32(); err != nil {
			return err
		}
		if p.RNTI, err = d.U16(); err != nil {
			return err
		}
		if p.HARQID, err = d.U8(); err != nil {
			return err
		}
		if p.TBCRCStatus, err = d.U8(); err != nil {
			return err
		}
		if p.NumCB, err = d.U16(); err != nil {
			return err
		}
		cbLen, err2 := d.U16()
		if err2 != nil {
			return err2
		}
		if p.CBCRCStatus, err = d.Slice(int(cbLen)); err != nil {
			return err
		}
		for d.Pos%4 != 0 && d.Remaining() > 0 {
			d.Pos++
		}
		if p.UlCQI, err = d.U8(); err != nil {
			return err
		}
		if _, err = d.U8(); err != nil {
			return err
		}
		if p.TimingAdv, err = d.U16(); err != nil {
			return err
		}
		if p.RSSI, err = d.U16(); err != nil {
			return err
		}
		if _, err = d.U16(); err != nil {
			return err
		}
		m.Entries[i] = p
	}
	return nil
}
