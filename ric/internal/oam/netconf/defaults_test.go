// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"strings"
	"testing"
)

func TestSeedDefaults(t *testing.T) {
	d := NewDatastore()
	d.SeedTestFixture()
	xml, err := d.SerializeRunning()
	if err != nil {
		t.Fatalf("SerializeRunning: %v", err)
	}
	for _, needle := range []string{
		"ManagedElement",
		defaultMEId,
		"NearRTRICFunction",
		"42",  // nearRTRICId
		"404", // PLMN MCC
	} {
		if !strings.Contains(xml, needle) {
			t.Errorf("seeded CM missing %q\n--- xml ---\n%s", needle, xml)
		}
	}
}

func TestSeedDefaultsIdempotent(t *testing.T) {
	d := NewDatastore()
	d.SeedTestFixture()
	xmlBefore, _ := d.SerializeRunning()
	d.SeedTestFixture()
	d.SeedTestFixture()
	xmlAfter, _ := d.SerializeRunning()
	if xmlBefore != xmlAfter {
		t.Errorf("re-seed mutated running tier:\nbefore:\n%s\nafter:\n%s", xmlBefore, xmlAfter)
	}
}

func TestNewDatastoreStartsEmpty(t *testing.T) {
	d := NewDatastore()
	xml, err := d.SerializeRunning()
	if err != nil {
		t.Fatal(err)
	}
	if xml != `<data/>` {
		t.Fatalf("production datastore must not seed identity or PLMN: %s", xml)
	}
}
