// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/makemytechnology/nfapigen/pkg/runtime"
	"github.com/mmt/mmt-studio-gnb/codecs/gen/nfapi/p7"
)

// scfFrame wraps a P7 body in the eight-octet header the O-DU emits
// (PHY id, message id, total length, big-endian).
func scfFrame(phyID, msgID uint16, body []byte) []byte {
	out := make([]byte, 8+len(body))
	binary.BigEndian.PutUint16(out[0:], phyID)
	binary.BigEndian.PutUint16(out[2:], msgID)
	binary.BigEndian.PutUint32(out[4:], uint32(len(out)))
	copy(out[8:], body)
	return out
}

// emittedTXData builds a TX_Data.request as the O-DU emits it (SCF 3.4.6,
// tag 0): SFN, Slot, nPDUs u16; per PDU: PDU_Length u32, PDU_Index u16,
// numTLV u32, tag u16, length u32, value as 32-bit words in host order.
func emittedTXData(sfn, slot uint16, pdus [][]byte) []byte {
	var b []byte
	b = binary.BigEndian.AppendUint16(b, sfn)
	b = binary.BigEndian.AppendUint16(b, slot)
	b = binary.BigEndian.AppendUint16(b, uint16(len(pdus)))
	for i, p := range pdus {
		words := (len(p) + 3) / 4
		b = binary.BigEndian.AppendUint32(b, uint32(12+len(p)))
		b = binary.BigEndian.AppendUint16(b, uint16(i))
		b = binary.BigEndian.AppendUint32(b, 1)
		b = binary.BigEndian.AppendUint16(b, 0)
		b = binary.BigEndian.AppendUint32(b, uint32(len(p)))
		v := make([]byte, words*4)
		for k := 0; k < len(p); k++ {
			v[4*(k/4)+(3-k%4)] = p[k]
		}
		b = append(b, v...)
	}
	return b
}

// TestNFAPIHdrCParityWithGo — the C decoder sees identical header
// bytes emitted by the Go encoder.
func TestNFAPIHdrCParityWithGo(t *testing.T) {
	h := runtime.Header{PhyID: 0x1234, MsgID: p7.MsgIDSlotInd, MessageLength: 12}
	buf := h.Encode(nil)
	buf = append(buf, make([]byte, 4)...)
	got, err := NFAPIDecodeHdr(buf)
	if err != nil {
		t.Fatal(err)
	}
	if got.PhyID != h.PhyID || got.MsgID != h.MsgID || got.MessageLength != h.MessageLength {
		t.Errorf("C decode header: got %+v want %+v", got, h)
	}
}

// TestNFAPISlotIndCParityWithGo — Go encodes, C decodes.
func TestNFAPISlotIndCParityWithGo(t *testing.T) {
	in := p7.SlotInd{SFN: 513, Slot: 17}
	frame := in.Encode(1)
	// Strip header on the Go side.
	_, body, err := p7.Split(frame)
	if err != nil {
		t.Fatal(err)
	}
	out, err := NFAPIDecodeSlotInd(body)
	if err != nil {
		t.Fatal(err)
	}
	if out.SFN != in.SFN || out.Slot != in.Slot {
		t.Errorf("SlotInd parity: got %+v want %+v", out, in)
	}
}

// TestNFAPISlotIndGoParityWithC — C encodes, Go decodes.
func TestNFAPISlotIndGoParityWithC(t *testing.T) {
	frame, err := NFAPIEncodeSlotInd(1, NFAPISlotInd{SFN: 42, Slot: 7})
	if err != nil {
		t.Fatal(err)
	}
	_, body, err := p7.Split(frame)
	if err != nil {
		t.Fatal(err)
	}
	var m p7.SlotInd
	if err := m.Decode(body); err != nil {
		t.Fatal(err)
	}
	if m.SFN != 42 || m.Slot != 7 {
		t.Errorf("Go-side decode: got %+v", m)
	}
}

// TestNFAPIDLTTIReqCDecodesGo — Go encoder, C decoder agree on
// variable-length PDU list.
func TestNFAPIDLTTIReqCDecodesGo(t *testing.T) {
	pdcch := bytes.Repeat([]byte{0xAB}, 6)
	pdsch := bytes.Repeat([]byte{0xCD}, 20)
	in := p7.DLTTIReq{
		SFN: 8, Slot: 3, NGroups: 2,
		PDUs: []p7.DLTTIPDU{
			{PDUType: p7.DLPDUTypePDCCH, PDUSize: 6, Body: pdcch},
			{PDUType: p7.DLPDUTypePDSCH, PDUSize: 20, Body: pdsch},
		},
	}
	frame := in.Encode(1)
	_, body, err := p7.Split(frame)
	if err != nil {
		t.Fatal(err)
	}
	got, err := NFAPIDecodeDLTTI(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.SFN != 8 || got.Slot != 3 || got.NGroups != 2 || got.NPDUs != 2 ||
		got.PDUTypes[0] != p7.DLPDUTypePDCCH || got.PDUTypes[1] != p7.DLPDUTypePDSCH {
		t.Errorf("DL_TTI parity hdr: %+v", got)
	}
	if !bytes.Equal(got.PDUBody[0], pdcch) || !bytes.Equal(got.PDUBody[1], pdsch) {
		t.Errorf("DL_TTI parity body: %+v", got.PDUBody)
	}
}

// TestNFAPITXDataReqProducesRXDataInd feeds a typed TX_Data.req into
// tx_ring, and the I/O thread should emit a matching RX_Data.ind on
// the rx_ring (echoed payload).
func TestNFAPITXDataReqProducesRXDataInd(t *testing.T) {
	if err := Init(testBridgeConfig(64, 256)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)
	payload := []byte("typed-p7-payload")
	rx := make(chan NFAPIRXDataInd, 1)
	if err := Start(func(evType uint32, event []byte) {
		if evType != evNFAPIRX || len(event) < 16 {
			return
		}
		bodyLen := uint32(event[4]) | uint32(event[5])<<8 |
			uint32(event[6])<<16 | uint32(event[7])<<24
		if bodyLen < 8 || int(8+bodyLen) > len(event) {
			return
		}
		frame := event[8 : 8+bodyLen]
		h, err := NFAPIDecodeHdr(frame)
		if err != nil || h.MsgID != p7.MsgIDRXDataInd {
			return
		}
		ind, err := NFAPIDecodeRXDataInd(frame[8:])
		if err == nil {
			rx <- ind
		}
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(Stop)
	if err := LaunchWorkers(); err != nil {
		t.Fatalf("LaunchWorkers: %v", err)
	}
	if err := NFAPITX(scfFrame(1, p7.MsgIDTXDataReq, emittedTXData(0, 0, [][]byte{payload}))); err != nil {
		t.Fatalf("NFAPITX: %v", err)
	}
	select {
	case ind := <-rx:
		if len(ind.PDUs) != 1 || !bytes.Equal(ind.PDUs[0].Data, payload) {
			t.Fatalf("RX_DATA.ind = %+v, want one byte-exact PDU", ind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no typed RX_DATA.ind within 2s")
	}
}

// ─── Clinical audit closures (C1–C8) ──────────────────────────

// C1 — DL_TTI.req matches §3.4.2 (nGroups before nPDUs, nUe present).
func TestNFAPIClinicalDLTTIFieldOrder(t *testing.T) {
	in := p7.DLTTIReq{
		SFN: 1, Slot: 2, NGroups: 3, NUe: 5,
		PDUs: []p7.DLTTIPDU{{PDUType: p7.DLPDUTypePDSCH, PDUSize: 0, Body: nil}},
	}
	frame := in.Encode(1)
	_, body, _ := p7.Split(frame)
	// Expected body layout: SFN(2) Slot(2) nGroups(1) pad(1) nPDUs(2) nUe(2) PDUType(2) PDUSize(2)
	want := []byte{
		0x00, 0x01, 0x00, 0x02, 0x03, 0x00, 0x00, 0x01, 0x00, 0x05,
		0x00, 0x01, 0x00, 0x00,
	}
	if !bytes.Equal(body, want) {
		t.Errorf("DL_TTI body layout:\n got:  %x\n want: %x", body, want)
	}
	// C decoder must agree.
	got, err := NFAPIDecodeDLTTI(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.SFN != 1 || got.Slot != 2 || got.NGroups != 3 || got.NPDUs != 1 {
		t.Errorf("C decode hdr: %+v", got)
	}
}

// C2 — UL_TTI.req matches §3.4.3 (nUe + extra pad).
func TestNFAPIClinicalULTTIFieldOrder(t *testing.T) {
	in := p7.ULTTIReq{
		SFN: 1, Slot: 2, NGroups: 0, NULCCH: 1, NULSCH: 2, NRACH: 0, NUe: 7,
	}
	frame := in.Encode(1)
	_, body, _ := p7.Split(frame)
	// SFN(2) Slot(2) nPDUs(2)=0 nGroups(1)=0 nULCCH(1)=1 nULSCH(1)=2 nRACH(1)=0 nUe(2)=7 pad(2)=0
	want := []byte{
		0, 1, 0, 2, 0, 0, 0, 1, 2, 0, 0, 7, 0, 0,
	}
	if !bytes.Equal(body, want) {
		t.Errorf("UL_TTI body layout:\n got:  %x\n want: %x", body, want)
	}
}

// C8 — drop counters register malformed / unknown frames instead of
// silently dropping them.
func TestNFAPIClinicalDropCounters(t *testing.T) {
	if err := Init(testBridgeConfig(64, 256)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)
	NFAPIResetCounters()
	if err := Start(func(uint32, []byte) {}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(Stop)
	if err := LaunchWorkers(); err != nil {
		t.Fatal(err)
	}
	// Drop a frame with a bogus msg_id but a valid header. MessageLength
	// = 8 (just the header) so the length check passes.
	badMsgID := [8]byte{
		0x00, 0x01, // phy_id
		0xFF, 0xFF, // msg_id (unknown)
		0x00, 0x00, 0x00, 0x08, // message_length=8
	}
	if err := NFAPITX(badMsgID[:]); err != nil {
		t.Fatal(err)
	}
	// Short-header frame (bad header).
	bad2 := []byte{0x00, 0x01, 0x02}
	_ = NFAPITX(bad2)
	// Wait briefly for the nfapi_io thread to dispatch.
	deadline := time.Now().Add(200 * time.Millisecond)
	var unknown, bad uint64
	for time.Now().Before(deadline) {
		unknown = NFAPIDropsUnknownID()
		bad = NFAPIDropsBadHeader()
		if unknown >= 1 && bad >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if unknown < 1 {
		t.Errorf("unknown-id drop counter = %d, want ≥1", unknown)
	}
	if bad < 1 {
		t.Errorf("bad-header drop counter = %d, want ≥1", bad)
	}
}
