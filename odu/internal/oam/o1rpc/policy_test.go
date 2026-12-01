// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1rpc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func validPolicy(t *testing.T) Config {
	t.Helper()
	tokenPath := filepath.Join(t.TempDir(), "bearer-token")
	if err := os.WriteFile(tokenPath, []byte(strings.Repeat("a", 32)), 0o600); err != nil {
		t.Fatalf("write bearer token: %v", err)
	}
	return Config{
		ListenAddr:          "127.0.0.1:7980",
		BearerTokenFile:     tokenPath,
		ReadHeaderTimeout:   time.Second,
		ReadTimeout:         time.Second,
		WriteTimeout:        time.Second,
		IdleTimeout:         time.Second,
		ShutdownTimeout:     time.Second,
		MaxHeaderBytes:      8192,
		MetricsNodeIdentity: "odu-test",
	}
}

func TestNewRequiresExplicitMaxHeaderBytes(t *testing.T) {
	cfg := validPolicy(t)
	cfg.MaxHeaderBytes = 0
	_, err := New(cfg, nil, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "max header bytes") {
		t.Fatalf("New error = %v, want max-header policy error", err)
	}
}

func TestNewPreservesExplicitHTTPPolicy(t *testing.T) {
	cfg := validPolicy(t)
	s, err := New(cfg, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := s.cfg.MaxHeaderBytes; got != cfg.MaxHeaderBytes {
		t.Fatalf("MaxHeaderBytes = %d, want %d", got, cfg.MaxHeaderBytes)
	}
}

func TestNewRequiresMetricsNodeIdentity(t *testing.T) {
	cfg := validPolicy(t)
	cfg.MetricsNodeIdentity = ""
	_, err := New(cfg, nil, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "metrics node identity") {
		t.Fatalf("New error = %v, want metrics identity policy error", err)
	}
}

func TestNewRejectsMissingTimeoutPolicy(t *testing.T) {
	tests := []struct {
		name  string
		clear func(*Config)
	}{
		{"read_header", func(c *Config) { c.ReadHeaderTimeout = 0 }},
		{"read", func(c *Config) { c.ReadTimeout = 0 }},
		{"write", func(c *Config) { c.WriteTimeout = 0 }},
		{"idle", func(c *Config) { c.IdleTimeout = 0 }},
		{"shutdown", func(c *Config) { c.ShutdownTimeout = 0 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validPolicy(t)
			tc.clear(&cfg)
			if _, err := New(cfg, nil, nil, nil, nil); err == nil {
				t.Fatal("New unexpectedly accepted missing timeout policy")
			}
		})
	}
}
