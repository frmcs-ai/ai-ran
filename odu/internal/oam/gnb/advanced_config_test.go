// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleSysConfig = `# generated config
set ENABLE_SCTP_OVER_F1_INTERFACE =1
set UE_INACTIVITY_TIMER =5000
# DRX deliberately omitted
`

func TestReadSysConfig_ParsesSetLines(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sys_config.txt")
	if err := os.WriteFile(p, []byte(sampleSysConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := readSysConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if m["ENABLE_SCTP_OVER_F1_INTERFACE"] != "1" {
		t.Errorf("F1 SCTP = %q, want 1", m["ENABLE_SCTP_OVER_F1_INTERFACE"])
	}
	if m["UE_INACTIVITY_TIMER"] != "5000" {
		t.Errorf("UE timer = %q, want 5000", m["UE_INACTIVITY_TIMER"])
	}
	if _, ok := m["DRX_TIMER"]; ok {
		t.Errorf("DRX_TIMER should not be present (commented out)")
	}
}

func TestWriteSysConfigParam_UpdatesExistingKey(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sys_config.txt")
	if err := os.WriteFile(p, []byte(sampleSysConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSysConfigParam(p, "UE_INACTIVITY_TIMER", "20000"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "set UE_INACTIVITY_TIMER =20000") {
		t.Errorf("file does not contain updated value: %s", string(b))
	}
	// Other lines preserved
	if !strings.Contains(string(b), "set ENABLE_SCTP_OVER_F1_INTERFACE =1") {
		t.Errorf("F1 SCTP line lost: %s", string(b))
	}
}

func TestWriteSysConfigParam_AppendsMissingKey(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sys_config.txt")
	if err := os.WriteFile(p, []byte(sampleSysConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSysConfigParam(p, "DRX_TIMER", "100"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "set DRX_TIMER =100") {
		t.Errorf("appended line missing: %s", string(b))
	}
}

func TestApplyAdvParamUpdates_RoutesByTarget(t *testing.T) {
	dir := t.TempDir()
	cu := filepath.Join(dir, "cu.txt")
	du := filepath.Join(dir, "du.txt")
	if err := os.WriteFile(cu, []byte(sampleSysConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(du, []byte(sampleSysConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := Paths()
	defer SetPaths(prev)
	p := prev
	p.SysConfigCU = cu
	p.SysConfigDU = du
	SetPaths(p)

	updates := []AdvParamUpdate{
		{Key: "UE_INACTIVITY_TIMER", Value: "12345", Target: "both"},
		{Key: "DRX_TIMER", Value: "99", Target: "du"},
	}
	results, view, err := ApplyAdvParamUpdates(updates)
	if err != nil {
		t.Fatal(err)
	}
	// 3 results expected: timer→cu, timer→du, drx→du
	if len(results) != 3 {
		t.Errorf("results = %d, want 3 (%+v)", len(results), results)
	}
	for _, r := range results {
		if !r.OK {
			t.Errorf("result %+v not ok", r)
		}
	}
	if len(view) == 0 {
		t.Errorf("view list is empty")
	}
	cuBytes, _ := os.ReadFile(cu)
	if !strings.Contains(string(cuBytes), "set UE_INACTIVITY_TIMER =12345") {
		t.Errorf("CU file missing update: %s", string(cuBytes))
	}
	duBytes, _ := os.ReadFile(du)
	if !strings.Contains(string(duBytes), "set DRX_TIMER =99") {
		t.Errorf("DU file missing DRX update: %s", string(duBytes))
	}
}
