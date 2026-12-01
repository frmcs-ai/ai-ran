// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package fmfwd — Fault Management forwarder. Subscribes to the FM
// Store and fans alarm events out via:
//
//   - NETCONF notifications (IETF ietf-alarms model), through the
//     server's Notifier multiplexer.
//   - Optional HTTP POST to a configured upstream collector (the
//     SMO's VES endpoint typically).
//
// The forwarder is intentionally thin: heavy correlation / aggregation
// lives in the SMO; this is just the egress shim.
package fmfwd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/fm"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/netconf"
)

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Config — forwarder bindings.
type Config struct {
	// UpstreamURL is an optional HTTP POST sink for FM events
	// (e.g. SMO VES collector). Empty disables HTTP forwarding.
	UpstreamURL string
	// HTTPTimeout caps every outbound request.
	HTTPTimeout       time.Duration
	EventQueueEntries int
}

// Forwarder pumps alarms from fm.Store onto netconf.Notifier and
// optionally to an HTTP sink.
type Forwarder struct {
	cfg Config
	log Logger

	store    *fm.Store
	notifier *netconf.Notifier
	http     *http.Client

	stopOnce sync.Once
	stopCh   chan struct{}
}

// New constructs an unstarted Forwarder. notifier may be nil to skip
// NETCONF egress; store is required.
func New(cfg Config, store *fm.Store, notifier *netconf.Notifier, log Logger) *Forwarder {
	return &Forwarder{
		cfg:      cfg,
		log:      log,
		store:    store,
		notifier: notifier,
		http:     &http.Client{Timeout: cfg.HTTPTimeout},
		stopCh:   make(chan struct{}),
	}
}

// Start spawns the consumer goroutine.
func (f *Forwarder) Start(ctx context.Context) error {
	if f.cfg.HTTPTimeout <= 0 {
		return fmt.Errorf("fmfwd: http_timeout must be greater than zero")
	}
	if f.cfg.EventQueueEntries <= 0 {
		return fmt.Errorf("fmfwd: event_queue_entries must be greater than zero")
	}
	if f.cfg.UpstreamURL != "" {
		u, err := url.ParseRequestURI(f.cfg.UpstreamURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("fmfwd: upstream_url must be an absolute HTTP(S) URL")
		}
	}
	if f.store == nil {
		return fmt.Errorf("fmfwd: nil FM store")
	}
	ch, err := f.store.Subscribe(f.cfg.EventQueueEntries)
	if err != nil {
		return err
	}
	go f.run(ctx, ch)
	return nil
}

// Stop signals the consumer to wind down.
func (f *Forwarder) Stop() {
	f.stopOnce.Do(func() { close(f.stopCh) })
}

func (f *Forwarder) run(ctx context.Context, ch <-chan fm.AlarmEvent) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.stopCh:
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			f.forward(ctx, ev)
		}
	}
}

func (f *Forwarder) forward(ctx context.Context, ev fm.AlarmEvent) {
	if f.notifier != nil {
		f.notifier.PublishAlarm(
			ev.Alarm.Source,
			ev.Alarm.Type,
			ev.Alarm.Severity.String(),
			ev.Alarm.Specific,
		)
	}
	if f.cfg.UpstreamURL == "" {
		return
	}
	body := map[string]any{
		"event_type":       ev.EventType,
		"alarm_id":         ev.Alarm.ID,
		"source":           ev.Alarm.Source,
		"alarm_type":       ev.Alarm.Type,
		"probable_cause":   ev.Alarm.ProbableCause,
		"severity":         ev.Alarm.Severity.String(),
		"specific_problem": ev.Alarm.Specific,
		"first_raised":     ev.Alarm.FirstRaised,
		"last_change":      ev.Alarm.LastChange,
	}
	buf, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.cfg.UpstreamURL, bytes.NewReader(buf))
	if err != nil {
		f.log.Warnf("[fmfwd] build req: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.http.Do(req)
	if err != nil {
		f.log.Warnf("[fmfwd] POST %s: %v", f.cfg.UpstreamURL, err)
		return
	}
	_ = resp.Body.Close()
}
