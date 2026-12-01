// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

// rcMobilityAdapter satisfies rc.MobilityController by driving the
// first available XnAP peer's SendHandoverRequest. Phase-12: this
// is the simplest possible bridge from RIC RC Style 3 (Connected
// Mode Mobility) to the Phase-9 XnAP HOFSM.
//
// Phase-23: extended with TriggerCHOPrep which delegates into the
// CHO Manager so the RIC can request §5.3.5.13 multi-candidate
// Conditional Handover prep alongside plain HO.
//
// targetGNBID isn't consulted here — the choice of peer is "the
// first configured XnAP peer". When multi-peer steering matters,
// the adapter grows a per-gNB-ID lookup; for the single-peer test
// deployments this is sufficient.
type rcMobilityAdapter struct {
	xnpm *xnap.PeerManager
	cho  CHOPrepInvoker
	log  interface {
		Infof(format string, args ...any)
		Warnf(format string, args ...any)
	}
}

// CHOPrepInvoker is the narrow surface rcMobilityAdapter uses to
// trigger CHO. cho.Manager satisfies it directly.
type CHOPrepInvoker interface {
	PrepareCHOFromPeerNames(xnUEID int64, peerNames []string, cause string) error
}

func (a *rcMobilityAdapter) TriggerHandover(xnUEID int64, targetGNBID int64, cause string) error {
	if a == nil || a.xnpm == nil {
		return fmt.Errorf("XnAP peer manager is unavailable")
	}
	peer := a.xnpm.PeerByGNBID(targetGNBID)
	if peer == nil {
		return fmt.Errorf("target gNB ID %d has no configured XnAP peer", targetGNBID)
	}
	snap := xnap.HOFlowSnapshot{
		// Phase-12 baseline: leave the URLLC posture empty. The
		// orchestrator's per-UE FlowConfig table populates this on
		// the bearer setup path; richer dispatch reads it from
		// there as the cross-table API lands.
	}
	if err := peer.SendHandoverRequest(xnUEID, snap); err != nil {
		if a.log != nil {
			a.log.Warnf("[rc-mobility] SendHandoverRequest ue=%d → %s: %v",
				xnUEID, peer, err)
		}
		return err
	}
	if a.log != nil {
		a.log.Infof("[rc-mobility] handover triggered ue=%d targetGNB=%d cause=%s",
			xnUEID, targetGNBID, cause)
	}
	return nil
}

// TriggerCHOPrep delegates to the CHO invoker (the orchestrator).
func (a *rcMobilityAdapter) TriggerCHOPrep(xnUEID int64, peerNames []string, cause string) error {
	if a == nil {
		return fmt.Errorf("mobility adapter is unavailable")
	}
	if a.cho == nil {
		return fmt.Errorf("CHO invoker is unavailable")
	}
	if err := a.cho.PrepareCHOFromPeerNames(xnUEID, peerNames, cause); err != nil {
		return err
	}
	if a.log != nil {
		a.log.Infof("[rc-mobility] CHO prep requested ue=%d peers=%v cause=%s",
			xnUEID, peerNames, cause)
	}
	return nil
}
