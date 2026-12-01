// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"path/filepath"
	"strings"
)

// packageDatastore is the shipped O1 datastore of one CU role
// (deployments/oai-pnf/nf-deployment-packages/aws-oai-rfsim-2x2).
func packageDatastore(role Role) string {
	name := "o-cu-cp-1"
	if role == RoleCUUP {
		name = "o-cu-up-1"
	}
	return filepath.Join("..", "..", "..", "deployments", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", name, "o1-datastore.json")
}

// loadWithO1 loads a startup document the way the process does: with the
// shipped O1 datastore of its role (ocu-cp.yaml → O-CU-CP).
func loadWithO1(startup string) (Config, error) {
	role := RoleCUCP
	if strings.Contains(filepath.Base(startup), "ocu-up") {
		role = RoleCUUP
	}
	cfg, _, err := LoadDeployment(startup, packageDatastore(role), role)
	return cfg, err
}
