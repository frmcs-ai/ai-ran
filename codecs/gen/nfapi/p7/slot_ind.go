// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// SlotInd — SCF 222.10.04 §3.4.1 (0x0082). Slot boundary tick emitted
// by the PHY to the MAC at every slot epoch. Body is a single SFN+Slot
// pair; no TLVs.
type SlotInd struct {
	SFN  uint16 // 0..1023
	Slot uint16 // 0..159 (depending on numerology)
}

// Encode serialises to a full P7 message including the 8-byte header.
func (m *SlotInd) Encode(phyID uint16) []byte {
	body := make([]byte, 0, 4)
	e := &runtime.Encoder{Buf: body}
	e.U16(m.SFN)
	e.U16(m.Slot)
	return wrapHeader(phyID, MsgIDSlotInd, e.Buf)
}

// Decode parses a P7 Slot.ind message body (post-header).
func (m *SlotInd) Decode(body []byte) error {
	d := runtime.NewDecoder(body)
	var err error
	if m.SFN, err = d.U16(); err != nil {
		return err
	}
	if m.Slot, err = d.U16(); err != nil {
		return err
	}
	return nil
}
