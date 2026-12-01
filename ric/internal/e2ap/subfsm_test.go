// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

type subStubEffects struct {
	mu       sync.Mutex
	subSent  int32
	delSent  int32
	active   int32
	deleted  int32
	indCount int32
	errors   []string
}

func (s *subStubEffects) sendSubscriptionRequest(uint64) error {
	atomic.AddInt32(&s.subSent, 1)
	return nil
}
func (s *subStubEffects) sendSubscriptionDeleteRequest(uint64) error {
	atomic.AddInt32(&s.delSent, 1)
	return nil
}
func (s *subStubEffects) onSubscriptionActive(uint64)  { atomic.AddInt32(&s.active, 1) }
func (s *subStubEffects) onSubscriptionDeleted(uint64) { atomic.AddInt32(&s.deleted, 1) }
func (s *subStubEffects) onIndication(uint64)          { atomic.AddInt32(&s.indCount, 1) }
func (s *subStubEffects) onSubscriptionError(_ uint64, r string) {
	s.mu.Lock()
	s.errors = append(s.errors, r)
	s.mu.Unlock()
}

func subStateOf(t *testing.T, m *fsm.Machine, want SubState) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		st, _ := m.State().(SubState)
		if st == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Sub FSM stuck at %s, want %s", st, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestSubFSM_HappyPath_SubscribeToActive(t *testing.T) {
	eff := &subStubEffects{}
	m := newSubMachine(7, eff, SubTimerConfig{Subscription: 200 * time.Millisecond, Delete: 200 * time.Millisecond}, 64, nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvSubscriptionSend})
	subStateOf(t, m, SubStateSubscribeSent)
	m.Send(fsm.Event{Type: EvSubscriptionResponse})
	subStateOf(t, m, SubStateActive)
	if atomic.LoadInt32(&eff.active) != 1 {
		t.Fatal("onSubscriptionActive not fired")
	}
}

func TestSubFSM_SubscribeFailure(t *testing.T) {
	eff := &subStubEffects{}
	m := newSubMachine(7, eff, SubTimerConfig{Subscription: 200 * time.Millisecond, Delete: 200 * time.Millisecond}, 64, nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvSubscriptionSend})
	m.Send(fsm.Event{Type: EvSubscriptionFailure})
	subStateOf(t, m, SubStateError)
}

func TestSubFSM_SubscribeTimerExpiry(t *testing.T) {
	eff := &subStubEffects{}
	m := newSubMachine(7, eff, SubTimerConfig{Subscription: 30 * time.Millisecond, Delete: 200 * time.Millisecond}, 64, nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvSubscriptionSend})
	subStateOf(t, m, SubStateSubscribeSent)
	subStateOf(t, m, SubStateError)
}

func TestSubFSM_IndicationsOnlyInActive(t *testing.T) {
	eff := &subStubEffects{}
	m := newSubMachine(7, eff, SubTimerConfig{Subscription: 200 * time.Millisecond, Delete: 200 * time.Millisecond}, 64, nil)
	m.Start()
	defer m.Stop()

	// Indication while IDLE → dropped, no callback.
	m.Send(fsm.Event{Type: EvSubscriptionIndication})
	time.Sleep(20 * time.Millisecond)
	if atomic.LoadInt32(&eff.indCount) != 0 {
		t.Fatal("Indication fired in IDLE")
	}

	m.Send(fsm.Event{Type: EvSubscriptionSend})
	m.Send(fsm.Event{Type: EvSubscriptionResponse})
	subStateOf(t, m, SubStateActive)
	m.Send(fsm.Event{Type: EvSubscriptionIndication})
	deadline := time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(deadline) {
		if atomic.LoadInt32(&eff.indCount) >= 1 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("Indication never reached the consumer")
}

func TestSubFSM_Delete(t *testing.T) {
	eff := &subStubEffects{}
	m := newSubMachine(7, eff, SubTimerConfig{Subscription: 200 * time.Millisecond, Delete: 200 * time.Millisecond}, 64, nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvSubscriptionSend})
	m.Send(fsm.Event{Type: EvSubscriptionResponse})
	subStateOf(t, m, SubStateActive)

	m.Send(fsm.Event{Type: EvSubscriptionDeleteSend})
	subStateOf(t, m, SubStateDeleteSent)
	m.Send(fsm.Event{Type: EvSubscriptionDeleteResponse})
	subStateOf(t, m, SubStateDeleted)
}

func TestSubFSM_DeleteTimerExpiry(t *testing.T) {
	eff := &subStubEffects{}
	m := newSubMachine(7, eff, SubTimerConfig{Subscription: 200 * time.Millisecond, Delete: 30 * time.Millisecond}, 64, nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvSubscriptionSend})
	m.Send(fsm.Event{Type: EvSubscriptionResponse})
	m.Send(fsm.Event{Type: EvSubscriptionDeleteSend})
	subStateOf(t, m, SubStateDeleteSent)
	subStateOf(t, m, SubStateDeleted)
}

func TestSubFSM_E2NodeLost(t *testing.T) {
	eff := &subStubEffects{}
	m := newSubMachine(7, eff, SubTimerConfig{Subscription: 200 * time.Millisecond, Delete: 200 * time.Millisecond}, 64, nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvSubscriptionSend})
	subStateOf(t, m, SubStateSubscribeSent)
	m.Send(fsm.Event{Type: EvE2NodeLost})
	subStateOf(t, m, SubStateDeleted)
}

func TestSubFSM_NoRace(t *testing.T) {
	eff := &subStubEffects{}
	m := newSubMachine(7, eff, SubTimerConfig{Subscription: 5 * time.Millisecond, Delete: 200 * time.Millisecond}, 64, nil)
	m.Start()
	defer m.Stop()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				m.Send(fsm.Event{Type: EvSubscriptionSend})
				m.Send(fsm.Event{Type: EvSubscriptionResponse})
				m.Send(fsm.Event{Type: EvSubscriptionIndication})
				m.Send(fsm.Event{Type: EvSubscriptionDeleteSend})
				m.Send(fsm.Event{Type: EvSubscriptionDeleteResponse})
				m.Send(fsm.Event{Type: EvE2NodeLost})
			}
		}()
	}
	wg.Wait()
}
