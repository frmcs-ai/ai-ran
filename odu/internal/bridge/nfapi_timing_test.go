// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import (
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/codecs/gen/nfapi/p7"
)

// TestNFAPITimingWindowEnforced — the internal PHY's slot clock
// starts at (SFN 0, slot 0) on the first P7 slot message, so a
// DL_TTI.req targeting SFN 500 is far beyond the §3.4.1 scheduling
// depth (early) and one targeting SFN 1000 resolves behind the
// clock (late). Both must be discarded and counted.
func TestNFAPITimingWindowEnforced(t *testing.T) {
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

	// Anchor the internal PHY clock: a valid same-slot request.
	anchor := p7.DLTTIReq{SFN: 0, Slot: 0}
	if err := NFAPITX(anchor.Encode(1)); err != nil {
		t.Fatal(err)
	}
	// Early: ~10000 slots ahead of the clock.
	early := p7.DLTTIReq{SFN: 500, Slot: 0}
	if err := NFAPITX(early.Encode(1)); err != nil {
		t.Fatal(err)
	}
	// Late: SFN 1000 is closer backwards across the wrap.
	late := p7.DLTTIReq{SFN: 1000, Slot: 0}
	if err := NFAPITX(late.Encode(1)); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	var nEarly, nLate uint64
	for time.Now().Before(deadline) {
		nEarly = NFAPITimingEarly()
		nLate = NFAPITimingLate()
		if nEarly >= 1 && nLate >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if nEarly < 1 {
		t.Errorf("timing-early counter = %d, want ≥1", nEarly)
	}
	if nLate < 1 {
		t.Errorf("timing-late counter = %d, want ≥1", nLate)
	}
}

// TestNFAPIBadNUERejected — nUe > nPDUs is a §3.4.2 consistency
// violation; the message is discarded and counted.
func TestNFAPIBadNUERejected(t *testing.T) {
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

	// DL_TTI.request as emitted: SFN, Slot, nPDUs u8, nGroup u8, PDUs.
	// Five UE groups over zero PDUs address nothing: discarded, counted.
	bad := []byte{0, 0, 0, 0, 0, 5}
	if err := NFAPITX(scfFrame(1, p7.MsgIDDLTTIReq, bad)); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	var n uint64
	for time.Now().Before(deadline) {
		if n = NFAPIBadNUE(); n >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n < 1 {
		t.Errorf("bad-nUe counter = %d, want ≥1", n)
	}
}
