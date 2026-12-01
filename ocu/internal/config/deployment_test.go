// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"path/filepath"
	"testing"
)

func TestShippedLocalConsolePoliciesDecodeAndValidate(t *testing.T) {
	repo := filepath.Join("..", "..", "..")
	for _, deployment := range []string{"dev-loopback"} {
		t.Run(deployment+"-cu-cp", func(t *testing.T) {
			cfg, err := loadWithO1(filepath.Join(repo, "deployments", deployment, "ocu-cp.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.ValidateCP(); err != nil {
				t.Fatal(err)
			}
			if !cfg.OAM.LocalConfig.Enabled {
				t.Fatal("CU-CP local console is not explicitly enabled")
			}
		})
		t.Run(deployment+"-cu-up", func(t *testing.T) {
			cfg, err := loadWithO1(filepath.Join(repo, "deployments", deployment, "ocu-up.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.ValidateUP(); err != nil {
				t.Fatal(err)
			}
			if !cfg.OAM.LocalConfig.Enabled {
				t.Fatal("CU-UP local console is not explicitly enabled")
			}
		})
	}
}
