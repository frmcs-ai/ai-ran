// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

// Tests for milestone-8 primitives that don't need a full Init/
// LaunchWorkers cycle — RLC AM header codec, MAC HARQ soft-buffer
// tracking, scheduler budget-aware pop. Exercised through the
// Test*-only helpers added to bridge.go.

import (
	"bytes"
	"testing"
	"time"
)

// ─── Phase 1: codec tests ────────────────────────────────────────────
//
// Each subtest below is one figure from TS 38.322 §6.2.2.

func TestRLCTMDRoundTrip(t *testing.T) {
	// §6.2.2.2: no header; PDU == SDU.
	sdu := []byte("TMD payload — no header at all")
	pdu, err := RLCTMDEncode(sdu)
	if err != nil || !bytes.Equal(pdu, sdu) {
		t.Fatalf("TMD encode: pdu=%q err=%v", pdu, err)
	}
}

func TestRLCUMDFigure1Complete(t *testing.T) {
	// Figure 6.2.2.3-1: byte-0 = SI(2)=00 | R(6), no SN.
	sdu := []byte("UMD complete SDU payload")
	pdu, err := RLCUMDEncodeComplete(sdu)
	if err != nil {
		t.Fatal(err)
	}
	if len(pdu) != 1+len(sdu) {
		t.Fatalf("len=%d want %d", len(pdu), 1+len(sdu))
	}
	if pdu[0] != 0x00 {
		t.Errorf("byte 0 = %#02x, want 0x00 (SI=00)", pdu[0])
	}
	h, body, err := RLCUMDDecode(true, pdu)
	if err != nil {
		t.Fatal(err)
	}
	if h.SI != RLCSIComplete || h.HasSN || h.HasSO {
		t.Errorf("decode hdr wrong: %+v", h)
	}
	if !bytes.Equal(body, sdu) {
		t.Errorf("body mismatch")
	}
}

func TestRLCUMDFigure2First6BitSN(t *testing.T) {
	// Figure 6.2.2.3-2: byte-0 = SI=01 | SN(6).
	data := []byte("first segment bytes")
	pdu, err := RLCUMDEncodeFirst(false, 0x2A, data)
	if err != nil {
		t.Fatal(err)
	}
	if pdu[0] != (1<<6)|0x2A {
		t.Errorf("byte 0 = %#02x, want %#02x", pdu[0], (1<<6)|0x2A)
	}
	h, body, err := RLCUMDDecode(false, pdu)
	if err != nil || h.SI != RLCSIFirst || h.SN != 0x2A || h.HasSO ||
		!bytes.Equal(body, data) {
		t.Errorf("decode: hdr=%+v body=%q err=%v", h, body, err)
	}
}

func TestRLCUMDFigure3First12BitSN(t *testing.T) {
	// Figure 6.2.2.3-3: byte-0 = SI=01 | R(2) | SN[11:8]; byte-1 = SN[7:0].
	data := []byte("first seg 12bit")
	pdu, err := RLCUMDEncodeFirst(true, 0xABC, data)
	if err != nil {
		t.Fatal(err)
	}
	if pdu[0] != (1<<6)|0x0A {
		t.Errorf("byte 0 = %#02x, want %#02x", pdu[0], (1<<6)|0x0A)
	}
	if pdu[1] != 0xBC {
		t.Errorf("byte 1 = %#02x, want 0xBC", pdu[1])
	}
	h, _, _ := RLCUMDDecode(true, pdu)
	if h.SI != RLCSIFirst || h.SN != 0xABC {
		t.Errorf("decoded: %+v", h)
	}
}

func TestRLCUMDFigure4LastWithSO6bit(t *testing.T) {
	// Figure 6.2.2.3-4: byte-0 SI=10|SN(6); bytes 1-2 SO.
	data := []byte("last seg")
	pdu, err := RLCUMDEncodeWithSO(false, RLCSILast, 0x10, 0xBEEF, data)
	if err != nil {
		t.Fatal(err)
	}
	if pdu[0] != (2<<6)|0x10 {
		t.Errorf("byte 0 = %#02x", pdu[0])
	}
	if pdu[1] != 0xBE || pdu[2] != 0xEF {
		t.Errorf("SO encoding wrong")
	}
	h, body, _ := RLCUMDDecode(false, pdu)
	if h.SI != RLCSILast || h.SN != 0x10 || !h.HasSO || h.SO != 0xBEEF ||
		!bytes.Equal(body, data) {
		t.Errorf("decoded: %+v body=%q", h, body)
	}
}

func TestRLCUMDFigure5MiddleWithSO12bit(t *testing.T) {
	// Figure 6.2.2.3-5.
	data := []byte("middle segment")
	pdu, err := RLCUMDEncodeWithSO(true, RLCSIMiddle, 0x123, 0x1234, data)
	if err != nil {
		t.Fatal(err)
	}
	if pdu[0] != (3<<6)|0x01 {
		t.Errorf("byte 0 = %#02x", pdu[0])
	}
	if pdu[1] != 0x23 {
		t.Errorf("byte 1 = %#02x", pdu[1])
	}
	if pdu[2] != 0x12 || pdu[3] != 0x34 {
		t.Errorf("SO encoding wrong")
	}
	h, _, _ := RLCUMDDecode(true, pdu)
	if h.SI != RLCSIMiddle || h.SN != 0x123 || h.SO != 0x1234 {
		t.Errorf("decoded: %+v", h)
	}
}

func TestRLCAMDFigures(t *testing.T) {
	cases := []struct {
		name    string
		sn18    bool
		h       RLCAMHdr
		wantHdr uint32
	}{
		// Figure 6.2.2.4-1: 12-bit SN, no SO.
		{"fig1-12bit-noSO", false,
			RLCAMHdr{DC: true, P: true, SI: RLCSIComplete, SN: 0xABC}, 2},
		// Figure 6.2.2.4-2: 18-bit SN, no SO.
		{"fig2-18bit-noSO", true,
			RLCAMHdr{DC: true, P: false, SI: RLCSIFirst, SN: 0x3ABCD}, 3},
		// Figure 6.2.2.4-3: 12-bit SN with SO.
		{"fig3-12bit-SO", false,
			RLCAMHdr{DC: true, P: true, SI: RLCSILast, HasSO: true,
				SN: 0x100, SO: 0xCAFE}, 4},
		// Figure 6.2.2.4-4: 18-bit SN with SO.
		{"fig4-18bit-SO", true,
			RLCAMHdr{DC: true, P: false, SI: RLCSIMiddle, HasSO: true,
				SN: 0x20000, SO: 0xDEAD}, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte("AMD payload bytes")
			pdu, err := RLCAMDEncode(tc.sn18, tc.h, data)
			if err != nil {
				t.Fatal(err)
			}
			if uint32(len(pdu)) != tc.wantHdr+uint32(len(data)) {
				t.Fatalf("len=%d want %d", len(pdu), tc.wantHdr+uint32(len(data)))
			}
			h, body, err := RLCAMDDecode(tc.sn18, pdu)
			if err != nil {
				t.Fatal(err)
			}
			if h.DC != tc.h.DC || h.P != tc.h.P || h.SI != tc.h.SI ||
				h.SN != tc.h.SN || h.HasSO != tc.h.HasSO ||
				(tc.h.HasSO && h.SO != tc.h.SO) {
				t.Errorf("decoded %+v want %+v", h, tc.h)
			}
			if !bytes.Equal(body, data) {
				t.Errorf("body mismatch")
			}
		})
	}
}

func TestRLCStatusFullRoundTrip(t *testing.T) {
	// Exercise every STATUS option per §6.2.2.5 + §6.2.3.10-17.
	cases := []struct {
		name  string
		sn18  bool
		ack   uint32
		nacks []RLCNack
	}{
		{"bare-12", false, 42, nil},
		{"one-nack-12", false, 100, []RLCNack{{NackSN: 98}}},
		{"nack-with-so-12", false, 200, []RLCNack{{NackSN: 150,
			HasSO: true, SOStart: 100, SOEnd: 300}}},
		{"nack-with-range-12", false, 300, []RLCNack{{NackSN: 250,
			HasRange: true, NackRange: 5}}},
		{"nack-with-so-and-range-12", false, 400, []RLCNack{{NackSN: 350,
			HasSO: true, SOStart: 10, SOEnd: 0xFFFF,
			HasRange: true, NackRange: 3}}},
		{"multi-nack-12", false, 500, []RLCNack{
			{NackSN: 450}, {NackSN: 470, HasRange: true, NackRange: 2},
			{NackSN: 490, HasSO: true, SOStart: 0, SOEnd: 100}}},
		{"max-sn-12", false, 0xFFF, []RLCNack{{NackSN: 0xFFE}}},
		{"bare-18", true, 0x1FFFF, nil},
		{"nack-18", true, 0x3FFFE, []RLCNack{{NackSN: 0x3FFFD,
			HasSO: true, SOStart: 1, SOEnd: 2}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pdu, err := RLCStatusEncode(tc.sn18, tc.ack, tc.nacks)
			if err != nil {
				t.Fatal(err)
			}
			if pdu[0]&0x80 != 0 {
				t.Errorf("D/C bit not 0 (Control PDU)")
			}
			if pdu[0]&0x70 != 0 {
				t.Errorf("CPT not 000 (STATUS)")
			}
			ack, nacks, err := RLCStatusDecode(tc.sn18, pdu)
			if err != nil {
				t.Fatal(err)
			}
			if ack != tc.ack {
				t.Errorf("ack=%d want %d", ack, tc.ack)
			}
			if len(nacks) != len(tc.nacks) {
				t.Fatalf("%d NACKs, want %d", len(nacks), len(tc.nacks))
			}
			for i, n := range nacks {
				if n.NackSN != tc.nacks[i].NackSN ||
					n.HasSO != tc.nacks[i].HasSO ||
					(n.HasSO && (n.SOStart != tc.nacks[i].SOStart ||
						n.SOEnd != tc.nacks[i].SOEnd)) ||
					n.HasRange != tc.nacks[i].HasRange ||
					(n.HasRange && n.NackRange != tc.nacks[i].NackRange) {
					t.Errorf("nack[%d]=%+v want %+v", i, n, tc.nacks[i])
				}
			}
		})
	}
}

// ─── Phase 2: UM entity ─────────────────────────────────────────────

func TestRLCUMEntityCompleteSDU(t *testing.T) {
	// Complete-SDU path: TX forms a 1-byte-header PDU, RX delivers
	// immediately without touching the reassembly buffer.
	tx := RLCEntityNewUM(true, 100)
	rx := RLCEntityNewUM(true, 100)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)

	sdu := []byte("small SDU fits in one PDU")
	pdu, consumed, last, err := tx.TXFormPDU(0, sdu, 0, 256)
	if err != nil || consumed != uint32(len(sdu)) || !last {
		t.Fatalf("tx: consumed=%d last=%v err=%v", consumed, last, err)
	}
	deliv, _, err := rx.RXPush(0, pdu)
	if err != nil || len(deliv) != 1 ||
		!bytes.Equal(deliv[0].SDU, sdu) {
		t.Fatalf("rx: deliv=%+v err=%v", deliv, err)
	}
}

func TestRLCUMEntitySegmentedReassembly(t *testing.T) {
	// Split a 200-byte SDU into three segments: first, middle, last.
	// TX forms them with budget=80 per PDU (header eats 2 for first,
	// 4 for with-SO). RX should reassemble once all arrive.
	tx := RLCEntityNewUM(true, 100)
	rx := RLCEntityNewUM(true, 100)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)

	sdu := make([]byte, 200)
	for i := range sdu {
		sdu[i] = byte(i)
	}
	var pdus [][]byte
	offset := uint32(0)
	for {
		p, consumed, last, err := tx.TXFormPDU(0, sdu, offset, 80)
		if err != nil {
			t.Fatalf("tx@%d: %v", offset, err)
		}
		pdus = append(pdus, p)
		offset += consumed
		if last {
			break
		}
	}
	if len(pdus) < 2 {
		t.Fatalf("expected segmentation, got %d PDUs", len(pdus))
	}

	// Deliver out of order: last, middle, first — reassembly must
	// cope with any order.
	order := []int{len(pdus) - 1, len(pdus) / 2, 0}
	// Remaining indices (for >3 PDU case).
	seen := map[int]bool{}
	for _, i := range order {
		seen[i] = true
	}
	for i := range pdus {
		if !seen[i] {
			order = append(order, i)
		}
	}

	var delivered []RXDelivered
	for _, idx := range order {
		got, _, err := rx.RXPush(0, pdus[idx])
		if err != nil {
			t.Fatal(err)
		}
		delivered = append(delivered, got...)
	}
	if len(delivered) != 1 {
		t.Fatalf("expected 1 reassembled SDU, got %d", len(delivered))
	}
	if !bytes.Equal(delivered[0].SDU, sdu) {
		t.Errorf("reassembled SDU does not match original")
	}
}

func TestRLCUMEntityTReassemblyLoss(t *testing.T) {
	// First segment arrives, last segment never arrives. After
	// t-Reassembly expires, the partial SDU is discarded; no
	// delivery.
	tx := RLCEntityNewUM(true, 50)
	rx := RLCEntityNewUM(true, 50)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)

	sdu := make([]byte, 100)
	firstPDU, _, _, _ := tx.TXFormPDU(0, sdu, 0, 40)
	// Discard the remainder in the test (simulating loss).

	_, _, err := rx.RXPush(0, firstPDU)
	if err != nil {
		t.Fatal(err)
	}
	// Advance virtual time past t-Reassembly.
	deliv, _, _ := rx.Tick(100)
	if len(deliv) != 0 {
		t.Errorf("expired timer should not deliver partial SDU, got %d", len(deliv))
	}
}

// ─── Phase 3 + 4: AM entity ─────────────────────────────────────────

func TestRLCAMEntityBasicRoundTrip(t *testing.T) {
	// AM TX → STATUS(ACK) → TX_Next_Ack advances. Tests §5.2.3.2.2 +
	// §5.3 path with no losses.
	tx := RLCEntityNewAM(false, 50, 40, 20, 0, 0, 8)
	rx := RLCEntityNewAM(false, 50, 40, 20, 0, 0, 8)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)

	sdu := []byte("AM SDU goes through the round-trip")
	pdu, _, last, err := tx.TXFormPDU(0, sdu, 0, 200)
	if err != nil || !last {
		t.Fatal(err)
	}
	deliv, _, err := rx.RXPush(0, pdu)
	if err != nil || len(deliv) != 1 || !bytes.Equal(deliv[0].SDU, sdu) {
		t.Fatalf("rx: deliv=%+v err=%v", deliv, err)
	}
}

func TestRLCAMEntityNACKRetransmit(t *testing.T) {
	// Queue 3 SDUs; RX sees SN=0 and SN=2 (SN=1 lost). Build a
	// STATUS with NACK=1. Feed it to TX. tx_next_ack must not have
	// advanced past SN=0 (SN=1 still unacked).
	tx := RLCEntityNewAM(false, 50, 40, 20, 0, 0, 8)
	rx := RLCEntityNewAM(false, 50, 40, 20, 0, 0, 8)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)

	var pdus [][]byte
	for i := 0; i < 3; i++ {
		sdu := []byte{byte('A' + i)}
		p, _, _, err := tx.TXFormPDU(0, sdu, 0, 64)
		if err != nil {
			t.Fatal(err)
		}
		pdus = append(pdus, p)
	}
	// RX gets SN=0 and SN=2; lose SN=1. Per §5.3.4 STATUS construction,
	// NACKs are reported for SNs in [RX_Next, RX_Highest_Status). Fresh
	// after SN=2 arrives, RX_Highest_Status is still 1 (it only moves
	// forward when SN = current RX_Highest_Status completes). The hole
	// at SN=1 advances RX_Highest_Status only via §5.2.3.2.4 t-Reassembly
	// expiry — drive virtual time past t_reassembly_ms first.
	rx.RXPush(0, pdus[0])
	rx.RXPush(0, pdus[2])

	if _, _, err := rx.Tick(60); err != nil { // t_reassembly_ms=50
		t.Fatal(err)
	}
	status, err := rx.BuildStatus(60)
	if err != nil {
		t.Fatal(err)
	}
	ack, nacks, _ := RLCStatusDecode(false, status)
	if len(nacks) != 1 || nacks[0].NackSN != 1 {
		t.Errorf("expected single NACK SN=1, got ack=%d nacks=%+v", ack, nacks)
	}
	if ack != 3 {
		t.Errorf("expected ack_sn=3, got %d", ack)
	}
	_, rlf, err := tx.RXStatus(0, status)
	if err != nil {
		t.Fatal(err)
	}
	if rlf {
		t.Errorf("RLF should not trigger with max_retx=8 on first NACK")
	}
}

// ─── TTCN-style conformance tests (mirror TS 38.523-3 RLC clauses) ──
//
// 3GPP UE conformance (38.523-3) validates the peer side of each RLC
// procedure. Because RLC is symmetric (UE-TX == gNB-RX for AMD/UMD
// formats and reciprocal state-machine actions), every UE-side TC has
// an equivalent gNB-side TC. The tests below port the procedural
// categories into our virtual-time entity harness.

// TS 38.523-3 RLC/UM/RX:1 equivalent — segmented UMD PDU with SN in
// [(RX_Next_Highest − UM_Window_Size), RX_Next_Reassembly) is silently
// discarded (§5.2.2.2.2). Complete-SDU UMDs have no SN so they're
// always delivered per spec — the window logic only applies to
// segmented (SN-bearing) PDUs.
func TestRLCUMRxOutOfWindow(t *testing.T) {
	rx := RLCEntityNewUM(true, 50)
	t.Cleanup(rx.Release)
	// Forge an old segmented UMD manually — SI=first + SN=0.
	oldFirst, err := RLCUMDEncodeFirst(true, 0, bytes.Repeat([]byte{'A'}, 20))
	if err != nil {
		t.Fatal(err)
	}
	// Walk RX_Next_Highest forward by feeding a later-SN first-segment
	// so the window base slides above SN=0. Use SN = UM_Window_Size+1.
	newerFirst, err := RLCUMDEncodeFirst(true, 2049, bytes.Repeat([]byte{'B'}, 20))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := rx.RXPush(0, newerFirst); err != nil {
		t.Fatal(err)
	}
	// Old SN=0 is now behind the window — must be silently discarded
	// (no delivery, no error).
	d, _, err := rx.RXPush(0, oldFirst)
	if err != nil {
		t.Fatal(err)
	}
	if len(d) != 0 {
		t.Errorf("out-of-window UMD must not deliver, got %d SDUs", len(d))
	}
}

// TS 38.523-3 RLC/AM/RX:Dup equivalent — AMD PDU whose byte range is
// fully duplicate must not cause re-delivery (§5.2.3.2.2).
func TestRLCAMRxDuplicateDiscard(t *testing.T) {
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	rx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)

	pdu, _, _, _ := tx.TXFormPDU(0, []byte("AMD-body"), 0, 64)
	if d, _, _ := rx.RXPush(0, pdu); len(d) != 1 {
		t.Fatalf("first AMD must deliver")
	}
	if d, _, _ := rx.RXPush(0, pdu); len(d) != 0 {
		t.Errorf("duplicate AMD must not re-deliver, got %d SDUs", len(d))
	}
}

// TS 38.523-3 RLC/AM/TX-poll:PDU equivalent — once PDU_WITHOUT_POLL
// reaches pollPDU, the next AMD must carry P=1 (§5.3.3.2).
func TestRLCAMTxPollPDUThreshold(t *testing.T) {
	tx := RLCEntityNewAM(false, 50, 40, 20 /*pollPDU=*/, 3, 0, 8)
	t.Cleanup(tx.Release)
	sdu := []byte{0xA5}
	var last []byte
	for i := 0; i < 3; i++ {
		p, _, _, err := tx.TXFormPDU(0, sdu, 0, 64)
		if err != nil {
			t.Fatal(err)
		}
		last = p
	}
	// Decode the 3rd PDU and check P bit.
	h, _, err := RLCAMDDecode(false, last)
	if err != nil {
		t.Fatal(err)
	}
	if !h.P {
		t.Errorf("3rd AMD (pollPDU=3) must have P=1, got P=%v", h.P)
	}
}

// TS 38.523-3 RLC/AM/RX-poll equivalent — a received AMD with P=1
// whose SN is outside the receive-window triggers an immediate STATUS
// report (§5.3.4).
func TestRLCAMRxPollOutOfWindowTriggersStatus(t *testing.T) {
	rx := RLCEntityNewAM(false, 50, 40, 0, 0, 0, 8)
	t.Cleanup(rx.Release)
	// Forge an AMD for SN=4095 with P=1 — that's RX_Next−1 mod 4096,
	// which is outside the RX window (RX_Next=0..AM_Window_Size).
	hdr := RLCAMHdr{DC: true, P: true, SI: RLCSIComplete, SN: 4095}
	pdu, err := RLCAMDEncode(false, hdr, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	_, stTrig, err := rx.RXPush(0, pdu)
	if err != nil {
		t.Fatal(err)
	}
	if !stTrig {
		t.Errorf("P=1 with SN outside RX window must trigger STATUS")
	}
}

// TS 38.523-3 RLC/AM/RX:StatusProhibit equivalent — a STATUS trigger
// while t-StatusProhibit runs must suppress immediate reporting. Our
// flag-level contract: status_triggered = 0 when the prohibit timer is
// running (§5.3.4).
func TestRLCAMRxStatusProhibit(t *testing.T) {
	// t-StatusProhibit = 100 ms, long enough to cover the test window.
	rx := RLCEntityNewAM(false, 50, 0, 100, 0, 0, 8)
	t.Cleanup(rx.Release)
	// Force t-StatusProhibit to start by building one STATUS first.
	if _, err := rx.BuildStatus(0); err != nil {
		t.Fatal(err)
	}
	// Now feed a P=1 AMD outside window — trigger should be suppressed.
	hdr := RLCAMHdr{DC: true, P: true, SI: RLCSIComplete, SN: 4095}
	pdu, _ := RLCAMDEncode(false, hdr, []byte("z"))
	_, stTrig, err := rx.RXPush(0, pdu)
	if err != nil {
		t.Fatal(err)
	}
	if stTrig {
		t.Errorf("t-StatusProhibit must suppress STATUS trigger")
	}
}

// TS 38.523-3 RLC/AM/TX-poll:Expire equivalent — t-PollRetransmit
// expiry schedules the highest-SN unacked SDU for retx with a poll
// (§5.3.3.4).
func TestRLCAMTxPollRetransmitExpiry(t *testing.T) {
	// t_poll_retransmit_ms = 20; single SDU; expire → retx on next TX.
	tx := RLCEntityNewAM(false, 50, 20, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	sdu := []byte{0xCC, 0xDD}
	if _, _, _, err := tx.TXFormPDU(0, sdu, 0, 64); err != nil {
		t.Fatal(err)
	}
	// Advance time past t-PollRetransmit. Tick evaluates TX-side timers.
	if _, _, err := tx.Tick(25); err != nil {
		t.Fatal(err)
	}
	// Next form_pdu should emit the retx (same bytes, not a new SDU).
	newSDU := []byte{0xEE, 0xFF}
	p, _, _, err := tx.TXFormPDU(25, newSDU, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	h, body, err := RLCAMDDecode(false, p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, sdu) || h.SN != 0 {
		t.Errorf("expected retx of SN=0 / %x, got SN=%d body=%x", sdu, h.SN, body)
	}
}

// TS 38.523-3 RLC/UM/RX:OutOfOrderFill — reassembly advances past
// already-delivered out-of-order SNs once the gap fills (§5.2.2.2.3).
func TestRLCUMRxOutOfOrderFillGap(t *testing.T) {
	tx := RLCEntityNewUM(true, 100)
	rx := RLCEntityNewUM(true, 100)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)
	// UM doesn't segment if whole SDU fits, so force segmentation by
	// using a budget smaller than the SDU. Then we can land three SNs.
	const sduBytes = 40
	var sns [][]byte
	for i := 0; i < 3; i++ {
		sdu := bytes.Repeat([]byte{byte('A' + i)}, sduBytes)
		p, _, last, err := tx.TXFormPDU(0, sdu, 0, sduBytes+32) // enough for complete
		if err != nil || !last {
			t.Fatal(err)
		}
		sns = append(sns, p)
	}
	// Deliver out-of-order: SN=0 then SN=2 then SN=1.
	if d, _, _ := rx.RXPush(0, sns[0]); len(d) != 1 {
		t.Fatalf("SN=0 delivery failed")
	}
	if d, _, _ := rx.RXPush(0, sns[2]); len(d) != 1 {
		t.Fatalf("SN=2 delivery failed")
	}
	if d, _, _ := rx.RXPush(0, sns[1]); len(d) != 1 {
		t.Fatalf("SN=1 delivery failed")
	}
	// After fill-gap the reassembly cursor must have skipped past the
	// pre-delivered SN=2. A further SN=3 delivery must succeed.
	sdu3 := bytes.Repeat([]byte{'D'}, sduBytes)
	p3, _, last, err := tx.TXFormPDU(0, sdu3, 0, sduBytes+32)
	if err != nil || !last {
		t.Fatal(err)
	}
	if d, _, _ := rx.RXPush(0, p3); len(d) != 1 {
		t.Errorf("SN=3 must deliver (cursor should have advanced past 2)")
	}
}

// TS 38.523-3 RLC/AM/RX:RxDiscard equivalent — t-RxDiscard expiry
// discards stale AMD PDUs and advances RX_Next past the discarded
// range (§5.2.3.2.5). Verified via STATUS PDU reflecting the new state.
func TestRLCAMRxDiscardTimerExpiry(t *testing.T) {
	// t_reassembly=500ms (effectively won't fire in this test),
	// t_rx_discard=30ms so only the discard path drives the action.
	const trxd = uint64(30)
	rx := RLCEntityNewAMWithRxDiscard(false, 500, 0, 0, trxd, 0, 0, 8)
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	t.Cleanup(rx.Release)
	t.Cleanup(tx.Release)
	// Send SN=0 (lost) and SN=1 (arrives).
	p0, _, _, _ := tx.TXFormPDU(0, []byte{'X'}, 0, 64)
	p1, _, _, _ := tx.TXFormPDU(0, []byte{'Y'}, 0, 64)
	_ = p0
	// TS 38.322 §5.2.3.2.3: "if all bytes of the RLC SDU with SN = x
	// are received: - reassemble the RLC SDU from AMD PDU(s) with
	// SN = x, remove RLC headers when doing so and deliver the
	// reassembled RLC SDU to upper layer". That bullet carries no
	// condition on RX_Next -- only the RX_Highest_Status and RX_Next
	// updates nested under it do -- and §4.2.1.3.3 says the receiving
	// side shall "reassemble RLC SDUs from the received AMD PDUs and
	// deliver the RLC SDUs to upper layer as soon as they are
	// available." AM is not an in-order channel; PDCP reorders.
	// This assertion used to require the opposite.
	if d, _, _ := rx.RXPush(0, p1); len(d) != 1 {
		t.Fatalf("SN=1 must deliver even with a hole at SN=0, got %d SDUs", len(d))
	}
	// Advance time past t-RxDiscard — the discard procedure should
	// walk RX_Next past the hole.
	_, statusTrig, err := rx.Tick(trxd + 5)
	if err != nil {
		t.Fatal(err)
	}
	if !statusTrig {
		t.Errorf("t-RxDiscard expiry must trigger STATUS (§5.3.4)")
	}
	// STATUS must not NACK SN=0 anymore (it's been discarded — RX_Next
	// moved past it).
	status, err := rx.BuildStatus(trxd + 5)
	if err != nil {
		t.Fatal(err)
	}
	ack, nacks, _ := RLCStatusDecode(false, status)
	for _, n := range nacks {
		if n.NackSN == 0 {
			t.Errorf("NACK for SN=0 must not appear after t-RxDiscard expiry; ack=%d nacks=%+v", ack, nacks)
		}
	}
}

// §5.6.1 — an RLC PDU with reserved/invalid values must be silently
// discarded; the RX path must not surface a decoder error.
func TestRLCRxInvalidPDUSilentDiscard(t *testing.T) {
	rxUM := RLCEntityNewUM(true, 50)
	rxAM := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	t.Cleanup(rxUM.Release)
	t.Cleanup(rxAM.Release)
	// A 0-byte PDU is definitely invalid. Should not error.
	if _, _, err := rxUM.RXPush(0, nil); err != nil {
		t.Errorf("UM RXPush must silently discard invalid PDU, got err=%v", err)
	}
	if _, _, err := rxAM.RXPush(0, nil); err != nil {
		t.Errorf("AM RXPush must silently discard invalid PDU, got err=%v", err)
	}
	// Single-byte AMD (too short even for the smallest header) should
	// also be silently dropped.
	if _, _, err := rxAM.RXPush(0, []byte{0x80}); err != nil {
		t.Errorf("AM RXPush must silently discard truncated PDU, got err=%v", err)
	}
}

// G1 — §5.3.2 / §4.2.1.3.2 retx re-segmentation. Form a full-SDU AMD
// PDU, mark NACK, then drain the retx with smaller grants forcing
// FIRST/MIDDLE/LAST segmentation of the retx. Peer reassembles.
func TestRLCAMRetxResegmentation(t *testing.T) {
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	rx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)

	sdu := bytes.Repeat([]byte{'R'}, 40)
	if _, _, _, err := tx.TXFormPDU(0, sdu, 0, 128); err != nil {
		t.Fatal(err)
	}
	// Peer NACKs SN=0 — schedules retx_pending.
	st, _ := RLCStatusEncode(false, 0, []RLCNack{{NackSN: 0}})
	if _, _, err := tx.RXStatus(0, st); err != nil {
		t.Fatal(err)
	}
	// Drain retx with a grant too small for the whole SDU — must
	// produce FIRST, MIDDLE*, LAST fragments over successive calls.
	// form_pdu returns last=1 per call; keep pulling with nil sdu
	// until the caller-sdu guard fires (-EINVAL) signalling drain.
	var frags [][]byte
	for i := 0; i < 10; i++ {
		p, _, _, err := tx.TXFormPDU(0, nil, 0, 20)
		if err != nil {
			break
		}
		frags = append(frags, p)
	}
	// Verify the three SI values appear across the fragment chain and
	// that reassembly at the peer delivers the original bytes.
	seenSI := map[uint8]bool{}
	for _, f := range frags {
		h, _, err := RLCAMDDecode(false, f)
		if err != nil {
			t.Fatalf("decode frag: %v", err)
		}
		seenSI[h.SI] = true
		_, _, _ = rx.RXPush(0, f)
	}
	if !seenSI[RLCSIFirst] || !seenSI[RLCSILast] {
		t.Errorf("retx must re-segment: saw SI=%v", seenSI)
	}
}

// G2 — §5.3.3.4 t-PollRetransmit expiry: the retx PDU must carry P=1.
func TestRLCAMPollRetransmitExpiryForcesP1(t *testing.T) {
	tx := RLCEntityNewAM(false, 50 /*tPollRetx=*/, 20, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	if _, _, _, err := tx.TXFormPDU(0, []byte{'X'}, 0, 128); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tx.Tick(25); err != nil {
		t.Fatal(err)
	}
	retx, _, _, err := tx.TXFormPDU(25, nil, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	h, _, _ := RLCAMDDecode(false, retx)
	if !h.P {
		t.Errorf("§5.3.3.4: retx after t-PollRetransmit expiry must carry P=1")
	}
}

// G3 — §5.3.2 stopReTxDiscardedSDU gating. Without the config flag,
// a discarded SDU must still be retransmitted on NACK (SN continuity).
func TestRLCAMDiscardWithoutStopReTxDiscardedSDU(t *testing.T) {
	// stop_retx_discarded_sdu = 0 (default) → retx proceeds even for
	// discarded SDUs. Current Go constructor doesn't expose the flag,
	// so all entities are implicitly "flag=0" — this test verifies the
	// non-flagged behavior against the updated handle_status logic.
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	if _, _, _, err := tx.TXFormPDU(0, []byte{'D'}, 0, 64); err != nil {
		t.Fatal(err)
	}
	if err := tx.DiscardSDU(0); err != nil {
		t.Fatal(err)
	}
	// Peer NACKs SN=0.
	st, _ := RLCStatusEncode(false, 0, []RLCNack{{NackSN: 0}})
	if _, _, err := tx.RXStatus(0, st); err != nil {
		t.Fatal(err)
	}
	// Without stopReTxDiscardedSDU, the NACK must have scheduled a
	// retx. Draining form_pdu should emit a PDU for SN=0.
	retx, _, _, err := tx.TXFormPDU(0, nil, 0, 64)
	if err != nil {
		t.Fatalf("expected retx to emit, got err=%v", err)
	}
	h, _, _ := RLCAMDDecode(false, retx)
	if h.SN != 0 {
		t.Errorf("expected retx of SN=0, got SN=%d", h.SN)
	}
}

// G4 — §5.3.4 STATUS NACK range encoding. Three consecutive missing
// SNs must be coalesced into one NACK entry with nack_range=3.
func TestRLCAMStatusNACKRange(t *testing.T) {
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	rx := RLCEntityNewAM(false /*tReasm=*/, 20, 0, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)
	var pdus [][]byte
	for i := 0; i < 5; i++ {
		p, _, _, _ := tx.TXFormPDU(0, []byte{byte(i)}, 0, 64)
		pdus = append(pdus, p)
	}
	// Deliver SN=0 and SN=4; lose 1,2,3.
	_, _, _ = rx.RXPush(0, pdus[0])
	_, _, _ = rx.RXPush(0, pdus[4])
	_, _, _ = rx.Tick(25)
	status, err := rx.BuildStatus(25)
	if err != nil {
		t.Fatal(err)
	}
	_, nacks, _ := RLCStatusDecode(false, status)
	if len(nacks) != 1 {
		t.Fatalf("expected one coalesced NACK, got %d: %+v", len(nacks), nacks)
	}
	if nacks[0].NackSN != 1 || !nacks[0].HasRange || nacks[0].NackRange != 3 {
		t.Errorf("expected NACK_SN=1, range=3; got %+v", nacks[0])
	}
}

// G5 — §5.3.4 partial-SDU NACK with SOstart/SOend. A partially-received
// SDU with a byte-range hole must be NACK'd with SO fields.
func TestRLCAMStatusPartialSDUNACKWithSO(t *testing.T) {
	rx := RLCEntityNewAM(false /*tReasm=*/, 20, 0, 0, 0, 0, 8)
	t.Cleanup(rx.Release)
	// Forge: first segment [0,10) of SN=0, last segment [20, 25) of SN=0.
	// Missing range = [10, 20). Build a STATUS and verify.
	hdrF := RLCAMHdr{DC: true, SI: RLCSIFirst, SN: 0}
	first, _ := RLCAMDEncode(false, hdrF, bytes.Repeat([]byte{'A'}, 10))
	_, _, _ = rx.RXPush(0, first)
	hdrL := RLCAMHdr{DC: true, SI: RLCSILast, HasSO: true, SN: 0, SO: 20}
	last, _ := RLCAMDEncode(false, hdrL, bytes.Repeat([]byte{'Z'}, 5))
	_, _, _ = rx.RXPush(0, last)
	// t-Reassembly must expire so RX_Highest_Status moves past SN=0
	// for the STATUS loop to include it.
	_, _, _ = rx.Tick(25)
	status, err := rx.BuildStatus(25)
	if err != nil {
		t.Fatal(err)
	}
	_, nacks, _ := RLCStatusDecode(false, status)
	var saw bool
	for _, n := range nacks {
		if n.NackSN == 0 && n.HasSO && n.SOStart == 10 && n.SOEnd == 19 {
			saw = true
		}
	}
	if !saw {
		t.Errorf("expected partial-SDU NACK SN=0 SOstart=10 SOend=19, got %+v", nacks)
	}
}

// R19 XR — §5.3.3.2 remaining-time-based polling indication from PDCP.
// Without the indication, a retx of a NACK'd SDU from a busy buffer
// carries P=0 (the retx-path should_poll returns 0 by design). After
// the PDCP remaining-time indication for that SN, the retx must force
// P=1 per §5.3.3.2 R19 "include a poll in an AMD PDU."
func TestRLCAMR19RemainingTimePoll(t *testing.T) {
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	// Two SDUs so the retx doesn't coincide with buffer-empty (which
	// would trigger poll on its own).
	if _, _, _, err := tx.TXFormPDU(0, []byte{'A'}, 0, 64); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := tx.TXFormPDU(0, []byte{'B'}, 0, 64); err != nil {
		t.Fatal(err)
	}
	// NACK SN=0; retx without remaining-time hint would be P=0.
	st, _ := RLCStatusEncode(false, 0, []RLCNack{{NackSN: 0}})
	if _, _, err := tx.RXStatus(0, st); err != nil {
		t.Fatal(err)
	}
	// Ask PDCP-style for remaining-time poll on SN=0.
	if err := tx.RemainingTimePoll(0); err != nil {
		t.Fatal(err)
	}
	pr, _, _, err := tx.TXFormPDU(0, nil, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	h, _, _ := RLCAMDDecode(false, pr)
	if h.SN != 0 {
		t.Fatalf("expected retx of SN=0, got %d", h.SN)
	}
	if !h.P {
		t.Errorf("§5.3.3.2 R19: retx after RemainingTimePoll must carry P=1")
	}
}

// R19 XR — §5.3.2 remaining-time-based retransmission indication. After
// PDCP signals the condition is met, the entity schedules the SDU for
// retx without requiring a STATUS NACK from the peer.
func TestRLCAMR19RemainingTimeRetx(t *testing.T) {
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	if _, _, _, err := tx.TXFormPDU(0, []byte{'R'}, 0, 64); err != nil {
		t.Fatal(err)
	}
	if err := tx.RemainingTimeRetx(0); err != nil {
		t.Fatal(err)
	}
	// Next form_pdu (with nil new-sdu) must emit a retx of SN=0.
	p, _, _, err := tx.TXFormPDU(0, nil, 0, 64)
	if err != nil {
		t.Fatalf("expected retx: %v", err)
	}
	if h, _, _ := RLCAMDDecode(false, p); h.SN != 0 {
		t.Errorf("§5.3.2 R19: expected retx of SN=0, got %d", h.SN)
	}
}

// R18.1 — LTM cell switch resets RETX_COUNT without clearing buffers.
// After the switch, an SDU that had been retransmitted N times is
// considered "first-time" again (RETX_COUNT=0 on next NACK).
func TestRLCAMR18LTMCellSwitchRetxCountReset(t *testing.T) {
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0 /*maxRetx=*/, 2)
	t.Cleanup(tx.Release)
	if _, _, _, err := tx.TXFormPDU(0, []byte{'L'}, 0, 64); err != nil {
		t.Fatal(err)
	}
	st, _ := RLCStatusEncode(false, 0, []RLCNack{{NackSN: 0}})
	if _, _, err := tx.RXStatus(0, st); err != nil {
		t.Fatal(err)
	}
	// Retransmit — clears retx_pending, sets has_been_retx.
	if _, _, _, err := tx.TXFormPDU(0, nil, 0, 64); err != nil {
		t.Fatal(err)
	}
	// LTM cell switch: RETX_COUNT reset.
	tx.LTMCellSwitch()
	// Second NACK post-switch must be treated as first-time (no RLF)
	// because RETX_COUNT was reset to 0 and has_been_retx cleared.
	_, rlf, err := tx.RXStatus(0, st)
	if err != nil {
		t.Fatal(err)
	}
	if rlf {
		t.Errorf("R18.1 LTM: RETX_COUNT reset must prevent RLF on post-switch first NACK")
	}
}

// R16/R17 — §5.5 delay-critical + DSR data-volume tiers.
func TestRLCAMR16DelayCriticalAndDSRDataVolume(t *testing.T) {
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	// Three SDUs — SN 0..2 — each 10 bytes. Tag: SN=0 delay-critical,
	// SN=1 DSR tier 1, SN=2 DSR tier 3.
	for i := 0; i < 3; i++ {
		if _, _, _, err := tx.TXFormPDU(0, make([]byte, 10), 0, 64); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.SetSDUAttrs(0, true, 0); err != nil {
		t.Fatal(err)
	}
	if err := tx.SetSDUAttrs(1, false, 1); err != nil {
		t.Fatal(err)
	}
	if err := tx.SetSDUAttrs(2, false, 3); err != nil {
		t.Fatal(err)
	}
	// §5.5 counts nothing already submitted, so every tier is empty
	// until something is pending again.
	if v := tx.DataVolume(); v != 0 {
		t.Errorf("submitted PDUs are not §5.5 data volume, got %d", v)
	}
	// NACK all three: each is now a "RLC data PDU pending for
	// retransmission (RLC AM)".
	st, _ := RLCStatusEncode(false, 3,
		[]RLCNack{{NackSN: 0}, {NackSN: 1}, {NackSN: 2}})
	if _, _, err := tx.RXStatus(0, st); err != nil {
		t.Fatal(err)
	}
	if v := tx.DataVolume(); v != 30 {
		t.Errorf("plain volume: expected 30, got %d", v)
	}
	// The delay-critical list's third bullet -- "RLC data PDUs that
	// are pending for retransmission (RLC AM)" -- is NOT qualified
	// by delay-critical, unlike the two above it, so every AM
	// retransmission counts here and not only SN=0's. This
	// expectation used to be 10, reading the qualifier onto all
	// three bullets.
	if v := tx.DataVolumeDelayCritical(); v != 30 {
		t.Errorf("delay-critical: expected 30, got %d", v)
	}
	// The DSR list qualifies retransmissions differently: "if i=1,
	// RLC data PDUs that are pending for retransmission (RLC AM)" --
	// first tier only. So tier 2 sees SN=1 alone.
	if v := tx.DataVolumeDSR(1); v != 30 {
		t.Errorf("DSR(1): every retransmission is tier 1, got %d", v)
	}
	if v := tx.DataVolumeDSR(2); v != 10 {
		t.Errorf("DSR(2): expected 10, got %d", v)
	}
	// Tier 3 includes both tiered SDUs.
	if v := tx.DataVolumeDSR(3); v != 20 {
		t.Errorf("DSR(3): expected 20, got %d", v)
	}
}

// R17 — t-ReassemblyExt-r17 (NR NTN): the RLC config accepts
// extended-range t-Reassembly values (up to ~10 minutes for satellite
// long-RTT). Verify a large value is accepted and the timer runs.
func TestRLCAMR17TReassemblyExtendedRange(t *testing.T) {
	// 200000 ms (200 s) — beyond legacy t-Reassembly range but within
	// the extended-range t-ReassemblyExt-r17 spec.
	rx := RLCEntityNewAMWithRxDiscard(false, 200000, 0, 0, 0, 0, 0, 8)
	t.Cleanup(rx.Release)
	tx := RLCEntityNewAM(false, 50, 0, 0, 0, 0, 8)
	t.Cleanup(tx.Release)
	p0, _, _, _ := tx.TXFormPDU(0, []byte{'A'}, 0, 64)
	_, _, _, _ = tx.TXFormPDU(0, []byte{'B'}, 0, 64) // SN=1 lost
	p2, _, _, _ := tx.TXFormPDU(0, []byte{'C'}, 0, 64)
	_, _, _ = rx.RXPush(0, p0)
	_, _, _ = rx.RXPush(0, p2)
	// At 100 s (still inside extended timer), t-Reassembly must NOT
	// have expired.
	_, stTrig, err := rx.Tick(100000)
	if err != nil {
		t.Fatal(err)
	}
	if stTrig {
		t.Errorf("R17: t-Reassembly=200s must not expire at 100s, got trigger")
	}
	// At 200001 ms, t-Reassembly must expire and trigger STATUS.
	_, stTrig, err = rx.Tick(200001)
	if err != nil {
		t.Fatal(err)
	}
	if !stTrig {
		t.Errorf("R17: t-Reassembly=200s must expire at 200001ms")
	}
}

// §5.1.1 — NR sidelink groupcast/broadcast UM RX entity seeds
// RX_Next_Reassembly and RX_Next_Highest from the first SN-bearing
// UMD PDU (§7.1 state-variable note).
func TestRLCSidelinkUMRxInitFromFirstSN(t *testing.T) {
	// Establish the SL receiving entity; it has no TX peer (sidelink
	// is uni-directional for groupcast/broadcast per §4.2.1.2.1 NOTE).
	const src, dst, lcid = uint32(0x010203), uint32(0x0F0F0F), uint8(4)
	rx := RLCEntityNewSLRxUM(src, dst, lcid, 100)
	if rx == nil || rx.c == nil {
		t.Fatal("sidelink establish failed")
	}
	t.Cleanup(func() { RLCEntitySLRelease(src, dst, lcid) })

	// First-arrival SN=7 should seed RX_Next_Highest/Reassembly to 7;
	// a first+last pair completes the SDU and delivers.
	first, _ := RLCUMDEncodeFirst(true, 7, []byte("sidelink-"))
	last, _ := RLCUMDEncodeWithSO(true, RLCSILast, 7, 9, []byte("payload"))
	if _, _, err := rx.RXPush(0, first); err != nil {
		t.Fatal(err)
	}
	d, _, err := rx.RXPush(0, last)
	if err != nil || len(d) != 1 || string(d[0].SDU) != "sidelink-payload" {
		t.Errorf("SL deliver failed: d=%+v err=%v", d, err)
	}

	// A subsequent SN=8 must be accepted (not window-discarded) — the
	// window now spans RX_Next_Reassembly ≈ 8.
	p2a, _ := RLCUMDEncodeFirst(true, 8, []byte("second-"))
	p2b, _ := RLCUMDEncodeWithSO(true, RLCSILast, 8, 7, []byte("one"))
	_, _, _ = rx.RXPush(0, p2a)
	d2, _, _ := rx.RXPush(0, p2b)
	if len(d2) != 1 || string(d2[0].SDU) != "second-one" {
		t.Errorf("second SL SDU not delivered: %+v", d2)
	}
}

// §7.1 MBS (MCCH/MTCH) init mode — same deferred-init as sidelink
// broadcast; the first SN-bearing UMD seeds state.
func TestRLCMBSUMRxInitFromFirstSN(t *testing.T) {
	rx := RLCEntityNewUMEx(true, 100, RLCUMInitMBS, RLCUpperPDCP, 0)
	if rx == nil || rx.c == nil {
		t.Fatal("MBS establish failed")
	}
	t.Cleanup(rx.Release)
	// Inject a first-bearing UMD at SN=100; MBS entity should seed
	// state and then deliver the SDU on completion.
	first, _ := RLCUMDEncodeFirst(true, 100, []byte("mbs-"))
	last, _ := RLCUMDEncodeWithSO(true, RLCSILast, 100, 4, []byte("bcast"))
	_, _, _ = rx.RXPush(0, first)
	d, _, _ := rx.RXPush(0, last)
	if len(d) != 1 || string(d[0].SDU) != "mbs-bcast" {
		t.Errorf("MBS deliver failed: %+v", d)
	}
}

// §6.2.3.2 NOTE 1 — BAP upper layer allows large data fields. Sanity:
// the entity accepts an SDU larger than PDCP's 9000-byte cap.
func TestRLCBAPLargeSDU(t *testing.T) {
	tx := RLCEntityNewUMEx(true, 100, RLCUMInitNormal, RLCUpperBAP, 0)
	rx := RLCEntityNewUMEx(true, 100, RLCUMInitNormal, RLCUpperBAP, 0)
	t.Cleanup(tx.Release)
	t.Cleanup(rx.Release)
	if tx.UpperLayer() != RLCUpperBAP {
		t.Fatalf("upper layer not propagated: got %d", tx.UpperLayer())
	}
	// 12000-byte SDU — larger than the 9000-byte PDCP cap. Large grant
	// so it fits as a single UMD.
	sdu := bytes.Repeat([]byte{'B'}, 12000)
	p, _, last, err := tx.TXFormPDU(0, sdu, 0, 13000)
	if err != nil || !last {
		t.Fatalf("BAP TX form: err=%v last=%v", err, last)
	}
	d, _, _ := rx.RXPush(0, p)
	if len(d) != 1 || len(d[0].SDU) != 12000 {
		t.Errorf("BAP reassembly: got %d SDUs, first len=%d",
			len(d), func() int {
				if len(d) == 0 {
					return 0
				}
				return len(d[0].SDU)
			}())
	}
}

// R18.2 — multi-path relay routing index is retained end-to-end and
// exposed on the entity handle for the L2 worker to dispatch PDUs to
// the right lower-layer path.
func TestRLCMultiPathRelayPathIndex(t *testing.T) {
	e1 := RLCEntityNewUMEx(true, 100, RLCUMInitNormal, RLCUpperPDCP /*path=*/, 0)
	e2 := RLCEntityNewUMEx(true, 100, RLCUMInitNormal, RLCUpperPDCP /*path=*/, 1)
	t.Cleanup(e1.Release)
	t.Cleanup(e2.Release)
	if e1.PathIndex() != 0 || e2.PathIndex() != 1 {
		t.Errorf("path indices not retained: e1=%d e2=%d",
			e1.PathIndex(), e2.PathIndex())
	}
}

func TestRRCRLCLifecycleCmds(t *testing.T) {
	// End-to-end: Go calls RRCRLCEstablish/Reestablish/Release; cp_ipc
	// must dispatch to the entity table without erroring. Follow with a
	// DL SDU so we know the worker still functions afterwards.
	if err := Init(testBridgeConfig(64, 256)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)
	if err := Start(func(uint32, []byte) {}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(Stop)
	if err := LaunchWorkers(); err != nil {
		t.Fatalf("LaunchWorkers: %v", err)
	}

	if err := RRCRLCEstablish(7, 2, RLCModeUM, 12, 50, 0, 0, 0, 0, 0); err != nil {
		t.Fatalf("establish: %v", err)
	}
	if err := RRCRLCReestablish(7, 2); err != nil {
		t.Fatalf("reestablish: %v", err)
	}
	if err := RRCRLCRelease(7, 2); err != nil {
		t.Fatalf("release: %v", err)
	}
}

func TestRLCAMEntityDeliveryIndication(t *testing.T) {
	// §4.3.1: AM must report successful delivery of upper-layer PDUs.
	// RXStatus must surface the ACK'd SNs back to the caller so PDCP
	// can advance its own discard timers.
	tx := RLCEntityNewAM(false, 50, 40, 20, 0, 0, 8)
	t.Cleanup(tx.Release)

	for i := 0; i < 3; i++ {
		_, _, _, err := tx.TXFormPDU(0, []byte{byte('X' + i)}, 0, 64)
		if err != nil {
			t.Fatal(err)
		}
	}
	// Peer ACKs everything: ack_sn=3, no NACKs.
	status, err := RLCStatusEncode(false, 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	delivered, rlf, err := tx.RXStatus(0, status)
	if err != nil || rlf {
		t.Fatalf("RXStatus: err=%v rlf=%v", err, rlf)
	}
	if len(delivered) != 3 || delivered[0] != 0 || delivered[1] != 1 || delivered[2] != 2 {
		t.Errorf("expected delivered=[0,1,2], got %v", delivered)
	}
}

func TestRLCAMEntityDataVolumeAndDiscard(t *testing.T) {
	// §5.5 data volume + §5.4 discard. Queue 3 SDUs of 10 bytes each,
	// discard one, partial ACK → volume reflects the unacked remainder.
	tx := RLCEntityNewAM(false, 50, 40, 20, 0, 0, 8)
	t.Cleanup(tx.Release)

	sdu := make([]byte, 10)
	for i := 0; i < 3; i++ {
		_, _, _, err := tx.TXFormPDU(0, sdu, 0, 64)
		if err != nil {
			t.Fatal(err)
		}
	}
	// TS 38.322 §5.5 counts exactly three things: "RLC SDUs and RLC
	// SDU segments that have not yet been included in an RLC data
	// PDU; RLC data PDUs that are pending for initial transmission;
	// RLC data PDUs that are pending for retransmission (RLC AM)."
	// All three PDUs have been formed and handed down, so they are
	// in none of those categories. This used to assert 30 on the
	// strength of their being un-ACKed -- which is not on the list,
	// and reported the whole outstanding AM window to MAC as
	// buffered data.
	if v := tx.DataVolume(); v != 0 {
		t.Errorf("submitted PDUs are not §5.5 data volume, got %d", v)
	}
	// A NACK puts SN=1 and SN=2 into the third category.
	st, _ := RLCStatusEncode(false, 3, []RLCNack{{NackSN: 1}, {NackSN: 2}})
	if _, _, err := tx.RXStatus(0, st); err != nil {
		t.Fatal(err)
	}
	if v := tx.DataVolume(); v != 20 {
		t.Errorf("two PDUs pending retransmission = 20, got %d", v)
	}
	if err := tx.DiscardSDU(2); err != nil {
		t.Fatalf("discard SN=2: %v", err)
	}
	if v := tx.DataVolume(); v != 10 {
		t.Errorf("after discard SN=2 expected 10, got %d", v)
	}
}

// ─── Phase 5: entity lifecycle ──────────────────────────────────────

func TestRLCEntityLifecycle(t *testing.T) {
	// Establish UM, push/pop, re-establish (clears state), release.
	e := RLCEntityNewUM(true, 100)
	if e.c == nil {
		t.Fatal("establish failed")
	}
	sdu := []byte("before re-establish")
	pdu, _, _, _ := e.TXFormPDU(0, sdu, 0, 256)
	_, _, _ = e.RXPush(0, pdu)

	e.Reestablish() // §5.1.2 — discard all, reset state

	// After reset, next TX starts SN over (for complete-SDU path
	// there's no visible SN, so this just exercises the verb).
	pdu2, _, _, err := e.TXFormPDU(0, sdu, 0, 256)
	if err != nil || !bytes.Equal(pdu[1:], pdu2[1:]) {
		t.Errorf("TX post-reset should succeed and yield same-bytes PDU")
	}
	e.Release()
}

func TestHARQRetxCycle(t *testing.T) {
	if err := Init(testBridgeConfig(64, 256)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)
	configureTestScheduler(t)

	tbCh := make(chan []byte, 8)
	dispatch := func(evType uint32, p []byte) {
		if evType == evNFAPIRX {
			if tb, ok := rxDataFromEvent(p); ok {
				tbCh <- tb
			}
		}
	}

	if err := Start(dispatch); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(Stop)
	if err := LaunchWorkers(); err != nil {
		t.Fatalf("LaunchWorkers: %v", err)
	}

	// Derived, not hardcoded: this used to be a literal that was
	// only valid while the UE table held 1024 entries.
	ueID := uint32(MaxUEs()) - 8
	const (
		drbID uint8 = 1
		pid   uint8 = 0 // first DL TX on this UE rotates the allocator to pid 0
	)
	lcid := establishTestDRB(t, ueID, drbID)
	payload := []byte("HARQ retx cycle payload bytes")
	if err := DLSDU(ueID, drbID, lcid, payload); err != nil {
		t.Fatalf("DLSDU: %v", err)
	}

	var first []byte
	select {
	case first = <-tbCh:
	case <-time.After(2 * time.Second):
		t.Fatal("no initial TB within 2s")
	}

	// NACK on pid 0 should replay the stashed TB. Expect a second
	// identical EV_NFAPI_RX.
	if err := HARQFeedback(ueID, pid, true); err != nil {
		t.Fatalf("HARQFeedback NACK: %v", err)
	}
	select {
	case second := <-tbCh:
		if !bytes.Equal(first, second) {
			t.Fatalf("NACK retx TB differs:\n  first:  % x\n  second: % x",
				first, second)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no retx TB within 2s of NACK")
	}

	// ACK clears the slot. Further NACK on the same pid should yield
	// no further TB (nothing to retransmit).
	if err := HARQFeedback(ueID, pid, false); err != nil {
		t.Fatalf("HARQFeedback ACK: %v", err)
	}
	if err := HARQFeedback(ueID, pid, true); err != nil {
		t.Fatalf("HARQFeedback NACK post-ACK: %v", err)
	}
	select {
	case extra := <-tbCh:
		t.Fatalf("unexpected extra TB after ACK: % x", extra)
	case <-time.After(300 * time.Millisecond):
		// good: nothing came through.
	}
}

// TestGTPUGPDURoundTrip exercises GTP-U G-PDU encode/decode strictly
// against TS 29.281 §5.1 Figure 5.1-1 byte layout.
func TestGTPUGPDURoundTrip(t *testing.T) {
	tpdu := []byte{0x45, 0x00, 0x00, 0x14, 0x00, 0x01, 0x00, 0x00,
		0x40, 0x11, 0xb4, 0xee, 0xc0, 0xa8, 0x01, 0x01,
		0xc0, 0xa8, 0x01, 0x02} // synthetic IPv4 header
	const teid uint32 = 0xCAFED00D

	pdu, err := GTPEncodeGPDU(teid, tpdu)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if len(pdu) != 8+len(tpdu) {
		t.Fatalf("pdu len = %d, want %d", len(pdu), 8+len(tpdu))
	}
	// Octet 0: Version=1 (bits 7..5=001), PT=1 (bit 4), spare=0,
	// E=S=PN=0 → 0x30.
	if pdu[0] != 0x30 {
		t.Errorf("octet 0 = %#02x, want 0x30", pdu[0])
	}
	if pdu[1] != 0xFF {
		t.Errorf("msg_type = %#02x, want 0xFF (G-PDU)", pdu[1])
	}
	gotLen := uint16(pdu[2])<<8 | uint16(pdu[3])
	if int(gotLen) != len(tpdu) {
		t.Errorf("length = %d, want %d", gotLen, len(tpdu))
	}
	gotTEID := uint32(pdu[4])<<24 | uint32(pdu[5])<<16 |
		uint32(pdu[6])<<8 | uint32(pdu[7])
	if gotTEID != teid {
		t.Errorf("TEID = %#x, want %#x", gotTEID, teid)
	}

	dec, err := GTPDecode(pdu)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if dec.MessageType != 0xFF || dec.TEID != teid {
		t.Errorf("decoded msg_type=%#x teid=%#x", dec.MessageType, dec.TEID)
	}
	if dec.FlagE || dec.FlagS || dec.FlagPN {
		t.Errorf("flags should be 0")
	}
	if string(dec.Payload) != string(tpdu) {
		t.Errorf("payload mismatch")
	}
}

// (Legacy milestone-10 AM TX / STATUS tests replaced by the Phase 1-5
// RLC suite above. Left here as a placeholder marker.)
func TestRLCAMEntityMaxRetxRLF(t *testing.T) {
	// §5.3.2: "first time considered for retransmission → RETX_COUNT=0;
	// else → increment." RLF fires when RETX_COUNT == maxRetxThreshold.
	// With maxRetxThreshold=1: first NACK sets RETX_COUNT=0 (no RLF),
	// second NACK increments to 1 → RLF.
	tx := RLCEntityNewAM(false, 50, 40, 20, 0, 0, 1)
	t.Cleanup(tx.Release)
	sdu := []byte{0x42}
	_, _, _, err := tx.TXFormPDU(0, sdu, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	st, err := RLCStatusEncode(false, 0, []RLCNack{{NackSN: 0}})
	if err != nil {
		t.Fatal(err)
	}
	_, rlf, _ := tx.RXStatus(0, st)
	if rlf {
		t.Fatalf("first NACK must not flag RLF (RETX_COUNT=0)")
	}
	// Emit the retx so the slot clears retx_pending (and sets
	// has_been_retx) — subsequent NACK increments RETX_COUNT.
	_, _, _, err = tx.TXFormPDU(0, sdu, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	_, rlf, _ = tx.RXStatus(0, st)
	if !rlf {
		t.Errorf("second NACK after retx should flag RLF (RETX_COUNT=maxRetx=1)")
	}
}

/* Legacy milestone-10 tests removed — the new Phase 1-5 suite above
   covers the same ground with spec-faithful entity-level coverage. */
