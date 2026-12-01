// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deployments

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type releaseAgentPolicyFixture struct {
	SchemaVersion     string `json:"schemaVersion"`
	SpecificationRoot string `json:"specificationRoot"`
	Components        []struct {
		Role, SlotsRoot, CurrentLink, ServiceUnit                            string
		ConfigPaths, StatePaths, AcceptedConfigSchemas, AcceptedStateSchemas []string
	} `json:"components"`
	GateProbes []struct {
		Interface                            string `json:"interface"`
		ErrorCounterKPIs, TrafficCounterKPIs []string
		RequiredMinimumKPIs                  map[string]float64
	} `json:"gateProbes"`
	OneUEProbe struct {
		ActiveUEKPI string `json:"activeUEKPI"`
	} `json:"oneUEProbe"`
}

type releasePackageFixture struct {
	Specs []struct{ RepoPath, SHA256 string } `json:"specs"`
}

func TestOAIPNFSoftwareReleasePolicyIsCompleteAndSeparatedFromConfig(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("oai-pnf", "software-release-agent.json"))
	if err != nil {
		t.Fatal(err)
	}
	var policy releaseAgentPolicyFixture
	if err := json.Unmarshal(body, &policy); err != nil {
		t.Fatal(err)
	}
	if policy.SchemaVersion != "mmt.gnb-release-agent-policy/v1" {
		t.Fatalf("schema=%q", policy.SchemaVersion)
	}
	roles, units := []string{}, map[string]bool{}
	for _, component := range policy.Components {
		roles = append(roles, component.Role)
		units[component.ServiceUnit] = true
		if len(component.ConfigPaths) == 0 || len(component.StatePaths) == 0 || len(component.AcceptedConfigSchemas) == 0 || len(component.AcceptedStateSchemas) == 0 {
			t.Fatalf("role %s has an incomplete ownership/schema policy", component.Role)
		}
		for _, protected := range append(append([]string{}, component.ConfigPaths...), component.StatePaths...) {
			if strings.HasPrefix(filepath.Clean(protected)+string(filepath.Separator), filepath.Clean(component.SlotsRoot)+string(filepath.Separator)) {
				t.Fatalf("role %s protected path %s is inside a release slot", component.Role, protected)
			}
		}
		if _, err := os.Stat(filepath.Join("oai-pnf", "systemd", component.ServiceUnit)); err != nil {
			t.Fatalf("role %s persistent unit: %v", component.Role, err)
		}
	}
	sort.Strings(roles)
	wanted := []string{"cu-cp", "cu-up", "du", "l1", "ric", "smo", "ue"}
	if strings.Join(roles, ",") != strings.Join(wanted, ",") {
		t.Fatalf("roles=%v want=%v", roles, wanted)
	}
	interfaces := []string{}
	for _, gate := range policy.GateProbes {
		interfaces = append(interfaces, gate.Interface)
		if len(gate.ErrorCounterKPIs) == 0 || len(gate.TrafficCounterKPIs) == 0 || gate.RequiredMinimumKPIs == nil {
			t.Fatalf("gate %s is incomplete", gate.Interface)
		}
	}
	sort.Strings(interfaces)
	if strings.Join(interfaces, ",") != "E1,E2,F1,NG" || policy.OneUEProbe.ActiveUEKPI == "" {
		t.Fatalf("interface/one-UE gates are incomplete: %v", interfaces)
	}
	_ = units
}

func TestReleasePackageExamplePinsExistingLocalSpecs(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("oai-pnf", "release-package-input.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture releasePackageFixture
	if err := json.Unmarshal(body, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Specs) == 0 {
		t.Fatal("release package has no local specification evidence")
	}
	for _, spec := range fixture.Specs {
		path := filepath.Join("..", filepath.FromSlash(spec.RepoPath))
		file, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("spec %s: %v", spec.RepoPath, err)
		}
		digest := sha256.Sum256(file)
		observed := "sha256:" + hex.EncodeToString(digest[:])
		if observed != spec.SHA256 {
			t.Fatalf("spec %s digest=%s want=%s", spec.RepoPath, observed, spec.SHA256)
		}
	}
}
