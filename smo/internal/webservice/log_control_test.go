package webservice

import (
	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLogControlWorkspaceUsesExactOwner(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer up.Close()
	h := newLocalConfigProxyHarness(t, up.URL, topology.LifecycleDraft, 65536, time.Second, nil)
	for _, tc := range []struct {
		path     string
		status   int
		contains string
	}{
		{"/gnb/12347/components/du-1/log-control", 200, `src="/gnb/12347/components/du-1/local-config/logging/"`},
		{"/gnb/12347/components/du-1/log-storage", 200, `src="/gnb/12347/components/du-1/local-config/log-storage/"`},
		{"/gnb/12347/components/orphan-du/log-storage", 404, ""},
		{"/operations/ric/du-1/log-storage", 404, ""},
		{"/gnb/12347/components/orphan-du/log-control", 404, ""},
		{"/operations/ric/du-1/log-control", 404, ""},
		{"/operations/smo/not-configured/log-control", 503, ""},
	} {
		r := newLocalConfigProxyRequest("GET", "https://smo.test"+tc.path, nil)
		r.SetBasicAuth("operator", "secret")
		w := httptest.NewRecorder()
		h.handler.ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body.String())
		}
	}
}

func TestOwnSMOConsoleRequiresHTTPSAuthAndExactIdentity(t *testing.T) {
	h := newLocalConfigProxyHarness(t, "http://127.0.0.1:12345", topology.LifecycleDraft, 65536, time.Second, nil)
	h.server.deps.LocalConfig = &configconsole.Manager{}
	h.server.deps.LocalConfigName = "estate-smo"
	for _, tc := range []struct {
		url    string
		auth   bool
		status int
	}{
		{"https://smo.test/operations/smo/estate-smo/local-config/logging/state", false, 401},
		{"http://smo.test/operations/smo/estate-smo/local-config/logging/state", true, 403},
		{"https://smo.test/operations/smo/other/local-config/logging/state", true, 404},
		{"https://smo.test/operations/smo/estate-smo/local-config/logging/state", true, 503},
	} {
		r := newLocalConfigProxyRequest("GET", tc.url, nil)
		if tc.auth {
			r.SetBasicAuth("operator", "secret")
		}
		w := httptest.NewRecorder()
		h.handler.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s %d: %s", tc.url, w.Code, w.Body.String())
		}
	}
}
