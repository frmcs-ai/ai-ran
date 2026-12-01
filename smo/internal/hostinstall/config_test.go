// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package hostinstall

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testConfig(t *testing.T) Config {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux absolute paths and ownership contract")
	}
	return Config{SchemaVersion: Schema, HostID: "test-host", Platform: Platform{ID: "ubuntu", VersionID: "24.04", Architecture: "amd64"}, Roles: []string{"host"}, DependencyRole: "host",
		Tools:  map[string]string{"apt-get": "/usr/bin/apt-get", "apt-cache": "/usr/bin/apt-cache", "dpkg": "/usr/bin/dpkg", "dpkg-query": "/usr/bin/dpkg-query", "getent": "/usr/bin/getent", "groupadd": "/usr/sbin/groupadd", "useradd": "/usr/sbin/useradd", "systemctl": "/usr/bin/systemctl", "systemd-analyze": "/usr/bin/systemd-analyze"},
		Limits: Limits{CommandTimeout: "1s", PackageTimeout: "1s", OutputBytes: 1 << 20, FileBytes: 1 << 20}, WorkRoot: "/var/lib/test-install", ReceiptDirectory: "/var/lib/test-receipts", ProtectedPaths: []string{"/var/lib/test-nf"}}
}

func TestManifestRequiresPinsAndProtectedOwnership(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Config)
	}{
		{"implicit timeout", func(c *Config) { c.Limits.PackageTimeout = "" }},
		{"unknown role", func(c *Config) { c.DependencyRole = "guessed" }},
		{"unsupported OS", func(c *Config) { c.Platform.ID = "debian" }},
		{"broad root", func(c *Config) { c.WorkRoot = "/var/lib" }},
		{"overlapping state", func(c *Config) { c.WorkRoot = "/var/lib/test-nf/install" }},
		{"extra command", func(c *Config) { c.Tools["sh"] = "/usr/bin/sh" }},
		{"runtime candidate", func(c *Config) {
			c.Packages = []Package{{Role: "host", Name: "tshark", Version: "resolve", Architecture: "amd64", SHA256: strings.Repeat("a", 64)}}
		}},
		{"unpinned archive", func(c *Config) {
			c.Packages = []Package{{Role: "host", Name: "tshark", Version: "1.0", Architecture: "amd64", SHA256: "resolve"}}
		}},
		{"broad directory", func(c *Config) { c.Directories = []Directory{{Role: "host", Path: "/etc", Owner: rootOwner()}} }},
		{"tool in state", func(c *Config) {
			o := rootOwner()
			o.Mode = "0755"
			c.Files = []File{{Role: "host", Kind: "tool", Source: "/srv/payload", Destination: "/var/lib/test-nf/binary", SHA256: strings.Repeat("a", 64), Policy: "require-match", Owner: o}}
		}},
		{"overwrite policy", func(c *Config) {
			c.Files = []File{{Role: "host", Kind: "configuration", Source: "/srv/input", Destination: "/var/lib/test-nf/startup.yaml", SHA256: strings.Repeat("a", 64), Policy: "replace", Owner: rootOwner()}}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := testConfig(t)
			tc.change(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("unsafe/implicit configuration accepted")
			}
		})
	}
	if err := testConfig(t).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAPTTransactionRejectsChangesOutsideMissingClosure(t *testing.T) {
	pins := []Package{{Name: "libsctp1", Version: "1.0.19+dfsg-2", SHA256: strings.Repeat("a", 64)}}
	valid := "Inst libsctp1 (1.0.19+dfsg-2 Ubuntu:24.04/noble [amd64])\nConf libsctp1 (1.0.19+dfsg-2 Ubuntu:24.04/noble [amd64])\n"
	if err := validateTransaction(valid, pins); err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{valid + "Remv other [1]\n", valid + "Inst extra (1 Ubuntu [amd64])\n", "Inst libsctp1 (2 Ubuntu [amd64])\n", "Inst libsctp1 [0.9] (1.0.19+dfsg-2 Ubuntu [amd64])\n", "Inst unexpected syntax\n"} {
		if err := validateTransaction(output, pins); err == nil {
			t.Fatalf("accepted transaction %q", output)
		}
	}
}

func TestPackageDigestRejectsAmbiguousOrMissingMetadata(t *testing.T) {
	a := strings.Repeat("a", 64)
	b := strings.Repeat("b", 64)
	if got, err := packageDigest("SHA256: " + a + "\nSHA256: " + a + "\n"); err != nil || got != a {
		t.Fatalf("got %q %v", got, err)
	}
	for _, text := range []string{"", "SHA256: resolve\n", "SHA256: " + a + "\nSHA256: " + b + "\n"} {
		if _, err := packageDigest(text); err == nil {
			t.Fatal("unlocked archive accepted")
		}
	}
}

func TestNoAlternateNFReleaseOperation(t *testing.T) {
	e := Engine{Config: testConfig(t)}
	for _, operation := range []string{"stage-release", "activate-nfs", "upgrade", "rollback", ""} {
		if _, err := e.Execute(context.Background(), operation); err == nil {
			t.Fatalf("accepted %s", operation)
		}
	}
}

func TestPinnedJSONRejectsUnknownFieldsAndWrongHash(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manifest.json")
	writeTestFile(t, path, []byte(`{"schemaVersion":"known","unexpected":true}`), 0600)
	digest, err := hashFile(path, 4096)
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := ReadPinnedJSON(path, digest, 4096, &cfg); err == nil {
		t.Fatal("accepted unknown field")
	}
	var raw json.RawMessage
	if err := ReadPinnedJSON(path, strings.Repeat("0", 64), 4096, &raw); err == nil {
		t.Fatal("accepted wrong hash")
	}
}
