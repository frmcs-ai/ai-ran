// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

import (
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func TestRRCSetupSummaryReportsSelectionWithoutNAS(t *testing.T) {
	pdu := &rrcgen.RRCSetupComplete{RrcTransactionIdentifier: 0, CriticalExtensions: rrcgen.RRCSetupCompleteCriticalExtensions{Present: rrcgen.RRCSetupCompleteCriticalExtensionsPresentRrcSetupComplete, RrcSetupComplete: &rrcgen.RRCSetupCompleteIEs{SelectedPLMNIdentity: 2, DedicatedNASMessage: []byte("SECRET")}}}
	got := setupCompleteLogSummary(pdu)
	for _, want := range []string{"rrc_transaction_id=0", "selected_plmn_index=2", "nas_bytes=6"} {
		if !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
	if strings.Contains(got, "SECRET") {
		t.Fatal("NAS leaked")
	}
}

func TestUEModuleLogCarriesHierarchyAndF1Identifier(t *testing.T) {
	ring, err := logpkg.NewRing(4)
	if err != nil {
		t.Fatal(err)
	}
	log := logpkg.New(logpkg.Config{
		Service: "test-cu-cp", Level: "DEBUG", Format: "json", Out: io.Discard,
		ExtraHandlers: []slog.Handler{ring.Handler()},
	})
	layer := &StandardLayer{log: log}
	layer.ueModuleLog("dcch", 73).Debugf("message")
	entries := ring.Tail(1, time.Time{})
	if len(entries) != 1 {
		t.Fatalf("entries=%d", len(entries))
	}
	entry := entries[0]
	if entry.Layer != "rrc" || entry.Module != "rrc.dcch" || entry.CUUEF1APID != "73" {
		t.Fatalf("unexpected RRC context: %+v", entry)
	}
}

func TestUELogIdentityIsCopiedIsolatedAndReleased(t *testing.T) {
	ring, _ := logpkg.NewRing(16)
	log := logpkg.New(logpkg.Config{Service: "cu", Level: "DEBUG", Format: "json", Out: io.Discard, ExtraHandlers: []slog.Handler{ring.Handler()}})
	layer := &StandardLayer{log: log}
	rnti := uint16(0x4601)
	layer.SetUELogIdentity(0, 0, &rnti)
	rnti = 0x7777
	layer.SetUELogIdentity(2, 9, nil)
	layer.ueModuleLog("pdcp", 0).Infof("first")
	layer.ueModuleLog("dcch", 2).Infof("second")
	entries := ring.Tail(2, time.Time{})
	if entries[1].RNTI != "0x4601" || entries[1].CUUEF1APID != "0" || entries[1].DUUEF1APID != "0" || entries[1].Module != "pdcp.srb" || entries[1].Layer != "pdcp" {
		t.Fatalf("wrong copied identity: %+v", entries[1])
	}
	if entries[0].RNTI != "" || entries[0].CUUEF1APID != "2" || entries[0].DUUEF1APID != "9" {
		t.Fatalf("identity crossed UEs: %+v", entries[0])
	}
	layer.Release(0)
	layer.ueModuleLog("dcch", 0).Infof("after-release")
	entry := ring.Tail(1, time.Time{})[0]
	if entry.RNTI != "" || entry.DUUEF1APID != "" {
		t.Fatalf("release retained identity: %+v", entry)
	}
	// The dedicated identity lock must remain race-free during interleaved
	// F1 observation, emission and teardown (run this test with -race).
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 30; n++ {
				layer.SetUELogIdentity(3, 4, &rnti)
				layer.ueModuleLog("dcch", 3).Debugf("concurrent")
				layer.Release(3)
			}
		}()
	}
	wg.Wait()
}
