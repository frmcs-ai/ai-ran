// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// handleGNBConfigurationJSON returns the component-owned effective startup
// configuration snapshots associated with one logical gNB. The producer has
// already redacted secret values; the SMO does not synthesize missing fields.
func (s *Server) handleGNBConfigurationJSON(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if s.deps.Observability == nil {
		_ = json.NewEncoder(w).Encode([]observability.EffectiveSnapshot{})
		return
	}
	_ = json.NewEncoder(w).Encode(s.deps.Observability.EffectiveConfigs(chi.URLParam(r, "id")))
}

func (s *Server) handleGNBConfiguration(w http.ResponseWriter, r *http.Request) {
	gnbID := chi.URLParam(r, "id")
	rows := make([]map[string]any, 0)
	seen := make(map[string]struct{})
	canonicalComponents := s.canonicalLocalConfigComponents(gnbID)
	proxyPaths := make(map[string]string, len(canonicalComponents))
	for _, component := range canonicalComponents {
		proxyPaths[component.ID] = localConfigProxyPath(gnbID, component.ID)
	}
	if s.deps.Observability != nil {
		for _, snapshot := range s.deps.Observability.EffectiveConfigs(gnbID) {
			seen[snapshot.Name] = struct{}{}
			row := map[string]any{
				"name":      snapshot.Name,
				"role":      snapshot.Role,
				"status":    snapshot.Status,
				"last_poll": formatOpsTime(snapshot.LastPollAt),
				"error":     snapshot.LastError,
			}
			if proxyPath, ok := proxyPaths[snapshot.Name]; ok {
				row["local_config_proxy_path"] = proxyPath
			}
			if snapshot.Document != nil {
				pretty, err := json.MarshalIndent(snapshot.Document, "", "  ")
				if err != nil {
					row["status"] = "invalid"
					row["error"] = "render effective configuration: " + err.Error()
				} else {
					row["raw_json"] = string(pretty)
					groups, count := effectiveConfigDisplayGroups(snapshot.Document.Config)
					row["groups"] = groups
					row["parameter_count"] = count
					row["instance"] = snapshot.Document.Instance
					row["source"] = snapshot.Document.Source
					row["generated_at"] = formatOpsTime(snapshot.Document.GeneratedAt)
					row["digest"] = snapshot.Document.DigestSHA256
					row["redacted_paths"] = snapshot.Document.RedactedPaths
				}
			}
			rows = append(rows, row)
		}
	}
	rows = appendCanonicalLocalConfigRows(gnbID, rows, seen, canonicalComponents)
	s.render(w, "gnb_configuration.html", "gnb", pongo2.Context{
		"gnb_id":     gnbID,
		"gnb_tab":    "configuration",
		"components": rows,
	})
}

// appendCanonicalLocalConfigRows keeps draft and temporarily unobserved
// components operable without inventing an effective configuration snapshot.
// Only exact canonical membership produces a proxy link.
func (s *Server) canonicalLocalConfigComponents(gnbID string) []topology.Component {
	if s.deps.Topology == nil {
		return nil
	}
	document := s.deps.Topology.Snapshot()
	if err := document.Validate(); err != nil {
		return nil
	}
	var selected *topology.GNB
	for index := range document.GNBs {
		if document.GNBs[index].ID == gnbID {
			selected = &document.GNBs[index]
			break
		}
	}
	if selected == nil {
		return nil
	}
	componentByID := make(map[string]topology.Component, len(document.Components))
	for _, component := range document.Components {
		componentByID[component.ID] = component
	}
	ids := make([]string, 0, 1+len(selected.CUUPComponents)+len(selected.DUComponents)+len(selected.RICComponents))
	if selected.CUCPComponent != "" {
		ids = append(ids, selected.CUCPComponent)
	}
	ids = append(ids, selected.CUUPComponents...)
	ids = append(ids, selected.DUComponents...)
	ids = append(ids, selected.RICComponents...)
	components := make([]topology.Component, 0, len(ids))
	for _, id := range ids {
		component, exists := componentByID[id]
		if exists && component.LocalOperator.URL != "" {
			components = append(components, component)
		}
	}
	return components
}

func appendCanonicalLocalConfigRows(gnbID string, rows []map[string]any, seen map[string]struct{},
	components []topology.Component) []map[string]any {
	for _, component := range components {
		id := component.ID
		if _, exists := seen[id]; exists {
			continue
		}
		rows = append(rows, map[string]any{
			"name": id, "role": string(component.Role), "status": "not-configured",
			"local_config_proxy_path": localConfigProxyPath(gnbID, id),
		})
	}
	return rows
}

// effectiveConfigDisplayGroups turns the component-owned JSON-compatible tree
// into stable scalar paths for the human view. It does not reinterpret values,
// infer defaults, or alter the raw document returned by the JSON endpoint.
func effectiveConfigDisplayGroups(config map[string]any) ([]map[string]any, int) {
	keys := make([]string, 0, len(config))
	for key := range config {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	groups := make([]map[string]any, 0, len(keys)+1)
	general := make([]map[string]any, 0)
	total := 0
	for _, key := range keys {
		value := config[key]
		switch value.(type) {
		case map[string]any, []any:
			rows := make([]map[string]any, 0)
			appendEffectiveConfigRows(&rows, key, value)
			groups = append(groups, map[string]any{"name": key, "rows": rows, "count": len(rows)})
			total += len(rows)
		default:
			appendEffectiveConfigRows(&general, key, value)
			total++
		}
	}
	if len(general) > 0 {
		groups = append([]map[string]any{{"name": "general", "rows": general, "count": len(general)}}, groups...)
	}
	return groups, total
}

func appendEffectiveConfigRows(rows *[]map[string]any, path string, value any) {
	switch typed := value.(type) {
	case map[string]any:
		if len(typed) == 0 {
			appendEffectiveConfigScalar(rows, path, "{}", "object")
			return
		}
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			appendEffectiveConfigRows(rows, path+"."+key, typed[key])
		}
	case []any:
		if len(typed) == 0 {
			appendEffectiveConfigScalar(rows, path, "[]", "array")
			return
		}
		for i, item := range typed {
			appendEffectiveConfigRows(rows, fmt.Sprintf("%s[%d]", path, i), item)
		}
	default:
		kind := "number"
		display := fmt.Sprint(typed)
		switch typed.(type) {
		case nil:
			kind, display = "null", "null"
		case string:
			kind = "string"
		case bool:
			kind = "boolean"
		}
		appendEffectiveConfigScalar(rows, path, display, kind)
	}
}

func appendEffectiveConfigScalar(rows *[]map[string]any, path, value, kind string) {
	*rows = append(*rows, map[string]any{
		"path": path, "value": value, "kind": kind,
		"redacted": value == "<redacted>",
		"search":   strings.ToLower(path + " " + value + " " + kind),
	})
}
