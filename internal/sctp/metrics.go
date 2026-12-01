// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import "sync/atomic"

// Metrics is the per-endpoint counter surface PM/dashboard scrape.
// Counters are atomic — safe to Read while writers are active.
type Metrics struct {
	BytesIn       atomic.Uint64
	BytesOut      atomic.Uint64
	FramesIn      atomic.Uint64
	FramesOut     atomic.Uint64
	RxBufferDrops atomic.Uint64
	TxBufferDrops atomic.Uint64
	WriteErrors   atomic.Uint64
	ReadErrors    atomic.Uint64
	Reconnects    atomic.Uint64
	Notifications atomic.Uint64
	// PPIDMismatches counts DATA rejected because the ancillary PPID was absent
	// or differed from the endpoint's explicit protocol binding.
	PPIDMismatches atomic.Uint64
	// AssociationRejects counts connections refused before protocol dispatch,
	// including passive capacity and mandatory socket-option failures.
	AssociationRejects atomic.Uint64
	// TruncatedReads counts inbound frames that exceeded the recv
	// buffer and were truncated (or required a buffer grow).
	TruncatedReads atomic.Uint64
	// PathFailovers counts rotations to another explicitly configured peer
	// path after a dial failure or association loss. TS 38.472 v19.0.0
	// clause 7 requires remote multi-homing support but does not prescribe
	// this implementation counter or retry order.
	PathFailovers atomic.Uint64
}

// MetricsSnapshot is the value-form for PM publishing.
type MetricsSnapshot struct {
	BytesIn            uint64
	BytesOut           uint64
	FramesIn           uint64
	FramesOut          uint64
	RxBufferDrops      uint64
	TxBufferDrops      uint64
	WriteErrors        uint64
	ReadErrors         uint64
	Reconnects         uint64
	Notifications      uint64
	PPIDMismatches     uint64
	AssociationRejects uint64
	TruncatedReads     uint64
	PathFailovers      uint64
}

// Snapshot atomically reads every counter.
func (m *Metrics) Snapshot() MetricsSnapshot {
	return MetricsSnapshot{
		BytesIn:            m.BytesIn.Load(),
		BytesOut:           m.BytesOut.Load(),
		FramesIn:           m.FramesIn.Load(),
		FramesOut:          m.FramesOut.Load(),
		RxBufferDrops:      m.RxBufferDrops.Load(),
		TxBufferDrops:      m.TxBufferDrops.Load(),
		WriteErrors:        m.WriteErrors.Load(),
		ReadErrors:         m.ReadErrors.Load(),
		Reconnects:         m.Reconnects.Load(),
		Notifications:      m.Notifications.Load(),
		PPIDMismatches:     m.PPIDMismatches.Load(),
		AssociationRejects: m.AssociationRejects.Load(),
		TruncatedReads:     m.TruncatedReads.Load(),
		PathFailovers:      m.PathFailovers.Load(),
	}
}
