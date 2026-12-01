// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package a1 is the Near-RT RIC's A1-P Producer (O-RAN.WG2.TS.A1AP
// clause 5.2): the HTTP server of the A1 policy management service that
// the Non-RT RIC's A1-P Consumer talks to, and the reduced HTTP client
// that posts policy status notifications to the notificationDestination
// the consumer gave when it created the policy (clause 5.2.4.8).
//
// The resources and their representations are the generated bindings of
// the A1AP Annex A.2 OpenAPI document (codecs/gen/a1/policy). The policy
// types this producer supports are configured by their A1TD identifiers;
// their schemas are the A1TD clause 7.2 schemas (codecs/api/jsonschema/
// a1td) and every policy is validated against its type's schema before
// it is accepted (A1AP clause 5.2.2.2: "a policy shall be valid according
// to the schema of its specific policy type").
package a1

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/mmt/mmt-studio-gnb/codecs/api/jsonschema/a1td"
	a1policy "github.com/mmt/mmt-studio-gnb/codecs/gen/a1/policy"
)

// apiRoot is the path under which the A1-P v2 resources are served
// (A1AP Annex A.2 servers: "{apiRoot}/A1-P/v2").
const apiRoot = "/A1-P/v2"

// Config is the A1-P Producer's deployment configuration.
type Config struct {
	Enable   bool   `yaml:"enable"`
	BindAddr string `yaml:"bind_addr"`
	// PolicyTypes lists the A1TD policy type identifiers this producer
	// supports (A1AP clause 5.2.2.2: the producer indicates for which
	// policy types policy creation is supported). Each must be a type
	// A1TD clause 7.2 defines.
	PolicyTypes []string `yaml:"policy_types"`
	// BearerTokenFile is the credential the A1-P Consumer presents on
	// every request (A1TP clause 6: transport security is the WG11
	// mechanisms; this deployment uses a bearer token over the configured
	// transport).
	BearerTokenFile string `yaml:"bearer_token_file"`
	// CallbackBearerTokenFile is the credential this producer presents on
	// policy status notifications.
	CallbackBearerTokenFile string        `yaml:"callback_bearer_token_file"`
	TLSCertFile             string        `yaml:"tls_cert_file"`
	TLSKeyFile              string        `yaml:"tls_key_file"`
	StateFile               string        `yaml:"state_file"`
	ReadHeaderTimeout       time.Duration `yaml:"read_header_timeout"`
	ReadTimeout             time.Duration `yaml:"read_timeout"`
	WriteTimeout            time.Duration `yaml:"write_timeout"`
	IdleTimeout             time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout         time.Duration `yaml:"shutdown_timeout"`
	CallbackTimeout         time.Duration `yaml:"callback_timeout"`
	// InitialPolicyStatus is the enforceStatus reported for an accepted
	// policy until an enforcing function reports otherwise (A1TD table
	// 6.4.2-1: ENFORCED | NOT_ENFORCED); InitialPolicyStatusReason is the
	// enforceReason, mandatory when the status is NOT_ENFORCED.
	InitialPolicyStatus       string `yaml:"initial_policy_status"`
	InitialPolicyStatusReason string `yaml:"initial_policy_status_reason"`
}

// Validate checks the configuration when the producer is enabled.
func (c Config) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.BindAddr == "" {
		return errors.New("a1: bind_addr required when enabled")
	}
	if len(c.PolicyTypes) == 0 {
		return errors.New("a1: policy_types required when enabled (A1TD clause 7.2 identifiers)")
	}
	known := map[string]bool{}
	for _, id := range a1td.PolicyTypeIDs() {
		known[id] = true
	}
	for _, id := range c.PolicyTypes {
		if !known[id] {
			return fmt.Errorf("a1: policy_types: %q is not a policy type A1TD defines (known: %s)", id, strings.Join(a1td.PolicyTypeIDs(), ", "))
		}
	}
	if c.BearerTokenFile == "" {
		return errors.New("a1: bearer_token_file required when enabled")
	}
	if c.CallbackBearerTokenFile == "" {
		return errors.New("a1: callback_bearer_token_file required when enabled")
	}
	if c.StateFile == "" {
		return errors.New("a1: state_file required when enabled")
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return errors.New("a1: tls_cert_file and tls_key_file must be supplied together")
	}
	if c.ReadHeaderTimeout <= 0 || c.ReadTimeout <= 0 || c.WriteTimeout <= 0 || c.IdleTimeout <= 0 {
		return errors.New("a1: all HTTP timeouts must be > 0")
	}
	if c.ShutdownTimeout <= 0 || c.CallbackTimeout <= 0 {
		return errors.New("a1: shutdown_timeout and callback_timeout must be > 0")
	}
	if err := validateStatus(c.InitialPolicyStatus, c.InitialPolicyStatusReason); err != nil {
		return fmt.Errorf("a1: initial_policy_status: %w", err)
	}
	return nil
}

// A1TD table 6.4.2-1 and the generic policy status schema (clause 7.1.2.2).
const (
	EnforceStatusEnforced    = "ENFORCED"
	EnforceStatusNotEnforced = "NOT_ENFORCED"
)

var enforceReasons = map[string]bool{"SCOPE_NOT_APPLICABLE": true, "STATEMENT_NOT_APPLICABLE": true, "OTHER_REASON": true}

func validateStatus(status, reason string) error {
	switch status {
	case EnforceStatusEnforced:
		if reason != "" {
			return errors.New("enforceReason is only included when enforceStatus is NOT_ENFORCED (A1TD table 6.4.2-1)")
		}
	case EnforceStatusNotEnforced:
		if !enforceReasons[reason] {
			return errors.New("enforceReason must be SCOPE_NOT_APPLICABLE, STATEMENT_NOT_APPLICABLE or OTHER_REASON when enforceStatus is NOT_ENFORCED (A1TD clause 7.1.2.2)")
		}
	default:
		return errors.New("enforceStatus must be ENFORCED or NOT_ENFORCED (A1TD clause 7.1.2.2)")
	}
	return nil
}

// Logger is the minimal logger contract (mirrors other packages).
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Policy is one A1 policy as this producer holds it.
type Policy struct {
	TypeID                  string          `json:"policyTypeId"`
	ID                      string          `json:"policyId"`
	Body                    json.RawMessage `json:"policyObject"`
	NotificationDestination string          `json:"notificationDestination,omitempty"`
	EnforceStatus           string          `json:"enforceStatus"`
	EnforceReason           string          `json:"enforceReason,omitempty"`
	StatusAt                time.Time       `json:"statusAt"`
	UpdatedAt               time.Time       `json:"updatedAt"`
}

// PolicyEvent is what subscribers (the xApp surface) receive on policy
// creation, update and deletion.
type PolicyEvent struct {
	Kind   string `json:"kind"` // "put" | "delete"
	Policy Policy `json:"policy"`
}

// Subscriber receives policy events.
type Subscriber func(PolicyEvent)

type policyType struct {
	id           string
	policySchema map[string]any
	statusSchema map[string]any
	validator    *jsonschema.Schema
}

// Server is the A1-P Producer.
type Server struct {
	cfg Config
	log Logger

	mu       sync.RWMutex
	types    map[string]*policyType
	policies map[string]map[string]*Policy // typeId -> policyId -> policy
	subs     []Subscriber

	token         string
	callbackToken string
	notifier      *http.Client

	srvMu sync.Mutex
	srv   *http.Server

	persistMu sync.Mutex
}

// NewServer constructs an unstarted producer.
func NewServer(cfg Config, log Logger) *Server {
	return &Server{
		cfg:      cfg,
		log:      log,
		types:    map[string]*policyType{},
		policies: map[string]map[string]*Policy{},
	}
}

// Subscribe registers a policy event subscriber.
func (s *Server) Subscribe(fn Subscriber) {
	s.mu.Lock()
	s.subs = append(s.subs, fn)
	s.mu.Unlock()
}

func (s *Server) publish(ev PolicyEvent) {
	s.mu.RLock()
	subs := append([]Subscriber(nil), s.subs...)
	s.mu.RUnlock()
	for _, fn := range subs {
		fn(ev)
	}
}

// Snapshot returns every policy the producer holds.
func (s *Server) Snapshot() []Policy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Policy
	for _, byID := range s.policies {
		for _, p := range byID {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TypeID != out[j].TypeID {
			return out[i].TypeID < out[j].TypeID
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// PolicyTypeIDs returns the supported policy type identifiers.
func (s *Server) PolicyTypeIDs() []string {
	ids := make([]string, 0, len(s.types))
	for id := range s.types {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ───── Policy types (A1TD schemas) ────────────────────────────────

func (s *Server) loadPolicyTypes() error {
	commonID, commonRaw, err := a1td.CommonSchema()
	if err != nil {
		return err
	}
	commonDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(commonRaw))
	if err != nil {
		return fmt.Errorf("a1td common schema: %w", err)
	}
	for _, id := range s.cfg.PolicyTypes {
		policyRaw, err := a1td.PolicySchema(id)
		if err != nil {
			return err
		}
		statusRaw, err := a1td.PolicyStatusSchema(id)
		if err != nil {
			return err
		}
		var policySchema, statusSchema map[string]any
		if err := json.Unmarshal(policyRaw, &policySchema); err != nil {
			return fmt.Errorf("a1td %s policy schema: %w", id, err)
		}
		if err := json.Unmarshal(statusRaw, &statusSchema); err != nil {
			return fmt.Errorf("a1td %s status schema: %w", id, err)
		}
		schemaID, _ := policySchema["$id"].(string)
		if schemaID == "" {
			return fmt.Errorf("a1td %s policy schema carries no $id", id)
		}
		compiler := jsonschema.NewCompiler()
		if err := compiler.AddResource(commonID, commonDoc); err != nil {
			return fmt.Errorf("a1td common schema: %w", err)
		}
		policyDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(policyRaw))
		if err != nil {
			return fmt.Errorf("a1td %s policy schema: %w", id, err)
		}
		if err := compiler.AddResource(schemaID, policyDoc); err != nil {
			return fmt.Errorf("a1td %s policy schema: %w", id, err)
		}
		validator, err := compiler.Compile(schemaID)
		if err != nil {
			return fmt.Errorf("a1td %s policy schema: compile: %w", id, err)
		}
		s.types[id] = &policyType{id: id, policySchema: policySchema, statusSchema: statusSchema, validator: validator}
	}
	return nil
}

// ───── State ──────────────────────────────────────────────────────

type persisted struct {
	Policies []Policy `json:"policies"`
}

func (s *Server) loadState() error {
	raw, err := os.ReadFile(s.cfg.StateFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st persisted
	if err := json.Unmarshal(raw, &st); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range st.Policies {
		p := st.Policies[i]
		if _, ok := s.types[p.TypeID]; !ok {
			return fmt.Errorf("state carries a policy of type %q which policy_types no longer lists", p.TypeID)
		}
		if err := validateStatus(p.EnforceStatus, p.EnforceReason); err != nil {
			return fmt.Errorf("policy %s/%s: %w", p.TypeID, p.ID, err)
		}
		if s.policies[p.TypeID] == nil {
			s.policies[p.TypeID] = map[string]*Policy{}
		}
		s.policies[p.TypeID][p.ID] = &p
	}
	return nil
}

func (s *Server) saveState() error {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	st := persisted{Policies: s.Snapshot()}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.cfg.StateFile)
	tmp, err := os.CreateTemp(dir, ".a1-state-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), s.cfg.StateFile)
}

func (s *Server) persistAsync() {
	go func() {
		if err := s.saveState(); err != nil {
			s.log.Warnf("[a1] persist state: %v", err)
		}
	}()
}

// ───── Lifecycle ──────────────────────────────────────────────────

// Start loads the policy types and the persisted policies and serves the
// A1-P v2 resources.
func (s *Server) Start(ctx context.Context) error {
	if !s.cfg.Enable {
		return errors.New("a1: disabled in config")
	}
	if err := s.cfg.Validate(); err != nil {
		return err
	}
	if err := s.loadPolicyTypes(); err != nil {
		return fmt.Errorf("a1: policy types: %w", err)
	}
	if err := s.loadState(); err != nil {
		return fmt.Errorf("a1: load state_file: %w", err)
	}
	rawToken, err := os.ReadFile(s.cfg.BearerTokenFile)
	if err != nil {
		return errors.New("a1: read bearer_token_file: " + err.Error())
	}
	s.token = strings.TrimSpace(string(rawToken))
	if s.token == "" {
		return errors.New("a1: bearer_token_file is empty")
	}
	callbackToken, err := readProtectedTokenFile(s.cfg.CallbackBearerTokenFile, "callback_bearer_token_file")
	if err != nil {
		return fmt.Errorf("a1: %w", err)
	}
	s.callbackToken = callbackToken
	s.notifier = &http.Client{
		Timeout: s.cfg.CallbackTimeout,
		// Notifications go to the URI the consumer gave, nowhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	mux := http.NewServeMux()
	a1policy.HandlerWithOptions(s, a1policy.StdHTTPServerOptions{
		BaseURL:          apiRoot,
		BaseRouter:       mux,
		ErrorHandlerFunc: s.requestError,
	})
	srv := &http.Server{
		Addr:              s.cfg.BindAddr,
		Handler:           bearerAuth(s.token, mux),
		ReadHeaderTimeout: s.cfg.ReadHeaderTimeout,
		ReadTimeout:       s.cfg.ReadTimeout,
		WriteTimeout:      s.cfg.WriteTimeout,
		IdleTimeout:       s.cfg.IdleTimeout,
	}
	useTLS := s.cfg.TLSCertFile != "" && s.cfg.TLSKeyFile != ""
	if useTLS {
		if _, err := tls.LoadX509KeyPair(s.cfg.TLSCertFile, s.cfg.TLSKeyFile); err != nil {
			return fmt.Errorf("a1: TLS credentials: %w", err)
		}
	}
	ln, err := net.Listen("tcp", s.cfg.BindAddr)
	if err != nil {
		return fmt.Errorf("a1: listen %s: %w", s.cfg.BindAddr, err)
	}
	s.srvMu.Lock()
	s.srv = srv
	s.srvMu.Unlock()
	go func() {
		s.log.Infof("[a1] A1-P Producer listening on %s%s tls=%v policy_types=%s", s.cfg.BindAddr, apiRoot, useTLS, strings.Join(s.PolicyTypeIDs(), ","))
		var err error
		if useTLS {
			err = srv.ServeTLS(ln, s.cfg.TLSCertFile, s.cfg.TLSKeyFile)
		} else {
			err = srv.Serve(ln)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Warnf("[a1] serve: %v", err)
		}
	}()
	return nil
}

// Stop shuts the listener down.
func (s *Server) Stop() {
	s.srvMu.Lock()
	srv := s.srv
	s.srv = nil
	s.srvMu.Unlock()
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// Handler exposes the routed A1-P handler (bearer-protected) for tests.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	a1policy.HandlerWithOptions(s, a1policy.StdHTTPServerOptions{BaseURL: apiRoot, BaseRouter: mux, ErrorHandlerFunc: s.requestError})
	return bearerAuth(s.token, mux)
}

func bearerAuth(token string, next http.Handler) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		if len(got) != len(want) || subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="a1"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ───── Problem details (A1AP clause 6.2.7, RFC 7807) ─────────────

func (s *Server) problem(w http.ResponseWriter, status int, title, detail string) {
	st := float32(status)
	body, _ := json.Marshal(a1policy.ProblemDetails{Title: &title, Status: &st, Detail: &detail})
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *Server) requestError(w http.ResponseWriter, _ *http.Request, err error) {
	s.problem(w, http.StatusBadRequest, "Bad Request", err.Error())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

// ───── A1-P v2 resources (a1policy.ServerInterface) ───────────────

// GetPolicytypes implements GET /policytypes (A1AP clause 5.2.3.2).
func (s *Server) GetPolicytypes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.PolicyTypeIDs())
}

// GetPolicytypesPolicyTypeId implements GET /policytypes/{policyTypeId}
// (clause 5.2.3.3): the type's policy and status schemas.
func (s *Server) GetPolicytypesPolicyTypeId(w http.ResponseWriter, _ *http.Request, policyTypeId a1policy.PolicyTypeId) {
	pt, ok := s.types[policyTypeId]
	if !ok {
		s.problem(w, http.StatusNotFound, "Not Found", "policy type "+policyTypeId+" is not supported")
		return
	}
	status := a1policy.JsonSchema(pt.statusSchema)
	writeJSON(w, http.StatusOK, a1policy.PolicyTypeObject{PolicySchema: pt.policySchema, StatusSchema: &status})
}

// GetPolicytypesPolicyTypeIdPolicies implements GET
// /policytypes/{policyTypeId}/policies (clause 5.2.4.2).
func (s *Server) GetPolicytypesPolicyTypeIdPolicies(w http.ResponseWriter, _ *http.Request, policyTypeId a1policy.PolicyTypeId) {
	if _, ok := s.types[policyTypeId]; !ok {
		s.problem(w, http.StatusNotFound, "Not Found", "policy type "+policyTypeId+" is not supported")
		return
	}
	s.mu.RLock()
	ids := make([]string, 0, len(s.policies[policyTypeId]))
	for id := range s.policies[policyTypeId] {
		ids = append(ids, id)
	}
	s.mu.RUnlock()
	sort.Strings(ids)
	writeJSON(w, http.StatusOK, ids)
}

// PutPolicytypesPolicyTypeIdPoliciesPolicyId implements PUT
// /policytypes/{policyTypeId}/policies/{policyId} (clauses 5.2.4.3 create
// and 5.2.4.4 update).
func (s *Server) PutPolicytypesPolicyTypeIdPoliciesPolicyId(w http.ResponseWriter, r *http.Request, policyTypeId a1policy.PolicyTypeId, policyId a1policy.PolicyId, params a1policy.PutPolicytypesPolicyTypeIdPoliciesPolicyIdParams) {
	pt, ok := s.types[policyTypeId]
	if !ok {
		s.problem(w, http.StatusNotFound, "Not Found", "policy type "+policyTypeId+" is not supported")
		return
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		s.problem(w, http.StatusBadRequest, "Bad Request", "the policy object must be sent as application/json")
		return
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		s.problem(w, http.StatusBadRequest, "Bad Request", "reading the policy object: "+err.Error())
		return
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		s.problem(w, http.StatusBadRequest, "Bad Request", "the policy object is not JSON: "+err.Error())
		return
	}
	if err := pt.validator.Validate(doc); err != nil {
		s.problem(w, http.StatusBadRequest, "Bad Request", "the policy object is not valid against the schema of policy type "+policyTypeId+": "+err.Error())
		return
	}
	compact := new(bytes.Buffer)
	_ = json.Compact(compact, raw)
	// notificationDestination subscribes to policy status notifications;
	// omitting it on an update cancels them (clause 5.2.4.4.1).
	destination := ""
	if params.NotificationDestination != nil {
		destination = *params.NotificationDestination
	}
	now := time.Now().UTC()
	s.mu.Lock()
	if s.policies[policyTypeId] == nil {
		s.policies[policyTypeId] = map[string]*Policy{}
	}
	// A policy identical to an existing policy of the type is refused
	// (clauses 5.2.4.3.1 and 5.2.4.4.1: "409 Conflict").
	for otherID, other := range s.policies[policyTypeId] {
		if otherID != policyId && bytes.Equal(other.Body, compact.Bytes()) {
			s.mu.Unlock()
			s.problem(w, http.StatusConflict, "Conflict", "the policy is identical to policy "+otherID+" of type "+policyTypeId)
			return
		}
	}
	existing, updating := s.policies[policyTypeId][policyId]
	p := &Policy{TypeID: policyTypeId, ID: policyId, Body: json.RawMessage(compact.Bytes()), NotificationDestination: destination, UpdatedAt: now}
	if updating {
		p.EnforceStatus, p.EnforceReason, p.StatusAt = existing.EnforceStatus, existing.EnforceReason, existing.StatusAt
	} else {
		p.EnforceStatus, p.EnforceReason, p.StatusAt = s.cfg.InitialPolicyStatus, s.cfg.InitialPolicyStatusReason, now
	}
	s.policies[policyTypeId][policyId] = p
	snapshot := *p
	s.mu.Unlock()
	s.persistAsync()
	s.publish(PolicyEvent{Kind: "put", Policy: snapshot})
	if updating {
		writeJSON(w, http.StatusOK, json.RawMessage(snapshot.Body))
		return
	}
	// Location: the URI of the created policy (the request URI).
	w.Header().Set("Location", r.URL.Path)
	writeJSON(w, http.StatusCreated, json.RawMessage(snapshot.Body))
}

// GetPolicytypesPolicyTypeIdPoliciesPolicyId implements GET
// /policytypes/{policyTypeId}/policies/{policyId} (clause 5.2.4.5).
func (s *Server) GetPolicytypesPolicyTypeIdPoliciesPolicyId(w http.ResponseWriter, _ *http.Request, policyTypeId a1policy.PolicyTypeId, policyId a1policy.PolicyId) {
	p, ok := s.policy(policyTypeId, policyId)
	if !ok {
		s.problem(w, http.StatusNotFound, "Not Found", "policy "+policyTypeId+"/"+policyId+" does not exist")
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(p.Body))
}

// DeletePolicytypesPolicyTypeIdPoliciesPolicyId implements DELETE
// /policytypes/{policyTypeId}/policies/{policyId} (clause 5.2.4.6).
func (s *Server) DeletePolicytypesPolicyTypeIdPoliciesPolicyId(w http.ResponseWriter, _ *http.Request, policyTypeId a1policy.PolicyTypeId, policyId a1policy.PolicyId) {
	s.mu.Lock()
	p, ok := s.policies[policyTypeId][policyId]
	if ok {
		delete(s.policies[policyTypeId], policyId)
	}
	s.mu.Unlock()
	if !ok {
		s.problem(w, http.StatusNotFound, "Not Found", "policy "+policyTypeId+"/"+policyId+" does not exist")
		return
	}
	s.persistAsync()
	s.publish(PolicyEvent{Kind: "delete", Policy: *p})
	w.WriteHeader(http.StatusNoContent)
}

// GetPolicytypesPolicyTypeIdPoliciesPolicyIdStatus implements GET
// /policytypes/{policyTypeId}/policies/{policyId}/status (clause 5.2.4.7).
func (s *Server) GetPolicytypesPolicyTypeIdPoliciesPolicyIdStatus(w http.ResponseWriter, _ *http.Request, policyTypeId a1policy.PolicyTypeId, policyId a1policy.PolicyId) {
	p, ok := s.policy(policyTypeId, policyId)
	if !ok {
		s.problem(w, http.StatusNotFound, "Not Found", "policy "+policyTypeId+"/"+policyId+" does not exist")
		return
	}
	writeJSON(w, http.StatusOK, statusObject(p))
}

func (s *Server) policy(typeID, policyID string) (Policy, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.policies[typeID][policyID]
	if !ok {
		return Policy{}, false
	}
	return *p, true
}

// statusObject renders the PolicyStatusObject of A1TD clause 7.1.2.2.
func statusObject(p Policy) a1policy.PolicyStatusObject {
	obj := a1policy.PolicyStatusObject{"enforceStatus": p.EnforceStatus}
	if p.EnforceStatus == EnforceStatusNotEnforced {
		obj["enforceReason"] = p.EnforceReason
	}
	return obj
}

// ───── Policy status (A1AP clause 5.2.4.8 Notify policy status) ───

// SetPolicyStatus records the enforcement status an enforcing function
// reports for a policy and, when the status changed and the consumer
// subscribed with a notificationDestination, posts the PolicyStatusObject
// there.
func (s *Server) SetPolicyStatus(typeID, policyID, enforceStatus, enforceReason string) error {
	if err := validateStatus(enforceStatus, enforceReason); err != nil {
		return err
	}
	s.mu.Lock()
	p, ok := s.policies[typeID][policyID]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("a1: policy %s/%s does not exist", typeID, policyID)
	}
	changed := p.EnforceStatus != enforceStatus || p.EnforceReason != enforceReason
	p.EnforceStatus, p.EnforceReason, p.StatusAt = enforceStatus, enforceReason, time.Now().UTC()
	snapshot := *p
	s.mu.Unlock()
	if !changed {
		return nil
	}
	s.persistAsync()
	if snapshot.NotificationDestination != "" {
		go s.notify(snapshot)
	}
	return nil
}

func (s *Server) notify(p Policy) {
	body, _ := json.Marshal(statusObject(p))
	req, err := http.NewRequest(http.MethodPost, p.NotificationDestination, bytes.NewReader(body))
	if err != nil {
		s.log.Warnf("[a1] notify %s/%s: %v", p.TypeID, p.ID, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.callbackToken)
	resp, err := s.notifier.Do(req)
	if err != nil {
		s.log.Warnf("[a1] notify %s/%s to %s: %v", p.TypeID, p.ID, p.NotificationDestination, err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent {
		s.log.Warnf("[a1] notify %s/%s to %s: %d (A1AP clause 5.2.4.8 expects 204)", p.TypeID, p.ID, p.NotificationDestination, resp.StatusCode)
		return
	}
	s.log.Infof("[a1] policy status notified %s/%s enforceStatus=%s", p.TypeID, p.ID, p.EnforceStatus)
}
