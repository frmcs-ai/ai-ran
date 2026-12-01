// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestTxStoreResolveMatchesPending(t *testing.T) {
	s := newTxStore()
	if err := s.Track(ProcE2Setup, 7, time.Second, nil); err != nil {
		t.Fatalf("Track: %v", err)
	}
	if !s.Resolve(ProcE2Setup, 7) {
		t.Fatal("Resolve: expected match")
	}
	if s.Resolve(ProcE2Setup, 7) {
		t.Fatal("Resolve: second resolve of same tx must fail")
	}
	st := s.Stats()
	if st.Matched != 1 || st.Unknown != 1 {
		t.Fatalf("Stats: %+v", st)
	}
}

func TestTxStoreUnknownAndWrongProc(t *testing.T) {
	s := newTxStore()
	if err := s.Track(ProcE2Setup, 3, time.Second, nil); err != nil {
		t.Fatalf("Track: %v", err)
	}
	// Same txID under a different procedure code must not correlate
	// (TS 38.473 §8.1: the pair identifies the transaction).
	if s.Resolve(ProcReset, 3) {
		t.Fatal("Resolve: wrong proc must not match")
	}
	if !s.Resolve(ProcE2Setup, 3) {
		t.Fatal("Resolve: correct pair must match")
	}
}

func TestTxStoreDuplicateTrackRejected(t *testing.T) {
	s := newTxStore()
	if err := s.Track(ProcReset, 9, time.Second, nil); err != nil {
		t.Fatalf("Track: %v", err)
	}
	if err := s.Track(ProcReset, 9, time.Second, nil); err == nil {
		t.Fatal("Track: duplicate (proc, txID) must be rejected")
	}
	if st := s.Stats(); st.Duplicate != 1 {
		t.Fatalf("Stats: %+v", st)
	}
}

func TestTxStoreTimeoutFiresOnce(t *testing.T) {
	s := newTxStore()
	var fired atomic.Int32
	if err := s.Track(ProcE2Setup, 1, 10*time.Millisecond, func() {
		fired.Add(1)
	}); err != nil {
		t.Fatalf("Track: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for fired.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if fired.Load() != 1 {
		t.Fatalf("onTimeout fired %d times", fired.Load())
	}
	// The expired entry must not correlate a late response.
	if s.Resolve(ProcE2Setup, 1) {
		t.Fatal("Resolve: expired tx must not match")
	}
	if st := s.Stats(); st.Timeouts != 1 {
		t.Fatalf("Stats: %+v", st)
	}
}

func TestTxStoreResolveBeatsTimer(t *testing.T) {
	s := newTxStore()
	var fired atomic.Int32
	if err := s.Track(ProcE2Setup, 2, 50*time.Millisecond, func() {
		fired.Add(1)
	}); err != nil {
		t.Fatalf("Track: %v", err)
	}
	if !s.Resolve(ProcE2Setup, 2) {
		t.Fatal("Resolve: expected match")
	}
	time.Sleep(100 * time.Millisecond)
	if fired.Load() != 0 {
		t.Fatal("onTimeout must not fire after Resolve")
	}
}

func TestTxStoreFailByTxID(t *testing.T) {
	s := newTxStore()
	if err := s.Track(ProcE2NodeConfigurationUpdate, 5, time.Second, nil); err != nil {
		t.Fatalf("Track: %v", err)
	}
	proc, ok := s.FailByTxID(5)
	if !ok || proc != ProcE2NodeConfigurationUpdate {
		t.Fatalf("FailByTxID: ok=%v proc=%d", ok, proc)
	}
	if _, ok := s.FailByTxID(5); ok {
		t.Fatal("FailByTxID: already-failed tx must not match again")
	}
	if st := s.Stats(); st.Failed != 1 {
		t.Fatalf("Stats: %+v", st)
	}
}

func TestTxStoreCancelProcSupersedes(t *testing.T) {
	s := newTxStore()
	var fired atomic.Int32
	if err := s.Track(ProcE2Setup, 10, 20*time.Millisecond, func() {
		fired.Add(1)
	}); err != nil {
		t.Fatalf("Track: %v", err)
	}
	s.CancelProc(ProcE2Setup)
	if s.PendingCount() != 0 {
		t.Fatalf("PendingCount=%d after CancelProc", s.PendingCount())
	}
	// Re-tracking the same proc with a fresh txID (a Setup retry)
	// must succeed after the previous attempt is cancelled.
	if err := s.Track(ProcE2Setup, 11, time.Second, nil); err != nil {
		t.Fatalf("Track after CancelProc: %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	if fired.Load() != 0 {
		t.Fatal("cancelled entry's onTimeout must not fire")
	}
	if st := s.Stats(); st.Timeouts != 0 || st.Failed != 0 {
		t.Fatalf("Stats: %+v", st)
	}
}

func TestTxStoreClearFailsAll(t *testing.T) {
	s := newTxStore()
	var fired atomic.Int32
	for tx := int64(1); tx <= 3; tx++ {
		if err := s.Track(ProcReset, tx, 20*time.Millisecond, func() {
			fired.Add(1)
		}); err != nil {
			t.Fatalf("Track tx=%d: %v", tx, err)
		}
	}
	s.Clear()
	if s.PendingCount() != 0 {
		t.Fatalf("PendingCount=%d after Clear", s.PendingCount())
	}
	time.Sleep(60 * time.Millisecond)
	if fired.Load() != 0 {
		t.Fatal("Clear must suppress onTimeout callbacks")
	}
	if st := s.Stats(); st.Failed != 3 {
		t.Fatalf("Stats: %+v", st)
	}
}
