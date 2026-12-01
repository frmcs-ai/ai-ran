// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package kpm is a minimal CU-side E2SM-KPM (Key Performance
// Measurements) service-model handler. It admits report actions,
// rejects unsupported subscription action types and Control requests, and surfaces
// hooks the upper layer can drive to emit Indications. Real KPM
// payload encoding lives in codecs/gen/e2sm-kpm and is plumbed in
// as the counter feed grows.
package kpm

import (
	"sync"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2ap"
)

// RANFunctionID this SM advertises. O-RAN WG3 reserves IDs per SM —
// 147 is the de-facto KPM ID in OSC's E2-Term examples. Configurable
// per deployment.
const DefaultRANFunctionID uint16 = 147

// subKey is the per-subscription identity (requestor+instance).
type subKey struct {
	Req      uint16
	Instance uint16
}

// CounterSource is the read side of whatever subsystem feeds the
// KPM handler with periodic counter snapshots. up.Counters in the
// CU-UP and the RRM shadow on the CU-CP side both satisfy this —
// the handler doesn't care which.
type CounterSource interface {
	Snapshot() map[string]uint64
}

// Handler implements e2ap.ServiceModelHandler for KPM.
type Handler struct {
	mu   sync.RWMutex
	subs map[subKey]e2ap.RICSubscriptionRequest

	src CounterSource // optional; nil when no source wired
}

// NewHandler constructs an unstarted handler. Register it via
// e2ap.Manager.SetServiceModelHandler(kpm.DefaultRANFunctionID, h).
func NewHandler() *Handler {
	return &Handler{subs: make(map[subKey]e2ap.RICSubscriptionRequest)}
}

// NewHandlerWithSource binds the handler to a counter feed. The
// snapshot surfaces via CounterSnapshot() for tests / observability;
// production E2SM-KPM Indication emission is wired on top when the
// producer loop lands.
func NewHandlerWithSource(src CounterSource) *Handler {
	return &Handler{
		subs: make(map[subKey]e2ap.RICSubscriptionRequest),
		src:  src,
	}
}

// CounterSnapshot returns the latest counter values from the bound
// source, or nil when none. Read-only; cheap (one atomic load per
// counter on the up.Counters path).
func (h *Handler) CounterSnapshot() map[string]uint64 {
	if h.src == nil {
		return nil
	}
	return h.src.Snapshot()
}

func (h *Handler) OnSubscription(req e2ap.RICSubscriptionRequest) (admitted, notAdmitted []uint16, ok bool) {
	admitted = make([]uint16, 0, len(req.Actions))
	notAdmitted = make([]uint16, 0, len(req.Actions))
	for _, a := range req.Actions {
		if a.ActionType == 0 { // E2AP RICactionType report
			admitted = append(admitted, a.ActionID)
		} else {
			notAdmitted = append(notAdmitted, a.ActionID)
		}
	}
	if len(admitted) == 0 || h.src == nil {
		return nil, append(notAdmitted, admitted...), false
	}
	h.mu.Lock()
	h.subs[subKey{req.RequestorID, req.InstanceID}] = req
	h.mu.Unlock()
	return admitted, notAdmitted, true
}

func (h *Handler) OnSubscriptionDelete(req e2ap.RICSubscriptionDelete) {
	h.mu.Lock()
	delete(h.subs, subKey{req.RequestorID, req.InstanceID})
	h.mu.Unlock()
}

func (h *Handler) OnControl(req e2ap.RICControlRequest) (header []byte, message []byte, ack bool) {
	return nil, nil, false
}

// Subscriptions returns a snapshot for observability.
func (h *Handler) Subscriptions() []e2ap.RICSubscriptionRequest {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]e2ap.RICSubscriptionRequest, 0, len(h.subs))
	for _, v := range h.subs {
		out = append(out, v)
	}
	return out
}
