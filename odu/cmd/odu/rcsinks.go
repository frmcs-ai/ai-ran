// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Ph 66 — E2SM-RC control sinks: the previously-nil surfaces behind
// RC Styles 1/4/5. Every registered sink lands on real DU state:
//
//	Style 1 (Radio Bearer Control)  → the scheduler's channel priority
//	Style 2 (Slice-level PRB quota) → the scheduler's slice policy
//	Style 4 (Radio Access Control)  → rrm.Cell MaxUEs reconfigure
//	Style 5 (Dual Connectivity)     → F1AP UE-context SCG binding
package main

import (
	"fmt"
	"time"

	"github.com/mmt/mmt-studio-gnb/odu/internal/bridge"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e2ap/sm/rc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/odu/internal/rrm"
)

// rcDRBQoSSink implements rc.DRBQoSSink: a DRB's 5QI takes the logical-
// channel priority the configured 5QI rules give it (the one a DRB set up
// with that 5QI gets), in the scheduler until changed.
type rcDRBQoSSink struct {
	policy config.DRBLogicalChannelPolicy
}

func (s rcDRBQoSSink) SetDRBFiveQI(ueID uint32, drbID uint8, fiveQI uint8) error {
	lch, err := s.policy.Resolve(drbID, fiveQI, 0)
	if err != nil {
		return err
	}
	return bridge.LCHPrioritySet(ueID, lch.LCID, lch.Priority, 0)
}

// rcSliceSink implements rc.SliceQuotaSink: the quotas amend the
// scheduler's slice policy, resourceType PRB (both directions).
type rcSliceSink struct{}

func (rcSliceSink) SetSlicePRBQuota(quotas []rc.SlicePRBQuota) error {
	entries := make([]bridge.SlicePolicy, 0, len(quotas))
	for _, q := range quotas {
		entries = append(entries, bridge.SlicePolicy{SST: q.SST, SDPresent: q.SDPresent, SD: q.SD,
			DLMaxPct: q.MaxPct, DLMinPct: q.MinPct, DLDedicatedPct: q.DedicatedPct,
			ULMaxPct: q.MaxPct, ULMinPct: q.MinPct, ULDedicatedPct: q.DedicatedPct})
	}
	return bridge.UpdateSlicePolicy(entries)
}

// e3Scheduler implements e3.Scheduler: the FRMCS-SM controls in the
// scheduler, the DRB's LCID from the configured DRB-to-LCID policy.
type e3Scheduler struct {
	policy config.DRBLogicalChannelPolicy
}

func (s e3Scheduler) DRBPrioritySet(ueID uint32, drbID uint8, priority uint8, validity time.Duration) error {
	lcid, err := s.policy.ResolveLCID(drbID)
	if err != nil {
		return err
	}
	return bridge.LCHPrioritySet(ueID, lcid, priority, validity)
}

func (e3Scheduler) PRBCeilingSet(maxPRB uint16, validity time.Duration) error {
	return bridge.PRBCeilingSet(maxPRB, validity)
}

func (e3Scheduler) PRBCeiling() uint16 { return bridge.PRBCeilingNow() }

// rcAdmissionSink implements rc.AdmissionPolicySink on the RRM cell.
type rcAdmissionSink struct{ cell *rrm.Cell }

func (s rcAdmissionSink) SetMaxUEs(maxUEs uint32) error {
	if maxUEs == 0 || maxUEs > uint32(^uint32(0)>>1) {
		return fmt.Errorf("rc: max UEs must be in [1,%d]", uint32(^uint32(0)>>1))
	}
	s.cell.Reconfigure(rrm.CellConfig{MaxUEs: int32(maxUEs)})
	return nil
}

// rcDualConnSink implements rc.DualConnectivitySink on the F1AP UE
// table.
type rcDualConnSink struct{ f1 *f1ap.Manager }

func (s rcDualConnSink) BindSecondaryCellGroup(ueID, scgID uint32) error {
	return s.f1.BindSecondaryCellGroup(f1ap.UEID(ueID), scgID)
}
