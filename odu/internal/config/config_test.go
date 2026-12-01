// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadFileOverlay(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gnb.yaml")
	yaml := `
rrm:
  qos_hint_entries: 8
oam:
  db_path: /tmp/test.db
webservice:
  enabled: false
`
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RRM.QoSHintEntries != 8 {
		t.Errorf("QoSHintEntries=%d want 8", cfg.RRM.QoSHintEntries)
	}
	if cfg.OAM.DBPath != "/tmp/test.db" {
		t.Errorf("DBPath=%q", cfg.OAM.DBPath)
	}
	if cfg.Webservice.Enabled {
		t.Error("Webservice.Enabled should be overridden to false")
	}
	// Untouched fields remain zero; runtime validation requires the YAML to own them.
	if cfg.RRM.MetricsPublishInterval != 0 {
		t.Errorf("MetricsPublishInterval=%v want zero", cfg.RRM.MetricsPublishInterval)
	}
	// The cell is not a startup section any more (o1scope.go).
	if _, err := Decode([]byte("cell:\n  max_ues: 8\n")); err == nil || !strings.Contains(err.Error(), "field cell not found") {
		t.Fatalf("cell: in the startup document must be rejected, got %v", err)
	}
}

func TestLoadFileRejectsUnknownField(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gnb.yaml")
	if err := os.WriteFile(path, []byte("bridge:\n  hot_cores_typo: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "field hot_cores_typo not found") {
		t.Fatalf("LoadFile() error = %v, want unknown-field rejection", err)
	}
}

func TestLoadFileRequiresExistingPath(t *testing.T) {
	if _, err := LoadFile(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("LoadFile accepted a missing configuration file")
	}
	if _, err := LoadFile(""); err == nil {
		t.Fatal("LoadFile accepted an empty configuration path")
	}
}

func TestApplyEnvRejectsMalformedValue(t *testing.T) {
	t.Setenv("GNB_WEB_ENABLED", "sometimes")
	if err := new(Config).ApplyEnv(); err == nil {
		t.Fatal("ApplyEnv accepted a malformed boolean")
	}
}

func TestApplyEnv(t *testing.T) {
	t.Setenv("GNB_DB_PATH", "/tmp/env.db")
	t.Setenv("GNB_WEB_LISTEN", ":1234")
	t.Setenv("GNB_WEB_ENABLED", "false")
	t.Setenv("GNB_CELL_MAX_UES", "64")
	cfg := Config{Webservice: WebserviceConfig{Enabled: true}}
	if err := cfg.ApplyEnv(); err != nil {
		t.Fatal(err)
	}
	if cfg.OAM.DBPath != "/tmp/env.db" {
		t.Errorf("DBPath=%q", cfg.OAM.DBPath)
	}
	if cfg.Webservice.ListenAddr != ":1234" {
		t.Errorf("ListenAddr=%q", cfg.Webservice.ListenAddr)
	}
	if cfg.Webservice.Enabled {
		t.Error("Enabled should be false")
	}
	if cfg.Cell.MaxUEs != 64 {
		t.Errorf("MaxUEs=%d want 64", cfg.Cell.MaxUEs)
	}
}

func TestApplyFlags(t *testing.T) {
	cfg := Config{
		Management: ManagementConfig{Protocols: Extras{O1: O1Config{RESTBindAddr: "127.0.0.1:830"}}},
		Webservice: WebserviceConfig{
			Enabled: true,
		},
		NFAPI: NFAPIConfig{Enabled: true},
	}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	post := cfg.ApplyFlags(fs)
	args := []string{
		"-db", "/tmp/flag.db",
		"-web-listen", ":9090",
		"-max-ues", "99",
	}
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	post()
	if cfg.OAM.DBPath != "/tmp/flag.db" {
		t.Errorf("DBPath=%q", cfg.OAM.DBPath)
	}
	if cfg.Webservice.ListenAddr != ":9090" {
		t.Errorf("ListenAddr=%q", cfg.Webservice.ListenAddr)
	}
	if cfg.Cell.MaxUEs != 99 {
		t.Errorf("MaxUEs=%d want 99", cfg.Cell.MaxUEs)
	}
	if !cfg.Webservice.Enabled || !cfg.NFAPI.Enabled {
		t.Fatal("unvisited boolean flags overwrote YAML values")
	}
	if cfg.Management.Protocols.O1.RESTBindAddr != "127.0.0.1:830" {
		t.Fatal("unvisited string flag overwrote the YAML value")
	}
}

func TestSONTimeUnmarshal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "son.yaml")
	yaml := `
son:
  anr_stale_after: 2h
  mro_ban_window: 30s
pm:
  tick_interval: 500ms
`
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SON.ANRStaleAfter != 2*time.Hour {
		t.Errorf("ANRStaleAfter=%v", cfg.SON.ANRStaleAfter)
	}
	if cfg.PM.TickInterval != 500*time.Millisecond {
		t.Errorf("PM.TickInterval=%v", cfg.PM.TickInterval)
	}
}

func TestCompleteShippedProfilesValidateRuntime(t *testing.T) {
	t.Parallel()
	profiles := []string{
		filepath.Join("..", "..", "..", "deployments", "dev-loopback", "odu.yaml"),
	}
	for _, path := range profiles {
		path := path
		t.Run(filepath.Base(filepath.Dir(path)), func(t *testing.T) {
			cfg, _, err := LoadDeployment(path, shippedDatastore())
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.ValidateRuntime(); err != nil {
				t.Fatalf("runtime validation: %v", err)
			}
		})
	}
}

// shippedDatastore is the O-DU O1 datastore of the shipped VNF package:
// the cell every shipped startup document is deployed with.
func shippedDatastore() string {
	return filepath.Join("..", "..", "..", "deployments", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", "o-du-1", "o1-datastore.json")
}

func TestSchedulerRuntimeRejectsInvalidPolicyBeforeBridgeInit(t *testing.T) {
	profile := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "odu.yaml")
	tests := []struct {
		name   string
		want   string
		mutate func(*Config)
	}{
		{"SRB MCS zero", "srb_max_mcs", func(c *Config) { *c.Scheduler.SRBMaxMCS = 0 }},
		{"SRB MCS reserved", "srb_max_mcs", func(c *Config) { *c.Scheduler.SRBMaxMCS = 29 }},
		{"poll frames zero", "poll_frames", func(c *Config) { *c.Scheduler.PollFrames = 0 }},
		{"DL layers zero", "dl_max_layers", func(c *Config) { *c.Scheduler.DLMaxLayers = 0 }},
		{"UL layers zero", "ul_max_layers", func(c *Config) { *c.Scheduler.ULMaxLayers = 0 }},
		{"minimum grant zero", "ul_min_grant_bytes", func(c *Config) { *c.Scheduler.ULMinGrantBytes = 0 }},
		{"first grant zero", "ul_first_grant_bytes", func(c *Config) { *c.Scheduler.ULFirstGrantBytes = 0 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, err := LoadDeployment(profile, shippedDatastore())
			if err != nil {
				t.Fatal(err)
			}
			tc.mutate(&cfg)
			err = cfg.ValidateRuntime()
			if err == nil {
				t.Fatal("invalid scheduler policy was accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name %q", err, tc.want)
			}
		})
	}
}
