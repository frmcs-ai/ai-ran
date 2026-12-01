// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package configconsole

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

type testConfig struct {
	LogLevel string        `yaml:"log_level"`
	Timer    time.Duration `yaml:"timer"`
	Password string        `yaml:"password"`
}

func strictTestValidator(raw []byte) error {
	var cfg testConfig
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return err
	}
	if cfg.LogLevel != "INFO" && cfg.LogLevel != "DEBUG" {
		return &validationError{"log_level must be INFO or DEBUG"}
	}
	if cfg.Timer <= 0 {
		return &validationError{"timer must be positive"}
	}
	return nil
}

type validationError struct{ message string }

func (e *validationError) Error() string { return e.message }

func newTestManager(t *testing.T, effective testConfig) (*Manager, string, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "component.yaml")
	credentialPath := filepath.Join(dir, "maintenance.token")
	if err := os.WriteFile(configPath, []byte("log_level: INFO\ntimer: 5s\npassword: must-not-leak\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	credential := strings.Repeat("c", 32)
	if err := os.WriteFile(credentialPath, []byte(credential), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 28, 1, 2, 3, 0, time.UTC)
	m, err := New(Options{
		Policy: Policy{
			Enabled: true, Authority: AuthoritySMO,
			HistoryDir:                    filepath.Join(dir, "history"),
			MaintenanceCredentialFile:     credentialPath,
			MaintenanceCredentialMinBytes: 32,
			LeaseMaxDuration:              time.Hour,
			HistoryRecords:                50,
			PrincipalMaxBytes:             128,
			ReasonMaxBytes:                1024,
			Parameters: []Parameter{
				{Path: "log_level", Label: "Log level", Group: "Logging", Description: "Process threshold", Activation: ActivationRestart, Governance: GovernanceLocal, Reference: "local deployment policy"},
				{Path: "timer", Label: "Timer", Group: "Runtime", Description: "Test duration", Activation: ActivationRestart, Governance: GovernanceLocal, Reference: "local deployment policy"},
			},
		}, ConfigPath: configPath, Instance: "test-cu", Role: "o-cu-cp",
		Effective: effective, Validator: strictTestValidator, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return m, credential, &now
}

func TestManagerLeaseDraftCommitRestartAndHistory(t *testing.T) {
	effective := testConfig{LogLevel: "INFO", Timer: 5 * time.Second, Password: "must-not-leak"}
	m, credential, now := newTestManager(t, effective)
	initial := m.Snapshot("")
	if initial.RestartRequired || initial.Revision != 0 {
		t.Fatalf("unexpected initial status: %+v", initial)
	}
	for _, field := range initial.Fields {
		if field.Path == "password" && strings.Contains(field.EffectiveJSON, "must-not-leak") {
			t.Fatalf("secret leaked in snapshot: %+v", field)
		}
	}
	if _, err := m.Acquire("wrong", "alice", "test", 15*time.Minute); err == nil {
		t.Fatal("wrong credential acquired lease")
	}
	grant, err := m.Acquire(credential, "alice", "controlled test", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(credential, "bob", "second writer", 15*time.Minute); err == nil {
		t.Fatal("second concurrent lease accepted")
	}
	if err := m.Stage(grant.Token, grant.CSRF, 0, "password", `"changed"`); err == nil {
		t.Fatal("unregistered secret path accepted")
	}
	if err := m.Stage(grant.Token, grant.CSRF, 0, "timer", `"0s"`); err != nil {
		t.Fatalf("invalid intermediate draft must remain stageable: %v", err)
	}
	invalidDraft := m.Snapshot(grant.Token)
	if !strings.Contains(invalidDraft.DraftValidationError, "positive") {
		t.Fatalf("draft validation error not exposed: %+v", invalidDraft)
	}
	if _, err := m.Commit(grant.Token, grant.CSRF, 0); err == nil || !strings.Contains(err.Error(), "positive") {
		t.Fatalf("invalid complete draft committed: %v", err)
	}
	if err := m.Stage(grant.Token, grant.CSRF, 0, "timer", `"5s"`); err != nil {
		t.Fatal(err)
	}
	if err := m.Stage(grant.Token, grant.CSRF, 0, "log_level", `"DEBUG"`); err != nil {
		t.Fatal(err)
	}
	draft := m.Snapshot(grant.Token)
	if draft.Lease == nil {
		t.Fatal("lease owner cannot see its draft")
	}
	var staged bool
	for _, field := range draft.Fields {
		if field.Path == "log_level" {
			staged = field.DraftChanged && field.DraftJSON == `"DEBUG"`
		}
	}
	if !staged {
		t.Fatalf("draft change not visible: %+v", draft.Fields)
	}
	record, err := m.Commit(grant.Token, grant.CSRF, 0)
	if err != nil {
		t.Fatal(err)
	}
	if record.Revision != 1 || record.Status != "committed" || len(record.Changes) != 1 {
		t.Fatalf("unexpected record: %+v", record)
	}
	if err := m.Stage(grant.Token, grant.CSRF, 0, "log_level", `"INFO"`); err == nil || !strings.Contains(err.Error(), "revision changed") {
		t.Fatalf("stale revision accepted: %v", err)
	}
	after := m.Snapshot(grant.Token)
	if !after.RestartRequired || after.Revision != 1 || len(after.History) != 1 {
		t.Fatalf("commit status incomplete: %+v", after)
	}
	raw, err := os.ReadFile(m.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "log_level: DEBUG") || !strings.Contains(string(raw), "password: must-not-leak") {
		t.Fatalf("unexpected desired file: %s", raw)
	}

	*now = now.Add(time.Minute)
	restarted := testConfig{LogLevel: "DEBUG", Timer: 5 * time.Second, Password: "must-not-leak"}
	m2, err := New(Options{
		Policy: m.policy, ConfigPath: m.configPath, Instance: m.instance, Role: m.role,
		Effective: restarted, Validator: strictTestValidator, Now: func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	status := m2.Snapshot("")
	if status.RestartRequired || status.Revision != 1 || len(status.History) != 1 {
		t.Fatalf("restart reconciliation failed: %+v", status)
	}
}

func TestHTTPLeaseUsesSecureSessionAndCSRF(t *testing.T) {
	m, credential, _ := newTestManager(t, testConfig{LogLevel: "INFO", Timer: 5 * time.Second, Password: "hidden"})
	server := httptest.NewServer(http.StripPrefix("/local-config", m.Handler()))
	defer server.Close()

	form := url.Values{"operator": {"alice"}, "duration": {"15m"}, "reason": {"maintenance"}, "credential": {credential}}
	req, err := http.NewRequest(http.MethodPost, server.URL+"/local-config/lease", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("lease status=%d", resp.StatusCode)
	}
	cookies := resp.Cookies()
	if len(cookies) != 2 {
		t.Fatalf("cookies=%d, want lease+csrf", len(cookies))
	}
	var leaseCookie, csrfCookie *http.Cookie
	for _, cookie := range cookies {
		switch cookie.Name {
		case leaseCookieName:
			leaseCookie = cookie
		case csrfCookieName:
			csrfCookie = cookie
		}
	}
	if leaseCookie == nil || !leaseCookie.HttpOnly || leaseCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("lease cookie posture: %+v", leaseCookie)
	}
	if leaseCookie.Path != "" {
		t.Fatalf("lease cookie must use the browser-derived mount path, got %q", leaseCookie.Path)
	}
	if csrfCookie == nil || csrfCookie.HttpOnly || csrfCookie.Value == "" {
		t.Fatalf("csrf cookie posture: %+v", csrfCookie)
	}
	badStage := url.Values{"revision": {"0"}, "path": {"log_level"}, "value": {`"DEBUG"`}}
	req, _ = http.NewRequest(http.MethodPost, server.URL+"/local-config/draft", strings.NewReader(badStage.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(leaseCookie)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing csrf status=%d, want 400", resp.StatusCode)
	}
}

func TestHTTPConsoleUsesMountRelativeURLsAndSecureForwardedCookies(t *testing.T) {
	m, credential, _ := newTestManager(t, testConfig{LogLevel: "INFO", Timer: 5 * time.Second, Password: "hidden"})
	view := httptest.NewRecorder()
	m.Handler().ServeHTTP(view, httptest.NewRequest(http.MethodGet, "http://component/", nil))
	body := view.Body.String()
	if !strings.Contains(body, "action=\"lease\"") {
		t.Fatal("console is missing mount-relative lease action")
	}
	if strings.Contains(body, "action=\"/local-config/") {
		t.Fatal("console contains an absolute local-config form action")
	}

	form := url.Values{"operator": {"alice"}, "duration": {"15m"}, "reason": {"maintenance"}, "credential": {credential}}
	req := httptest.NewRequest(http.MethodPost, "http://component/lease", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-Proto", "https")
	response := httptest.NewRecorder()
	m.Handler().ServeHTTP(response, req)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "./" {
		t.Fatalf("lease response status=%d location=%q", response.Code, response.Header().Get("Location"))
	}
	for _, cookie := range response.Result().Cookies() {
		if !cookie.Secure || cookie.Path != "" {
			t.Fatalf("forwarded cookie must be Secure and mount-relative: %+v", cookie)
		}
	}
	leasedRequest := httptest.NewRequest(http.MethodGet, "http://component/", nil)
	for _, cookie := range response.Result().Cookies() {
		leasedRequest.AddCookie(cookie)
	}
	leasedView := httptest.NewRecorder()
	m.Handler().ServeHTTP(leasedView, leasedRequest)
	for _, action := range []string{"action=\"commit\"", "action=\"discard\"", "action=\"release\"", "action=\"draft\""} {
		if !strings.Contains(leasedView.Body.String(), action) {
			t.Fatalf("leased console is missing mount-relative %s", action)
		}
	}
}

func TestFlattenWithParametersIncludesEditableMapContainer(t *testing.T) {
	tree := map[string]any{"log_module_levels": map[string]any{"f1ap": "DEBUG", "ngap": "INFO"}}
	parameters := map[string]Parameter{"log_module_levels": {Path: "log_module_levels"}}
	flat := flattenWithParameters(tree, parameters)
	if flat["log_module_levels"] != `{"f1ap":"DEBUG","ngap":"INFO"}` {
		t.Fatalf("editable map container missing: %v", flat)
	}
	if flat["log_module_levels.f1ap"] != `"DEBUG"` {
		t.Fatalf("map leaf view missing: %v", flat)
	}
}

func TestAuthorizedOperationsRequiresLeaseCookieAndCSRFHeader(t *testing.T) {
	m, credential, _ := newTestManager(t, testConfig{LogLevel: "INFO", Timer: 5 * time.Second, Password: "hidden"})
	grant, err := m.Acquire(credential, "alice", "one UE diagnostics", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	handler := m.AuthorizedOperations(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))

	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, httptest.NewRequest(http.MethodPost, "http://component/capture/start", strings.NewReader("run_id=one-ue")))
	if denied.Code != http.StatusForbidden || called {
		t.Fatalf("operation without lease proof status=%d called=%v", denied.Code, called)
	}

	request := httptest.NewRequest(http.MethodPost, "http://component/capture/start", strings.NewReader("run_id=one-ue"))
	request.AddCookie(&http.Cookie{Name: leaseCookieName, Value: grant.Token})
	request.Header.Set("X-CSRF-Token", grant.CSRF)
	allowed := httptest.NewRecorder()
	handler.ServeHTTP(allowed, request)
	if allowed.Code != http.StatusNoContent || !called {
		t.Fatalf("authorized operation status=%d called=%v", allowed.Code, called)
	}
}
