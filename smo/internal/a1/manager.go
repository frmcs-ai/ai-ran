// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package a1

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	a1ei "github.com/mmt/mmt-studio-gnb/codecs/gen/a1/ei"
	a1policy "github.com/mmt/mmt-studio-gnb/codecs/gen/a1/policy"
)

// API roots of the two services (A1AP Annex A.2 and A.3 servers).
const (
	policyAPIRoot = "/A1-P/v2"
	eiAPIRoot     = "/A1-EI/v1"
	// statusPathPrefix is where this consumer receives policy status
	// notifications; the notificationDestination of every policy is
	// StatusCallbackURL + "/" + ric + "/" + policyTypeId + "/" + policyId.
	statusPathPrefix = "/a1/status"
)

// Config is the Non-RT RIC's A1 deployment configuration.
type Config struct {
	Enable bool `yaml:"enable"`
	// RICs are the apiRoots of the Near-RT RICs (A1-P Producers) this
	// consumer manages, e.g. "http://127.0.0.2:9081".
	RICs []string `yaml:"rics"`
	// HTTPTimeout bounds every A1-P request and every A1-EI notification.
	HTTPTimeout time.Duration `yaml:"http_timeout"`
	// BearerTokenFile holds the credential presented to the A1-P Producers
	// and on A1-EI notifications toward them.
	BearerTokenFile string `yaml:"bearer_token_file"`
	// StatusCallbackURL is the base of the notificationDestination given
	// on every policy (A1AP clause 5.2.4.3); the producer POSTs the
	// PolicyStatusObject there (clause 5.2.4.8).
	StatusCallbackURL string `yaml:"status_callback_url"`
	// StatusCallbackListenerMode selects the transport of the receiver
	// (policy status notifications and the A1-EI Producer server):
	// "dedicated-loopback" owns a minimal loopback listener;
	// "dashboard-auth-none" mounts the receiver on an authentication-
	// disabled dashboard and is reserved for non-production profiles.
	// Both keep the receiver behind its own bearer credential.
	StatusCallbackListenerMode      string        `yaml:"status_callback_listener_mode"`
	StatusCallbackListenAddr        string        `yaml:"status_callback_listen_addr"`
	StatusCallbackBearerTokenFile   string        `yaml:"status_callback_bearer_token_file"`
	StatusCallbackMaxBodyBytes      int64         `yaml:"status_callback_max_body_bytes"`
	StatusCallbackReadHeaderTimeout time.Duration `yaml:"status_callback_read_header_timeout"`
	StatusCallbackReadTimeout       time.Duration `yaml:"status_callback_read_timeout"`
	StatusCallbackWriteTimeout      time.Duration `yaml:"status_callback_write_timeout"`
	StatusCallbackShutdownTimeout   time.Duration `yaml:"status_callback_shutdown_timeout"`
	// EITypes lists the A1TD EI type identifiers this A1-EI Producer
	// offers (clause 9.2). Empty when no enrichment information source
	// is wired.
	EITypes []string `yaml:"ei_types"`
	// EIStateFile persists the EI jobs the consumers created; required
	// when ei_types is not empty.
	EIStateFile string `yaml:"ei_state_file"`
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Health is the latest connectivity state toward one A1-P Producer.
type Health struct {
	LastSeenOK  time.Time
	LastSeenErr string
	OK          bool
}

type ricClient struct {
	base   string
	client *a1policy.ClientWithResponses

	healthMu sync.RWMutex
	health   Health
}

func (r *ricClient) record(err error) {
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	if err == nil {
		r.health = Health{LastSeenOK: time.Now(), OK: true}
		return
	}
	r.health.LastSeenErr = err.Error()
	r.health.OK = false
}

// Manager is the Non-RT RIC's A1 termination: the A1-P Consumer toward
// every configured Near-RT RIC, the receiver of their policy status
// notifications, and the A1-EI Producer server.
type Manager struct {
	cfg Config
	log Logger

	tokenMu     sync.RWMutex
	bearerToken string

	mu   sync.RWMutex
	rics map[string]*ricClient

	statusMu sync.RWMutex
	statusFn []func(ric string, ev PolicyStatusEvent)

	ei *EIProducer

	callbackMu    sync.Mutex
	callbackSrv   *http.Server
	callbackAddr  string
	callbackToken string
}

// New constructs an unstarted Manager with one A1-P client per RIC.
func New(cfg Config, log Logger) *Manager {
	m := &Manager{cfg: cfg, log: log, rics: map[string]*ricClient{}}
	httpClient := &http.Client{Timeout: cfg.HTTPTimeout}
	for _, base := range cfg.RICs {
		base = strings.TrimRight(base, "/")
		client, err := a1policy.NewClientWithResponses(base+policyAPIRoot,
			a1policy.WithHTTPClient(httpClient),
			a1policy.WithRequestEditorFn(m.authorize))
		if err != nil {
			// NewClientWithResponses only fails on option errors, which
			// the fixed option set above cannot produce.
			panic("a1: client for " + base + ": " + err.Error())
		}
		m.rics[base] = &ricClient{base: base, client: client}
	}
	return m
}

func (m *Manager) authorize(_ context.Context, req *http.Request) error {
	m.tokenMu.RLock()
	token := m.bearerToken
	m.tokenMu.RUnlock()
	if token == "" {
		return errors.New("a1: bearer credential not loaded (Start not called)")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return nil
}

// Start loads the credentials, builds the A1-EI Producer and, in the
// dedicated-loopback mode, binds the receiver listener.
func (m *Manager) Start(ctx context.Context) error {
	if !m.cfg.Enable {
		m.log.Infof("[a1] disabled")
		return nil
	}
	rawToken, err := os.ReadFile(m.cfg.BearerTokenFile)
	if err != nil {
		return fmt.Errorf("a1: read bearer token file: %w", err)
	}
	token := strings.TrimSpace(string(rawToken))
	if token == "" {
		return errors.New("a1: bearer token file is empty")
	}
	m.tokenMu.Lock()
	m.bearerToken = token
	m.tokenMu.Unlock()
	callbackToken, err := readCallbackToken(m.cfg.StatusCallbackBearerTokenFile)
	if err != nil {
		return err
	}
	m.callbackToken = callbackToken
	ei, err := newEIProducer(m.cfg.EITypes, m.cfg.EIStateFile, m.notify, m.log)
	if err != nil {
		return fmt.Errorf("a1: EI producer: %w", err)
	}
	m.ei = ei
	if m.cfg.StatusCallbackListenerMode == "dedicated-loopback" {
		if err := m.startCallbackListener(); err != nil {
			m.callbackToken = ""
			return err
		}
	}
	m.log.Infof("[a1] A1-P Consumer ready rics=%d notificationDestination=%s/… A1-EI Producer ei_types=%s",
		len(m.rics), m.cfg.StatusCallbackURL, strings.Join(m.cfg.EITypes, ","))
	return nil
}

// Stop shuts the dedicated receiver listener down when this Manager owns
// one. Outbound requests continue to honour their caller contexts.
func (m *Manager) Stop() {
	m.callbackMu.Lock()
	srv := m.callbackSrv
	m.callbackSrv = nil
	m.callbackMu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), m.cfg.StatusCallbackShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			m.log.Warnf("[a1/receiver] shutdown: %v", err)
		}
	}
	m.callbackToken = ""
}

// EI returns the A1-EI Producer (nil before Start).
func (m *Manager) EI() *EIProducer { return m.ei }

// RICs returns the configured A1-P Producer apiRoots, sorted.
func (m *Manager) RICs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.rics))
	for base := range m.rics {
		out = append(out, base)
	}
	sort.Strings(out)
	return out
}

// HealthSnapshot returns each RIC's last-known reachability.
func (m *Manager) HealthSnapshot() map[string]Health {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]Health, len(m.rics))
	for base, r := range m.rics {
		r.healthMu.RLock()
		out[base] = r.health
		r.healthMu.RUnlock()
	}
	return out
}

func (m *Manager) ric(base string) (*ricClient, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rics[strings.TrimRight(base, "/")]
	if !ok {
		return nil, fmt.Errorf("a1: %q is not a configured Near-RT RIC", base)
	}
	return r, nil
}

// notify POSTs one JSON body to a URI a consumer gave (A1-EI job status
// and job result callbacks) with this Non-RT RIC's bearer credential and
// requires the 204 the A1AP callbacks define.
func (m *Manager) notify(ctx context.Context, uri string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uri, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := m.authorize(ctx, req); err != nil {
		return err
	}
	client := &http.Client{
		Timeout:       m.cfg.HTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("POST %s: %s (204 expected)", uri, resp.Status)
	}
	return nil
}

// ───── Receiver: policy status notifications + A1-EI Producer ─────

// Receiver is the HTTP surface the Near-RT RICs reach: POST
// /a1/status/{ric}/{policyTypeId}/{policyId} for policy status
// notifications (A1AP clause 5.2.4.8) and the A1-EI v1 resources
// (Annex A.3). Every route is behind the receiver bearer credential;
// unknown paths are 404 so the surface stays minimal.
func (m *Manager) Receiver() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST "+statusPathPrefix+"/{ric}/{policyTypeId}/{policyId}", m.requireCallbackBearer(http.HandlerFunc(m.handlePolicyStatus)))
	a1ei.HandlerWithOptions(eiServer{m: m}, a1ei.StdHTTPServerOptions{
		BaseURL:     eiAPIRoot,
		BaseRouter:  mux,
		Middlewares: []a1ei.MiddlewareFunc{m.requireCallbackBearer},
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			eiProblem(w, http.StatusBadRequest, "Bad Request", err.Error())
		},
	})
	return mux
}

// startCallbackListener binds synchronously so an unavailable receiver
// fails startup before the SMO advertises it to a RIC. Config validation
// constrains the address to numeric loopback.
func (m *Manager) startCallbackListener() error {
	listener, err := net.Listen("tcp", m.cfg.StatusCallbackListenAddr)
	if err != nil {
		return fmt.Errorf("a1: bind receiver listener: %w", err)
	}
	srv := &http.Server{
		Addr:              m.cfg.StatusCallbackListenAddr,
		Handler:           m.Receiver(),
		ReadHeaderTimeout: m.cfg.StatusCallbackReadHeaderTimeout,
		ReadTimeout:       m.cfg.StatusCallbackReadTimeout,
		WriteTimeout:      m.cfg.StatusCallbackWriteTimeout,
	}
	m.callbackMu.Lock()
	m.callbackSrv = srv
	m.callbackAddr = listener.Addr().String()
	m.callbackMu.Unlock()
	m.log.Infof("[a1/receiver] listening on http://%s%s and http://%s%s", m.cfg.StatusCallbackListenAddr, statusPathPrefix, m.cfg.StatusCallbackListenAddr, eiAPIRoot)
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.log.Errorf("[a1/receiver] serve: %v", err)
		}
	}()
	return nil
}

func (m *Manager) requireCallbackBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.validCallbackBearer(r) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="a1-receiver"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Manager) validCallbackBearer(r *http.Request) bool {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return false
	}
	provided := strings.TrimPrefix(header, "Bearer ")
	if provided == "" || strings.TrimSpace(provided) != provided {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(m.callbackToken)) == 1
}

func readCallbackToken(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("a1: read status callback bearer token file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("a1: status callback bearer token must be a regular file")
	}
	if info.Size() <= 0 || info.Size() > 4097 {
		return "", errors.New("a1: status callback bearer token file size must be 1..4097 bytes")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("a1: read status callback bearer token file: %w", err)
	}
	defer file.Close()
	openInfo, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("a1: inspect open status callback bearer token file: %w", err)
	}
	if !openInfo.Mode().IsRegular() || !os.SameFile(info, openInfo) {
		return "", errors.New("a1: status callback bearer token file changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(file, 4098))
	if err != nil {
		return "", fmt.Errorf("a1: read status callback bearer token file: %w", err)
	}
	if len(raw) > 4097 {
		return "", errors.New("a1: status callback bearer token file size must be 1..4097 bytes")
	}
	text := string(raw)
	if strings.HasSuffix(text, "\n") {
		text = strings.TrimSuffix(text, "\n")
	}
	if len(text) < 32 || len(text) > 4096 || strings.ContainsAny(text, "\r\n") || strings.TrimSpace(text) != text {
		return "", errors.New("a1: status callback bearer token must be one exact 32..4096 character line")
	}
	return text, nil
}
