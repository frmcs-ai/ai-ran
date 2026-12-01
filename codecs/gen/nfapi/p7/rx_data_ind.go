// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// RXDataPDU — one UL PDU decoded from PUSCH.
type RXDataPDU struct {
	Handle    uint32 // opaque, echoed from the UL_TTI.req PUSCH PDU
	RNTI      uint16
	HARQID    uint8
	PDUTag    uint8  // 0 = successfully decoded, 1 = CRC failed (some stacks)
	PDULength uint32
	Data      []byte
}

// RXDataInd — SCF 222.10.04 §3.4.7 (MsgID 0x0085).
type RXDataInd struct {
	SFN  uint16
	Slot uint16
	PDUs []RXDataPDU
}

func (m *RXDataInd) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U16(m.SFN)
	e.U16(m.Slot)
	e.U16(uint16(len(m.PDUs)))
	e.U16(0)
	for _, p := range m.PDUs {
		e.U32(p.Handle)
		e.U16(p.RNTI)
		e.U8(p.HARQID)
		e.U8(p.PDUTag)
		e.U32(p.PDULength)
		e.Bytes8(p.Data)
	}
	return wrapHeader(phyID, MsgIDRXDataInd, e.Buf)
}

func (m *RXDataInd) Decode(body []byte) error {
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
	m.PDUs = make([]RXDataPDU, int(n))
	for i := range m.PDUs {
		var p RXDataPDU
		if p.Handle, err = d.U32(); err != nil {
			return err
		}
		if p.RNTI, err = d.U16(); err != nil {
			return err
		}
		if p.HARQID, err = d.U8(); err != nil {
			return err
		}
		if p.PDUTag, err = d.U8(); err != nil {
			return err
		}
		if p.PDULength, err = d.U32(); err != nil {
			return err
		}
		if p.Data, err = d.Slice(int(p.PDULength)); err != nil {
			return err
		}
		m.PDUs[i] = p
	}
	return nil
}
