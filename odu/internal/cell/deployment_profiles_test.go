// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cell

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func assertCompleteDeploymentProfile(t *testing.T, cfg config.Config) {
	t.Helper()
	p, err := Resolve(cfg)
	if err != nil {
		t.Fatalf("cell resolve: %v", err)
	}
	if p.DLBandwidthMHz != 100 || p.DLGridSize != 273 ||
		p.NumTxAnt != 2 || p.NumRxAnt != 2 {
		t.Fatalf("resolved profile = %dMHz/%dRB %dx%d, want 100MHz/273RB 2x2",
			p.DLBandwidthMHz, p.DLGridSize, p.NumTxAnt, p.NumRxAnt)
	}
	if missing := cfg.MIBBlock().Missing(); len(missing) != 0 {
		t.Fatalf("MIB missing: %v", missing)
	}
	if missing := cfg.SIB1.Missing(); len(missing) != 0 {
		t.Fatalf("SIB1 missing: %v", missing)
	}
	if missing := cfg.RRCDedicated.Missing(); len(missing) != 0 {
		t.Fatalf("RRC dedicated missing: %v", missing)
	}
	if got, want := len(cfg.Scheduler.ToPolicy()), reflect.TypeOf(config.SchedulerConfig{}).NumField(); got != want {
		t.Fatalf("mmtSchedulerPolicy carries %d leaves, want all %d", got, want)
	}
}

// shippedDatastore is the O-DU O1 datastore of the shipped VNF package.
func shippedDatastore(root string) string {
	return filepath.Join(root, "deployments", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", "o-du-1", "o1-datastore.json")
}

// Every shipped startup document, deployed with the package's O1
// datastore, builds one complete cell.
func TestShippedCellProfilesStrictAndComplete(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", "..", ".."))
	for _, rel := range []string{
		"deployments/dev-loopback/odu.yaml",
		"deployments/oai-pnf/odu.yaml",
		"deployments/oai-pnf/nf-deployment-packages/aws-oai-rfsim-2x2/o-du-1/startup.yaml",
	} {
		t.Run(rel, func(t *testing.T) {
			cfg, _, err := config.LoadDeployment(filepath.Join(root, filepath.FromSlash(rel)), shippedDatastore(root))
			if err != nil {
				t.Fatalf("strict load: %v", err)
			}
			assertCompleteDeploymentProfile(t, cfg)
		})
	}
}
