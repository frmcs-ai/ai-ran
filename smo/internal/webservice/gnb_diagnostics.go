// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
)

// handleGNBDiagnostics is the federated operator view. Components retain
// their own files and bounded rings; this page renders the latest bounded
// observations and links changes to the owning component's maintenance API.
func (s *Server) handleGNBDiagnostics(w http.ResponseWriter, r *http.Request) {
	gnbID := chi.URLParam(r, "id")
	ctx := s.gnbOperationsContext(gnbID)
	ctx.Update(pongo2.Context{
		"gnb_id":           gnbID,
		"gnb_tab":          "diagnostics",
		"logging_policies": s.gnbLoggingPolicies(gnbID),
	})
	s.render(w, "gnb_diagnostics.html", "gnb", ctx)
}

func (s *Server) gnbLoggingPolicies(gnbID string) []map[string]any {
	components := s.canonicalLocalConfigComponents(gnbID)
	proxyPaths := make(map[string]string, len(components))
	for _, component := range components {
		proxyPaths[component.ID] = localConfigProxyPath(gnbID, component.ID)
	}
	rows := make([]map[string]any, 0, len(components))
	seen := make(map[string]bool)
	if s.deps.Observability != nil {
		for _, snapshot := range s.deps.Observability.EffectiveConfigs(gnbID) {
			seen[snapshot.Name] = true
			row := map[string]any{"name": snapshot.Name, "role": snapshot.Role, "status": snapshot.Status,
				"error": snapshot.LastError, "modules": []map[string]string{}, "c_modules": []map[string]string{},
				"last_poll": formatOpsTime(snapshot.LastPollAt), "poll_age": formatObservationAge(snapshot.LastPollAt, time.Now().UTC()),
				"poll_interval": s.cfg.ObservabilityRefreshInterval.String()}
			if path, ok := proxyPaths[snapshot.Name]; ok {
				row["local_config_proxy_path"] = path
				row["component_path"] = gnbComponentPath(gnbID, snapshot.Name)
			}
			if snapshot.Document != nil {
				config := snapshot.Document.Config
				row["generated_at"] = formatOpsTime(snapshot.Document.GeneratedAt)
				row["config_age"] = formatObservationAge(snapshot.Document.GeneratedAt, time.Now().UTC())
				row["digest"] = shortDisplayDigest(snapshot.Document.DigestSHA256)
				row["log_level"] = scalarDisplay(config["log_level"])
				row["log_format"] = scalarDisplay(config["log_format"])
				row["log_file"] = scalarDisplay(config["log_file"])
				row["log_file_max_bytes"] = scalarDisplay(config["log_file_max_bytes"])
				row["log_file_max_backups"] = scalarDisplay(config["log_file_max_backups"])
				row["log_ring_entries"] = scalarDisplay(config["log_ring_entries"])
				row["modules"] = thresholdRows(config["log_module_levels"])
				row["c_modules"] = thresholdRows(config["c_log_module_levels"])
				captureEnabled, captureStreams := capturePolicySummary(config["diagnostics"])
				row["capture_enabled"] = captureEnabled
				row["capture_streams"] = captureStreams
			}
			rows = append(rows, row)
		}
	}
	for _, component := range components {
		if seen[component.ID] {
			continue
		}
		rows = append(rows, map[string]any{"name": component.ID, "role": string(component.Role),
			"status": "not-observed", "local_config_proxy_path": proxyPaths[component.ID],
			"component_path": gnbComponentPath(gnbID, component.ID),
			"last_poll":      "—", "poll_age": "never", "poll_interval": s.cfg.ObservabilityRefreshInterval.String(),
			"modules": []map[string]string{}, "c_modules": []map[string]string{}})
	}
	sort.Slice(rows, func(i, j int) bool { return fmt.Sprint(rows[i]["name"]) < fmt.Sprint(rows[j]["name"]) })
	return rows
}

func formatObservationAge(observedAt, now time.Time) string {
	if observedAt.IsZero() {
		return "never"
	}
	age := now.Sub(observedAt)
	if age < 0 {
		return "clock-ahead"
	}
	return age.Round(time.Second).String()
}

func shortDisplayDigest(value string) string {
	if len(value) <= 12 {
		return value
	}
	return value[:12]
}

func capturePolicySummary(value any) (bool, []string) {
	policy, ok := value.(map[string]any)
	if !ok {
		return false, []string{}
	}
	enabled, _ := policy["enabled"].(bool)
	streams, _ := policy["streams"].([]any)
	names := make([]string, 0, len(streams))
	for _, raw := range streams {
		stream, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name := strings.TrimSpace(fmt.Sprint(stream["name"]))
		if name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return enabled, names
}

func thresholdRows(value any) []map[string]string {
	levels, ok := value.(map[string]any)
	if !ok {
		return []map[string]string{}
	}
	names := make([]string, 0, len(levels))
	for name := range levels {
		names = append(names, name)
	}
	sort.Strings(names)
	rows := make([]map[string]string, 0, len(names))
	for _, name := range names {
		level := strings.ToUpper(strings.TrimSpace(fmt.Sprint(levels[name])))
		rows = append(rows, map[string]string{"name": name, "level": level})
	}
	return rows
}

func scalarDisplay(value any) string {
	if value == nil {
		return "--"
	}
	return fmt.Sprint(value)
}
