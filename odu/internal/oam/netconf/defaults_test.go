// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"strings"
	"testing"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

// TestNewDatastoreStartsEmpty protects the production bootstrap contract:
// identity, RF, policy, and alarm data must arrive from explicit
// configuration or a persisted datastore, never a compiled-in fixture.
func TestNewDatastoreStartsEmpty(t *testing.T) {
	d := NewDatastore()
	for name, tree := range map[string]*o1nrm.Device{
		"running":   d.running,
		"candidate": d.candidate,
		"startup":   d.startup,
	} {
		if tree == nil {
			t.Fatalf("%s datastore is nil", name)
		}
		if got := len(tree.ManagedElement); got != 0 {
			t.Errorf("%s datastore has %d compiled-in ManagedElement(s), want 0", name, got)
		}
	}
	xml, err := d.SerializeRunning()
	if err != nil {
		t.Fatalf("SerializeRunning: %v", err)
	}
	for _, forbidden := range []string{"12345", "NRCellDU", "404", "AlarmList"} {
		if strings.Contains(xml, forbidden) {
			t.Errorf("empty production datastore contains fixture value %q:\n%s", forbidden, xml)
		}
	}
}

// TestSeedDefaults checks that the explicit test helper serializes a
// non-empty Managed Element rooted at the fixture's 3GPP shape.
func TestSeedDefaults(t *testing.T) {
	d := newSeededTestDatastore()
	xml, err := d.SerializeRunning()
	if err != nil {
		t.Fatalf("SerializeRunning: %v", err)
	}
	for _, needle := range []string{
		"ManagedElement",
		defaultMEId,
		"GNBDUFunction",
		"12345", // gNBId
		"NRCellDU",
		"137", // nRPCI
		"404", // PLMN MCC
	} {
		if !strings.Contains(xml, needle) {
			t.Errorf("seeded CM missing %q\n--- xml ---\n%s", needle, xml)
		}
	}
}

// TestSeedDefaultsIdempotent confirms repeated fixture seeding does not
// overwrite an already populated test datastore.
func TestSeedDefaultsIdempotent(t *testing.T) {
	d := newSeededTestDatastore()
	xmlBefore, _ := d.SerializeRunning()
	d.SeedDefaults()
	d.SeedDefaults()
	xmlAfter, _ := d.SerializeRunning()
	if xmlBefore != xmlAfter {
		t.Errorf("re-seed mutated running tier:\nbefore:\n%s\nafter:\n%s", xmlBefore, xmlAfter)
	}
}
