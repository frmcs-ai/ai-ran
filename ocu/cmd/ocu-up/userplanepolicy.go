// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"
	"time"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/config"
)

// userPlanePolicy is the mmtUserPlanePolicy container of the
// GNBCUUPFunction as the O-CU-UP consumes it.
type userPlanePolicy struct {
	// MaxActiveUEs sizes the data path's UE context table at up.Init;
	// a committed change takes effect at the next process start.
	MaxActiveUEs uint32
	// CounterCheckInterval is the period of the gNB-CU-UP Counter
	// Check procedure (TS 37.483 clause 8.3.4); applied on commit.
	CounterCheckInterval time.Duration
}

// validateEffective rebuilds the O-CU-UP configuration from a startup
// document and an O1 tree the way the process does at start, and
// validates the result. The NETCONF datastore runs it on every
// candidate before a commit is accepted; the local console runs it on
// every startup-document draft against the running tree.
func validateEffective(startup config.Config, dev *o1nrm.Device) error {
	candidate := startup
	if _, err := config.ApplyO1Datastore(&candidate, dev, config.RoleCUUP); err != nil {
		return fmt.Errorf("O1 datastore: %w", err)
	}
	return candidate.ValidateUP()
}
