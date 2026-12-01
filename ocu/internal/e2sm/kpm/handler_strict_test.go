// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kpm

import (
	"testing"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2ap"
)

func TestHandlerAdmitsOnlyReportActions(t *testing.T) {
	h := NewHandlerWithSource(fakeSrc{})
	admitted, rejected, ok := h.OnSubscription(e2ap.RICSubscriptionRequest{
		RequestorID: 1,
		InstanceID:  2,
		Actions: []e2ap.RICAction{
			{ActionID: 10, ActionType: 0},
			{ActionID: 11, ActionType: 1},
			{ActionID: 12, ActionType: 2},
		},
	})
	if !ok || len(admitted) != 1 || admitted[0] != 10 {
		t.Fatalf("admitted=%v ok=%t", admitted, ok)
	}
	if len(rejected) != 2 || rejected[0] != 11 || rejected[1] != 12 {
		t.Fatalf("rejected=%v", rejected)
	}
}

func TestHandlerRejectsControl(t *testing.T) {
	h := NewHandlerWithSource(fakeSrc{})
	if _, _, ack := h.OnControl(e2ap.RICControlRequest{}); ack {
		t.Fatal("KPM control request was acknowledged")
	}
}

func TestHandlerRejectsSubscriptionWithoutCounterSource(t *testing.T) {
	h := NewHandler()
	if _, _, ok := h.OnSubscription(e2ap.RICSubscriptionRequest{
		Actions: []e2ap.RICAction{{ActionID: 1, ActionType: 0}},
	}); ok {
		t.Fatal("subscription was admitted without a counter source")
	}
}
