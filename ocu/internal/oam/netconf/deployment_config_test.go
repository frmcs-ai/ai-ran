// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"path/filepath"
	"testing"
)

func TestLoopbackCUDeploymentCMIsSchemaValid(t *testing.T) {
	for _, vdu := range []string{"o-cu-cp-1", "o-cu-up-1"} {
		t.Run(vdu, func(t *testing.T) {
			path := filepath.Join("..", "..", "..", "..", "deployments", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", vdu, "o1-datastore.json")
			ds := NewDatastore()
			if err := ds.SetStorePath(path); err != nil {
				t.Fatalf("load deployment O-CU CM: %v", err)
			}
			if got := len(ds.Running().ManagedElement); got != 1 {
				t.Fatalf("deployment O-CU ManagedElement count = %d, want 1", got)
			}
		})
	}
}
