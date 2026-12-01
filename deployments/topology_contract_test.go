// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deployments

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const topologySchemaV2 = "mmt.smo.topology/v3"

type deploymentTopology struct {
	SchemaVersion string                `json:"schema_version" yaml:"schema_version"`
	Revision      uint64                `json:"revision" yaml:"revision"`
	Components    []deploymentComponent `json:"components" yaml:"components"`
	GNBs          []deploymentGNB       `json:"gnbs" yaml:"gnbs"`
}

type deploymentComponent struct {
	ID               string                     `json:"id"`
	Role             string                     `json:"role"`
	ExpectedFunction deploymentExpectedFunction `json:"expected_function"`
	O1               deploymentO1               `json:"o1"`
	Observability    deploymentObservability    `json:"observability"`
	LocalOperator    deploymentLocalOperator    `json:"local_operator"`
}

type deploymentExpectedFunction struct {
	ManagedElementID string `json:"managed_element_id"`
	FunctionID       string `json:"function_id"`
}

type deploymentO1 struct {
	Address string `json:"address"`
}

type deploymentObservability struct {
	Scope                   string `json:"scope"`
	SnapshotURL             string `json:"snapshot_url"`
	EffectiveConfigURL      string `json:"effective_config_url"`
	EffectiveConfigInstance string `json:"effective_config_instance"`
	AuthMode                string `json:"auth_mode"`
	BearerTokenFile         string `json:"bearer_token_file"`
}

type deploymentLocalOperator struct {
	URL                       string `json:"url"`
	MaintenanceCredentialFile string `json:"maintenance_credential_file"`
}

type deploymentGNB struct {
	ID                  string `json:"id"`
	IDLength            int32  `json:"id_length"`
	Label               string `json:"label"`
	Lifecycle           string `json:"lifecycle"`
	DeploymentManagerID string `json:"deployment_manager_id"`
	VnfdID              string `json:"vnfd_id"`
	DesiredRunState     string `json:"desired_run_state"`
	PLMNs               []struct {
		MCC string `json:"mcc"`
		MNC string `json:"mnc"`
	} `json:"plmns"`
	CUCP  string   `json:"cu_cp"`
	CUUPs []string `json:"cu_ups"`
	DUs   []string `json:"dus"`
	RICs  []string `json:"rics"`
}

func TestEmptyTopologySeedsUseCanonicalSchema(t *testing.T) {
	for _, path := range []string{
		"dev-loopback/topology.json",
	} {
		t.Run(path, func(t *testing.T) {
			doc := readStrictTopology(t, path)
			assertEmptyTopologySeed(t, doc)
		})
	}
}

func TestHelmDefaultTopologySeedUsesCanonicalSchema(t *testing.T) {
	b, err := os.ReadFile("helm/gnb/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		SMO struct {
			TopologySeed deploymentTopology `yaml:"topologySeed"`
			Config       string             `yaml:"config"`
		} `yaml:"smo"`
	}
	if err := yaml.Unmarshal(b, &values); err != nil {
		t.Fatalf("parse Helm values: %v", err)
	}
	assertEmptyTopologySeed(t, values.SMO.TopologySeed)
	assertDashboardTopologyReconcileInterval(t, "Helm smo.config", []byte(values.SMO.Config))
}

func TestSMODeploymentsSetTopologyOperationPolicy(t *testing.T) {
	for _, path := range []string{
		"dev-loopback/smo.yaml",
	} {
		t.Run(path, func(t *testing.T) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			assertDashboardTopologyReconcileInterval(t, path, b)
		})
	}
}

func TestOAIPNFTopologyTemplateObservabilityContract(t *testing.T) {
	doc := readStrictTopology(t, "oai-pnf/smo-topology-seed.json")
	if doc.SchemaVersion != topologySchemaV2 || doc.Revision != 0 {
		t.Fatalf("template schema/revision = %q/%d, want %q/0", doc.SchemaVersion, doc.Revision, topologySchemaV2)
	}

	type expectedComponent struct {
		id        string
		instance  string
		authMode  string
		effective bool
	}
	want := map[string]expectedComponent{
		"near-rt-ric": {id: "near-rt-ric-1", authMode: "bearer-file"},
		"o-cu-cp":     {id: "o-cu-cp-1", instance: "dev-cu-cp", authMode: "none", effective: true},
		"o-cu-up":     {id: "o-cu-up-1", instance: "dev-cu-up", authMode: "none", effective: true},
		"o-du":        {id: "o-du-1", instance: "oai-du-1", authMode: "none", effective: true},
	}
	if len(doc.Components) != len(want) {
		t.Fatalf("template has %d components, want %d", len(doc.Components), len(want))
	}
	for _, component := range doc.Components {
		expected, ok := want[component.Role]
		if !ok {
			t.Fatalf("unexpected component role %q", component.Role)
		}
		if component.ID != expected.id {
			t.Errorf("%s id = %q, want %q", component.Role, component.ID, expected.id)
		}
		if component.O1.Address == "" {
			t.Errorf("%s O1 address is empty", component.Role)
		}
		obs := component.Observability
		if obs.SnapshotURL == "" || obs.AuthMode != expected.authMode {
			t.Errorf("%s observability snapshot/auth = %q/%q, want non-empty/%q", component.Role, obs.SnapshotURL, obs.AuthMode, expected.authMode)
		}
		if expected.effective {
			if obs.EffectiveConfigURL == "" || obs.EffectiveConfigInstance != expected.instance {
				t.Errorf("%s effective config = %q instance %q, want URL and %q", component.Role, obs.EffectiveConfigURL, obs.EffectiveConfigInstance, expected.instance)
			}
			if obs.BearerTokenFile != "" {
				t.Errorf("%s bearer_token_file must be empty for auth_mode none", component.Role)
			}
		} else {
			if obs.EffectiveConfigURL != "" || obs.EffectiveConfigInstance != "" {
				t.Errorf("%s must not invent an effective-config contract", component.Role)
			}
			if !strings.HasPrefix(obs.BearerTokenFile, "/") {
				t.Errorf("%s bearer_token_file = %q, want absolute protected-file reference", component.Role, obs.BearerTokenFile)
			}
		}
	}
	if len(doc.GNBs) != 1 {
		t.Fatalf("template has %d gNBs, want 1", len(doc.GNBs))
	}
	gnb := doc.GNBs[0]
	if gnb.ID != "25" || gnb.IDLength != 32 || gnb.Lifecycle != "active" ||
		gnb.CUCP != "o-cu-cp-1" ||
		!reflect.DeepEqual(gnb.CUUPs, []string{"o-cu-up-1"}) ||
		!reflect.DeepEqual(gnb.DUs, []string{"o-du-1"}) ||
		!reflect.DeepEqual(gnb.RICs, []string{"near-rt-ric-1"}) {
		t.Fatalf("template gNB relationship is not the configured gNB 25 CU/DU/RIC graph: %+v", gnb)
	}
}

func TestOAIPNFRequiresExplicitBasicDashboardAuth(t *testing.T) {
	rig := readEnvAssignments(t, "oai-pnf/rig.env.example")
	if rig["SMO_DASHBOARD_AUTH_MODE"] != "basic" {
		t.Fatalf("AWS dashboard auth mode = %q, want explicit basic", rig["SMO_DASHBOARD_AUTH_MODE"])
	}
	for _, key := range []string{
		"SMO_DASHBOARD_AUTH_USERNAME",
		"SMO_DASHBOARD_AUTH_PASSWORD",
		"SMO_DASHBOARD_AUTH_REALM",
	} {
		if !strings.HasPrefix(rig[key], "REPLACE_WITH_") {
			t.Errorf("%s must remain an explicit operator-supplied placeholder, got %q", key, rig[key])
		}
	}
	if usersFile := rig["SMO_DASHBOARD_AUTH_USERS_FILE"]; !strings.HasPrefix(usersFile, "/") {
		t.Fatalf("SMO_DASHBOARD_AUTH_USERS_FILE = %q, want an explicit absolute path", usersFile)
	}

	raw, err := os.ReadFile("oai-pnf/run-full-gnb.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	for _, required := range []string{
		"SMO_DASHBOARD_AUTH_MODE SMO_DASHBOARD_AUTH_USERNAME",
		"SMO_DASHBOARD_AUTH_PASSWORD SMO_DASHBOARD_AUTH_USERS_FILE",
		"SMO_DASHBOARD_AUTH_REALM",
		`[ "$SMO_DASHBOARD_AUTH_MODE" = "basic" ]`,
		`[[ "$SMO_DASHBOARD_AUTH_USERNAME" != REPLACE_WITH_* ]]`,
		`[[ "$SMO_DASHBOARD_AUTH_PASSWORD" != REPLACE_WITH_* ]]`,
		`[[ "$SMO_DASHBOARD_AUTH_REALM" != REPLACE_WITH_* ]]`,
		`DASHBOARD_PASSWORD_HASH=$(printf '%s' "$SMO_DASHBOARD_AUTH_PASSWORD" | "$BIN/smo" hash-password)`,
		`install_secret_value "$SMO_DASHBOARD_AUTH_USERNAME:$DASHBOARD_PASSWORD_HASH"`,
		`chmod 0600 "$temporary"`,
		"unset SMO_DASHBOARD_AUTH_USERNAME SMO_DASHBOARD_AUTH_PASSWORD DASHBOARD_PASSWORD_HASH",
	} {
		if !strings.Contains(script, required) {
			t.Errorf("AWS launcher is missing dashboard-auth contract %q", required)
		}
	}
	hashAt := strings.Index(script, `DASHBOARD_PASSWORD_HASH=$(printf '%s' "$SMO_DASHBOARD_AUTH_PASSWORD"`)
	writeAt := strings.Index(script, `install_secret_value "$SMO_DASHBOARD_AUTH_USERNAME:$DASHBOARD_PASSWORD_HASH"`)
	unsetAt := strings.Index(script, "unset SMO_DASHBOARD_AUTH_USERNAME SMO_DASHBOARD_AUTH_PASSWORD DASHBOARD_PASSWORD_HASH")
	launchAt := strings.Index(script, "launch_managed smo")
	if hashAt < 0 || writeAt <= hashAt || unsetAt <= writeAt || launchAt <= unsetAt {
		t.Fatalf("dashboard credential provisioning must hash, write, and unset plaintext before SMO launch: hash=%d write=%d unset=%d launch=%d",
			hashAt, writeAt, unsetAt, launchAt)
	}
	if strings.Contains(script, `printf '%s\n' "$SMO_DASHBOARD_AUTH_PASSWORD"`) {
		t.Fatal("AWS launcher must never serialize the plaintext dashboard password")
	}
}

func TestOAIPNFFailClosedDashboardTLSAndA1Callback(t *testing.T) {
	rig := readEnvAssignments(t, "oai-pnf/rig.env.example")
	if !strings.HasPrefix(rig["SMO_DASHBOARD_PUBLIC_HOST"], "REPLACE_WITH_") {
		t.Fatalf("SMO_DASHBOARD_PUBLIC_HOST must remain operator supplied, got %q", rig["SMO_DASHBOARD_PUBLIC_HOST"])
	}
	for _, key := range []string{
		"SMO_DASHBOARD_TLS_CERT_FILE",
		"SMO_DASHBOARD_TLS_KEY_FILE",
		"SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE",
		"RIC_A1_CALLBACK_BEARER_TOKEN_FILE",
	} {
		if !strings.HasPrefix(rig[key], "/") {
			t.Errorf("%s = %q, want explicit absolute path", key, rig[key])
		}
	}
	if rig["SMO_DASHBOARD_TLS_CERTIFICATE_POLICY"] != "initialize-missing" {
		t.Fatalf("certificate policy = %q, want explicit initialize-missing", rig["SMO_DASHBOARD_TLS_CERTIFICATE_POLICY"])
	}
	if rig["SMO_A1_STATUS_CALLBACK_LISTENER_MODE"] != "dedicated-loopback" ||
		rig["SMO_A1_STATUS_CALLBACK_LISTEN_ADDR"] != "127.0.0.1:7091" ||
		rig["SMO_A1_STATUS_CALLBACK_URL"] != "http://127.0.0.1:7091/a1/status" {
		t.Fatalf("AWS A1 callback profile is not exact dedicated loopback: mode=%q listen=%q url=%q",
			rig["SMO_A1_STATUS_CALLBACK_LISTENER_MODE"], rig["SMO_A1_STATUS_CALLBACK_LISTEN_ADDR"],
			rig["SMO_A1_STATUS_CALLBACK_URL"])
	}
	if rig["SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE"] == rig["RIC_A1_CALLBACK_BEARER_TOKEN_FILE"] {
		t.Fatal("SMO and RIC callback bearers must use distinct component-owned files")
	}
	for key := range rig {
		if key == "SMO_A1_STATUS_CALLBACK_BEARER_TOKEN" {
			t.Fatal("callback bearer plaintext must not be stored in rig.env")
		}
	}

	raw, err := os.ReadFile("oai-pnf/run-full-gnb.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	for _, required := range []string{
		"SMO_DASHBOARD_LISTEN_ADDR SMO_DASHBOARD_PUBLIC_HOST",
		"SMO_DASHBOARD_TLS_CERT_FILE SMO_DASHBOARD_TLS_KEY_FILE",
		"SMO_DASHBOARD_TLS_CERTIFICATE_POLICY SMO_DASHBOARD_TLS_VALID_DAYS",
		`DASHBOARD_TLS_SAN="IP:$SMO_DASHBOARD_PUBLIC_HOST"`,
		`DASHBOARD_TLS_SAN="DNS:$SMO_DASHBOARD_PUBLIC_HOST"`,
		`case "$SMO_DASHBOARD_TLS_CERTIFICATE_POLICY" in`,
		"replace|initialize-missing",
		`-addext "subjectAltName=$DASHBOARD_TLS_SAN"`,
		`chmod 0600 "$SMO_DASHBOARD_TLS_KEY_FILE"`,
		`chmod 0644 "$SMO_DASHBOARD_TLS_CERT_FILE"`,
		`openssl x509 -in "$cert" -noout -checkend 0`,
		`validate_dashboard_certificate "$SMO_DASHBOARD_TLS_CERT_FILE" "$SMO_DASHBOARD_TLS_KEY_FILE"`,
		`A1_CALLBACK_TOKEN=$(openssl rand -hex 32)`,
		`"$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE"`,
		`install_secret_value "$A1_CALLBACK_TOKEN" "$callback_bearer_file"`,
		`unset A1_CALLBACK_TOKEN`,
		`cacert = "$SMO_DASHBOARD_TLS_CERT_FILE"`,
		`"https://$SMO_DASHBOARD_PUBLIC_HOST:$DASHBOARD_BIND_PORT/healthz"`,
		"SMO public dashboard unexpectedly accepted plaintext HTTP",
	} {
		if !strings.Contains(script, required) {
			t.Errorf("AWS launcher is missing fail-closed TLS/A1 contract %q", required)
		}
	}
	if strings.Contains(script, "--insecure") || strings.Contains(script, " -k ") {
		t.Fatal("AWS HTTPS readiness must validate the configured certificate, not bypass verification")
	}
	provisionAt := strings.Index(script, "provisioning explicit AWS dashboard TLS certificate")
	launchAt := strings.Index(script, "launch_managed smo")
	verifyAt := strings.Index(script, "smo_https_ready()")
	if provisionAt < 0 || launchAt <= provisionAt || verifyAt <= launchAt {
		t.Fatalf("TLS must be provisioned before SMO launch and verified after it: provision=%d launch=%d verify=%d",
			provisionAt, launchAt, verifyAt)
	}
}

func TestOAIPNFFailClosedUserPlaneAndFailureEvidence(t *testing.T) {
	rig := readEnvAssignments(t, "oai-pnf/rig.env.example")
	for key, want := range map[string]string{
		"CORE_EXPECTED_UPF_MODE":    "socket",
		"CORE_EXPECTED_DEFAULT_QFI": "1",
		"N3_CAPTURE_UDP_PORT":       "2152",
		"F1U_CAPTURE_INTERFACE":     "lo",
		"F1U_CAPTURE_UDP_PORT":      "2152",
		"FAILURE_RETENTION_POLICY":  "retain-estate-for-diagnostics",
	} {
		if got := rig[key]; got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	for _, key := range []string{"DIAGNOSTICS_DIR", "N3_CAPTURE_FILE", "F1U_CAPTURE_FILE"} {
		if !strings.HasPrefix(rig[key], "/") {
			t.Errorf("%s = %q, want explicit absolute path", key, rig[key])
		}
	}
	if !strings.HasPrefix(rig["N3_CAPTURE_INTERFACE"], "REPLACE_WITH_") {
		t.Fatalf("N3_CAPTURE_INTERFACE must remain operator supplied, got %q", rig["N3_CAPTURE_INTERFACE"])
	}

	raw, err := os.ReadFile("oai-pnf/run-full-gnb.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	for _, required := range []string{
		`[ "$LIVE_UPF_MODE" = "$CORE_EXPECTED_UPF_MODE" ]`,
		`[ "$LIVE_DEFAULT_QFI" = "$CORE_EXPECTED_DEFAULT_QFI" ]`,
		`[ "$K3D_BRIDGE_DEVICE" = "$N3_CAPTURE_INTERFACE" ]`,
		`-- tcpdump -i "$N3_CAPTURE_INTERFACE"`,
		`-- tcpdump -i "$F1U_CAPTURE_INTERFACE"`,
		`sudo chown "$runtime_uid:$runtime_gid" "$capture_file"`,
		`collect_failure_diagnostics "$status"`,
		`case "$state" in inactive|failed|"")`,
		`[ "$FAILURE_RETENTION_POLICY" = stop-all ]`,
		`retaining managed estate for diagnosis`,
		`"$bundle/n3-gtpu-summary.txt"`,
		`"$bundle/f1u-gtpu-summary.txt"`,
		`result:"fail"`,
	} {
		if !strings.Contains(script, required) {
			t.Errorf("AWS launcher is missing user-plane diagnostic contract %q", required)
		}
	}
}

func TestOAIPNFLauncherBashSyntax(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash syntax check runs in Linux CI and the AWS host")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	for _, path := range []string{
		"oai-pnf/run-full-gnb.sh",
		"dev-loopback/setup.sh",
	} {
		cmd := exec.Command(bash, "-n", path)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("bash -n %s: %v\n%s", path, err, output)
		}
	}
}

func TestCallbackBearerIsDistinctDeploymentOwnedSecret(t *testing.T) {
	for _, path := range []string{"dev-loopback/setup.sh"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		script := string(raw)
		for _, required := range []string{
			"openssl rand -hex 32",
			"SMO_CALLBACK_TOKEN",
			"RIC_CALLBACK_TOKEN",
			`cmp -s "$SMO_CALLBACK_TOKEN" "$RIC_CALLBACK_TOKEN"`,
			`chmod 0600 "$SMO_CALLBACK_TOKEN" "$RIC_CALLBACK_TOKEN"`,
			"unset A1_CALLBACK_TOKEN",
		} {
			if !strings.Contains(script, required) {
				t.Errorf("%s is missing callback bearer contract %q", path, required)
			}
		}
	}
	raw, err := os.ReadFile("helm/gnb/templates/deployment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	helm := string(raw)
	for _, required := range []string{
		"key: ric-http-token",
		"key: a1-callback-token",
		"path: a1-callback-token",
		"mode: 0400",
	} {
		if !strings.Contains(helm, required) {
			t.Errorf("Helm deployment is missing distinct callback secret contract %q", required)
		}
	}
}

func readEnvAssignments(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	assignments := make(map[string]string)
	for lineNo, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) == "" {
			t.Fatalf("%s line %d is not a KEY=value assignment", path, lineNo+1)
		}
		if _, exists := assignments[key]; exists {
			t.Fatalf("%s contains duplicate key %q", path, key)
		}
		assignments[key] = value
	}
	return assignments
}

func readStrictTopology(t *testing.T, path string) deploymentTopology {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	var doc deploymentTopology
	if err := decoder.Decode(&doc); err != nil {
		t.Fatalf("strict decode %s: %v", path, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		t.Fatalf("%s contains trailing JSON data", path)
	}
	return doc
}

func assertEmptyTopologySeed(t *testing.T, doc deploymentTopology) {
	t.Helper()
	if doc.SchemaVersion != topologySchemaV2 || doc.Revision != 0 {
		t.Fatalf("seed schema/revision = %q/%d, want %q/0", doc.SchemaVersion, doc.Revision, topologySchemaV2)
	}
	if doc.Components == nil || len(doc.Components) != 0 || doc.GNBs == nil || len(doc.GNBs) != 0 {
		t.Fatalf("generic seed must contain explicit empty components and gnbs arrays: %+v", doc)
	}
}

func assertDashboardTopologyReconcileInterval(t *testing.T, name string, raw []byte) {
	t.Helper()
	var config struct {
		Dashboard struct {
			Enable                     bool   `yaml:"enable"`
			TopologyFile               string `yaml:"topology_file"`
			TopologyReconcileInterval  string `yaml:"topology_reconcile_interval"`
			TopologyPreflightWorkers   int    `yaml:"topology_preflight_workers"`
			TopologyPreflightRedirects int    `yaml:"topology_preflight_max_redirects"`
			TopologyFormMaxBytes       int64  `yaml:"topology_form_max_bytes"`
			TopologyDeleteFormMaxBytes int64  `yaml:"topology_delete_form_max_bytes"`
			LocalConfigProxyMaxBody    int64  `yaml:"local_config_proxy_max_body_bytes"`
			LocalConfigProxyTimeout    string `yaml:"local_config_proxy_target_timeout"`
			ProtocolEvidence           *struct {
				FetchTimeout string `yaml:"fetch_timeout"`
			} `yaml:"protocol_evidence"`
		} `yaml:"dashboard"`
	}
	if err := yaml.Unmarshal(raw, &config); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	dashboard := config.Dashboard
	// The trace-enabled profile allows a 15s component decode within a 25s
	// proxy budget. Non-trace profiles retain their explicit 8s policy.
	expectedProxyTimeout := "8s"
	if dashboard.ProtocolEvidence != nil {
		expectedProxyTimeout = "25s"
		if dashboard.ProtocolEvidence.FetchTimeout != expectedProxyTimeout {
			t.Fatalf("%s protocol fetch budget must match the selected trace proxy policy", name)
		}
	}
	if !dashboard.Enable || dashboard.TopologyFile == "" || dashboard.TopologyReconcileInterval != "30s" ||
		dashboard.TopologyPreflightWorkers != 4 || dashboard.TopologyPreflightRedirects != 10 ||
		dashboard.TopologyFormMaxBytes != 262144 || dashboard.TopologyDeleteFormMaxBytes != 32768 ||
		dashboard.LocalConfigProxyMaxBody != 262144 || dashboard.LocalConfigProxyTimeout != expectedProxyTimeout {
		t.Fatalf("%s dashboard topology operation policy is incomplete: %+v", name, dashboard)
	}
}
