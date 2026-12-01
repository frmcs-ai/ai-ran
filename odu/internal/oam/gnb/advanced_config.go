// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// AdvParamType is the wire-side type tag for the advanced-config
// editor — drives input rendering.
type AdvParamType string

const (
	AdvParamBool   AdvParamType = "bool"
	AdvParamInt    AdvParamType = "int"
	AdvParamSelect AdvParamType = "select"
)

// AdvParamOption is one entry in a "select"-type param.
type AdvParamOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// AdvParamDef is a parameter definition mirrored from
// PARAM_DEFINITIONS in advanced_config.py.
type AdvParamDef struct {
	Key         string           `json:"key"`
	Label       string           `json:"label"`
	Description string           `json:"description"`
	Type        AdvParamType     `json:"type"`
	Default     string           `json:"default"`
	Files       string           `json:"files"` // "cu" | "du" | "both"
	Group       string           `json:"group"`
	Options     []AdvParamOption `json:"options,omitempty"`
}

// DefaultAdvParams is the registered parameter list. Extend as more
// sys_config knobs are surfaced in the EMS.
var DefaultAdvParams = []AdvParamDef{
	{Key: "ENABLE_SCTP_OVER_F1_INTERFACE", Label: "F1AP over SCTP",
		Description: "Enable SCTP transport for F1AP between CU and DU",
		Type:        AdvParamBool, Default: "1", Files: "both", Group: "Protocol"},
	{Key: "UE_INACTIVITY_TIMER", Label: "UE Inactivity Timer (ms)",
		Description: "Timer to release UE context after inactivity",
		Type:        AdvParamInt, Default: "10000", Files: "both", Group: "Timers"},
	{Key: "DRX_TIMER", Label: "DRX Timer (ms)",
		Description: "Discontinuous Reception timer for UE power saving",
		Type:        AdvParamInt, Default: "100", Files: "du", Group: "Timers"},
	{Key: "TDD_FRAME_FORMAT", Label: "TDD Frame Format",
		Description: "TDD UL/DL slot pattern (D=Downlink, U=Uplink, S=Special)",
		Type:        AdvParamSelect, Default: "DDDSU", Files: "du", Group: "Radio Frame",
		Options: []AdvParamOption{
			{Value: "DDDSU", Label: "DDDSU"},
			{Value: "DDDUU", Label: "DDDUU"},
			{Value: "DDSUU", Label: "DDSUU"},
			{Value: "DDDDDDDSUU", Label: "DDDDDDDSUU"},
			{Value: "DDDSUDDSUU", Label: "DDDSUDDSUU"},
		}},
	{Key: "P19_MODE", Label: "P19 Mode", Description: "Enable or disable P19 mode",
		Type: AdvParamBool, Default: "0", Files: "du", Group: "Radio Frame"},
}

// AdvParamView is the JSON wire shape returned to the editor: the
// definition + per-target current values.
type AdvParamView struct {
	AdvParamDef
	CUValue *string `json:"cu_value,omitempty"`
	DUValue *string `json:"du_value,omitempty"`
}

var reAdvLine = regexp.MustCompile(`^set\s+(\S+)\s*=\s*(.*)$`)

// readSysConfig parses ems-gnb's sys_config.txt into a map.
func readSysConfig(path string) (map[string]string, error) {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return out, err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := reAdvLine.FindStringSubmatch(line); m != nil {
			out[m[1]] = strings.TrimSpace(m[2])
		}
	}
	return out, scan.Err()
}

// writeSysConfigParam updates one key in sys_config.txt, appending a
// fresh "set KEY =VALUE" line if the key isn't present.
func writeSysConfigParam(path, key, value string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("config file not found: %s", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	keyEsc := regexp.QuoteMeta(key)
	re := regexp.MustCompile(`^(set\s+)` + keyEsc + `\s*=\s*.*$`)
	found := false
	for i, ln := range lines {
		if re.MatchString(ln) {
			lines[i] = "set " + key + " =" + value
			found = true
		}
	}
	if !found {
		lines = append(lines, "set "+key+" ="+value)
	}
	tmp := filepath.Join(filepath.Dir(path), filepath.Base(path)+".tmp")
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// GetAllAdvParams returns the per-target current values for every
// registered parameter. Mirrors get_all_params.
func GetAllAdvParams() ([]AdvParamView, error) {
	cu, err := readSysConfig(Paths().SysConfigCU)
	if err != nil {
		return nil, err
	}
	du, err := readSysConfig(Paths().SysConfigDU)
	if err != nil {
		return nil, err
	}
	out := make([]AdvParamView, 0, len(DefaultAdvParams))
	for _, defn := range DefaultAdvParams {
		view := AdvParamView{AdvParamDef: defn}
		if defn.Files == "cu" || defn.Files == "both" {
			if v, ok := cu[defn.Key]; ok {
				vv := v
				view.CUValue = &vv
			}
		}
		if defn.Files == "du" || defn.Files == "both" {
			if v, ok := du[defn.Key]; ok {
				vv := v
				view.DUValue = &vv
			}
		}
		out = append(out, view)
	}
	return out, nil
}

// AdvParamUpdate is one POST entry against /api/advanced-config.
type AdvParamUpdate struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Target string `json:"target"` // "cu" | "du" | "both"
}

// AdvUpdateResult mirrors the per-update wire shape returned to the editor.
type AdvUpdateResult struct {
	Key    string `json:"key"`
	Target string `json:"target,omitempty"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

// ApplyAdvParamUpdates writes the requested updates and returns
// per-target results plus the refreshed view list.
func ApplyAdvParamUpdates(updates []AdvParamUpdate) ([]AdvUpdateResult, []AdvParamView, error) {
	if len(updates) == 0 {
		return nil, nil, errors.New("No parameters provided")
	}
	results := make([]AdvUpdateResult, 0, len(updates)*2)
	for _, u := range updates {
		defn := findAdvDef(u.Key)
		if defn == nil {
			results = append(results, AdvUpdateResult{
				Key: u.Key, OK: false, Error: "Unknown parameter",
			})
			continue
		}
		targets := resolveTargets(u.Target, defn.Files)
		for _, t := range targets {
			path := pickSysConfigPath(t)
			err := writeSysConfigParam(path, u.Key, u.Value)
			results = append(results, AdvUpdateResult{
				Key: u.Key, Target: t, OK: err == nil,
				Error: errMsg(err),
			})
		}
	}
	view, err := GetAllAdvParams()
	return results, view, err
}

func findAdvDef(key string) *AdvParamDef {
	for i := range DefaultAdvParams {
		if DefaultAdvParams[i].Key == key {
			return &DefaultAdvParams[i]
		}
	}
	return nil
}

func resolveTargets(requested, fileScope string) []string {
	if requested == "" {
		requested = "both"
	}
	var ts []string
	if (requested == "cu" || requested == "both") && (fileScope == "cu" || fileScope == "both") {
		ts = append(ts, "cu")
	}
	if (requested == "du" || requested == "both") && (fileScope == "du" || fileScope == "both") {
		ts = append(ts, "du")
	}
	return ts
}

func pickSysConfigPath(target string) string {
	switch target {
	case "cu":
		return Paths().SysConfigCU
	case "du":
		return Paths().SysConfigDU
	}
	return ""
}

func errMsg(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
