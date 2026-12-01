// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pdcp

import (
	"testing"
)

// The PDCP package is the Go control-plane bridge into the C user
// plane (lifecycle only — entity establish / release / reestablish).
// Per-packet encode/decode lives in C; data-path tests live in
// ocu/c/test/pdcp/.

func TestInitRefusesMissingCUUPCapacityOwner(t *testing.T) {
	Shutdown()
	// A sized request still fails: the UE table (ue_table_init, owned by
	// up.Init) has not been brought up, so the C entity table refuses.
	if err := Init(4); err == nil {
		t.Fatal("PDCP initialized without the CU-UP owning and sizing the UE table")
	}
}

func TestLifecycleRejectsUnimplementedAlgorithms(t *testing.T) {
	base := Config{RBType: RBDRB, RLCMode: RLCAM, SNSize: SN12}
	for _, tt := range []struct {
		name   string
		mutate func(*Config)
	}{
		{"nea1", func(c *Config) { c.CipherAlg = NEA1 }},
		{"nea3", func(c *Config) { c.CipherAlg = NEA3 }},
		{"nia1", func(c *Config) { c.IntegAlg = NIA1 }},
		{"nia3", func(c *Config) { c.IntegAlg = NIA3 }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base
			tt.mutate(&cfg)
			if err := Establish(99, 1, cfg); err == nil {
				t.Fatal("Establish accepted an unimplemented algorithm")
			}
			if err := ReestablishWithKeys(99, 1, cfg); err == nil {
				t.Fatal("ReestablishWithKeys accepted an unimplemented algorithm")
			}
		})
	}
}
