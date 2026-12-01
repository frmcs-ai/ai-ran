// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// RACHPreamble — one detected RA preamble.
type RACHPreamble struct {
	PreambleIndex uint8
	TimingAdv     uint16 // N_TA
	Power         uint32 // quantised preamble received power
}

// RACHPDU — one PRACH occasion with preambles detected.
type RACHPDU struct {
	PhyCellID     uint16
	SymbolIndex   uint8
	SlotIndex     uint8
	FreqIndex     uint8
	AvgRSSI       uint8
	AvgSNR        uint8
	Preambles     []RACHPreamble
}

// RACHInd — SCF 222.10.04 §3.4.11 (MsgID 0x0089).
type RACHInd struct {
	SFN  uint16
	Slot uint16
	PDUs []RACHPDU
}

func (m *RACHInd) Encode(phyID uint16) []byte {
	e := runtime.NewEncoder()
	e.U16(m.SFN)
	e.U16(m.Slot)
	e.U16(uint16(len(m.PDUs)))
	e.U16(0)
	for _, p := range m.PDUs {
		e.U16(p.PhyCellID)
		e.U8(p.SymbolIndex)
		e.U8(p.SlotIndex)
		e.U8(p.FreqIndex)
		e.U8(p.AvgRSSI)
		e.U8(p.AvgSNR)
		e.U8(uint8(len(p.Preambles)))
		for _, pr := range p.Preambles {
			e.U8(pr.PreambleIndex)
			e.U8(0) /* reserved */
			e.U16(pr.TimingAdv)
			e.U32(pr.Power)
		}
	}
	return wrapHeader(phyID, MsgIDRACHInd, e.Buf)
}

func (m *RACHInd) Decode(body []byte) error {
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
	m.PDUs = make([]RACHPDU, int(n))
	for i := range m.PDUs {
		var p RACHPDU
		if p.PhyCellID, err = d.U16(); err != nil {
			return err
		}
		if p.SymbolIndex, err = d.U8(); err != nil {
			return err
		}
		if p.SlotIndex, err = d.U8(); err != nil {
			return err
		}
		if p.FreqIndex, err = d.U8(); err != nil {
			return err
		}
		if p.AvgRSSI, err = d.U8(); err != nil {
			return err
		}
		if p.AvgSNR, err = d.U8(); err != nil {
			return err
		}
		np, err2 := d.U8()
		if err2 != nil {
			return err2
		}
		p.Preambles = make([]RACHPreamble, int(np))
		for j := range p.Preambles {
			var pr RACHPreamble
			if pr.PreambleIndex, err = d.U8(); err != nil {
				return err
			}
			if _, err = d.U8(); err != nil {
				return err
			}
			if pr.TimingAdv, err = d.U16(); err != nil {
				return err
			}
			if pr.Power, err = d.U32(); err != nil {
				return err
			}
			p.Preambles[j] = pr
		}
		m.PDUs[i] = p
	}
	return nil
}
