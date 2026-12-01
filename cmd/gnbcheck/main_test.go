// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import "testing"

func TestCheckDeploymentF1PortMismatch(t *testing.T) {
	odu := &oduConf{}
	odu.Management.Protocols.F1.Enable = true
	odu.Management.Protocols.F1.CU = []string{"10.0.0.5:38472"}
	ocu := &ocuConf{}
	ocu.F1AP.Enable = true
	ocu.F1AP.BindAddr = "10.0.0.5:38999" // wrong port

	rep := checkDeployment(odu, ocu, nil)
	if !rep.HasErrors() {
		t.Errorf("F1 port mismatch should error: %v", rep)
	}
}

func TestCheckDeploymentAllAligned(t *testing.T) {
	odu := &oduConf{}
	odu.Management.Protocols.F1.Enable = true
	odu.Management.Protocols.F1.CU = []string{"10.0.0.5:38472"}
	odu.Management.Protocols.E2.Enable = true
	odu.Management.Protocols.E2.RIC = []string{"10.0.0.9:36421"}
	ocu := &ocuConf{}
	ocu.F1AP.Enable = true
	ocu.F1AP.BindAddr = "10.0.0.5:38472"
	ocu.E2AP.Enable = true
	ocu.E2AP.RIC = []string{"10.0.0.9:36421"}
	ric := &ricConf{}
	ric.E2AP.Enable = true
	ric.E2AP.BindAddr = ":36421"

	rep := checkDeployment(odu, ocu, ric)
	if rep.HasErrors() {
		t.Errorf("aligned deployment should be clean: %v", rep)
	}
}

func TestCheckDeploymentMissingRICListener(t *testing.T) {
	odu := &oduConf{}
	odu.Management.Protocols.E2.Enable = true
	odu.Management.Protocols.E2.RIC = []string{"10.0.0.9:36421"}
	ric := &ricConf{}
	ric.E2AP.Enable = true
	ric.E2AP.BindAddr = "" // RIC E2 listener not configured

	rep := checkDeployment(odu, nil, ric)
	if !rep.HasErrors() {
		t.Errorf("missing RIC listener should error: %v", rep)
	}
}

// A single-config check (no peer) still validates address shape.
func TestCheckDeploymentSingleConfigValidatesAddrs(t *testing.T) {
	odu := &oduConf{}
	odu.Management.Protocols.F1.Enable = true
	odu.Management.Protocols.F1.CU = []string{"garbage"}
	rep := checkDeployment(odu, nil, nil)
	if !rep.HasErrors() {
		t.Errorf("malformed F1 target should error even without CU: %v", rep)
	}
}
