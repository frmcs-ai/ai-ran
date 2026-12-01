// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rc

import (
	"fmt"
	"sync"
)

// SliceQuotaSink is where RC's Style-2 Slice-level PRB quota goes: the
// scheduler's slice policy.
type SliceQuotaSink interface {
	SetSlicePRBQuota(quotas []SlicePRBQuota) error
}

// DRBQoSSink is where RC's Style-1 DRB QoS Configuration goes: the
// scheduler's logical-channel priority.
type DRBQoSSink interface {
	SetDRBFiveQI(ueID uint32, drbID uint8, fiveQI uint8) error
}

// HandoverPrepper is where RC's Style-3 Connected-Mode Mobility lands.
type HandoverPrepper interface {
	PrepareHandover(ueID uint32, targetCellID uint64) error
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// HostDispatcher composes the three RC action surfaces into a single
// `Dispatcher`. A nil surface returns an error, which produces RIC
// Control Failure; acknowledgement therefore means an owner acted.
type HostDispatcher struct {
	log Logger

	mu        sync.Mutex
	slices    SliceQuotaSink
	qos       DRBQoSSink
	handover  HandoverPrepper
	admission AdmissionPolicySink
	dual      DualConnectivitySink
}

// NewHostDispatcher constructs a HostDispatcher with all surfaces nil.
func NewHostDispatcher(log Logger) *HostDispatcher {
	return &HostDispatcher{log: log}
}

// SetSliceSink wires the Style-2 surface.
func (h *HostDispatcher) SetSliceSink(s SliceQuotaSink) {
	h.mu.Lock()
	h.slices = s
	h.mu.Unlock()
}

// SetDRBQoSSink wires the Style-1 surface.
func (h *HostDispatcher) SetDRBQoSSink(q DRBQoSSink) {
	h.mu.Lock()
	h.qos = q
	h.mu.Unlock()
}

// SetHandover wires the handover prep surface.
func (h *HostDispatcher) SetHandover(p HandoverPrepper) {
	h.mu.Lock()
	h.handover = p
	h.mu.Unlock()
}

// SetDRBFiveQI implements rc.Dispatcher.
func (h *HostDispatcher) SetDRBFiveQI(ueID uint32, drbID uint8, fiveQI uint8) error {
	h.mu.Lock()
	q := h.qos
	h.mu.Unlock()
	if q == nil {
		return fmt.Errorf("rc: DRB QoS sink is unavailable")
	}
	if err := q.SetDRBFiveQI(ueID, drbID, fiveQI); err != nil {
		return err
	}
	h.log.Infof("[rc] DRB QoS applied: ue=%d drb=%d 5qi=%d", ueID, drbID, fiveQI)
	return nil
}

// SetSlicePRBQuota implements rc.Dispatcher.
func (h *HostDispatcher) SetSlicePRBQuota(quotas []SlicePRBQuota) error {
	h.mu.Lock()
	s := h.slices
	h.mu.Unlock()
	if s == nil {
		return fmt.Errorf("rc: slice policy sink is unavailable")
	}
	for _, q := range quotas {
		if q.MinPct > 100 || q.MaxPct > 100 || q.DedicatedPct > 100 {
			return fmt.Errorf("rc: slice %d ratios must be in 0..100", q.SST)
		}
	}
	if err := s.SetSlicePRBQuota(quotas); err != nil {
		return err
	}
	h.log.Infof("[rc] slice PRB quota applied to %d S-NSSAI(s)", len(quotas))
	return nil
}

// PrepareHandover implements rc.Dispatcher.
func (h *HostDispatcher) PrepareHandover(ueID uint32, targetCellID uint64) error {
	h.mu.Lock()
	hov := h.handover
	h.mu.Unlock()
	if hov != nil {
		return hov.PrepareHandover(ueID, targetCellID)
	}
	return fmt.Errorf("rc: target-preserving handover handler is unavailable")
}

// AdmissionPolicySink is the optional sink for Style-4 Radio Access
// Control. Production wires this to rrm.Cell.Reconfigure(MaxUEs).
type AdmissionPolicySink interface {
	SetMaxUEs(maxUEs uint32) error
}

// DualConnectivitySink is the optional sink for Style-5 Dual
// Connectivity Control. Most single-RAT DU builds leave this nil.
type DualConnectivitySink interface {
	BindSecondaryCellGroup(ueID, scgID uint32) error
}

// SetAdmissionSink wires the Style-4 sink.
func (h *HostDispatcher) SetAdmissionSink(a AdmissionPolicySink) {
	h.mu.Lock()
	h.admission = a
	h.mu.Unlock()
}

// SetDualConnectivitySink wires the Style-5 sink.
func (h *HostDispatcher) SetDualConnectivitySink(d DualConnectivitySink) {
	h.mu.Lock()
	h.dual = d
	h.mu.Unlock()
}

// SetAdmissionPolicy implements rc.Dispatcher (Style 4).
func (h *HostDispatcher) SetAdmissionPolicy(maxUEs uint32) error {
	h.mu.Lock()
	a := h.admission
	h.mu.Unlock()
	if a != nil {
		return a.SetMaxUEs(maxUEs)
	}
	return fmt.Errorf("rc: admission policy sink is unavailable")
}

// SetDualConnectivity implements rc.Dispatcher (Style 5).
func (h *HostDispatcher) SetDualConnectivity(ueID, scgID uint32) error {
	h.mu.Lock()
	d := h.dual
	h.mu.Unlock()
	if d != nil {
		return d.BindSecondaryCellGroup(ueID, scgID)
	}
	return fmt.Errorf("rc: dual-connectivity sink is unavailable")
}
