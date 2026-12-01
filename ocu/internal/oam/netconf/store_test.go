// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorePersistRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "o1-cm.json")

	d1 := NewDatastore()
	d1.SeedDefaults()
	if err := d1.SetStorePath(p); err != nil {
		t.Fatalf("SetStorePath: %v", err)
	}
	if err := d1.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if st, err := os.Stat(p); err != nil || st.Size() == 0 {
		t.Fatalf("persisted file missing/empty: err=%v", err)
	}

	d2 := NewDatastore()
	if err := d2.SetStorePath(p); err != nil {
		t.Fatalf("d2 SetStorePath: %v", err)
	}
	got, err := d2.SerializeRunning()
	if err != nil {
		t.Fatalf("d2 SerializeRunning: %v", err)
	}
	for _, needle := range []string{"GNBCUCPFunction", "GNBCUUPFunction", "12345"} {
		if !strings.Contains(got, needle) {
			t.Errorf("reload missing %q:\n%s", needle, got)
		}
	}
}

func TestStoreMissingFileNoError(t *testing.T) {
	d := NewDatastore()
	if err := d.SetStorePath(filepath.Join(t.TempDir(), "missing.json")); err != nil {
		t.Errorf("missing file should not fail: %v", err)
	}
}
