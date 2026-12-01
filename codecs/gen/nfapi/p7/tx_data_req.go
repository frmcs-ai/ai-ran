// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// TXDataPDU — one DL PDU carrying the actual bytes for a PDSCH
// scheduled by a DL_TTI.req entry. Index links this PDU to the
// DL_TTI.req PDU at the same index (PDU_Index).
type TXDataPDU struct {
	PDULength uint32 // PDU length in bytes
	PDUIndex  uint16 // index linking back to DL_TTI.req PDU
	CWIndex   uint8  // codeword index (0 for single-CW)
	Data      []byte
}

// TXDataReq — SCF 222.10.04 §3.4.6 (MsgID 0x0084).
type TXDataReq struct {
	SFN  uint16
	Slot uint16
	PDUs []TXDataPDU
}

func (m *TXDataReq) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U16(m.SFN)
	e.U16(m.Slot)
	e.U16(uint16(len(m.PDUs)))
	e.U16(0) /* reserved pad */
	for _, p := range m.PDUs {
		e.U32(p.PDULength)
		e.U16(p.PDUIndex)
		e.U8(p.CWIndex)
		e.U8(0) /* reserved */
		e.Bytes8(p.Data)
	}
	return wrapHeader(phyID, MsgIDTXDataReq, e.Buf)
}

func (m *TXDataReq) Decode(body []byte) error {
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
	m.PDUs = make([]TXDataPDU, int(n))
	for i := range m.PDUs {
		var p TXDataPDU
		if p.PDULength, err = d.U32(); err != nil {
			return err
		}
		if p.PDUIndex, err = d.U16(); err != nil {
			return err
		}
		if p.CWIndex, err = d.U8(); err != nil {
			return err
		}
		if _, err = d.U8(); err != nil {
			return err
		}
		if p.Data, err = d.Slice(int(p.PDULength)); err != nil {
			return err
		}
		m.PDUs[i] = p
	}
	return nil
}
