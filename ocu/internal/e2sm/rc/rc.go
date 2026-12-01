// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rc is the CU-side E2SM-RC (RAN Control) service-model
// handler. Mirrors the ODU's rc package but takes control actions
// from the perspective of the CU plane — slice priority,
// handover triggers, traffic steering between cells.
//
// Reference: O-RAN.WG3.TS.E2SM-RC-R004-v09.00 §7.4.
//
// This is a minimal admit-everything handler today: it accepts
// RIC Control Requests and acks success. The full action dispatch
// (decoding the E2SM-RC control message, applying the requested
// HO-trigger / slice-bias to the CU's mobility manager) is the
// next step — same shape as the ODU's rc dispatcher, applied to
// the CU side's mobility and PDU-session state.
package rc

import (
	"sync"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2ap"
)

// DefaultRANFunctionID this SM advertises. O-RAN convention is RC=3
// (per OSC reference E2-Term). Configurable per deployment.
const DefaultRANFunctionID uint16 = 3

// subKey identifies a subscription.
type subKey struct {
	Req      uint16
	Instance uint16
}

// Handler implements e2ap.ServiceModelHandler for RC. Subscriptions
// are admitted across all action IDs; Control requests are decoded
// (Header Format 1 + Message Format 1) and dispatched by Style —
// see dispatcher.go. The dispatcher implements Style 2 (QoS Flow
// mapping) and Style 3 (Connected-Mode Mobility); other styles
// ack-success but log unhandled.
type Handler struct {
	mu       sync.RWMutex
	subs     map[subKey]e2ap.RICSubscriptionRequest
	controls uint64

	mobility MobilityController
	qos      QoSController
	counters Counters
}

// NewHandler constructs an unstarted handler. Register via
// e2ap.Manager.SetServiceModelHandler(rc.DefaultRANFunctionID, h).
func NewHandler() *Handler {
	return &Handler{subs: make(map[subKey]e2ap.RICSubscriptionRequest)}
}

func (h *Handler) OnSubscription(req e2ap.RICSubscriptionRequest) (admitted, notAdmitted []uint16, ok bool) {
	h.mu.Lock()
	h.subs[subKey{req.RequestorID, req.InstanceID}] = req
	h.mu.Unlock()
	admitted = make([]uint16, 0, len(req.Actions))
	for _, a := range req.Actions {
		admitted = append(admitted, a.ActionID)
	}
	return admitted, nil, true
}

func (h *Handler) OnSubscriptionDelete(req e2ap.RICSubscriptionDelete) {
	h.mu.Lock()
	delete(h.subs, subKey{req.RequestorID, req.InstanceID})
	h.mu.Unlock()
}

// OnControl handles RIC Control Requests. The local E2SM-RC ASN.1
// schema under codecs/api/asn1/e2sm-rc defines the decoded
// Control Header + Message and routes to the per-style dispatcher
// in dispatcher.go. Always acks success (with empty outcome) so
// xApp loops keep running; the dispatcher's bumpReject path
// signals decode failures to upstream counters.
func (h *Handler) OnControl(req e2ap.RICControlRequest) (header []byte, message []byte, ack bool) {
	h.mu.Lock()
	h.controls++
	h.mu.Unlock()
	if len(req.Header) > 0 {
		_ = h.dispatch(req.Header, req.Message)
	}
	return nil, nil, true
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

// ControlCount returns how many RIC Control Requests this handler
// has acknowledged. Useful for /system/audit-style counters.
func (h *Handler) ControlCount() uint64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.controls
}
