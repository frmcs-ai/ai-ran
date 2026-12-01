// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// VESEvent — minimal VES Common Event Format envelope; mirrors the
// ONAP VES 7.x contract that O-RAN.WG10 inherits. Only the fields
// the SMO actually consumes are typed; the rest stays in `Extra`.
type VESEvent struct {
	Event struct {
		CommonEventHeader struct {
			Domain                  string `json:"domain"` // "fault" | "measurement" | "heartbeat" | …
			EventID                 string `json:"eventId"`
			EventName               string `json:"eventName"`
			EventType               string `json:"eventType,omitempty"`
			ReportingEntityName     string `json:"reportingEntityName,omitempty"`
			SourceName              string `json:"sourceName,omitempty"`
			Sequence                int64  `json:"sequence,omitempty"`
			StartEpochMicrosec      int64  `json:"startEpochMicrosec,omitempty"`
			LastEpochMicrosec       int64  `json:"lastEpochMicrosec,omitempty"`
			Priority                string `json:"priority,omitempty"`
			Version                 string `json:"version,omitempty"`
			VesEventListenerVersion string `json:"vesEventListenerVersion,omitempty"`
		} `json:"commonEventHeader"`
		FaultFields       json.RawMessage `json:"faultFields,omitempty"`
		MeasurementFields json.RawMessage `json:"measurementFields,omitempty"`
		HeartbeatFields   json.RawMessage `json:"heartbeatFields,omitempty"`
		Extra             map[string]any  `json:"-"`
	} `json:"event"`
}

// VESConsumer is the demux callback invoked per accepted VES event.
type VESConsumer interface {
	OnVESEvent(ev VESEvent)
}

// SourceConsumer is the multi-tenant flavour — same contract but the
// collector passes the parsed sourceName so consumers can fan out
// per managed function.
type SourceConsumer interface {
	OnVESEventFromSource(source string, ev VESEvent)
}

// VESCollector exposes an HTTPS endpoint matching the URL the SMO
// hands managed functions in their O1-managed configuration. It listens on the path
// of the URL; the listener address is the URL's host:port.
type VESCollector struct {
	url             string
	log             Logger
	shutdownTimeout time.Duration
	maxBodyBytes    int64

	consumerMu sync.RWMutex
	consumer   VESConsumer
	bySource   map[string]SourceConsumer

	srvMu sync.Mutex
	srv   *http.Server

	closed bool
}

// NewVESCollector parses `rawURL` (must be http/https with explicit
// host:port and path) and wires the listener.
func NewVESCollector(rawURL string, shutdownTimeout time.Duration, maxBodyBytes int64, log Logger) (*VESCollector, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("o1/ves: scheme must be http(s)")
	}
	if u.Host == "" {
		return nil, errors.New("o1/ves: URL missing host:port")
	}
	return &VESCollector{
		url:             rawURL,
		log:             log,
		shutdownTimeout: shutdownTimeout,
		maxBodyBytes:    maxBodyBytes,
		bySource:        make(map[string]SourceConsumer),
	}, nil
}

// SetSourceConsumer binds a per-source callback. Wildcard "" matches
// every event without a specific binding.
func (v *VESCollector) SetSourceConsumer(source string, c SourceConsumer) {
	v.consumerMu.Lock()
	v.bySource[source] = c
	v.consumerMu.Unlock()
}

// ClearSourceConsumer removes a per-source binding.
func (v *VESCollector) ClearSourceConsumer(source string) {
	v.consumerMu.Lock()
	delete(v.bySource, source)
	v.consumerMu.Unlock()
}

// SetConsumer wires (or unwires when nil) the event sink.
func (v *VESCollector) SetConsumer(c VESConsumer) {
	v.consumerMu.Lock()
	v.consumer = c
	v.consumerMu.Unlock()
}

// Start binds the listener and serves in the background.
func (v *VESCollector) Start(ctx context.Context) error {
	u, _ := url.Parse(v.url)
	path := u.Path
	if path == "" {
		path = "/"
	}
	mux := http.NewServeMux()
	mux.HandleFunc(path, v.handleEvent)

	srv := &http.Server{Addr: u.Host, Handler: mux}
	v.srvMu.Lock()
	v.srv = srv
	v.srvMu.Unlock()
	go func() {
		v.log.Infof("[o1/ves] collector listening on %s%s", u.Host, path)
		// TLS in production; plain HTTP is fine for the in-cluster
		// development bring-up.
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			v.log.Warnf("[o1/ves] ListenAndServe: %v", err)
		}
	}()
	return nil
}

// Stop shuts the listener down.
func (v *VESCollector) Stop() {
	v.srvMu.Lock()
	srv := v.srv
	v.closed = true
	v.srv = nil
	v.srvMu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), v.shutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func (v *VESCollector) handleEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, v.maxBodyBytes))
	if err != nil {
		http.Error(w, "read: "+err.Error(), http.StatusBadRequest)
		return
	}
	var ev VESEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
		return
	}
	source := ev.Event.CommonEventHeader.SourceName
	v.consumerMu.RLock()
	c := v.consumer
	sc, hasSrc := v.bySource[source]
	if !hasSrc {
		sc = v.bySource[""] // wildcard
	}
	v.consumerMu.RUnlock()
	if sc != nil {
		sc.OnVESEventFromSource(source, ev)
	}
	if c != nil {
		c.OnVESEvent(ev)
	}
	w.WriteHeader(http.StatusAccepted)
}
