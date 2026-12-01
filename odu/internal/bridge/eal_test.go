// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import "testing"

// DP-1: InitEAL on the non-DPDK build (the default CI path) is a
// success no-op — gnb_eal_init returns 0 and EALRunning stays false
// because the stub intentionally doesn't flip the running flag.
func TestInitEALDefaultBuildNoOp(t *testing.T) {
	if err := InitEAL(EALConfig{
		Lcores:      []int{2, 3, 4, 5},
		SocketMemMB: []int{1024, 1024},
		FilePrefix:  "gnb-test",
	}); err != nil {
		t.Fatalf("InitEAL returned %v (stub should succeed)", err)
	}
	// Heap-fallback build: EAL never runs, so the flag stays false.
	if EALRunning() {
		t.Error("EALRunning should be false on the non-DPDK build")
	}
	ShutdownEAL() // must be a no-op
}

// DP-1: InitEAL handles empty config without panicking.
func TestInitEALEmptyConfig(t *testing.T) {
	if err := InitEAL(EALConfig{}); err != nil {
		t.Errorf("empty cfg: %v", err)
	}
}
