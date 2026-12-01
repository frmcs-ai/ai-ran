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

const gnbOperationsSchemaVersion = "mmt.gnb.operations/v2"

// gnbOperationsRelationship deliberately excludes logs, KPIs, and faults.
// Those signals belong to the shared estate or RIC-domain scope and must not
// be relabelled as local to one gNB merely because a relationship exists.
type gnbOperationsRelationship struct {
	Name       string        `json:"name"`
	Role       string        `json:"role"`
	Scope      string        `json:"scope"`
	GNBIDs     []string      `json:"gnb_ids"`
	Healthy    bool          `json:"healthy"`
	Status     string        `json:"status"`
	LastPollAt time.Time     `json:"last_poll_at"`
	Latency    time.Duration `json:"latency"`
	LastError  string        `json:"last_error,omitempty"`
}

type gnbOperationsPayload struct {
	SchemaVersion string                      `json:"schema_version"`
	GNBID         string                      `json:"gnb_id"`
	Components    []observability.Snapshot    `json:"components"`
	Relationships []gnbOperationsRelationship `json:"relationships"`
}

func (s *Server) handleGNBOperationsJSON(w http.ResponseWriter, r *http.Request) {
	gnbID := chi.URLParam(r, "id")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	payload := gnbOperationsPayload{
		SchemaVersion: gnbOperationsSchemaVersion,
		GNBID:         gnbID, Components: []observability.Snapshot{},
		Relationships: []gnbOperationsRelationship{},
	}
	if s.deps.Observability == nil {
		_ = json.NewEncoder(w).Encode(payload)
		return
	}
	payload.Components, payload.Relationships = splitGNBOperations(s.deps.Observability.Snapshots(gnbID))
	_ = json.NewEncoder(w).Encode(payload)
}

func splitGNBOperations(snapshots []observability.Snapshot) ([]observability.Snapshot, []gnbOperationsRelationship) {
	components := make([]observability.Snapshot, 0, len(snapshots))
	relationships := make([]gnbOperationsRelationship, 0, len(snapshots))
	for _, snapshot := range snapshots {
		if snapshot.Scope == observability.ScopeGNB {
			components = append(components, snapshot)
			continue
		}
		relationships = append(relationships, gnbOperationsRelationship{
			Name: snapshot.Name, Role: snapshot.Role, Scope: snapshot.Scope,
			GNBIDs: append([]string(nil), snapshot.GNBIDs...), Healthy: snapshot.Healthy,
			Status: snapshot.Status, LastPollAt: snapshot.LastPollAt,
			Latency: snapshot.Latency, LastError: snapshot.LastError,
		})
	}
	return components, relationships
}

// gnbOperationsContext prepares compact maps for Pongo2. The underlying JSON
// endpoint retains the complete normalized records for automation and tests.
func (s *Server) gnbOperationsContext(gnbID string) pongo2.Context {
	var snapshots []observability.Snapshot
	if s.deps.Observability != nil {
		snapshots = s.deps.Observability.Snapshots(gnbID)
	}
	return s.operationsContext(snapshots)
}

// operationsContext renders only the snapshots selected by the caller's scope
// resolver. Component workspaces use the same projection with one exact target.
func (s *Server) operationsContext(snapshots []observability.Snapshot) pongo2.Context {
	ctx := pongo2.Context{
		"ops_components": []map[string]any{}, "ops_logs": []map[string]any{},
		"ops_relationships": []map[string]any{},
		"ops_kpis":          []map[string]any{}, "ops_faults": []map[string]any{},
		"ops_ues": []map[string]any{}, "ops_interfaces": []map[string]any{},
		"ops_total": 0, "ops_healthy": 0, "ops_degraded": 0,
		"ops_relationship_total": 0, "ops_relationship_healthy": 0,
		"ops_refresh_ms":          s.cfg.ObservabilityRefreshInterval.Milliseconds(),
		"ops_log_default_entries": s.cfg.LogDefaultEntries,
	}
	execution, relations := splitGNBOperations(snapshots)
	components := make([]map[string]any, 0, len(execution))
	relationships := make([]map[string]any, 0, len(relations))
	var logs []observability.LogEntry
	var kpis []observability.KPI
	var faults []observability.Fault
	healthy, degraded := 0, 0
	for _, snapshot := range execution {
		if snapshot.Healthy {
			healthy++
		} else {
			degraded++
		}
		components = append(components, map[string]any{
			"name": snapshot.Name, "role": snapshot.Role, "scope": snapshot.Scope, "status": snapshot.Status,
			"healthy": snapshot.Healthy, "last_poll": formatOpsTime(snapshot.LastPollAt),
			"latency": snapshot.Latency.Round(time.Millisecond).String(), "error": snapshot.LastError,
			"effective_config_status": snapshot.EffectiveConfigStatus,
			"effective_config_digest": snapshot.EffectiveConfigDigest,
			"effective_config_error":  snapshot.EffectiveConfigError,
			"log_count":               len(snapshot.Logs),
			"kpi_count":               len(snapshot.KPIs), "fault_count": len(snapshot.Faults),
		})
		logs = append(logs, snapshot.Logs...)
		kpis = append(kpis, snapshot.KPIs...)
		faults = append(faults, snapshot.Faults...)
	}
	relationshipHealthy := 0
	for _, relationship := range relations {
		if relationship.Healthy {
			relationshipHealthy++
		}
		relationships = append(relationships, map[string]any{
			"name": relationship.Name, "role": relationship.Role,
			"scope": relationship.Scope, "scope_label": relationshipScopeLabel(relationship.Scope),
			"status": relationship.Status, "healthy": relationship.Healthy,
			"last_poll": formatOpsTime(relationship.LastPollAt),
			"latency":   relationship.Latency.Round(time.Millisecond).String(),
			"error":     relationship.LastError, "gnb_count": len(relationship.GNBIDs),
			"gnb_ids": strings.Join(relationship.GNBIDs, ", "),
		})
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].At.After(logs[j].At) })
	sort.Slice(kpis, func(i, j int) bool {
		if kpis[i].Component != kpis[j].Component {
			return kpis[i].Component < kpis[j].Component
		}
		return kpis[i].Name < kpis[j].Name
	})
	sort.Slice(faults, func(i, j int) bool { return faults[i].At.After(faults[j].At) })
	ueRows := observedUERows(logs)
	interfaceRows := observedInterfaceRows(logs)
	logRows := make([]map[string]any, 0, len(logs))
	for _, entry := range logs {
		entity := map[string]string{}
		if entry.Entity != nil {
			entity = map[string]string{
				"cell_id": entry.Entity.CellID, "ue_id": entry.Entity.UEID, "rnti": entry.Entity.RNTI,
				"cu_ue_f1ap_id": entry.Entity.CUUEF1APID, "du_ue_f1ap_id": entry.Entity.DUUEF1APID,
				"ran_ue_ngap_id": entry.Entity.RANUENGAPID, "pdu_session_id": entry.Entity.PDUSessionID,
				"srb_id": entry.Entity.SRBID, "drb_id": entry.Entity.DRBID,
			}
		}
		association := map[string]string{}
		messageContextText := ""
		if entry.MessageContext != nil {
			messageContextText = entry.MessageContext.String()
		}
		if entry.Association != nil {
			association = map[string]string{
				"event": entry.Association.Event, "interface": entry.Association.Interface,
				"state": entry.Association.State, "transport": entry.Association.Transport,
				"procedure": entry.Association.Procedure, "local_endpoint": entry.Association.LocalEndpoint,
				"remote_endpoint": entry.Association.RemoteEndpoint, "peer_node": entry.Association.PeerNode,
				"association_id": entry.Association.AssociationID, "ppid": entry.Association.PPID,
				"streams": entry.Association.Streams,
			}
		}
		logRows = append(logRows, map[string]any{
			"sequence": entry.Sequence, "at": formatOpsTime(entry.At), "component": entry.Component,
			"role": entry.Role, "level": strings.ToUpper(entry.Level), "layer": entry.Layer, "module": entry.Module,
			"run_id": entry.RunID, "gnb_id": entry.GNBID, "correlation_id": entry.CorrelationID,
			"entity": entity, "association": association, "message_context": entry.MessageContext,
			"message_context_text": messageContextText, "sfn": entry.SFN, "slot": entry.Slot, "message": entry.Message,
		})
	}
	kpiRows := make([]map[string]any, 0, len(kpis))
	for _, kpi := range kpis {
		kpiRows = append(kpiRows, map[string]any{"component": kpi.Component, "role": kpi.Role, "name": kpi.Name, "value": kpi.Value})
	}
	faultRows := make([]map[string]any, 0, len(faults))
	for _, fault := range faults {
		faultRows = append(faultRows, map[string]any{"at": formatOpsTime(fault.At), "component": fault.Component, "role": fault.Role, "id": fault.ID, "severity": strings.ToUpper(fault.Severity), "source": fault.Source, "problem": fault.Problem})
	}
	ctx["ops_components"] = components
	ctx["ops_relationships"] = relationships
	ctx["ops_logs"] = logRows
	ctx["ops_kpis"] = kpiRows
	ctx["ops_faults"] = faultRows
	ctx["ops_ues"] = ueRows
	ctx["ops_interfaces"] = interfaceRows
	ctx["ops_total"] = len(execution)
	ctx["ops_healthy"] = healthy
	ctx["ops_degraded"] = degraded
	ctx["ops_relationship_total"] = len(relations)
	ctx["ops_relationship_healthy"] = relationshipHealthy
	ctx["ops_last_refresh"] = formatOpsTime(time.Now().UTC())
	facets := s.gnbLogFacets(execution, gnbLogFilters{})
	ctx["ops_log_facets"] = facets
	ctx["ops_log_suggestions"] = logSuggestionRows(facets)
	// Six primary controls fit one desktop row: component + layer/module/level
	// plus two suggestions. A dedicated component page uses the freed slot.
	ctx["ops_log_primary_suggestion_count"] = 2
	return ctx
}

type observedUE struct {
	UEID, RNTI, CellID, CUUEF1APID, DUUEF1APID, RANUENGAPID string
	PDUSessionID, SRBID, DRBID                              string
	LastSeen                                                time.Time
	Components                                              map[string]struct{}
}

// observedUERows projects only explicit structured entity fields from the
// retained CU/DU log contract. It deliberately does not parse messages or
// claim that an observed identity is a currently attached UE.
func observedUERows(logs []observability.LogEntry) []map[string]any {
	states := map[string]*observedUE{}
	for _, entry := range logs {
		entity := entry.Entity
		if entity == nil {
			continue
		}
		key := observedUEKey(entity.UEID, entity.RNTI, entity.RANUENGAPID, entity.CUUEF1APID, entity.DUUEF1APID)
		if key == "" {
			continue
		}
		state := states[key]
		if state == nil {
			state = &observedUE{LastSeen: entry.At, Components: map[string]struct{}{}}
			states[key] = state
		}
		if entry.At.After(state.LastSeen) {
			state.LastSeen = entry.At
		}
		fillObserved(&state.UEID, entity.UEID)
		fillObserved(&state.RNTI, entity.RNTI)
		fillObserved(&state.CellID, entity.CellID)
		fillObserved(&state.CUUEF1APID, entity.CUUEF1APID)
		fillObserved(&state.DUUEF1APID, entity.DUUEF1APID)
		fillObserved(&state.RANUENGAPID, entity.RANUENGAPID)
		fillObserved(&state.PDUSessionID, entity.PDUSessionID)
		fillObserved(&state.SRBID, entity.SRBID)
		fillObserved(&state.DRBID, entity.DRBID)
		if entry.Component != "" {
			state.Components[entry.Component] = struct{}{}
		}
	}
	rows := make([]map[string]any, 0, len(states))
	for _, state := range states {
		components := sortedLogFacet(state.Components)
		rows = append(rows, map[string]any{
			"ue_id": state.UEID, "rnti": state.RNTI, "cell_id": state.CellID,
			"cu_ue_f1ap_id": state.CUUEF1APID, "du_ue_f1ap_id": state.DUUEF1APID,
			"ran_ue_ngap_id": state.RANUENGAPID, "pdu_session_id": state.PDUSessionID,
			"srb_id": state.SRBID, "drb_id": state.DRBID,
			"components": strings.Join(components, ", "), "last_seen": formatOpsTime(state.LastSeen),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i]["last_seen"].(string) > rows[j]["last_seen"].(string) })
	return rows
}

func observedUEKey(ueID, rnti, ranUENGAPID, cuUEF1APID, duUEF1APID string) string {
	if rnti != "" {
		return "rnti:" + rnti
	}
	if ueID != "" {
		return "ue:" + ueID
	}
	if ranUENGAPID != "" {
		return "ngap:" + ranUENGAPID
	}
	if cuUEF1APID != "" || duUEF1APID != "" {
		return "f1:" + cuUEF1APID + ":" + duUEF1APID
	}
	return ""
}

func fillObserved(destination *string, value string) {
	if *destination == "" && value != "" {
		*destination = value
	}
}

// observedInterfaceRows keeps the latest explicit association event for each
// component/interface/peer identity. Shared SMO/RIC associations are absent
// because callers pass only gNB-scope CU/DU logs.
func observedInterfaceRows(logs []observability.LogEntry) []map[string]any {
	// Match the live diagram's timestamp/sequence ordering without mutating logs.
	ordered := append([]observability.LogEntry(nil), logs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].At.Equal(ordered[j].At) {
			return ordered[i].Sequence > ordered[j].Sequence
		}
		return ordered[i].At.After(ordered[j].At)
	})
	rowsByKey := map[[8]string]map[string]any{}
	for _, entry := range ordered {
		association := entry.Association
		if association == nil {
			continue
		}
		key := [8]string{entry.Component, entry.RunID, association.Interface, association.Transport,
			association.LocalEndpoint, association.PeerNode, association.AssociationID, association.RemoteEndpoint}
		if _, exists := rowsByKey[key]; exists {
			continue
		}
		rowsByKey[key] = map[string]any{
			"component": entry.Component, "role": entry.Role,
			"interface": association.Interface, "state": association.State,
			"transport": association.Transport, "event": association.Event,
			"procedure": association.Procedure, "peer_node": association.PeerNode,
			"association_id": association.AssociationID,
			"local_endpoint": association.LocalEndpoint, "remote_endpoint": association.RemoteEndpoint,
			"last_seen": formatOpsTime(entry.At),
		}
	}
	rows := make([]map[string]any, 0, len(rowsByKey))
	for _, row := range rowsByKey {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		left := rows[i]["component"].(string) + "\x00" + rows[i]["interface"].(string) + "\x00" + rows[i]["peer_node"].(string)
		right := rows[j]["component"].(string) + "\x00" + rows[j]["interface"].(string) + "\x00" + rows[j]["peer_node"].(string)
		return left < right
	})
	return rows
}

func relationshipScopeLabel(scope string) string {
	switch scope {
	case observability.ScopeEstate:
		return "Management plane"
	case observability.ScopeRICDomain:
		return "Control plane"
	default:
		return "Unknown relationship"
	}
}

func formatOpsTime(value time.Time) string {
	if value.IsZero() {
		return "—"
	}
	return value.UTC().Format(time.RFC3339)
}
