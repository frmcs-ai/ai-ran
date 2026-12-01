// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"slices"
	"strings"

	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

// These are fields of the local observability contract, not a role-to-protocol
// catalog. Labels are presentation metadata; values come from scoped records.
var logSuggestionFields = []struct{ Name, Label string }{
	{"interface", "Interface"}, {"state", "Association state"}, {"procedure", "Procedure"},
	{"event", "Event"}, {"transport", "Transport"}, {"peer_node", "Peer node"},
	{"association_id", "Association ID"}, {"local_endpoint", "Local endpoint"},
	{"remote_endpoint", "Remote endpoint"}, {"ppid", "PPID"}, {"streams", "Streams"},
	{"run_id", "Run ID"}, {"ue_id", "UE alias"}, {"rnti", "RNTI"}, {"cell_id", "Cell ID"},
	{"cu_ue_f1ap_id", "CU UE F1AP ID"}, {"du_ue_f1ap_id", "DU UE F1AP ID"},
	{"ran_ue_ngap_id", "RAN UE NGAP ID"}, {"pdu_session_id", "PDU session ID"},
	{"srb_id", "SRB ID"}, {"drb_id", "DRB ID"}, {"correlation_id", "Correlation ID"},
}

func structuredLogValues(entry observability.LogEntry) map[string]string {
	values := map[string]string{"run_id": entry.RunID, "correlation_id": entry.CorrelationID}
	if e := entry.Entity; e != nil {
		values["ue_id"], values["rnti"], values["cell_id"] = e.UEID, e.RNTI, e.CellID
		values["cu_ue_f1ap_id"], values["du_ue_f1ap_id"], values["ran_ue_ngap_id"] = e.CUUEF1APID, e.DUUEF1APID, e.RANUENGAPID
		values["pdu_session_id"], values["srb_id"], values["drb_id"] = e.PDUSessionID, e.SRBID, e.DRBID
	}
	if a := entry.Association; a != nil {
		values["interface"], values["state"], values["procedure"], values["event"] = a.Interface, a.State, a.Procedure, a.Event
		values["transport"], values["peer_node"], values["association_id"] = a.Transport, a.PeerNode, a.AssociationID
		values["local_endpoint"], values["remote_endpoint"], values["ppid"], values["streams"] = a.LocalEndpoint, a.RemoteEndpoint, a.PPID, a.Streams
	}
	// Packet observations contribute searchable protocol/path fields only.
	// They do not supply association health, peer identity or stream count.
	if m := entry.MessageContext; m != nil {
		values["interface"], values["procedure"] = m.Interface, m.Procedure
		values["association_id"] = m.AssociationID
		values["local_endpoint"], values["remote_endpoint"] = m.LocalEndpoint, m.RemoteEndpoint
	}
	return values
}

func (s *Server) gnbLogFacets(snapshots []observability.Snapshot, filters gnbLogFilters) gnbLogFacets {
	result := gnbLogFacets{Components: []string{}, Layers: []string{}, ModulesByLayer: map[string][]string{},
		ConfiguredModulesByLayer: map[string][]string{}, Values: map[string][]string{}}
	components, layers := map[string]struct{}{}, map[string]struct{}{}
	modules, configured, values := map[string]map[string]struct{}{}, map[string]map[string]struct{}{}, map[string]map[string]struct{}{}
	add := func(sets map[string]map[string]struct{}, key, value string) {
		if key == "" || value == "" {
			return
		}
		if sets[key] == nil {
			sets[key] = map[string]struct{}{}
		}
		sets[key][value] = struct{}{}
	}
	policies := s.componentLogPolicies()
	for _, snapshot := range snapshots {
		if snapshot.Scope != observability.ScopeGNB || (filters.Role != "" && snapshot.Role != filters.Role) {
			continue
		}
		components[snapshot.Name] = struct{}{}
		if filters.Component != "" && snapshot.Name != filters.Component {
			continue
		}
		for _, module := range policies[snapshot.Name] {
			// Same hierarchy as libs/logger.Module: first segment is the layer.
			layer, _, _ := strings.Cut(module, ".")
			layers[layer] = struct{}{}
			add(modules, layer, module)
			add(configured, layer, module)
		}
		for _, entry := range snapshot.Logs {
			if entry.Layer != "" {
				layers[entry.Layer] = struct{}{}
			}
			add(modules, entry.Layer, entry.Module)
			if (filters.Layer != "" && !strings.EqualFold(entry.Layer, filters.Layer)) ||
				(filters.Module != "" && !strings.EqualFold(entry.Module, filters.Module)) {
				continue
			}
			for field, value := range structuredLogValues(entry) {
				add(values, field, value)
			}
		}
	}
	result.Components, result.Layers = sortedLogFacet(components), sortedLogFacet(layers)
	for layer, set := range modules {
		result.ModulesByLayer[layer] = sortedLogFacet(set)
	}
	for layer, set := range configured {
		result.ConfiguredModulesByLayer[layer] = sortedLogFacet(set)
	}
	for _, field := range logSuggestionFields {
		result.Values[field.Name] = sortedLogFacet(values[field.Name])
	}
	return result
}

// Only a ready effective document with the canonical instance, role and gNB
// ownership may supply policy choices. No guessed CU/DU module lists, private
// URLs, arbitrary configuration values, or stale policy documents are exposed.
func (s *Server) componentLogPolicies() map[string][]string {
	policies := map[string][]string{}
	if s.deps.Topology == nil || s.deps.Observability == nil {
		return policies
	}
	topology := s.deps.Topology.Snapshot()
	if topology.Validate() != nil {
		return policies
	}
	configs := s.deps.Observability.EffectiveConfigs("")
	for _, component := range topology.Components {
		for _, config := range configs {
			if config.Name != component.ID || config.Role != string(component.Role) ||
				config.Scope != observability.ScopeGNB || config.Status != "ready" || config.Document == nil ||
				config.Document.Role != string(component.Role) || config.Document.Instance != component.Observability.EffectiveConfigInstance {
				continue
			}
			owned := false
			for _, gnb := range topology.GNBs {
				if slices.Contains(config.GNBIDs, gnb.ID) && (gnb.CUCPComponent == component.ID ||
					slices.Contains(gnb.CUUPComponents, component.ID) || slices.Contains(gnb.DUComponents, component.ID)) {
					owned = true
					break
				}
			}
			if !owned {
				continue
			}
			for _, key := range []string{"log_module_levels", "c_log_module_levels"} {
				for _, row := range thresholdRows(config.Document.Config[key]) {
					module := strings.ToLower(strings.TrimSpace(row["name"]))
					if module != "" {
						policies[component.ID] = append(policies[component.ID], module)
					}
				}
			}
		}
	}
	return policies
}

func logSuggestionRows(facets gnbLogFacets) []map[string]any {
	rows := make([]map[string]any, 0, len(logSuggestionFields))
	for _, field := range logSuggestionFields {
		rows = append(rows, map[string]any{"name": field.Name, "label": field.Label, "values": facets.Values[field.Name]})
	}
	return rows
}
