// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nonrtric

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/a1"
)

// loopState tracks per-(RIC, policy) enforcement history so the closed
// loop can re-evaluate when an enforcement degrades.
type loopState struct {
	mu       sync.Mutex
	last     map[string]a1.PolicyStatusEvent // keyed by ric|type|policy
	failures map[string]int                  // consecutive NOT_ENFORCED count
}

func newLoopState() *loopState {
	return &loopState{
		last:     make(map[string]a1.PolicyStatusEvent),
		failures: make(map[string]int),
	}
}

func loopKey(ric string, ev a1.PolicyStatusEvent) string {
	return loopKeyParts(ric, ev.TypeID, ev.PolicyID)
}

func loopKeyParts(ric, typeID, policyID string) string {
	return ric + "|" + typeID + "|" + policyID
}

// splitLoopKey reverses loopKeyParts.
func splitLoopKey(k string) (ric, typeID, policyID string) {
	parts := strings.SplitN(k, "|", 3)
	for len(parts) < 3 {
		parts = append(parts, "")
	}
	return parts[0], parts[1], parts[2]
}

// PolicyStatus is the dashboard projection of one (RIC, policy) status
// entry: the last PolicyStatusObject observed and the failure streak.
type PolicyStatus struct {
	RICURL           string
	TypeID           string
	PolicyID         string
	EnforceStatus    string
	EnforceReason    string
	StatusAt         time.Time
	ConsecutiveFails int
}

// StatusSnapshot returns the last known status per (RIC, policy)
// observed since boot, sorted by RIC, type, policy.
func (l *loopState) StatusSnapshot() []PolicyStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]PolicyStatus, 0, len(l.last))
	for key, ev := range l.last {
		ric, _, _ := splitLoopKey(key)
		out = append(out, PolicyStatus{
			RICURL:           ric,
			TypeID:           ev.TypeID,
			PolicyID:         ev.PolicyID,
			EnforceStatus:    ev.EnforceStatus,
			EnforceReason:    ev.EnforceReason,
			StatusAt:         ev.StatusAt,
			ConsecutiveFails: l.failures[key],
		})
	}
	sortStatuses(out)
	return out
}

func sortStatuses(out []PolicyStatus) {
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && statusLess(out[j], out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
}

func statusLess(a, b PolicyStatus) bool {
	if a.RICURL != b.RICURL {
		return a.RICURL < b.RICURL
	}
	if a.TypeID != b.TypeID {
		return a.TypeID < b.TypeID
	}
	return a.PolicyID < b.PolicyID
}

func (l *loopState) forget(typeID, policyID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key := range l.last {
		if _, t, p := splitLoopKey(key); t == typeID && p == policyID {
			delete(l.last, key)
			delete(l.failures, key)
		}
	}
}

// onPolicyStatusClosedLoop records one PolicyStatusObject for a policy
// and, when it turned NOT_ENFORCED for the configured number of
// consecutive observations, triggers a re-realisation of the intents.
func (f *Framework) onPolicyStatusClosedLoop(ctx context.Context, ricURL string, ev a1.PolicyStatusEvent) {
	key := loopKey(ricURL, ev)
	f.loop.mu.Lock()
	prev, hadPrev := f.loop.last[key]
	f.loop.last[key] = ev
	if ev.EnforceStatus == a1.EnforceStatusNotEnforced {
		f.loop.failures[key]++
	} else {
		f.loop.failures[key] = 0
	}
	fails := f.loop.failures[key]
	f.loop.mu.Unlock()

	if !hadPrev || prev.EnforceStatus == ev.EnforceStatus {
		return
	}
	if ev.EnforceStatus == a1.EnforceStatusNotEnforced && fails >= f.cfg.ClosedLoopFailureThreshold {
		f.log.Warnf("[nonrtric] closed-loop: %s/%s on %s NOT_ENFORCED (%s) for %d observations — re-realising intents",
			ev.TypeID, ev.PolicyID, ricURL, ev.EnforceReason, fails)
		go f.reconcileOnce(ctx)
	}
}

// startStatusGarbage prunes loopState entries older than the retention.
func (f *Framework) startStatusGarbage(ctx context.Context) {
	go func() {
		t := time.NewTicker(f.cfg.StatusGCInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-f.stopCh:
				return
			case <-t.C:
				cutoff := time.Now().Add(-f.cfg.StatusRetention)
				f.loop.mu.Lock()
				for k, ev := range f.loop.last {
					if ev.StatusAt.Before(cutoff) {
						delete(f.loop.last, k)
						delete(f.loop.failures, k)
					}
				}
				f.loop.mu.Unlock()
			}
		}
	}()
}
