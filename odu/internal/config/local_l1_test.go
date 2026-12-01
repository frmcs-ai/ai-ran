// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func loadPackageDU(t *testing.T) config.Config {
	t.Helper()
	root := filepath.Clean(filepath.Join("..", "..", ".."))
	pkg := filepath.Join(root, "deployments", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", "o-du-1")
	cfg, _, err := config.LoadDeployment(filepath.Join(pkg, "startup.yaml"), filepath.Join(pkg, "o1-datastore.json"))
	if err != nil {
		t.Fatalf("strict load of the package DU: %v", err)
	}
	return cfg
}

func TestPackageDUOwnsItsLocalL1(t *testing.T) {
	cfg := loadPackageDU(t)
	if err := cfg.ValidateRuntime(); err != nil {
		t.Fatalf("runtime validation: %v", err)
	}
	l1 := cfg.NFAPI.LocalL1
	if l1 == nil {
		t.Fatal("the package DU must own its OAI L1 (nfapi.local_l1)")
	}
	args := l1.L1Args()
	if len(args) < 2 || args[0] != "-O" || args[1] != l1.ConfigFile {
		t.Fatalf("L1 argument vector must start with -O <config_file>: %q", args)
	}
	if strings.Join(args[2:], " ") != "--nfapi PNF --rfsim" {
		t.Fatalf("package L1 runs as the nFAPI PNF over rfsim: %q", args[2:])
	}
	if l1.Environment["LD_LIBRARY_PATH"] != l1.WorkingDir {
		t.Fatalf("plug-ins resolve from the working directory: LD_LIBRARY_PATH=%q working_dir=%q", l1.Environment["LD_LIBRARY_PATH"], l1.WorkingDir)
	}
}

func TestLocalL1ValidationFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(c *config.Config)
		want   string
	}{
		{"relative executable", func(c *config.Config) { c.NFAPI.LocalL1.Executable = "bin/nr-softmodem" }, "nfapi.local_l1.executable must be an absolute path"},
		{"relative config", func(c *config.Config) { c.NFAPI.LocalL1.ConfigFile = "l1.conf" }, "nfapi.local_l1.config_file must be an absolute path"},
		{"relative working dir", func(c *config.Config) { c.NFAPI.LocalL1.WorkingDir = "." }, "nfapi.local_l1.working_dir must be an absolute path"},
		{"empty arg", func(c *config.Config) { c.NFAPI.LocalL1.Args = []string{"--nfapi", ""} }, "nfapi.local_l1.args[1] must not be empty"},
		{"bad env key", func(c *config.Config) { c.NFAPI.LocalL1.Environment = map[string]string{"A=B": "1"} }, `nfapi.local_l1.environment key "A=B" must be a variable name`},
		{"zero delay", func(c *config.Config) { c.NFAPI.LocalL1.RestartDelay = 0 }, "nfapi.local_l1.restart_delay must be greater than zero"},
		{"zero limit", func(c *config.Config) { c.NFAPI.LocalL1.RestartLimit = 0 }, "nfapi.local_l1.restart_limit must be greater than zero"},
		{"zero interval", func(c *config.Config) { c.NFAPI.LocalL1.RestartInterval = 0 }, "nfapi.local_l1.restart_interval must be greater than zero"},
		{"zero stop timeout", func(c *config.Config) { c.NFAPI.LocalL1.StopTimeout = -time.Second }, "nfapi.local_l1.stop_timeout must be greater than zero"},
		{"zero line bound", func(c *config.Config) { c.NFAPI.LocalL1.LogLineMaxBytes = 0 }, "nfapi.local_l1.log_line_max_bytes must be greater than zero"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadPackageDU(t)
			tc.mutate(&cfg)
			err := cfg.ValidateRuntime()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestLocalL1IsOnlyValidWithTheOAIProfile(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", "..", ".."))
	cfg, _, err := config.LoadDeployment(filepath.Join(root, "deployments", "dev-loopback", "odu.yaml"), filepath.Join(root, "deployments", "dev-loopback", "o-du-1-o1-datastore.json"))
	if err != nil {
		t.Skipf("dev-loopback DU not loadable here: %v", err)
	}
	if cfg.NFAPI.PeerProfile == "oai-pnf" {
		t.Skip("dev-loopback DU uses the OAI profile")
	}
	cfg.NFAPI.LocalL1 = &config.LocalL1Config{Executable: "/x", ConfigFile: "/y", WorkingDir: "/", RestartDelay: time.Second, RestartLimit: 1, RestartInterval: time.Second, StopTimeout: time.Second, LogLineMaxBytes: 1}
	err = cfg.ValidateRuntime()
	if err == nil || !strings.Contains(err.Error(), "nfapi.local_l1 is only valid for peer_profile oai-pnf") {
		t.Fatalf("local_l1 accepted outside the OAI profile: %v", err)
	}
}
