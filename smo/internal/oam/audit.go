// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"net/http"
	"sync"
	"time"
)

// AuditRecord — one decision recorded in the audit trail.
//
// `Action`   — short verb, e.g. "a1.policy.put", "nfo.deploy.create".
// `Actor`    — who initiated the change (rApp name, operator, "smo").
// `Target`   — what got changed (policy id, deployment id, …).
// `Outcome`  — "ok", "denied", "failed", …
// `Detail`   — optional human-readable detail; not parsed.
type AuditRecord struct {
	At      time.Time `json:"at"`
	Action  string    `json:"action"`
	Actor   string    `json:"actor"`
	Target  string    `json:"target,omitempty"`
	Outcome string    `json:"outcome"`
	Detail  string    `json:"detail,omitempty"`
}

// Audit is an append-only ring buffer of decisions. Out of scope:
// disk persistence + remote sink (Loki / VES); that hangs off Record
// via the hook chain when needed.
type Audit struct {
	mu    sync.RWMutex
	buf   []AuditRecord
	cap   int
	head  int
	full  bool
	hooks []func(AuditRecord)
}

// NewAudit returns an Audit with `cap` slots in the ring buffer.
func NewAudit(cap int) *Audit {
	return &Audit{
		buf: make([]AuditRecord, cap),
		cap: cap,
	}
}

// AddHook installs a callback invoked synchronously on every record.
// Hooks must not block.
func (a *Audit) AddHook(fn func(AuditRecord)) {
	a.mu.Lock()
	a.hooks = append(a.hooks, fn)
	a.mu.Unlock()
}

// Record appends one entry; oldest is overwritten on overflow.
func (a *Audit) Record(rec AuditRecord) {
	if rec.At.IsZero() {
		rec.At = time.Now()
	}
	a.mu.Lock()
	a.buf[a.head] = rec
	a.head++
	if a.head >= a.cap {
		a.head = 0
		a.full = true
	}
	hooks := a.hooks
	a.mu.Unlock()
	for _, h := range hooks {
		h(rec)
	}
}

// Snapshot returns a copy in chronological order.
func (a *Audit) Snapshot() []AuditRecord {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.full {
		out := make([]AuditRecord, a.head)
		copy(out, a.buf[:a.head])
		return out
	}
	out := make([]AuditRecord, 0, a.cap)
	out = append(out, a.buf[a.head:]...)
	out = append(out, a.buf[:a.head]...)
	return out
}

// ServeHTTP exposes the audit ring as JSON.
func (a *Audit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.Snapshot())
}
