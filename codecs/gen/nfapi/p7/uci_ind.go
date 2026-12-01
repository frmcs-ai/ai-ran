// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// UCI PDU types (SCF 222.10.04 §3.4.9-1).
const (
	UCIPDUTypePUSCH uint16 = 0
	UCIPDUTypePUCCHF0F1 uint16 = 1
	UCIPDUTypePUCCHF2F3F4 uint16 = 2
)

// UCIEntry — one UCI report. The Body is the per-type PDU payload
// (HARQ ACK/NACK bitmap, CSI Part 1/2, SR, etc.).
type UCIEntry struct {
	PDUType uint16
	PDUSize uint16
	Body    []byte
}

// UCIInd — SCF 222.10.04 §3.4.9 (MsgID 0x0087).
type UCIInd struct {
	SFN     uint16
	Slot    uint16
	Entries []UCIEntry
}

func (m *UCIInd) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U16(m.SFN)
	e.U16(m.Slot)
	e.U16(uint16(len(m.Entries)))
	e.U16(0)
	for _, p := range m.Entries {
		e.U16(p.PDUType)
		e.U16(p.PDUSize)
		e.Bytes8(p.Body)
	}
	return wrapHeader(phyID, MsgIDUCIInd, e.Buf)
}

func (m *UCIInd) Decode(body []byte) error {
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
	m.Entries = make([]UCIEntry, int(n))
	for i := range m.Entries {
		var p UCIEntry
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
