// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"

	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
)

// AuditDep is the narrow surface onto the audit recorder. Kept as
// an interface so tests can fake it (NopSink) and so the webservice
// doesn't drag in audit's internals.
type AuditDep interface {
	Record(audit.Event)
	List(limit int) []audit.Event
	ListFiltered(f audit.Filter) []audit.Event
	Count() int
	CountSince(t time.Time) int
	SubsystemCounts(since time.Time) map[string]int
	FilePath() string
}

// audit emits one event when a recorder is wired, ignores when not.
// Convenience helper for handlers — `s.audit(audit.Event{...})`
// keeps the call sites tight.
func (s *Server) audit(ev audit.Event) {
	if s.deps.Audit == nil {
		return
	}
	s.deps.Audit.Record(ev)
}

// handleSystemOverview — /system/.
func (s *Server) handleSystemOverview(w http.ResponseWriter, _ *http.Request) {
	uptime := time.Since(s.startedAt)
	ctx := pongo2.Context{
		"version":     s.version(),
		"build":       s.build(),
		"started_at":  s.startedAt.Format("2006-01-02 15:04:05 MST"),
		"uptime":      formatUptime(uptime),
		"go_version":  runtime.Version(),
		"goroutines":  runtime.NumGoroutine(),
		"listen_addr": s.cfg.ListenAddr,
		"modules":     s.moduleStatus(),
	}
	if s.deps.Audit != nil {
		now := time.Now()
		ctx["audit_total"] = s.deps.Audit.Count()
		ctx["audit_24h"] = s.deps.Audit.CountSince(now.Add(-24 * time.Hour))
		ctx["audit_1h"] = s.deps.Audit.CountSince(now.Add(-1 * time.Hour))
		ctx["audit_errors_24h"] = countErrors(s.deps.Audit.ListFiltered(audit.Filter{
			Status: "error",
			Since:  now.Add(-24 * time.Hour),
		}))
		ctx["audit_subsystems"] = topSubsystems(s.deps.Audit.SubsystemCounts(now.Add(-24 * time.Hour)))
		ctx["audit_recent"] = projectEvents(s.deps.Audit.List(10))
		ctx["audit_file"] = s.deps.Audit.FilePath()
	}
	s.render(w, "system.html", "system", ctx)
}

// handleSystemConfig — /system/config.
//
// Shows the effective dashboard configuration with secret values
// redacted. Read-only: changing config means editing the YAML and
// restarting the SMO.
func (s *Server) handleSystemConfig(w http.ResponseWriter, _ *http.Request) {
	rows := s.effectiveConfig()
	s.render(w, "system_config.html", "system", pongo2.Context{
		"rows": rows,
	})
}

// handleSystemAudit — /system/audit.
func (s *Server) handleSystemAudit(w http.ResponseWriter, r *http.Request) {
	if s.deps.Audit == nil {
		s.render(w, "system_audit.html", "system", pongo2.Context{})
		return
	}
	q := r.URL.Query()
	f := audit.Filter{
		Subsystem: q.Get("subsystem"),
		Actor:     q.Get("actor"),
		Action:    q.Get("action"),
		Status:    q.Get("status"),
		Limit:     200,
	}
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v > 0 && v <= 2000 {
		f.Limit = v
	}
	events := s.deps.Audit.ListFiltered(f)

	// Build pick-lists from the full ring so the filter form's
	// dropdowns reflect what's actually present.
	all := s.deps.Audit.List(0)
	subSet, actorSet, actionSet := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, ev := range all {
		if ev.Subsystem != "" {
			subSet[ev.Subsystem] = true
		}
		if ev.Actor != "" {
			actorSet[ev.Actor] = true
		}
		if ev.Action != "" {
			actionSet[ev.Action] = true
		}
	}
	s.render(w, "system_audit.html", "system", pongo2.Context{
		"events":     projectEvents(events),
		"subsystems": sortedKeys(subSet),
		"actors":     sortedKeys(actorSet),
		"actions":    sortedKeys(actionSet),
		"filter":     map[string]string{"subsystem": f.Subsystem, "actor": f.Actor, "action": f.Action, "status": f.Status},
		"audit_file": s.deps.Audit.FilePath(),
		"limit":      f.Limit,
		"total":      s.deps.Audit.Count(),
	})
}

// ── helpers ───────────────────────────────────────────────────────

// moduleStatus reports which subsystems are wired into the
// dashboard. Operator-facing health view — "what does this SMO
// actually have running?"
func (s *Server) moduleStatus() []map[string]any {
	mods := []struct {
		name string
		on   bool
		note string
	}{
		{"Targets", s.deps.Targets != nil, "Registry of managed NEs"},
		{"O1 (NETCONF)", s.deps.O1 != nil, "Per-target NETCONF/SSH sessions"},
		{"cmstore", s.deps.CM != nil, "Periodic <get-config> snapshots"},
		{"Intent reconciler", s.deps.Intent != nil, "Desired → applied state pusher"},
		{"A1 producer (Non-RT RIC)", s.deps.NonRTRIC != nil, "Policy emission to peer RICs"},
		{"rApp Hub (R1)", s.deps.RApp != nil, "rApp registration + lifecycle"},
		{"OAM (VES → FM/PM)", s.deps.OAM != nil, "Inbound VES events to alarm/KPI bridge"},
		{"NFO (O2dms)", s.deps.NFO != nil, "O-Cloud NF lifecycle reconcile"},
		{"Logs", s.deps.Logs != nil, "Per-target log ring"},
		{"Audit", s.deps.Audit != nil, "Operator-action audit recorder"},
	}
	out := make([]map[string]any, 0, len(mods))
	for _, m := range mods {
		out = append(out, map[string]any{
			"name": m.name,
			"on":   m.on,
			"note": m.note,
		})
	}
	return out
}

// effectiveConfig builds the read-only config table, redacting any
// secret value (anything whose key contains "password", "token",
// "key", "secret"). Avoids the operator needing to grep the YAML
// to confirm what the dashboard is actually running.
func (s *Server) effectiveConfig() []map[string]any {
	rows := []struct {
		section, key string
		value        any
		redact       bool
	}{
		{"Dashboard", "listen_addr", s.cfg.ListenAddr, false},
	}
	for _, p := range s.configPaths {
		rows = append(rows, struct {
			section, key string
			value        any
			redact       bool
		}{"Files", p.label, p.path, false})
	}
	for _, p := range s.configIntervals {
		rows = append(rows, struct {
			section, key string
			value        any
			redact       bool
		}{"Intervals", p.label, p.dur.String(), false})
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		val := ""
		if r.value != nil {
			val = formatValue(r.value)
		}
		if r.redact || looksSecret(r.key) {
			val = redact(val)
		}
		out = append(out, map[string]any{
			"section":  r.section,
			"key":      r.key,
			"value":    val,
			"redacted": r.redact || looksSecret(r.key),
		})
	}
	return out
}

func formatValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case time.Duration:
		return x.String()
	default:
		return ""
	}
}

func looksSecret(k string) bool {
	k = strings.ToLower(k)
	return strings.Contains(k, "password") ||
		strings.Contains(k, "token") ||
		strings.Contains(k, "secret") ||
		strings.HasSuffix(k, "_key") || strings.HasSuffix(k, "-key") ||
		k == "key"
}

func redact(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 4 {
		return "****"
	}
	return s[:2] + "…" + strings.Repeat("*", 4)
}

func countErrors(evs []audit.Event) int {
	n := 0
	for _, e := range evs {
		if e.Status == "error" {
			n++
		}
	}
	return n
}

func topSubsystems(counts map[string]int) []map[string]any {
	type kv struct {
		k string
		n int
	}
	pairs := make([]kv, 0, len(counts))
	for k, n := range counts {
		pairs = append(pairs, kv{k, n})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].n > pairs[j].n })
	if len(pairs) > 6 {
		pairs = pairs[:6]
	}
	out := make([]map[string]any, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, map[string]any{"subsystem": p.k, "count": p.n})
	}
	return out
}

func projectEvents(events []audit.Event) []map[string]any {
	out := make([]map[string]any, 0, len(events))
	for _, e := range events {
		out = append(out, map[string]any{
			"id":         e.ID,
			"at":         e.At.Format("2006-01-02 15:04:05"),
			"actor":      e.Actor,
			"subsystem":  e.Subsystem,
			"action":     e.Action,
			"resource":   e.Resource,
			"status":     e.Status,
			"message":    e.Message,
			"error":      e.Error,
			"before":     e.Before,
			"after":      e.After,
			"request_id": e.RequestID,
		})
	}
	return out
}

func formatUptime(d time.Duration) string {
	d = d.Round(time.Second)
	days := int(d / (24 * time.Hour))
	d -= time.Duration(days) * 24 * time.Hour
	hours := int(d / time.Hour)
	d -= time.Duration(hours) * time.Hour
	mins := int(d / time.Minute)
	if days > 0 {
		return strings.Join([]string{
			strconv.Itoa(days) + "d", strconv.Itoa(hours) + "h", strconv.Itoa(mins) + "m",
		}, " ")
	}
	if hours > 0 {
		return strconv.Itoa(hours) + "h " + strconv.Itoa(mins) + "m"
	}
	if mins > 0 {
		secs := int(d/time.Second) - mins*60
		return strconv.Itoa(mins) + "m " + strconv.Itoa(secs) + "s"
	}
	return strconv.Itoa(int(d/time.Second)) + "s"
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
