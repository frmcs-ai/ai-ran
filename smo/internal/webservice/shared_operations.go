// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

func (s *Server) handleSMOOperationsDetail(w http.ResponseWriter, r *http.Request) {
	s.handleSharedOperationsDetail(w, r, observability.ScopeEstate, "SMO platform", "smo", "Management plane")
}

func (s *Server) handleRICOperationsDetail(w http.ResponseWriter, r *http.Request) {
	s.handleSharedOperationsDetail(w, r, observability.ScopeRICDomain, "Near-RT RIC domain", "ric", "Control plane")
}

// handleSharedOperationsDetail resolves one exact deployment-owned target.
// Scope is part of the route contract: a gNB execution component can never be
// relabelled as an SMO or RIC workspace based on its role or name.
func (s *Server) handleSharedOperationsDetail(w http.ResponseWriter, r *http.Request, expectedScope, title, routeKind, plane string) {
	name := chi.URLParam(r, "name")
	if s.deps.Observability == nil {
		http.NotFound(w, r)
		return
	}
	var selected *observability.Snapshot
	for _, snapshot := range s.deps.Observability.Snapshots("") {
		if snapshot.Name == name && snapshot.Scope == expectedScope {
			copy := snapshot
			selected = &copy
			break
		}
	}
	if selected == nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, "shared_operations.html", "operations", s.sharedOperationsContext(*selected, title, routeKind, plane))
}

func (s *Server) sharedOperationsContext(snapshot observability.Snapshot, title, routeKind, plane string) pongo2.Context {
	logs := append([]observability.LogEntry(nil), snapshot.Logs...)
	kpis := append([]observability.KPI(nil), snapshot.KPIs...)
	faults := append([]observability.Fault(nil), snapshot.Faults...)
	sort.Slice(logs, func(i, j int) bool { return logs[i].At.After(logs[j].At) })
	sort.Slice(kpis, func(i, j int) bool { return kpis[i].Name < kpis[j].Name })
	sort.Slice(faults, func(i, j int) bool { return faults[i].At.After(faults[j].At) })

	logRows := make([]map[string]any, 0, len(logs))
	for _, entry := range logs {
		row := map[string]any{
			"at": formatOpsTime(entry.At), "level": strings.ToUpper(entry.Level),
			"layer": entry.Layer, "module": entry.Module, "run_id": entry.RunID,
			"correlation_id": entry.CorrelationID, "message": entry.Message,
		}
		if entry.Entity != nil {
			row["entity"] = entry.Entity
		}
		if entry.Association != nil {
			row["association"] = entry.Association
		}
		if entry.MessageContext != nil {
			row["message_context"] = entry.MessageContext
		}
		logRows = append(logRows, row)
	}
	kpiRows := make([]map[string]any, 0, len(kpis))
	for _, kpi := range kpis {
		kpiRows = append(kpiRows, map[string]any{"name": kpi.Name, "value": kpi.Value})
	}
	faultRows := make([]map[string]any, 0, len(faults))
	for _, fault := range faults {
		faultRows = append(faultRows, map[string]any{
			"at": formatOpsTime(fault.At), "id": fault.ID, "severity": strings.ToUpper(fault.Severity),
			"source": fault.Source, "problem": fault.Problem,
		})
	}

	configRow := map[string]any{"status": "not-configured"}
	for _, effective := range s.deps.Observability.EffectiveConfigs("") {
		if effective.Name != snapshot.Name || effective.Scope != snapshot.Scope {
			continue
		}
		configRow = map[string]any{
			"status": effective.Status, "last_poll": formatOpsTime(effective.LastPollAt), "error": effective.LastError,
		}
		if effective.Document != nil {
			groups, count := effectiveConfigDisplayGroups(effective.Document.Config)
			configRow["groups"] = groups
			configRow["parameter_count"] = count
			configRow["instance"] = effective.Document.Instance
			configRow["source"] = effective.Document.Source
			configRow["generated_at"] = formatOpsTime(effective.Document.GeneratedAt)
			configRow["digest"] = effective.Document.DigestSHA256
			if pretty, err := json.MarshalIndent(effective.Document, "", "  "); err == nil {
				configRow["raw_json"] = string(pretty)
			}
		}
		break
	}

	return pongo2.Context{
		"shared_title": title, "shared_route_kind": routeKind, "shared_plane": plane,
		"target_name": snapshot.Name, "target_role": snapshot.Role, "target_scope": snapshot.Scope,
		"target_status": snapshot.Status, "target_healthy": snapshot.Healthy,
		"target_source": snapshot.Source, "target_last_poll": formatOpsTime(snapshot.LastPollAt),
		"target_latency": snapshot.Latency.Round(time.Millisecond).String(), "target_error": snapshot.LastError,
		"target_gnb_ids": append([]string(nil), snapshot.GNBIDs...),
		"target_logs":    logRows, "target_kpis": kpiRows, "target_faults": faultRows,
		"target_config": configRow,
	}
}
