// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// RESTServer is the lightweight HTTP sibling to the NETCONF O1
// surface. Two consumers care:
//
//   - HTTP-only clients (vendor SDKs, scripts) that don't want
//     to speak SSH+NETCONF.
//   - Local liveness / counter scraping for kubectl / docker
//     healthchecks.
//
// Routes (intentionally minimal, expand per binary if needed):
//
//	GET /healthz          — liveness, returns 200 OK
//	GET /counters         — current snapshot of the bound CounterSource
//	GET /                 — index of routes
type RESTServer struct {
	cfg RESTConfig
	src CounterSource
	log Logger
	srv *http.Server
}

// RESTConfig is the bind config.
type RESTConfig struct {
	BindAddr          string
	NodeName          string // used in the `/` index
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
}

// NewRESTServer wires an unstarted REST server. Pass nil
// CounterSource if /counters isn't needed.
func NewRESTServer(cfg RESTConfig, src CounterSource, log Logger) (*RESTServer, error) {
	if cfg.BindAddr == "" || cfg.NodeName == "" ||
		cfg.ReadHeaderTimeout <= 0 || cfg.ReadTimeout <= 0 ||
		cfg.WriteTimeout <= 0 || cfg.IdleTimeout <= 0 || cfg.ShutdownTimeout <= 0 {
		return nil, fmt.Errorf("oam REST: bind, node name, and all timeouts are required")
	}
	return &RESTServer{cfg: cfg, src: src, log: log}, nil
}

// Start binds the listener + serves on a goroutine.
func (s *RESTServer) Start(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/counters", s.handleCounters)
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.HandleFunc("/", s.handleIndex)
	s.srv = &http.Server{
		Addr:              s.cfg.BindAddr,
		Handler:           mux,
		ReadHeaderTimeout: s.cfg.ReadHeaderTimeout,
		ReadTimeout:       s.cfg.ReadTimeout,
		WriteTimeout:      s.cfg.WriteTimeout,
		IdleTimeout:       s.cfg.IdleTimeout,
	}
	go func() {
		if s.log != nil {
			s.log.Infof("[oam.rest] listening on %s", s.cfg.BindAddr)
		}
		if err := s.srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			if s.log != nil {
				s.log.Warnf("[oam.rest] %v", err)
			}
		}
	}()
	return nil
}

// Stop shuts the server down with the configured grace period.
func (s *RESTServer) Stop() {
	if s.srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
}

func (s *RESTServer) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": "ok",
		"node":   s.cfg.NodeName,
		"time":   time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *RESTServer) handleCounters(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	out := map[string]any{
		"node":      s.cfg.NodeName,
		"snappedAt": time.Now().UTC().Format(time.RFC3339Nano),
		"counters":  map[string]uint64{},
	}
	if s.src != nil {
		out["counters"] = s.src.Snapshot()
	}
	_ = json.NewEncoder(w).Encode(out)
}

// handleMetrics renders the bound CounterSource in Prometheus text
// exposition format (0.0.4) so Prometheus / OpenMetrics scrapers can
// pull CU PM counters directly. Each counter becomes a gauge named
// ocu_<counter> with a `node` label.
func (s *RESTServer) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if s.src == nil {
		return
	}
	snap := s.src.Snapshot()
	names := make([]string, 0, len(snap))
	for n := range snap {
		names = append(names, n)
	}
	sort.Strings(names) // stable output for diffs / scrape parsers
	node := promLabelEscape(s.cfg.NodeName)
	var b strings.Builder
	for _, n := range names {
		metric := "ocu_" + promSanitize(n)
		fmt.Fprintf(&b, "# TYPE %s gauge\n", metric)
		fmt.Fprintf(&b, "%s{node=\"%s\"} %d\n", metric, node, snap[n])
	}
	_, _ = w.Write([]byte(b.String()))
}

// promSanitize maps a counter name to a valid Prometheus metric name
// ([a-zA-Z0-9_]) — non-conforming runs collapse to '_'.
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

func promLabelEscape(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return v
}

func (s *RESTServer) handleIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"node":   s.cfg.NodeName,
		"routes": []string{"/healthz", "/counters", "/metrics"},
		"note":   "REST sibling to the NETCONF O1 surface; lightweight observability + liveness",
	})
}
