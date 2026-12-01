// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xapp

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"

	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

func (h *HTTPServer) handleObservability(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	doc := contract.Document{
		SchemaVersion: contract.SchemaVersion,
		GeneratedAt:   time.Now().UTC(),
		Health:        contract.Health{Healthy: true, Status: "healthy"},
		Logs:          []contract.LogEntry{},
		KPIs: []contract.KPI{
			{Name: "controls_served", Value: float64(mtxControls.Load())},
			{Name: "indications_served", Value: float64(mtxIndications.Load())},
			{Name: "subscriptions_served", Value: float64(mtxSubscriptions.Load())},
		},
		Faults: []contract.Fault{},
	}
	if h.logRing != nil {
		for _, entry := range h.logRing.Tail(h.cfg.LogMaxLimit, time.Time{}) {
			doc.Logs = append(doc.Logs, contract.FromLogger(entry))
		}
	}
	if h.hub != nil && h.hub.conflict != nil {
		index := 0
		for param, actions := range h.hub.conflict.Pending() {
			for _, action := range actions {
				index++
				doc.Faults = append(doc.Faults, contract.Fault{ID: strconv.Itoa(index), Severity: "WARNING", Source: action.XApp, Problem: "pending control conflict: " + param, At: action.SubmittedAt.UTC()})
			}
		}
	}
	sort.Slice(doc.Faults, func(i, j int) bool { return doc.Faults[i].At.After(doc.Faults[j].At) })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}
