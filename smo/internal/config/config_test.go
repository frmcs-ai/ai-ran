// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "smo.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireReferenceRadioCatalog(t *testing.T, cfg Config) {
	t.Helper()
	band, err := cfg.Dashboard.RadioCatalog.ResolveDLARFCN(640572)
	if err != nil || band.Name != "n78" || band.Duplex != "TDD" {
		t.Fatalf("reference DL NR-ARFCN resolved to (%q, %q, %v), want (n78, TDD, nil)",
			band.Name, band.Duplex, err)
	}
	for _, scs := range cfg.Dashboard.RadioCatalog.FR1.SSBSubcarrierSpacingsKHz {
		if scs == 60 {
			t.Fatal("workspace-local NRCellDU YANG excludes 60 kHz for ssbSubCarrierSpacing")
		}
	}
}

func TestLoadFileRejectsUnknownField(t *testing.T) {
	path := writeConfig(t, "smo_id: test\nunknown_runtime_knob: 1\n")
	_, err := LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "field unknown_runtime_knob not found") {
		t.Fatalf("unknown field was not rejected: %v", err)
	}
}

func TestLoadFileRejectsMultipleDocuments(t *testing.T) {
	path := writeConfig(t, "smo_id: first\n---\nsmo_id: second\n")
	_, err := LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "multiple YAML documents") {
		t.Fatalf("multiple documents were not rejected: %v", err)
	}
}

func TestResolvePathRequiresExplicitPathAndCLIWins(t *testing.T) {
	if _, err := ResolvePath(nil, ""); err == nil {
		t.Fatal("missing mandatory path was accepted")
	}
	got, err := ResolvePath([]string{"--config", "cli.yaml"}, "env.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got != "cli.yaml" {
		t.Fatalf("ResolvePath = %q, want cli.yaml", got)
	}
}

func TestYAMLEnvCLIOverridePrecedence(t *testing.T) {
	path := writeConfig(t, "smo_id: from-yaml\nlog_level: INFO\n")
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SMO_ID", "from-env")
	t.Setenv("SMO_LOG_LEVEL", "WARN")
	if err := cfg.ApplyEnv(); err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	cfg.ApplyFlags(fs)
	if err := fs.Parse([]string{"--smo-id", "from-cli", "--log-level", "ERROR"}); err != nil {
		t.Fatal(err)
	}
	if cfg.SMOID != "from-cli" || cfg.LogLevel != "ERROR" {
		t.Fatalf("effective config = id %q level %q", cfg.SMOID, cfg.LogLevel)
	}
}

func TestApplyEnvRejectsMalformedScalar(t *testing.T) {
	t.Setenv("SMO_O1_ENABLE", "sometimes")
	var cfg Config
	if err := cfg.ApplyEnv(); err == nil || !strings.Contains(err.Error(), "SMO_O1_ENABLE") {
		t.Fatalf("malformed bool was not rejected: %v", err)
	}
}

func TestApplyEnvMapsExplicitDashboardBasicAuth(t *testing.T) {
	t.Setenv("SMO_DASHBOARD_AUTH_MODE", "basic")
	t.Setenv("SMO_DASHBOARD_AUTH_USERS_FILE", "/var/lib/gnb/smo/dashboard.users")
	t.Setenv("SMO_DASHBOARD_AUTH_REALM", "operator-selected realm")
	var cfg Config
	if err := cfg.ApplyEnv(); err != nil {
		t.Fatal(err)
	}
	if cfg.Dashboard.Auth.Mode != "basic" ||
		cfg.Dashboard.Auth.UsersFile != "/var/lib/gnb/smo/dashboard.users" ||
		cfg.Dashboard.Auth.Realm != "operator-selected realm" {
		t.Fatalf("dashboard auth environment was not mapped exactly: %+v", cfg.Dashboard.Auth)
	}
}

func TestApplyEnvMapsDashboardTLSAndA1CallbackPolicy(t *testing.T) {
	t.Setenv("SMO_DASHBOARD_TLS_CERT_FILE", "/var/lib/gnb/smo/dashboard.crt")
	t.Setenv("SMO_DASHBOARD_TLS_KEY_FILE", "/var/lib/gnb/smo/dashboard.key")
	t.Setenv("SMO_DASHBOARD_LOCAL_CONFIG_PROXY_MAX_BODY_BYTES", "131072")
	t.Setenv("SMO_DASHBOARD_LOCAL_CONFIG_PROXY_TARGET_TIMEOUT", "7s")
	t.Setenv("SMO_A1_STATUS_CALLBACK_LISTENER_MODE", "dedicated-loopback")
	t.Setenv("SMO_A1_STATUS_CALLBACK_LISTEN_ADDR", "127.0.0.1:7091")
	t.Setenv("SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE", "/var/lib/gnb/smo/a1-callback.token")
	t.Setenv("SMO_A1_STATUS_CALLBACK_MAX_BODY_BYTES", "65536")
	t.Setenv("SMO_A1_STATUS_CALLBACK_READ_HEADER_TIMEOUT", "5s")
	t.Setenv("SMO_A1_STATUS_CALLBACK_READ_TIMEOUT", "10s")
	t.Setenv("SMO_A1_STATUS_CALLBACK_WRITE_TIMEOUT", "10s")
	t.Setenv("SMO_A1_STATUS_CALLBACK_SHUTDOWN_TIMEOUT", "5s")
	var cfg Config
	if err := cfg.ApplyEnv(); err != nil {
		t.Fatal(err)
	}
	if cfg.Dashboard.TLSCertFile != "/var/lib/gnb/smo/dashboard.crt" ||
		cfg.Dashboard.TLSKeyFile != "/var/lib/gnb/smo/dashboard.key" ||
		cfg.Dashboard.LocalConfigProxyMaxBodyBytes != 131072 ||
		cfg.Dashboard.LocalConfigProxyTargetTimeout != 7*time.Second ||
		cfg.A1.StatusCallbackListenerMode != "dedicated-loopback" ||
		cfg.A1.StatusCallbackListenAddr != "127.0.0.1:7091" ||
		cfg.A1.StatusCallbackBearerTokenFile != "/var/lib/gnb/smo/a1-callback.token" ||
		cfg.A1.StatusCallbackMaxBodyBytes != 65536 ||
		cfg.A1.StatusCallbackReadHeaderTimeout != 5*time.Second ||
		cfg.A1.StatusCallbackReadTimeout != 10*time.Second ||
		cfg.A1.StatusCallbackWriteTimeout != 10*time.Second ||
		cfg.A1.StatusCallbackShutdownTimeout != 5*time.Second {
		t.Fatalf("TLS/A1 callback environment was not mapped exactly: dashboard=%+v a1=%+v", cfg.Dashboard, cfg.A1)
	}
}

func TestValidateRuntimeRejectsMissingLocalConfigProxyPolicy(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "smo.yaml")
	for _, test := range []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"body limit", func(cfg *Config) { cfg.Dashboard.LocalConfigProxyMaxBodyBytes = 0 }, "local_config_proxy_max_body_bytes"},
		{"target timeout", func(cfg *Config) { cfg.Dashboard.LocalConfigProxyTargetTimeout = 0 }, "local_config_proxy_target_timeout"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := LoadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			test.mutate(&cfg)
			err = cfg.ValidateRuntime()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ValidateRuntime error=%v, want %q", err, test.want)
			}
		})
	}
}

func TestValidateRuntimeRejectsUnsafeA1CallbackModes(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "smo.yaml")
	load := func(t *testing.T) Config {
		t.Helper()
		cfg, err := LoadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"implicit mode", func(cfg *Config) { cfg.A1.StatusCallbackListenerMode = "" }, "status_callback_listener_mode"},
		{"reused outbound bearer", func(cfg *Config) {
			cfg.A1.StatusCallbackBearerTokenFile = cfg.A1.BearerTokenFile
		}, "must differ from a1.bearer_token_file"},
		{"dashboard auth enabled", func(cfg *Config) { cfg.Dashboard.Auth.Mode = "basic" }, "requires dashboard.auth.mode none"},
		{"dedicated wildcard", func(cfg *Config) {
			cfg.A1.StatusCallbackListenerMode = "dedicated-loopback"
			cfg.A1.StatusCallbackListenAddr = "0.0.0.0:7091"
			cfg.A1.StatusCallbackURL = "http://0.0.0.0:7091/a1/status"
			setDedicatedCallbackTimeouts(cfg)
		}, "numeric loopback"},
		{"dedicated private address", func(cfg *Config) {
			cfg.A1.StatusCallbackListenerMode = "dedicated-loopback"
			cfg.A1.StatusCallbackListenAddr = "172.31.23.207:7091"
			cfg.A1.StatusCallbackURL = "http://172.31.23.207:7091/a1/status"
			setDedicatedCallbackTimeouts(cfg)
		}, "numeric loopback"},
		{"dedicated URL mismatch", func(cfg *Config) {
			cfg.A1.StatusCallbackListenerMode = "dedicated-loopback"
			cfg.A1.StatusCallbackListenAddr = "127.0.0.1:7091"
			cfg.A1.StatusCallbackURL = "http://127.0.0.1:7090/a1/status"
			setDedicatedCallbackTimeouts(cfg)
		}, "requires exactly"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := load(t)
			tt.mutate(&cfg)
			err := cfg.ValidateRuntime()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ValidateRuntime error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestValidateRuntimeAcceptsExactDedicatedLoopbackCallback(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "smo.yaml")
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.A1.StatusCallbackListenerMode = "dedicated-loopback"
	cfg.A1.StatusCallbackListenAddr = "127.0.0.1:7091"
	cfg.A1.StatusCallbackURL = "http://127.0.0.1:7091/a1/status"
	setDedicatedCallbackTimeouts(&cfg)
	if err := cfg.ValidateRuntime(); err != nil {
		t.Fatalf("exact dedicated callback rejected: %v", err)
	}
}

func TestValidateRuntimeRejectsPartialDashboardTLS(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "smo.yaml")
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Dashboard.TLSCertFile = "/var/lib/gnb/smo/dashboard.crt"
	cfg.Dashboard.TLSKeyFile = ""
	err = cfg.ValidateRuntime()
	if err == nil || !strings.Contains(err.Error(), "dashboard.tls") {
		t.Fatalf("partial dashboard TLS was not rejected: %v", err)
	}
}

func setDedicatedCallbackTimeouts(cfg *Config) {
	cfg.A1.StatusCallbackReadHeaderTimeout = 5 * time.Second
	cfg.A1.StatusCallbackReadTimeout = 10 * time.Second
	cfg.A1.StatusCallbackWriteTimeout = 10 * time.Second
	cfg.A1.StatusCallbackShutdownTimeout = 5 * time.Second
}

func TestValidateRuntimeAggregatesFailures(t *testing.T) {
	err := (Config{}).ValidateRuntime()
	if err == nil {
		t.Fatal("empty runtime config was accepted")
	}
	for _, want := range []string{"smo_id", "log_level", "log_file", "oam.enable"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("aggregate error %q does not contain %q", err, want)
		}
	}
}

func TestValidateRuntimeRequiresDashboardRadioCatalog(t *testing.T) {
	cfg := Config{}
	cfg.Dashboard.Enable = true
	err := cfg.ValidateRuntime()
	if err == nil || !strings.Contains(err.Error(), "dashboard.radio_catalog") {
		t.Fatalf("missing dashboard radio catalog was not rejected: %v", err)
	}
}

func TestLoadFileRejectsUnknownRadioCatalogField(t *testing.T) {
	path := writeConfig(t, `dashboard:
  radio_catalog:
    fr1:
      channel_bandwidths_mhz: [100]
      ssb_subcarrier_spacings_khz: [30]
      compiled_fallback: true
`)
	_, err := LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "compiled_fallback") {
		t.Fatalf("unknown radio catalog field was not rejected: %v", err)
	}
}

func TestShippedProfilesAreStrictAndValid(t *testing.T) {
	paths := []string{
		filepath.Join("..", "..", "..", "deployments", "dev-loopback", "smo.yaml"),
	}
	for _, path := range paths {
		t.Run(filepath.Base(filepath.Dir(path)), func(t *testing.T) {
			cfg, err := LoadFile(path)
			if err != nil {
				t.Fatalf("LoadFile(%s): %v", path, err)
			}
			if err := cfg.ValidateRuntime(); err != nil {
				t.Fatalf("ValidateRuntime(%s): %v", path, err)
			}
			requireReferenceRadioCatalog(t, cfg)
		})
	}
}

func TestHelmProfileIsStrictAndValid(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "helm", "gnb", "values.yaml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		SMO struct {
			Config string `yaml:"config"`
		} `yaml:"smo"`
	}
	if err := yaml.Unmarshal(b, &values); err != nil {
		t.Fatalf("parse Helm values: %v", err)
	}
	if values.SMO.Config == "" {
		t.Fatal("values.smo.config is empty")
	}
	rendered := strings.ReplaceAll(values.SMO.Config, "{{ .Release.Name }}", "test-release")
	configPath := writeConfig(t, rendered)
	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("strict Helm SMO config: %v", err)
	}
	if err := cfg.ValidateRuntime(); err != nil {
		t.Fatalf("validate Helm SMO config: %v", err)
	}
	requireReferenceRadioCatalog(t, cfg)
}
