// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package helm holds a render test for the gnb chart: it substitutes
// the chart's config templates the way Helm would and reconciles the
// resulting F1/E2 endpoints with internal/confcheck. This catches
// endpoint drift in the chart (a peer Service renamed, a port
// changed on one side only) in CI without needing a Helm binary.
package helm

import (
	"bytes"
	"encoding/json"
	"fmt"
	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/confcheck"
	"gopkg.in/yaml.v3"
)

const releaseName = "rel"

var (
	defineRe = regexp.MustCompile(`(?s)\{\{-\s*define\s+"gnb\.config\.([\w-]+)"\s*-\}\}(.*?)\{\{-\s*end\s*-\}\}`)
	portRe   = regexp.MustCompile(`\{\{ \.Values\.ports\.(\w+) \}\}`)
	valueRe  = regexp.MustCompile(`\{\{\s*(toJson\s+)?\.Values\.([A-Za-z0-9_.-]+)(?:\s*\|\s*(quote))?\s*\}\}`)
	hasKeyRe = regexp.MustCompile(`(?s)\{\{\s*if\s+hasKey\s+\.Values\.([A-Za-z0-9_.-]+)\s+"([A-Za-z0-9_.-]+)"\s*\}\}(.*?)\{\{\s*end\s*\}\}`)
	ifNotRe  = regexp.MustCompile(`(?s)\{\{-?\s*if\s+not\s+\.Values\.([A-Za-z0-9_.-]+)\s*\}\}(.*?)\{\{-?\s*end\s*\}\}`)
)

// renderConfigs parses templates/_configs.tpl, substitutes the
// release name and the ports from values.yaml, and returns each NF's
// rendered YAML keyed by NF name.
func renderConfigs(t *testing.T) map[string]string {
	t.Helper()
	tpl, err := os.ReadFile("gnb/templates/_configs.tpl")
	if err != nil {
		t.Fatalf("read _configs.tpl: %v", err)
	}
	var vals struct {
		Ports map[string]int `yaml:"ports"`
		ODU   struct {
			LogRingEntries int `yaml:"logRingEntries"`
			Access         struct {
				PendingRAEntries int    `yaml:"pendingRAEntries"`
				PendingRATTL     string `yaml:"pendingRATTL"`
			} `yaml:"access"`
		} `yaml:"odu"`
		SMO struct {
			Config string `yaml:"config"`
		} `yaml:"smo"`
	}
	vb, err := os.ReadFile("gnb/values.yaml")
	if err != nil {
		t.Fatalf("read values.yaml: %v", err)
	}
	if err := yaml.Unmarshal(vb, &vals); err != nil {
		t.Fatalf("parse values.yaml: %v", err)
	}
	var allValues map[string]any
	if err := yaml.Unmarshal(vb, &allValues); err != nil {
		t.Fatalf("parse generic values.yaml: %v", err)
	}

	out := map[string]string{}
	for _, m := range defineRe.FindAllStringSubmatch(string(tpl), -1) {
		name, body := m[1], m[2]
		if vals.SMO.Config == "" {
			t.Fatal("values.smo.config is empty")
		}
		body = strings.ReplaceAll(body, "{{ tpl .Values.smo.config . }}", vals.SMO.Config)
		body = regexp.MustCompile(`\{\{ \.Release\.Name \}\}`).ReplaceAllString(body, releaseName)
		body = portRe.ReplaceAllStringFunc(body, func(s string) string {
			key := portRe.FindStringSubmatch(s)[1]
			p, ok := vals.Ports[key]
			if !ok {
				t.Fatalf("config references unknown port %q", key)
			}
			return strconv.Itoa(p)
		})
		body = ifNotRe.ReplaceAllStringFunc(body, func(expr string) string {
			m := ifNotRe.FindStringSubmatch(expr)
			var value any = allValues
			for _, part := range strings.Split(m[1], ".") {
				mapping, ok := value.(map[string]any)
				if !ok {
					t.Fatalf("if-not path %q traverses non-map at %q", m[1], part)
				}
				value, ok = mapping[part]
				if !ok {
					t.Fatalf("if-not path %q is missing key %q", m[1], part)
				}
			}
			enabled, ok := value.(bool)
			if !ok {
				t.Fatalf("if-not path %q resolves to %T, want bool", m[1], value)
			}
			if enabled {
				return ""
			}
			return m[2]
		})
		body = hasKeyRe.ReplaceAllStringFunc(body, func(expr string) string {
			m := hasKeyRe.FindStringSubmatch(expr)
			var value any = allValues
			for _, part := range strings.Split(m[1], ".") {
				mapping, ok := value.(map[string]any)
				if !ok {
					t.Fatalf("hasKey path %q traverses non-map at %q", m[1], part)
				}
				value, ok = mapping[part]
				if !ok {
					t.Fatalf("hasKey path %q is missing key %q", m[1], part)
				}
			}
			mapping, ok := value.(map[string]any)
			if !ok {
				t.Fatalf("hasKey path %q does not resolve to a map", m[1])
			}
			if _, present := mapping[m[2]]; !present {
				return ""
			}
			return m[3]
		})
		body = valueRe.ReplaceAllStringFunc(body, func(expr string) string {
			return renderValue(t, expr, allValues)
		})
		if vals.ODU.LogRingEntries <= 0 || vals.ODU.Access.PendingRAEntries <= 0 || vals.ODU.Access.PendingRATTL == "" {
			t.Fatal("values.odu logging/access limits must be explicit and positive")
		}
		body = strings.ReplaceAll(body, "{{ .Values.odu.logRingEntries }}", strconv.Itoa(vals.ODU.LogRingEntries))
		body = strings.ReplaceAll(body, "{{ .Values.odu.access.pendingRAEntries }}", strconv.Itoa(vals.ODU.Access.PendingRAEntries))
		body = strings.ReplaceAll(body, "{{ .Values.odu.access.pendingRATTL }}", vals.ODU.Access.PendingRATTL)
		if regexp.MustCompile(`\{\{`).MatchString(body) {
			t.Fatalf("unsubstituted template var in %s config", name)
		}
		out[name] = body
	}
	if len(out) == 0 {
		t.Fatal("no config define blocks found")
	}
	return out
}

func renderValue(t *testing.T, expr string, values map[string]any) string {
	t.Helper()
	m := valueRe.FindStringSubmatch(expr)
	if m == nil {
		t.Fatalf("unsupported value expression %q", expr)
	}
	var value any = values
	for _, part := range strings.Split(m[2], ".") {
		mapping, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("value path %q traverses non-map at %q", m[2], part)
		}
		value, ok = mapping[part]
		if !ok {
			t.Fatalf("value path %q is missing key %q", m[2], part)
		}
	}
	if strings.TrimSpace(m[1]) == "toJson" {
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("toJson %q: %v", m[2], err)
		}
		return string(b)
	}
	if m[3] == "quote" {
		return strconv.Quote(fmt.Sprint(value))
	}
	switch v := value.(type) {
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	default:
		t.Fatalf("unsupported scalar type %T at values.%s", value, m[2])
		return ""
	}
}

// TestChartEndpointsConsistent renders the chart configs and asserts
// the F1/E2 wiring reconciles — the same guarantee gnbcheck gives a
// hand-written deployment, proven here for the chart's output.
func TestChartEndpointsConsistent(t *testing.T) {
	cfgs := renderConfigs(t)

	var odu struct {
		Management struct {
			Protocols struct {
				F1 struct {
					CU   []string `yaml:"cu"`
					DSCP *uint8   `yaml:"dscp"`
				} `yaml:"f1"`
				E2 struct {
					RIC []string `yaml:"ric"`
				} `yaml:"e2"`
			} `yaml:"protocols"`
		} `yaml:"management"`
		Bridge map[string]any `yaml:"bridge"`
		Access map[string]any `yaml:"access"`
		NFAPI  map[string]any `yaml:"nfapi"`
		GTPU   map[string]any `yaml:"gtpu"`
	}
	var ocucp struct {
		F1AP struct {
			BindAddr string `yaml:"bind_addr"`
			DSCP     *uint8 `yaml:"dscp"`
		} `yaml:"f1ap"`
		E1AP struct {
			LocalAddr string `yaml:"local_addr"`
		} `yaml:"e1ap"`
		E2AP struct {
			RIC []string `yaml:"ric"`
		} `yaml:"e2ap"`
	}
	var ocuup struct {
		E1AP struct {
			CUCP []string `yaml:"cu_cp"`
		} `yaml:"e1ap"`
		E2AP struct {
			RIC []string `yaml:"ric"`
		} `yaml:"e2ap"`
	}
	var ric struct {
		E2AP struct {
			BindAddr string `yaml:"bind_addr"`
		} `yaml:"e2ap"`
	}
	mustParse(t, cfgs["odu"], &odu)
	mustParse(t, cfgs["ocu-cp"], &ocucp)
	mustParse(t, cfgs["ocu-up"], &ocuup)
	mustParse(t, cfgs["ric"], &ric)

	var rep confcheck.Report
	rep = append(rep, confcheck.ReconcileDial("du.f1.cu",
		odu.Management.Protocols.F1.CU, "cu.f1ap.bind_addr", ocucp.F1AP.BindAddr)...)
	rep = append(rep, confcheck.ReconcileDial("du.e2.ric",
		odu.Management.Protocols.E2.RIC, "ric.e2ap.bind_addr", ric.E2AP.BindAddr)...)
	rep = append(rep, confcheck.ReconcileDial("cu.e2.ric",
		ocucp.E2AP.RIC, "ric.e2ap.bind_addr", ric.E2AP.BindAddr)...)
	rep = append(rep, confcheck.ReconcileDial("cuup.e2.ric",
		ocuup.E2AP.RIC, "ric.e2ap.bind_addr", ric.E2AP.BindAddr)...)
	rep = append(rep, confcheck.ReconcileDial("cuup.e1.cucp",
		ocuup.E1AP.CUCP, "cucp.e1ap.local_addr", ocucp.E1AP.LocalAddr)...)

	for _, i := range rep {
		t.Log(i)
	}
	if rep.HasErrors() {
		t.Fatalf("chart endpoints do not reconcile: %d issue(s)", len(rep))
	}

	// Spot-check that peers resolve to release-scoped Service DNS.
	if len(odu.Management.Protocols.F1.CU) == 0 ||
		odu.Management.Protocols.F1.CU[0] != releaseName+"-ocu-cp:38472" {
		t.Errorf("DU F1 target = %v, want %s-ocu-cp:38472",
			odu.Management.Protocols.F1.CU, releaseName)
	}
	if odu.Management.Protocols.F1.DSCP == nil || ocucp.F1AP.DSCP == nil {
		t.Fatalf("Helm F1 DSCP must be explicitly present on both endpoints: du=%v cu=%v",
			odu.Management.Protocols.F1.DSCP, ocucp.F1AP.DSCP)
	}
	if got, want := *odu.Management.Protocols.F1.DSCP, uint8(0); got != want {
		t.Errorf("Helm O-DU F1 DSCP = %d, want explicit %d", got, want)
	}
	if got, want := *ocucp.F1AP.DSCP, uint8(0); got != want {
		t.Errorf("Helm O-CU-CP F1 DSCP = %d, want explicit %d", got, want)
	}
	// The cell is not startup configuration (odu/internal/config/o1scope.go):
	// the rendered O-DU config carries none of the former sections, and the
	// chart seeds the O1 datastore from the shipped package datastore.
	var rawODU map[string]any
	mustParse(t, cfgs["odu"], &rawODU)
	for _, key := range []string{"cell", "radio", "mib", "sib1", "sib", "other_si", "rrc_dedicated", "scheduler", "scheduler_radio"} {
		if _, present := rawODU[key]; present {
			t.Fatalf("Helm O-DU config still carries %q; the cell is the O1 datastore", key)
		}
	}
	seed, err := os.ReadFile(filepath.Join("gnb", "files", "odu-o1-cm.json"))
	if err != nil {
		t.Fatalf("chart O-DU O1 datastore seed: %v", err)
	}
	pkg, err := os.ReadFile(filepath.Join("..", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", "o-du-1", "o1-datastore.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(seed, pkg) {
		t.Fatal("chart files/odu-o1-cm.json differs from the shipped package datastore")
	}
	dev := &o1nrm.Device{}
	if err := o1nrm.Unmarshal(seed, dev); err != nil {
		t.Fatalf("chart O-DU O1 datastore seed does not decode: %v", err)
	}
	if err := dev.Validate(); err != nil {
		t.Fatalf("chart O-DU O1 datastore seed is not valid: %v", err)
	}
	// The O-CU identities and policy sections are the O1 datastore too
	// (ocu/internal/config/o1scope.go): the rendered CU configs carry none
	// of the former keys and the chart seeds the package datastores.
	for _, role := range []struct{ name, pkg string }{{"ocu-cp", "o-cu-cp-1"}, {"ocu-up", "o-cu-up-1"}} {
		var raw map[string]any
		mustParse(t, cfgs[role.name], &raw)
		for _, key := range []string{"global_gnb_id", "orchestrator"} {
			if _, present := raw[key]; present {
				t.Fatalf("Helm %s config still carries %q; it is the O1 datastore", role.name, key)
			}
		}
		if rrc, ok := raw["rrc"].(map[string]any); ok {
			if _, present := rrc["t300_guard"]; present {
				t.Fatalf("Helm %s config still carries rrc.t300_guard; the guards are the O1 datastore", role.name)
			}
		}
		for section, keys := range map[string][]string{
			"ngap": {"global_gnb_id", "node_name", "paging_drx", "tas"},
			"e1ap": {"gnb_cucp_name", "gnb_cuup_id", "gnb_cuup_name", "cn_support"},
			"e2ap": {"global_e2_node_id", "gnb_id_bits"},
			"xnap": {"global_gnb_id"},
		} {
			m, _ := raw[section].(map[string]any)
			for _, key := range keys {
				if _, present := m[key]; present {
					t.Fatalf("Helm %s config still carries %s.%s; identities are the O1 datastore", role.name, section, key)
				}
			}
		}
		seed, err := os.ReadFile(filepath.Join("gnb", "files", role.name+"-o1-cm.json"))
		if err != nil {
			t.Fatalf("chart %s O1 datastore seed: %v", role.name, err)
		}
		pkg, err := os.ReadFile(filepath.Join("..", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", role.pkg, "o1-datastore.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(seed, pkg) {
			t.Fatalf("chart files/%s-o1-cm.json differs from the shipped package datastore", role.name)
		}
		dev := &o1nrm.Device{}
		if err := o1nrm.Unmarshal(seed, dev); err != nil {
			t.Fatalf("chart %s O1 datastore seed does not decode: %v", role.name, err)
		}
		if err := dev.Validate(); err != nil {
			t.Fatalf("chart %s O1 datastore seed is not valid: %v", role.name, err)
		}
	}
	if odu.Bridge["oai_stats_log_period_frames"] != 200 ||
		odu.Bridge["emit_timing_log_every_errors"] != 64 {
		t.Fatalf("Helm O-DU bridge diagnostic cadences were not rendered from values: %v",
			odu.Bridge)
	}
	drbRLC, ok := odu.Access["drb_rlc"].(map[string]any)
	if !ok {
		t.Fatalf("Helm O-DU access.drb_rlc missing or malformed: %v", odu.Access)
	}
	am, ok := drbRLC["am"].(map[string]any)
	if !ok || am["sn_field_length"] != 18 || am["t_reassembly_ms"] != 80 ||
		am["poll_byte_bytes"] != 125000 {
		t.Fatalf("Helm O-DU AM RLC profile did not preserve values: %v", drbRLC)
	}
	um, ok := drbRLC["um_bidirectional"].(map[string]any)
	if !ok || um["sn_field_length"] != 12 || um["t_reassembly_ms"] != 40 {
		t.Fatalf("Helm O-DU UM RLC profile did not preserve values: %v", drbRLC)
	}
	if odu.NFAPI["slot_advance"] != 3 || odu.NFAPI["timing_window"] != 30 ||
		odu.NFAPI["internal_phy_pending_entries"] != 64 || odu.NFAPI["vendor_tag_f002"] != 2016 {
		t.Fatalf("Helm O-DU nFAPI policy did not preserve values: %v", odu.NFAPI)
	}
	if odu.GTPU["f1u_bind_addr"] != "0.0.0.0:2152" || odu.GTPU["f1u_peer_port"] != 2152 {
		t.Fatalf("Helm O-DU F1-U endpoints did not preserve values: %v", odu.GTPU)
	}
}

func TestChartRendersExplicitSCTPRuntimePolicy(t *testing.T) {
	cfgs := renderConfigs(t)
	var all strings.Builder
	for _, body := range cfgs {
		all.WriteString(body)
		all.WriteByte('\n')
	}
	rendered := all.String()
	for _, tt := range []struct {
		needle string
		want   int
	}{
		{"sctp_receive_fragment_bytes: 65536", 10},
		{"sctp_max_message_bytes: 4194304", 10},
		{"sctp_receive_queue_entries: 256", 10},
		{"sctp_send_queue_entries: 256", 10},
		{"sctp_dial_timeout: 5s", 7},
		{"sctp_reconnect_min: 250ms", 7},
		{"sctp_reconnect_max: 30s", 7},
		{"sctp_reconnect_factor: 2", 7},
		{"sctp_reconnect_reset_after: 60s", 7},
	} {
		if got := strings.Count(rendered, tt.needle); got != tt.want {
			t.Errorf("%q rendered %d times, want %d", tt.needle, got, tt.want)
		}
	}
	if strings.Contains(rendered, "heartbeat_secs:") {
		t.Fatal("rendered config still exposes the unused SCTP heartbeat_secs key")
	}
}

func mustParse(t *testing.T, body string, dst any) {
	t.Helper()
	if err := yaml.Unmarshal([]byte(body), dst); err != nil {
		t.Fatalf("parse rendered config: %v", err)
	}
}
