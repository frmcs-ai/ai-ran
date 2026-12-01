// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Ph 66 — RRM levers behind the previously-dormant control surfaces:
// the O1 NRCellDU administrativeState and the E2SM-RC Style-1 per-DRB
// QoS hint table.
package rrm

import "sync"

// SetAdminLocked applies the O1 administrativeState: a LOCKED cell
// admits no new UEs. The checked-in _3gpp-nr-nrm-nrcelldu.yang says
// this leaf grants or prohibits use of the cell through OAM services;
// _3gpp-common-yang-types.yang defines LOCKED as administratively
// prohibiting service. Existing UEs are not force-released here.
// Wired from the NETCONF applier and the webservice CM path.
func (c *Cell) SetAdminLocked(locked bool) {
	if locked {
		c.adminLocked.Store(1)
	} else {
		c.adminLocked.Store(0)
	}
}

// AdminLocked reports the current O1 administrative lock.
func (c *Cell) AdminLocked() bool { return c.adminLocked.Load() != 0 }

// ───── E2SM-RC Style-1 QoS hints ──────────────────────────────────

// QoSHint is one recorded Style-1 (Radio Bearer Control) priority
// hint. The DU records it, surfaces it on the dashboard/PM snapshot
// and consults it as an admission input; the scheduler-side weight
// application lands with per-LCH scheduler weights.
type QoSHint struct {
	UEID     uint32
	DRBID    uint8
	Priority uint8
}

type qosHintTable struct {
	mu       sync.Mutex
	capacity int
	hints    []QoSHint
}

// configureQoSHintCapacity installs the local memory/back-pressure policy for
// retained E2 control hints. The service-model payload does not prescribe a
// process-local retention bound, so deployment configuration must supply it.
func (c *Cell) configureQoSHintCapacity(entries int) {
	t := &c.qosHints
	t.mu.Lock()
	defer t.mu.Unlock()
	t.capacity = entries
	if entries <= 0 {
		t.hints = nil
		return
	}
	if len(t.hints) > entries {
		t.hints = append([]QoSHint(nil), t.hints[len(t.hints)-entries:]...)
	}
}

// RecordQoSHint stores (or replaces) the hint for (ue, drb). The
// table is bounded: when full, the oldest hint is evicted.
func (c *Cell) RecordQoSHint(ueID uint32, drbID uint8, priority uint8) {
	t := &c.qosHints
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.capacity <= 0 {
		return
	}
	for i := range t.hints {
		if t.hints[i].UEID == ueID && t.hints[i].DRBID == drbID {
			t.hints[i].Priority = priority
			return
		}
	}
	if len(t.hints) >= t.capacity {
		t.hints = t.hints[1:]
	}
	t.hints = append(t.hints, QoSHint{UEID: ueID, DRBID: drbID, Priority: priority})
}

// QoSHintFor resolves the recorded hint for (ue, drb); ok=false when
// none is recorded.
func (c *Cell) QoSHintFor(ueID uint32, drbID uint8) (uint8, bool) {
	t := &c.qosHints
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.hints {
		if t.hints[i].UEID == ueID && t.hints[i].DRBID == drbID {
			return t.hints[i].Priority, true
		}
	}
	return 0, false
}

// QoSHints snapshots the recorded hint table.
func (c *Cell) QoSHints() []QoSHint {
	t := &c.qosHints
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]QoSHint, len(t.hints))
	copy(out, t.hints)
	return out
}
