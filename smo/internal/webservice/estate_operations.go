// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

func (s *Server) handleEstateOperations(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "operations.html", "operations", s.estateOperationsContext())
}

func (s *Server) handleEstateOperationsJSON(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	rows := []observability.Snapshot{}
	if s.deps.Observability != nil {
		rows = s.deps.Observability.Snapshots("")
	}
	_ = json.NewEncoder(w).Encode(struct {
		SchemaVersion string                   `json:"schema_version"`
		Scope         string                   `json:"scope"`
		Targets       []observability.Snapshot `json:"targets"`
	}{SchemaVersion: "mmt.estate.operations/v1", Scope: observability.ScopeEstate, Targets: rows})
}

func (s *Server) estateOperationsContext() pongo2.Context {
	ctx := pongo2.Context{
		"estate_services": []map[string]any{}, "ric_domains": []map[string]any{},
		"gnb_targets": []map[string]any{}, "estate_logs": []map[string]any{},
		"estate_kpis": []map[string]any{}, "estate_faults": []map[string]any{},
		"estate_total": 0, "estate_healthy": 0, "estate_shared": 0,
	}
	if s.deps.Observability == nil {
		return ctx
	}
	rows := s.deps.Observability.Snapshots("")
	estateServices := make([]map[string]any, 0, len(rows))
	ricDomains := make([]map[string]any, 0, len(rows))
	gnbTargets := make([]map[string]any, 0, len(rows))
	var logs []observability.LogEntry
	var kpis []observability.KPI
	var faults []observability.Fault
	healthy, shared := 0, 0
	for _, snapshot := range rows {
		if snapshot.Healthy {
			healthy++
		}
		row := map[string]any{
			"name": snapshot.Name, "role": snapshot.Role, "scope": snapshot.Scope,
			"status": snapshot.Status, "healthy": snapshot.Healthy,
			"last_poll": formatOpsTime(snapshot.LastPollAt),
			"latency":   snapshot.Latency.Round(time.Millisecond).String(),
			"error":     snapshot.LastError, "gnb_count": len(snapshot.GNBIDs),
			"gnb_ids":     strings.Join(snapshot.GNBIDs, ", "),
			"gnb_id_list": append([]string(nil), snapshot.GNBIDs...),
			"log_count":   len(snapshot.Logs), "kpi_count": len(snapshot.KPIs),
			"fault_count": len(snapshot.Faults),
		}
		switch snapshot.Scope {
		case observability.ScopeEstate:
			estateServices = append(estateServices, row)
			shared++
		case observability.ScopeRICDomain:
			ricDomains = append(ricDomains, row)
			shared++
		case observability.ScopeGNB:
			gnbTargets = append(gnbTargets, row)
		}
		logs = append(logs, snapshot.Logs...)
		kpis = append(kpis, snapshot.KPIs...)
		faults = append(faults, snapshot.Faults...)
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].At.After(logs[j].At) })
	sort.Slice(kpis, func(i, j int) bool {
		if kpis[i].Component != kpis[j].Component {
			return kpis[i].Component < kpis[j].Component
		}
		return kpis[i].Name < kpis[j].Name
	})
	sort.Slice(faults, func(i, j int) bool { return faults[i].At.After(faults[j].At) })
	logRows := make([]map[string]any, 0, len(logs))
	for _, entry := range logs {
		logRows = append(logRows, map[string]any{"at": formatOpsTime(entry.At), "component": entry.Component, "role": entry.Role, "level": strings.ToUpper(entry.Level), "layer": entry.Layer, "module": entry.Module, "message": entry.Message})
	}
	kpiRows := make([]map[string]any, 0, len(kpis))
	for _, kpi := range kpis {
		kpiRows = append(kpiRows, map[string]any{"component": kpi.Component, "role": kpi.Role, "name": kpi.Name, "value": kpi.Value})
	}
	faultRows := make([]map[string]any, 0, len(faults))
	for _, fault := range faults {
		faultRows = append(faultRows, map[string]any{"at": formatOpsTime(fault.At), "component": fault.Component, "role": fault.Role, "severity": strings.ToUpper(fault.Severity), "source": fault.Source, "problem": fault.Problem})
	}
	ctx["estate_services"] = estateServices
	ctx["ric_domains"] = ricDomains
	ctx["gnb_targets"] = gnbTargets
	ctx["estate_logs"] = logRows
	ctx["estate_kpis"] = kpiRows
	ctx["estate_faults"] = faultRows
	ctx["estate_total"] = len(rows)
	ctx["estate_healthy"] = healthy
	ctx["estate_shared"] = shared
	ctx["estate_last_refresh"] = formatOpsTime(time.Now().UTC())
	return ctx
}
