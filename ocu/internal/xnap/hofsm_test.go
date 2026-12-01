// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

type hoStubEffects struct {
	mu        sync.Mutex
	completed int32
	cancelled int32
	errs      []string
}

func (e *hoStubEffects) onHandoverCompleted(int64, int64) {
	atomic.AddInt32(&e.completed, 1)
}
func (e *hoStubEffects) onHandoverCancelled(_, _ int64, reason string) {
	atomic.AddInt32(&e.cancelled, 1)
	e.mu.Lock()
	e.errs = append(e.errs, reason)
	e.mu.Unlock()
}
func (e *hoStubEffects) onHandoverError(_, _ int64, reason string) {
	e.mu.Lock()
	e.errs = append(e.errs, reason)
	e.mu.Unlock()
}

func hoStateOf(t *testing.T, m *fsm.Machine, want HOState) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, _ := m.State().(HOState)
		if st == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("HO FSM stuck at %s, want %s", st, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestHO_SourceHappy: source arm IDLE → PREP_REQ_SENT → EXEC_PENDING → COMPLETED.
func TestHO_SourceHappy(t *testing.T) {
	eff := &hoStubEffects{}
	m := newHOMachine(100, 0, eff, testHOTimerConfig(HOTimerConfig{Prep: 200 * time.Millisecond, Exec: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvHandoverRequestSend})
	hoStateOf(t, m, HOStatePrepRequestSent)
	m.Send(fsm.Event{Type: EvHandoverRequestAckRecv})
	hoStateOf(t, m, HOStateExecutionPending)
	m.Send(fsm.Event{Type: EvHandoverSuccess})
	hoStateOf(t, m, HOStateCompleted)
	if atomic.LoadInt32(&eff.completed) != 1 {
		t.Fatal("onHandoverCompleted not fired")
	}
}

// TestHO_TargetHappy: target arm IDLE → PREP_REQ_RECV → EXEC_STARTED → COMPLETED.
func TestHO_TargetHappy(t *testing.T) {
	eff := &hoStubEffects{}
	m := newHOMachine(100, 200, eff, testHOTimerConfig(HOTimerConfig{Exec: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvHandoverRequestRecv})
	hoStateOf(t, m, HOStatePrepRequestRecv)
	m.Send(fsm.Event{Type: EvHandoverRequestAckSend})
	hoStateOf(t, m, HOStateExecutionStarted)
	m.Send(fsm.Event{Type: EvHandoverSuccess})
	hoStateOf(t, m, HOStateCompleted)
}

// TestHO_PreparationFailure: source arm transitions to ERROR on
// Failure reception.
func TestHO_PreparationFailure(t *testing.T) {
	eff := &hoStubEffects{}
	m := newHOMachine(1, 0, eff, testHOTimerConfig(HOTimerConfig{}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvHandoverRequestSend})
	m.Send(fsm.Event{Type: EvHandoverRequestFailRecv})
	hoStateOf(t, m, HOStateError)
	eff.mu.Lock()
	defer eff.mu.Unlock()
	if len(eff.errs) != 1 || eff.errs[0] != "preparation-failure" {
		t.Fatalf("expected preparation-failure, got %v", eff.errs)
	}
}

// TestHO_PrepTimerExpiry: source arm guard timer fires.
func TestHO_PrepTimerExpiry(t *testing.T) {
	eff := &hoStubEffects{}
	m := newHOMachine(1, 0, eff, testHOTimerConfig(HOTimerConfig{Prep: 20 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvHandoverRequestSend})
	// Don't insist on observing the transient PREP_REQUEST_SENT —
	// under full-suite -race load the 20 ms guard can fire before
	// the poll loop's first look. The stable outcome is ERROR.
	hoStateOf(t, m, HOStateError)
	eff.mu.Lock()
	defer eff.mu.Unlock()
	if eff.errs[0] != "preparation-timeout" {
		t.Fatalf("expected preparation-timeout, got %v", eff.errs)
	}
}

// TestHO_Cancel: cancel from EXEC_PENDING transitions to CANCELLED.
func TestHO_Cancel(t *testing.T) {
	eff := &hoStubEffects{}
	m := newHOMachine(1, 2, eff, testHOTimerConfig(HOTimerConfig{Exec: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvHandoverRequestSend})
	m.Send(fsm.Event{Type: EvHandoverRequestAckRecv})
	hoStateOf(t, m, HOStateExecutionPending)
	m.Send(fsm.Event{Type: EvHandoverCancelSend})
	hoStateOf(t, m, HOStateCancelled)
	if atomic.LoadInt32(&eff.cancelled) != 1 {
		t.Fatal("cancelled callback not fired")
	}
}

// TestHO_AssocLost: Xn association drop aborts mid-handover.
func TestHO_AssocLost(t *testing.T) {
	eff := &hoStubEffects{}
	m := newHOMachine(1, 0, eff, testHOTimerConfig(HOTimerConfig{}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvHandoverRequestSend})
	hoStateOf(t, m, HOStatePrepRequestSent)
	m.Send(fsm.Event{Type: EvXnAssocLost})
	hoStateOf(t, m, HOStateError)
}

// TestHO_NoRace fan-in stress test.
func TestHO_NoRace(t *testing.T) {
	eff := &hoStubEffects{}
	m := newHOMachine(1, 2, eff, testHOTimerConfig(HOTimerConfig{Prep: 5 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				m.Send(fsm.Event{Type: EvHandoverRequestSend})
				m.Send(fsm.Event{Type: EvHandoverRequestAckRecv})
				m.Send(fsm.Event{Type: EvHandoverSuccess})
				m.Send(fsm.Event{Type: EvXnAssocLost})
			}
		}()
	}
	wg.Wait()
}
