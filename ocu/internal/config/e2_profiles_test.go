// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestShippedOCUE2ProfilesAreComplete(t *testing.T) {
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(here), "..", "..", ".."))
	for _, rel := range []string{
		filepath.Join("deployments", "dev-loopback", "ocu-cp.yaml"),
		filepath.Join("deployments", "dev-loopback", "ocu-up.yaml"),
	} {
		t.Run(rel, func(t *testing.T) {
			cfg, err := loadWithO1(filepath.Join(root, rel))
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.E2AP.Validate(); err != nil {
				t.Fatalf("E2 policy: %v", err)
			}
		})
	}
}
