// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStorePersistRoundtrip verifies that Commit() writes the
// running tier to disk and an empty production Datastore picks the
// explicit persisted state back up.
func TestStorePersistRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "o1-cm.json")

	d1 := newSeededTestDatastore()
	if err := d1.SetStorePath(p); err != nil {
		t.Fatalf("SetStorePath: %v", err)
	}
	// Force a commit so the explicit test fixture lands on disk.
	if err := d1.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat persisted file: %v", err)
	}
	if st.Size() == 0 {
		t.Fatal("persisted file is empty")
	}
	body, _ := os.ReadFile(p)
	if !strings.Contains(string(body), "GNBDUFunction") {
		t.Errorf("persisted body missing GNBDUFunction:\n%s", body)
	}

	// Cold-start a second datastore pointed at the same path. It
	// should load running from disk instead of re-seeding from zero.
	d2 := NewDatastore()
	if err := d2.SetStorePath(p); err != nil {
		t.Fatalf("d2 SetStorePath: %v", err)
	}
	got, err := d2.SerializeRunning()
	if err != nil {
		t.Fatalf("d2 SerializeRunning: %v", err)
	}
	if !strings.Contains(got, "GNBDUFunction") || !strings.Contains(got, "12345") {
		t.Errorf("reloaded running missing seeded content:\n%s", got)
	}
}

// TestStoreMissingFileNoError matches Registry semantics: a missing
// store file on first boot is normal (cold start), not an error.
func TestStoreMissingFileNoError(t *testing.T) {
	d := NewDatastore()
	p := filepath.Join(t.TempDir(), "does-not-exist.json")
	if err := d.SetStorePath(p); err != nil {
		t.Errorf("missing file should not fail: %v", err)
	}
	if got := len(d.Running().ManagedElement); got != 0 {
		t.Errorf("missing store injected %d ManagedElement(s), want empty state", got)
	}
}
