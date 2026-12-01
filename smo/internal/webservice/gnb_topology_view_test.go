// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/cmstore"
	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

type canonicalTopologyStub struct{ document topology.Document }

func (s canonicalTopologyStub) Snapshot() topology.Document { return s.document }
func (canonicalTopologyStub) ApplyGNB(uint64, topology.GNB, []topology.Component) (topology.Document, error) {
	return topology.Document{}, errors.New("unexpected ApplyGNB")
}
func (canonicalTopologyStub) DeleteGNB(uint64, string) (topology.Document, error) {
	return topology.Document{}, errors.New("unexpected DeleteGNB")
}

type canonicalConvergenceTopologyStub struct {
	canonicalTopologyStub
	status TopologyConvergenceStatus
}

func (s canonicalConvergenceTopologyStub) ConvergenceStatus() TopologyConvergenceStatus {
	return s.status
}

type canonicalTargetsStub struct{ rows []targets.Target }

func (s canonicalTargetsStub) List() []targets.Target {
	return append([]targets.Target(nil), s.rows...)
}
func (s canonicalTargetsStub) Get(name string) (targets.Target, bool) {
	for _, row := range s.rows {
		if row.Name == name {
			return row, true
		}
	}
	return targets.Target{}, false
}

type canonicalCMStub struct{ rows map[string]cmstore.Snapshot }

func (s canonicalCMStub) Get(target string) (cmstore.Snapshot, bool) {
	row, ok := s.rows[target]
	return row, ok
}
func (s canonicalCMStub) List() []cmstore.Meta {
	out := make([]cmstore.Meta, 0, len(s.rows))
	for _, row := range s.rows {
		out = append(out, row.Meta)
	}
	return out
}

func TestCanonicalGNBViewsKeepTopologyAuthoritative(t *testing.T) {
	document := canonicalViewDocument(t)
	observed := []gnbAggregate{
		{
			GNBId: "12347", GNBIdLength: "24", PLMNs: []string{"001-01"},
			Contributors: []gnbContributor{{
				Target: "du-1", Role: "o-du", MEId: "me-du-1",
				Function: "GNBDUFunction", FunctionID: "1",
			}},
		},
		{GNBId: "99999", GNBIdLength: "24", Contributors: []gnbContributor{{Target: "rogue"}}},
	}

	views, err := buildCanonicalGNBViews(document, observed)
	if err != nil {
		t.Fatalf("build views: %v", err)
	}
	if len(views) != 2 {
		t.Fatalf("views=%d, want the two topology gNBs only: %+v", len(views), views)
	}
	active, ok := findCanonicalGNBView(views, "12347")
	if !ok {
		t.Fatal("active topology gNB missing")
	}
	if active.ObservedStatus != "partial 1/3" || active.ObservedCount != 1 {
		t.Fatalf("active observation=%q count=%d", active.ObservedStatus, active.ObservedCount)
	}
	if active.ValidationStatus != "passed" || len(active.DesiredStates) != 4 {
		t.Fatalf("active lifecycle projection incomplete: %+v", active)
	}
	draft, ok := findCanonicalGNBView(views, "23456")
	if !ok || draft.Observed != nil || draft.ObservedStatus != "not active" || draft.ValidationStatus != "not-run" {
		t.Fatalf("draft projection=%+v", draft)
	}
	if _, promoted := findCanonicalGNBView(views, "99999"); promoted {
		t.Fatal("CM-only gNB was promoted into canonical inventory")
	}
}

func TestCanonicalGNBViewsRejectIdentityMismatchAndAmbiguity(t *testing.T) {
	document := canonicalViewDocument(t)
	base := gnbContributor{
		Target: "du-1", Role: "o-du", MEId: "wrong-me",
		Function: "GNBDUFunction", FunctionID: "1",
	}
	views, err := buildCanonicalGNBViews(document, []gnbAggregate{{
		GNBId: "12347", GNBIdLength: "24", Contributors: []gnbContributor{base},
	}})
	if err != nil {
		t.Fatal(err)
	}
	active, _ := findCanonicalGNBView(views, "12347")
	if active.ObservedStatus != "identity mismatch" || active.ObservedCount != 0 {
		t.Fatalf("mismatched identity admitted: %+v", active)
	}
	status, managed := active.contributorStatus(base)
	if managed || status != "identity mismatch" {
		t.Fatalf("contributor status=%q managed=%v", status, managed)
	}

	exact := base
	exact.MEId = "me-du-1"
	views, err = buildCanonicalGNBViews(document, []gnbAggregate{{
		GNBId: "12347", GNBIdLength: "24", Contributors: []gnbContributor{exact, exact},
	}})
	if err != nil {
		t.Fatal(err)
	}
	active, _ = findCanonicalGNBView(views, "12347")
	if active.ObservedStatus != "identity mismatch" || active.ExecutionStates[2].Status != "ambiguous observation" {
		t.Fatalf("ambiguous identity admitted: %+v", active)
	}
}

func TestGNBHandlersRenderDraftWithoutCMAndDoNotExposeCMOnlyGNB(t *testing.T) {
	document := canonicalViewDocument(t)
	authenticator := newTopologyBasicAuth(t)
	server, err := New(
		Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100, ObservabilityRefreshInterval: time.Second, TopologyFormMaxBytes: 1 << 20, TopologyDeleteFormMaxBytes: 1 << 16, LocalConfigProxyMaxBodyBytes: 1 << 18, LocalConfigProxyTargetTimeout: time.Second},
		Deps{
			ServiceName: "smo", BuildSHA: "test", Auth: authenticator,
			Topology: canonicalConvergenceTopologyStub{
				canonicalTopologyStub: canonicalTopologyStub{document: document},
				status: TopologyConvergenceStatus{
					DesiredRevision: 7, ConvergedRevision: 6, Pending: true,
					LastAttemptAt: time.Date(2026, time.August, 28, 10, 30, 0, 0, time.UTC),
					LastError:     "collector rejected revision",
				},
			},
			Targets: canonicalTargetsStub{rows: []targets.Target{
				{Name: "du-1", Role: targets.RoleODU},
				{Name: "rogue", Role: targets.RoleODU},
			}},
			CM: canonicalCMStub{rows: map[string]cmstore.Snapshot{
				"du-1":  {Meta: cmstore.Meta{Target: "du-1"}, Body: canonicalDUCM("12347", "me-du-1")},
				"rogue": {Meta: cmstore.Meta{Target: "rogue"}, Body: canonicalDUCM("99999", "me-rogue")},
			}},
		},
		webTestLogger{},
	)
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/gnb/", server.handleGNBList)
	router.Get("/gnb/{id}", server.handleGNBDetail)

	index := httptest.NewRecorder()
	router.ServeHTTP(index, httptest.NewRequest(http.MethodGet, "/gnb/", nil))
	if index.Code != http.StatusOK {
		t.Fatalf("index status=%d body=%s", index.Code, index.Body.String())
	}
	indexBody := index.Body.String()
	for _, want := range []string{"gNB-ID 12347", "gNB-ID 23456", "partial 1/3", "Continue setup", "Canonical topology revision", "Runtime pending", "du-1"} {
		if !strings.Contains(indexBody, want) {
			t.Fatalf("index missing %q: %s", want, indexBody)
		}
	}
	if strings.Contains(indexBody, "gNB-ID 99999") {
		t.Fatalf("CM-only gNB was rendered: %s", indexBody)
	}

	draft := httptest.NewRecorder()
	router.ServeHTTP(draft, httptest.NewRequest(http.MethodGet, "/gnb/23456", nil))
	if draft.Code != http.StatusOK {
		t.Fatalf("draft status=%d body=%s", draft.Code, draft.Body.String())
	}
	for _, want := range []string{"gNB-ID 23456", "saved draft", "Validate and activate", "Edit topology", "Delete registration", "does not yet reference any CU, DU, or RIC component", "Runtime convergence: pending", "revision 7 is durable", "collector rejected revision"} {
		if !strings.Contains(draft.Body.String(), want) {
			t.Fatalf("draft detail missing %q: %s", want, draft.Body.String())
		}
	}

	unmanaged := httptest.NewRecorder()
	router.ServeHTTP(unmanaged, httptest.NewRequest(http.MethodGet, "/gnb/99999", nil))
	if unmanaged.Code != http.StatusNotFound {
		t.Fatalf("CM-only detail status=%d, want 404", unmanaged.Code)
	}
}

func TestGNBDetailWithoutCMShowsDesiredComponentsAndNoEditFallback(t *testing.T) {
	document := canonicalViewDocument(t)
	server, err := New(
		Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100, ObservabilityRefreshInterval: time.Second, TopologyFormMaxBytes: 1 << 20, TopologyDeleteFormMaxBytes: 1 << 16, LocalConfigProxyMaxBodyBytes: 1 << 18, LocalConfigProxyTargetTimeout: time.Second},
		Deps{ServiceName: "smo", BuildSHA: "test", Topology: canonicalTopologyStub{document: document}},
		webTestLogger{},
	)
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/gnb/{id}", server.handleGNBDetail)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/gnb/12347", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, want := range []string{"cp-1", "up-1", "du-1", "ric-1", "awaiting CM", "No current CM contributor"} {
		if !strings.Contains(body, want) {
			t.Fatalf("detail missing %q: %s", want, body)
		}
	}
	for _, forbidden := range []string{"Edit topology", "Delete registration", "Validate and activate"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("unauthenticated topology control %q was rendered", forbidden)
		}
	}
}

func canonicalViewDocument(t *testing.T) topology.Document {
	t.Helper()
	root := t.TempDir()
	hostKey := preflightHostKey(t)
	components := []topology.Component{
		canonicalViewComponent(root, hostKey, "cp-1", topology.RoleOCUCP),
		canonicalViewComponent(root, hostKey, "up-1", topology.RoleOCUUP),
		canonicalViewComponent(root, hostKey, "du-1", topology.RoleODU),
		canonicalViewComponent(root, hostKey, "ric-1", topology.RoleRIC),
	}
	return topology.Document{
		SchemaVersion: topology.CurrentSchemaVersion, Revision: 7, Components: components,
		GNBs: []topology.GNB{
			{
				ID: "12347", IDLength: 24, Label: "primary", Lifecycle: topology.LifecycleActive,
				DeploymentManagerID: "host-1", VnfdID: "test-package", DesiredRunState: topology.DesiredRunning,
				PLMNs: []topology.PLMN{{MCC: "001", MNC: "01"}}, CUCPComponent: "cp-1",
				CUUPComponents: []string{"up-1"}, DUComponents: []string{"du-1"}, RICComponents: []string{"ric-1"},
			},
			{
				ID: "23456", IDLength: 24, Label: "saved draft", Lifecycle: topology.LifecycleDraft,
				DeploymentManagerID: "host-1", VnfdID: "test-package", DesiredRunState: topology.DesiredStopped,
				PLMNs: []topology.PLMN{}, CUUPComponents: []string{}, DUComponents: []string{}, RICComponents: []string{},
			},
		},
	}
}

func canonicalViewComponent(root, hostKey, id string, role topology.Role) topology.Component {
	scope := topology.ScopeGNB
	effectiveURL := "http://127.0.0.1:9080/" + id + "/effective-config"
	effectiveInstance := id
	localOperator := topology.LocalOperatorEndpoint{
		URL:                       "http://127.0.0.1:9080/local-config/",
		MaintenanceCredentialFile: filepath.Join(root, id+".maintenance"),
	}
	if role == topology.RoleRIC {
		scope = topology.ScopeRICDomain
		effectiveURL = ""
		effectiveInstance = ""
		localOperator = topology.LocalOperatorEndpoint{}
	}
	return topology.Component{
		ID: id, Role: role,
		ExpectedFunction: topology.ManagedFunctionIdentity{ManagedElementID: "me-" + id, FunctionID: "1"},
		O1: topology.O1Endpoint{
			Address: "127.0.0.1:830", Username: "netconf", AuthMode: topology.AuthPasswordFile,
			PasswordFile: filepath.Join(root, id+".password"), HostKey: hostKey,
		},
		Observability: topology.ObservabilityEndpoint{
			Scope: scope, SnapshotURL: "http://127.0.0.1:9080/" + id + "/observability",
			EffectiveConfigURL: effectiveURL, EffectiveConfigInstance: effectiveInstance,
			AuthMode: topology.ObservabilityAuthNone,
		},
		LocalOperator: localOperator,
	}
}

func canonicalDUCM(gnbID, managedElementID string) string {
	return `<rpc-reply><data><ManagedElement><id>` + managedElementID + `</id>` +
		`<GNBDUFunction><id>1</id><attributes><gNBId>` + gnbID + `</gNBId><gNBIdLength>24</gNBIdLength></attributes>` +
		`<NRCellDU><id>cell-1</id><attributes><cellLocalId>1</cellLocalId>` +
		`<pLMNInfoList><mcc>001</mcc><mnc>01</mnc><sst>1</sst></pLMNInfoList>` +
		`</attributes></NRCellDU></GNBDUFunction></ManagedElement></data></rpc-reply>`
}

var _ TopologyDep = canonicalTopologyStub{}
var _ TopologyConvergenceDep = canonicalConvergenceTopologyStub{}
var _ TargetsDep = canonicalTargetsStub{}
var _ CMDep = canonicalCMStub{}
