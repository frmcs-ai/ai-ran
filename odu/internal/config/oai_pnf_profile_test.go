// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config_test

import (
	"bufio"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/nrrf"
	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
	"github.com/mmt/mmt-studio-gnb/odu/internal/sib"
)

func TestOAIPNFDeploymentIsConfigOwnedAndCoherent(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", "..", ".."))
	profilePath := filepath.Join(root, "deployments", "oai-pnf", "odu.yaml")
	datastorePath := filepath.Join(root, "deployments", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", "o-du-1", "o1-datastore.json")
	cfg, _, err := config.LoadDeployment(profilePath, datastorePath)
	if err != nil {
		t.Fatalf("strict load %s + %s: %v", profilePath, datastorePath, err)
	}
	if err := cfg.ValidateRuntime(); err != nil {
		t.Fatalf("runtime validation: %v", err)
	}
	p, err := cell.Resolve(cfg)
	if err != nil {
		t.Fatalf("cell resolve: %v", err)
	}
	if p.DLBandwidthMHz != 100 || p.ULBandwidthMHz != 100 ||
		p.DLGridSize != 273 || p.ULGridSize != 273 ||
		p.NumTxAnt != 2 || p.NumRxAnt != 2 {
		t.Fatalf("resolved OAI profile = DL %dMHz/%dRB UL %dMHz/%dRB %dx%d, want 100MHz/273RB 2x2",
			p.DLBandwidthMHz, p.DLGridSize, p.ULBandwidthMHz, p.ULGridSize,
			p.NumTxAnt, p.NumRxAnt)
	}
	if p.PhysCellID != 1 || cfg.NFAPI.PeerProfile != "oai-pnf" ||
		!cfg.NFAPI.Enabled || !cfg.NFAPI.P7External {
		t.Fatalf("wrong OAI identity/transport: pci=%d profile=%q P5=%v externalP7=%v",
			p.PhysCellID, cfg.NFAPI.PeerProfile, cfg.NFAPI.Enabled, cfg.NFAPI.P7External)
	}
	if missing := cfg.MIBBlock().Missing(); len(missing) != 0 {
		t.Fatalf("MIB missing: %v", missing)
	}
	if missing := cfg.SIB1.Missing(); len(missing) != 0 {
		t.Fatalf("SIB1 missing: %v", missing)
	}
	if missing := cfg.RRCDedicated.Missing(); len(missing) != 0 {
		t.Fatalf("RRC dedicated missing: %v", missing)
	}
	rrc, err := sib.RRCSetupConfigFrom(cfg.RRCDedicated)
	if err != nil {
		t.Fatalf("RRC dedicated projection: %v", err)
	}
	if rrc, err = rrc.WithDLDataToULACKList([]int64{6, 7, 8, 9, 10, 11, 12, 13}); err != nil { // the dl-DataToUL-ACK of the captured Msg4 the pinned bytes come from
		t.Fatal(err)
	}
	if rrc.CSIMaxCodeRate != 1 || rrc.CSINrofPRBs != 3 || rrc.CSINrofSymbols != 1 {
		t.Fatalf("OAI PUCCH2 resource = rate index %d, %d PRBs x %d symbols; want explicit zeroDot15 and derived 3x1 for the 2x2 UCI payload",
			rrc.CSIMaxCodeRate, rrc.CSINrofPRBs, rrc.CSINrofSymbols)
	}
	// The whole scheduler policy is the O1 mmtSchedulerPolicy container:
	// one leaf per field of SchedulerConfig, all mandatory.
	if got, want := len(cfg.Scheduler.ToPolicy()), reflect.TypeOf(config.SchedulerConfig{}).NumField(); got != want {
		t.Fatalf("scheduler has %d configured values, want all %d", got, want)
	}
	radioPolicy, err := cfg.SchedulerRadio.ToPolicy()
	if err != nil {
		t.Fatalf("scheduler radio policy: %v", err)
	}
	if got := len(radioPolicy); got != 45 {
		t.Fatalf("scheduler radio has %d configured local values, want all 45", got)
	}
	if got := radioPolicy["ul-data-dmrs-symb-pos"]; got != 0x0884 {
		t.Fatalf("Msg3 DMRS mask=%#x, want symbols {2,7,11} from local TS 38.211 Table 6.4.1.1.3-3", got)
	}

	pnfBootstrap, err := os.ReadFile(filepath.Join(root, "deployments", "aws-devbox", "lab", "pnf.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, antenna := range []string{"nb_tx      = 2", "nb_rx      = 2"} {
		if !strings.Contains(string(pnfBootstrap), antenna) {
			t.Fatalf("AWS PNF bootstrap is missing qualified 2x2 capability %q", antenna)
		}
	}

	rigPath := filepath.Join(root, "deployments", "oai-pnf", "rig.env.example")
	rig := readEnvExample(t, rigPath)
	assertRigInt(t, rig, "OAI_UE_RESOURCE_BLOCKS", int(p.DLGridSize))
	assertRigInt(t, rig, "OAI_UE_NUMEROLOGY", int(p.SCSCommon))
	assertRigInt(t, rig, "OAI_UE_BAND", int(*cfg.SIB1.Band))
	assertRigInt(t, rig, "OAI_UE_RX_ANTENNAS", int(p.NumTxAnt))
	for _, key := range []string{"IMSI", "SUBSCRIBER_K", "SUBSCRIBER_OPC"} {
		if !strings.HasPrefix(rig[key], "REPLACE_WITH_") {
			t.Fatalf("%s must remain a non-secret placeholder in rig.env.example", key)
		}
	}

	// The OAI UE tunes -C to the SSB centre: the all-OAI control record
	// (docs/oai-pnf-interop-delta.md) used -C 3619200000 for its own
	// cell's SSB at NR-ARFCN 641280. The rig example must name THIS
	// cell's SSB, NRCellDU.ssbFrequency, converted per local TS 38.104
	// clause 5.4.2.1 (internal/nrrf).
	ssbKHz, err := nrrf.ARFCNToFrequencyKHz(*cfg.Management.Protocols.F1.MeasurementTimingCarrierARFCN)
	if err != nil {
		t.Fatal(err)
	}
	assertRigInt(t, rig, "OAI_UE_CENTER_FREQUENCY_HZ", int(ssbKHz*1000))

	scriptPath := filepath.Join(root, "deployments", "oai-pnf", "run-full-gnb.sh")
	scriptBytes, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(scriptBytes)
	for _, want := range []string{
		"load_data_file \"$RIG_CONFIG_PATH\"",
		"install_config \"$OAI_ODU_CONFIG\" \"$ODU_STARTUP_CONFIG\" \"$LOCAL_STARTUP_CONFIG_POLICY\"",
		"launch_managed odu \"$BIN/odu\" \"$ODU_STARTUP_CONFIG\"",
		"sed -E \"s#amfs:.*#amfs: [\\\"$AMF_ENDPOINT\\\"]#\" \"$CU_CONFIG\" > \"$CU_CONFIG_CANDIDATE\"",
		"-r \"$OAI_UE_RESOURCE_BLOCKS\"",
		"--ue-nb-ant-rx \"$OAI_UE_RX_ANTENNAS\"",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("launcher is missing config-owned operation %q", want)
		}
	}
	for _, forbidden := range []string{
		"CELLCFG=",
		"cat > \"$RUN/odu.yaml\"",
		"cat >> \"$RUN/odu.yaml\"",
		"sed -i \\",
		"-r 106",
		"--numerology 1",
		"--band 78",
		"-C 3619200000",
		"--ue-nb-ant-rx 2",
		"SUBSCRIBER_K=",
		"SUBSCRIBER_OPC=",
	} {
		if strings.Contains(script, forbidden) {
			t.Errorf("launcher still contains operational literal/construction %q", forbidden)
		}
	}
}

func readEnvExample(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	values := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("%s: invalid env line %q", path, line)
		}
		values[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), "'\"")
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return values
}

func assertRigInt(t *testing.T, rig map[string]string, key string, want int) {
	t.Helper()
	got, err := strconv.Atoi(rig[key])
	if err != nil {
		t.Fatalf("%s=%q is not an integer: %v", key, rig[key], err)
	}
	if got != want {
		t.Fatalf("%s=%d, want %d from odu.yaml", key, got, want)
	}
}
