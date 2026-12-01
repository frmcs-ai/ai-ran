// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package fsm — generic event-loop state machine.
//
// Mission-critical 3GPP specs (TS 24.229 for IMS, TS 24.379 for MCPTT
// call control, TS 24.380 for MCPTT floor control) model protocol
// behaviour as state machines driven by received messages, user
// actions, and timer expiries. Implementing that with ad-hoc methods
// + mutexes leaks concurrency bugs and makes timer events hard to
// reason about. This package provides the single-goroutine event
// loop that every spec FSM in the repo should use.
//
// Each Machine has:
//
//   - one goroutine that is the only mutator of state (no locks
//     needed inside the Handler);
//   - one event channel that serializes inputs from any number of
//     external goroutines;
//   - a timer table owned by the loop — an expired timer fires an
//     Event onto the same channel, so timers compose with user
//     events uniformly;
//   - a Handler function: (state, event) -> Action.
//
// Callers either fire-and-forget (Send) or synchronously await a
// reply by including a Reply channel in the Event.
package fsm

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ErrQueueFull is returned by TrySend when the event channel buffer
// is full. Callers can choose to drop, retry, or escalate.
var ErrQueueFull = errors.New("fsm: event queue full")

// ErrStopped is returned by Send variants when the machine has been
// stopped.
var ErrStopped = errors.New("fsm: machine stopped")

// State is whatever concrete type the caller defines, usually an int
// enum with a String() method for logging and tests.
type State interface {
	fmt.Stringer
}

// Event flows into the machine. Type is caller-defined (typically an
// int enum). Data carries event payload. Reply, if non-nil, gives
// the sender a one-shot channel the Machine will write Action.Reply
// into after dispatch.
type Event struct {
	Type  int
	Data  map[string]any
	Reply chan<- any
}

// TimerOp arms or cancels a timer. OnFire is the event that will be
// enqueued when the timer expires (the expiry routes through the
// same event channel as everything else).
type TimerOp struct {
	ID     string
	Cancel bool          // if true, After/OnFire ignored; timer is cancelled
	After  time.Duration // duration from now
	OnFire Event         // event to dispatch on expiry
}

// Action is the return value of a Handler. The Machine applies these
// effects in order after the Handler returns:
//
//  1. Next — if non-nil, the new state.
//  2. Timers — each arm/cancel applied.
//  3. Emit — each event enqueued for later dispatch.
//  4. Reply — written to the original Event.Reply, if any.
type Action struct {
	Next   State
	Timers []TimerOp
	Emit   []Event
	Reply  any
}

// Handler is the transition function. It runs on the Machine's loop
// goroutine — so any side effects it performs (logging, DB writes,
// callbacks) are serialized with every other transition. Prefer the
// Action return value over direct side effects for new behaviour;
// keep Handlers side-effect-light and avoid blocking calls (network
// I/O, long-held locks) because they stall the whole queue.
type Handler func(state State, ev Event) Action

// Machine is the event loop.
type Machine struct {
	name    string
	handler Handler
	events  chan Event
	done    chan struct{}
	stopped chan struct{}

	mu       sync.RWMutex
	state    State
	timers   map[string]*timerEntry
	drainAck chan struct{}

	hookMu        sync.RWMutex
	onTransition func(from, to State, ev Event)
	onPanic      func(rec any, ev Event)
}

// timerEntry wraps a Go timer with a "claimed" flag that resolves
// the fire-vs-cancel race. Both paths (the AfterFunc closure and
// applyTimer cancel) test+set `dead` under m.mu — whoever gets there
// first wins:
//
//   - if cancel wins, the AfterFunc finds dead==true and silently
//     drops the firing event (the timer's goroutine had already
//     been spawned by AfterFunc and Stop returned false);
//   - if fire wins, the cancel call finds nothing in the map (or
//     finds the entry with dead already true) and is a no-op.
//
// Map identity is also part of the check: applyTimer with the same
// ID replaces the map entry, so the fire-closure compares the live
// map entry against its captured `entry` pointer.
type timerEntry struct {
	t    *time.Timer
	dead bool // guarded by Machine.mu
}

// New creates an unstarted Machine. Call Start() to spin up the loop.
// bufSize is an owning-component resource policy and must be supplied from
// that component's validated local/SMO configuration. 3GPP specifies the
// protocol state machines, but does not specify an implementation queue
// capacity, so this shared layer must not manufacture one.
func New(name string, initial State, h Handler, bufSize int) *Machine {
	if bufSize < 1 {
		panic("fsm: configured event queue capacity must be greater than zero")
	}
	return &Machine{
		name:    name,
		handler: h,
		state:   initial,
		events:   make(chan Event, bufSize),
		done:     make(chan struct{}),
		stopped:  make(chan struct{}),
		timers:   make(map[string]*timerEntry),
		drainAck: make(chan struct{}),
	}
}

// OnTransition installs an observer fired on every state change. The
// callback runs inside the loop goroutine and must not block (no I/O,
// no long-held locks). Pass nil to clear.
func (m *Machine) OnTransition(fn func(from, to State, ev Event)) {
	m.hookMu.Lock()
	m.onTransition = fn
	m.hookMu.Unlock()
}

// OnPanic installs a recovery hook fired when the Handler panics. The
// machine continues running after the hook returns. Pass nil to clear.
func (m *Machine) OnPanic(fn func(rec any, ev Event)) {
	m.hookMu.Lock()
	m.onPanic = fn
	m.hookMu.Unlock()
}

// Start spins up the event loop goroutine. Safe to call exactly once.
func (m *Machine) Start() {
	go m.run()
}

// Send enqueues an event from any goroutine. Blocks only if the
// event buffer is full. Returns immediately without enqueuing if
// the Machine has been stopped.
func (m *Machine) Send(ev Event) {
	select {
	case m.events <- ev:
	case <-m.done:
	}
}

// TrySend enqueues without blocking. Returns ErrQueueFull when the
// buffer is full (the event is dropped) or ErrStopped when the
// machine has been stopped.
func (m *Machine) TrySend(ev Event) error {
	select {
	case <-m.done:
		return ErrStopped
	default:
	}
	select {
	case m.events <- ev:
		return nil
	default:
		return ErrQueueFull
	}
}

// SendCtx enqueues an event respecting the caller's context. Returns
// ctx.Err() when the context cancels before the event is queued, or
// ErrStopped when the machine has been stopped.
func (m *Machine) SendCtx(ctx context.Context, ev Event) error {
	select {
	case m.events <- ev:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-m.done:
		return ErrStopped
	}
}

// Stop signals the loop to exit, cancels all timers, and waits for
// the goroutine to finish. Idempotent. Events still queued on the
// channel at the moment of Stop are discarded; callers that need
// graceful drain should call StopAndDrain.
func (m *Machine) Stop() {
	select {
	case <-m.done:
		return
	default:
		close(m.done)
	}
	<-m.stopped
}

// StopAndDrain signals the loop to exit but first runs every event
// currently buffered in the queue. Timer-fired events that haven't
// yet been enqueued are dropped. Returns after the loop goroutine
// finishes.
func (m *Machine) StopAndDrain() {
	// Signal "no more inputs" via a closed channel pattern, then
	// drain the queue from inside the loop.
	select {
	case <-m.done:
		return
	default:
	}
	drainEv := Event{Type: drainSentinelEv}
	m.events <- drainEv
	<-m.drainAck
	close(m.done)
	<-m.stopped
}

// drainSentinelEv is a private event the run loop recognises to flush
// the queue before honouring Stop.
const drainSentinelEv = -0x7fffff00

// State returns a snapshot of the current state. Safe from any
// goroutine.
func (m *Machine) State() State {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.state
}

// Name returns the machine's label (used in logs / tests).
func (m *Machine) Name() string { return m.name }

func (m *Machine) run() {
	defer close(m.stopped)
	for {
		select {
		case <-m.done:
			m.cancelAllTimers()
			return
		case ev := <-m.events:
			if ev.Type == drainSentinelEv {
				// Drain every other event currently in the queue
				// before signalling the caller that StopAndDrain is
				// safe to close(m.done).
				for {
					select {
					case e := <-m.events:
						if e.Type == drainSentinelEv {
							continue
						}
						m.dispatch(e)
					default:
						close(m.drainAck)
						// Wait for the Stop signal that StopAndDrain
						// emits after we ack.
						<-m.done
						m.cancelAllTimers()
						return
					}
				}
			}
			m.dispatch(ev)
		}
	}
}

func (m *Machine) dispatch(ev Event) {
	m.mu.RLock()
	st := m.state
	m.mu.RUnlock()

	act := m.callHandler(st, ev)

	if act.Next != nil {
		m.mu.Lock()
		prev := m.state
		m.state = act.Next
		m.mu.Unlock()
		m.hookMu.RLock()
		hook := m.onTransition
		m.hookMu.RUnlock()
		if hook != nil {
			hook(prev, act.Next, ev)
		}
	}
	for _, t := range act.Timers {
		m.applyTimer(t)
	}
	for _, emit := range act.Emit {
		select {
		case m.events <- emit:
		case <-m.done:
			return
		}
	}
	if ev.Reply != nil {
		// Always reply when the caller asked for one, even if the
		// Handler left Reply as nil — otherwise the caller hangs.
		// If the channel is unbuffered or full, block briefly so the
		// caller doesn't silently hang; the loop is then unstuck by
		// the next event.
		select {
		case ev.Reply <- act.Reply:
		case <-m.done:
		}
	}
}

// callHandler invokes the Handler with a panic recovery shield. A
// panicking Handler would otherwise kill the loop goroutine.
func (m *Machine) callHandler(st State, ev Event) (act Action) {
	defer func() {
		if rec := recover(); rec != nil {
			m.hookMu.RLock()
			hook := m.onPanic
			m.hookMu.RUnlock()
			if hook != nil {
				hook(rec, ev)
			}
			act = Action{}
		}
	}()
	return m.handler(st, ev)
}

func (m *Machine) applyTimer(t TimerOp) {
	m.mu.Lock()
	if existing, ok := m.timers[t.ID]; ok {
		existing.t.Stop()
		existing.dead = true // claim, so any in-flight fire drops
		delete(m.timers, t.ID)
	}
	if t.Cancel {
		m.mu.Unlock()
		return
	}
	entry := &timerEntry{}
	m.timers[t.ID] = entry
	m.mu.Unlock()

	id := t.ID
	ev := t.OnFire
	entry.t = time.AfterFunc(t.After, func() {
		m.mu.Lock()
		live, ok := m.timers[id]
		if !ok || live != entry || entry.dead {
			m.mu.Unlock()
			return
		}
		entry.dead = true // claim, so a concurrent cancel becomes a no-op
		delete(m.timers, id)
		m.mu.Unlock()
		m.Send(ev)
	})
}

func (m *Machine) cancelAllTimers() {
	m.mu.Lock()
	for id, t := range m.timers {
		t.t.Stop()
		t.dead = true
		delete(m.timers, id)
	}
	m.mu.Unlock()
}
