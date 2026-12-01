// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Config — R1 surface config.
type Config struct {
	Enable   bool       `yaml:"enable"`
	HTTPBind string     `yaml:"http_bind"` // ip:port for the JSON adapter
	GRPCBind string     `yaml:"grpc_bind"` // ip:port for the gRPC service
	Auth     AuthConfig `yaml:"auth"`
	// StateFile persists registered rApps + service bindings.
	StateFile                 string        `yaml:"state_file"`
	ReplayBuffer              int           `yaml:"replay_buffer"`
	DefaultInboxEntries       int           `yaml:"default_inbox_entries"`
	RecentEventEntries        int           `yaml:"recent_event_entries"`
	MaxRequestBodyBytes       int64         `yaml:"max_request_body_bytes"`
	HTTPReadHeaderTimeout     time.Duration `yaml:"http_read_header_timeout"`
	HTTPReadTimeout           time.Duration `yaml:"http_read_timeout"`
	HTTPWriteTimeout          time.Duration `yaml:"http_write_timeout"`
	ShutdownTimeout           time.Duration `yaml:"shutdown_timeout"`
	IntentPollInterval        time.Duration `yaml:"intent_poll_interval"`
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// RAppID is the Hub-allocated handle for each connected rApp.
type RAppID uint64

// BufferedEvent — replayable event with a monotonic id.
type BufferedEvent struct {
	ID    uint64
	Event Event
}

// eventRing — bounded ring buffer for Last-Event-ID replay.
type eventRing struct {
	mu   sync.Mutex
	ring []BufferedEvent
	cap  int
}

func newEventRing(cap int) *eventRing {
	return &eventRing{cap: cap}
}

func (r *eventRing) append(e BufferedEvent) {
	r.mu.Lock()
	if len(r.ring) >= r.cap {
		r.ring = r.ring[1:]
	}
	r.ring = append(r.ring, e)
	r.mu.Unlock()
}

func (r *eventRing) since(id uint64) []BufferedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]BufferedEvent, 0)
	for _, e := range r.ring {
		if e.ID > id {
			out = append(out, e)
		}
	}
	return out
}

// rAppEntry — one connected rApp.
type rAppEntry struct {
	id        RAppID
	name      string
	services  []string // R1 service categories the rApp subscribed to
	inbox     chan Event
	buffer    *eventRing
	nextEvent atomic.Uint64
	dropped   atomic.Uint64
	createdAt time.Time
}

// Event — one fan-out item delivered to a subscribed rApp.
type Event struct {
	Service string `json:"service"` // e.g. "data-access", "ml-workflow"
	Type    string `json:"type"`
	Body    []byte `json:"body"`
}

// Hub mediates between the SMO and connected rApps. Mirrors the
// xapp.Hub pattern in ric/internal/xapp.
type Hub struct {
	cfg    Config
	log    Logger
	nextID atomic.Uint64

	mu        sync.RWMutex
	rapps     map[RAppID]*rAppEntry
	byService map[string][]RAppID

	tokens *tokenStore

	// Hub-level recent events ring: the dashboard's /rapps page
	// renders the last N (default 50) published events so operators
	// can verify producers without subscribing an rApp themselves.
	recentMu sync.Mutex
	recent   []RecentEvent

	stopOnce sync.Once
	stopCh   chan struct{}

	srvMu sync.Mutex
	srv   *http.Server
}

// RecentEvent extends Event with metadata the dashboard renders.
type RecentEvent struct {
	At          time.Time `json:"at"`
	Event       Event     `json:"event"`
	Subscribers int       `json:"subscribers"`
}

// New constructs an unstarted Hub.
func New(cfg Config, log Logger) *Hub {
	return &Hub{
		cfg:       cfg,
		log:       log,
		rapps:     make(map[RAppID]*rAppEntry),
		byService: make(map[string][]RAppID),
		tokens:    newTokenStore(),
		stopCh:    make(chan struct{}),
	}
}

// Start binds the HTTP adapter listener.
func (h *Hub) Start(ctx context.Context) error {
	if !h.cfg.Enable {
		h.log.Infof("[rapp] disabled")
		return nil
	}
	if h.cfg.HTTPBind == "" {
		h.log.Infof("[rapp] HTTP listener disabled (no bind)")
		return nil
	}
	mux := http.NewServeMux()
	h.installRoutes(mux)
	srv := &http.Server{
		Addr: h.cfg.HTTPBind, Handler: mux,
		ReadHeaderTimeout: h.cfg.HTTPReadHeaderTimeout,
		ReadTimeout:       h.cfg.HTTPReadTimeout,
		WriteTimeout:      h.cfg.HTTPWriteTimeout,
	}
	h.srvMu.Lock()
	h.srv = srv
	h.srvMu.Unlock()
	go func() {
		h.log.Infof("[rapp] R1/HTTP listening on %s", h.cfg.HTTPBind)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			h.log.Warnf("[rapp] ListenAndServe: %v", err)
		}
	}()
	return nil
}

// Stop closes the listener and drains the rApp inboxes.
func (h *Hub) Stop() {
	h.stopOnce.Do(func() {
		close(h.stopCh)
		h.srvMu.Lock()
		srv := h.srv
		h.srv = nil
		h.srvMu.Unlock()
		if srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), h.cfg.ShutdownTimeout)
			defer cancel()
			_ = srv.Shutdown(ctx)
		}
		h.mu.Lock()
		for _, r := range h.rapps {
			close(r.inbox)
		}
		h.mu.Unlock()
	})
}

// Register adds an rApp and returns its handle + inbox.
func (h *Hub) Register(name string, services []string, inboxSize int) (RAppID, <-chan Event) {
	if inboxSize <= 0 {
		inboxSize = h.cfg.DefaultInboxEntries
	}
	id := RAppID(h.nextID.Add(1))
	filtered := services[:0]
	for _, s := range services {
		if validService(s) {
			filtered = append(filtered, s)
		} else {
			h.log.Warnf("[rapp] register %q: dropping unknown service %q", name, s)
		}
	}
	r := &rAppEntry{
		id:        id,
		name:      name,
		services:  append([]string(nil), filtered...),
		inbox:     make(chan Event, inboxSize),
		buffer:    newEventRing(h.cfg.ReplayBuffer),
		createdAt: time.Now(),
	}
	h.mu.Lock()
	h.rapps[id] = r
	for _, s := range services {
		h.byService[s] = append(h.byService[s], id)
	}
	h.mu.Unlock()
	h.log.Infof("[rapp] registered id=%d name=%q services=%v", id, name, services)
	return id, r.inbox
}

// Unregister tears down an rApp.
func (h *Hub) Unregister(id RAppID) {
	h.mu.Lock()
	r, ok := h.rapps[id]
	if !ok {
		h.mu.Unlock()
		return
	}
	delete(h.rapps, id)
	for s, ids := range h.byService {
		out := ids[:0]
		for _, q := range ids {
			if q != id {
				out = append(out, q)
			}
		}
		if len(out) == 0 {
			delete(h.byService, s)
		} else {
			h.byService[s] = out
		}
	}
	h.mu.Unlock()
	close(r.inbox)
	h.log.Infof("[rapp] unregistered id=%d name=%q dropped=%d",
		id, r.name, r.dropped.Load())
}

// Publish fans an event out to every rApp subscribed to its service.
func (h *Hub) Publish(ev Event) {
	h.mu.RLock()
	ids := h.byService[ev.Service]
	rs := make([]*rAppEntry, 0, len(ids))
	for _, id := range ids {
		if r, ok := h.rapps[id]; ok {
			rs = append(rs, r)
		}
	}
	h.mu.RUnlock()

	h.appendRecent(ev, len(rs))

	for _, r := range rs {
		select {
		case r.inbox <- ev:
			if r.buffer != nil {
				r.buffer.append(BufferedEvent{ID: r.nextEvent.Add(1), Event: ev})
			}
		default:
			r.dropped.Add(1)
		}
	}
}

// appendRecent stores the published event in the bounded ring used
// by the dashboard's "Recent events" panel.
func (h *Hub) appendRecent(ev Event, subscribers int) {
	h.recentMu.Lock()
	if len(h.recent) >= h.cfg.RecentEventEntries {
		h.recent = h.recent[1:]
	}
	h.recent = append(h.recent, RecentEvent{
		At:          time.Now(),
		Event:       ev,
		Subscribers: subscribers,
	})
	h.recentMu.Unlock()
}

// RecentEvents returns a snapshot of the last `n` Hub.Publish calls
// (most recent last). Zero or negative `n` returns the full ring.
func (h *Hub) RecentEvents(n int) []RecentEvent {
	h.recentMu.Lock()
	defer h.recentMu.Unlock()
	if n <= 0 || n >= len(h.recent) {
		out := make([]RecentEvent, len(h.recent))
		copy(out, h.recent)
		return out
	}
	out := make([]RecentEvent, n)
	copy(out, h.recent[len(h.recent)-n:])
	return out
}

// RAppInfo — snapshot of a registered rApp.
type RAppInfo struct {
	ID        RAppID    `json:"id"`
	Name      string    `json:"name"`
	Services  []string  `json:"services"`
	Events    uint64    `json:"events"`
	Dropped   uint64    `json:"dropped"`
	CreatedAt time.Time `json:"created_at"`
}

// Services returns the catalogue of R1 service categories this Hub
// supports.
func (h *Hub) Services() []string {
	out := make([]string, len(KnownServices))
	copy(out, KnownServices)
	return out
}

// List returns a snapshot of registered rApps.
func (h *Hub) List() []RAppInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]RAppInfo, 0, len(h.rapps))
	for _, r := range h.rapps {
		out = append(out, RAppInfo{
			ID:        r.id,
			Name:      r.name,
			Services:  append([]string(nil), r.services...),
			Events:    r.nextEvent.Load(),
			Dropped:   r.dropped.Load(),
			CreatedAt: r.createdAt,
		})
	}
	return out
}
