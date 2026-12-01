// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package qos

import "testing"

func requireLookup(t *testing.T, fiveQI uint8) Behavior {
	t.Helper()
	b, ok := Lookup(fiveQI)
	if !ok {
		t.Fatalf("standardized 5QI %d is missing", fiveQI)
	}
	return b
}

func TestDelayCriticalRowsComeOnlyFromResourceType(t *testing.T) {
	for _, q := range []uint8{82, 83, 84, 85, 86, 87, 88, 89, 90} {
		if b := requireLookup(t, q); !b.IsDelayCriticalGBR() {
			t.Errorf("5QI %d resource=%s, want delay-critical-GBR", q, b.Resource)
		}
	}
	for _, q := range []uint8{79, 80} {
		if b := requireLookup(t, q); b.IsDelayCriticalGBR() || b.Resource != ResourceTypeNonGBR {
			t.Errorf("5QI %d resource=%s, want non-GBR", q, b.Resource)
		}
	}
}

func TestRepresentativeLocalTableRows(t *testing.T) {
	cases := []Behavior{
		{FiveQI: 1, Resource: ResourceTypeGBR, PriorityLevel: 20, PacketDelayBudgetMs: 100, PacketErrorRate: "10^-2", AveragingWindowMs: 2000},
		{FiveQI: 9, Resource: ResourceTypeNonGBR, PriorityLevel: 90, PacketDelayBudgetMs: 300, PacketErrorRate: "10^-6"},
		{FiveQI: 87, Resource: ResourceTypeDelayCriticalGBR, PriorityLevel: 25, PacketDelayBudgetMs: 5, PacketErrorRate: "10^-3", MaximumDataBurstVolumeBytes: 500, AveragingWindowMs: 2000},
		{FiveQI: 90, Resource: ResourceTypeDelayCriticalGBR, PriorityLevel: 25, PacketDelayBudgetMs: 20, PacketErrorRate: "10^-4", MaximumDataBurstVolumeBytes: 63000, AveragingWindowMs: 2000},
	}
	for _, want := range cases {
		got := requireLookup(t, want.FiveQI)
		got.Label = ""
		if got != want {
			t.Errorf("5QI %d=%+v, want %+v", want.FiveQI, got, want)
		}
	}
}

func TestUnknownFiveQIRejected(t *testing.T) {
	if _, ok := Lookup(200); ok || Known(200) {
		t.Fatal("unknown 5QI 200 was accepted")
	}
}

func TestAllOrdered(t *testing.T) {
	all := All()
	if len(all) == 0 {
		t.Fatal("All() empty")
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].FiveQI >= all[i].FiveQI {
			t.Fatalf("All() not ascending: %d before %d", all[i-1].FiveQI, all[i].FiveQI)
		}
	}
}
