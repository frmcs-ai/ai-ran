// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestOtherSIScheduleRequiresExplicitPresence(t *testing.T) {
	cfg, _, err := LoadDeployment("../../../deployments/dev-loopback/odu.yaml", shippedDatastore())
	if err != nil {
		t.Fatal(err)
	}
	// The shipped schedule is the reference gNB's si-SchedInfo: SIB2 rf128,
	// SIB3 rf256, SIB4 rf512 (the reference file), with SIB5 riding the
	// SIB4 message as the reference capture broadcasts it.
	// valueTag 0 per SIB is the reference file's `sibs` entries; areaScope
	// is signalled on the SIBs the reference capture broadcasts.
	want := []SIEntry{
		{SIBs: []int64{2}, PeriodicityRF: 128, ValueTags: []int64{0}, AreaScope: true},
		{SIBs: []int64{3}, PeriodicityRF: 256, ValueTags: []int64{0}},
		{SIBs: []int64{4, 5}, PeriodicityRF: 512, ValueTags: []int64{0, 0}, AreaScope: true},
	}
	if cfg.SIB.OtherSI == nil || !reflect.DeepEqual(*cfg.SIB.OtherSI, want) {
		t.Fatalf("shipped mmtSiSchedule = %#v, want %#v", cfg.SIB.OtherSI, want)
	}
	if err := cfg.SIB.Validate(); err != nil {
		t.Fatalf("shipped schedule rejected: %v", err)
	}
	empty := []SIEntry{}
	cfg.SIB.OtherSI = &empty
	if err := cfg.SIB.Validate(); err != nil {
		t.Fatalf("explicit empty schedule rejected: %v", err)
	}

	cfg.SIB.OtherSI = nil
	if err := cfg.SIB.Validate(); err == nil ||
		!strings.Contains(err.Error(), "sib.other_si is required") {
		t.Fatalf("missing schedule validation = %v, want required error", err)
	}
}

func TestOtherSIScheduleUsesPhysicalRFValues(t *testing.T) {
	for _, rf := range []uint16{8, 16, 32, 64, 128, 256, 512} {
		entries := []SIEntry{{SIBs: []int64{2}, PeriodicityRF: rf}}
		if err := (SIBGenConfig{OtherSI: &entries}).Validate(); err != nil {
			t.Errorf("physical rf%d rejected: %v", rf, err)
		}
	}
	for _, rf := range []uint16{0, 1, 7, 9, 513} {
		entries := []SIEntry{{SIBs: []int64{2}, PeriodicityRF: rf}}
		if err := (SIBGenConfig{OtherSI: &entries}).Validate(); err == nil {
			t.Errorf("non-physical periodicity %d accepted", rf)
		}
	}
}

func TestOtherSIScheduleRejectsAmbiguousMappings(t *testing.T) {
	tests := []struct {
		name    string
		entries []SIEntry
		want    string
	}{
		{
			name:    "empty mapping",
			entries: []SIEntry{{PeriodicityRF: 16}},
			want:    "at least one SIB type",
		},
		{
			name: "mixed list families",
			entries: []SIEntry{{
				SIBs: []int64{2, 19}, PeriodicityRF: 16,
			}},
			want: "mixes Rel-15",
		},
		{
			name:    "unsupported payload",
			entries: []SIEntry{{SIBs: []int64{6}, PeriodicityRF: 16}},
			want:    "SIB6 is unsupported",
		},
		{
			name: "duplicate across messages",
			entries: []SIEntry{
				{SIBs: []int64{2, 3}, PeriodicityRF: 16},
				{SIBs: []int64{3}, PeriodicityRF: 32},
			},
			want: "repeats SIB3",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := (SIBGenConfig{OtherSI: &tc.entries}).Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestOtherSIScheduleOwnership(t *testing.T) {
	for _, name := range []string{
		"sib.other_si.sibs",
		"sib.other_si.periodicity_rf",
	} {
		if owner, ok := OwnerOf(name); !ok || owner != OwnerLocal {
			t.Errorf("OwnerOf(%q) = %v,%v, want local,true", name, owner, ok)
		}
	}
	for _, name := range []string{
		"si_window_position_r17",
		"si_window_length_slots",
		"si_slots_per_frame",
		"si_periodicity_enum",
	} {
		if owner, ok := OwnerOf(name); !ok || owner != OwnerDerived {
			t.Errorf("OwnerOf(%q) = %v,%v, want derived,true", name, owner, ok)
		}
	}
}
