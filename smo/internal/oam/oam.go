// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Config — internal observability listener.
type Config struct {
	Enable                 bool          `yaml:"enable"`
	HTTPBind               string        `yaml:"http_bind"` // ip:port; empty disables
	AuditRingEntries       int           `yaml:"audit_ring_entries"`
	KPISeriesEntries       int           `yaml:"kpi_series_entries"`
	ShutdownTimeout        time.Duration `yaml:"shutdown_timeout"`
	AlarmCorrelationWindow time.Duration `yaml:"alarm_correlation_window"`
	Retry                  RetryConfig   `yaml:"retry"`
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Manager bundles SMO-internal health, metrics, and audit.
// It is the first subsystem brought up in main so that subsequent
// boot failures get reported through the same channel as steady-
// state alarms.
type Manager struct {
	cfg     Config
	log     Logger
	metrics *Metrics
	audit   *Audit

	healthy atomic.Bool

	srvMu sync.Mutex
	srv   *http.Server
}

// New constructs a Manager with empty metric/audit buffers.
func New(cfg Config, log Logger) *Manager {
	m := &Manager{
		cfg:     cfg,
		log:     log,
		metrics: NewMetrics(),
		audit:   NewAudit(cfg.AuditRingEntries),
	}
	m.healthy.Store(true)
	return m
}

// Metrics exposes the shared registry to other subsystems so they
// can register their counters at construction time.
func (m *Manager) Metrics() *Metrics { return m.metrics }

// Audit exposes the audit sink.
func (m *Manager) Audit() *Audit { return m.audit }

// SetHealthy toggles the readiness probe.
func (m *Manager) SetHealthy(v bool) { m.healthy.Store(v) }

// Start binds the HTTP listener.
func (m *Manager) Start(ctx context.Context) error {
	if m.cfg.HTTPBind == "" {
		if !m.cfg.Enable {
			m.log.Infof("[oam] disabled")
			return nil
		}
		m.log.Infof("[oam] HTTP listener disabled (no bind)")
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", m.handleHealth)
	mux.HandleFunc("/readyz", m.handleReady)
	mux.HandleFunc("/metrics", m.metrics.ServeHTTP)
	mux.HandleFunc("/audit", m.audit.ServeHTTP)

	srv := &http.Server{Addr: m.cfg.HTTPBind, Handler: mux}
	m.srvMu.Lock()
	m.srv = srv
	m.srvMu.Unlock()
	go func() {
		m.log.Infof("[oam] listening on %s", m.cfg.HTTPBind)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.log.Warnf("[oam] ListenAndServe: %v", err)
		}
	}()
	return nil
}

// Stop shuts the HTTP listener down.
func (m *Manager) Stop() {
	m.srvMu.Lock()
	srv := m.srv
	m.srv = nil
	m.srvMu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), m.cfg.ShutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func (m *Manager) handleHealth(w http.ResponseWriter, r *http.Request) {
	if m.healthy.Load() {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
}

func (m *Manager) handleReady(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ready"))
}

// ───── Metrics ────────────────────────────────────────────────────

// Metrics is a tiny Prometheus-style counter+gauge registry. Avoids
// pulling in the full client_golang dependency until we actually need
// histograms / summaries. Text exposition is `# TYPE … counter|gauge`
// plus `name{labels} value` lines.
type Metrics struct {
	mu       sync.RWMutex
	counters map[string]*Counter
	gauges   map[string]*Gauge
}

// Counter — monotonic uint64.
type Counter struct {
	name string
	help string
	v    atomic.Uint64
}

// Inc adds n (must be non-negative).
func (c *Counter) Inc(n uint64) { c.v.Add(n) }

// Get returns the current value.
func (c *Counter) Get() uint64 { return c.v.Load() }

// Gauge — settable int64.
type Gauge struct {
	name string
	help string
	v    atomic.Int64
}

// Set replaces the gauge value.
func (g *Gauge) Set(v int64) { g.v.Store(v) }

// Add adjusts the gauge.
func (g *Gauge) Add(delta int64) { g.v.Add(delta) }

// Get returns the current value.
func (g *Gauge) Get() int64 { return g.v.Load() }

// NewMetrics returns an empty registry.
func NewMetrics() *Metrics {
	return &Metrics{
		counters: make(map[string]*Counter),
		gauges:   make(map[string]*Gauge),
	}
}

// Counter registers (or returns the existing) counter.
func (m *Metrics) Counter(name, help string) *Counter {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.counters[name]; ok {
		return c
	}
	c := &Counter{name: name, help: help}
	m.counters[name] = c
	return c
}

// Gauge registers (or returns the existing) gauge.
func (m *Metrics) Gauge(name, help string) *Gauge {
	m.mu.Lock()
	defer m.mu.Unlock()
	if g, ok := m.gauges[name]; ok {
		return g
	}
	g := &Gauge{name: name, help: help}
	m.gauges[name] = g
	return g
}

// ServeHTTP renders Prometheus text exposition.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	m.mu.RLock()
	defer m.mu.RUnlock()
	names := make([]string, 0, len(m.counters)+len(m.gauges))
	for n := range m.counters {
		names = append(names, n)
	}
	for n := range m.gauges {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if c, ok := m.counters[n]; ok {
			if c.help != "" {
				_, _ = w.Write([]byte("# HELP " + c.name + " " + c.help + "\n"))
			}
			_, _ = w.Write([]byte("# TYPE " + c.name + " counter\n"))
			_, _ = w.Write([]byte(c.name + " " + itoa(int64(c.Get())) + "\n"))
			continue
		}
		if g, ok := m.gauges[n]; ok {
			if g.help != "" {
				_, _ = w.Write([]byte("# HELP " + g.name + " " + g.help + "\n"))
			}
			_, _ = w.Write([]byte("# TYPE " + g.name + " gauge\n"))
			_, _ = w.Write([]byte(g.name + " " + itoa(g.Get()) + "\n"))
		}
	}
}

// ───── HTTP shared helpers ────────────────────────────────────────

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
