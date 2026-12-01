// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"crypto/ed25519"
	"crypto/rand"
	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
	"github.com/mmt/mmt-studio-gnb/smo/internal/intent"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nfdeployment"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
	"golang.org/x/crypto/ssh"
	"sync"
)

type lifecycleApplyCall struct {
	expected   uint64
	gnb        topology.GNB
	components []topology.Component
}

type lifecycleDeleteCall struct {
	expected uint64
	id       string
}

type lifecycleTopologyFake struct {
	document            topology.Document
	applyCalls          []lifecycleApplyCall
	deleteCalls         []lifecycleDeleteCall
	applyErr, deleteErr error
}

func (f *lifecycleTopologyFake) Snapshot() topology.Document { return f.document }
func (f *lifecycleTopologyFake) ApplyGNB(expected uint64, gnb topology.GNB, components []topology.Component) (topology.Document, error) {
	f.applyCalls = append(f.applyCalls, lifecycleApplyCall{expected, gnb, append([]topology.Component(nil), components...)})
	if f.applyErr != nil {
		return topology.Document{}, f.applyErr
	}
	if expected != f.document.Revision {
		return topology.Document{}, topology.ErrRevisionConflict
	}
	for _, component := range components {
		found := false
		for i := range f.document.Components {
			if f.document.Components[i].ID == component.ID {
				f.document.Components[i] = component
				found = true
				break
			}
		}
		if !found {
			f.document.Components = append(f.document.Components, component)
		}
	}
	found := false
	for i := range f.document.GNBs {
		if f.document.GNBs[i].ID == gnb.ID {
			f.document.GNBs[i] = gnb
			found = true
			break
		}
	}
	if !found {
		f.document.GNBs = append(f.document.GNBs, gnb)
	}
	f.document.Revision++
	return f.document, nil
}
func (f *lifecycleTopologyFake) DeleteGNB(expected uint64, id string) (topology.Document, error) {
	f.deleteCalls = append(f.deleteCalls, lifecycleDeleteCall{expected, id})
	if f.deleteErr != nil {
		return topology.Document{}, f.deleteErr
	}
	if expected != f.document.Revision {
		return topology.Document{}, topology.ErrRevisionConflict
	}
	for i := range f.document.GNBs {
		if f.document.GNBs[i].ID == id {
			f.document.GNBs = append(f.document.GNBs[:i], f.document.GNBs[i+1:]...)
			break
		}
	}
	f.document.Revision++
	return f.document, nil
}

type lifecyclePreflightFake struct {
	calls      int
	err        error
	gnb        topology.GNB
	components []topology.Component
}

func (f *lifecyclePreflightFake) Validate(_ context.Context, gnb topology.GNB, components []topology.Component) error {
	f.calls++
	f.gnb = gnb
	f.components = append([]topology.Component(nil), components...)
	return f.err
}

type lifecycleAuditFake struct{ events []audit.Event }

func (f *lifecycleAuditFake) Record(event audit.Event) { f.events = append(f.events, event) }
func (f *lifecycleAuditFake) List(limit int) []audit.Event {
	rows := append([]audit.Event(nil), f.events...)
	if limit > 0 && len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	return rows
}
func (f *lifecycleAuditFake) ListFiltered(filter audit.Filter) []audit.Event {
	var rows []audit.Event
	for _, event := range f.events {
		if filter.Subsystem != "" && event.Subsystem != filter.Subsystem {
			continue
		}
		if filter.Actor != "" && event.Actor != filter.Actor {
			continue
		}
		if filter.Action != "" && event.Action != filter.Action {
			continue
		}
		if filter.Status != "" && event.Status != filter.Status {
			continue
		}
		rows = append(rows, event)
	}
	if filter.Limit > 0 && len(rows) > filter.Limit {
		rows = rows[len(rows)-filter.Limit:]
	}
	return rows
}
func (f *lifecycleAuditFake) Count() int { return len(f.events) }
func (f *lifecycleAuditFake) CountSince(since time.Time) int {
	n := 0
	for _, event := range f.events {
		if !event.At.Before(since) {
			n++
		}
	}
	return n
}
func (f *lifecycleAuditFake) SubsystemCounts(time.Time) map[string]int {
	out := map[string]int{}
	for _, event := range f.events {
		out[event.Subsystem]++
	}
	return out
}
func (*lifecycleAuditFake) FilePath() string { return "" }

type lifecycleIntentFake struct{ rows []intent.Meta }

func (*lifecycleIntentFake) Get(string) (intent.Intent, bool) { return intent.Intent{}, false }
func (*lifecycleIntentFake) GetFragment(string, string) (intent.Fragment, bool) {
	return intent.Fragment{}, false
}
func (f *lifecycleIntentFake) List() []intent.Meta { return append([]intent.Meta(nil), f.rows...) }
func (*lifecycleIntentFake) Put(string, string) (intent.Meta, error) {
	return intent.Meta{}, errors.New("unexpected Put")
}
func (*lifecycleIntentFake) Revision(string) uint64 { return 0 }
func (*lifecycleIntentFake) PutFragment(string, intent.FragmentUpdate) (intent.Meta, error) {
	return intent.Meta{}, errors.New("unexpected PutFragment")
}
func (*lifecycleIntentFake) DeleteFragment(string, string, string, string, uint64) (uint64, error) {
	return 0, errors.New("unexpected DeleteFragment")
}
func (*lifecycleIntentFake) Delete(string) error { return errors.New("unexpected Delete") }
func (*lifecycleIntentFake) Apply(context.Context, string) error {
	return errors.New("unexpected Apply")
}

type lifecycleTestLogger struct{}

func (lifecycleTestLogger) Debugf(string, ...any) {}
func (lifecycleTestLogger) Infof(string, ...any)  {}
func (lifecycleTestLogger) Warnf(string, ...any)  {}
func (lifecycleTestLogger) Errorf(string, ...any) {}

// nfDeploymentFake is the O2 consumer the handlers drive: one deployment
// manager "host-1" and the catalog packages it is given.
type nfDeploymentFake struct {
	createCalls int
	terminate   int
	status      nfdeployment.Status
	err         error
	packages    []deploymentmanager.Package
}

// duTestStartupTemplate is the O-DU startup configuration of the test
// package: the NE-local registry with one process-local parameter.
const duTestStartupTemplate = `# test O-DU startup configuration
webservice:
  local_config:
    parameters:
      - { path: log_level, label: Log level, group: Logging, description: Process log threshold, activation: runtime, governance: local-deployment-policy, reference: "x" }
log_level: INFO
`

// testPackage writes the VNF package "test-package" with a CU-CP, a CU-UP
// and a DU; duDatastore, when given, is the DU's initial O1 datastore.
func testPackage(t *testing.T, duDatastore string) deploymentmanager.Package {
	t.Helper()
	root := t.TempDir()
	pkg, err := deploymentmanager.WritePackageFixture(filepath.Join(root, "pkg"), deploymentmanager.PackageFixture{
		VnfdID: "test-package", Destinations: filepath.Join(root, "host"),
		Vdus: []deploymentmanager.PackageFixtureVDU{
			{VduID: "o-cu-cp-1", Role: deploymentmanager.RoleOCUCP, StartOrder: 30, StopOrder: 60, StopWithVnf: true},
			{VduID: "o-cu-up-1", Role: deploymentmanager.RoleOCUUP, StartOrder: 40, StopOrder: 50, StopWithVnf: true},
			{VduID: "o-du-1", Role: deploymentmanager.RoleODU, StartOrder: 50, StopOrder: 20, StopWithVnf: true, StartupYAML: duTestStartupTemplate, O1DatastoreJSON: duDatastore},
		}})
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func (f *nfDeploymentFake) DeploymentManagers(context.Context) ([]o2ims_inventory.DeploymentManagerInfo, error) {
	return []o2ims_inventory.DeploymentManagerInfo{{DeploymentManagerId: "host-1", Name: "host 1", Description: "test host", OCloudId: "test-cloud",
		ServiceUri: "http://127.0.0.1:7085", SupportedLocations: []string{"lab"}}}, nil
}
func (f *nfDeploymentFake) Packages() []deploymentmanager.Package { return f.packages }
func (f *nfDeploymentFake) Package(vnfdID string) (deploymentmanager.Package, error) {
	for _, pkg := range f.packages {
		if pkg.VnfdID == vnfdID {
			return pkg, nil
		}
	}
	return deploymentmanager.Package{}, errors.New("the package catalog holds no VNFD " + vnfdID)
}
func (f *nfDeploymentFake) Create(context.Context, string, string, string) (nfdeployment.Status, error) {
	f.createCalls++
	return f.status, f.err
}
func (f *nfDeploymentFake) Terminate(context.Context, string, string) (nfdeployment.Status, error) {
	f.terminate++
	return f.status, f.err
}
func (f *nfDeploymentFake) Status(context.Context, string, string) (nfdeployment.Status, error) {
	return f.status, f.err
}

type lifecycleHarness struct {
	server    *Server
	handler   http.Handler
	topology  *lifecycleTopologyFake
	preflight *lifecyclePreflightFake
	audit     *lifecycleAuditFake
	control   *nfDeploymentFake
}

func newLifecycleHarness(t *testing.T, document topology.Document, options ...func(*Deps)) *lifecycleHarness {
	t.Helper()
	store := &lifecycleTopologyFake{document: document}
	preflight := &lifecyclePreflightFake{}
	auditLog := &lifecycleAuditFake{}
	control := &nfDeploymentFake{packages: []deploymentmanager.Package{testPackage(t, "")}}
	authenticator := newTopologyBasicAuth(t)
	deps := Deps{ServiceName: "smo", BuildSHA: "test", Auth: authenticator, Topology: store, TopologyPreflight: preflight, Audit: auditLog, NfDeployment: control,
		O1Registrations: lifecycleRegistrations{}, O1Access: lifecycleO1Access()}
	for _, option := range options {
		option(&deps)
	}
	if replaced, ok := deps.NfDeployment.(*nfDeploymentFake); ok {
		control = replaced
	}
	server, err := New(
		Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100, TopologyFormMaxBytes: 1 << 20, TopologyDeleteFormMaxBytes: 1 << 16, LocalConfigProxyMaxBodyBytes: 1 << 18, LocalConfigProxyTargetTimeout: time.Second},
		deps,
		lifecycleTestLogger{},
	)
	if err != nil {
		t.Fatalf("new lifecycle server: %v", err)
	}
	router := chi.NewRouter()
	router.Post("/gnb/", server.handleGNBCreate)
	router.Post("/gnb/{id}/edit", server.handleGNBEdit)
	router.Post("/gnb/{id}/delete", server.handleGNBDelete)
	router.Post("/gnb/{id}/start", server.handleGNBStart)
	router.Post("/gnb/{id}/stop", server.handleGNBStop)
	return &lifecycleHarness{server, authenticator.Middleware(router), store, preflight, auditLog, control}
}

func (h *lifecycleHarness) postForm(path string, values url.Values) *httptest.ResponseRecorder {
	return h.postEncoded(path, values.Encode())
}
func (h *lifecycleHarness) postEncoded(path, encoded string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://smo.test"+path, strings.NewReader(encoded))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth("operator", "secret")
	req.AddCookie(&http.Cookie{Name: topologyCSRFCookieName, Value: lifecycleCSRFToken()})
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, req)
	return recorder
}

func lifecycleCSRFToken() string { return "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" }

func lifecycleOperationForm(revision uint64) url.Values {
	return url.Values{"csrf_token": {lifecycleCSRFToken()}, "expected_revision": {strconv.FormatUint(revision, 10)}}
}

func lifecycleValidForm(t *testing.T, root, hostKey, id, action string, revision uint64, withRIC bool) url.Values {
	t.Helper()
	values := url.Values{
		"action": {action}, "csrf_token": {lifecycleCSRFToken()}, "expected_revision": {strconv.FormatUint(revision, 10)},
		"id": {id}, "id_length": {"24"}, "mcc": {"001"}, "mnc": {"01"}, "user_label": {"test gNB " + id},
		"ric_enabled":           {strconv.FormatBool(withRIC)},
		"deployment_manager_id": {"host-1"}, "vnfd_id": {"test-package"}, "desired_run_state": {"stopped"},
	}
	for index, item := range []struct{ prefix, name string }{{"cu_cp", "cp-" + id}, {"cu_up", "up-" + id}, {"du", "du-" + id}} {
		lifecycleSetComponentForm(values, root, hostKey, item.prefix, item.name, 8831+index, false)
	}
	if withRIC {
		lifecycleSetComponentForm(values, root, hostKey, "ric", "ric-"+id, 8840, true)
	}
	return values
}

// lifecycleSetComponentForm types only what an operator types: the
// component identity. Endpoints and credentials come from the NF's
// notifyO1Registration (lifecycleRegistrations) and the access policy.
func lifecycleSetComponentForm(values url.Values, root, hostKey, prefix, id string, port int, isRIC bool) {
	set := func(suffix, value string) { values.Set(prefix+"_"+suffix, value) }
	set("name", id)
	set("managed_element_id", "me-"+id)
	set("function_id", "1")
}

var (
	lifecycleHostKeyOnce  sync.Once
	lifecycleHostKeyValue string
)

// lifecycleHostKey is the NETCONF host key every fake NF announces.
func lifecycleHostKey() string {
	lifecycleHostKeyOnce.Do(func() {
		publicKey, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			panic(err)
		}
		sshKey, err := ssh.NewPublicKey(publicKey)
		if err != nil {
			panic(err)
		}
		lifecycleHostKeyValue = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshKey)))
	})
	return lifecycleHostKeyValue
}

// lifecycleRegistrations synthesises the notifyO1Registration a fake NF
// ManagedElement=me-<role>-<gnb> would have sent: NETCONF on 127.0.0.1
// at the role's port, vendor surfaces under 127.0.0.1:9080, and — for
// the Near-RT RIC — no effective-config or local-config surface.
type lifecycleRegistrations struct{}

var lifecycleRegistrationPorts = map[string]string{"cp-": "8831", "up-": "8832", "du-": "8833", "ric-": "8840"}

func (lifecycleRegistrations) Lookup(systemDN string) (o1registration.Registration, bool) {
	managedElement := strings.TrimPrefix(systemDN, "ManagedElement=")
	if !strings.HasPrefix(managedElement, "me-") {
		return o1registration.Registration{}, false
	}
	name := strings.TrimPrefix(managedElement, "me-")
	var port string
	for prefix, candidate := range lifecycleRegistrationPorts {
		if strings.HasPrefix(name, prefix) {
			port = candidate
		}
	}
	if port == "" {
		return o1registration.Registration{}, false
	}
	vendor := o1registration.VendorSurfaces{ObservabilitySnapshotURL: "http://127.0.0.1:9080/" + name + "/observability"}
	if !strings.HasPrefix(name, "ric-") {
		vendor.EffectiveConfigURL = "http://127.0.0.1:9080/" + name + "/effective-config"
		vendor.EffectiveConfigInstance = name
		vendor.LocalConfigURL = "http://127.0.0.1:9080/local-config/"
	}
	notification, err := o1registration.Build(o1registration.Identity{
		ManagedElementIDs: []string{managedElement}, NetconfBindAddr: "127.0.0.1:" + port, HostKeyPath: "fake",
		Vendor: vendor, SoftwareVersion: "test", RestartReason: "test",
	}, o1registration.SenderConfig{VendorName: "test", UnitType: "test", SoftwareName: "test"},
		func(string) (string, error) { return lifecycleHostKey(), nil })
	if err != nil {
		panic(err)
	}
	return o1registration.Registration{Notification: notification, ReceivedAt: time.Unix(0, 0).UTC()}, true
}

func (lifecycleRegistrations) List() []o1registration.Registration { return nil }

// lifecycleO1Access is the SMO access policy the tests run under; the
// local-editor credential is explicit per ManagedElement the fixtures use.
func lifecycleO1Access() o1.AccessConfig {
	nfs := map[string]o1.NFAccessConfig{}
	for _, gnb := range []string{"12347", "23456"} {
		for _, role := range []string{"cp", "up", "du"} {
			nfs["me-"+role+"-"+gnb] = o1.NFAccessConfig{
				ObservabilityAuthMode: string(topology.ObservabilityAuthNone), LocalConfigMaintenanceCredentialFile: "/var/lib/gnb/smo/" + role + "-" + gnb + ".maintenance",
			}
		}
		nfs["me-ric-"+gnb] = o1.NFAccessConfig{ObservabilityAuthMode: string(topology.ObservabilityAuthNone)}
	}
	return o1.AccessConfig{
		Username: "netconf", AuthMode: string(topology.AuthPasswordFile), PasswordFile: "/var/lib/gnb/smo/netconf.password", NFs: nfs,
	}
}

func lifecycleDocumentFromForm(t *testing.T, values url.Values, lifecycle topology.Lifecycle, revision uint64) topology.Document {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/gnb/", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := req.ParseForm(); err != nil {
		t.Fatal(err)
	}
	gnb, components, err := topologyCandidateFromForm(req)
	if err == nil {
		resolver := &Server{deps: Deps{O1Registrations: lifecycleRegistrations{}, O1Access: lifecycleO1Access()}}
		for i := range components {
			if err = resolver.resolveComponent(&components[i]); err != nil {
				break
			}
		}
	}
	if err != nil {
		t.Fatalf("candidate from valid test form: %v", err)
	}
	gnb.Lifecycle = lifecycle
	document := topology.Document{SchemaVersion: topology.CurrentSchemaVersion, Revision: revision, Components: components, GNBs: []topology.GNB{gnb}}
	if err := document.Validate(); err != nil {
		t.Fatalf("invalid lifecycle fixture: %v", err)
	}
	return document
}

func TestGNBTopologyLifecycleDraftCreateRequiresAuthenticatedCSRFRequest(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "save-draft", 0, false)
	h := newLifecycleHarness(t, topology.EmptyDocument())
	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/gnb/12347" {
		t.Fatalf("status=%d location=%q body=%s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if len(h.topology.applyCalls) != 1 {
		t.Fatalf("ApplyGNB calls=%d, want 1", len(h.topology.applyCalls))
	}
	call := h.topology.applyCalls[0]
	if call.expected != 0 || call.gnb.Lifecycle != topology.LifecycleDraft || call.gnb.ID != "12347" {
		t.Fatalf("unexpected draft commit: %+v", call)
	}
	if h.preflight.calls != 0 {
		t.Fatalf("draft invoked preflight %d times", h.preflight.calls)
	}
	if len(h.audit.events) != 1 {
		t.Fatalf("audit events=%d, want 1", len(h.audit.events))
	}
	event := h.audit.events[0]
	if event.Actor != "operator" || event.Action != "create" || event.Status != "ok" || event.Resource != "gnb:12347" {
		t.Fatalf("unexpected audit event: %+v", event)
	}
}

func TestGNBTopologyLifecycleDraftHoldsUnannouncedComponentsUntilValidate(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "save-draft", 0, false)
	form.Set("du_managed_element_id", "me-unannounced-12347")
	h := newLifecycleHarness(t, topology.EmptyDocument())
	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("draft with an unannounced NF rejected: status=%d body=%s", response.Code, response.Body.String())
	}
	var du topology.Component
	for _, component := range h.topology.applyCalls[0].components {
		if component.Role == topology.RoleODU {
			du = component
		}
	}
	if du.ID != "du-12347" || du.Registered() || du.O1.Address != "" {
		t.Fatalf("unannounced DU was not stored identity-only: %+v", du)
	}
	for _, component := range h.topology.applyCalls[0].components {
		if component.Role != topology.RoleODU && (!component.Registered() || component.O1.HostKey != lifecycleHostKey()) {
			t.Fatalf("announced component %s was not resolved from its registration: %+v", component.ID, component)
		}
	}
	document := h.topology.document
	form.Set("action", "validate")
	form.Set("expected_revision", strconv.FormatUint(document.Revision, 10))
	h = newLifecycleHarness(t, document)
	response = h.postForm("/gnb/12347/edit", form)
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "notifyO1Registration") {
		t.Fatalf("validate with an unannounced NF: status=%d body=%s", response.Code, response.Body.String())
	}
	if h.preflight.calls != 0 || len(h.topology.applyCalls) != 0 {
		t.Fatalf("unannounced NF reached preflight/apply: %d/%d", h.preflight.calls, len(h.topology.applyCalls))
	}
}

func TestGNBProcessStartIsAllowedFromADraft(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "save-draft", 3, false)
	document := lifecycleDocumentFromForm(t, form, topology.LifecycleDraft, 3)
	h := newLifecycleHarness(t, document)
	response := h.postForm("/gnb/12347/start", lifecycleOperationForm(3))
	if response.Code != http.StatusSeeOther || h.control.createCalls != 1 {
		t.Fatalf("O2 create from a draft: status=%d create=%d body=%s", response.Code, h.control.createCalls, response.Body.String())
	}
	if h.topology.document.GNBs[0].Lifecycle != topology.LifecycleDraft || h.topology.document.GNBs[0].DesiredRunState != topology.DesiredRunning {
		t.Fatalf("draft deployment state: %+v", h.topology.document.GNBs[0])
	}
}

func TestGNBProcessStartPersistsDesiredStateBeforeCallingAgent(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 7, false)
	document := lifecycleDocumentFromForm(t, form, topology.LifecycleActive, 7)
	h := newLifecycleHarness(t, document)
	response := h.postForm("/gnb/12347/start", lifecycleOperationForm(7))
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/gnb/12347" {
		t.Fatalf("status=%d location=%q body=%s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if len(h.topology.applyCalls) != 1 || h.topology.applyCalls[0].gnb.DesiredRunState != topology.DesiredRunning {
		t.Fatalf("desired run state was not committed exactly once: %+v", h.topology.applyCalls)
	}
	if h.control.createCalls != 1 || h.control.terminate != 0 {
		t.Fatalf("agent calls start=%d stop=%d", h.control.createCalls, h.control.terminate)
	}
	if got := h.audit.events[len(h.audit.events)-1]; got.Action != "start" || got.Status != "ok" {
		t.Fatalf("unexpected process lifecycle audit: %+v", got)
	}
}

func TestGNBProcessStartFailureLeavesDurableDesiredStateForConvergence(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 2, false)
	document := lifecycleDocumentFromForm(t, form, topology.LifecycleActive, 2)
	h := newLifecycleHarness(t, document)
	h.control.err = errors.New("agent unavailable")
	response := h.postForm("/gnb/12347/start", lifecycleOperationForm(2))
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "convergence is pending") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if h.topology.document.GNBs[0].DesiredRunState != topology.DesiredRunning || h.topology.document.Revision != 3 {
		t.Fatalf("durable desired state was rolled back: %+v", h.topology.document)
	}
	if got := h.audit.events[len(h.audit.events)-1]; got.Action != "start" || got.Status != "error" || got.Error == "" {
		t.Fatalf("unexpected failed process lifecycle audit: %+v", got)
	}
}

func TestGNBProcessStartRetryDoesNotCreateAnotherTopologyRevision(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 9, false)
	document := lifecycleDocumentFromForm(t, form, topology.LifecycleActive, 9)
	document.GNBs[0].DesiredRunState = topology.DesiredRunning
	h := newLifecycleHarness(t, document)
	response := h.postForm("/gnb/12347/start", lifecycleOperationForm(9))
	if response.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(h.topology.applyCalls) != 0 || h.topology.document.Revision != 9 || h.control.createCalls != 1 {
		t.Fatalf("retry mutated topology or skipped agent: applies=%d revision=%d agent=%d",
			len(h.topology.applyCalls), h.topology.document.Revision, h.control.createCalls)
	}
}

func TestGNBProcessLifecycleRejectsStaleRevision(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "save-draft", 4, false)
	draft := lifecycleDocumentFromForm(t, form, topology.LifecycleDraft, 4)
	draft.GNBs[0].Lifecycle = topology.LifecycleActive
	h := newLifecycleHarness(t, draft)
	response := h.postForm("/gnb/12347/start", lifecycleOperationForm(3))
	if response.Code != http.StatusConflict || h.control.createCalls != 0 || len(h.topology.applyCalls) != 0 {
		t.Fatalf("stale lifecycle status=%d agent=%d applies=%d", response.Code, h.control.createCalls, len(h.topology.applyCalls))
	}
}

func TestGNBTopologyLifecycleRejectsDuplicateCreate(t *testing.T) {
	root := t.TempDir()
	hostKey := preflightHostKey(t)
	form := lifecycleValidForm(t, root, hostKey, "12347", "save-draft", 7, false)
	h := newLifecycleHarness(t, lifecycleDocumentFromForm(t, form, topology.LifecycleDraft, 7))
	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "already registered") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(h.topology.applyCalls) != 0 || h.preflight.calls != 0 {
		t.Fatalf("duplicate reached apply/preflight: %d/%d", len(h.topology.applyCalls), h.preflight.calls)
	}
}

func TestGNBTopologyLifecycleActivationSchemaFailureDoesNotCommit(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 0, false)
	form.Set("mcc", "01")
	h := newLifecycleHarness(t, topology.EmptyDocument())
	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "mcc must be exactly 3 decimal digits") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(h.topology.applyCalls) != 0 || h.preflight.calls != 0 {
		t.Fatalf("invalid candidate reached apply/preflight: %d/%d", len(h.topology.applyCalls), h.preflight.calls)
	}
}

func TestGNBTopologyLifecyclePreflightFailureDoesNotCommit(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 0, false)
	h := newLifecycleHarness(t, topology.EmptyDocument())
	h.preflight.err = errors.New("observed identity mismatch")
	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "activation preflight failed") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if h.preflight.calls != 1 || len(h.topology.applyCalls) != 0 {
		t.Fatalf("preflight/apply=%d/%d, want 1/0", h.preflight.calls, len(h.topology.applyCalls))
	}
}

func TestGNBTopologyLifecycleSuccessfulValidateCommitsActiveExactlyOnce(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 0, true)
	h := newLifecycleHarness(t, topology.EmptyDocument())
	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/gnb/12347" {
		t.Fatalf("status=%d location=%q body=%s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if h.preflight.calls != 1 || len(h.topology.applyCalls) != 1 {
		t.Fatalf("preflight/apply=%d/%d, want 1/1", h.preflight.calls, len(h.topology.applyCalls))
	}
	call := h.topology.applyCalls[0]
	if call.gnb.Lifecycle != topology.LifecycleActive || len(call.components) != 4 {
		t.Fatalf("incomplete active commit: %+v", call)
	}
	if h.preflight.gnb.Lifecycle != topology.LifecycleActive || h.preflight.gnb.ID != call.gnb.ID {
		t.Fatalf("preflight differs from commit: %+v / %+v", h.preflight.gnb, call.gnb)
	}
	if len(h.audit.events) != 1 || h.audit.events[0].Status != "ok" {
		t.Fatalf("unexpected audit: %+v", h.audit.events)
	}
}

func TestGNBTopologyLifecycleDurableCommitWithPendingRuntimeRedirectsToStatus(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "save-draft", 0, false)
	h := newLifecycleHarness(t, topology.EmptyDocument())
	h.topology.applyErr = &TopologyConvergencePendingError{Revision: 1, Err: errors.New("collector temporarily unavailable")}

	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/gnb/12347" {
		t.Fatalf("status=%d location=%q body=%s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if len(h.audit.events) != 1 || h.audit.events[0].Status != "pending" {
		t.Fatalf("pending commit audit=%+v", h.audit.events)
	}
}

func TestGNBTopologyLifecycleRejectsActiveSaveDraft(t *testing.T) {
	root := t.TempDir()
	hostKey := preflightHostKey(t)
	form := lifecycleValidForm(t, root, hostKey, "12347", "validate", 7, false)
	document := lifecycleDocumentFromForm(t, form, topology.LifecycleActive, 7)
	form.Set("action", "save-draft")
	h := newLifecycleHarness(t, document)
	response := h.postForm("/gnb/12347/edit", form)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "cannot be demoted to a draft") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(h.topology.applyCalls) != 0 || h.preflight.calls != 0 {
		t.Fatalf("demotion reached apply/preflight: %d/%d", len(h.topology.applyCalls), h.preflight.calls)
	}
}

func TestGNBTopologyLifecycleRejectsStaleRevision(t *testing.T) {
	document := topology.EmptyDocument()
	document.Revision = 8
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "save-draft", 7, false)
	h := newLifecycleHarness(t, document)
	response := h.postForm("/gnb/", form)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "topology revision changed") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(h.topology.applyCalls) != 0 || h.preflight.calls != 0 {
		t.Fatalf("stale request reached apply/preflight: %d/%d", len(h.topology.applyCalls), h.preflight.calls)
	}
}

func TestGNBTopologyLifecycleRejectsSharedRICRewrite(t *testing.T) {
	root := t.TempDir()
	hostKey := preflightHostKey(t)
	firstForm := lifecycleValidForm(t, root, hostKey, "12347", "validate", 11, true)
	first := lifecycleDocumentFromForm(t, firstForm, topology.LifecycleActive, 11)
	secondForm := lifecycleValidForm(t, root, hostKey, "23456", "validate", 11, false)
	second := lifecycleDocumentFromForm(t, secondForm, topology.LifecycleActive, 11)
	second.GNBs[0].RICComponents = []string{first.GNBs[0].RICComponents[0]}
	document := topology.Document{SchemaVersion: topology.CurrentSchemaVersion, Revision: 11, Components: append(first.Components, second.Components...), GNBs: append(first.GNBs, second.GNBs...)}
	if err := document.Validate(); err != nil {
		t.Fatalf("invalid shared-RIC fixture: %v", err)
	}
	firstForm.Set("ric_function_id", "2")
	h := newLifecycleHarness(t, document)
	response := h.postForm("/gnb/12347/edit", firstForm)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "shared by gNB 23456") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(h.topology.applyCalls) != 0 || h.preflight.calls != 0 {
		t.Fatalf("shared RIC rewrite reached apply/preflight: %d/%d", len(h.topology.applyCalls), h.preflight.calls)
	}
}

func TestGNBTopologyLifecycleDeleteRequiresExactTypedConfirmation(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 5, false)
	h := newLifecycleHarness(t, lifecycleDocumentFromForm(t, form, topology.LifecycleActive, 5))
	deleteForm := url.Values{"csrf_token": {lifecycleCSRFToken()}, "expected_revision": {"5"}, "confirm_id": {"1234"}}
	mismatch := h.postForm("/gnb/12347/delete", deleteForm)
	if mismatch.Code != http.StatusBadRequest || len(h.topology.deleteCalls) != 0 {
		t.Fatalf("mismatch status=%d calls=%d body=%s", mismatch.Code, len(h.topology.deleteCalls), mismatch.Body.String())
	}
	deleteForm.Set("confirm_id", "12347")
	response := h.postForm("/gnb/12347/delete", deleteForm)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/gnb/" {
		t.Fatalf("status=%d location=%q body=%s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if len(h.topology.deleteCalls) != 1 || h.topology.deleteCalls[0].id != "12347" || h.topology.deleteCalls[0].expected != 5 {
		t.Fatalf("unexpected delete calls: %+v", h.topology.deleteCalls)
	}
	if len(h.audit.events) != 1 || h.audit.events[0].Actor != "operator" || h.audit.events[0].Action != "delete" {
		t.Fatalf("unexpected audit: %+v", h.audit.events)
	}
}

func TestGNBTopologyLifecycleDurableDeleteWithPendingRuntimeRedirectsToList(t *testing.T) {
	root := t.TempDir()
	form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 5, false)
	h := newLifecycleHarness(t, lifecycleDocumentFromForm(t, form, topology.LifecycleActive, 5))
	h.topology.deleteErr = &TopologyConvergencePendingError{Revision: 6, Err: errors.New("collector temporarily unavailable")}

	response := h.postForm("/gnb/12347/delete", url.Values{
		"csrf_token": {lifecycleCSRFToken()}, "expected_revision": {"5"}, "confirm_id": {"12347"},
	})
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/gnb/" {
		t.Fatalf("status=%d location=%q body=%s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if len(h.audit.events) != 1 || h.audit.events[0].Status != "pending" {
		t.Fatalf("pending delete audit=%+v", h.audit.events)
	}
}

func TestGNBTopologyLifecycleDeleteBlockedByDependentDesiredState(t *testing.T) {
	tests := []struct {
		name string
		wire func(*Server, string)
	}{
		{"intent", func(server *Server, target string) {
			server.deps.Intent = &lifecycleIntentFake{rows: []intent.Meta{{Target: target}}}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 5, false)
			document := lifecycleDocumentFromForm(t, form, topology.LifecycleActive, 5)
			h := newLifecycleHarness(t, document)
			test.wire(h.server, document.GNBs[0].CUCPComponent)
			response := h.postForm("/gnb/12347/delete", url.Values{"csrf_token": {lifecycleCSRFToken()}, "expected_revision": {"5"}, "confirm_id": {"12347"}})
			if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "blocked by dependent desired state") {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if len(h.topology.deleteCalls) != 0 {
				t.Fatalf("blocker reached delete: %+v", h.topology.deleteCalls)
			}
		})
	}
}

func TestGNBTopologyLifecycleRejectsDuplicateAndUnexpectedMutationFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(url.Values)
		want   string
	}{
		{"duplicate singleton", func(values url.Values) { values["action"] = []string{"save-draft", "save-draft"} }, "must occur exactly once"},
		{"unexpected field", func(values url.Values) { values.Set("legacy_target_fallback", "enabled") }, "unexpected form field"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "save-draft", 0, false)
			test.mutate(form)
			h := newLifecycleHarness(t, topology.EmptyDocument())
			response := h.postForm("/gnb/", form)
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), test.want) {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if len(h.topology.applyCalls) != 0 {
				t.Fatalf("malformed form reached apply: %+v", h.topology.applyCalls)
			}
		})
	}
}

func TestGNBTopologyLifecycleDeleteFormIsStrict(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(url.Values)
		want   string
	}{
		{"duplicate revision", func(values url.Values) { values["expected_revision"] = []string{"5", "5"} }, "must occur exactly once"},
		{"unexpected field", func(values url.Values) { values.Set("force", "true") }, "unexpected form field"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 5, false)
			h := newLifecycleHarness(t, lifecycleDocumentFromForm(t, form, topology.LifecycleActive, 5))
			deleteForm := url.Values{"csrf_token": {lifecycleCSRFToken()}, "expected_revision": {"5"}, "confirm_id": {"12347"}}
			test.mutate(deleteForm)
			response := h.postForm("/gnb/12347/delete", deleteForm)
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), test.want) {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if len(h.topology.deleteCalls) != 0 {
				t.Fatalf("malformed delete reached store: %+v", h.topology.deleteCalls)
			}
		})
	}
}

func TestGNBTopologyLifecycleEnforcesConfiguredBodyLimits(t *testing.T) {
	t.Run("create and edit form", func(t *testing.T) {
		root := t.TempDir()
		form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "save-draft", 0, false)
		encoded := form.Encode()
		h := newLifecycleHarness(t, topology.EmptyDocument())
		h.server.cfg.TopologyFormMaxBytes = int64(len(encoded) - 1)
		response := h.postEncoded("/gnb/", encoded)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "request body too large") {
			t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
		}
		if len(h.topology.applyCalls) != 0 {
			t.Fatalf("oversize form reached apply: %+v", h.topology.applyCalls)
		}
	})
	t.Run("delete form", func(t *testing.T) {
		root := t.TempDir()
		form := lifecycleValidForm(t, root, preflightHostKey(t), "12347", "validate", 5, false)
		document := lifecycleDocumentFromForm(t, form, topology.LifecycleActive, 5)
		h := newLifecycleHarness(t, document)
		deleteForm := url.Values{"csrf_token": {lifecycleCSRFToken()}, "expected_revision": {"5"}, "confirm_id": {"12347"}}
		encoded := deleteForm.Encode()
		h.server.cfg.TopologyDeleteFormMaxBytes = int64(len(encoded) - 1)
		response := h.postEncoded("/gnb/12347/delete", encoded)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "request body too large") {
			t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
		}
		if len(h.topology.deleteCalls) != 0 {
			t.Fatalf("oversize delete reached store: %+v", h.topology.deleteCalls)
		}
	})
}

var _ TopologyDep = (*lifecycleTopologyFake)(nil)
var _ TopologyPreflightDep = (*lifecyclePreflightFake)(nil)
var _ AuditDep = (*lifecycleAuditFake)(nil)
var _ IntentDep = (*lifecycleIntentFake)(nil)
