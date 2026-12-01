// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"path/filepath"
	"testing"
)

func TestOAIPNFDeploymentCMIsSchemaValid(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "deployments", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", "o-du-1", "o1-datastore.json")
	ds := NewDatastore()
	if err := ds.SetStorePath(path); err != nil {
		t.Fatalf("load deployment O-DU CM: %v", err)
	}
	if got := len(ds.Running().ManagedElement); got != 1 {
		t.Fatalf("deployment O-DU ManagedElement count = %d, want 1", got)
	}
}
