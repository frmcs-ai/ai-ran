// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nfo

import (
	"sync"
	"time"
)

// retryEntry tracks per-deployment-name failure history so the
// reconcile loop can apply exponential backoff and avoid spamming
// O-Cloud with a known-bad CreateDeployment.
type retryEntry struct {
	NextEligibleAt time.Time
	FailureCount   int
	LastError      string
}

type retryState struct {
	mu         sync.Mutex
	entries    map[string]*retryEntry
	initial    time.Duration
	maximum    time.Duration
	multiplier uint
}

func newRetryState(initial, maximum time.Duration, multiplier uint) *retryState {
	return &retryState{
		entries: make(map[string]*retryEntry),
		initial: initial, maximum: maximum, multiplier: multiplier,
	}
}

// eligible returns true if the name's backoff has elapsed.
func (r *retryState) eligible(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[name]
	if !ok {
		return true
	}
	return time.Now().After(e.NextEligibleAt)
}

// noteSuccess clears retry state on a successful operation.
func (r *retryState) noteSuccess(name string) {
	r.mu.Lock()
	delete(r.entries, name)
	r.mu.Unlock()
}

// noteFailure increments failure count + sets next-eligible-at via
// exponential backoff: 5s, 10s, 20s, 40s, ..., capped at 5min.
func (r *retryState) noteFailure(name string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[name]
	if !ok {
		e = &retryEntry{}
		r.entries[name] = e
	}
	e.FailureCount++
	backoff := r.initial
	for i := 1; i < e.FailureCount; i++ {
		backoff *= time.Duration(r.multiplier)
		if backoff > r.maximum {
			backoff = r.maximum
			break
		}
	}
	e.NextEligibleAt = time.Now().Add(backoff)
	e.LastError = err.Error()
}

// Snapshot returns a copy of the retry table for observability.
func (r *retryState) Snapshot() []retryEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]retryEntry, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, *e)
	}
	return out
}
