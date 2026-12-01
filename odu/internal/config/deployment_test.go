// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitDUDeploymentConfiguration(t *testing.T) {
	p := os.Getenv("MMT_DU_DEPLOYMENT_CONFIG")
	if p == "" {
		t.Skip("explicit staged deployment path required")
	}
	cfg, err := LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateRuntime(); err != nil {
		t.Fatal(err)
	}
}

func TestShippedLocalConsolePoliciesDecodeAndValidate(t *testing.T) {
	repo := filepath.Join("..", "..", "..")
	paths := []string{
		filepath.Join(repo, "deployments", "dev-loopback", "odu.yaml"),
		filepath.Join(repo, "deployments", "oai-pnf", "odu.yaml"),
	}
	for _, path := range paths {
		t.Run(filepath.Base(filepath.Dir(path)), func(t *testing.T) {
			cfg, _, err := LoadDeployment(path, shippedDatastore())
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.ValidateRuntime(); err != nil {
				t.Fatal(err)
			}
			if !cfg.Webservice.LocalConfig.Enabled {
				t.Fatal("O-DU local console is not explicitly enabled")
			}
		})
	}
}
