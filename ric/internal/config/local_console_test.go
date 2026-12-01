// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package config

import "testing"

func TestRICCaptureRequiresOwnedPrivateConsole(t *testing.T) {
	cfg, err := LoadFile("../../../deployments/dev-loopback/ric.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err = cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"0.0.0.0:5080", "172.18.0.1:5080", "localhost:5080", "127.0.0.2:0"} {
		modified := cfg
		modified.LocalConsole.ListenAddr = addr
		if err = modified.Validate(); err == nil {
			t.Fatalf("accepted listener %q", addr)
		}
	}
	cfg.LocalConsole = LocalConsoleConfig{}
	if err = cfg.Validate(); err == nil {
		t.Fatal("enabled capture without an owned console accepted")
	}
}
