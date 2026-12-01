// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Ph 68 — Prometheus exposition + aggregated health for the O-DU
// (the observability round the O-CU got in Ph 57).
package o1rpc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// MetricsSource is the gauge registry the /metrics endpoint scrapes
// (bridge.Counters satisfies it).
type MetricsSource interface {
	Sample() map[string]uint64
}

// AssocState reports one association's connectivity
// (f1ap.Manager / e2ap.Manager satisfy it).
type AssocState interface {
	Connected() bool
}

type healthDeps struct {
	mu   sync.RWMutex
	f1   AssocState
	e2   AssocState
	dpUp func() bool
}

// SetMetricsSource wires the /metrics gauge registry.
func (s *Server) SetMetricsSource(src MetricsSource) {
	s.health.mu.Lock()
	s.metrics = src
	s.health.mu.Unlock()
}

// SetHealthSources wires the /healthz aggregation inputs. Any nil
// source is reported as "absent" and does not fail the check.
func (s *Server) SetHealthSources(f1, e2 AssocState, dpUp func() bool) {
	s.health.mu.Lock()
	s.health.f1 = f1
	s.health.e2 = e2
	s.health.dpUp = dpUp
	s.health.mu.Unlock()
}

// handleMetrics renders every gauge in Prometheus text exposition
// format (odu_ prefix, node label), sorted for stable scrapes.
func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	s.health.mu.RLock()
	src := s.metrics
	s.health.mu.RUnlock()
	if src == nil {
		return
	}
	snap := src.Sample()
	names := make([]string, 0, len(snap))
	for n := range snap {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	node := promLabelEscape(s.cfg.MetricsNodeIdentity)
	for _, n := range names {
		metric := "odu_" + promSanitize(n)
		fmt.Fprintf(&b, "# TYPE %s gauge\n", metric)
		fmt.Fprintf(&b, "%s{node=\"%s\"} %d\n", metric, node, snap[n])
	}
	_, _ = w.Write([]byte(b.String()))
}

// handleHealth aggregates F1/E2 association state + data-path
// liveness (Ph 68 — previously an unconditional 200). Absent
// sources don't fail the check; a wired-but-down source does (503).
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	s.health.mu.RLock()
	f1, e2, dpUp := s.health.f1, s.health.e2, s.health.dpUp
	s.health.mu.RUnlock()

	state := func(a AssocState) string {
		if a == nil {
			return "absent"
		}
		if a.Connected() {
			return "up"
		}
		return "down"
	}
	body := map[string]string{
		"f1": state(f1),
		"e2": state(e2),
	}
	healthy := body["f1"] != "down" && body["e2"] != "down"
	if dpUp != nil {
		if dpUp() {
			body["datapath"] = "up"
		} else {
			body["datapath"] = "down"
			healthy = false
		}
	} else {
		body["datapath"] = "absent"
	}
	if healthy {
		body["status"] = "ok"
		w.WriteHeader(http.StatusOK)
	} else {
		body["status"] = "degraded"
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_ = json.NewEncoder(w).Encode(body)
}

// promSanitize maps a counter name onto the Prometheus metric
// charset ([a-zA-Z0-9_]); everything else collapses to '_'.
func promSanitize(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}

func promLabelEscape(value string) string {
	r := strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\"", "\\\"")
	return r.Replace(value)
}
