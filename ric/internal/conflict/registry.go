// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package conflict

import (
	"fmt"
	"sync"
	"time"
)

// Config contains Near-RT RIC conflict-mitigation runtime policy. The local
// O-RAN.WG3.TR.ConMit-R004-v01.00 source is an informative Technical Report;
// selected durations and capacities therefore remain local operator policy.
type Config struct {
	IncumbencyTTL       time.Duration `yaml:"incumbency_ttl"`
	SweepInterval       time.Duration `yaml:"sweep_interval"`
	HistoryEntries      int           `yaml:"history_entries"`
	HistoryDefaultLimit int           `yaml:"history_default_limit"`
	HistoryMaxLimit     int           `yaml:"history_max_limit"`
}

// Validate rejects omitted policy instead of silently inventing runtime
// values in the RIC process.
func (c Config) Validate() error {
	if c.IncumbencyTTL <= 0 {
		return fmt.Errorf("conflict: incumbency_ttl must be > 0")
	}
	if c.SweepInterval <= 0 {
		return fmt.Errorf("conflict: sweep_interval must be > 0")
	}
	if c.HistoryEntries <= 0 {
		return fmt.Errorf("conflict: history_entries must be > 0")
	}
	if c.HistoryDefaultLimit <= 0 || c.HistoryDefaultLimit > c.HistoryEntries {
		return fmt.Errorf("conflict: history_default_limit must be in [1, history_entries]")
	}
	if c.HistoryMaxLimit < c.HistoryDefaultLimit || c.HistoryMaxLimit > c.HistoryEntries {
		return fmt.Errorf("conflict: history_max_limit must be in [history_default_limit, history_entries]")
	}
	return nil
}

// Logger is the minimal logger contract.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

// Action is one xApp's proposed control action on a specific RAN
// parameter. xApps submit them via Registry.Propose; the Resolver
// picks a winner. The Param key is the conflict scope (e.g.
// "slice:1:prb-ratio", "ue:42:qos-pri", "cell:00f110:handover-thr").
type Action struct {
	Param       string // conflict-scope key
	XApp        string // submitting xApp's logical name
	Priority    uint8  // 0 = lowest, 255 = highest
	Value       any    // opaque payload — the action body the xApp wants
	SubmittedAt time.Time
}

// Outcome is what Resolve emits per Param after evaluation.
type Outcome struct {
	Param  string
	Winner Action
	Loser  []Action // actions that lost the conflict
}

// Registry collects pending actions per Param and lets the Resolver
// pick a winner. The simple in-memory implementation supports
// priority-based resolution with timestamp tiebreak (older wins).
type Registry struct {
	mu      sync.Mutex
	log     Logger
	pending map[string][]Action
	// ttl bounds how long an incumbent holds a Param without being
	// refreshed. A crashed or silent xApp's action would otherwise
	// block every lower-priority challenger forever; once ttl passes
	// the incumbent is treated as absent (self-healing).
	ttl     time.Duration
	expired uint64 // incumbents dropped by ttl expiry (observability)
	// history is a bounded ring of Decide outcomes — every contested
	// proposal becomes one HistoryEntry so the dashboard can show
	// "which xApp lost to whom on what parameter". Bounded to keep
	// long-lived RICs from accumulating unbounded state.
	history  []HistoryEntry
	hCap     int
	hHead    int
	hDefault int
	hMax     int
	hLen     int
}

// HistoryEntry records one conflict decision from Decide().
type HistoryEntry struct {
	At        time.Time `json:"at"`
	Param     string    `json:"param"`
	Winner    Action    `json:"winner"`
	Displaced *Action   `json:"displaced,omitempty"` // when contested
	Won       bool      `json:"won"`                 // proposed action won
}

func NewRegistry(cfg Config, log Logger) (*Registry, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Registry{
		log:      log,
		pending:  make(map[string][]Action),
		ttl:      cfg.IncumbencyTTL,
		history:  make([]HistoryEntry, cfg.HistoryEntries),
		hCap:     cfg.HistoryEntries,
		hDefault: cfg.HistoryDefaultLimit,
		hMax:     cfg.HistoryMaxLimit,
	}, nil
}

// HistoryLimits returns the configured default and maximum HTTP query limits.
func (r *Registry) HistoryLimits() (int, int) { return r.hDefault, r.hMax }

// Expired reports how many incumbents were dropped by ttl expiry.
func (r *Registry) Expired() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.expired
}

// History returns the most-recent N decisions in chronological order
// (oldest first). Snapshot — caller-owned slice.
func (r *Registry) History(maxN int) []HistoryEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.hLen
	if maxN > 0 && maxN < n {
		n = maxN
	}
	if n == 0 {
		return nil
	}
	out := make([]HistoryEntry, n)
	start := (r.hHead - n + r.hCap) % r.hCap
	for i := 0; i < n; i++ {
		out[i] = r.history[(start+i)%r.hCap]
	}
	return out
}

func (r *Registry) recordHistoryLocked(ev HistoryEntry) {
	if r.hCap == 0 {
		return
	}
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	r.history[r.hHead] = ev
	r.hHead = (r.hHead + 1) % r.hCap
	if r.hLen < r.hCap {
		r.hLen++
	}
}

// Propose adds an action to the per-Param queue. If a higher-priority
// action is already pending for the same Param the function logs a
// warning but still records the new one — Resolve picks the winner.
func (r *Registry) Propose(a Action) {
	if a.SubmittedAt.IsZero() {
		a.SubmittedAt = time.Now()
	}
	r.mu.Lock()
	r.pending[a.Param] = append(r.pending[a.Param], a)
	r.mu.Unlock()
}

// Decide returns true when `a` wins the Param against the current
// incumbent. The displaced incumbent (if any) is surfaced so the
// caller can revoke its RAN action. On a win, `a` becomes the sole
// incumbent for the Param; on a loss the incumbent is unchanged.
//
// "Incumbent" is the last action that won this Param, not merely the
// last one proposed — so a low-priority challenger that already lost
// cannot become the comparison baseline for the next challenger. A
// stale incumbent (older than ttl) is treated as absent, so a silent
// or crashed xApp cannot hold a Param indefinitely.
func (r *Registry) Decide(a Action) (winner bool, displaced *Action) {
	if a.SubmittedAt.IsZero() {
		a.SubmittedAt = time.Now()
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	inc := r.liveIncumbentLocked(a.Param, a.SubmittedAt)
	if inc == nil {
		r.pending[a.Param] = []Action{a}
		r.recordHistoryLocked(HistoryEntry{Param: a.Param, Winner: a, Won: true})
		return true, nil
	}
	switch {
	case a.Priority > inc.Priority:
		r.pending[a.Param] = []Action{a} // a supersedes the incumbent
		r.recordHistoryLocked(HistoryEntry{Param: a.Param, Winner: a, Displaced: inc, Won: true})
		return true, inc
	case a.Priority < inc.Priority:
		r.log.Warnf("[conflict] %s: xApp=%s pri=%d refused — incumbent xApp=%s pri=%d",
			a.Param, a.XApp, a.Priority, inc.XApp, inc.Priority)
		r.recordHistoryLocked(HistoryEntry{Param: a.Param, Winner: *inc, Displaced: &a, Won: false})
		return false, inc
	default:
		// Equal priority — first-writer wins (incumbent stays).
		r.recordHistoryLocked(HistoryEntry{Param: a.Param, Winner: *inc, Displaced: &a, Won: false})
		return false, inc
	}
}

// liveIncumbentLocked returns the current non-expired incumbent for
// param, or nil when there is none or it has aged past ttl. An
// expired incumbent is dropped in passing (self-healing) and counted.
func (r *Registry) liveIncumbentLocked(param string, now time.Time) *Action {
	actions := r.pending[param]
	if len(actions) == 0 {
		return nil
	}
	inc := actions[len(actions)-1] // the stored winner
	if now.Sub(inc.SubmittedAt) >= r.ttl {
		delete(r.pending, param)
		r.expired++
		return nil
	}
	return &inc
}

// Release drops every Param held by xApp — called when the xApp
// unregisters or its association drops, so a departing controller
// frees its incumbencies instead of blocking others until ttl.
// Returns the number of Params released.
func (r *Registry) Release(xApp string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for param, actions := range r.pending {
		if len(actions) > 0 && actions[len(actions)-1].XApp == xApp {
			delete(r.pending, param)
			n++
		}
	}
	if n > 0 {
		r.log.Infof("[conflict] released %d Param(s) held by xApp=%s", n, xApp)
	}
	return n
}

// Pending returns a snapshot of pending actions for observability.
func (r *Registry) Pending() map[string][]Action {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string][]Action, len(r.pending))
	for k, v := range r.pending {
		cp := make([]Action, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}

// Sweep removes pending actions older than the configured incumbency TTL.
// Called at the configured cadence so long-lived RICs do not retain dead state.
func (r *Registry) Sweep() int {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	removed := 0
	for param, actions := range r.pending {
		kept := actions[:0]
		for _, a := range actions {
			if now.Sub(a.SubmittedAt) < r.ttl {
				kept = append(kept, a)
			} else {
				removed++
			}
		}
		if len(kept) == 0 {
			delete(r.pending, param)
		} else {
			r.pending[param] = kept
		}
	}
	return removed
}

// Resolve walks every Param with pending actions, picks a winner per
// the configured policy (priority desc, then submittedAt asc), and
// returns the outcomes. Resolved Params are cleared from the queue.
func (r *Registry) Resolve() []Outcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Outcome
	for param, actions := range r.pending {
		if len(actions) == 0 {
			continue
		}
		winner := actions[0]
		for _, a := range actions[1:] {
			if a.Priority > winner.Priority ||
				(a.Priority == winner.Priority && a.SubmittedAt.Before(winner.SubmittedAt)) {
				winner = a
			}
		}
		losers := make([]Action, 0, len(actions)-1)
		for _, a := range actions {
			if a != winner {
				losers = append(losers, a)
			}
		}
		if len(losers) > 0 {
			r.log.Infof("[conflict] %s: %d xApps competed, winner=%s pri=%d",
				param, len(actions), winner.XApp, winner.Priority)
		}
		out = append(out, Outcome{Param: param, Winner: winner, Loser: losers})
		delete(r.pending, param)
	}
	return out
}
