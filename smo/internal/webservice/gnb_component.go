// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"

	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

func gnbComponentPath(gnbID, componentID string) string {
	return "/gnb/" + url.PathEscape(gnbID) + "/components/" + url.PathEscape(componentID)
}

// resolveGNBComponent uses canonical CU/DU ownership, not an arbitrary target
// name or a log query. Draft/offline members remain navigable without inventing
// telemetry. RIC relationships are intentionally outside this execution route.
func (s *Server) resolveGNBComponent(w http.ResponseWriter, r *http.Request) (topology.Component, []topology.Component, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if s.deps.Topology == nil {
		http.Error(w, "canonical topology unavailable", http.StatusServiceUnavailable)
		return topology.Component{}, nil, false
	}
	document := s.deps.Topology.Snapshot()
	if err := document.Validate(); err != nil {
		http.Error(w, "canonical topology invalid", http.StatusServiceUnavailable)
		return topology.Component{}, nil, false
	}
	gnbID, componentID := chi.URLParam(r, "id"), chi.URLParam(r, "componentID")
	var ids []string
	for _, gnb := range document.GNBs {
		if gnb.ID == gnbID {
			if gnb.CUCPComponent != "" {
				ids = append(ids, gnb.CUCPComponent)
			}
			ids = append(ids, gnb.CUUPComponents...)
			ids = append(ids, gnb.DUComponents...)
			break
		}
	}
	if !slices.Contains(ids, componentID) {
		http.NotFound(w, r)
		return topology.Component{}, nil, false
	}
	var selected topology.Component
	siblings := make([]topology.Component, 0, len(ids))
	for _, id := range ids {
		for _, component := range document.Components {
			if component.ID == id {
				siblings = append(siblings, component)
				if id == componentID {
					selected = component
				}
				break
			}
		}
	}
	return selected, siblings, true
}

func (s *Server) componentSnapshots(gnbID string, component topology.Component) []observability.Snapshot {
	rows := []observability.Snapshot{}
	if s.deps.Observability == nil {
		return rows
	}
	for _, snapshot := range s.deps.Observability.Snapshots(gnbID) {
		if snapshot.Name == component.ID && snapshot.Role == string(component.Role) &&
			snapshot.Scope == observability.ScopeGNB && slices.Contains(snapshot.GNBIDs, gnbID) {
			return append(rows, snapshot)
		}
	}
	return rows
}

func (s *Server) handleGNBComponent(w http.ResponseWriter, r *http.Request) {
	component, siblings, ok := s.resolveGNBComponent(w, r)
	if !ok {
		return
	}
	gnbID := chi.URLParam(r, "id")
	snapshots := s.componentSnapshots(gnbID, component)
	ctx := s.operationsContext(snapshots)
	ctx["gnb_id"] = gnbID
	ctx["component_workspace"] = true
	ctx["ops_log_primary_suggestion_count"] = 3
	ctx["component_id"] = component.ID
	ctx["component_role"] = string(component.Role)
	ctx["component_path"] = gnbComponentPath(gnbID, component.ID)
	ctx["component_observed"] = len(snapshots) == 1
	ctx["component_expected_me"] = component.ExpectedFunction.ManagedElementID
	ctx["component_expected_function"] = component.ExpectedFunction.FunctionID
	ctx["component_config"] = s.componentConfiguration(gnbID, component)
	if component.LocalOperator.URL != "" {
		ctx["component_local_config_path"] = localConfigProxyPath(gnbID, component.ID)
	}
	tabs := make([]map[string]any, 0, len(siblings))
	for _, sibling := range siblings {
		tabs = append(tabs, map[string]any{"name": sibling.ID, "role": string(sibling.Role),
			"path": gnbComponentPath(gnbID, sibling.ID), "active": sibling.ID == component.ID})
	}
	ctx["component_tabs"] = tabs
	s.render(w, "gnb_component.html", "gnb", ctx)
}

func (s *Server) handleGNBComponentOperationsJSON(w http.ResponseWriter, r *http.Request) {
	component, _, ok := s.resolveGNBComponent(w, r)
	if !ok {
		return
	}
	gnbID := chi.URLParam(r, "id")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(gnbOperationsPayload{
		SchemaVersion: gnbOperationsSchemaVersion, GNBID: gnbID,
		Components: s.componentSnapshots(gnbID, component), Relationships: []gnbOperationsRelationship{},
	})
}

func (s *Server) handleGNBComponentLogsJSON(w http.ResponseWriter, r *http.Request) {
	component, _, ok := s.resolveGNBComponent(w, r)
	if !ok {
		return
	}
	filters, err := s.parseGNBLogFilters(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if (filters.Component != "" && filters.Component != component.ID) ||
		(filters.Role != "" && filters.Role != string(component.Role)) {
		http.Error(w, "log filters cannot change the component workspace scope", http.StatusBadRequest)
		return
	}
	filters.Component, filters.Role = component.ID, string(component.Role)
	gnbID := chi.URLParam(r, "id")
	s.writeGNBLogsJSON(w, gnbID, filters, s.componentSnapshots(gnbID, component))
}

func (s *Server) componentConfiguration(gnbID string, component topology.Component) map[string]any {
	row := map[string]any{"status": "not-observed"}
	if s.deps.Observability == nil {
		return row
	}
	for _, snapshot := range s.deps.Observability.EffectiveConfigs(gnbID) {
		if snapshot.Name != component.ID || snapshot.Role != string(component.Role) ||
			snapshot.Scope != observability.ScopeGNB || !slices.Contains(snapshot.GNBIDs, gnbID) {
			continue
		}
		row["status"], row["error"], row["last_poll"] = snapshot.Status, snapshot.LastError, formatOpsTime(snapshot.LastPollAt)
		if snapshot.Document != nil {
			doc := snapshot.Document
			if doc.Instance != component.Observability.EffectiveConfigInstance || doc.Role != string(component.Role) {
				return map[string]any{"status": "invalid", "error": "effective configuration identity does not match canonical component"}
			}
			groups, count := effectiveConfigDisplayGroups(doc.Config)
			row["groups"], row["parameter_count"] = groups, count
			row["generated_at"], row["digest"] = formatOpsTime(doc.GeneratedAt), doc.DigestSHA256
			row["capture_enabled"], row["capture_streams"] = capturePolicySummary(doc.Config["diagnostics"])
		}
		return row
	}
	return row
}
