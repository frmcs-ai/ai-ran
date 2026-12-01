// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xapp

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2ap"
)

// HTTPConfig — listener for xApps that talk to the RIC over JSON.
type HTTPConfig struct {
	Enable                  bool          `yaml:"enable"`
	BindAddr                string        `yaml:"bind_addr"`
	BearerTokenFile         string        `yaml:"bearer_token_file"`
	TLSCertFile             string        `yaml:"tls_cert_file"`
	TLSKeyFile              string        `yaml:"tls_key_file"`
	ReadHeaderTimeout       time.Duration `yaml:"read_header_timeout"`
	ReadTimeout             time.Duration `yaml:"read_timeout"`
	WriteTimeout            time.Duration `yaml:"write_timeout"`
	IdleTimeout             time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout         time.Duration `yaml:"shutdown_timeout"`
	OperationTimeout        time.Duration `yaml:"operation_timeout"`
	PolicyEventQueueEntries int           `yaml:"policy_event_queue_entries"`
	LogDefaultLimit         int           `yaml:"log_default_limit"`
	LogMaxLimit             int           `yaml:"log_max_limit"`
}

// Validate rejects omitted local listener policy. O-RAN A1/O1 normative
// specifications are not checked in, so these values are explicitly local
// deployment policy and are not represented as standards-derived defaults.
func (c HTTPConfig) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.BindAddr == "" {
		return errors.New("xapp/http: bind_addr required when enabled")
	}
	if c.BearerTokenFile == "" {
		return errors.New("xapp/http: bearer_token_file required when enabled")
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return errors.New("xapp/http: tls_cert_file and tls_key_file must be supplied together")
	}
	if c.ReadHeaderTimeout <= 0 || c.ReadTimeout <= 0 || c.WriteTimeout <= 0 || c.IdleTimeout <= 0 {
		return errors.New("xapp/http: all HTTP timeouts must be > 0")
	}
	if c.ShutdownTimeout <= 0 || c.OperationTimeout <= 0 {
		return errors.New("xapp/http: shutdown_timeout and operation_timeout must be > 0")
	}
	if c.PolicyEventQueueEntries <= 0 {
		return errors.New("xapp/http: policy_event_queue_entries must be > 0")
	}
	if c.LogDefaultLimit <= 0 {
		return errors.New("xapp/http: log_default_limit must be > 0")
	}
	if c.LogMaxLimit < c.LogDefaultLimit {
		return errors.New("xapp/http: log_max_limit must be >= log_default_limit")
	}
	return nil
}

// HTTPServer exposes the Hub over HTTP/JSON. Endpoints:
//
//	POST   /xapps                       register an xApp.
//	DELETE /xapps/{id}                  unregister.
//	GET    /xapps                       list xApps.
//	POST   /xapps/{id}/subscribe        new subscription.
//	DELETE /xapps/{id}/subscribe?assoc=&req=&inst=  cancel subscription.
//	POST   /xapps/{id}/control          control request (optional
//	                                    conflict_param/priority).
//	GET    /xapps/{id}/indications      SSE stream of indications.
//	GET    /xapps/{id}/policies         SSE stream of A1 policy events.
//	GET    /nodes                       connected E2 Nodes snapshot.
type HTTPServer struct {
	cfg HTTPConfig
	hub *Hub
	a1  A1Notifier
	log Logger

	logRing *LogRing

	mu      sync.Mutex
	srv     *http.Server
	closing bool
}

// A1Notifier is the contract the xApp HTTP server uses to subscribe
// to A1 policy events. Implemented by ric/internal/a1.Server.
type A1Notifier interface {
	Subscribe(fn func(any))
}

func NewHTTPServer(cfg HTTPConfig, hub *Hub, log Logger) *HTTPServer {
	return &HTTPServer{cfg: cfg, hub: hub, log: log}
}

// SetA1Notifier binds an A1 policy event source for the /policies
// SSE endpoint. Optional.
func (h *HTTPServer) SetA1Notifier(n A1Notifier) { h.a1 = n }

// Start binds the listener and serves in the background.
func (h *HTTPServer) Start(ctx context.Context) error {
	if !h.cfg.Enable {
		return errors.New("xapp/http: disabled in config")
	}
	if err := h.cfg.Validate(); err != nil {
		return err
	}
	rawToken, err := os.ReadFile(h.cfg.BearerTokenFile)
	if err != nil {
		return fmt.Errorf("xapp/http: read bearer_token_file: %w", err)
	}
	token := strings.TrimSpace(string(rawToken))
	if token == "" {
		return errors.New("xapp/http: bearer_token_file is empty")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/xapps", h.dispatchXApps)
	mux.HandleFunc("/xapps/", h.dispatchXAppByID)
	mux.HandleFunc("/nodes", h.handleNodes)
	mux.HandleFunc("/conflicts", h.handleConflicts)
	mux.HandleFunc("/conflicts/history", h.handleConflictHistory)
	mux.HandleFunc("/subscriptions", h.handleSubscriptions)
	mux.HandleFunc("/logs", h.handleLogsJSON)
	mux.HandleFunc("/healthz", h.handleOperationalHealth)
	mux.HandleFunc("/metrics", h.handleOperationalMetrics)
	mux.HandleFunc("/api/v1/observability", h.handleObservability)

	var handler http.Handler = bearerAuth(token, mux)
	srv := &http.Server{
		Addr:              h.cfg.BindAddr,
		Handler:           handler,
		ReadHeaderTimeout: h.cfg.ReadHeaderTimeout,
		ReadTimeout:       h.cfg.ReadTimeout,
		WriteTimeout:      h.cfg.WriteTimeout,
		IdleTimeout:       h.cfg.IdleTimeout,
	}
	useTLS := h.cfg.TLSCertFile != "" && h.cfg.TLSKeyFile != ""
	if useTLS {
		if _, err := tls.LoadX509KeyPair(h.cfg.TLSCertFile, h.cfg.TLSKeyFile); err != nil {
			return fmt.Errorf("xapp/http: TLS credentials: %w", err)
		}
	}
	ln, err := net.Listen("tcp", h.cfg.BindAddr)
	if err != nil {
		return fmt.Errorf("xapp/http: listen %s: %w", h.cfg.BindAddr, err)
	}
	h.mu.Lock()
	h.srv = srv
	h.mu.Unlock()
	go func() {
		h.log.Infof("[xapp/http] listening on %s tls=%v auth=true", h.cfg.BindAddr, useTLS)
		var err error
		if useTLS {
			err = srv.ServeTLS(ln, h.cfg.TLSCertFile, h.cfg.TLSKeyFile)
		} else {
			err = srv.Serve(ln)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			h.log.Warnf("[xapp/http] Listen: %v", err)
		}
	}()
	return nil
}

// bearerAuth wraps a handler with a constant bearer-token check.
func bearerAuth(token string, next http.Handler) http.Handler {
	expected := "Bearer " + token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(expected)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Stop shuts the listener down within the configured local-policy grace.
func (h *HTTPServer) Stop() {
	h.mu.Lock()
	if h.closing {
		h.mu.Unlock()
		return
	}
	h.closing = true
	srv := h.srv
	h.mu.Unlock()
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), h.cfg.ShutdownTimeout)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// ───── route handlers ─────────────────────────────────────────────

func (h *HTTPServer) dispatchXApps(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.handleRegister(w, r)
	case http.MethodGet:
		h.handleList(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPServer) dispatchXAppByID(w http.ResponseWriter, r *http.Request) {
	// Path: /xapps/{id} or /xapps/{id}/{verb}
	rest := r.URL.Path[len("/xapps/"):]
	if rest == "" {
		http.NotFound(w, r)
		return
	}
	id, sep := splitFirst(rest, "/")
	idNum, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		http.Error(w, "bad xapp id", http.StatusBadRequest)
		return
	}
	xid := XAppID(idNum)
	switch sep {
	case "subscribe":
		switch r.Method {
		case http.MethodPost:
			h.handleSubscribe(w, r, xid)
		case http.MethodDelete:
			h.handleUnsubscribe(w, r, xid)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	case "control":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h.handleControl(w, r, xid)
	case "indications":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h.handleIndications(w, r, xid)
	case "policies":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h.handlePolicies(w, r, xid)
	case "":
		switch r.Method {
		case http.MethodDelete:
			h.hub.Unregister(xid)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	default:
		http.NotFound(w, r)
	}
}

func (h *HTTPServer) handleRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string   `json:"name"`
		FnIDs     []uint16 `json:"fn_ids"`
		InboxSize int      `json:"inbox_size"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	id, _, err := h.hub.Register(body.Name, body.FnIDs, body.InboxSize)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (h *HTTPServer) handleList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.hub.List())
}

func (h *HTTPServer) handleSubscribe(w http.ResponseWriter, r *http.Request, xid XAppID) {
	var body struct {
		Assoc        uint64                `json:"assoc"`
		RANFunction  uint16                `json:"ran_function_id"`
		EventTrigger []byte                `json:"event_trigger_b64"`
		Actions      []subscribeActionJSON `json:"actions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	req := e2ap.SubscriptionRequest{
		Assoc:         sctp.AssocID(body.Assoc),
		RANFunctionID: body.RANFunction,
		EventTrigger:  body.EventTrigger,
	}
	for _, a := range body.Actions {
		req.Actions = append(req.Actions, e2ap.SubscriptionAction{
			ActionID:   a.ActionID,
			ActionType: a.ActionType,
			Definition: a.Definition,
		})
	}
	outCh, err := h.hub.Subscribe(xid, req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	select {
	case outcome := <-outCh:
		writeJSON(w, http.StatusOK, outcome)
	case <-r.Context().Done():
		http.Error(w, "client cancelled", http.StatusRequestTimeout)
	case <-time.After(h.cfg.OperationTimeout):
		http.Error(w, "subscription timeout", http.StatusGatewayTimeout)
	}
}

type subscribeActionJSON struct {
	ActionID   uint16 `json:"action_id"`
	ActionType uint8  `json:"action_type"`
	Definition []byte `json:"definition_b64"`
}

// handleUnsubscribe processes DELETE /xapps/{id}/subscribe?assoc=&req=&inst=.
func (h *HTTPServer) handleUnsubscribe(w http.ResponseWriter, r *http.Request, xid XAppID) {
	q := r.URL.Query()
	assocStr := q.Get("assoc")
	reqStr := q.Get("req")
	instStr := q.Get("inst")
	if assocStr == "" || reqStr == "" || instStr == "" {
		http.Error(w, "missing assoc/req/inst query params", http.StatusBadRequest)
		return
	}
	assoc, err := strconv.ParseUint(assocStr, 10, 64)
	if err != nil {
		http.Error(w, "bad assoc", http.StatusBadRequest)
		return
	}
	req, err := strconv.ParseUint(reqStr, 10, 16)
	if err != nil {
		http.Error(w, "bad req", http.StatusBadRequest)
		return
	}
	inst, err := strconv.ParseUint(instStr, 10, 16)
	if err != nil {
		http.Error(w, "bad inst", http.StatusBadRequest)
		return
	}
	outCh, err := h.hub.Unsubscribe(xid, sctp.AssocID(assoc), e2ap.SubID{
		RequestorID: uint16(req), InstanceID: uint16(inst),
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	select {
	case outcome := <-outCh:
		writeJSON(w, http.StatusOK, outcome)
	case <-r.Context().Done():
		http.Error(w, "client cancelled", http.StatusRequestTimeout)
	case <-time.After(h.cfg.OperationTimeout):
		http.Error(w, "unsubscribe timeout", http.StatusGatewayTimeout)
	}
}

func (h *HTTPServer) handleControl(w http.ResponseWriter, r *http.Request, xid XAppID) {
	var body struct {
		Assoc         uint64 `json:"assoc"`
		RANFunction   uint16 `json:"ran_function_id"`
		CallProcess   []byte `json:"call_process_id_b64"`
		Header        []byte `json:"header_b64"`
		Message       []byte `json:"message_b64"`
		Ack           bool   `json:"ack"`
		ConflictParam string `json:"conflict_param,omitempty"`
		ConflictPrio  uint8  `json:"conflict_priority,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	req := e2ap.ControlRequest{
		Assoc:         sctp.AssocID(body.Assoc),
		RANFunctionID: body.RANFunction,
		CallProcessID: body.CallProcess,
		Header:        body.Header,
		Message:       body.Message,
		AckRequest:    body.Ack,
	}
	outCh, err := h.hub.Control(xid, req, ControlParams{
		Param:    body.ConflictParam,
		Priority: body.ConflictPrio,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !req.AckRequest {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	select {
	case outcome := <-outCh:
		writeJSON(w, http.StatusOK, outcome)
	case <-r.Context().Done():
		http.Error(w, "client cancelled", http.StatusRequestTimeout)
	case <-time.After(h.cfg.OperationTimeout):
		http.Error(w, "control timeout", http.StatusGatewayTimeout)
	}
}

// handleIndications streams indications to a connected xApp as SSE.
// Honours the Last-Event-ID request header by replaying any
// buffered events with id > that value (best-effort; bounded by the
// inbox capacity).
func (h *HTTPServer) handleIndications(w http.ResponseWriter, r *http.Request, xid XAppID) {
	h.hub.mu.RLock()
	x, ok := h.hub.xapps[xid]
	h.hub.mu.RUnlock()
	if !ok {
		http.Error(w, "unknown xapp id", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	// Last-Event-ID handling: replay buffered events.
	lastID := r.Header.Get("Last-Event-ID")
	if lastID == "" {
		lastID = r.URL.Query().Get("last_event_id")
	}
	if lastID != "" {
		if seen, err := strconv.ParseUint(lastID, 10, 64); err == nil {
			for _, ev := range x.buffer.since(seen) {
				writeSSEEvent(w, ev.ID, ev.Indication)
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
	for {
		select {
		case ind, ok := <-x.inbox:
			if !ok {
				return
			}
			id := x.nextEvent.Add(1)
			x.buffer.append(BufferedEvent{ID: id, Indication: ind})
			writeSSEEvent(w, id, ind)
			if flusher != nil {
				flusher.Flush()
			}
		case <-r.Context().Done():
			return
		}
	}
}

func writeSSEEvent(w http.ResponseWriter, id uint64, ind Indication) {
	_, _ = fmt.Fprintf(w, "id: %d\n", id)
	_, _ = fmt.Fprint(w, "data: ")
	_ = json.NewEncoder(w).Encode(ind)
	_, _ = fmt.Fprint(w, "\n")
}

// handlePolicies streams A1 policy events to the xApp as SSE. Each
// "data:" line is the JSON form of an a1.PolicyEvent.
func (h *HTTPServer) handlePolicies(w http.ResponseWriter, r *http.Request, xid XAppID) {
	if h.a1 == nil {
		http.Error(w, "a1 notifier not configured", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	ch := make(chan any, h.cfg.PolicyEventQueueEntries)
	stop := make(chan struct{})
	h.a1.Subscribe(func(ev any) {
		select {
		case ch <- ev:
		case <-stop:
		default:
		}
	})
	defer close(stop)
	enc := json.NewEncoder(w)
	for {
		select {
		case ev := <-ch:
			_, _ = fmt.Fprint(w, "data: ")
			if err := enc.Encode(ev); err != nil {
				return
			}
			_, _ = fmt.Fprint(w, "\n")
			if flusher != nil {
				flusher.Flush()
			}
		case <-r.Context().Done():
			return
		}
	}
}

func (h *HTTPServer) handleNodes(w http.ResponseWriter, r *http.Request) {
	type nodeJSON struct {
		Assoc        sctp.AssocID `json:"assoc"`
		GlobalNodeID string       `json:"global_node_id"`
		RANFunctions []uint16     `json:"ran_function_ids"`
		Connected    bool         `json:"connected"`
	}
	nodes := h.hub.e2srv.Nodes().Snapshot()
	out := make([]nodeJSON, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, nodeJSON{
			Assoc:        n.Assoc,
			GlobalNodeID: n.GlobalNodeID,
			RANFunctions: n.RANFunctions,
			Connected:    n.Connected,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSubscriptions returns the per-subscription FSM-state view
// — one row per live subscription. Backs the SMO `/system/ric`
// dashboard's subscription pane and `curl :9999/subscriptions | jq`.
func (h *HTTPServer) handleSubscriptions(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	type subJSON struct {
		Assoc         sctp.AssocID `json:"assoc"`
		RequestorID   uint16       `json:"requestor_id"`
		InstanceID    uint16       `json:"instance_id"`
		RANFunctionID uint16       `json:"ran_function_id"`
		State         string       `json:"state"`
	}
	subs := h.hub.e2srv.SubscriptionsSnapshot()
	out := make([]subJSON, 0, len(subs))
	for _, s := range subs {
		out = append(out, subJSON{
			Assoc:         sctp.AssocID(s.Assoc),
			RequestorID:   s.RequestorID,
			InstanceID:    s.InstanceID,
			RANFunctionID: s.RANFunctionID,
			State:         s.State.String(),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// ───── helpers ────────────────────────────────────────────────────

func splitFirst(s, sep string) (string, string) {
	for i := 0; i+len(sep) <= len(s); i++ {
		if s[i:i+len(sep)] == sep {
			return s[:i], s[i+len(sep):]
		}
	}
	return s, ""
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
