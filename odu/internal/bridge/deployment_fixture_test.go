// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import "github.com/mmt/mmt-studio-gnb/odu/internal/config"

// loadTestDeployment is the dev-loopback startup document deployed with
// the shipped package's O1 datastore: the way the process builds its
// configuration (odu/internal/config/o1scope.go).
func loadTestDeployment() (config.Config, error) {
	cfg, _, err := config.LoadDeployment("../../../deployments/dev-loopback/odu.yaml",
		"../../../deployments/oai-pnf/nf-deployment-packages/aws-oai-rfsim-2x2/o-du-1/o1-datastore.json")
	return cfg, err
}
