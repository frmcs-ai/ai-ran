// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Pending-transaction correlation for non-UE-associated Class-1
// procedures, per TS 38.473 §8.1: "Unless explicitly indicated ...
// at any instance in time one protocol peer shall have a maximum of
// one ongoing F1AP procedure related to a certain UE" — but multiple
// *non-UE* Class-1 procedures may be in flight concurrently, and the
// Transaction ID IE (§9.3.1.23) is what associates a response with
// its request. Matching by procedure code alone (the pre-existing
// behaviour) is ambiguous the moment two same-type procedures
// overlap; this store keys every outstanding request by
// (procedureCode, transactionID) and rejects responses that don't
// correlate.
//
// Every entry also carries an explicitly configured local deadline.
// TS 38.473 §8.2.3.4 does not define a no-response timer. On expiry
// the entry is dropped and the optional onTimeout callback fires
// exactly once.

// txKey identifies one outstanding Class-1 request.
type txKey struct {
	Proc int64 // TS 38.473 §9.3.1.1 elementary-procedure code
	TxID int64 // TS 38.473 §9.3.1.23 Transaction ID (0..255)
}

// pendingTx is one tracked request.
type pendingTx struct {
	key       txKey
	deadline  time.Time
	onTimeout func()
	timer     *time.Timer
	dead      bool // guarded by txStore.mu; claims fire-vs-resolve race
}

// TxStats is the observability snapshot for the store.
type TxStats struct {
	Pending   uint64 // requests currently awaiting an outcome
	Matched   uint64 // responses correlated to a pending request
	Unknown   uint64 // responses with no matching (proc, txID) — logged + dropped
	Duplicate uint64 // requests re-using a still-pending (proc, txID)
	Timeouts  uint64 // requests that expired without a response
	Failed    uint64 // requests failed early (ErrorIndication / assoc loss)
}

// txStore is the per-association pending-transaction table.
// RWMutex-guarded, mirroring the other tables in this package.
type txStore struct {
	mu      sync.RWMutex
	pending map[txKey]*pendingTx

	matched   atomic.Uint64
	unknown   atomic.Uint64
	duplicate atomic.Uint64
	timeouts  atomic.Uint64
	failed    atomic.Uint64
}

func newTxStore() *txStore {
	return &txStore{pending: make(map[txKey]*pendingTx)}
}

// Track registers an outstanding request. timeout must be > 0; the
// onTimeout callback (optional) fires on its own goroutine when the
// deadline passes without Resolve/Fail. Returns an error when the
// same (proc, txID) is already pending — the caller allocated a
// duplicate transaction ID while the previous instance is in flight,
// which TS 38.473 §8.1 forbids.
func (s *txStore) Track(proc, txID int64, timeout time.Duration, onTimeout func()) error {
	k := txKey{Proc: proc, TxID: txID}
	s.mu.Lock()
	if _, ok := s.pending[k]; ok {
		s.mu.Unlock()
		s.duplicate.Add(1)
		return fmt.Errorf("transaction (proc=%d tx=%d) already pending", proc, txID)
	}
	e := &pendingTx{key: k, deadline: time.Now().Add(timeout), onTimeout: onTimeout}
	s.pending[k] = e
	s.mu.Unlock()

	e.timer = time.AfterFunc(timeout, func() {
		s.mu.Lock()
		live, ok := s.pending[k]
		if !ok || live != e || e.dead {
			s.mu.Unlock()
			return
		}
		e.dead = true
		delete(s.pending, k)
		s.mu.Unlock()
		s.timeouts.Add(1)
		if e.onTimeout != nil {
			e.onTimeout()
		}
	})
	return nil
}

// Resolve correlates an inbound response. Returns true when a
// pending (proc, txID) existed (entry removed, guard timer
// cancelled); false — and bumps the unknown counter — when the
// response matches nothing, i.e. an unknown, duplicate, or stale
// transaction ID (TS 38.473 §8.1 logical-error condition).
func (s *txStore) Resolve(proc, txID int64) bool {
	k := txKey{Proc: proc, TxID: txID}
	s.mu.Lock()
	e, ok := s.pending[k]
	if ok && !e.dead {
		e.dead = true
		delete(s.pending, k)
	} else {
		ok = false
	}
	s.mu.Unlock()
	if !ok {
		s.unknown.Add(1)
		return false
	}
	e.timer.Stop()
	s.matched.Add(1)
	return true
}

// FailByTxID fails the pending entry carrying txID regardless of
// procedure code — used for ErrorIndication correlation (TS 38.473
// §8.2.2), whose body carries a Transaction ID but no procedure
// code outside CriticalityDiagnostics. Returns the procedure code
// and true when an entry was failed.
func (s *txStore) FailByTxID(txID int64) (int64, bool) {
	s.mu.Lock()
	var found *pendingTx
	for k, e := range s.pending {
		if k.TxID == txID && !e.dead {
			found = e
			e.dead = true
			delete(s.pending, k)
			break
		}
	}
	s.mu.Unlock()
	if found == nil {
		return 0, false
	}
	found.timer.Stop()
	s.failed.Add(1)
	return found.key.Proc, true
}

// CancelProc drops every pending entry for one procedure code
// without counting a failure — used when a Setup retry supersedes
// the previous attempt's transaction.
func (s *txStore) CancelProc(proc int64) {
	s.mu.Lock()
	var dropped []*pendingTx
	for k, e := range s.pending {
		if k.Proc == proc && !e.dead {
			e.dead = true
			delete(s.pending, k)
			dropped = append(dropped, e)
		}
	}
	s.mu.Unlock()
	for _, e := range dropped {
		e.timer.Stop()
	}
}

// Clear fails every pending entry on association loss because outcomes
// cannot arrive on the old association. This is local lifecycle policy;
// timeout callbacks do not fire.
func (s *txStore) Clear() {
	s.mu.Lock()
	var dropped []*pendingTx
	for k, e := range s.pending {
		if !e.dead {
			e.dead = true
			dropped = append(dropped, e)
		}
		delete(s.pending, k)
	}
	s.mu.Unlock()
	for _, e := range dropped {
		e.timer.Stop()
		s.failed.Add(1)
	}
}

// PendingCount reports the number of in-flight transactions.
func (s *txStore) PendingCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.pending)
}

// Stats snapshots the correlation counters.
func (s *txStore) Stats() TxStats {
	s.mu.RLock()
	pending := uint64(len(s.pending))
	s.mu.RUnlock()
	return TxStats{
		Pending:   pending,
		Matched:   s.matched.Load(),
		Unknown:   s.unknown.Load(),
		Duplicate: s.duplicate.Load(),
		Timeouts:  s.timeouts.Load(),
		Failed:    s.failed.Load(),
	}
}
