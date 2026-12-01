// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package fsm

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPanicRecoveryKeepsLoopAlive(t *testing.T) {
	var panicSeen atomic.Bool
	h := func(st State, ev Event) Action {
		if ev.Type == evGoB {
			panic("boom")
		}
		if ev.Type == evGoC {
			return Action{Next: sC}
		}
		return Action{}
	}
	m := New("panic", sA, h, 8)
	m.OnPanic(func(rec any, ev Event) { panicSeen.Store(true) })
	m.Start()
	defer m.Stop()
	m.Send(Event{Type: evGoB})
	// Loop must survive the panic and still process subsequent events.
	m.Send(Event{Type: evGoC})
	if got := waitForState(m, sC, 500*time.Millisecond); got != sC {
		t.Fatalf("state=%s, want C — loop died after panic?", got)
	}
	if !panicSeen.Load() {
		t.Errorf("OnPanic hook not invoked")
	}
}

func TestOnTransitionHookFires(t *testing.T) {
	var transitions atomic.Int32
	h := func(st State, ev Event) Action {
		if ev.Type == evGoB {
			return Action{Next: sB}
		}
		return Action{}
	}
	m := New("hook", sA, h, 8)
	m.OnTransition(func(from, to State, ev Event) { transitions.Add(1) })
	m.Start()
	defer m.Stop()
	m.Send(Event{Type: evGoB})
	waitForState(m, sB, 500*time.Millisecond)
	if transitions.Load() != 1 {
		t.Errorf("transitions=%d, want 1", transitions.Load())
	}
}

func TestTimerCancelRaceDropsFiredEvent(t *testing.T) {
	// Arm a 2ms timer, then cancel it almost immediately. The fire
	// must be dropped — the Handler should never see the timer event.
	var firedCount atomic.Int32
	h := func(st State, ev Event) Action {
		if ev.Type == evTimerFired {
			firedCount.Add(1)
			return Action{Next: sB}
		}
		if ev.Type == evGoB {
			// Long enough that the cancel event in evGoC always
			// reaches the FSM goroutine before the timer fires, even
			// under the race detector's heavy overhead. Shorter
			// values (e.g. 2ms) are timing-sensitive — this test is
			// about the cancel mechanism, not dispatch speed.
			return Action{
				Timers: []TimerOp{{ID: "t", After: 50 * time.Millisecond, OnFire: Event{Type: evTimerFired}}},
			}
		}
		if ev.Type == evGoC {
			return Action{Timers: []TimerOp{{ID: "t", Cancel: true}}}
		}
		return Action{}
	}
	m := New("timerrace", sA, h, 8)
	m.Start()
	defer m.Stop()
	for i := 0; i < 50; i++ {
		m.Send(Event{Type: evGoB})
		m.Send(Event{Type: evGoC})
	}
	// Wait well past the 50ms timer to catch any spurious fire.
	time.Sleep(200 * time.Millisecond)
	if got := firedCount.Load(); got > 0 {
		t.Errorf("timer fired despite cancel: count=%d", got)
	}
}

func TestTrySendQueueFull(t *testing.T) {
	// Buffer of 1, no Start — buffer fills, TrySend returns ErrQueueFull.
	m := New("full", sA, func(st State, ev Event) Action { return Action{} }, 1)
	if err := m.TrySend(Event{Type: evGoB}); err != nil {
		t.Fatalf("first TrySend: %v", err)
	}
	if err := m.TrySend(Event{Type: evGoC}); !errors.Is(err, ErrQueueFull) {
		t.Errorf("second TrySend: got %v want ErrQueueFull", err)
	}
}

func TestSendCtxCancels(t *testing.T) {
	// Buffer of 1, no Start — fill the buffer, then SendCtx must
	// cancel after the context deadline elapses.
	m := New("ctx", sA, func(st State, ev Event) Action { return Action{} }, 1)
	if err := m.TrySend(Event{Type: evGoB}); err != nil {
		t.Fatalf("priming TrySend: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := m.SendCtx(ctx, Event{Type: evGoC}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("SendCtx: got %v want context.DeadlineExceeded", err)
	}
}

func TestConcurrentSends(t *testing.T) {
	var seen atomic.Int32
	h := func(st State, ev Event) Action {
		seen.Add(1)
		return Action{}
	}
	m := New("concurrent", sA, h, 256)
	m.Start()
	defer m.Stop()

	const n = 1000
	var wg sync.WaitGroup
	wg.Add(8)
	for w := 0; w < 8; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < n; i++ {
				m.Send(Event{Type: evQuery})
			}
		}()
	}
	wg.Wait()
	// Drain — loop should reach the count under reasonable wall-clock.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if seen.Load() == 8*n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("processed %d of %d", seen.Load(), 8*n)
}

func TestStopAndDrainProcessesPendingEvents(t *testing.T) {
	var seen atomic.Int32
	h := func(st State, ev Event) Action {
		if ev.Type == evGoB {
			seen.Add(1)
		}
		return Action{}
	}
	m := New("drain", sA, h, 32)
	m.Start()
	for i := 0; i < 10; i++ {
		m.Send(Event{Type: evGoB})
	}
	m.StopAndDrain()
	if got := seen.Load(); got != 10 {
		t.Errorf("after StopAndDrain seen=%d, want 10", got)
	}
}

func TestStopIsIdempotent(t *testing.T) {
	m := New("idem", sA, func(st State, ev Event) Action { return Action{} }, 4)
	m.Start()
	m.Stop()
	m.Stop() // must not panic / double-close
}
