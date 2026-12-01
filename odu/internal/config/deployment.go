// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"fmt"
	"os"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

// LoadO1Datastore decodes a persisted O1 datastore (RFC 7951 JSON, the
// file management.protocols.o1.store_path names) into the ygot tree and
// validates it against the schema.
func LoadO1Datastore(path string) (*o1nrm.Device, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dev := &o1nrm.Device{}
	if err := o1nrm.Unmarshal(raw, dev); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := dev.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return dev, nil
}

// LoadDeployment builds the complete O-DU configuration of one
// deployment the way the process does at start: the startup document
// (bootstrap values) plus the O1 datastore (the cell, o1scope.go). Tests
// and tools use it; the process itself reads the datastore through the
// NETCONF datastore so later commits are the same tree.
func LoadDeployment(startupPath, datastorePath string) (Config, SMOBootstrapSource, error) {
	cfg, err := LoadFile(startupPath)
	if err != nil {
		return Config{}, SMOBootstrapSource{}, err
	}
	dev, err := LoadO1Datastore(datastorePath)
	if err != nil {
		return Config{}, SMOBootstrapSource{}, err
	}
	source, err := ApplyO1Datastore(&cfg, dev)
	if err != nil {
		return Config{}, SMOBootstrapSource{}, fmt.Errorf("%s: %w", datastorePath, err)
	}
	return cfg, source, nil
}
