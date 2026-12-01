// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package topologyruntime

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

func TestProjectUsesOnlyExplicitActiveRelationships(t *testing.T) {
	document := runtimeTestDocument(t)
	projection, err := Project(document)
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	if projection.Revision != document.Revision {
		t.Fatalf("revision=%d, want %d", projection.Revision, document.Revision)
	}
	wantNames := []string{"cp-1", "cp-2", "du-1", "du-2", "ric-shared", "up-1", "up-2"}
	gotNames := make([]string, 0, len(projection.O1Targets))
	for _, target := range projection.O1Targets {
		gotNames = append(gotNames, target.Name)
	}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("projected names=%v, want %v", gotNames, wantNames)
	}
	if len(projection.ObservabilityTargets) != len(wantNames) {
		t.Fatalf("observability target count=%d, want %d", len(projection.ObservabilityTargets), len(wantNames))
	}
	for _, forbidden := range []string{"cp-draft", "up-draft", "du-draft", "unreferenced-du"} {
		if _, ok := findRuntimeTarget(projection.O1Targets, forbidden); ok {
			t.Fatalf("inactive/unreferenced component %q was projected", forbidden)
		}
	}

	ric, ok := findRuntimeTarget(projection.O1Targets, "ric-shared")
	if !ok {
		t.Fatal("shared RIC missing")
	}
	if ric.Role != targets.RoleRIC || !reflect.DeepEqual(ric.GNBIDs, []string{"12347", "12348"}) {
		t.Fatalf("shared RIC projection=%+v", ric)
	}
	if ric.BearerTokenFile == "" {
		t.Fatal("bearer-file observability credential was not projected")
	}

	cp, ok := findRuntimeTarget(projection.O1Targets, "cp-1")
	if !ok {
		t.Fatal("cp-1 missing")
	}
	if cp.Role != targets.RoleOCUCP || !reflect.DeepEqual(cp.GNBIDs, []string{"12347"}) {
		t.Fatalf("CU-CP projection=%+v", cp)
	}
	if cp.CredentialRef != findTopologyComponent(t, document, "cp-1").O1.PasswordFile {
		t.Fatalf("password-file credential ref=%q", cp.CredentialRef)
	}
	if cp.BearerTokenFile != "" {
		t.Fatalf("auth_mode none leaked bearer path %q", cp.BearerTokenFile)
	}

	up, ok := findRuntimeTarget(projection.O1Targets, "up-1")
	if !ok {
		t.Fatal("up-1 missing")
	}
	if up.AuthMode != string(topology.AuthPrivateKeyFile) || up.CredentialRef != findTopologyComponent(t, document, "up-1").O1.PrivateKeyFile {
		t.Fatalf("private-key projection=%+v", up)
	}
}

func TestProjectRejectsInvalidCanonicalDocument(t *testing.T) {
	document := runtimeTestDocument(t)
	document.GNBs[0].DUComponents[0] = "missing-du"
	if _, err := Project(document); err == nil || !strings.Contains(err.Error(), "unknown component") {
		t.Fatalf("Project error=%v", err)
	}
}

func findRuntimeTarget(all []targets.Target, name string) (targets.Target, bool) {
	for _, target := range all {
		if target.Name == name {
			return target, true
		}
	}
	return targets.Target{}, false
}

func runtimeTestDocument(t *testing.T) topology.Document {
	t.Helper()
	root := t.TempDir()
	hostKey := runtimeTestHostKey(t)
	component := func(id string, role topology.Role, observabilityAuth topology.ObservabilityAuthMode) topology.Component {
		scope := topology.ScopeGNB
		effectiveURL := "http://127.0.0.1:19080/" + id + "/effective-config"
		local := topology.LocalOperatorEndpoint{
			URL:                       "http://127.0.0.1:19080/local-config/",
			MaintenanceCredentialFile: filepath.Join(root, id+".maintenance"),
		}
		if role == topology.RoleRIC {
			scope = topology.ScopeRICDomain
			effectiveURL = ""
			local = topology.LocalOperatorEndpoint{}
		}
		endpoint := topology.ObservabilityEndpoint{
			Scope:                   scope,
			SnapshotURL:             "http://127.0.0.1:19080/" + id + "/observability",
			EffectiveConfigURL:      effectiveURL,
			EffectiveConfigInstance: id,
			AuthMode:                observabilityAuth,
		}
		if effectiveURL == "" {
			endpoint.EffectiveConfigInstance = ""
		}
		if observabilityAuth == topology.ObservabilityAuthBearerFile {
			endpoint.BearerTokenFile = filepath.Join(root, id+".observability-token")
		}
		return topology.Component{
			ID:   id,
			Role: role,
			ExpectedFunction: topology.ManagedFunctionIdentity{
				ManagedElementID: "me-" + id,
				FunctionID:       "1",
			},
			O1: topology.O1Endpoint{
				Address:      "127.0.0.1:830",
				Username:     "netconf",
				AuthMode:     topology.AuthPasswordFile,
				PasswordFile: filepath.Join(root, id+".password"),
				HostKey:      hostKey,
			},
			Observability: endpoint,
			LocalOperator: local,
		}
	}
	components := []topology.Component{
		component("cp-1", topology.RoleOCUCP, topology.ObservabilityAuthNone),
		component("up-1", topology.RoleOCUUP, topology.ObservabilityAuthNone),
		component("du-1", topology.RoleODU, topology.ObservabilityAuthNone),
		component("cp-2", topology.RoleOCUCP, topology.ObservabilityAuthNone),
		component("up-2", topology.RoleOCUUP, topology.ObservabilityAuthNone),
		component("du-2", topology.RoleODU, topology.ObservabilityAuthNone),
		component("ric-shared", topology.RoleRIC, topology.ObservabilityAuthBearerFile),
		component("cp-draft", topology.RoleOCUCP, topology.ObservabilityAuthNone),
		component("up-draft", topology.RoleOCUUP, topology.ObservabilityAuthNone),
		component("du-draft", topology.RoleODU, topology.ObservabilityAuthNone),
		component("unreferenced-du", topology.RoleODU, topology.ObservabilityAuthNone),
	}
	for i := range components {
		if components[i].ID == "up-1" {
			components[i].O1.AuthMode = topology.AuthPrivateKeyFile
			components[i].O1.PrivateKeyFile = filepath.Join(root, "up-1.private-key")
			components[i].O1.PasswordFile = ""
		}
	}
	return topology.Document{
		SchemaVersion: topology.CurrentSchemaVersion,
		Revision:      7,
		Components:    components,
		GNBs: []topology.GNB{
			{
				ID: "12347", IDLength: 24, Label: "one", Lifecycle: topology.LifecycleActive,
				DeploymentManagerID: "host-1", VnfdID: "test-template", DesiredRunState: topology.DesiredRunning,
				PLMNs: []topology.PLMN{{MCC: "404", MNC: "10"}}, CUCPComponent: "cp-1",
				CUUPComponents: []string{"up-1"}, DUComponents: []string{"du-1"}, RICComponents: []string{"ric-shared"},
			},
			{
				ID: "12348", IDLength: 24, Label: "two", Lifecycle: topology.LifecycleActive,
				DeploymentManagerID: "host-1", VnfdID: "test-template", DesiredRunState: topology.DesiredRunning,
				PLMNs: []topology.PLMN{{MCC: "404", MNC: "10"}}, CUCPComponent: "cp-2",
				CUUPComponents: []string{"up-2"}, DUComponents: []string{"du-2"}, RICComponents: []string{"ric-shared"},
			},
			{
				ID: "12349", IDLength: 24, Label: "draft", Lifecycle: topology.LifecycleDraft,
				DeploymentManagerID: "host-1", VnfdID: "test-template", DesiredRunState: topology.DesiredStopped,
				PLMNs: []topology.PLMN{{MCC: "404", MNC: "10"}}, CUCPComponent: "cp-draft",
				CUUPComponents: []string{"up-draft"}, DUComponents: []string{"du-draft"}, RICComponents: []string{"ric-shared"},
			},
		},
	}
}

func findTopologyComponent(t *testing.T, document topology.Document, id string) topology.Component {
	t.Helper()
	for _, component := range document.Components {
		if component.ID == id {
			return component
		}
	}
	t.Fatalf("component %q not found", id)
	return topology.Component{}
}

func runtimeTestHostKey(t *testing.T) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}
