// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package up

import "sync/atomic"

// CounterSnapshot is the read view of the CU-UP runtime counters.
// Names are identifiers in the local E2SM-KPM measurement catalogue so the
// service-model source can publish them without renaming. The values and
// labels are implementation-owned unless a checked-in schema states otherwise.
type CounterSnapshot map[string]uint64

// Counters is the writable runtime view the C user-plane updates
// (via cgo) and the KPM source reads. Each leaf is an atomic uint64
// so the reader sees a consistent value without a global lock.
//
// Today the C bridge isn't pushing real values yet — the GTP-U +
// PDCP counters surface through the in-Go BearerHandler bookkeeping
// in bearer_handler.go (TEID assigns, bearer adds) and through the
// runtime's keepalive miss counter. As the C side exposes more
// callbacks, additional fields land here without changing the
// reader contract.
type Counters struct {
	// GTP-U N3 (toward UPF) — packet counts. Real bytes will land
	// when the C bridge exposes the underlying NIC stats; today we
	// track bookkeeping-visible increments only.
	N3RxPackets atomic.Uint64
	N3TxPackets atomic.Uint64

	// GTP-U F1-U (toward DU) — packet counts.
	F1URxPackets atomic.Uint64
	F1UTxPackets atomic.Uint64

	// Bearer / DRB state.
	BearersActive        atomic.Uint64 // live count, updated by BearerHandler
	BearersAddedTotal    atomic.Uint64
	BearersReleasedTotal atomic.Uint64

	// GTP-U path supervision uses the Echo Request/Response messages in the
	// checked-in TS 29.281 clauses 7.2.1 and 7.2.2. The C bridge bumps this
	// when a reply misses the configured supervision threshold.
	GTPUKeepaliveMisses atomic.Uint64

	// PDCP — deciphered SDU count + integrity-check failures, both
	// CU-UP scope per TS 38.323. Surfaces when the C PDCP loop
	// pushes counter updates.
	PdcpSDUsDl      atomic.Uint64
	PdcpSDUsUl      atomic.Uint64
	PdcpMACFailures atomic.Uint64
}

// OnGTPUKeepaliveMiss is the callback the C bridge invokes when an
// outstanding Echo Request goes unanswered past
// keepalive_miss_threshold * keepalive_echo_period_ms. The Go side bumps
// the FM-visible counter; the FM correlator / VES forwarder owns
// turning that into an alarm. Safe for concurrent use; the C
// layer calls this from its own thread.
func (c *Counters) OnGTPUKeepaliveMiss() {
	if c == nil {
		return
	}
	c.GTPUKeepaliveMisses.Add(1)
}

// OnN3RxPacket / OnN3TxPacket / OnF1URxPacket / OnF1UTxPacket are
// per-packet bump hooks the C user-plane invokes after frame
// validation succeeds. Each is one atomic add — cheap enough to
// call on the data path. The C bridge may also batch and pass
// `n` directly; the variadic form supports either pattern.
func (c *Counters) OnN3RxPacket(n ...uint64) {
	if c == nil {
		return
	}
	c.N3RxPackets.Add(sum(n))
}
func (c *Counters) OnN3TxPacket(n ...uint64) {
	if c == nil {
		return
	}
	c.N3TxPackets.Add(sum(n))
}
func (c *Counters) OnF1URxPacket(n ...uint64) {
	if c == nil {
		return
	}
	c.F1URxPackets.Add(sum(n))
}
func (c *Counters) OnF1UTxPacket(n ...uint64) {
	if c == nil {
		return
	}
	c.F1UTxPackets.Add(sum(n))
}

// OnPdcpSDUDl / OnPdcpSDUUl / OnPdcpMACFailure — PDCP-layer
// callbacks per TS 38.323. SDU counts include decipher + integrity
// pass; MAC failure increments when the MAC-I check fails on either
// direction.
func (c *Counters) OnPdcpSDUDl(n ...uint64) {
	if c == nil {
		return
	}
	c.PdcpSDUsDl.Add(sum(n))
}
func (c *Counters) OnPdcpSDUUl(n ...uint64) {
	if c == nil {
		return
	}
	c.PdcpSDUsUl.Add(sum(n))
}
func (c *Counters) OnPdcpMACFailure(n ...uint64) {
	if c == nil {
		return
	}
	c.PdcpMACFailures.Add(sum(n))
}

func sum(xs []uint64) uint64 {
	if len(xs) == 0 {
		return 1
	}
	var s uint64
	for _, x := range xs {
		s += x
	}
	return s
}

// Snapshot returns the read view as a plain map so it matches the
// CounterSource contract any KPM Handler / VES PM writer expects.
// Cheap — one atomic load per counter. Safe to call concurrently
// with writes.
func (c *Counters) Snapshot() map[string]uint64 {
	return map[string]uint64{
		"N3RxPackets":          c.N3RxPackets.Load(),
		"N3TxPackets":          c.N3TxPackets.Load(),
		"F1URxPackets":         c.F1URxPackets.Load(),
		"F1UTxPackets":         c.F1UTxPackets.Load(),
		"BearersActive":        c.BearersActive.Load(),
		"BearersAddedTotal":    c.BearersAddedTotal.Load(),
		"BearersReleasedTotal": c.BearersReleasedTotal.Load(),
		"GTPUKeepaliveMisses":  c.GTPUKeepaliveMisses.Load(),
		"PdcpSDUsDl":           c.PdcpSDUsDl.Load(),
		"PdcpSDUsUl":           c.PdcpSDUsUl.Load(),
		"PdcpMACFailures":      c.PdcpMACFailures.Load(),
	}
}
