// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package topology

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestDocumentValidateActiveGNBAndSharedRIC(t *testing.T) {
	document := validDocument(t)
	if err := document.Validate(); err != nil {
		t.Fatalf("valid document rejected: %v", err)
	}

	root := t.TempDir()
	hostKey := testHostKey(t)
	document.Components = append(document.Components,
		testComponent(root, hostKey, "cp-2", RoleOCUCP),
		testComponent(root, hostKey, "up-2", RoleOCUUP),
		testComponent(root, hostKey, "du-2", RoleODU),
	)
	document.GNBs = append(document.GNBs, GNB{
		ID:                  "12348",
		IDLength:            24,
		Label:               "second",
		Lifecycle:           LifecycleActive,
		DeploymentManagerID: "host-1", VnfdID: "test-template",
		DesiredRunState: DesiredRunning,
		PLMNs:           []PLMN{{MCC: "404", MNC: "10"}},
		CUCPComponent:   "cp-2",
		CUUPComponents:  []string{"up-2"},
		DUComponents:    []string{"du-2"},
		RICComponents:   []string{"ric-1"},
	})
	if err := document.Validate(); err != nil {
		t.Fatalf("shared RIC rejected: %v", err)
	}

	document.GNBs[1].CUCPComponent = "cp-1"
	if err := document.Validate(); err == nil || !strings.Contains(err.Error(), "reuses component") {
		t.Fatalf("exclusive CU-CP reuse error = %v", err)
	}
}

func TestDocumentValidateRejectsInvalidTopology(t *testing.T) {
	tests := []struct {
		name   string
		want   string
		mutate func(*Document)
	}{
		{"schema", "schema_version", func(d *Document) { d.SchemaVersion = "v0" }},
		{"null components", "components must be a JSON array", func(d *Document) { d.Components = nil }},
		{"duplicate component", "is duplicated", func(d *Document) { d.Components = append(d.Components, d.Components[0]) }},
		{"dot component ID", "reserved directory name", func(d *Document) { d.Components[0].ID = "." }},
		{"dot-dot component ID", "reserved directory name", func(d *Document) { d.Components[0].ID = ".." }},
		{"expected function identity", "managed_element_id", func(d *Document) { d.Components[0].ExpectedFunction.ManagedElementID = "" }},
		{"active CU-CP missing", "cu_cp is required", func(d *Document) { d.GNBs[0].CUCPComponent = "" }},
		{"role mismatch", "want \"o-du\"", func(d *Document) { d.Components[2].Role = RoleOCUUP }},
		{"unknown reference", "unknown component", func(d *Document) { d.GNBs[0].DUComponents[0] = "du-missing" }},
		{"duplicate reference", "duplicates component reference", func(d *Document) { d.GNBs[0].DUComponents = []string{"du-1", "du-1"} }},
		{"bad host key", "host_key", func(d *Document) { d.Components[0].O1.HostKey = "not-a-key" }},
		{"ambiguous O1 credential", "private_key_file must be empty", func(d *Document) { d.Components[0].O1.PrivateKeyFile = filepath.Join(t.TempDir(), "key") }},
		{"relative snapshot", "snapshot_url", func(d *Document) { d.Components[0].Observability.SnapshotURL = "/snapshot" }},
		{"observability auth omitted", "observability.auth_mode", func(d *Document) { d.Components[0].Observability.AuthMode = "" }},
		{"observability token missing", "bearer_token_file", func(d *Document) { d.Components[0].Observability.BearerTokenFile = "" }},
		{"observability none with token", "must be empty for auth_mode", func(d *Document) { d.Components[0].Observability.AuthMode = ObservabilityAuthNone }},
		{"CU effective config absent", "effective_config_url", func(d *Document) { d.Components[0].Observability.EffectiveConfigURL = "" }},
		{"CU effective instance absent", "effective_config_instance", func(d *Document) { d.Components[0].Observability.EffectiveConfigInstance = "" }},
		{"RIC instance without URL", "must be empty when effective_config_url is empty", func(d *Document) { d.Components[3].Observability.EffectiveConfigInstance = "ric-1" }},
		{"CU local console absent", "local_operator.url", func(d *Document) { d.Components[0].LocalOperator.URL = "" }},
		{"CU maintenance credential absent", "maintenance_credential_file", func(d *Document) { d.Components[0].LocalOperator.MaintenanceCredentialFile = "" }},
		{"RIC credential without console", "must be empty when url is empty", func(d *Document) {
			d.Components[3].LocalOperator.MaintenanceCredentialFile = filepath.Join(t.TempDir(), "credential")
		}},
		{"two-digit MCC", "exactly 3", func(d *Document) { d.GNBs[0].PLMNs[0].MCC = "40" }},
		{"leading-zero gNB ID", "canonical unsigned decimal", func(d *Document) { d.GNBs[0].ID = "012347" }},
		{"gNB ID overflow", "does not fit", func(d *Document) { d.GNBs[0].ID = "16777216" }},
		{"null CU-UP list", "cu_ups must be a JSON array", func(d *Document) { d.GNBs[0].CUUPComponents = nil }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			document := validDocument(t)
			test.mutate(&document)
			err := document.Validate()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v; want substring %q", err, test.want)
			}
		})
	}
}

func TestDocumentValidateRejectsWildcardO1Destinations(t *testing.T) {
	for _, address := range []string{"0.0.0.0:830", "[::]:830", "*:830"} {
		t.Run(address, func(t *testing.T) {
			document := validDocument(t)
			document.Components[0].O1.Address = address
			if err := document.Validate(); err == nil {
				t.Fatalf("wildcard address %q accepted", address)
			}
		})
	}
}

func TestValidateLocalOperatorURL(t *testing.T) {
	valid := []string{
		"http://127.0.0.1:5080/local-config/",
		"http://127.25.9.4:65535/local-config/",
		"http://[::1]:5080/local-config/",
	}
	for _, raw := range valid {
		t.Run("valid "+raw, func(t *testing.T) {
			if err := ValidateLocalOperatorURL(raw); err != nil {
				t.Fatalf("valid local operator URL rejected: %v", err)
			}
		})
	}

	invalid := []string{
		"https://127.0.0.1:5080/local-config/",
		"http://localhost:5080/local-config/",
		"http://10.0.0.4:5080/local-config/",
		"http://0.0.0.0:5080/local-config/",
		"http://127.0.0.1/local-config/",
		"http://operator:secret@127.0.0.1:5080/local-config/",
		"http://127.0.0.1:5080/local-config",
		"http://127.0.0.1:5080/component/local-config/",
		"http://127.0.0.1:5080/local-config/?mode=edit",
		"http://127.0.0.1:5080/local-config/#lease",
		"http://127.0.0.1:5080/%6cocal-config/",
	}
	for _, raw := range invalid {
		t.Run("invalid "+raw, func(t *testing.T) {
			if err := ValidateLocalOperatorURL(raw); err == nil {
				t.Fatalf("unsafe local operator URL accepted: %q", raw)
			}
		})
	}
}

func TestDocumentValidateAllowsPartialDraft(t *testing.T) {
	document := EmptyDocument()
	document.GNBs = []GNB{{
		ID:                  "123",
		IDLength:            22,
		Label:               "draft",
		Lifecycle:           LifecycleDraft,
		DeploymentManagerID: "host-1", VnfdID: "test-template",
		DesiredRunState: DesiredStopped,
		PLMNs:           []PLMN{},
		CUUPComponents:  []string{},
		DUComponents:    []string{},
		RICComponents:   []string{},
	}}
	if err := document.Validate(); err != nil {
		t.Fatalf("partial draft rejected: %v", err)
	}
}

func TestManagedFunctionClass(t *testing.T) {
	tests := map[Role]string{
		RoleOCUCP: "GNBCUCPFunction",
		RoleOCUUP: "GNBCUUPFunction",
		RoleODU:   "GNBDUFunction",
		RoleRIC:   "NearRTRICFunction",
	}
	for role, want := range tests {
		if got := role.ManagedFunctionClass(); got != want {
			t.Errorf("%s.ManagedFunctionClass() = %q, want %q", role, got, want)
		}
	}
}

func validDocument(t *testing.T) Document {
	t.Helper()
	root := t.TempDir()
	hostKey := testHostKey(t)
	return Document{
		SchemaVersion: CurrentSchemaVersion,
		Components: []Component{
			testComponent(root, hostKey, "cp-1", RoleOCUCP),
			testComponent(root, hostKey, "up-1", RoleOCUUP),
			testComponent(root, hostKey, "du-1", RoleODU),
			testComponent(root, hostKey, "ric-1", RoleRIC),
		},
		GNBs: []GNB{{
			ID:                  "12347",
			IDLength:            24,
			Label:               "primary",
			Lifecycle:           LifecycleActive,
			DeploymentManagerID: "host-1", VnfdID: "test-template",
			DesiredRunState: DesiredRunning,
			PLMNs:           []PLMN{{MCC: "404", MNC: "10"}},
			CUCPComponent:   "cp-1",
			CUUPComponents:  []string{"up-1"},
			DUComponents:    []string{"du-1"},
			RICComponents:   []string{"ric-1"},
		}},
	}
}

func testComponent(root, hostKey, id string, role Role) Component {
	scope := ScopeGNB
	effectiveURL := "http://127.0.0.1:9080/" + id + "/effective-config"
	effectiveInstance := id
	localOperator := LocalOperatorEndpoint{
		URL:                       "http://127.0.0.1:9080/local-config/",
		MaintenanceCredentialFile: filepath.Join(root, id+".maintenance"),
	}
	if role == RoleRIC {
		scope = ScopeRICDomain
		effectiveURL = ""
		effectiveInstance = ""
		localOperator = LocalOperatorEndpoint{}
	}
	return Component{
		ID:   id,
		Role: role,
		ExpectedFunction: ManagedFunctionIdentity{
			ManagedElementID: "me-" + id,
			FunctionID:       "1",
		},
		O1: O1Endpoint{
			Address:      "127.0.0.1:830",
			Username:     "netconf",
			AuthMode:     AuthPasswordFile,
			PasswordFile: filepath.Join(root, id+".password"),
			HostKey:      hostKey,
		},
		Observability: ObservabilityEndpoint{
			Scope:                   scope,
			SnapshotURL:             "http://127.0.0.1:9080/" + id + "/observability",
			EffectiveConfigURL:      effectiveURL,
			EffectiveConfigInstance: effectiveInstance,
			AuthMode:                ObservabilityAuthBearerFile,
			BearerTokenFile:         filepath.Join(root, id+".observability-token"),
		},
		LocalOperator: localOperator,
	}
}

func testHostKey(t *testing.T) string {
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
