// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package deployments

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Contract tests are source-only here; executing them never installs packages,
// starts services, downloads artifacts or contacts AWS.
func TestInstallationEntryPointNeverBuildsOnTarget(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("oai-pnf", "install-lifecycle-services.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, forbidden := range []string{"go build", "git clone", "curl ", "enable --now", "ABSOLUTE_REPOSITORY_ROOT"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("installer contains %q", forbidden)
		}
	}
	for _, required := range []string{"INSTALLER_SHA256", "MANIFEST_SHA256", "check_trusted_path", "-config-sha256", "-operation"} {
		if !strings.Contains(text, required) {
			t.Fatalf("missing %q", required)
		}
	}
}

func TestInstallationSeedAssignsAllPersistentRolesAndPinsLocalSpecs(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("installation", "ubuntu-24.04-amd64.seed.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	var seed struct {
		SchemaVersion string
		Units         []struct{ Role, Name, File string }
		Files         []struct{ Role, Kind, Source, Destination, SHA256, Policy string }
		Packages      []struct{ Name, Version, SHA256 string }
	}
	if err := json.Unmarshal(body, &seed); err != nil {
		t.Fatal(err)
	}
	if seed.SchemaVersion != "mmt.gnb.host-install/v1" {
		t.Fatal("wrong schema")
	}
	roles := map[string]bool{}
	for _, unit := range seed.Units {
		roles[unit.Role] = true
		if _, err := os.Stat(filepath.Join("oai-pnf", "systemd", unit.Name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []string{"cu-cp", "cu-up", "du", "ric", "smo", "l1", "ue", "o2-deployment-manager", "release-coordinator"} {
		if !roles[role] {
			t.Fatalf("missing unit role %s", role)
		}
	}
	for _, pkg := range seed.Packages {
		if pkg.Version != "resolve" || pkg.SHA256 != "resolve" {
			t.Fatalf("seed is not a build-time input: %s", pkg.Name)
		}
	}
	for _, f := range seed.Files {
		if f.Kind == "tool" && strings.HasPrefix(f.Destination, "/opt/mmt/releases/") {
			t.Fatal("host installer bypasses signed NF release slots")
		}
		if strings.HasPrefix(f.Destination, "/var/lib/gnb/") && f.Policy != "initialize-missing" {
			t.Fatal("local component data is not preserved")
		}
		if f.Kind == "spec-evidence" && (len(f.SHA256) != 64 || f.Policy != "require-match") {
			t.Fatal("unlocked specification evidence")
		}
		if f.Kind == "spec-evidence" {
			relative := strings.TrimPrefix(f.Destination, "/opt/mmt/evidence/")
			if relative == f.Destination || !strings.HasPrefix(relative, "specs/") {
				t.Fatal("spec evidence path escapes declared layout")
			}
			body, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(relative)))
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(body)
			if hex.EncodeToString(digest[:]) != f.SHA256 {
				t.Fatalf("spec pin does not match local evidence: %s", relative)
			}
		}
	}
}

func TestFreshAWSHostContractRetainsRootAndSeparatesInstallation(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("installation", "aws-host.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		DeleteOnTermination, Encrypted bool
		BaseAMI                        string
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.DeleteOnTermination || !cfg.Encrypted || !strings.HasPrefix(cfg.BaseAMI, "REPLACE_") {
		t.Fatal("unsafe or silently executable AWS example")
	}
	body, err = os.ReadFile(filepath.Join("installation", "provision-aws-host.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"terminate-instances", "authorize-security-group-ingress", "start-instances", "git clone", "apt-get install", "--user-data"} {
		if strings.Contains(string(body), forbidden) {
			t.Fatalf("fresh provisioner contains %q", forbidden)
		}
	}
}
