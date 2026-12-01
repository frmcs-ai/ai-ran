// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pdcp

import "sync"

// RequestDuplication pre-declares that the (ueID, rbID) PDCP
// entity should run with TS 38.323 §5.2.1.2 packet duplication
// enabled. The orchestrator calls this from the URLLC bearer
// setup path before the PDCP entity actually exists; Establish
// then applies the policy on entity creation.
//
// Calling with active=false clears the policy.
//
// This is the auto-arm path for URLLC 5QI values whose
// the CU's explicit local pdcp_duplication bearer policy.
func RequestDuplication(ueID uint32, rbID uint8, active bool) {
	dupMu.Lock()
	if dup == nil {
		dup = make(map[dupKey]struct{})
	}
	k := dupKey{ueID, rbID}
	if active {
		dup[k] = struct{}{}
	} else {
		delete(dup, k)
	}
	dupMu.Unlock()
}

// dupActive reports whether duplication was pre-declared for
// (ueID, rbID). Called from Establish on entity creation.
func dupActive(ueID uint32, rbID uint8) bool {
	dupMu.Lock()
	defer dupMu.Unlock()
	_, ok := dup[dupKey{ueID, rbID}]
	return ok
}

// ClearDuplication removes every duplication-policy entry for the
// given UE. Called from the bearer-FSM RELEASED transition so the
// policy map doesn't grow unbounded for long-running sessions.
func ClearDuplication(ueID uint32) {
	dupMu.Lock()
	for k := range dup {
		if k.ueID == ueID {
			delete(dup, k)
		}
	}
	dupMu.Unlock()
}

type dupKey struct {
	ueID uint32
	rbID uint8
}

var (
	dupMu sync.Mutex
	dup   map[dupKey]struct{}
)
