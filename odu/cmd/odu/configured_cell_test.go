// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func TestSMORadioUnitConversionsAreExplicit(t *testing.T) {
	for _, tc := range []struct {
		in   uint16
		want uint8
	}{{15, 0}, {30, 1}, {60, 2}, {120, 3}, {240, 4}} {
		got, err := subcarrierSpacingEnum(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("SCS %d kHz -> (%d,%v), want enum %d", tc.in, got, err, tc.want)
		}
	}
	if _, err := subcarrierSpacingEnum(1); err == nil {
		t.Fatal("accepted an enum-looking value as kHz")
	}
	for _, tc := range []struct {
		in   uint8
		want uint8
	}{{5, 0}, {10, 1}, {20, 2}, {40, 3}, {80, 4}, {160, 5}} {
		got, err := ssbPeriodicityEnum(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("SSB period %d ms -> (%d,%v), want enum %d", tc.in, got, err, tc.want)
		}
	}
}

func TestLiveCellReconfigurationRequiresRestartBeforeMutation(t *testing.T) {
	oldPCI, pci := uint16(3), uint16(7)
	cfg := config.Config{
		NFAPI: config.NFAPIConfig{PeerProfile: "ue-sim"},
		Cell:  config.CellConfig{PCI: int(oldPCI)},
		Radio: config.RadioConfig{PCI: &oldPCI},
	}
	before := cfg
	err := smoRadioApplier(&cfg, nopLog{})(smoRadio{PCI: &pci})
	if err == nil || !strings.Contains(err.Error(), "restart") ||
		!strings.Contains(err.Error(), "no state was changed") {
		t.Fatalf("live radio write error=%v, want explicit restart-required rejection", err)
	}
	if cfg.Cell != before.Cell || cfg.Radio.PCI != before.Radio.PCI {
		t.Fatal("rejected live radio write mutated configuration")
	}
}

func TestLiveNRARFCNWriteCannotReachKHzState(t *testing.T) {
	arfcn := uint32(640080)
	cfg := config.Config{}
	err := smoRadioApplier(&cfg, nopLog{})(smoRadio{ArfcnDL: &arfcn})
	if err == nil || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("NR-ARFCN write error=%v, want restart-required rejection", err)
	}
	if cfg.Radio.DLFrequencyKHz != nil {
		t.Fatal("NR-ARFCN was assigned directly to radio.dl_frequency_khz")
	}
}
