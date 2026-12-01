// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import "testing"

func TestDSCPTrafficClass(t *testing.T) {
	for _, tt := range []struct {
		dscp uint8
		want int
	}{
		{dscp: 0, want: 0},
		{dscp: 1, want: 4},
		{dscp: 46, want: 184},
		{dscp: 63, want: 252},
	} {
		got, err := DSCPTrafficClass(tt.dscp)
		if err != nil {
			t.Fatalf("DSCPTrafficClass(%d): %v", tt.dscp, err)
		}
		if got != tt.want {
			t.Errorf("DSCPTrafficClass(%d) = %d, want %d", tt.dscp, got, tt.want)
		}
	}
}

func TestDSCPTrafficClassRejectsOutOfRange(t *testing.T) {
	for _, dscp := range []uint8{64, 255} {
		if _, err := DSCPTrafficClass(dscp); err == nil {
			t.Errorf("DSCPTrafficClass(%d) accepted out-of-range DSCP", dscp)
		}
	}
}

func TestDSCPSocketControlPresence(t *testing.T) {
	if got := dscpSocketControl(nil); got != nil {
		t.Fatal("nil DSCP unexpectedly installed a socket control hook")
	}
	zero := uint8(0)
	if got := dscpSocketControl(&zero); got == nil {
		t.Fatal("explicit DSCP zero did not install a socket control hook")
	}
}
