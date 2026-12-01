// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/libs/runobs"
)

func writeConfigFixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ric.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadFileRejectsUnknownKeys(t *testing.T) {
	_, err := LoadFile(writeConfigFixture(t, "instance_id: test\nunknown_policy: true\n"))
	if err == nil || !strings.Contains(err.Error(), "field unknown_policy not found") {
		t.Fatalf("expected strict unknown-key error, got %v", err)
	}
}

func TestLoadFileRejectsMultipleDocuments(t *testing.T) {
	_, err := LoadFile(writeConfigFixture(t, "instance_id: first\n---\ninstance_id: second\n"))
	if err == nil || !strings.Contains(err.Error(), "multiple YAML documents") {
		t.Fatalf("expected multiple-document error, got %v", err)
	}
}

func TestValidateRejectsMissingRuntimePolicy(t *testing.T) {
	err := (Config{InstanceID: "ric-1", LogLevel: "INFO", LogFormat: "json",
		Diagnostics: runobs.CaptureConfig{SchemaVersion: runobs.CaptureSchemaVersion}}).Validate()
	if err == nil || !strings.Contains(err.Error(), "log_max_bytes") {
		t.Fatalf("expected missing logger-policy error, got %v", err)
	}
}

func TestValidateRejectsXAppListenerWithoutE2(t *testing.T) {
	cfg := Config{
		InstanceID:     "ric-1",
		LogLevel:       "INFO",
		LogFormat:      "json",
		LogFile:        "ric.log",
		LogMaxBytes:    1,
		LogMaxBackups:  1,
		LogRingEntries: 1,
		Diagnostics:    runobs.CaptureConfig{SchemaVersion: runobs.CaptureSchemaVersion},
	}
	cfg.XApp.HTTP.Enable = true
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "require e2ap.enable=true") {
		t.Fatalf("expected xApp/E2 dependency error, got %v", err)
	}
}

func TestApplyFlagsOnlyOverridesExplicitFlags(t *testing.T) {
	cfg := Config{InstanceID: "from-yaml"}
	cfg.E2AP.BindAddr = "yaml-e2"
	cfg.XApp.HTTP.BindAddr = "yaml-http"
	fs := flag.NewFlagSet("ric", flag.ContinueOnError)
	apply := cfg.ApplyFlags(fs)
	if err := fs.Parse([]string{"-instance-id", "from-cli"}); err != nil {
		t.Fatal(err)
	}
	apply()
	if cfg.InstanceID != "from-cli" {
		t.Fatalf("instance_id=%q", cfg.InstanceID)
	}
	if cfg.E2AP.BindAddr != "yaml-e2" || cfg.XApp.HTTP.BindAddr != "yaml-http" {
		t.Fatalf("unset flags overwrote YAML values: %+v", cfg)
	}
}

func TestApplyEnvOverridesA1CallbackBearerFileReference(t *testing.T) {
	want := filepath.Join(t.TempDir(), "callback-token")
	t.Setenv("RIC_A1_CALLBACK_BEARER_TOKEN_FILE", want)
	cfg := Config{}
	cfg.A1.CallbackBearerTokenFile = "from-yaml"
	cfg.ApplyEnv()
	if got := cfg.A1.CallbackBearerTokenFile; got != want {
		t.Fatalf("callback bearer file reference=%q, want %q", got, want)
	}
	if strings.Contains(cfg.String(), cfg.A1.CallbackBearerTokenFile) {
		t.Fatal("callback credential file reference appeared in boot summary")
	}
}

func TestShippedRICProfilesAreStrictAndValid(t *testing.T) {
	for _, name := range []string{"dev-loopback"} {
		path := filepath.Join("..", "..", "..", "deployments", name, "ric.yaml")
		cfg, err := LoadFile(path)
		if err != nil {
			t.Fatalf("LoadFile(%s): %v", path, err)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate(%s): %v", path, err)
		}
	}
}
