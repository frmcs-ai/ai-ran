// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	observabilitycontract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

type preflightTestLogger struct{}

func (preflightTestLogger) Debugf(string, ...any) {}
func (preflightTestLogger) Infof(string, ...any)  {}
func (preflightTestLogger) Warnf(string, ...any)  {}
func (preflightTestLogger) Errorf(string, ...any) {}

func TestNewTopologyPreflightRejectsIncompletePolicy(t *testing.T) {
	valid := TopologyPreflightConfig{
		Enabled: true, DialTimeout: time.Second, ReadBufferBytes: 4096,
		HTTPTimeout: time.Second, ResponseMaxBytes: 1 << 20, Workers: 4, MaxRedirects: 10,
	}
	tests := []struct {
		name string
		edit func(*TopologyPreflightConfig)
		log  Logger
	}{
		{name: "disabled", edit: func(c *TopologyPreflightConfig) { c.Enabled = false }, log: preflightTestLogger{}},
		{name: "dial timeout", edit: func(c *TopologyPreflightConfig) { c.DialTimeout = 0 }, log: preflightTestLogger{}},
		{name: "read buffer", edit: func(c *TopologyPreflightConfig) { c.ReadBufferBytes = 0 }, log: preflightTestLogger{}},
		{name: "HTTP timeout", edit: func(c *TopologyPreflightConfig) { c.HTTPTimeout = 0 }, log: preflightTestLogger{}},
		{name: "response limit", edit: func(c *TopologyPreflightConfig) { c.ResponseMaxBytes = 0 }, log: preflightTestLogger{}},
		{name: "workers", edit: func(c *TopologyPreflightConfig) { c.Workers = 0 }, log: preflightTestLogger{}},
		{name: "redirects", edit: func(c *TopologyPreflightConfig) { c.MaxRedirects = 0 }, log: preflightTestLogger{}},
		{name: "logger", edit: func(*TopologyPreflightConfig) {}, log: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.edit(&cfg)
			if _, err := NewTopologyPreflight(cfg, tc.log); err == nil {
				t.Fatal("constructor admitted incomplete policy")
			}
		})
	}
	if _, err := NewTopologyPreflight(valid, preflightTestLogger{}); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
}

func TestReadProtectedTopologySecret(t *testing.T) {
	pathName := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(pathName, []byte("  secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(pathName)
	if err != nil {
		t.Fatal(err)
	}
	value, readErr := readProtectedTopologySecret(pathName, "test credential")
	if info.Mode().Perm()&0o077 == 0 {
		if readErr != nil || value != "secret-value" {
			t.Fatalf("protected secret value=%q err=%v", value, readErr)
		}
	} else if readErr == nil || !strings.Contains(readErr.Error(), "permissions") {
		t.Fatalf("filesystem reports mode %04o; expected explicit protection error, got %v", info.Mode().Perm(), readErr)
	}

	if _, err := readProtectedTopologySecret(t.TempDir(), "test credential"); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("directory was not rejected: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := readProtectedTopologySecret(missing, "test credential"); err == nil {
		t.Fatal("missing secret was not rejected")
	}
}

type fakePreflightSession struct {
	reply  []byte
	dial   error
	get    error
	delay  time.Duration
	active *atomic.Int32
	max    *atomic.Int32
	opened *atomic.Int32
	closed atomic.Bool
}

func (s *fakePreflightSession) Dial(ctx context.Context) error {
	s.opened.Add(1)
	current := s.active.Add(1)
	for {
		previous := s.max.Load()
		if current <= previous || s.max.CompareAndSwap(previous, current) {
			break
		}
	}
	defer s.active.Add(-1)
	if s.delay > 0 {
		timer := time.NewTimer(s.delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.dial
}

func (s *fakePreflightSession) GetConfig(_ context.Context, source, filter string) ([]byte, error) {
	if source != "running" || filter != "" {
		return nil, fmt.Errorf("unexpected get-config source=%q filter=%q", source, filter)
	}
	return append([]byte(nil), s.reply...), s.get
}

func (s *fakePreflightSession) Close() { s.closed.Store(true) }

type preflightFixture struct {
	validator  *topologyPreflight
	gnb        topology.GNB
	components []topology.Component
	replies    map[string][]byte
	server     *httptest.Server
	active     atomic.Int32
	maxActive  atomic.Int32
	opened     atomic.Int32
}

func newPreflightFixture(t *testing.T, upCount, duCount int) *preflightFixture {
	t.Helper()
	dependency, err := NewTopologyPreflight(TopologyPreflightConfig{
		Enabled: true, DialTimeout: time.Second, ReadBufferBytes: 4096,
		HTTPTimeout: time.Second, ResponseMaxBytes: 1 << 20, Workers: 4, MaxRedirects: 10,
	}, preflightTestLogger{})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &preflightFixture{
		validator: dependency.(*topologyPreflight),
		replies:   make(map[string][]byte),
	}

	roles := map[string]topology.Role{"cp-1": topology.RoleOCUCP, "ric-1": topology.RoleRIC}
	for i := 0; i < upCount; i++ {
		roles[fmt.Sprintf("up-%d", i)] = topology.RoleOCUUP
	}
	for i := 0; i < duCount; i++ {
		roles[fmt.Sprintf("du-%d", i)] = topology.RoleODU
	}
	instances := make(map[string]string, len(roles))
	fixture.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		id, resource := parts[0], parts[1]
		role, ok := roles[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		wantAuthorization := ""
		if id == "cp-1" {
			wantAuthorization = "Bearer preflight-token"
		}
		if got := r.Header.Get("Authorization"); got != wantAuthorization {
			http.Error(w, fmt.Sprintf("authorization=%q want=%q", got, wantAuthorization), http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch resource {
		case "snapshot":
			_ = json.NewEncoder(w).Encode(observabilitycontract.Document{
				SchemaVersion: observabilitycontract.SchemaVersion,
				GeneratedAt:   time.Now().UTC(),
				Health:        observabilitycontract.Health{Healthy: true, Status: "healthy"},
				Logs:          []observabilitycontract.LogEntry{},
				KPIs:          []observabilitycontract.KPI{},
				Faults:        []observabilitycontract.Fault{},
			})
		case "effective":
			document, buildErr := effectiveconfig.Build(instances[id], string(role), map[string]any{"component": id})
			if buildErr != nil {
				http.Error(w, buildErr.Error(), http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(document)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fixture.server.Close)

	hostKey := preflightHostKey(t)
	root := t.TempDir()
	ids := make([]string, 0, len(roles))
	for id := range roles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		role := roles[id]
		instance := "process-" + id
		instances[id] = instance
		component := topology.Component{
			ID: id, Role: role,
			ExpectedFunction: topology.ManagedFunctionIdentity{ManagedElementID: "me-" + id, FunctionID: "1"},
			O1: topology.O1Endpoint{
				Address: "127.0.0.1:830", Username: "netconf",
				AuthMode: topology.AuthPasswordFile, PasswordFile: filepath.Join(root, id+".o1"),
				HostKey: hostKey,
			},
			Observability: topology.ObservabilityEndpoint{
				Scope: topology.ScopeGNB, SnapshotURL: fixture.server.URL + "/" + id + "/snapshot",
				EffectiveConfigURL:      fixture.server.URL + "/" + id + "/effective",
				EffectiveConfigInstance: instance, AuthMode: topology.ObservabilityAuthNone,
			},
			LocalOperator: topology.LocalOperatorEndpoint{
				URL:                       fixture.server.URL + "/local-config/",
				MaintenanceCredentialFile: filepath.Join(root, id+".maintenance"),
			},
		}
		if role == topology.RoleRIC {
			component.Observability.Scope = topology.ScopeRICDomain
			component.Observability.EffectiveConfigURL = ""
			component.Observability.EffectiveConfigInstance = ""
			component.LocalOperator = topology.LocalOperatorEndpoint{}
		}
		if id == "cp-1" {
			component.Observability.AuthMode = topology.ObservabilityAuthBearerFile
			component.Observability.BearerTokenFile = filepath.Join(root, id+".bearer")
		}
		fixture.components = append(fixture.components, component)
		fixture.replies[id] = preflightCMReply(component, []topology.PLMN{{MCC: "001", MNC: "01"}})
	}

	fixture.gnb = topology.GNB{
		ID: "12347", IDLength: 24, Label: "preflight", Lifecycle: topology.LifecycleActive,
		DeploymentManagerID: "host-1", VnfdID: "test-package", DesiredRunState: topology.DesiredRunning,
		PLMNs: []topology.PLMN{{MCC: "001", MNC: "01"}}, CUCPComponent: "cp-1",
		CUUPComponents: []string{}, DUComponents: []string{}, RICComponents: []string{"ric-1"},
	}
	for i := 0; i < upCount; i++ {
		fixture.gnb.CUUPComponents = append(fixture.gnb.CUUPComponents, fmt.Sprintf("up-%d", i))
	}
	for i := 0; i < duCount; i++ {
		fixture.gnb.DUComponents = append(fixture.gnb.DUComponents, fmt.Sprintf("du-%d", i))
	}
	fixture.validator.readSecret = func(_ string, label string) (string, error) {
		if strings.Contains(label, "bearer") {
			return "preflight-token", nil
		}
		return "credential", nil
	}
	fixture.validator.openO1 = func(component topology.Component) (topologyO1Session, error) {
		return &fakePreflightSession{
			reply: fixture.replies[component.ID], delay: 25 * time.Millisecond,
			active: &fixture.active, max: &fixture.maxActive, opened: &fixture.opened,
		}, nil
	}
	return fixture
}

func TestTopologyPreflightValidateIsBoundedAndChecksAllContracts(t *testing.T) {
	fixture := newPreflightFixture(t, 4, 4)
	if err := fixture.validator.Validate(context.Background(), fixture.gnb, fixture.components); err != nil {
		t.Fatalf("preflight rejected valid candidate: %v", err)
	}
	if got := fixture.opened.Load(); got != int32(len(fixture.components)) {
		t.Fatalf("opened %d O1 sessions, want %d", got, len(fixture.components))
	}
	if got := fixture.maxActive.Load(); got < 2 || got > int32(fixture.validator.cfg.Workers) {
		t.Fatalf("maximum concurrent validation=%d, want 2..%d", got, fixture.validator.cfg.Workers)
	}
}

func TestTopologyPreflightAggregatesErrorsDeterministically(t *testing.T) {
	fixture := newPreflightFixture(t, 1, 1)
	cpReply := string(fixture.replies["cp-1"])
	fixture.replies["cp-1"] = []byte(strings.Replace(cpReply, "<GNBCUCPFunction><id>1</id>", "<GNBCUCPFunction><id>wrong</id>", 1))
	du := findPreflightComponent(fixture.components, "du-0")
	fixture.replies["du-0"] = preflightCMReply(du, []topology.PLMN{{MCC: "001", MNC: "01"}, {MCC: "999", MNC: "99"}})
	fixture.validator.readSecret = func(pathName, label string) (string, error) {
		if strings.Contains(pathName, "du-0.maintenance") {
			return "", errors.New("maintenance credential denied")
		}
		if strings.Contains(label, "bearer") {
			return "preflight-token", nil
		}
		return "credential", nil
	}

	err := fixture.validator.Validate(context.Background(), fixture.gnb, fixture.components)
	if err == nil {
		t.Fatal("invalid candidate passed preflight")
	}
	message := err.Error()
	cpAt := strings.Index(message, "component cp-1:")
	duAt := strings.Index(message, "component du-0:")
	unionAt := strings.Index(message, "PLMN union")
	if cpAt < 0 || duAt <= cpAt || unionAt <= duAt {
		t.Fatalf("errors are not deterministic component-ID order followed by union: %s", message)
	}
	if !strings.Contains(message, "observed 0") || !strings.Contains(message, "999/99") {
		t.Fatalf("missing exact identity or PLMN evidence: %s", message)
	}
}

func TestTopologyPreflightStrictHTTPAndRedirectPolicy(t *testing.T) {
	dependency, err := NewTopologyPreflight(TopologyPreflightConfig{
		Enabled: true, DialTimeout: time.Second, ReadBufferBytes: 4096,
		HTTPTimeout: time.Second, ResponseMaxBytes: 1 << 20, Workers: 4, MaxRedirects: 10,
	}, preflightTestLogger{})
	if err != nil {
		t.Fatal(err)
	}
	validator := dependency.(*topologyPreflight)
	validSnapshot := observabilitycontract.Document{
		SchemaVersion: observabilitycontract.SchemaVersion, GeneratedAt: time.Now().UTC(),
		Health: observabilitycontract.Health{Healthy: true, Status: "healthy"},
		Logs:   []observabilitycontract.LogEntry{}, KPIs: []observabilitycontract.KPI{}, Faults: []observabilitycontract.Fault{},
	}
	rawSnapshot, _ := json.Marshal(validSnapshot)
	component := topology.Component{ID: "cp-1", Role: topology.RoleOCUCP}
	component.Observability.EffectiveConfigInstance = "process-cp"

	contractServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/unknown":
			_, _ = w.Write(append(rawSnapshot[:len(rawSnapshot)-1], []byte(`,"unknown":true}`)...))
		case "/trailing":
			_, _ = w.Write(append(rawSnapshot, []byte("{}")...))
		case "/effective":
			document, _ := effectiveconfig.Build("wrong-instance", string(topology.RoleODU), map[string]any{"ok": true})
			_ = json.NewEncoder(w).Encode(document)
		default:
			_, _ = w.Write(rawSnapshot)
		}
	}))
	defer contractServer.Close()

	component.Observability.SnapshotURL = contractServer.URL + "/unknown"
	if err := validator.validateSnapshot(context.Background(), component, ""); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown snapshot field was not rejected: %v", err)
	}
	component.Observability.SnapshotURL = contractServer.URL + "/trailing"
	if err := validator.validateSnapshot(context.Background(), component, ""); err == nil || !strings.Contains(err.Error(), "trailing") {
		t.Fatalf("trailing snapshot document was not rejected: %v", err)
	}
	component.Observability.EffectiveConfigURL = contractServer.URL + "/effective"
	if err := validator.validateEffectiveConfig(context.Background(), component, ""); err == nil || !strings.Contains(err.Error(), "instance") {
		t.Fatalf("effective instance mismatch was not rejected: %v", err)
	}

	var redirectedHits atomic.Int32
	redirected := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirectedHits.Add(1)
	}))
	defer redirected.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirected.URL, http.StatusFound)
	}))
	defer redirector.Close()
	if _, err := validator.fetchJSON(context.Background(), redirector.URL, "preflight-token"); err == nil || !strings.Contains(err.Error(), "redirect changes host") {
		t.Fatalf("cross-host redirect was not rejected: %v", err)
	}
	if redirectedHits.Load() != 0 {
		t.Fatal("authorization-bearing redirect reached the different host")
	}

	validator.cfg.ResponseMaxBytes = 4
	if _, err := validator.fetchJSON(context.Background(), contractServer.URL+"/valid", ""); err == nil || !strings.Contains(err.Error(), "exceeds 4") {
		t.Fatalf("oversized response was not rejected: %v", err)
	}
}

func TestTopologyCallDeadlineClosesBlockedSession(t *testing.T) {
	closed := make(chan struct{})
	var once sync.Once
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := topologyCallErr(ctx, func() { once.Do(func() { close(closed) }) }, func(context.Context) error {
		<-closed
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline error=%v", err)
	}
}

func preflightCMReply(component topology.Component, plmns []topology.PLMN) []byte {
	var attributes strings.Builder
	if component.Role != topology.RoleRIC {
		fmt.Fprintf(&attributes, "<gNBId>12347</gNBId><gNBIdLength>24</gNBIdLength>")
	}
	for _, plmn := range plmns {
		fmt.Fprintf(&attributes, "<pLMNInfoList><mcc>%s</mcc><mnc>%s</mnc></pLMNInfoList>", plmn.MCC, plmn.MNC)
	}
	return []byte(fmt.Sprintf(
		"<rpc-reply><data><ManagedElement><id>%s</id><%s><id>%s</id><attributes>%s</attributes></%s></ManagedElement></data></rpc-reply>",
		component.ExpectedFunction.ManagedElementID, component.Role.ManagedFunctionClass(),
		component.ExpectedFunction.FunctionID, attributes.String(), component.Role.ManagedFunctionClass(),
	))
}

func preflightHostKey(t *testing.T) string {
	t.Helper()
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshKey, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshKey)))
}

func findPreflightComponent(components []topology.Component, id string) topology.Component {
	for _, component := range components {
		if component.ID == id {
			return component
		}
	}
	return topology.Component{}
}
