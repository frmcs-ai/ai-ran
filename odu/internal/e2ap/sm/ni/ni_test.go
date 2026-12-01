// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ni

import (
	"testing"
	"time"

	nigen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-ni"
	"github.com/mmt/mmt-studio-gnb/internal/e2sm/countertext"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e2ap"
)

type fakeCounters map[string]uint64

func (f fakeCounters) InterfaceCounters() map[string]uint64 { return f }

// TestProduceEmitsDecodableAPER — the indicator's output round-trips
// through the generated E2SM-NI codec.
func TestProduceEmitsDecodableAPER(t *testing.T) {
	src := fakeCounters{"f1ap.tx.setup": 3, "f1ap.rx.dlrrc": 128}
	ind := New(src, time.Second, Identity{
		PLMN:     [3]byte{0x00, 0xF1, 0x10},
		GNBID:    0x2ABCDE & 0x3FFFFF,
		GNBIDLen: 22,
		GNBDUID:  42,
	})

	header, message, sn, err := ind.Produce(nil, e2ap.SubscribedAction{})
	if err != nil {
		t.Fatalf("Produce: %v", err)
	}
	if sn != 1 {
		t.Errorf("sn=%d, want 1", sn)
	}

	var h nigen.E2SMNIIndicationHeader
	if err := h.UnmarshalAPER(header); err != nil {
		t.Fatalf("header decode: %v", err)
	}
	f1 := h.IndicationHeaderFormat1
	if f1 == nil || f1.InterfaceType != nigen.NIType_F1 {
		t.Fatalf("header format1=%+v", f1)
	}
	if f1.InterfaceID.GlobalGNBDUID == nil ||
		uint64(f1.InterfaceID.GlobalGNBDUID.GNBDUID) != 42 {
		t.Errorf("GNBDUID missing/wrong: %+v", f1.InterfaceID)
	}

	var m nigen.E2SMNIIndicationMessage
	if err := m.UnmarshalAPER(message); err != nil {
		t.Fatalf("message decode: %v", err)
	}
	got := countertext.Decode(m.IndicationMessageFormat1.InterfaceMessage)
	if got["f1ap.rx.dlrrc"] != 128 || got["f1ap.tx.setup"] != 3 {
		t.Errorf("counters=%v", got)
	}
}
