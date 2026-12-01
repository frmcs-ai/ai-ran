// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ni

import (
	"encoding/binary"
	"testing"
	"time"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	nigen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-ni"
	"github.com/mmt/mmt-studio-gnb/internal/e2sm/countertext"
)

// buildHeaderForTest mirrors the DU-side encoder shape (cross-
// package internal-tree imports aren't allowed, so we rebuild the
// same wire form locally — same convention as the KPM interop test).
func buildHeaderForTest(t *testing.T, duID uint64, at time.Time) []byte {
	t.Helper()
	ts := make(nigen.NITimeStamp, 8)
	binary.BigEndian.PutUint64(ts, uint64(at.UnixMilli()))
	h := &nigen.E2SMNIIndicationHeader{
		Present: nigen.E2SMNIIndicationHeaderPresentIndicationHeaderFormat1,
		IndicationHeaderFormat1: &nigen.E2SMNIIndicationHeaderFormat1{
			InterfaceType: nigen.NIType_F1,
			InterfaceID: nigen.NIIdentifier{
				Present: nigen.NIIdentifierPresentGlobalGNBDUID,
				GlobalGNBDUID: &nigen.GlobalGNBDUID{
					GlobalNgRANID: nigen.GlobalNgRANID{
						Present: nigen.GlobalNGRANNodeIDPresentGNB,
						GNB: &nigen.GlobalgNBID{
							PlmnId: nigen.PLMNIdentity{0x00, 0xF1, 0x10},
							GnbId: nigen.GNBIDChoice{
								Present: nigen.GNBIDChoicePresentGnbID,
								GnbID: &runtime.BitString{
									Bytes:     []byte{0xAA, 0xBB, 0xCC},
									BitLength: 22,
								},
							},
						},
					},
					GNBDUID: nigen.GNBDUID(duID),
				},
			},
			InterfaceDirection: nigen.NIDirection_Both,
			Timestamp:          &ts,
		},
	}
	enc, err := h.MarshalAPER()
	if err != nil {
		t.Fatalf("encode header: %v", err)
	}
	return enc
}

func buildMessageForTest(t *testing.T, counters map[string]uint64) []byte {
	t.Helper()
	m := &nigen.E2SMNIIndicationMessage{
		Present: nigen.E2SMNIIndicationMessagePresentIndicationMessageFormat1,
		IndicationMessageFormat1: &nigen.E2SMNIIndicationMessageFormat1{
			InterfaceMessage: nigen.NIMessage(countertext.Encode(counters)),
		},
	}
	enc, err := m.MarshalAPER()
	if err != nil {
		t.Fatalf("encode message: %v", err)
	}
	return enc
}

func TestNIDecodeTypedEvent(t *testing.T) {
	at := time.Now().Truncate(time.Millisecond)
	header := buildHeaderForTest(t, 42, at)
	message := buildMessageForTest(t, map[string]uint64{
		"f1ap.tx.setup":    3,
		"f1ap.rx.dlrrc":    128,
		"sctp.retransmits": 1,
	})

	e, ok := Decode(header, message)
	if !ok || !e.Decoded {
		t.Fatalf("Decode failed (ok=%v decoded=%v)", ok, e.Decoded)
	}
	if e.InterfaceType != "f1" {
		t.Errorf("InterfaceType=%q, want f1", e.InterfaceType)
	}
	if e.Direction != "both" {
		t.Errorf("Direction=%q, want both", e.Direction)
	}
	if e.GNBDUID != 42 {
		t.Errorf("GNBDUID=%d, want 42", e.GNBDUID)
	}
	if !e.Timestamp.Equal(at) {
		t.Errorf("Timestamp=%v, want %v", e.Timestamp, at)
	}
	if len(e.Counters) != 3 || e.Counters["f1ap.rx.dlrrc"] != 128 {
		t.Errorf("Counters=%v", e.Counters)
	}

	// Malformed header keeps raw bytes, Decoded=false.
	bad, ok := Decode([]byte{0xFF, 0x00}, message)
	if ok || bad.Decoded {
		t.Error("Decode of garbage header must fail")
	}
	if len(bad.Header) != 2 {
		t.Error("raw header must be preserved on failure")
	}
}
