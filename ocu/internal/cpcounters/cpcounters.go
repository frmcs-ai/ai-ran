// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package cpcounters owns the CU-CP runtime counter feed.
//
// Symmetric to ocu/internal/up/counters.go but tracking CU-CP
// concerns: RRC connection lifecycle, NGAP / XnAP / F1AP / E1AP
// peer state, handover counters. The KPM Handler reads from
// Snapshot(); the VES publisher posts the same map periodically.
//
// Labels match O-RAN.WG3.E2SM-KPM measurement names so the
// production Indication loop publishes them without renaming.
package cpcounters

import "sync/atomic"

// Counters is the writable runtime view. Each leaf is an atomic
// uint64 so readers see a consistent value without a global lock.
type Counters struct {
	// RRC connection lifecycle (TS 38.331).
	RRCConnEstabAttempts atomic.Uint64
	RRCConnEstabSuccess  atomic.Uint64
	RRCConnEstabFailures atomic.Uint64
	RRCConnActive        atomic.Uint64 // live count

	// HO counters (TS 38.413 §9.2.3 / TS 38.423 §8.2).
	HOAttempts  atomic.Uint64
	HOSuccess   atomic.Uint64
	HOFailures  atomic.Uint64
	HOCancelled atomic.Uint64

	// Per-interface association state. 0 = down, 1 = up.
	NGAssociationUp atomic.Uint64
	XnAssociationUp atomic.Uint64
	F1AssociationUp atomic.Uint64
	E1AssociationUp atomic.Uint64
	E2AssociationUp atomic.Uint64

	// URLLC posture from explicit SST/QoS policy. TS 23.501 clause 5.7
	// defines QoS characteristics; TS 38.323 clause 5.2.1.2 defines
	// transmitting PDCP behavior.
	URLLCBearersActive         atomic.Uint64 // gauge — bearers stamped URLLC
	URLLCFlowsTotal            atomic.Uint64 // monotonic — URLLC flows admitted
	URLLCPDCPDuplicationActive atomic.Uint64 // gauge — active duplication policies
	ARPPreemptionsTotal        atomic.Uint64 // monotonic — AdmitUEWithARP evictions

	// FSM transition health — per-protocol error/timer-expiry
	// counters bumped from FSM Effects on*Error callbacks. These
	// are quality signals invisible from raw PDU counts.
	F1APUeFSMErrors     atomic.Uint64
	NGAPUeFSMErrors     atomic.Uint64
	E1APBearerFSMErrors atomic.Uint64
	E2APSubFSMErrors    atomic.Uint64
	XnAPHoFSMErrors     atomic.Uint64

	// E2SM-RC dispatch counters surfaced from the
	// per-style dispatcher. Allows xApps + ops to see how often
	// RIC Control Requests land and what fraction translate into
	// real CU actions vs ack-success-with-no-op.
	RCControlReceived   atomic.Uint64
	RCControlAcked      atomic.Uint64
	RCControlRejected   atomic.Uint64
	RCHandoverTriggered atomic.Uint64
	RCQoSModified       atomic.Uint64
	RCCHOPrepRequested  atomic.Uint64 // RIC-driven TS 38.331 5.3.5.13 CHO prep

	// Conditional Handover — TS 38.331 clause 5.3.5.13.
	// Visibility into the CHO Prep → Ready → Execute lifecycle so
	// ops can confirm CHO is reducing handover latency for URLLC.
	CHOPrepStarted        atomic.Uint64
	CHOCandidatesReady    atomic.Uint64
	CHOExecutionTriggered atomic.Uint64
	CHOSiblingsCancelled  atomic.Uint64
	CHOExpired            atomic.Uint64
	CHOErrors             atomic.Uint64

	// MIoT — TS 23.501 clause 5.15.2 SST=3 slice +
	// TS 38.300 §16 RedCap UE category. Visibility into how much
	// of the gNB's load is low-power IoT vs URLLC vs eMBB.
	MIoTBearersActive atomic.Uint64 // gauge — bearers stamped MIoT
	MIoTFlowsTotal    atomic.Uint64 // monotonic — MIoT flows admitted
	RedCapUEsActive   atomic.Uint64 // gauge — RedCap UEs RRC_CONNECTED

	// E1AP DL Data Notification → RAN paging triggers (TS 37.483
	// §8.3.7): CU-UP reported DL data for an idle UE.
	DLDataPagingTriggers atomic.Uint64

	// F1AP Paging fan-outs actually sent for INACTIVE UEs
	// (TS 38.473 §8.7 with RANUEPagingIdentity / I-RNTI).
	RANPagingSent atomic.Uint64

	// Xn DC counter-check mismatches (TS 38.423 §8.3.8): a peer
	// reported PDCP COUNTs ahead of what the local data path saw —
	// possible packet insertion (TS 33.501 §6.13).
	XnCounterCheckMismatch atomic.Uint64

	// Slice-admission observability into per-slice
	// admission verdicts. Per-S-NSSAI breakdowns come from
	// Orchestrator.Slices().Snapshot(); these counters track the
	// gNB-wide reject volume across all slices.
	SliceUERejected      atomic.Uint64 // AdmitUE → Reject
	SliceFlowsRejected   atomic.Uint64 // AdmitFlows → Reject
	SliceBearersRejected atomic.Uint64
	SliceGBRRejected     atomic.Uint64 // AdmitGBR → Reject (TS 23.501 §5.7.2)
}

// OnRRCConnAttempt — bump on every RRC Setup Request.
func (c *Counters) OnRRCConnAttempt() {
	if c == nil {
		return
	}
	c.RRCConnEstabAttempts.Add(1)
}

// OnRRCConnSuccess — bump on RRC Setup Complete.
func (c *Counters) OnRRCConnSuccess() {
	if c == nil {
		return
	}
	c.RRCConnEstabSuccess.Add(1)
	c.RRCConnActive.Add(1)
}

// OnRRCConnFailure — bump on Setup Failure / Reject.
func (c *Counters) OnRRCConnFailure() {
	if c == nil {
		return
	}
	c.RRCConnEstabFailures.Add(1)
}

// OnRRCConnRelease — decrement live count (clamped at 0).
func (c *Counters) OnRRCConnRelease() {
	if c == nil {
		return
	}
	if cur := c.RRCConnActive.Load(); cur > 0 {
		c.RRCConnActive.Add(^uint64(0))
	}
}

// OnHOAttempt / OnHOSuccess / OnHOFailure — HO bookkeeping.
func (c *Counters) OnHOAttempt() {
	if c == nil {
		return
	}
	c.HOAttempts.Add(1)
}
func (c *Counters) OnHOSuccess() {
	if c == nil {
		return
	}
	c.HOSuccess.Add(1)
}
func (c *Counters) OnHOFailure() {
	if c == nil {
		return
	}
	c.HOFailures.Add(1)
}

// OnHOCancelled — bump when a handover is cancelled mid-flight.
func (c *Counters) OnHOCancelled() {
	if c == nil {
		return
	}
	c.HOCancelled.Add(1)
}

// ───── URLLC counters ────────────────────────────────────────────

// OnURLLCBearerActive / Released — gauge updates for URLLC bearers.
func (c *Counters) OnURLLCBearerActive() {
	if c == nil {
		return
	}
	c.URLLCBearersActive.Add(1)
}
func (c *Counters) OnURLLCBearerReleased() {
	if c == nil {
		return
	}
	if cur := c.URLLCBearersActive.Load(); cur > 0 {
		c.URLLCBearersActive.Add(^uint64(0))
	}
}

// OnURLLCFlowAdmitted — monotonic counter for URLLC flow admissions.
func (c *Counters) OnURLLCFlowAdmitted(n int) {
	if c == nil || n <= 0 {
		return
	}
	c.URLLCFlowsTotal.Add(uint64(n))
}

// OnPDCPDuplicationArmed / Cleared — gauge for active duplication
// policies (RequestDuplication / ClearDuplication).
func (c *Counters) OnPDCPDuplicationArmed() {
	if c == nil {
		return
	}
	c.URLLCPDCPDuplicationActive.Add(1)
}
func (c *Counters) OnPDCPDuplicationCleared() {
	if c == nil {
		return
	}
	if cur := c.URLLCPDCPDuplicationActive.Load(); cur > 0 {
		c.URLLCPDCPDuplicationActive.Add(^uint64(0))
	}
}

// OnARPPreemption — monotonic counter for AdmitUEWithARP evictions.
func (c *Counters) OnARPPreemption() {
	if c == nil {
		return
	}
	c.ARPPreemptionsTotal.Add(1)
}

// ───── FSM error counters ────────────────────────────────────────

func (c *Counters) OnF1APUeFSMError() {
	if c == nil {
		return
	}
	c.F1APUeFSMErrors.Add(1)
}
func (c *Counters) OnNGAPUeFSMError() {
	if c == nil {
		return
	}
	c.NGAPUeFSMErrors.Add(1)
}
func (c *Counters) OnE1APBearerFSMError() {
	if c == nil {
		return
	}
	c.E1APBearerFSMErrors.Add(1)
}
func (c *Counters) OnE2APSubFSMError() {
	if c == nil {
		return
	}
	c.E2APSubFSMErrors.Add(1)
}
func (c *Counters) OnXnAPHoFSMError() {
	if c == nil {
		return
	}
	c.XnAPHoFSMErrors.Add(1)
}

// ───── E2SM-RC dispatch counters ─────────────────────────────────

func (c *Counters) OnRCControlReceived() {
	if c == nil {
		return
	}
	c.RCControlReceived.Add(1)
}
func (c *Counters) OnRCControlAcked() {
	if c == nil {
		return
	}
	c.RCControlAcked.Add(1)
}
func (c *Counters) OnRCControlRejected() {
	if c == nil {
		return
	}
	c.RCControlRejected.Add(1)
}
func (c *Counters) OnRCHandoverTriggered() {
	if c == nil {
		return
	}
	c.RCHandoverTriggered.Add(1)
}
func (c *Counters) OnRCQoSModified() {
	if c == nil {
		return
	}
	c.RCQoSModified.Add(1)
}
func (c *Counters) OnRCCHOPrepRequested() {
	if c == nil {
		return
	}
	c.RCCHOPrepRequested.Add(1)
}

// ───── CHO counters (TS 38.331 clause 5.3.5.13) ─────────────────

func (c *Counters) OnCHOPrepStarted(n int) {
	if c == nil || n <= 0 {
		return
	}
	c.CHOPrepStarted.Add(uint64(n))
}
func (c *Counters) OnCHOCandidateReady() {
	if c == nil {
		return
	}
	c.CHOCandidatesReady.Add(1)
}
func (c *Counters) OnCHOExecutionTriggered() {
	if c == nil {
		return
	}
	c.CHOExecutionTriggered.Add(1)
}
func (c *Counters) OnCHOSiblingCancelled() {
	if c == nil {
		return
	}
	c.CHOSiblingsCancelled.Add(1)
}
func (c *Counters) OnCHOExpired(n int) {
	if c == nil || n <= 0 {
		return
	}
	c.CHOExpired.Add(uint64(n))
}
func (c *Counters) OnCHOError() {
	if c == nil {
		return
	}
	c.CHOErrors.Add(1)
}

// ───── MIoT counters (TS 23.501 clause 5.15.2) ──────────────────

func (c *Counters) OnMIoTBearerActive() {
	if c == nil {
		return
	}
	c.MIoTBearersActive.Add(1)
}
func (c *Counters) OnMIoTBearerReleased() {
	if c == nil {
		return
	}
	if cur := c.MIoTBearersActive.Load(); cur > 0 {
		c.MIoTBearersActive.Add(^uint64(0))
	}
}
func (c *Counters) OnMIoTFlowAdmitted(n int) {
	if c == nil || n <= 0 {
		return
	}
	c.MIoTFlowsTotal.Add(uint64(n))
}
func (c *Counters) OnRedCapUEAdmitted() {
	if c == nil {
		return
	}
	c.RedCapUEsActive.Add(1)
}
func (c *Counters) OnRedCapUEReleased() {
	if c == nil {
		return
	}
	if cur := c.RedCapUEsActive.Load(); cur > 0 {
		c.RedCapUEsActive.Add(^uint64(0))
	}
}

// ───── Slice admission counters ──────────────────────────────────

func (c *Counters) OnSliceUERejected() {
	if c == nil {
		return
	}
	c.SliceUERejected.Add(1)
}
func (c *Counters) OnSliceFlowsRejected() {
	if c == nil {
		return
	}
	c.SliceFlowsRejected.Add(1)
}
func (c *Counters) OnSliceGBRRejected() {
	if c == nil {
		return
	}
	c.SliceGBRRejected.Add(1)
}
func (c *Counters) OnDLDataPagingTrigger() {
	if c == nil {
		return
	}
	c.DLDataPagingTriggers.Add(1)
}
func (c *Counters) OnRANPagingSent() {
	if c == nil {
		return
	}
	c.RANPagingSent.Add(1)
}
func (c *Counters) OnXnCounterCheckMismatch() {
	if c == nil {
		return
	}
	c.XnCounterCheckMismatch.Add(1)
}
func (c *Counters) OnSliceBearersRejected() {
	if c == nil {
		return
	}
	c.SliceBearersRejected.Add(1)
}

// SetAssociation sets one interface's connectivity flag.
func (c *Counters) SetAssociation(iface string, up bool) {
	if c == nil {
		return
	}
	val := uint64(0)
	if up {
		val = 1
	}
	switch iface {
	case "ng":
		c.NGAssociationUp.Store(val)
	case "xn":
		c.XnAssociationUp.Store(val)
	case "f1":
		c.F1AssociationUp.Store(val)
	case "e1":
		c.E1AssociationUp.Store(val)
	case "e2":
		c.E2AssociationUp.Store(val)
	}
}

// Snapshot returns the read view. Cheap — one atomic load per
// counter.
func (c *Counters) Snapshot() map[string]uint64 {
	if c == nil {
		return map[string]uint64{}
	}
	return map[string]uint64{
		"RRCConnEstabAttempts":       c.RRCConnEstabAttempts.Load(),
		"RRCConnEstabSuccess":        c.RRCConnEstabSuccess.Load(),
		"RRCConnEstabFailures":       c.RRCConnEstabFailures.Load(),
		"RRCConnActive":              c.RRCConnActive.Load(),
		"HOAttempts":                 c.HOAttempts.Load(),
		"HOSuccess":                  c.HOSuccess.Load(),
		"HOFailures":                 c.HOFailures.Load(),
		"HOCancelled":                c.HOCancelled.Load(),
		"NGAssociationUp":            c.NGAssociationUp.Load(),
		"XnAssociationUp":            c.XnAssociationUp.Load(),
		"F1AssociationUp":            c.F1AssociationUp.Load(),
		"E1AssociationUp":            c.E1AssociationUp.Load(),
		"E2AssociationUp":            c.E2AssociationUp.Load(),
		"URLLCBearersActive":         c.URLLCBearersActive.Load(),
		"URLLCFlowsTotal":            c.URLLCFlowsTotal.Load(),
		"URLLCPDCPDuplicationActive": c.URLLCPDCPDuplicationActive.Load(),
		"ARPPreemptionsTotal":        c.ARPPreemptionsTotal.Load(),
		"F1APUeFSMErrors":            c.F1APUeFSMErrors.Load(),
		"NGAPUeFSMErrors":            c.NGAPUeFSMErrors.Load(),
		"E1APBearerFSMErrors":        c.E1APBearerFSMErrors.Load(),
		"E2APSubFSMErrors":           c.E2APSubFSMErrors.Load(),
		"XnAPHoFSMErrors":            c.XnAPHoFSMErrors.Load(),
		"RCControlReceived":          c.RCControlReceived.Load(),
		"RCControlAcked":             c.RCControlAcked.Load(),
		"RCControlRejected":          c.RCControlRejected.Load(),
		"RCHandoverTriggered":        c.RCHandoverTriggered.Load(),
		"RCQoSModified":              c.RCQoSModified.Load(),
		"RCCHOPrepRequested":         c.RCCHOPrepRequested.Load(),
		"CHOPrepStarted":             c.CHOPrepStarted.Load(),
		"CHOCandidatesReady":         c.CHOCandidatesReady.Load(),
		"CHOExecutionTriggered":      c.CHOExecutionTriggered.Load(),
		"CHOSiblingsCancelled":       c.CHOSiblingsCancelled.Load(),
		"CHOExpired":                 c.CHOExpired.Load(),
		"CHOErrors":                  c.CHOErrors.Load(),
		"MIoTBearersActive":          c.MIoTBearersActive.Load(),
		"MIoTFlowsTotal":             c.MIoTFlowsTotal.Load(),
		"RedCapUEsActive":            c.RedCapUEsActive.Load(),
		"SliceUERejected":            c.SliceUERejected.Load(),
		"SliceFlowsRejected":         c.SliceFlowsRejected.Load(),
		"SliceBearersRejected":       c.SliceBearersRejected.Load(),
		"SliceGBRRejected":           c.SliceGBRRejected.Load(),
		"DLDataPagingTriggers":       c.DLDataPagingTriggers.Load(),
		"RANPagingSent":              c.RANPagingSent.Load(),
		"XnCounterCheckMismatch":     c.XnCounterCheckMismatch.Load(),
	}
}
