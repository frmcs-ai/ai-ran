// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kpm

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2ap"
)

type fakeSrc struct{}

func (fakeSrc) Snapshot() map[string]uint64 {
	return map[string]uint64{"BearersActive": 7, "N3RxPackets": 42}
}

type fakeSender struct {
	mu       sync.Mutex
	got      []e2ap.Indication
	failNext atomic.Bool
}

func (f *fakeSender) SendIndication(ind e2ap.Indication) error {
	if f.failNext.Swap(false) {
		return errFakeSendFailed
	}
	f.mu.Lock()
	f.got = append(f.got, ind)
	f.mu.Unlock()
	return nil
}

var errFakeSendFailed = fakeErr("simulated send failure")

type fakeErr string

func (e fakeErr) Error() string { return string(e) }

type discardLog struct{}

func (discardLog) Infof(string, ...any)  {}
func (discardLog) Warnf(string, ...any)  {}
func (discardLog) Errorf(string, ...any) {}

var testSenderIdentity = SenderIdentity{Name: "ocu-test", Type: "CU-CP", Vendor: "mmt"}

func TestProducer_TickEmitsOneIndicationPerActionPerSub(t *testing.T) {
	h := NewHandlerWithSource(fakeSrc{})
	// Two admitted subs, each with two actions = 4 Indications per tick.
	h.OnSubscription(e2ap.RICSubscriptionRequest{
		RequestorID: 1, InstanceID: 0,
		Actions: []e2ap.RICAction{{ActionID: 1}, {ActionID: 2}},
	})
	h.OnSubscription(e2ap.RICSubscriptionRequest{
		RequestorID: 2, InstanceID: 0,
		Actions: []e2ap.RICAction{{ActionID: 1}, {ActionID: 2}},
	})
	sender := &fakeSender{}
	p, err := NewProducer(fakeSrc{}, h, sender, time.Second, testSenderIdentity, discardLog{})
	if err != nil {
		t.Fatalf("NewProducer: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.tick(ctx)

	sender.mu.Lock()
	got := append([]e2ap.Indication{}, sender.got...)
	sender.mu.Unlock()

	// One indication per (subscription, action, counter), matching the local
	// codecs/api/asn1/e2sm-kpm schema; see
	// asn1.go for the per-counter encoding pattern. The fakeSrc
	// snapshot has 2 counters, so 2 subs × 2 actions × 2 counters
	// = 8 Indications per tick.
	if len(got) != 8 {
		t.Fatalf("want 8 Indications (2 subs × 2 actions × 2 counters), got %d", len(got))
	}
	// Each Indication carries a non-zero SN, the correct RAN function
	// ID, and ASN.1-encoded header + message we can re-parse.
	for i, ind := range got {
		if ind.RANFunctionID != DefaultRANFunctionID {
			t.Errorf("ind[%d] ranFn=%d, want %d", i, ind.RANFunctionID, DefaultRANFunctionID)
		}
		if ind.IndicationSN == 0 {
			t.Errorf("ind[%d] SN=0", i)
		}
		if len(ind.Header) == 0 || len(ind.Message) == 0 {
			t.Errorf("ind[%d] empty payload", i)
		}
	}
	if got := p.Emitted(); got != 8 {
		t.Errorf("Emitted=%d, want 8", got)
	}
}

func TestProducer_NoSubsNoEmit(t *testing.T) {
	h := NewHandlerWithSource(fakeSrc{})
	sender := &fakeSender{}
	p, err := NewProducer(fakeSrc{}, h, sender, time.Second, testSenderIdentity, discardLog{})
	if err != nil {
		t.Fatalf("NewProducer: %v", err)
	}
	p.tick(context.Background())
	if got := p.Emitted(); got != 0 {
		t.Errorf("emit with no subs: %d", got)
	}
}

func TestProducer_SendErrorContinues(t *testing.T) {
	h := NewHandlerWithSource(fakeSrc{})
	h.OnSubscription(e2ap.RICSubscriptionRequest{
		RequestorID: 1, InstanceID: 0,
		Actions: []e2ap.RICAction{{ActionID: 1}, {ActionID: 2}},
	})
	sender := &fakeSender{}
	sender.failNext.Store(true) // first SendIndication fails
	p, err := NewProducer(fakeSrc{}, h, sender, time.Second, testSenderIdentity, discardLog{})
	if err != nil {
		t.Fatalf("NewProducer: %v", err)
	}
	p.tick(context.Background())
	// 1 sub × 2 actions × 2 counters = 4 attempts; first one
	// drops, the other three succeed → Emitted=3.
	if got := p.Emitted(); got != 3 {
		t.Errorf("Emitted on partial failure: got %d, want 3", got)
	}
}

func TestProducer_StartStopRespectsContext(t *testing.T) {
	h := NewHandlerWithSource(fakeSrc{})
	h.OnSubscription(e2ap.RICSubscriptionRequest{
		RequestorID: 1, InstanceID: 0,
		Actions: []e2ap.RICAction{{ActionID: 1}},
	})
	sender := &fakeSender{}
	p, err := NewProducer(fakeSrc{}, h, sender, 10*time.Millisecond, testSenderIdentity, discardLog{})
	if err != nil {
		t.Fatalf("NewProducer: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancel()
	p.Start(ctx)
	<-ctx.Done()
	// Give the goroutine a moment to exit, then verify some
	// indications fired before ctx cancellation.
	time.Sleep(10 * time.Millisecond)
	if got := p.Emitted(); got < 2 {
		t.Errorf("Emitted=%d in 35ms with 10ms period, want >= 2", got)
	}
}

func TestProducerRejectsMissingIndicationPeriod(t *testing.T) {
	if _, err := NewProducer(fakeSrc{}, NewHandlerWithSource(fakeSrc{}), &fakeSender{}, 0, testSenderIdentity, discardLog{}); err == nil {
		t.Fatal("NewProducer accepted a zero indication period")
	}
}

func TestProducerRejectsMissingSenderIdentity(t *testing.T) {
	if _, err := NewProducer(fakeSrc{}, NewHandlerWithSource(fakeSrc{}), &fakeSender{}, time.Second, SenderIdentity{}, discardLog{}); err == nil {
		t.Fatal("NewProducer accepted missing sender identity")
	}
}
