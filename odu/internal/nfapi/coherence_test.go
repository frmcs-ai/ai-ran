// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package nfapi

import "testing"

// The CONFIG.request was the third copy of the radio parameters and the
// only one nothing compared: SIB1 was checked against the C scheduler,
// never against the PHY. On the rig that hid a live divergence in
// zeroCorrelationZoneConfig and its derived root-sequence count.
func TestCheckAgainstSIB1CatchesDivergence(t *testing.T) {
	resolved := testResolvedCell()
	m := &Manager{cfg: Config{Cell: resolved}}
	toUE := map[string]int64{
		"prach-config-index":    int64(resolved.PRACHConfigIndex),
		"zero-corr-zone":        12,
		"root-sequence-index":   int64(resolved.PRACHRootSequenceIndex),
		"restricted-set-config": int64(resolved.RestrictedSetConfig),
		"msg1-scs":              int64(resolved.PRACHSubCSpacing),
	}
	if resolved.PRACHZeroCorrConf == 12 {
		t.Fatal("this test needs the configured PHY value to differ from 12")
	}
	bad := m.CheckAgainstSIB1(toUE)
	if len(bad) != 2 {
		t.Fatalf("expected zeroCorrelationZoneConfig and derived root-count divergences, got %v", bad)
	}

	// Replacing the manager's complete resolved cell changes both values;
	// there is no partial nFAPI override path left to mask one divergence.
	resolved.PRACHZeroCorrConf = 12
	resolved.NumRootSequences = uint8(NumRootSequences(12, 139))
	m.cfg.Cell = resolved
	if got := mustCellParams(t, m).PRACHZeroCorrConf; got != 12 {
		t.Fatalf("resolved zeroCorrelationZoneConfig did not reach cell params: got %d", got)
	}
	if bad := m.CheckAgainstSIB1(toUE); len(bad) != 0 {
		t.Errorf("expected coherence once the complete cell is replaced, got %v", bad)
	}
}
