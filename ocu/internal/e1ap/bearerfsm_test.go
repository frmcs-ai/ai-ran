// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

type bearerStubEffects struct {
	mu        sync.Mutex
	setupSent int32
	modSent   int32
	relSent   int32
	active    int32
	released  int32
	errors    []string
}

func (s *bearerStubEffects) sendBearerSetupRequest(UEID) error {
	atomic.AddInt32(&s.setupSent, 1)
	return nil
}
func (s *bearerStubEffects) sendBearerModRequest(UEID) error {
	atomic.AddInt32(&s.modSent, 1)
	return nil
}
func (s *bearerStubEffects) sendBearerReleaseCommand(UEID) error {
	atomic.AddInt32(&s.relSent, 1)
	return nil
}
func (s *bearerStubEffects) onBearerActive(UEID)   { atomic.AddInt32(&s.active, 1) }
func (s *bearerStubEffects) onBearerReleased(UEID) { atomic.AddInt32(&s.released, 1) }
func (s *bearerStubEffects) onBearerError(_ UEID, r string) {
	s.mu.Lock()
	s.errors = append(s.errors, r)
	s.mu.Unlock()
}

func bearerStateOf(t *testing.T, m *fsm.Machine, want BearerState) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		st, _ := m.State().(BearerState)
		if st == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Bearer FSM stuck at %s, want %s", st, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestBearerFSM_HappyPath_SetupToActive(t *testing.T) {
	eff := &bearerStubEffects{}
	m := newBearerMachine(42, eff, testBearerTimerConfig(BearerTimerConfig{Setup: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvBearerSetupSend})
	bearerStateOf(t, m, BearerStateSetupSent)
	if atomic.LoadInt32(&eff.setupSent) != 1 {
		t.Fatal("Setup Request not sent")
	}
	m.Send(fsm.Event{Type: EvBearerSetupResponse})
	bearerStateOf(t, m, BearerStateActive)
	if atomic.LoadInt32(&eff.active) != 1 {
		t.Fatal("onBearerActive not fired")
	}
}

func TestBearerFSM_SetupFailure(t *testing.T) {
	eff := &bearerStubEffects{}
	m := newBearerMachine(42, eff, testBearerTimerConfig(BearerTimerConfig{}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvBearerSetupSend})
	m.Send(fsm.Event{Type: EvBearerSetupFailure})
	bearerStateOf(t, m, BearerStateError)
}

func TestBearerFSM_SetupTimerExpiry(t *testing.T) {
	eff := &bearerStubEffects{}
	m := newBearerMachine(42, eff, testBearerTimerConfig(BearerTimerConfig{Setup: 30 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvBearerSetupSend})
	bearerStateOf(t, m, BearerStateSetupSent)
	bearerStateOf(t, m, BearerStateError)

	eff.mu.Lock()
	defer eff.mu.Unlock()
	if len(eff.errors) != 1 || eff.errors[0] != "setup-timeout" {
		t.Fatalf("expected setup-timeout, got %v", eff.errors)
	}
}

func TestBearerFSM_Modification(t *testing.T) {
	eff := &bearerStubEffects{}
	m := newBearerMachine(42, eff, testBearerTimerConfig(BearerTimerConfig{Mod: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvBearerSetupSend})
	m.Send(fsm.Event{Type: EvBearerSetupResponse})
	bearerStateOf(t, m, BearerStateActive)

	m.Send(fsm.Event{Type: EvBearerModSend})
	bearerStateOf(t, m, BearerStateModSent)
	m.Send(fsm.Event{Type: EvBearerModResponse})
	bearerStateOf(t, m, BearerStateActive)
}

func TestBearerFSM_ModificationTimerExpiry(t *testing.T) {
	eff := &bearerStubEffects{}
	m := newBearerMachine(42, eff, testBearerTimerConfig(BearerTimerConfig{Mod: 30 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvBearerSetupSend})
	m.Send(fsm.Event{Type: EvBearerSetupResponse})
	m.Send(fsm.Event{Type: EvBearerModSend})
	bearerStateOf(t, m, BearerStateModSent)
	bearerStateOf(t, m, BearerStateError)
}

func TestBearerFSM_Release(t *testing.T) {
	eff := &bearerStubEffects{}
	m := newBearerMachine(42, eff, testBearerTimerConfig(BearerTimerConfig{Rel: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvBearerSetupSend})
	m.Send(fsm.Event{Type: EvBearerSetupResponse})
	bearerStateOf(t, m, BearerStateActive)

	m.Send(fsm.Event{Type: EvBearerReleaseSend})
	bearerStateOf(t, m, BearerStateRelSent)
	m.Send(fsm.Event{Type: EvBearerReleaseComplete})
	bearerStateOf(t, m, BearerStateReleased)
}

func TestBearerFSM_ReleaseTimerExpiry(t *testing.T) {
	eff := &bearerStubEffects{}
	m := newBearerMachine(42, eff, testBearerTimerConfig(BearerTimerConfig{Rel: 30 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvBearerSetupSend})
	m.Send(fsm.Event{Type: EvBearerSetupResponse})
	m.Send(fsm.Event{Type: EvBearerReleaseSend})
	bearerStateOf(t, m, BearerStateRelSent)
	bearerStateOf(t, m, BearerStateReleased)
}

func TestBearerFSM_AssocLost(t *testing.T) {
	eff := &bearerStubEffects{}
	m := newBearerMachine(42, eff, testBearerTimerConfig(BearerTimerConfig{}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvBearerSetupSend})
	bearerStateOf(t, m, BearerStateSetupSent)
	m.Send(fsm.Event{Type: EvE1AssocLost})
	bearerStateOf(t, m, BearerStateReleased)
}

func TestBearerFSM_NoRace(t *testing.T) {
	eff := &bearerStubEffects{}
	m := newBearerMachine(42, eff, testBearerTimerConfig(BearerTimerConfig{Setup: 5 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				m.Send(fsm.Event{Type: EvBearerSetupSend})
				m.Send(fsm.Event{Type: EvBearerSetupResponse})
				m.Send(fsm.Event{Type: EvBearerReleaseSend})
				m.Send(fsm.Event{Type: EvBearerReleaseComplete})
				m.Send(fsm.Event{Type: EvE1AssocLost})
			}
		}()
	}
	wg.Wait()
}
