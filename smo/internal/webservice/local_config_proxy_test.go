// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

type localConfigProxyTopology struct {
	document topology.Document
}

func (s *localConfigProxyTopology) Snapshot() topology.Document {
	return s.document
}

func (*localConfigProxyTopology) ApplyGNB(uint64, topology.GNB, []topology.Component) (topology.Document, error) {
	return topology.Document{}, nil
}

func (*localConfigProxyTopology) DeleteGNB(uint64, string) (topology.Document, error) {
	return topology.Document{}, nil
}

type localConfigProxyHarness struct {
	handler  http.Handler
	server   *Server
	topology *localConfigProxyTopology
	audit    *lifecycleAuditFake
}

type localConfigProxyTargets struct {
	rows []targets.Target
}

func (s localConfigProxyTargets) List() []targets.Target {
	return append([]targets.Target(nil), s.rows...)
}

func (s localConfigProxyTargets) Get(name string) (targets.Target, bool) {
	for _, row := range s.rows {
		if row.Name == name {
			return row, true
		}
	}
	return targets.Target{}, false
}

func TestLocalConfigProxyRoutesSanitizesAndPassesSessionHeaders(t *testing.T) {
	type observedRequest struct {
		path, query, authorization, forwarded, forwardedFor, forwardedHost, realIP, cookie string
		forwardedProto                                                                     []string
		body                                                                               string
	}
	observed := make(chan observedRequest, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		observed <- observedRequest{
			path: r.URL.Path, query: r.URL.RawQuery,
			authorization:  r.Header.Get("Authorization"),
			forwarded:      r.Header.Get("Forwarded"),
			forwardedFor:   r.Header.Get("X-Forwarded-For"),
			forwardedHost:  r.Header.Get("X-Forwarded-Host"),
			realIP:         r.Header.Get("X-Real-IP"),
			cookie:         r.Header.Get("Cookie"),
			forwardedProto: r.Header.Values("X-Forwarded-Proto"),
			body:           string(body),
		}
		if r.URL.Path == "/local-config/api/v1/status" {
			_, _ = w.Write([]byte("root"))
			return
		}
		w.Header().Set("Location", "./")
		w.Header().Add("Set-Cookie", "mmt_local_config_lease=opaque; Secure; HttpOnly; SameSite=Strict")
		w.WriteHeader(http.StatusSeeOther)
	}))
	defer upstream.Close()

	harness := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleDraft, 1024, time.Second, nil)
	root := newLocalConfigProxyRequest(http.MethodGet,
		"https://smo.test/gnb/12347/components/du-1/local-config/api/v1/status", nil)
	root.SetBasicAuth("operator", "secret")
	rootRecorder := httptest.NewRecorder()
	harness.handler.ServeHTTP(rootRecorder, root)
	if rootRecorder.Code != http.StatusOK || rootRecorder.Body.String() != "root" {
		t.Fatalf("status status=%d body=%q", rootRecorder.Code, rootRecorder.Body.String())
	}
	rootObserved := <-observed
	if rootObserved.path != "/local-config/api/v1/status" {
		t.Fatalf("status upstream path=%q", rootObserved.path)
	}

	const formBody = "credential=component-secret"
	post := newLocalConfigProxyRequest(http.MethodPost,
		"https://smo.test/gnb/12347/components/du-1/local-config/lease?view=full",
		strings.NewReader(formBody))
	post.SetBasicAuth("operator", "secret")
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Forwarded", "for=203.0.113.1;proto=http")
	post.Header.Set("X-Forwarded-For", "203.0.113.1")
	post.Header.Set("X-Forwarded-Host", "attacker.example")
	post.Header.Add("X-Forwarded-Proto", "http")
	post.Header.Set("X-Real-IP", "203.0.113.1")
	post.AddCookie(&http.Cookie{Name: "mmt_local_config_csrf", Value: "csrf-value"})
	postRecorder := httptest.NewRecorder()
	harness.handler.ServeHTTP(postRecorder, post)
	if postRecorder.Code != http.StatusSeeOther {
		t.Fatalf("post status=%d body=%q", postRecorder.Code, postRecorder.Body.String())
	}
	if got := postRecorder.Header().Get("Location"); got != "./" {
		t.Fatalf("Location=%q, want mount-relative pass-through", got)
	}
	if got := postRecorder.Header().Values("Set-Cookie"); len(got) != 1 ||
		got[0] != "mmt_local_config_lease=opaque; Secure; HttpOnly; SameSite=Strict" {
		t.Fatalf("Set-Cookie pass-through=%q", got)
	}
	postObserved := <-observed
	if postObserved.path != "/local-config/lease" || postObserved.query != "view=full" ||
		postObserved.body != formBody {
		t.Fatalf("upstream request mismatch: %+v", postObserved)
	}
	if postObserved.authorization != "" || postObserved.forwarded != "" ||
		postObserved.forwardedFor != "" || postObserved.forwardedHost != "" || postObserved.realIP != "" {
		t.Fatalf("client identity/forwarding headers leaked upstream: %+v", postObserved)
	}
	if len(postObserved.forwardedProto) != 1 || postObserved.forwardedProto[0] != "https" {
		t.Fatalf("X-Forwarded-Proto=%q, want one trusted https value", postObserved.forwardedProto)
	}
	if postObserved.cookie != "mmt_local_config_csrf=csrf-value" {
		t.Fatalf("component session cookie was not passed through: %q", postObserved.cookie)
	}
	if len(harness.audit.events) != 1 {
		t.Fatalf("audit events=%d, want one POST outcome", len(harness.audit.events))
	}
	assertProxyAuditContainsNoSecrets(t, harness.audit.events[0], formBody, "component-secret", "secret")
	if event := harness.audit.events[0]; event.Actor != "operator" ||
		event.Subsystem != "local-config-proxy" || event.Status != "ok" {
		t.Fatalf("unexpected audit event: %+v", event)
	}
}

func TestLocalConfigProxyRequiresDashboardAuthenticationAndTLS(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	harness := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleDraft, 1024, time.Second, nil)
	path := "/gnb/12347/components/du-1/local-config/"

	unauthenticated := newLocalConfigProxyRequest(http.MethodGet, "https://smo.test"+path, nil)
	unauthenticatedRecorder := httptest.NewRecorder()
	harness.handler.ServeHTTP(unauthenticatedRecorder, unauthenticated)
	if unauthenticatedRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d, want 401", unauthenticatedRecorder.Code)
	}

	plainHTTP := httptest.NewRequest(http.MethodGet, "http://smo.test"+path, nil)
	plainHTTP.SetBasicAuth("operator", "secret")
	plainRecorder := httptest.NewRecorder()
	harness.handler.ServeHTTP(plainRecorder, plainHTTP)
	if plainRecorder.Code != http.StatusForbidden {
		t.Fatalf("plain HTTP status=%d, want 403", plainRecorder.Code)
	}

	noneAuth, err := auth.New(auth.Config{Mode: "none"})
	if err != nil {
		t.Fatal(err)
	}
	noneHarness := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleDraft, 1024, time.Second, noneAuth)
	noneRequest := newLocalConfigProxyRequest(http.MethodGet, "https://smo.test"+path, nil)
	noneRecorder := httptest.NewRecorder()
	noneHarness.handler.ServeHTTP(noneRecorder, noneRequest)
	if noneRecorder.Code != http.StatusForbidden {
		t.Fatalf("auth-none status=%d, want 403", noneRecorder.Code)
	}
	if calls.Load() != 0 {
		t.Fatalf("upstream calls=%d for rejected requests", calls.Load())
	}
}

func TestLocalConfigProxyResolvesActiveAndDraftMembership(t *testing.T) {
	for _, lifecycle := range []topology.Lifecycle{topology.LifecycleDraft, topology.LifecycleActive} {
		t.Run(string(lifecycle), func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer upstream.Close()
			harness := newLocalConfigProxyHarness(t, upstream.URL, lifecycle, 1024, time.Second, nil)

			valid := newLocalConfigProxyRequest(http.MethodGet,
				"https://smo.test/gnb/12347/components/du-1/local-config/api/v1/status", nil)
			valid.SetBasicAuth("operator", "secret")
			validRecorder := httptest.NewRecorder()
			harness.handler.ServeHTTP(validRecorder, valid)
			if validRecorder.Code != http.StatusNoContent {
				t.Fatalf("member status=%d body=%q", validRecorder.Code, validRecorder.Body.String())
			}

			for _, path := range []string{
				"/gnb/99999/components/du-1/local-config/api/v1/status",
				"/gnb/12347/components/orphan-du/local-config/api/v1/status",
			} {
				req := newLocalConfigProxyRequest(http.MethodGet, "https://smo.test"+path, nil)
				req.SetBasicAuth("operator", "secret")
				recorder := httptest.NewRecorder()
				harness.handler.ServeHTTP(recorder, req)
				if recorder.Code != http.StatusNotFound {
					t.Fatalf("%s status=%d, want 404", path, recorder.Code)
				}
			}
			if calls.Load() != 1 {
				t.Fatalf("upstream calls=%d, want only the exact member", calls.Load())
			}
		})
	}
}

func TestLocalConfigProxyRejectsRuntimeSSRFMutationWithoutLeakingTarget(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	harness := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleDraft, 1024, time.Second, nil)
	harness.topology.document.Components[0].LocalOperator.URL =
		"http://169.254.169.254:80/local-config/"

	req := newLocalConfigProxyRequest(http.MethodGet,
		"https://smo.test/gnb/12347/components/du-1/local-config/api/v1/status", nil)
	req.SetBasicAuth("operator", "secret")
	recorder := httptest.NewRecorder()
	harness.handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if calls.Load() != 0 {
		t.Fatalf("unsafe target was contacted %d time(s)", calls.Load())
	}
	for _, forbidden := range []string{"169.254.169.254", "maintenance_credential_file", "password"} {
		if strings.Contains(recorder.Body.String(), forbidden) {
			t.Fatalf("error leaked %q: %q", forbidden, recorder.Body.String())
		}
	}
}

func TestLocalConfigProxyResolvesCurrentTopologyOnEveryRequest(t *testing.T) {
	var firstCalls, secondCalls atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		firstCalls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondCalls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer second.Close()
	harness := newLocalConfigProxyHarness(t, first.URL, topology.LifecycleDraft, 1024, time.Second, nil)
	request := func() {
		req := newLocalConfigProxyRequest(http.MethodGet,
			"https://smo.test/gnb/12347/components/du-1/local-config/api/v1/status", nil)
		req.SetBasicAuth("operator", "secret")
		recorder := httptest.NewRecorder()
		harness.handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
		}
	}
	request()
	harness.topology.document.Components[0].LocalOperator.URL = second.URL + "/local-config/"
	request()
	if firstCalls.Load() != 1 || secondCalls.Load() != 1 {
		t.Fatalf("topology target resolution was cached: first=%d second=%d",
			firstCalls.Load(), secondCalls.Load())
	}
}

func TestLocalConfigProxyEnforcesMethodBodyAndTimeoutPolicy(t *testing.T) {
	t.Run("method", func(t *testing.T) {
		var calls atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		}))
		defer upstream.Close()
		harness := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleDraft, 32, time.Second, nil)
		req := newLocalConfigProxyRequest(http.MethodPut,
			"https://smo.test/gnb/12347/components/du-1/local-config/draft", strings.NewReader("value=1"))
		req.SetBasicAuth("operator", "secret")
		recorder := httptest.NewRecorder()
		harness.handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != "GET, POST" {
			t.Fatalf("status=%d Allow=%q", recorder.Code, recorder.Header().Get("Allow"))
		}
		if calls.Load() != 0 {
			t.Fatalf("disallowed method reached upstream")
		}
	})

	t.Run("body", func(t *testing.T) {
		var calls atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		}))
		defer upstream.Close()
		harness := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleDraft, 16, time.Second, nil)
		const secretBody = "credential=must-never-enter-audit"
		req := newLocalConfigProxyRequest(http.MethodPost,
			"https://smo.test/gnb/12347/components/du-1/local-config/lease", strings.NewReader(secretBody))
		req.ContentLength = -1
		req.SetBasicAuth("operator", "secret")
		recorder := httptest.NewRecorder()
		harness.handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
		}
		if calls.Load() != 0 {
			t.Fatalf("oversize body reached upstream")
		}
		if len(harness.audit.events) != 1 || harness.audit.events[0].Status != "error" {
			t.Fatalf("missing failed POST audit: %+v", harness.audit.events)
		}
		assertProxyAuditContainsNoSecrets(t, harness.audit.events[0], secretBody, "must-never-enter-audit")
	})

	t.Run("timeout", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(150 * time.Millisecond)
			w.WriteHeader(http.StatusNoContent)
		}))
		defer upstream.Close()
		harness := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleDraft, 1024, 20*time.Millisecond, nil)
		req := newLocalConfigProxyRequest(http.MethodPost,
			"https://smo.test/gnb/12347/components/du-1/local-config/lease", strings.NewReader("credential=1"))
		req.SetBasicAuth("operator", "secret")
		started := time.Now()
		recorder := httptest.NewRecorder()
		harness.handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusBadGateway {
			t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
		}
		if time.Since(started) >= 120*time.Millisecond {
			t.Fatalf("configured target timeout was not enforced")
		}
		if !strings.Contains(recorder.Body.String(), "component-local configuration unavailable") {
			t.Fatalf("unexpected proxy error body: %q", recorder.Body.String())
		}
		if len(harness.audit.events) != 1 || harness.audit.events[0].Status != "error" {
			t.Fatalf("timeout audit=%+v", harness.audit.events)
		}
	})
}

func TestLocalConfigProxyTransportDoesNotUseEnvironmentProxy(t *testing.T) {
	transport, ok := newLocalConfigTransport(time.Second).(*http.Transport)
	if !ok {
		t.Fatal("local configuration transport is not an explicit http.Transport")
	}
	if transport.Proxy != nil || transport.DialContext == nil || !transport.DisableKeepAlives ||
		transport.ResponseHeaderTimeout != time.Second {
		t.Fatalf("unsafe or unbounded local proxy transport: %+v", transport)
	}
}

func TestLocalConfigProxyDoesNotFollowUpstreamRedirect(t *testing.T) {
	var redirectedCalls atomic.Int32
	redirected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectedCalls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer redirected.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", redirected.URL+"/not-allowed")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer upstream.Close()
	harness := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleDraft, 1024, time.Second, nil)
	req := newLocalConfigProxyRequest(http.MethodPost,
		"https://smo.test/gnb/12347/components/du-1/local-config/lease", strings.NewReader("credential=1"))
	req.SetBasicAuth("operator", "secret")
	recorder := httptest.NewRecorder()
	harness.handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusTemporaryRedirect ||
		recorder.Header().Get("Location") != redirected.URL+"/not-allowed" {
		t.Fatalf("redirect pass-through status=%d Location=%q", recorder.Code, recorder.Header().Get("Location"))
	}
	if redirectedCalls.Load() != 0 {
		t.Fatalf("proxy followed an upstream redirect")
	}
}

func TestValidateLocalConfigProxySuffix(t *testing.T) {
	for _, suffix := range []string{"", "lease", "api/v1/status", "history/item-1.json", "api/"} {
		if err := validateLocalConfigProxySuffix(suffix); err != nil {
			t.Errorf("safe suffix %q rejected: %v", suffix, err)
		}
	}
	for _, suffix := range []string{"/lease", "../healthz", "api/../status", "api//status", `api\status`, "api/a b"} {
		if err := validateLocalConfigProxySuffix(suffix); err == nil {
			t.Errorf("unsafe suffix %q accepted", suffix)
		}
	}
}

func TestDraftConfigurationGUIShowsCanonicalEditorWithoutInventingSnapshot(t *testing.T) {
	const upstream = "http://127.0.0.5:5080"
	topologyDep := &localConfigProxyTopology{
		document: localConfigProxyDocument(t, upstream, topology.LifecycleDraft),
	}
	server, err := New(Config{
		RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100,
		TopologyFormMaxBytes: 1 << 20, TopologyDeleteFormMaxBytes: 1 << 16,
		LocalConfigProxyMaxBodyBytes: 1 << 18, LocalConfigProxyTargetTimeout: time.Second,
	}, Deps{
		ServiceName: "smo", BuildSHA: "test", Topology: topologyDep,
	}, webTestLogger{})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/gnb/{id}/configuration", server.handleGNBConfiguration)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/gnb/12347/configuration", nil))
	body := recorder.Body.String()
	if recorder.Code != http.StatusOK ||
		!strings.Contains(body, "installed from the NF deployment package") ||
		!strings.Contains(body, "No effective configuration document is available") {
		t.Fatalf("draft configuration page is incomplete: status=%d body=%s", recorder.Code, body)
	}
	if strings.Contains(body, upstream+"/local-config/") || strings.Contains(body, "Raw redacted document") ||
		strings.Contains(body, "/gnb/12347/components/du-1/local-config/") || strings.Contains(body, "startup editor") {
		t.Fatalf("draft page leaked a loopback URL, offered the startup editor or invented an effective snapshot: %s", body)
	}
}

func newLocalConfigProxyHarness(t *testing.T, upstream string, lifecycle topology.Lifecycle,
	maxBody int64, timeout time.Duration, configuredAuth *auth.Authenticator) localConfigProxyHarness {
	t.Helper()
	authenticator := configuredAuth
	if authenticator == nil {
		authenticator = newTopologyBasicAuth(t)
	}
	topologyDep := &localConfigProxyTopology{document: localConfigProxyDocument(t, upstream, lifecycle)}
	auditLog := &lifecycleAuditFake{}
	server, err := New(Config{
		RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100,
		TopologyFormMaxBytes: 1 << 20, TopologyDeleteFormMaxBytes: 1 << 16,
		LocalConfigProxyMaxBodyBytes: maxBody, LocalConfigProxyTargetTimeout: timeout,
	}, Deps{
		ServiceName: "smo", BuildSHA: "test", Auth: authenticator,
		Topology: topologyDep, Audit: auditLog,
	}, webTestLogger{})
	if err != nil {
		t.Fatalf("new proxy server: %v", err)
	}
	router := chi.NewRouter()
	server.installRoutes(router)
	return localConfigProxyHarness{
		handler: authenticator.Middleware(router), server: server,
		topology: topologyDep, audit: auditLog,
	}
}

func localConfigProxyDocument(t *testing.T, upstream string, lifecycle topology.Lifecycle) topology.Document {
	t.Helper()
	root := t.TempDir()
	component := func(id string, role topology.Role) topology.Component {
		return topology.Component{
			ID: id, Role: role,
			ExpectedFunction: topology.ManagedFunctionIdentity{
				ManagedElementID: "me-" + id, FunctionID: "1",
			},
			O1: topology.O1Endpoint{
				Address: "127.0.0.1:830", Username: "netconf",
				AuthMode:     topology.AuthPasswordFile,
				PasswordFile: filepath.Join(root, id+".password"),
				HostKey:      preflightHostKey(t),
			},
			Observability: topology.ObservabilityEndpoint{
				Scope: topology.ScopeGNB, SnapshotURL: upstream + "/api/v1/observability",
				EffectiveConfigURL:      upstream + "/api/v1/effective-config",
				EffectiveConfigInstance: id, AuthMode: topology.ObservabilityAuthNone,
			},
			LocalOperator: topology.LocalOperatorEndpoint{
				URL:                       upstream + "/local-config/",
				MaintenanceCredentialFile: filepath.Join(root, id+".maintenance"),
			},
		}
	}
	gnb := topology.GNB{
		ID: "12347", IDLength: 24, Label: "proxy test", Lifecycle: lifecycle,
		DeploymentManagerID: "host-1", VnfdID: "test-package", DesiredRunState: topology.DesiredStopped,
		PLMNs: []topology.PLMN{}, CUUPComponents: []string{},
		DUComponents: []string{"du-1"}, RICComponents: []string{},
	}
	components := []topology.Component{component("du-1", topology.RoleODU)}
	if lifecycle == topology.LifecycleActive {
		gnb.DesiredRunState = topology.DesiredRunning
		components = append(components,
			component("cp-1", topology.RoleOCUCP),
			component("up-1", topology.RoleOCUUP),
		)
		gnb.PLMNs = []topology.PLMN{{MCC: "001", MNC: "01"}}
		gnb.CUCPComponent = "cp-1"
		gnb.CUUPComponents = []string{"up-1"}
	}
	components = append(components, component("orphan-du", topology.RoleODU))
	document := topology.Document{
		SchemaVersion: topology.CurrentSchemaVersion, Revision: 1,
		Components: components, GNBs: []topology.GNB{gnb},
	}
	if err := document.Validate(); err != nil {
		t.Fatalf("proxy fixture topology: %v", err)
	}
	return document
}

func newLocalConfigProxyRequest(method, target string, body io.Reader) *http.Request {
	return httptest.NewRequest(method, target, body)
}

func assertProxyAuditContainsNoSecrets(t *testing.T, event any, secrets ...string) {
	t.Helper()
	payload, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range secrets {
		if secret != "" && strings.Contains(string(payload), secret) {
			t.Fatalf("audit event leaked request data %q: %s", secret, payload)
		}
	}
}

var _ TopologyDep = (*localConfigProxyTopology)(nil)
var _ TargetsDep = localConfigProxyTargets{}

// The startup document is installed from the NF deployment package and
// managed on the component; the SMO refuses its editor and draft
// lifecycle before any target is resolved, and keeps the maintenance
// surfaces (lease, status, log control, capture) reachable.
func TestLocalConfigProxyRefusesStartupEditor(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	harness := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleDraft, 1024, time.Second, nil)
	for _, tt := range []struct {
		method, suffix string
	}{
		{http.MethodGet, ""}, {http.MethodGet, "draft"}, {http.MethodPost, "draft"},
		{http.MethodPost, "commit"}, {http.MethodPost, "discard"}, {http.MethodPost, "commit/"},
	} {
		req := newLocalConfigProxyRequest(tt.method,
			"https://smo.test/gnb/12347/components/du-1/local-config/"+tt.suffix, strings.NewReader("revision=1"))
		req.SetBasicAuth("operator", "secret")
		recorder := httptest.NewRecorder()
		harness.handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), "O1 datastore") {
			t.Fatalf("%s %q: status=%d body=%q", tt.method, tt.suffix, recorder.Code, recorder.Body.String())
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("the startup editor reached the component %d time(s)", calls.Load())
	}
	for _, suffix := range []string{"api/v1/status", "api/v1/snapshot", "lease", "release", "logging/levels", "log-storage/", "capture/"} {
		req := newLocalConfigProxyRequest(http.MethodGet,
			"https://smo.test/gnb/12347/components/du-1/local-config/"+suffix, nil)
		req.SetBasicAuth("operator", "secret")
		recorder := httptest.NewRecorder()
		harness.handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("%q: status=%d body=%q", suffix, recorder.Code, recorder.Body.String())
		}
	}
}
