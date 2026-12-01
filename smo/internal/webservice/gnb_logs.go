// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

const gnbLogsSchemaVersion = "mmt.gnb.logs/v2"

type gnbLogFilters struct {
	Component      string `json:"component,omitempty"`
	Role           string `json:"role,omitempty"`
	Layer          string `json:"layer,omitempty"`
	Module         string `json:"module,omitempty"`
	Level          string `json:"level,omitempty"`
	RunID          string `json:"run_id,omitempty"`
	UEID           string `json:"ue_id,omitempty"`
	RNTI           string `json:"rnti,omitempty"`
	CellID         string `json:"cell_id,omitempty"`
	CUUEF1APID     string `json:"cu_ue_f1ap_id,omitempty"`
	DUUEF1APID     string `json:"du_ue_f1ap_id,omitempty"`
	RANUENGAPID    string `json:"ran_ue_ngap_id,omitempty"`
	PDUSessionID   string `json:"pdu_session_id,omitempty"`
	SRBID          string `json:"srb_id,omitempty"`
	DRBID          string `json:"drb_id,omitempty"`
	CorrelationID  string `json:"correlation_id,omitempty"`
	Interface      string `json:"interface,omitempty"`
	State          string `json:"state,omitempty"`
	Procedure      string `json:"procedure,omitempty"`
	Event          string `json:"event,omitempty"`
	Transport      string `json:"transport,omitempty"`
	PeerNode       string `json:"peer_node,omitempty"`
	AssociationID  string `json:"association_id,omitempty"`
	LocalEndpoint  string `json:"local_endpoint,omitempty"`
	RemoteEndpoint string `json:"remote_endpoint,omitempty"`
	PPID           string `json:"ppid,omitempty"`
	Streams        string `json:"streams,omitempty"`
	Query          string `json:"q,omitempty"`
	Limit          int    `json:"limit"`
}

type gnbLogsPayload struct {
	SchemaVersion string                   `json:"schema_version"`
	GNBID         string                   `json:"gnb_id"`
	Filters       gnbLogFilters            `json:"filters"`
	Facets        gnbLogFacets             `json:"facets"`
	Entries       []observability.LogEntry `json:"entries"`
}

// gnbLogFacets combines component-reported logging policy and retained records.
// Configured modules are not evidence that a component emitted a record.
// Identity/association choices always come from records, never role defaults.
type gnbLogFacets struct {
	Components               []string            `json:"components"`
	Layers                   []string            `json:"layers"`
	ModulesByLayer           map[string][]string `json:"modules_by_layer"`
	ConfiguredModulesByLayer map[string][]string `json:"configured_modules_by_layer"`
	Values                   map[string][]string `json:"values"`
}

func (s *Server) handleGNBLogsJSON(w http.ResponseWriter, r *http.Request) {
	filters, err := s.parseGNBLogFilters(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	gnbID := chi.URLParam(r, "id")
	var snapshots []observability.Snapshot
	if s.deps.Observability != nil {
		snapshots = s.deps.Observability.Snapshots(gnbID)
	}
	s.writeGNBLogsJSON(w, gnbID, filters, snapshots)
}

func (s *Server) writeGNBLogsJSON(w http.ResponseWriter, gnbID string, filters gnbLogFilters, snapshots []observability.Snapshot) {
	payload := gnbLogsPayload{
		SchemaVersion: gnbLogsSchemaVersion,
		GNBID:         gnbID,
		Filters:       filters,
		Facets:        s.gnbLogFacets(snapshots, filters),
		Entries:       []observability.LogEntry{},
	}
	if len(snapshots) > 0 {
		for _, snapshot := range snapshots {
			if snapshot.Scope != observability.ScopeGNB {
				continue
			}
			for _, entry := range snapshot.Logs {
				if matchesGNBLog(entry, filters) {
					payload.Entries = append(payload.Entries, entry)
				}
			}
		}
		sort.SliceStable(payload.Entries, func(i, j int) bool {
			if payload.Entries[i].At.Equal(payload.Entries[j].At) {
				return payload.Entries[i].Sequence > payload.Entries[j].Sequence
			}
			return payload.Entries[i].At.After(payload.Entries[j].At)
		})
		if len(payload.Entries) > filters.Limit {
			payload.Entries = payload.Entries[:filters.Limit]
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(payload)
}

func sortedLogFacet(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func (s *Server) parseGNBLogFilters(r *http.Request) (gnbLogFilters, error) {
	q := r.URL.Query()
	filters := gnbLogFilters{
		Component:      strings.TrimSpace(q.Get("component")),
		Role:           strings.ToLower(strings.TrimSpace(q.Get("role"))),
		Layer:          strings.ToLower(strings.TrimSpace(q.Get("layer"))),
		Module:         strings.TrimSpace(q.Get("module")),
		Level:          strings.ToUpper(strings.TrimSpace(q.Get("level"))),
		RunID:          strings.TrimSpace(q.Get("run_id")),
		UEID:           strings.TrimSpace(q.Get("ue_id")),
		RNTI:           strings.ToLower(strings.TrimSpace(q.Get("rnti"))),
		CellID:         strings.TrimSpace(q.Get("cell_id")),
		CUUEF1APID:     strings.TrimSpace(q.Get("cu_ue_f1ap_id")),
		DUUEF1APID:     strings.TrimSpace(q.Get("du_ue_f1ap_id")),
		RANUENGAPID:    strings.TrimSpace(q.Get("ran_ue_ngap_id")),
		PDUSessionID:   strings.TrimSpace(q.Get("pdu_session_id")),
		SRBID:          strings.TrimSpace(q.Get("srb_id")),
		DRBID:          strings.TrimSpace(q.Get("drb_id")),
		CorrelationID:  strings.TrimSpace(q.Get("correlation_id")),
		Interface:      strings.ToLower(strings.TrimSpace(q.Get("interface"))),
		State:          strings.ToLower(strings.TrimSpace(q.Get("state"))),
		Procedure:      strings.TrimSpace(q.Get("procedure")),
		Event:          strings.TrimSpace(q.Get("event")),
		Transport:      strings.ToLower(strings.TrimSpace(q.Get("transport"))),
		PeerNode:       strings.TrimSpace(q.Get("peer_node")),
		AssociationID:  strings.TrimSpace(q.Get("association_id")),
		LocalEndpoint:  strings.TrimSpace(q.Get("local_endpoint")),
		RemoteEndpoint: strings.TrimSpace(q.Get("remote_endpoint")),
		PPID:           strings.TrimSpace(q.Get("ppid")),
		Streams:        strings.TrimSpace(q.Get("streams")),
		Query:          strings.TrimSpace(q.Get("q")),
		Limit:          s.cfg.LogDefaultEntries,
	}
	if filters.Level != "" && filters.Level != "DEBUG" && filters.Level != "INFO" && filters.Level != "WARN" && filters.Level != "ERROR" {
		return gnbLogFilters{}, fmt.Errorf("level must be DEBUG, INFO, WARN, or ERROR")
	}
	if filters.Role != "" && filters.Role != "o-cu-cp" && filters.Role != "o-cu-up" && filters.Role != "o-du" {
		return gnbLogFilters{}, fmt.Errorf("role must be o-cu-cp, o-cu-up, or o-du")
	}
	if filters.RNTI != "" {
		if len(filters.RNTI) != 6 || !strings.HasPrefix(filters.RNTI, "0x") {
			return gnbLogFilters{}, fmt.Errorf("rnti must use canonical 0x0000 hexadecimal form")
		}
		if _, err := strconv.ParseUint(filters.RNTI[2:], 16, 16); err != nil {
			return gnbLogFilters{}, fmt.Errorf("rnti must use canonical 0x0000 hexadecimal form")
		}
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 || value > s.cfg.LogMaxEntries {
			return gnbLogFilters{}, fmt.Errorf("limit must be between 1 and %d", s.cfg.LogMaxEntries)
		}
		filters.Limit = value
	}
	return filters, nil
}

func matchesGNBLog(entry observability.LogEntry, filters gnbLogFilters) bool {
	if filters.Component != "" && !strings.EqualFold(entry.Component, filters.Component) {
		return false
	}
	if filters.Role != "" && !strings.EqualFold(entry.Role, filters.Role) {
		return false
	}
	if filters.Layer != "" && !strings.EqualFold(entry.Layer, filters.Layer) {
		return false
	}
	if filters.Module != "" && !strings.EqualFold(entry.Module, filters.Module) {
		return false
	}
	if filters.Level != "" && !strings.EqualFold(entry.Level, filters.Level) {
		return false
	}
	if filters.RunID != "" && entry.RunID != filters.RunID {
		return false
	}
	if filters.CorrelationID != "" && entry.CorrelationID != filters.CorrelationID {
		return false
	}
	if filters.UEID != "" && (entry.Entity == nil || entry.Entity.UEID != filters.UEID) {
		return false
	}
	if filters.RNTI != "" && (entry.Entity == nil || entry.Entity.RNTI != filters.RNTI) {
		return false
	}
	values := structuredLogValues(entry)
	if filters.Interface != "" && !strings.EqualFold(values["interface"], filters.Interface) {
		return false
	}
	if filters.State != "" && (entry.Association == nil || !strings.EqualFold(entry.Association.State, filters.State)) {
		return false
	}
	if filters.Procedure != "" && !strings.EqualFold(values["procedure"], filters.Procedure) {
		return false
	}
	if filters.Event != "" && (entry.Association == nil || !strings.EqualFold(entry.Association.Event, filters.Event)) {
		return false
	}
	if filters.Transport != "" && (entry.Association == nil || !strings.EqualFold(entry.Association.Transport, filters.Transport)) {
		return false
	}
	if filters.PeerNode != "" && (entry.Association == nil || !strings.EqualFold(entry.Association.PeerNode, filters.PeerNode)) {
		return false
	}
	if filters.AssociationID != "" && values["association_id"] != filters.AssociationID {
		return false
	}
	for field, want := range map[string]string{
		"cell_id": filters.CellID, "cu_ue_f1ap_id": filters.CUUEF1APID, "du_ue_f1ap_id": filters.DUUEF1APID,
		"ran_ue_ngap_id": filters.RANUENGAPID, "pdu_session_id": filters.PDUSessionID,
		"srb_id": filters.SRBID, "drb_id": filters.DRBID, "local_endpoint": filters.LocalEndpoint,
		"remote_endpoint": filters.RemoteEndpoint, "ppid": filters.PPID, "streams": filters.Streams,
	} {
		if want != "" && values[field] != want {
			return false
		}
	}
	return filters.Query == "" || strings.Contains(strings.ToLower(entry.Message), strings.ToLower(filters.Query))
}
