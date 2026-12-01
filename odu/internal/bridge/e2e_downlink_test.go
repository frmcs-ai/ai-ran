// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// F1 downlink delivery through the C data path: DL RRC on an SRB and
// BCCH Other-SI on its configured periodic window.

package bridge

import (
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
)

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestE2EDownlinkDelivery(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e test skipped in -short")
	}
	if err := Init(testBridgeConfig(256, 1024)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)
	configureTestScheduler(t)
	cfg, err := loadTestDeployment()
	if err != nil {
		t.Fatalf("load cell: %v", err)
	}
	resolved, err := cell.Resolve(cfg)
	if err != nil {
		t.Fatalf("resolve cell: %v", err)
	}
	if err := CellRadio(uint32(resolved.PhysCellID), resolved); err != nil {
		t.Fatalf("CellRadio: %v", err)
	}
	if err := Start(func(uint32, []byte) {}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(Stop)
	if err := LaunchWorkers(); err != nil {
		t.Fatalf("LaunchWorkers: %v", err)
	}

	const ue = 700

	// DL RRC on SRB1: the container must come out as a DL TB
	// (counted as an SRB TB by the slot scheduler).
	establishTestUE(t, ue)
	_ = CQIReport(ue, 12)
	rrc := []byte("rrc-setup-container-bytes")
	if err := DLRRCMessage(ue, 1, rrc); err != nil {
		t.Fatalf("DLRRCMessage: %v", err)
	}
	waitFor(t, 3*time.Second, func() bool {
		return DataPathStats().DLSRBTx >= 1
	}, "DL SRB TB emission")

	// SI broadcast: a payload or enable without the exact SIB1 schedule
	// is rejected. Then store schedule+payload while disabled, followed
	// by enable, matching production ordering.
	if err := SIBroadcast(2, true, []byte("sib2-content"), nil); err == nil {
		t.Fatal("SIBroadcast accepted Other SI without a schedule")
	}
	badSchedule := SISchedule{
		PeriodicityRF: 1, WindowPosition: 1,
		WindowLengthSlots: 5, SlotsPerFrame: uint16(resolved.SlotsPerFrame),
	}
	if err := SIBroadcast(2, false, []byte("sib2-content"), &badSchedule); err == nil {
		t.Fatal("SIBroadcast accepted an ASN enum index as physical periodicity")
	}
	schedule := SISchedule{
		PeriodicityRF: 8, WindowPosition: 1,
		WindowLengthSlots: 5, SlotsPerFrame: uint16(resolved.SlotsPerFrame),
	}
	if err := SIBroadcast(2, false, []byte("sib2-content"), &schedule); err != nil {
		t.Fatalf("SIBroadcast store: %v", err)
	}
	if err := SIBroadcast(2, true, nil, &schedule); err != nil {
		t.Fatalf("SIBroadcast enable: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return DataPathStats().BCCHTx >= 1
	}, "BCCH SI emission on the periodic window")

	// Disable stops further broadcasts (allow one in-flight window).
	if err := SIBroadcast(2, false, nil, nil); err != nil {
		t.Fatalf("SIBroadcast disable: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	after := DataPathStats().BCCHTx
	time.Sleep(400 * time.Millisecond)
	if got := DataPathStats().BCCHTx; got > after+1 {
		t.Errorf("SI still broadcasting after disable: %d → %d", after, got)
	}

	if err := UEContextRelease(ue); err != nil {
		t.Errorf("UEContextRelease: %v", err)
	}
}
