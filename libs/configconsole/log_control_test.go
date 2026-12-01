package configconsole

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/logger"
	"gopkg.in/yaml.v3"
)

type loggingTestConfig struct {
	Level     string            `yaml:"log_level"`
	Modules   map[string]string `yaml:"log_module_levels"`
	CModules  map[string]string `yaml:"c_log_module_levels"`
	Unrelated string            `yaml:"radio_identity"`
}

func newLoggingManager(t *testing.T) (*Manager, LeaseGrant, *logger.Runtime) {
	t.Helper()
	dir := t.TempDir()
	cfg := loggingTestConfig{"INFO", map[string]string{"rrc": "INFO"}, map[string]string{"mac": "INFO"}, "must-not-change"}
	raw, _ := yaml.Marshal(cfg)
	source := filepath.Join(dir, "startup.yaml")
	credPath := filepath.Join(dir, "credential")
	cred := strings.Repeat("c", 32)
	if err := os.WriteFile(source, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credPath, []byte(cred), 0o600); err != nil {
		t.Fatal(err)
	}
	parameters := []Parameter{}
	for _, path := range []string{"log_level", "log_module_levels", "c_log_module_levels", "radio_identity"} {
		parameters = append(parameters, Parameter{Path: path, Label: path, Group: "Test", Description: "Test policy", Activation: ActivationRestart, Governance: GovernanceLocal, Reference: "docs/live-log-control.md"})
	}
	decode := func(raw []byte) (loggingTestConfig, error) {
		var c loggingTestConfig
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		err := dec.Decode(&c)
		return c, err
	}
	m, err := New(Options{Policy: Policy{Enabled: true, Authority: AuthoritySMO, HistoryDir: filepath.Join(dir, "history"), MaintenanceCredentialFile: credPath, MaintenanceCredentialMinBytes: 32, LeaseMaxDuration: time.Hour, HistoryRecords: 50, PrincipalMaxBytes: 128, ReasonMaxBytes: 1024, Parameters: parameters, LogControl: &LogControlPolicy{RefreshInterval: time.Second, MaxOverrideDuration: time.Minute, MaxRequestBytes: 4096, AuditRecords: 8, FilePageMaxEntries: 200}}, ConfigPath: source, Instance: "du-1", Role: "o-du", Effective: cfg, Validator: func(raw []byte) error {
		c, err := decode(raw)
		if err != nil {
			return err
		}
		_, err = logger.NewRuntime(logger.Policy{Level: c.Level, Modules: c.Modules}, nil, nil)
		return err
	}, Canonicalize: func(raw []byte) (any, error) { return decode(raw) }})
	if err != nil {
		t.Fatal(err)
	}
	l := logger.New(logger.Config{Service: "test", Level: cfg.Level, ModuleLevels: cfg.Modules, Format: "json", Out: io.Discard})
	_ = logger.Module(l, "rrc.fsm")
	_ = logger.Module(l, "rrc.ccch")
	_ = logger.Module(l, "rrc.dcch")
	_ = logger.Module(l, "ngap.setup")
	native, err := logger.NewRuntime(logger.Policy{Level: cfg.Level, Modules: cfg.CModules}, []string{"mac", "rlc"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err = m.AttachLogControl(ctx, GoLogEngine(l), LogEngine{Name: "c", LevelPath: "log_level", ModulesPath: "c_log_module_levels", Runtime: native}); err != nil {
		t.Fatal(err)
	}
	grant, err := m.Acquire(cred, "operator", "test investigation", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return m, grant, logger.RuntimeOf(l)
}

func loggingRequest(t *testing.T, m *Manager, mode string) LogChangeRequest {
	t.Helper()
	s, err := m.LogSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	engines := map[string]logger.Policy{}
	for _, e := range s.Engines {
		engines[e.Name] = e.Effective
	}
	return LogChangeRequest{Process: s.Process, Revision: s.Revision, ConfigRevision: s.ConfigRevision, Mode: mode, Duration: "30s", Reason: "test log control", Engines: engines}
}

func TestLoggingTemporaryExpiryAndAudit(t *testing.T) {
	m, g, r := newLoggingManager(t)
	before, _ := os.ReadFile(m.configPath)
	req := loggingRequest(t, m, "temporary")
	req.Duration = "40ms"
	req.Engines["go"] = logger.Policy{Level: "INFO", Modules: map[string]string{"rrc": "DEBUG"}}
	if err := m.ApplyLogging(g.Token, g.CSRF, req); err != nil {
		t.Fatal(err)
	}
	if r.Policy().Modules["rrc"] != "DEBUG" {
		t.Fatal("not applied")
	}
	if err := m.Release(g.Token, g.CSRF); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		s, err := m.LogSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		if s.Revision == 2 {
			if !s.ExpiresAt.IsZero() || r.Policy().Modules["rrc"] != "INFO" {
				t.Fatalf("bad expiry %+v", s)
			}
			if len(s.Audit) != 2 || s.Audit[0].Status != "expired" {
				t.Fatalf("bad audit %+v", s.Audit)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expiry requires neither browser nor lease")
		}
		time.Sleep(time.Millisecond * 5)
	}
	after, _ := os.ReadFile(m.configPath)
	if !bytes.Equal(before, after) {
		t.Fatal("temporary changed startup file")
	}
}

func TestLoggingPersistRestoreAndRestart(t *testing.T) {
	m, g, r := newLoggingManager(t)
	req := loggingRequest(t, m, "persist")
	req.Engines["go"] = logger.Policy{Level: "INFO", Modules: map[string]string{"rrc": "DEBUG"}}
	if err := m.ApplyLogging(g.Token, g.CSRF, req); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(m.configPath)
	var cfg loggingTestConfig
	_ = yaml.Unmarshal(raw, &cfg)
	if cfg.Unrelated != "must-not-change" || cfg.Modules["rrc"] != "DEBUG" {
		t.Fatal(string(raw))
	}
	if s := m.Snapshot(g.Token); s.RestartRequired {
		t.Fatalf("live policy falsely requires restart: %+v", s)
	}
	req = loggingRequest(t, m, "temporary")
	req.Engines["go"] = logger.Policy{Level: "INFO", Modules: map[string]string{"rrc": "OFF"}}
	if err := m.ApplyLogging(g.Token, g.CSRF, req); err != nil {
		t.Fatal(err)
	}
	req = loggingRequest(t, m, "restore")
	if err := m.ApplyLogging(g.Token, g.CSRF, req); err != nil {
		t.Fatal(err)
	}
	if r.Policy().Modules["rrc"] != "DEBUG" {
		t.Fatal("restore did not use newly persisted policy")
	}
	fresh, err := logger.NewRuntime(logger.Policy{Level: cfg.Level, Modules: cfg.Modules}, nil, nil)
	if err != nil || fresh.Policy().Modules["rrc"] != "DEBUG" {
		t.Fatal("restart policy lost", err)
	}
}

func TestLoggingRejectsInvalidStaleAndUnauthorized(t *testing.T) {
	for _, variant := range []string{"csrf", "token", "process", "revision", "config_revision", "module", "level", "duration", "incomplete", "shared-level", "reason", "disk-conflict", "draft-conflict"} {
		t.Run(variant, func(t *testing.T) {
			m, g, r := newLoggingManager(t)
			req := loggingRequest(t, m, "temporary")
			token, csrf := g.Token, g.CSRF
			switch variant {
			case "csrf":
				csrf = ""
			case "token":
				token = "wrong"
			case "process":
				req.Process = "old"
			case "revision":
				req.Revision++
			case "config_revision":
				req.ConfigRevision++
			case "module":
				req.Engines["go"].Modules["imaginary"] = "DEBUG"
			case "level":
				req.Engines["go"].Modules["rrc"] = "TRACE"
			case "duration":
				req.Duration = "2h"
			case "incomplete":
				delete(req.Engines, "c")
			case "shared-level":
				req.Engines["c"] = logger.Policy{Level: "OFF"}
			case "reason":
				req.Reason = ""
			case "disk-conflict":
				raw, _ := os.ReadFile(m.configPath)
				_ = os.WriteFile(m.configPath, bytes.ReplaceAll(raw, []byte("must-not-change"), []byte("external-edit")), 0o600)
			case "draft-conflict":
				req.Mode = "persist"
				if err := m.Stage(token, csrf, 0, "radio_identity", `"pending"`); err != nil {
					t.Fatal(err)
				}
			}
			if err := m.ApplyLogging(token, csrf, req); err == nil {
				t.Fatal("invalid change accepted")
			}
			if r.Policy().Modules["rrc"] != "INFO" {
				t.Fatal("rejected operation changed source")
			}
		})
	}
}

func TestLoggingAuditFailureAndConfigurationEditorIsolation(t *testing.T) {
	m, g, r := newLoggingManager(t)
	if err := m.Stage(g.Token, g.CSRF, 0, "log_level", `"DEBUG"`); err == nil {
		t.Fatal("startup editor bypassed live policy authority")
	}
	if err := os.Remove(m.logging.auditDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.logging.auditDir, []byte("unwritable audit directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := LogChangeRequest{Process: m.logging.process, Revision: 0, ConfigRevision: 0, Mode: "temporary", Duration: "10s", Reason: "audit test", Engines: map[string]logger.Policy{"go": {Level: "INFO", Modules: map[string]string{"rrc": "DEBUG"}}, "c": {Level: "INFO", Modules: map[string]string{"mac": "INFO"}}}}
	if err := m.ApplyLogging(g.Token, g.CSRF, req); err == nil {
		t.Fatal("unrecorded change accepted")
	}
	if r.Policy().Modules["rrc"] != "INFO" {
		t.Fatal("audit failure changed policy")
	}
}

func TestLoggingNativeFailureRollsBackGo(t *testing.T) {
	m, g, r := newLoggingManager(t)
	native, err := logger.NewRuntime(logger.Policy{Level: "INFO", Modules: map[string]string{"mac": "INFO"}}, nil, func(p logger.Policy) error {
		if p.Modules["mac"] == "DEBUG" {
			return errors.New("native rejection")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m.logging.engines[1].Runtime = native
	req := loggingRequest(t, m, "temporary")
	req.Engines["go"].Modules["rrc"] = "DEBUG"
	req.Engines["c"].Modules["mac"] = "DEBUG"
	if err := m.ApplyLogging(g.Token, g.CSRF, req); err == nil {
		t.Fatal("native failure acknowledged")
	}
	if r.Policy().Modules["rrc"] != "INFO" {
		t.Fatal("Go policy not rolled back")
	}
}

func TestLoggingHTTPMutationProtectionAndLimits(t *testing.T) {
	m, g, _ := newLoggingManager(t)
	handler := m.Handler()
	req := loggingRequest(t, m, "temporary")
	raw, _ := json.Marshal(req)
	for _, variant := range []string{"get", "anonymous", "csrf", "oversized", "trailing", "unknown-field", "valid"} {
		t.Run(variant, func(t *testing.T) {
			method := "POST"
			body := raw
			if variant == "get" {
				method = "GET"
			}
			if variant == "oversized" {
				body = bytes.Repeat([]byte(" "), 5000)
			}
			if variant == "trailing" {
				body = append(append([]byte{}, raw...), []byte(" {}")...)
			}
			if variant == "unknown-field" {
				body = []byte(`{"unexpected":true}`)
			}
			r := httptest.NewRequest(method, "/logging/apply", bytes.NewReader(body))
			if variant != "anonymous" {
				r.AddCookie(&http.Cookie{Name: leaseCookieName, Value: g.Token})
			}
			if variant != "csrf" {
				r.Header.Set("X-CSRF-Token", g.CSRF)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if variant == "valid" {
				if w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
			} else if w.Code < 400 {
				t.Fatal("invalid request accepted", w.Code)
			}
		})
	}
}

func TestLoggingBrowserFixture(t *testing.T) {
	if os.Getenv("MMT_LOGGING_BROWSER_FIXTURE") != "1" {
		t.Skip("explicit opt-in synthetic browser fixture")
	}
	m, g, _ := newLoggingManager(t)
	mux := http.NewServeMux()
	mux.Handle("/local-config/", http.StripPrefix("/local-config", m.Handler()))
	done := make(chan struct{})
	mux.HandleFunc("/fixture-login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: leaseCookieName, Value: g.Token, Path: "/local-config/", HttpOnly: true})
		http.SetCookie(w, &http.Cookie{Name: csrfCookieName, Value: g.CSRF, Path: "/local-config/"})
		http.Redirect(w, r, "/local-config/logging/", 303)
	})
	mux.HandleFunc("/fixture-stop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.Error(w, "POST required", 405)
			return
		}
		close(done)
	})
	server := &http.Server{Addr: "127.0.0.1:17094", Handler: mux, ReadHeaderTimeout: time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { _ = server.Close() })
	t.Log("Synthetic log control fixture: http://127.0.0.1:17094/fixture-login")
	select {
	case <-done:
	case <-time.After(9 * time.Minute):
		t.Fatal("browser fixture timeout")
	}
}
