// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/o1schema"
	"github.com/mmt/mmt-studio-gnb/internal/o1scope"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// The vendor YANG module and the startup audit table are generated from
// the scope table; the checked-in files must be that output.
func TestGeneratedO1ArtifactsAreCurrent(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	m := config.O1Module()
	docs, err := o1schema.FieldDocs(filepath.Join(root, "odu", "internal", "config"))
	if err != nil {
		t.Fatal(err)
	}
	yangPath := filepath.Join(root, "codecs", "api", "yang", "vendor", "vendor-mmt-odu-extension.yang")
	if got, want := readFile(t, yangPath), o1schema.RenderYANG(m, docs); got != want {
		t.Fatalf("%s is stale: run `make gen-odu-vendor-yang gen-o1`", yangPath)
	}
	pre := filepath.Join(root, "docs", "odu-startup-pre-o1.yaml")
	doc, err := o1schema.LoadYAML(pre)
	if err != nil {
		t.Fatal(err)
	}
	auditPath := filepath.Join(root, "docs", "odu-startup-audit.md")
	if got, want := readFile(t, auditPath), o1schema.RenderAudit(m, "docs/odu-startup-pre-o1.yaml", doc); got != want {
		t.Fatalf("%s is stale: run `make odu-startup-audit`", auditPath)
	}
}

// Every field of every section has one of the five scopes, and an NRM
// scope names its attribute.
func TestEverySectionFieldIsClassified(t *testing.T) {
	m := config.O1Module()
	for _, s := range m.Sections {
		for _, lc := range m.SectionLeaves(s) {
			switch lc.Scope {
			case o1scope.ScopeVendor, o1scope.ScopeNRM, o1scope.ScopeDerived, o1scope.ScopeBootstrap, o1scope.ScopeRemoved:
			default:
				t.Errorf("%s.%s: unclassified", s.YAMLPath, lc.YAMLKey)
			}
			if lc.Scope == o1scope.ScopeNRM && lc.NRMAttr == "" {
				t.Errorf("%s.%s: NRM scope without an attribute", s.YAMLPath, lc.YAMLKey)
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
