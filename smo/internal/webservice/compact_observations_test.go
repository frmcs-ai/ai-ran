package webservice

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

func compactObservationHarness(t *testing.T) (*Server, http.Handler) {
	s, router, _ := componentWorkspaceHarness(t)
	stub := s.deps.Observability.(observabilityStub)
	for i := range stub.rows {
		entry := &stub.rows[i].Logs[0]
		entry.Entity = &contract.Entity{UEID: "observed-ue", RNTI: "0x1234", CellID: "0", CUUEF1APID: "22", DUUEF1APID: "23", RANUENGAPID: "24", PDUSessionID: "1", SRBID: "2", DRBID: "3"}
		entry.Association = &contract.Association{Interface: "F1-C", State: "connected", Transport: "SCTP", PeerNode: "reported-peer", AssociationID: "9", Procedure: "F1Setup", Event: "setup-complete", LocalEndpoint: "192.0.2.1:38472", RemoteEndpoint: "192.0.2.2:38472"}
	}
	s.deps.Observability = stub
	return s, router
}

func TestCompactObservationRowsServerRendered(t *testing.T) {
	s, router := compactObservationHarness(t)
	for _, component := range []string{"", "cp-1", "up-1", "du-1"} {
		w := httptest.NewRecorder()
		if component == "" {
			ctx := s.gnbOperationsContext("12347")
			ctx["gnb_id"] = "12347"
			s.render(w, "gnb_detail.html", "gnb", ctx)
		} else {
			router.ServeHTTP(w, httptest.NewRequest("GET", gnbComponentPath("12347", component), nil))
		}
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		assertCompactSectionHeadings(t, w.Body.String(), []string{"Observed UEs heading", "Interfaces heading", "KPIs heading", "Faults heading"})
		ueHeading := regexp.MustCompile(`(?s)aria-label="Observed UEs heading">(.*?)</div>`).FindStringSubmatch(w.Body.String())
		for _, note := range []string{"CU/DU bounded log window", "Structured log identities only", "not current attachment status"} {
			if len(ueHeading) != 2 || !strings.Contains(ueHeading[1], note) {
				t.Fatalf("%s UE heading lost evidence boundary: %s", component, note)
			}
		}
		for _, id := range []string{"ops-ue-body", "ops-interface-body"} {
			body := regexp.MustCompile(`(?s)<tbody id="` + id + `">(.*?)</tbody>`).FindStringSubmatch(w.Body.String())
			if len(body) != 2 || regexp.MustCompile(`<(?:div|br|p|pre)\b`).MatchString(body[1]) {
				t.Fatalf("%s/%s has stacked cells", component, id)
			}
		}
		for _, value := range []string{"UE observed-ue · RNTI 0x1234", "CU-F1 22 · DU-F1 23 · NGAP 24", "PDU 1 · SRB 2 · DRB 3", "reported-peer · 9", "F1Setup · setup-complete"} {
			if !strings.Contains(w.Body.String(), value) {
				t.Fatal("lost field", value)
			}
		}
	}
}

func assertCompactSectionHeadings(t *testing.T, body string, labels []string) {
	t.Helper()
	blocks := regexp.MustCompile(`(?s)<div class="ops-section-heading" tabindex="0" role="group" aria-label="([^"]+)">(.*?)</div>`).FindAllStringSubmatch(body, -1)
	seen := map[string]bool{}
	for _, block := range blocks {
		seen[block[1]] = true
		if regexp.MustCompile(`<(?:div|p|br|details)\b`).MatchString(block[2]) ||
			len(regexp.MustCompile(`<h[123]>`).FindAllString(block[2], -1)) != 1 {
			t.Fatalf("stacked or missing heading in %q: %s", block[1], block[2])
		}
	}
	for _, label := range labels {
		if !seen[label] {
			t.Fatalf("missing compact heading %q", label)
		}
	}
}

func TestCompactEstateAndSharedSectionHeadings(t *testing.T) {
	s, _, _ := componentWorkspaceHarness(t)
	for _, tc := range []struct {
		template string
		labels   []string
	}{
		{"operations.html", []string{"Estate Operations heading", "SMO services heading", "RIC domains heading", "gNB targets heading", "Estate KPIs heading", "Estate faults heading"}},
		{"shared_operations.html", []string{"Shared-service summary heading", "Associated gNBs heading", "Shared-service KPIs heading", "Shared-service faults heading", "Shared-service configuration heading"}},
	} {
		t.Run(tc.template, func(t *testing.T) {
			w := httptest.NewRecorder()
			s.render(w, tc.template, "operations", map[string]any{"target_name": "ric-fixture", "target_scope": "ric-domain"})
			if w.Code != http.StatusOK {
				t.Fatal(w.Code)
			}
			assertCompactSectionHeadings(t, w.Body.String(), tc.labels)
		})
	}
}

// Opt-in loopback UI fixture only; no AWS data, leases or runtime controls.
func TestCompactObservationsBrowserFixture(t *testing.T) {
	if os.Getenv("MMT_COMPACT_OBSERVATIONS_BROWSER_FIXTURE") != "1" {
		t.Skip("opt-in browser fixture")
	}
	_, router := compactObservationHarness(t)
	done := make(chan struct{}, 1)
	server := &http.Server{Addr: "127.0.0.1:17096", ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stop" && r.Method == "POST" {
			done <- struct{}{}
			return
		}
		router.ServeHTTP(w, r)
	})}
	t.Cleanup(func() { server.Close() })
	errors := make(chan error, 1)
	go func() { errors <- server.ListenAndServe() }()
	select {
	case <-done:
	case err := <-errors:
		t.Fatal(err)
	case <-time.After(8 * time.Minute):
		t.Fatal("browser fixture timed out")
	}
}
