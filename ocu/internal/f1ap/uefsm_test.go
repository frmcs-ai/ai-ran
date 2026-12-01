// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// ueStubEffects captures every effect call so tests can assert which
// PDUs the FSM emitted in response to each event.
type ueStubEffects struct {
	mu           sync.Mutex
	setupSent    int32
	relSent      int32
	modSent      int32
	configured   int32
	released     int32
	errors       []string
	sendSetupErr error
}

func (s *ueStubEffects) sendUeCtxSetupRequest(uint32) error {
	atomic.AddInt32(&s.setupSent, 1)
	return s.sendSetupErr
}
func (s *ueStubEffects) sendUeCtxReleaseCommand(uint32) error {
	atomic.AddInt32(&s.relSent, 1)
	return nil
}
func (s *ueStubEffects) sendUeCtxModificationRequest(uint32) error {
	atomic.AddInt32(&s.modSent, 1)
	return nil
}
func (s *ueStubEffects) onUeConfigured(uint32) { atomic.AddInt32(&s.configured, 1) }
func (s *ueStubEffects) onUeReleased(uint32)   { atomic.AddInt32(&s.released, 1) }
func (s *ueStubEffects) onUeError(_ uint32, reason string) {
	s.mu.Lock()
	s.errors = append(s.errors, reason)
	s.mu.Unlock()
}

// ueStateOf waits up to 2s for the FSM to settle on `want`.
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

// TestUeFSM_HappyPath_SetupToConfigured walks TS 38.473 §8.3.1:
// EvUeCtxSetupSend → SETUP_SENT → EvUeCtxSetupResponse → CONFIGURED.
func TestUeFSM_HappyPath_SetupToConfigured(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{Setup: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvUeCtxSetupSend})
	ueStateOf(t, m, StateSetupSent)
	if atomic.LoadInt32(&eff.setupSent) != 1 {
		t.Fatalf("expected 1 SetupRequest sent, got %d", eff.setupSent)
	}
	m.Send(fsm.Event{Type: EvUeCtxSetupResponse})
	ueStateOf(t, m, StateConfigured)
	if atomic.LoadInt32(&eff.configured) != 1 {
		t.Fatal("onUeConfigured never fired")
	}
}

// TestUeFSM_SetupFailure verifies §8.3.1.3 Unsuccessful Operation.
func TestUeFSM_SetupFailure(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvUeCtxSetupSend})
	ueStateOf(t, m, StateSetupSent)
	m.Send(fsm.Event{Type: EvUeCtxSetupFailure})
	ueStateOf(t, m, StateError)

	eff.mu.Lock()
	defer eff.mu.Unlock()
	if len(eff.errors) != 1 || eff.errors[0] != "setup-failure" {
		t.Fatalf("expected setup-failure error, got %v", eff.errors)
	}
}

// TestUeFSM_SetupTimerExpiry verifies §8.3.1.4 Abnormal Conditions.
func TestUeFSM_SetupTimerExpiry(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{Setup: 30 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvUeCtxSetupSend})
	ueStateOf(t, m, StateSetupSent)
	ueStateOf(t, m, StateError) // T_UeCtxSetup fires → ERROR

	eff.mu.Lock()
	defer eff.mu.Unlock()
	if len(eff.errors) != 1 || eff.errors[0] != "setup-timeout" {
		t.Fatalf("expected setup-timeout, got %v", eff.errors)
	}
}

// TestUeFSM_Modification walks §8.3.4: Configured → ModSend → ModSent
// → ModResponse → Configured.
func TestUeFSM_Modification(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{Mod: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	// Get to CONFIGURED.
	m.Send(fsm.Event{Type: EvUeCtxSetupSend})
	m.Send(fsm.Event{Type: EvUeCtxSetupResponse})
	ueStateOf(t, m, StateConfigured)

	m.Send(fsm.Event{Type: EvUeCtxModSend})
	ueStateOf(t, m, StateModSent)
	if atomic.LoadInt32(&eff.modSent) != 1 {
		t.Fatal("ModificationRequest not sent")
	}
	m.Send(fsm.Event{Type: EvUeCtxModResponse})
	ueStateOf(t, m, StateConfigured)
}

// TestUeFSM_ModificationFailure: §8.3.4.3 — failure returns to
// CONFIGURED, the existing UE context is preserved.
func TestUeFSM_ModificationFailure(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvUeCtxSetupSend})
	m.Send(fsm.Event{Type: EvUeCtxSetupResponse})
	ueStateOf(t, m, StateConfigured)
	m.Send(fsm.Event{Type: EvUeCtxModSend})
	ueStateOf(t, m, StateModSent)
	m.Send(fsm.Event{Type: EvUeCtxModFailure})
	ueStateOf(t, m, StateConfigured)
}

// TestUeFSM_ModificationTimerExpiry: §8.3.4.4.
func TestUeFSM_ModificationTimerExpiry(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{Mod: 30 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvUeCtxSetupSend})
	m.Send(fsm.Event{Type: EvUeCtxSetupResponse})
	m.Send(fsm.Event{Type: EvUeCtxModSend})
	ueStateOf(t, m, StateModSent)
	ueStateOf(t, m, StateError)

	eff.mu.Lock()
	defer eff.mu.Unlock()
	if len(eff.errors) != 1 || eff.errors[0] != "mod-timeout" {
		t.Fatalf("expected mod-timeout, got %v", eff.errors)
	}
}

// TestUeFSM_Release walks §8.3.3: ReleaseSend → RelSent → Complete →
// RELEASED.
func TestUeFSM_Release(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{Rel: 200 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvUeCtxSetupSend})
	m.Send(fsm.Event{Type: EvUeCtxSetupResponse})
	ueStateOf(t, m, StateConfigured)

	m.Send(fsm.Event{Type: EvUeCtxReleaseSend})
	ueStateOf(t, m, StateRelSent)
	if atomic.LoadInt32(&eff.relSent) != 1 {
		t.Fatal("ReleaseCommand not sent")
	}
	m.Send(fsm.Event{Type: EvUeCtxReleaseComplete})
	ueStateOf(t, m, StateReleased)
	if atomic.LoadInt32(&eff.released) != 1 {
		t.Fatal("onUeReleased not fired")
	}
}

// TestUeFSM_ReleaseTimerExpiry: §8.3.3.4 — DU doesn't ack, FSM still
// transitions to RELEASED so the CU can drop state.
func TestUeFSM_ReleaseTimerExpiry(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{Rel: 30 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvUeCtxSetupSend})
	m.Send(fsm.Event{Type: EvUeCtxSetupResponse})
	m.Send(fsm.Event{Type: EvUeCtxReleaseSend})
	ueStateOf(t, m, StateRelSent)
	ueStateOf(t, m, StateReleased)
	if atomic.LoadInt32(&eff.released) != 1 {
		t.Fatal("onUeReleased should fire on timeout-forced release")
	}
}

// TestUeFSM_AssocLost: SCTP association drop cancels everything.
func TestUeFSM_AssocLost(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{}), nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvUeCtxSetupSend})
	ueStateOf(t, m, StateSetupSent)
	m.Send(fsm.Event{Type: EvF1AssocLost})
	ueStateOf(t, m, StateReleased)
	if atomic.LoadInt32(&eff.released) != 1 {
		t.Fatal("AssocLost should signal release")
	}
}

// TestUeFSM_NoRace_ConcurrentSends — fan in events from 20
// goroutines and verify no race / panic under -race.
func TestUeFSM_NoRace_ConcurrentSends(t *testing.T) {
	eff := &ueStubEffects{}
	m := newUeMachine(42, eff, testUeTimerConfig(UeTimerConfig{Setup: 5 * time.Millisecond}), nil)
	m.Start()
	defer m.Stop()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				m.Send(fsm.Event{Type: EvUeCtxSetupSend})
				m.Send(fsm.Event{Type: EvUeCtxSetupResponse})
				m.Send(fsm.Event{Type: EvUeCtxReleaseSend})
				m.Send(fsm.Event{Type: EvUeCtxReleaseComplete})
				m.Send(fsm.Event{Type: EvF1AssocLost})
			}
		}()
	}
	wg.Wait()
}
