// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"bytes"
	"strings"
	"testing"
)

func TestModuleLevels_OverrideGlobal(t *testing.T) {
	var buf bytes.Buffer
	log := New(Config{
		Service:      "test",
		Level:        "INFO",
		Format:       "text",
		Out:          &buf,
		ModuleLevels: map[string]string{"f1ap": "WARN", "ngap": "DEBUG"},
	})
	// f1ap should suppress INFO (gated at WARN).
	Module(log, "f1ap").Infof("f1ap-info-suppressed")
	Module(log, "f1ap").Warnf("f1ap-warn-shown")
	// ngap should emit DEBUG (gated at DEBUG, below INFO).
	Module(log, "ngap").Debugf("ngap-debug-shown")
	// e2ap has no override → falls back to INFO.
	Module(log, "e2ap").Infof("e2ap-info-shown")
	Module(log, "e2ap").Debugf("e2ap-debug-suppressed")
	// No-module record falls back to INFO.
	log.Infof("global-info-shown")
	log.Debugf("global-debug-suppressed")

	out := buf.String()

	for _, want := range []string{
		"f1ap-warn-shown", "ngap-debug-shown", "e2ap-info-shown", "global-info-shown",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in output, got:\n%s", want, out)
		}
	}
	for _, drop := range []string{
		"f1ap-info-suppressed", "e2ap-debug-suppressed", "global-debug-suppressed",
	} {
		if strings.Contains(out, drop) {
			t.Errorf("unexpected %q in output:\n%s", drop, out)
		}
	}
}

func TestModuleLevels_CaseInsensitive(t *testing.T) {
	var buf bytes.Buffer
	log := New(Config{
		Service:      "test",
		Level:        "ERROR",
		Format:       "text",
		Out:          &buf,
		ModuleLevels: map[string]string{"F1AP": "INFO"},
	})
	Module(log, "f1ap").Infof("lower-name-info")
	Module(log, "F1AP").Infof("upper-name-info")
	out := buf.String()
	if !strings.Contains(out, "lower-name-info") || !strings.Contains(out, "upper-name-info") {
		t.Errorf("case-insensitive lookup broke: %s", out)
	}
}

func TestModuleLevels_NoModuleFallsBackToGlobal(t *testing.T) {
	var buf bytes.Buffer
	log := New(Config{
		Service:      "test",
		Level:        "WARN",
		Format:       "text",
		Out:          &buf,
		ModuleLevels: map[string]string{"f1ap": "DEBUG"},
	})
	log.Infof("no-module-info-should-be-suppressed")
	log.Warnf("no-module-warn-should-be-shown")
	out := buf.String()
	if strings.Contains(out, "no-module-info-should-be-suppressed") {
		t.Errorf("no-module record didn't fall back to global: %s", out)
	}
	if !strings.Contains(out, "no-module-warn-should-be-shown") {
		t.Errorf("global WARN dropped: %s", out)
	}
}

func TestParseModuleLevels(t *testing.T) {
	cases := map[string]map[string]string{
		"f1ap=warn,ngap=debug":    {"f1ap": "warn", "ngap": "debug"},
		"  f1ap = WARN ":          {"f1ap": "WARN"},
		"":                        {},
		"=warn":                   {}, // missing name → skipped
		"f1ap=":                   {}, // missing level → skipped
		"f1ap=warn,bad,ngap=info": {"f1ap": "warn", "ngap": "info"},
		"NGAP=DEBUG":              {"ngap": "DEBUG"},
	}
	for input, want := range cases {
		got := ParseModuleLevels(input)
		if len(got) != len(want) {
			t.Errorf("ParseModuleLevels(%q) size: got %v, want %v", input, got, want)
			continue
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("ParseModuleLevels(%q)[%q] = %q, want %q", input, k, got[k], v)
			}
		}
	}
}

func TestModuleLevels_InvalidLevelRejected(t *testing.T) {
	_, _, err := NewWithFile(Config{
		Service:      "test",
		Level:        "INFO",
		Format:       "text",
		ModuleLevels: map[string]string{"f1ap": "verbose"},
	})
	if err == nil {
		t.Fatal("invalid module log level was accepted")
	}
}

func TestModule_EmitsModuleAttr(t *testing.T) {
	var buf bytes.Buffer
	log := New(Config{Service: "test", Level: "INFO", Format: "json", Out: &buf})
	Module(log, "f1ap").Infof("hello")
	if !strings.Contains(buf.String(), `"layer":"f1ap"`) || !strings.Contains(buf.String(), `"module":"f1ap"`) {
		t.Errorf("layer/module attrs missing in JSON: %s", buf.String())
	}
}

func TestHierarchicalModuleInheritsConfiguredLayerLevel(t *testing.T) {
	var buf bytes.Buffer
	log := New(Config{Service: "test", Level: "ERROR", Format: "json", Out: &buf,
		ModuleLevels: map[string]string{"rrc": "DEBUG"}})
	Module(log, "rrc.fsm").Debugf("transition")
	if !strings.Contains(buf.String(), `"layer":"rrc"`) || !strings.Contains(buf.String(), `"module":"rrc.fsm"`) || !strings.Contains(buf.String(), "transition") {
		t.Fatalf("hierarchical module did not inherit rrc policy: %s", buf.String())
	}
}

func TestModuleLevels_OFFSuppressesEverySeverityOnlyForSelectedModule(t *testing.T) {
	var buf bytes.Buffer
	log := New(Config{Service: "test", Level: "INFO", Format: "text", Out: &buf,
		ModuleLevels: map[string]string{"nfapi": "OFF"}})
	nfapi := Module(log, "nfapi")
	nfapi.Debugf("drop-debug")
	nfapi.Infof("drop-info")
	nfapi.Warnf("drop-warn")
	nfapi.Errorf("drop-error")
	Module(log, "f1ap").Errorf("keep-error")
	if strings.Contains(buf.String(), "drop-") || !strings.Contains(buf.String(), "keep-error") {
		t.Fatalf("OFF module gate is not isolated: %s", buf.String())
	}
}
