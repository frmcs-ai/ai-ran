// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"

	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

func (s *DashServer) handleObservability(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	doc := contract.Document{
		SchemaVersion: contract.SchemaVersion,
		GeneratedAt:   time.Now().UTC(),
		Health:        contract.Health{Healthy: true, Status: "healthy"},
		Logs:          []contract.LogEntry{}, KPIs: []contract.KPI{}, Faults: []contract.Fault{},
	}
	if s.logRing != nil {
		for _, entry := range s.logRing.Tail(s.cfg.LogMaxEntries, time.Time{}) {
			doc.Logs = append(doc.Logs, contract.FromLogger(entry))
		}
		stats := s.logRing.Stats()
		doc.KPIs = append(doc.KPIs,
			contract.KPI{Name: "logging.ring_capacity_entries", Value: float64(stats.Capacity)},
			contract.KPI{Name: "logging.ring_entries", Value: float64(stats.Entries)},
			contract.KPI{Name: "logging.ring_overwrites_total", Value: float64(stats.Overwrites)},
		)
	}
	if s.src != nil {
		for name, value := range s.src.Snapshot() {
			doc.KPIs = append(doc.KPIs, contract.KPI{Name: name, Value: float64(value)})
		}
	}
	if s.store != nil {
		for _, alarm := range s.store.Snapshot() {
			doc.Faults = append(doc.Faults, contract.Fault{ID: strconv.FormatUint(alarm.ID, 10), Severity: alarm.Severity.String(), Source: alarm.Source, Problem: alarm.Type + ": " + alarm.SpecificAt, At: alarm.At.UTC()})
		}
	}
	sort.Slice(doc.KPIs, func(i, j int) bool { return doc.KPIs[i].Name < doc.KPIs[j].Name })
	sort.Slice(doc.Faults, func(i, j int) bool { return doc.Faults[i].At.After(doc.Faults[j].At) })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}
