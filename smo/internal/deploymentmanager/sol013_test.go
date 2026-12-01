// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"net/url"
	"testing"
)

func TestFilterGrammarAndSemanticsFollowSOL013(t *testing.T) {
	doc := map[string]any{
		"name": "Host pool", "count": float64(3), "enabled": true, "created": "2026-09-06T10:00:00Z",
		"tags": []any{"a", "b"},
		"vnfcResourceInfo": []any{
			map[string]any{"vduId": "du", "meta": map[string]any{"active": true}},
			map[string]any{"vduId": "cu", "meta": map[string]any{"active": false}},
		},
		"extensions": map[string]any{"k1": "v1"},
	}
	cases := []struct {
		filter string
		match  bool
	}{
		{"(eq,name,'Host pool')", true},
		{"(eq,name,Host)", false},
		{"(cont,name,'ost')", true},
		{"(ncont,name,'ost')", false},
		{"(in,count,1,3)", true},
		{"(nin,count,1,3)", false},
		{"(gt,count,2)", true},
		{"(lte,count,2)", false},
		{"(eq,enabled,true)", true},
		{"(gt,created,2026-09-06T09:00:00Z)", true},
		{"(lt,created,2026-09-06T09:00:00Z)", false},
		{"(eq,tags,b)", true},
		{"(neq,tags,b)", false},
		{"(eq,vnfcResourceInfo/vduId,du);(eq,vnfcResourceInfo/meta/active,true)", true},
		{"(eq,vnfcResourceInfo/vduId,cu);(eq,vnfcResourceInfo/meta/active,true)", false},
		{"(eq,extensions/@key,k1)", true},
		{"(eq,absent,x)", false},
		{"(eq,name,'it''s');(eq,count,3)", false},
	}
	for _, c := range cases {
		filters, p := parseFilter(c.filter)
		if p != nil {
			t.Fatalf("%s: %v", c.filter, p)
		}
		matched, p := matchFilter(doc, filters)
		if p != nil || matched != c.match {
			t.Fatalf("%s → %v %v, want %v", c.filter, matched, p, c.match)
		}
	}
	for _, bad := range []string{"eq,name,x", "(eq,name)", "(gt,enabled,true)", "(eq,extensions,x)", "(eq,vnfcResourceInfo,x)", "(eq,name,'unterminated)", "(eq,name,x);"} {
		filters, p := parseFilter(bad)
		if p == nil {
			if _, p = matchFilter(doc, filters); p == nil {
				t.Fatalf("%q accepted", bad)
			}
		}
	}
	quoted, _ := parseFilter("(in,name,'a,b','c)d','e''f')")
	if len(quoted) != 1 || len(quoted[0].values) != 3 || quoted[0].values[1] != "c)d" || quoted[0].values[2] != "e'f" {
		t.Fatalf("quoted values: %+v", quoted)
	}
}

func TestAttributeSelectorsFollowTable5322(t *testing.T) {
	representation := func() map[string]any {
		return map[string]any{"id": "x", "a": map[string]any{"k": 1}, "b": []any{1}, "c": "scalar", "d": map[string]any{"e": map[string]any{"f": 1}}}
	}
	complexAttributes := []string{"a", "b", "d", "d/e"}
	defaultExclude := []string{"a"}
	cases := []struct {
		query   string
		present []string
		absent  []string
	}{
		{"", []string{"b", "d"}, []string{"a"}},
		{"all_fields", []string{"a", "b", "d"}, nil},
		{"fields=b", []string{"b"}, []string{"a", "d"}},
		{"exclude_fields=b", []string{"a", "d"}, []string{"b"}},
		{"exclude_default", []string{"b", "d"}, []string{"a"}},
		{"exclude_default&fields=a", []string{"a", "b", "d"}, nil},
		{"exclude_fields=d/e", []string{"a", "b", "d"}, nil},
	}
	for _, c := range cases {
		query, _ := url.ParseQuery(c.query)
		selector, p := parseSelector(query)
		if p != nil {
			t.Fatalf("%q: %v", c.query, p)
		}
		out, p := selector.apply(representation(), complexAttributes, defaultExclude)
		if p != nil {
			t.Fatalf("%q: %v", c.query, p)
		}
		for _, name := range c.present {
			if _, ok := out[name]; !ok {
				t.Fatalf("%q: %s missing in %v", c.query, name, out)
			}
		}
		for _, name := range c.absent {
			if _, ok := out[name]; ok {
				t.Fatalf("%q: %s present in %v", c.query, name, out)
			}
		}
		if _, ok := out["c"]; !ok {
			t.Fatalf("%q: scalar attribute removed", c.query)
		}
	}
	nested, _ := url.ParseQuery("exclude_fields=d/e")
	selector, _ := parseSelector(nested)
	out, _ := selector.apply(representation(), complexAttributes, defaultExclude)
	if _, ok := out["d"].(map[string]any)["e"]; ok {
		t.Fatal("nested exclude_fields did not remove d/e")
	}
	for _, bad := range []string{"all_fields&fields=a", "fields=c", "fields=", "exclude_default&exclude_fields=a"} {
		query, _ := url.ParseQuery(bad)
		selector, p := parseSelector(query)
		if p == nil {
			_, p = selector.apply(representation(), complexAttributes, defaultExclude)
		}
		if p == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
