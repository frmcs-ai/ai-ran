// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/o1schema"
	"github.com/mmt/mmt-studio-gnb/internal/o1scope"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/config"
)

// The vendor YANG module and the startup audit tables are generated from
// the scope table; the checked-in files must be that output.
func TestGeneratedO1ArtifactsAreCurrent(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	m := config.O1Module()
	docs, err := o1schema.FieldDocs(filepath.Join(root, "ocu", "internal", "config"))
	if err != nil {
		t.Fatal(err)
	}
	yangPath := filepath.Join(root, "codecs", "api", "yang", "vendor", "vendor-mmt-ocu-extension.yang")
	if got, want := readFile(t, yangPath), o1schema.RenderYANG(m, docs); got != want {
		t.Fatalf("%s is stale: run `make gen-ocu-vendor-yang gen-o1`", yangPath)
	}
	for _, role := range []string{"ocu-cp", "ocu-up"} {
		pre := "docs/" + role + "-startup-pre-o1.yaml"
		doc, err := o1schema.LoadYAML(filepath.Join(root, filepath.FromSlash(pre)))
		if err != nil {
			t.Fatal(err)
		}
		auditPath := filepath.Join(root, "docs", role+"-startup-audit.md")
		if got, want := readFile(t, auditPath), o1schema.RenderAudit(m, pre, doc); got != want {
			t.Fatalf("%s is stale: run `make ocu-startup-audit`", auditPath)
		}
	}
}

// Every field of every section is a vendor leaf: the O-CU identities are
// not fields of a section, they are read from the 3GPP objects.
func TestEverySectionFieldIsClassified(t *testing.T) {
	m := config.O1Module()
	for _, s := range m.Sections {
		for _, lc := range m.SectionLeaves(s) {
			if lc.Scope != o1scope.ScopeVendor {
				t.Errorf("%s.%s: scope %s, want vendor", s.Path(), lc.YAMLKey, lc.Scope)
			}
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
