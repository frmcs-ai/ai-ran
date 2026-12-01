// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

type ueStubEffects struct {
	mu              sync.Mutex
	initialUeSent   int32
	initCtxRespSent int32
	relCompleteSent int32
	modRespSent     int32
	connected       int32
	released        int32
	errors          []string
}

func (s *ueStubEffects) sendInitialUeMessage(uint64) error {
	atomic.AddInt32(&s.initialUeSent, 1)
	return nil
}
func (s *ueStubEffects) sendInitialCtxSetupResponse(uint64) error {
	atomic.AddInt32(&s.initCtxRespSent, 1)
	return nil
}
func (s *ueStubEffects) sendUeCtxReleaseComplete(uint64) error {
	atomic.AddInt32(&s.relCompleteSent, 1)
	return nil
}
func (s *ueStubEffects) sendUeCtxModResponse(uint64) error {
	atomic.AddInt32(&s.modRespSent, 1)
	return nil
}
func (s *ueStubEffects) onUeConnected(uint64) { atomic.AddInt32(&s.connected, 1) }
func (s *ueStubEffects) onUeReleased(uint64)  { atomic.AddInt32(&s.released, 1) }
func (s *ueStubEffects) onUeError(_ uint64, reason string) {
	s.mu.Lock()
	s.errors = append(s.errors, reason)
	s.mu.Unlock()
}

func ueStateOf(t *testing.T, m *fsm.Machine, want UeState) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		st, _ := m.State().(UeState)
		if st == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("UE FSM stuck at %s, want %s", st, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestNgUeFSM_HappyPath walks Initial UE Message → Initial Context
// Setup Request → Initial Context Setup Response → CONNECTED.
func TestNgUeFSM_HappyPath(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(0x1234, eff, testUeTimerConfig(UeTimerConfig{InitialCtxSetup: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvInitialUeMessageSend})
	ueStateOf(t, m, UeStateInitialSent)
	if atomic.LoadInt32(&eff.initialUeSent) != 1 {
		t.Fatal("INITIAL UE MESSAGE not sent")
	}
	m.Send(fsm.Event{Type: EvInitialCtxSetupRequest})
	ueStateOf(t, m, UeStateInitialCtxSent)
	m.Send(fsm.Event{Type: EvInitialCtxSetupResponse})
	ueStateOf(t, m, UeStateConnected)
	if atomic.LoadInt32(&eff.connected) != 1 {
		t.Fatal("onUeConnected not fired")
	}
	if atomic.LoadInt32(&eff.initCtxRespSent) != 1 {
		t.Fatal("Response PDU not sent")
	}
}

// TestNgUeFSM_InitCtxTimerExpiry: §8.3.1.4.
func TestNgUeFSM_InitCtxTimerExpiry(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(1, eff, testUeTimerConfig(UeTimerConfig{InitialCtxSetup: 30 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvInitialUeMessageSend})
	ueStateOf(t, m, UeStateInitialSent)
	ueStateOf(t, m, UeStateError)

	eff.mu.Lock()
	defer eff.mu.Unlock()
	if len(eff.errors) != 1 || eff.errors[0] != "init-ctx-setup-timeout" {
		t.Fatalf("expected init-ctx-setup-timeout, got %v", eff.errors)
	}
}

// TestNgUeFSM_InitCtxFailure: §8.3.1.3.
func TestNgUeFSM_InitCtxFailure(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(1, eff, testUeTimerConfig(UeTimerConfig{}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvInitialUeMessageSend})
	m.Send(fsm.Event{Type: EvInitialCtxSetupRequest})
	ueStateOf(t, m, UeStateInitialCtxSent)
	m.Send(fsm.Event{Type: EvInitialCtxSetupFailure})
	ueStateOf(t, m, UeStateError)
}

// TestNgUeFSM_Modification walks §8.3.4 happy path.
func TestNgUeFSM_Modification(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(1, eff, testUeTimerConfig(UeTimerConfig{Mod: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvInitialUeMessageSend})
	m.Send(fsm.Event{Type: EvInitialCtxSetupRequest})
	m.Send(fsm.Event{Type: EvInitialCtxSetupResponse})
	ueStateOf(t, m, UeStateConnected)

	m.Send(fsm.Event{Type: EvUeCtxModRequest})
	ueStateOf(t, m, UeStateModRequested)
	m.Send(fsm.Event{Type: EvUeCtxModResponse})
	ueStateOf(t, m, UeStateConnected)
	if atomic.LoadInt32(&eff.modRespSent) != 1 {
		t.Fatal("Mod Response not sent")
	}
}

// TestNgUeFSM_ModTimerExpiry: §8.3.4.4.
func TestNgUeFSM_ModTimerExpiry(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(1, eff, testUeTimerConfig(UeTimerConfig{Mod: 30 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvInitialUeMessageSend})
	m.Send(fsm.Event{Type: EvInitialCtxSetupRequest})
	m.Send(fsm.Event{Type: EvInitialCtxSetupResponse})
	m.Send(fsm.Event{Type: EvUeCtxModRequest})
	ueStateOf(t, m, UeStateModRequested)
	ueStateOf(t, m, UeStateError)
}

// TestNgUeFSM_Release walks §8.3.3.
func TestNgUeFSM_Release(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(1, eff, testUeTimerConfig(UeTimerConfig{Rel: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvInitialUeMessageSend})
	m.Send(fsm.Event{Type: EvInitialCtxSetupRequest})
	m.Send(fsm.Event{Type: EvInitialCtxSetupResponse})
	ueStateOf(t, m, UeStateConnected)

	m.Send(fsm.Event{Type: EvUeCtxReleaseCommand})
	ueStateOf(t, m, UeStateRelRequested)
	m.Send(fsm.Event{Type: EvUeCtxReleaseComplete})
	ueStateOf(t, m, UeStateReleased)
	if atomic.LoadInt32(&eff.released) != 1 {
		t.Fatal("onUeReleased not fired")
	}
	if atomic.LoadInt32(&eff.relCompleteSent) != 1 {
		t.Fatal("Release Complete PDU not sent")
	}
}

// TestNgUeFSM_ReleaseTimerExpiry: §8.3.3.4.
func TestNgUeFSM_ReleaseTimerExpiry(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(1, eff, testUeTimerConfig(UeTimerConfig{Rel: 30 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvInitialUeMessageSend})
	m.Send(fsm.Event{Type: EvInitialCtxSetupRequest})
	m.Send(fsm.Event{Type: EvInitialCtxSetupResponse})
	m.Send(fsm.Event{Type: EvUeCtxReleaseCommand})
	ueStateOf(t, m, UeStateRelRequested)
	ueStateOf(t, m, UeStateReleased)
}

// TestNgUeFSM_AssocLost: NG association drop releases the UE.
func TestNgUeFSM_AssocLost(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(1, eff, testUeTimerConfig(UeTimerConfig{}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvInitialUeMessageSend})
	ueStateOf(t, m, UeStateInitialSent)
	m.Send(fsm.Event{Type: EvNgAssocLost})
	ueStateOf(t, m, UeStateReleased)
}

// TestNgUeFSM_NoRace fan-in stress test.
func TestNgUeFSM_NoRace(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(1, eff, testUeTimerConfig(UeTimerConfig{InitialCtxSetup: 5 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				m.Send(fsm.Event{Type: EvInitialUeMessageSend})
				m.Send(fsm.Event{Type: EvInitialCtxSetupRequest})
				m.Send(fsm.Event{Type: EvInitialCtxSetupResponse})
				m.Send(fsm.Event{Type: EvUeCtxReleaseCommand})
				m.Send(fsm.Event{Type: EvUeCtxReleaseComplete})
				m.Send(fsm.Event{Type: EvNgAssocLost})
			}
		}()
	}
	wg.Wait()
}
