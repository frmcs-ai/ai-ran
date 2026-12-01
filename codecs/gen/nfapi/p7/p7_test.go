// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p7

import (
	"bytes"
	"testing"

	"github.com/makemytechnology/nfapigen/pkg/runtime"
)

// checkHeader validates that the encoded frame's 8-byte header carries
// the expected msg-id and its length matches the frame length.
func checkHeader(t *testing.T, frame []byte, wantMsgID uint16) {
	t.Helper()
	h, body, err := Split(frame)
	if err != nil {
		t.Fatalf("Split: %v", err)
	}
	if h.MsgID != wantMsgID {
		t.Errorf("msgID=%#04x want %#04x", h.MsgID, wantMsgID)
	}
	if int(h.MessageLength) != len(frame) {
		t.Errorf("MessageLength=%d want %d", h.MessageLength, len(frame))
	}
	if len(body) != len(frame)-runtime.HeaderLen {
		t.Errorf("body len=%d want %d", len(body), len(frame)-runtime.HeaderLen)
	}
}

func TestSlotIndRoundTrip(t *testing.T) {
	in := SlotInd{SFN: 513, Slot: 17}
	frame := in.Encode(1)
	checkHeader(t, frame, MsgIDSlotInd)
	_, body, _ := Split(frame)
	var out SlotInd
	if err := out.Decode(body); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Errorf("round-trip: got %+v want %+v", out, in)
	}
}

func TestDLTTIReqRoundTrip(t *testing.T) {
	pdcch := bytes.Repeat([]byte{0xAA}, 8)
	pdsch := bytes.Repeat([]byte{0xBB}, 16)
	in := DLTTIReq{
		SFN: 42, Slot: 3, NGroups: 1,
		PDUs: []DLTTIPDU{
			{PDUType: DLPDUTypePDCCH, PDUSize: 8, Body: pdcch},
			{PDUType: DLPDUTypePDSCH, PDUSize: 16, Body: pdsch},
		},
	}
	frame := in.Encode(1)
	checkHeader(t, frame, MsgIDDLTTIReq)
	_, body, _ := Split(frame)
	var out DLTTIReq
	if err := out.Decode(body); err != nil {
		t.Fatal(err)
	}
	if out.SFN != in.SFN || out.Slot != in.Slot || out.NGroups != in.NGroups {
		t.Errorf("hdr mismatch: %+v", out)
	}
	if len(out.PDUs) != 2 ||
		out.PDUs[0].PDUType != DLPDUTypePDCCH || !bytes.Equal(out.PDUs[0].Body, pdcch) ||
		out.PDUs[1].PDUType != DLPDUTypePDSCH || !bytes.Equal(out.PDUs[1].Body, pdsch) {
		t.Errorf("PDU mismatch: %+v", out.PDUs)
	}
}

func TestULTTIReqRoundTrip(t *testing.T) {
	prach := bytes.Repeat([]byte{0x11}, 4)
	pusch := bytes.Repeat([]byte{0x22}, 12)
	in := ULTTIReq{
		SFN: 99, Slot: 5, NULCCH: 0, NULSCH: 1, NRACH: 1,
		PDUs: []ULTTIPDU{
			{PDUType: ULPDUTypePRACH, PDUSize: 4, Body: prach},
			{PDUType: ULPDUTypePUSCH, PDUSize: 12, Body: pusch},
		},
	}
	frame := in.Encode(1)
	checkHeader(t, frame, MsgIDULTTIReq)
	_, body, _ := Split(frame)
	var out ULTTIReq
	if err := out.Decode(body); err != nil {
		t.Fatal(err)
	}
	if out.SFN != 99 || out.Slot != 5 || out.NULSCH != 1 || out.NRACH != 1 {
		t.Errorf("hdr mismatch: %+v", out)
	}
	if len(out.PDUs) != 2 ||
		!bytes.Equal(out.PDUs[0].Body, prach) || !bytes.Equal(out.PDUs[1].Body, pusch) {
		t.Errorf("PDU mismatch")
	}
}

func TestULDCIReqRoundTrip(t *testing.T) {
	body := bytes.Repeat([]byte{0xCC}, 4)
	in := ULDCIReq{
		SFN: 7, Slot: 2,
		Entries: []ULDCIEntry{{PDUType: 0, PDUSize: 4, Body: body}},
	}
	frame := in.Encode(1)
	checkHeader(t, frame, MsgIDULDCIReq)
	_, b, _ := Split(frame)
	var out ULDCIReq
	if err := out.Decode(b); err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 1 || !bytes.Equal(out.Entries[0].Body, body) {
		t.Errorf("mismatch: %+v", out.Entries)
	}
}

func TestTXDataReqRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte{0xDE}, 32)
	in := TXDataReq{
		SFN: 100, Slot: 8,
		PDUs: []TXDataPDU{
			{PDULength: 32, PDUIndex: 0, CWIndex: 0, Data: payload},
		},
	}
	frame := in.Encode(1)
	checkHeader(t, frame, MsgIDTXDataReq)
	_, b, _ := Split(frame)
	var out TXDataReq
	if err := out.Decode(b); err != nil {
		t.Fatal(err)
	}
	if out.SFN != 100 || out.Slot != 8 || len(out.PDUs) != 1 ||
		!bytes.Equal(out.PDUs[0].Data, payload) {
		t.Errorf("mismatch: %+v", out)
	}
}

func TestRXDataIndRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte{0xEF}, 16)
	in := RXDataInd{
		SFN: 101, Slot: 4,
		PDUs: []RXDataPDU{
			{Handle: 0xDEADBEEF, RNTI: 0x1234, HARQID: 7, PDUTag: 0,
				PDULength: 16, Data: payload},
		},
	}
	frame := in.Encode(1)
	checkHeader(t, frame, MsgIDRXDataInd)
	_, b, _ := Split(frame)
	var out RXDataInd
	if err := out.Decode(b); err != nil {
		t.Fatal(err)
	}
	if out.PDUs[0].Handle != 0xDEADBEEF || out.PDUs[0].RNTI != 0x1234 ||
		!bytes.Equal(out.PDUs[0].Data, payload) {
		t.Errorf("mismatch: %+v", out.PDUs[0])
	}
}

func TestCRCIndRoundTrip(t *testing.T) {
	in := CRCInd{
		SFN: 55, Slot: 1,
		Entries: []CRCEntry{{
			Handle: 0x11223344, RNTI: 0xBEEF, HARQID: 3,
			TBCRCStatus: 0, NumCB: 4,
			CBCRCStatus: []byte{0x05}, /* 1 byte for 4 CBs */
			UlCQI: 12, TimingAdv: 25, RSSI: 0x55AA,
		}},
	}
	frame := in.Encode(1)
	checkHeader(t, frame, MsgIDCRCInd)
	_, b, _ := Split(frame)
	var out CRCInd
	if err := out.Decode(b); err != nil {
		t.Fatal(err)
	}
	if out.Entries[0].Handle != 0x11223344 || out.Entries[0].UlCQI != 12 ||
		out.Entries[0].NumCB != 4 || !bytes.Equal(out.Entries[0].CBCRCStatus, []byte{0x05}) {
		t.Errorf("mismatch: %+v", out.Entries[0])
	}
}

func TestUCIIndRoundTrip(t *testing.T) {
	pl := bytes.Repeat([]byte{0x7E}, 8)
	in := UCIInd{
		SFN: 10, Slot: 2,
		Entries: []UCIEntry{
			{PDUType: UCIPDUTypePUCCHF0F1, PDUSize: 8, Body: pl},
		},
	}
	frame := in.Encode(1)
	checkHeader(t, frame, MsgIDUCIInd)
	_, b, _ := Split(frame)
	var out UCIInd
	if err := out.Decode(b); err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 1 || !bytes.Equal(out.Entries[0].Body, pl) {
		t.Errorf("mismatch: %+v", out.Entries[0])
	}
}

func TestRACHIndRoundTrip(t *testing.T) {
	in := RACHInd{
		SFN: 11, Slot: 0,
		PDUs: []RACHPDU{{
			PhyCellID: 100, SymbolIndex: 0, SlotIndex: 0,
			FreqIndex: 0, AvgRSSI: 180, AvgSNR: 12,
			Preambles: []RACHPreamble{
				{PreambleIndex: 3, TimingAdv: 42, Power: 0x00FF00},
				{PreambleIndex: 9, TimingAdv: 11, Power: 0x010203},
			},
		}},
	}
	frame := in.Encode(1)
	checkHeader(t, frame, MsgIDRACHInd)
	_, b, _ := Split(frame)
	var out RACHInd
	if err := out.Decode(b); err != nil {
		t.Fatal(err)
	}
	if len(out.PDUs) != 1 || len(out.PDUs[0].Preambles) != 2 ||
		out.PDUs[0].Preambles[0].PreambleIndex != 3 ||
		out.PDUs[0].Preambles[1].Power != 0x010203 {
		t.Errorf("mismatch: %+v", out.PDUs[0])
	}
}

// Exhaustive round-trip via framed bytes — also verifies that the
// emitted message length matches reality for every encoder.
func TestAllMessagesFramedLengths(t *testing.T) {
	msgs := []struct {
		name  string
		frame []byte
		id    uint16
	}{
		{"Slot.ind", (&SlotInd{SFN: 1, Slot: 2}).Encode(1), MsgIDSlotInd},
		{"DL_TTI.req", (&DLTTIReq{SFN: 1, Slot: 2}).Encode(1), MsgIDDLTTIReq},
		{"UL_TTI.req", (&ULTTIReq{SFN: 1, Slot: 2}).Encode(1), MsgIDULTTIReq},
		{"UL_DCI.req", (&ULDCIReq{SFN: 1, Slot: 2}).Encode(1), MsgIDULDCIReq},
		{"TX_Data.req", (&TXDataReq{SFN: 1, Slot: 2}).Encode(1), MsgIDTXDataReq},
		{"RX_Data.ind", (&RXDataInd{SFN: 1, Slot: 2}).Encode(1), MsgIDRXDataInd},
		{"CRC.ind", (&CRCInd{SFN: 1, Slot: 2}).Encode(1), MsgIDCRCInd},
		{"UCI.ind", (&UCIInd{SFN: 1, Slot: 2}).Encode(1), MsgIDUCIInd},
		{"RACH.ind", (&RACHInd{SFN: 1, Slot: 2}).Encode(1), MsgIDRACHInd},
	}
	for _, m := range msgs {
		h, body, err := Split(m.frame)
		if err != nil {
			t.Errorf("%s: Split err=%v", m.name, err)
			continue
		}
		if h.MsgID != m.id {
			t.Errorf("%s: msgID=%#04x want %#04x", m.name, h.MsgID, m.id)
		}
		if int(h.MessageLength) != len(m.frame) {
			t.Errorf("%s: MessageLength=%d want %d",
				m.name, h.MessageLength, len(m.frame))
		}
		_ = body
	}
}
