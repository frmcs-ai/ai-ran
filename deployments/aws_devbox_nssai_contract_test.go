// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deployments

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestAWSUERuntimeComesOnlyFromProtectedLocalConfiguration(t *testing.T) {
	if _, err := os.Stat("aws-devbox/lab/ue.conf"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tracked runtime UE config must not exist, stat error = %v", err)
	}

	policy := parseNSSAIContractEnv(t, "aws-devbox/multi-ue.env")
	allowedPolicy := map[string]bool{
		"NUE_TOTAL_UE_COUNT":                    true,
		"NUE_STAGGER_SECONDS":                   true,
		"NUE_REGISTRATION_WAIT_SECONDS":         true,
		"NUE_SEQUENTIAL":                        true,
		"NUE_SEQUENTIAL_WAIT_SECONDS":           true,
		"NUE_RESERVED_SYSTEM_CORES":             true,
		"NUE_MEMORY_MB_PER_UE":                  true,
		"NUE_PRIMARY_START_ATTEMPTS":            true,
		"NUE_PRIMARY_START_POLL_SECONDS":        true,
		"NUE_PRIMARY_REG_ATTEMPTS":              true,
		"NUE_PRIMARY_REG_POLL_SECONDS":          true,
		"TWO_UE_JOIN_DELAY_SECONDS":             true,
		"TWO_UE_REGISTRATION_ATTEMPTS":          true,
		"TWO_UE_REGISTRATION_POLL_SECONDS":      true,
		"MEASUREMENT_RUN_COUNT":                 true,
		"MEASUREMENT_REGISTRATION_ATTEMPTS":     true,
		"MEASUREMENT_REGISTRATION_POLL_SECONDS": true,
		"MEASUREMENT_STALE_STOP_WAIT_SECONDS":   true,
		"MEASUREMENT_KILL_SETTLE_SECONDS":       true,
	}
	for key := range policy {
		if !allowedPolicy[key] {
			t.Fatalf("multi-ue.env contains non-policy key %q", key)
		}
	}
	for key := range allowedPolicy {
		if _, ok := policy[key]; !ok {
			t.Fatalf("multi-ue.env is missing policy key %q", key)
		}
	}

	helper := mustReadNSSAIContractFile(t, "aws-devbox/ue-runtime-lib.sh")
	for _, fragment := range []string{
		`[ ! -L "$path" ]`,
		`400|600`,
		`owner=$(stat -c '%u' -- "$path")`,
		`temporary=$(mktemp "$directory/.ue.conf.XXXXXX")`,
		`trap cleanup_ue_runtime_temp EXIT HUP INT TERM`,
		`chmod 0600 -- "$temporary"`,
		`[ "$(stat -c '%u:%a' -- "$destination")" = "$(id -u):600" ]`,
		`mnc_length = $UE_MNC_SIZE;`,
		`pdu_sessions = ({`,
		`id = $UE_PDU_SESSION_ID;`,
		`type = "$UE_PDU_SESSION_TYPE";`,
		`dnn = "$UE_PDU_SESSION_DNN";`,
		`nssai_sst = $UE_PDU_SESSION_SST;`,
		`ue_runtime_sd_literal "$UE_PDU_SESSION_SD" sd_literal`,
	} {
		if !strings.Contains(helper, fragment) {
			t.Fatalf("UE runtime helper is missing %q", fragment)
		}
	}

	requiredRigKeys := []string{
		"UE_MNC_SIZE",
		"UE_PDU_SESSION_ID",
		"UE_PDU_SESSION_TYPE",
		"UE_PDU_SESSION_DNN",
		"UE_PDU_SESSION_SST",
		"UE_PDU_SESSION_SD",
	}
	for _, scriptPath := range []string{
		"aws-devbox/run-2ue.sh",
		"aws-devbox/run-nue.sh",
	} {
		script := mustReadNSSAIContractFile(t, scriptPath)
		for _, key := range requiredRigKeys {
			if !strings.Contains(script, key) {
				t.Fatalf("%s does not require protected rig key %s", scriptPath, key)
			}
		}
		for _, fragment := range []string{
			`ue_runtime_validate_rig_file "$RIG_CONFIG"`,
			`kubectl exec -i`,
			`<<SQL`,
			`ue_runtime_render_config`,
			`unset -v SUBSCRIBER_K SUBSCRIBER_OPC`,
			`readonly "${oai_keys[@]}"`,
			`readonly "${policy_keys[@]}"`,
		} {
			if !strings.Contains(script, fragment) {
				t.Fatalf("%s is missing %q", scriptPath, fragment)
			}
		}
		if strings.Contains(script, "MULTI_UE_DNN") ||
			strings.Contains(script, "MULTI_UE_NSSAI") {
			t.Fatalf("%s still reads session identity from tracked policy", scriptPath)
		}
		if regexp.MustCompile(`(?m)\bpsql\b[^\n]*\s-c(?:\s|$)`).MatchString(script) {
			t.Fatalf("%s passes SQL through psql argv", scriptPath)
		}
		if strings.Contains(script, "sqn=EXCLUDED.sqn") {
			t.Fatalf("%s resets live authentication sequence state during idempotent provisioning", scriptPath)
		}
		if strings.Contains(script, " +  ") {
			t.Fatalf("%s contains a stray patch-marker argument", scriptPath)
		}
	}

	deployCore := mustReadNSSAIContractFile(t, "aws-devbox/deploy-core.sh")
	if strings.Contains(deployCore, "ue.conf") {
		t.Fatal("deploy-core.sh must not stage or install a runtime UE config")
	}
	if strings.Contains(deployCore, "|| true") {
		t.Fatal("deploy-core.sh must not suppress a failed core deployment")
	}
	ignoreFile := mustReadNSSAIContractFile(t, "oai-pnf/.gitignore")
	if !regexp.MustCompile(`(?m)^rig\.env\s*$`).MatchString(ignoreFile) {
		t.Fatal("protected local rig.env must remain ignored")
	}

	assignedFiles := []string{
		"aws-devbox/multi-ue.env",
		"aws-devbox/run-2ue.sh",
		"aws-devbox/run-nue.sh",
		"aws-devbox/ue-runtime-lib.sh",
		"aws-devbox/README.md",
		"oai-pnf/BRINGUP.md",
		"../docs/multi-ue-scale.md",
		"../docs/oai-pnf-interop-delta.md",
	}
	literalIMSI := regexp.MustCompile(`\b[0-9]{15}\b`)
	literalAuthSecret := regexp.MustCompile(`(?i)\b[0-9a-f]{32}\b`)
	for _, path := range assignedFiles {
		content := mustReadNSSAIContractFile(t, path)
		if literalIMSI.MatchString(content) {
			t.Fatalf("%s contains a literal 15-digit subscriber identity", path)
		}
		if literalAuthSecret.MatchString(content) {
			t.Fatalf("%s contains literal 128-bit authentication material", path)
		}
	}
}

func TestAWSUEAndO1SliceIdentityUseSST1NoSD(t *testing.T) {
	o1Raw := mustReadNSSAIContractFile(t, "oai-pnf/nf-deployment-packages/aws-oai-rfsim-2x2/o-du-1/o1-datastore.json")
	var o1Document any
	if err := json.Unmarshal([]byte(o1Raw), &o1Document); err != nil {
		t.Fatalf("decode O1 CM seed: %v", err)
	}
	slices := collectPLMNInfoEntries(o1Document)
	if len(slices) == 0 {
		t.Fatal("O1 CM seed contains no pLMNInfoList entries")
	}
	for i, slice := range slices {
		if got, ok := slice["sst"].(float64); !ok || got != 1 {
			t.Fatalf("O1 slice %d SST = %#v, want 1", i, slice["sst"])
		}
		if got, ok := slice["sd"].(string); !ok || got != "FF:FF:FF" {
			t.Fatalf("O1 slice %d SD = %#v, want no-SD octets FF:FF:FF", i, slice["sd"])
		}
	}
}

func mustReadNSSAIContractFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func parseNSSAIContractEnv(t *testing.T, path string) map[string]string {
	t.Helper()
	values := make(map[string]string)
	for _, rawLine := range strings.Split(mustReadNSSAIContractFile(t, path), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("%s contains malformed environment line %q", path, rawLine)
		}
		values[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return values
}

func collectPLMNInfoEntries(value any) []map[string]any {
	var entries []map[string]any
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if key == "pLMNInfoList" {
				if list, ok := child.([]any); ok {
					for _, item := range list {
						if entry, ok := item.(map[string]any); ok {
							entries = append(entries, entry)
						}
					}
				}
				continue
			}
			entries = append(entries, collectPLMNInfoEntries(child)...)
		}
	case []any:
		for _, child := range node {
			entries = append(entries, collectPLMNInfoEntries(child)...)
		}
	}
	return entries
}
