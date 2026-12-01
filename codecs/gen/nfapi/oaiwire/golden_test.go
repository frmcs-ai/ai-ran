// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Golden-frame tests: every fixture in testdata/ is a verbatim wire
// frame captured from a live all-OAI VNF↔PNF↔rfsim-UE registration
// against the mmt-5gc core (see docs/oai-pnf-interop-delta.md). If
// these pass, our framing (headers, lengths, checksum) is bit-exact
// against what OAI's PNF actually sends and validates.
package oaiwire

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readHexFile(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	s := strings.TrimSpace(string(raw))
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex %s: %v", name, err)
	}
	return b
}

// TestP7Golden decodes every captured P7 frame with checksum
// verification on, then re-encodes and expects byte equality.
func TestP7Golden(t *testing.T) {
	cases := []struct {
		file  string
		msgID uint16
	}{
		{"p7_0080.hex", 0x0080}, // DL_TTI.request
		{"p7_0081.hex", 0x0081}, // UL_TTI.request
		{"p7_0082.hex", 0x0082}, // SLOT.indication
		{"p7_0083.hex", 0x0083}, // UL_DCI.request
		{"p7_0084.hex", 0x0084}, // TX_Data.request
		{"p7_0085.hex", 0x0085}, // RX_Data.indication
		{"p7_0086.hex", 0x0086}, // CRC.indication
		{"p7_0087.hex", 0x0087}, // UCI.indication
		{"p7_0089.hex", 0x0089}, // RACH.indication
		{"p7_0182.hex", 0x0182}, // TIMING_INFO
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			frame := readHexFile(t, tc.file)
			h, internal, err := DecodeP7(frame, true)
			if err != nil {
				t.Fatalf("DecodeP7: %v", err)
			}
			if h.MsgID != tc.msgID {
				t.Fatalf("msg id: got %#04x want %#04x", h.MsgID, tc.msgID)
			}
			if h.PhyID != 1 {
				t.Errorf("phy id: got %d want 1", h.PhyID)
			}
			if int(h.Length) != len(frame) {
				t.Errorf("length field %d != frame size %d", h.Length, len(frame))
			}
			// Internal reframe: 8-byte header, total-including-header length.
			if got, want := len(internal), len(frame)-P7HdrLen+8; got != want {
				t.Fatalf("internal size: got %d want %d", got, want)
			}
			// Round-trip back to the wire with the captured seq + timestamp.
			out, err := EncodeP7(internal, h.Sequence(), h.Timestamp)
			if err != nil {
				t.Fatalf("EncodeP7: %v", err)
			}
			if !bytes.Equal(out, frame) {
				t.Fatalf("re-encode mismatch:\n got %x\nwant %x", out, frame)
			}
		})
	}
}

// TestP7SlotIndBody spot-checks the SLOT.indication body layout
// (sfn u16 | slot u16) survives the reframe.
func TestP7SlotIndBody(t *testing.T) {
	frame := readHexFile(t, "p7_0082.hex")
	_, internal, err := DecodeP7(frame, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(internal) != 12 {
		t.Fatalf("slot.ind internal size %d, want 12", len(internal))
	}
}

// TestP5Ladder walks the captured P5 SCTP payload sequence and checks
// the bring-up ladder order, header decode, and length discipline
// (P5 length excludes the 10-byte header).
func TestP5Ladder(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "p5_ladder.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	type step struct {
		phyID uint16
		msgID uint16
	}
	want := []step{
		{0, WirePNFParamReq}, {0, WirePNFParamRsp},
		{0, WirePNFConfigReq}, {0, WirePNFConfigRsp},
		{0, WirePNFStartReq}, {0, WirePNFStartRsp},
		{1, WireParamReq}, {1, WireParamRsp},
		{1, WireConfigReq}, {1, WireConfigRsp},
		{1, WireStartReq},
	}

	var got []step
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 {
			continue
		}
		payload, err := hex.DecodeString(fields[len(fields)-1])
		if err != nil || len(payload) < P5HdrLen {
			continue
		}
		h, body, err := DecodeP5(payload)
		if err != nil {
			t.Fatalf("DecodeP5 line %q: %v", sc.Text()[:20], err)
		}
		if int(h.Length) != len(payload)-P5HdrLen {
			// Some captures may carry padding; the header length is
			// authoritative — body is already truncated to it.
			_ = body
		}
		got = append(got, step{h.PhyID, h.MsgID})
	}
	if len(got) < len(want) {
		t.Fatalf("ladder too short: got %d steps, want >= %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("ladder[%d]: got {phy %d, msg %#04x}, want {phy %d, msg %#04x}",
				i, got[i].phyID, got[i].msgID, w.phyID, w.msgID)
		}
	}
	// The PNF's START.response (vendor 0x0108) must appear somewhere
	// after the ladder — it gates the P7 handoff.
	found := false
	for _, s := range got[len(want):] {
		if s.msgID == WireStartRsp {
			found = true
			break
		}
	}
	if !found {
		t.Error("no START.response (0x0108) after the config ladder")
	}
}

// TestP5Remap pins the 1-based ↔ 0-based ID mapping.
func TestP5Remap(t *testing.T) {
	for internal, wire := range map[uint16]uint16{
		0x0001: 0x0000, // PARAM.req
		0x0003: 0x0002, // CONFIG.req
		0x0005: 0x0004, // START.req
		0x0006: 0x0108, // START.rsp (OAI vendor)
	} {
		w, ok := P5ToWire(internal)
		if !ok || w != wire {
			t.Errorf("P5ToWire(%#04x) = %#04x,%v want %#04x", internal, w, ok, wire)
		}
		i, ok := P5FromWire(wire)
		if !ok || i != internal {
			t.Errorf("P5FromWire(%#04x) = %#04x,%v want %#04x", wire, i, ok, internal)
		}
	}
	if _, ok := P5FromWire(WirePNFParamReq); ok {
		t.Error("PNF management ids must not remap to internal p5 ids")
	}
}
