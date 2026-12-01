// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/logger"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

func (s *Server) handleObservability(w http.ResponseWriter, _ *http.Request) {
	doc := contract.Document{
		SchemaVersion: contract.SchemaVersion,
		GeneratedAt:   time.Now().UTC(),
		Health:        contract.Health{Healthy: false, Status: "readiness unavailable"},
		Logs:          []contract.LogEntry{}, KPIs: []contract.KPI{}, Faults: []contract.Fault{},
	}
	if s.deps.Readiness != nil {
		doc.Health, doc.KPIs = s.deps.Readiness()
	}
	if s.deps.LogsRing != nil {
		for _, entry := range s.deps.LogsRing.Tail(s.cfg.LogMaxEntries, time.Time{}) {
			doc.Logs = append(doc.Logs, contract.FromLogger(entry))
		}
		if measured, ok := s.deps.LogsRing.(interface{ Stats() logger.RingStats }); ok {
			stats := measured.Stats()
			doc.KPIs = append(doc.KPIs,
				contract.KPI{Name: "logging.ring_capacity_entries", Value: float64(stats.Capacity)},
				contract.KPI{Name: "logging.ring_entries", Value: float64(stats.Entries)},
				contract.KPI{Name: "logging.ring_overwrites_total", Value: float64(stats.Overwrites)},
			)
		}
	}
	for _, sample := range s.pmVMs() {
		doc.KPIs = append(doc.KPIs, contract.KPI{Name: sample.Name, Value: float64(sample.Value)})
	}
	if s.deps.FM != nil {
		for _, alarm := range s.deps.FM.Snapshot() {
			if alarm.Cleared {
				continue
			}
			doc.Faults = append(doc.Faults, contract.Fault{ID: strconv.FormatUint(alarm.ID, 10), Severity: alarm.Severity.String(), Source: alarm.Source, Problem: alarm.Type + ": " + alarm.Specific, At: alarm.LastChange.UTC()})
		}
	}
	sort.Slice(doc.KPIs, func(i, j int) bool { return doc.KPIs[i].Name < doc.KPIs[j].Name })
	sort.Slice(doc.Faults, func(i, j int) bool { return doc.Faults[i].At.After(doc.Faults[j].At) })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}
