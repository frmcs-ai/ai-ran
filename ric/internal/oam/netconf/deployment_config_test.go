// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"path/filepath"
	"testing"
)

func TestLoopbackRICDeploymentCMIsSchemaValid(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "deployments", "dev-loopback", "o1-cm", "near-rt-ric.json")
	ds := NewDatastore()
	if err := ds.SetStorePath(path); err != nil {
		t.Fatalf("load deployment Near-RT RIC CM: %v", err)
	}
	if got := len(ds.Running().ManagedElement); got != 1 {
		t.Fatalf("deployment RIC ManagedElement count = %d, want 1", got)
	}
}
