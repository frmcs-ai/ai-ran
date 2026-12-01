// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xapp

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"
)

// global counters; OnIndication increments these.
var (
	mtxIndications   atomic.Uint64
	mtxControls      atomic.Uint64
	mtxSubscriptions atomic.Uint64
)

// IndicationsServed increments the counter.
func IndicationsServed() { mtxIndications.Add(1) }

// ControlsServed increments the counter.
func ControlsServed() { mtxControls.Add(1) }

// SubscriptionsServed increments the counter.
func SubscriptionsServed() { mtxSubscriptions.Add(1) }

func (h *HTTPServer) handleOperationalHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "time": time.Now().UTC()})
}

// handleOperationalMetrics exposes the RIC-owned counters without assigning
// them standardized PM semantics. The SMO displays these exact producer names.
func (h *HTTPServer) handleOperationalMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]uint64{
		"indications_served":   mtxIndications.Load(),
		"controls_served":      mtxControls.Load(),
		"subscriptions_served": mtxSubscriptions.Load(),
	})
}
