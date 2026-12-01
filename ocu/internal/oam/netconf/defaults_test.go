// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"strings"
	"testing"
)

func TestSeedDefaults(t *testing.T) {
	d := NewDatastore()
	d.SeedDefaults()
	xml, err := d.SerializeRunning()
	if err != nil {
		t.Fatalf("SerializeRunning: %v", err)
	}
	for _, needle := range []string{
		"ManagedElement",
		defaultMEId,
		"GNBCUCPFunction",
		"GNBCUUPFunction",
		"12345", // gNBId
		"404",   // PLMN MCC
		"ocu1",  // CU name
	} {
		if !strings.Contains(xml, needle) {
			t.Errorf("seeded CM missing %q\n--- xml ---\n%s", needle, xml)
		}
	}
}

func TestSeedDefaultsIdempotent(t *testing.T) {
	d := NewDatastore()
	d.SeedDefaults()
	xmlBefore, _ := d.SerializeRunning()
	d.SeedDefaults()
	d.SeedDefaults()
	xmlAfter, _ := d.SerializeRunning()
	if xmlBefore != xmlAfter {
		t.Errorf("re-seed mutated running tier:\nbefore:\n%s\nafter:\n%s", xmlBefore, xmlAfter)
	}
}
