// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// RRC_INACTIVE lifecycle (TS 38.331 §5.3.8.3 suspension, §5.3.13
// resume) and the E1AP DL Data Notification → F1AP RAN paging loop
// (TS 37.483 §8.3.7 → TS 38.473 §8.7, cf. TS 38.300 §9.2.2.5
// "RAN paging" for UEs in RRC_INACTIVE).
package orchestrator

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
)

// SuspendUE parks a connected UE in RRC_INACTIVE (TS 38.331
// §5.3.8.3): it allocates the I-RNTI pair, stages a suspendConfig so
// the next RRCRelease carries it, ships the release on SRB1, and
// releases the DU-side context via F1AP UE Context Release while
// keeping the E1 bearer context alive — the CU-UP keeps buffering DL
// data and reports it via DL Data Notification (TS 37.483 §8.3.7),
// which is what later triggers RAN paging.
func (o *Orchestrator) SuspendUE(ran uint64) error {
	o.mu.Lock()
	rec, ok := o.byRAN[ran]
	if !ok {
		o.mu.Unlock()
		return fmt.Errorf("orch: SuspendUE ran=%d: no UE record", ran)
	}
	if rec.Inactive {
		o.mu.Unlock()
		return fmt.Errorf("orch: SuspendUE ran=%d: already INACTIVE", ran)
	}
	cuue := rec.CUUEF1ID
	if rec.Sec == nil {
		o.mu.Unlock()
		return fmt.Errorf("orch: SuspendUE ran=%d: no AS security context", ran)
	}
	// I-RNTI allocation: 40-bit full / 24-bit short (TS 38.331
	// §6.3.2). Monotonic within the CU-CP lifetime; the short form is
	// the low 24 bits, matching a resume via RRCResumeRequest.
	n := o.irntiCtr.Add(1)
	rec.FullIRNTI = n & ((1 << 40) - 1)
	rec.ShortIRNTI = uint32(n & ((1 << 24) - 1))
	rec.Inactive = true
	full, short := rec.FullIRNTI, rec.ShortIRNTI
	ncc := rec.Sec.NCC
	o.mu.Unlock()

	if cuue == 0 {
		return fmt.Errorf("orch: SuspendUE ran=%d: no F1 UE context", ran)
	}
	if o.rrc == nil {
		return fmt.Errorf("orch: SuspendUE ran=%d: RRC layer unbound", ran)
	}

	// Stage suspendConfig, then encode + send RRCRelease on SRB1
	// (§5.3.8.3 — the UE enters RRC_INACTIVE on receiving it).
	o.rrc.SetSuspendConfig(uint32(cuue), rrc.BuildSuspendConfig(full, short, o.ranPagingCycle(), ncc))
	pdu, err := o.encodeDL(cuue, rrc.DLRelease, "RRCRelease")
	if err != nil {
		return fmt.Errorf("orch: SuspendUE ran=%d: %w", ran, err)
	}
	if err := o.f1m.SendDLRRCMessageTransfer(cuue, 1, pdu); err != nil {
		o.log.Warnf("[orch] SuspendUE ran=%d: DL RRCRelease: %v", ran, err)
	}
	// Release the DU-side UE context (TS 38.473 §8.3.3) — in
	// RRC_INACTIVE the DU holds no context; the CU-CP + CU-UP keep
	// theirs. The FSM parks in INACTIVE via the suspended flag.
	if err := o.f1m.SendUEContextReleaseCommand(cuue, nil); err != nil {
		o.log.Warnf("[orch] SuspendUE ran=%d: F1 UE Ctx Release: %v", ran, err)
	}
	o.rrc.PostF1Released(uint32(cuue), true)
	o.log.Infof("[orch] UE suspended → RRC_INACTIVE ran=%d I-RNTI=%010x", ran, full)
	return nil
}

// OnDLDataNotification is the E1AP §8.3.7 hook: the CU-UP reports
// buffered DL data for a UE whose DU context is gone. If the UE is
// parked in RRC_INACTIVE, page it across the DU set with its I-RNTI
// (TS 38.473 §8.7; TS 38.300 §9.2.2.5 RAN paging).
func (o *Orchestrator) OnDLDataNotification(cucpUE uint64, nSessions int) {
	rec := o.findByE1(e1ap.UEID(cucpUE))
	if rec == nil {
		o.log.Warnf("[orch] DLDataNotification cucp=%d: no UE record", cucpUE)
		return
	}
	o.mu.RLock()
	inactive, full := rec.Inactive, rec.FullIRNTI
	o.mu.RUnlock()
	if !inactive {
		o.log.Infof("[orch] DLDataNotification cucp=%d sessions=%d: UE not INACTIVE — no paging", cucpUE, nSessions)
		return
	}
	pi := f1ap.BuildRANUEPagingIdentity(full)
	sent, err := o.f1m.PageAllDUs(pi, nil)
	if err != nil {
		o.log.Warnf("[orch] RAN paging I-RNTI=%010x: %v", full, err)
		return
	}
	if c := o.snapshotCounters().RANPagingSent; c != nil {
		c()
	}
	o.log.Infof("[orch] RAN paging sent I-RNTI=%010x dus=%d sessions=%d", full, sent, nSessions)
}

// onUEResumed clears INACTIVE bookkeeping when RRC reports
// RRCResumeComplete (TS 38.331 §5.3.13.4). Registered via SetRRC.
func (o *Orchestrator) onUEResumed(ueID uint32) {
	rec := o.findByF1(f1ap.UEID(ueID))
	if rec == nil {
		return
	}
	o.mu.Lock()
	rec.Inactive = false
	rec.FullIRNTI = 0
	rec.ShortIRNTI = 0
	o.mu.Unlock()
	o.log.Infof("[orch] UE resumed from RRC_INACTIVE cuue=%d", ueID)
}
