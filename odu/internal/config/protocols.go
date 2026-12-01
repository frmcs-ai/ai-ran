// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"github.com/mmt/mmt-studio-gnb/odu/internal/e2ap"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e3"
	"github.com/mmt/mmt-studio-gnb/odu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/netconf"
)

// F1Config covers the F1-C SCTP association toward the CU.
// Type-aliased to internal/f1ap.Config so callers don't have to import
// both packages for the same shape.
type F1Config = f1ap.Config

// E2Config covers the E2 SCTP association toward the Near-RT RIC.
type E2Config = e2ap.Config

// O1Config covers the NETCONF/SSH listener and (later) the REST
// notification client.
type O1Config = netconf.Config

// E3Config covers the real-time dApp interface (pre-standard E3AP;
// see odu/internal/e3).
type E3Config = e3.Config

// Extend Config with the protocol-specific sections. We do this in a
// separate file so the original config.go stays unchanged.
//
// The Config struct in config.go is defined; we cannot add fields to
// it from another file. So callers reach for these via helper accessors
// + a parallel struct held inside ManagementConfig (see Extras below).
//
// The cleanest path is to embed the sections into ManagementConfig.

// Extras is the protocol-tier config the management surface drives.
// Cmd/odu wires these into the F1/E2/O1 managers at boot.
type Extras struct {
	F1 F1Config `yaml:"f1"`
	E2 E2Config `yaml:"e2"`
	O1 O1Config `yaml:"o1"`
	E3 E3Config `yaml:"e3"`
}
