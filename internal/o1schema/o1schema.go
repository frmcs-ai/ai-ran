// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package o1schema derives, from an NE's o1scope.Module and the Go
// section structs it names, every artifact of the O1 split: the vendor
// YANG module, the startup audit table, a migrated O1 datastore and a
// stripped startup document. Each NE's o1-schema command is its CLI
// (Main); a test in each NE's config package keeps the checked-in module
// and table equal to this output.
package o1schema

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/mmt/mmt-studio-gnb/internal/o1scope"
)

// ───── Go field documentation ─────────────────────────────────────

// FieldDocs parses a Go package directory and returns struct → field →
// documentation (doc comment, else trailing line comment).
func FieldDocs(dir string) (map[string]map[string]string, error) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			ast.Inspect(file, func(n ast.Node) bool {
				ts, ok := n.(*ast.TypeSpec)
				if !ok {
					return true
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					return true
				}
				fields := map[string]string{}
				for _, f := range st.Fields.List {
					text := ""
					if f.Doc != nil {
						text = f.Doc.Text()
					} else if f.Comment != nil {
						text = f.Comment.Text()
					}
					for _, name := range f.Names {
						fields[name.Name] = strings.TrimSpace(text)
					}
				}
				out[ts.Name.Name] = fields
				return true
			})
		}
	}
	return out, nil
}

// ───── YANG rendering ─────────────────────────────────────────────

// RenderYANG renders the module.
func RenderYANG(m *o1scope.Module, docs map[string]map[string]string) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	w("module %s {\n", m.Name)
	w("  yang-version 1.1;\n")
	w("  namespace \"%s\";\n", m.Namespace)
	w("  prefix %s;\n\n", m.Prefix)
	modW, pfxW := 0, 0
	for _, imp := range m.Imports {
		modW = max(modW, len(imp.Module))
		pfxW = max(pfxW, len(imp.Prefix)+1)
	}
	for _, imp := range m.Imports {
		w("  import %-*s { prefix %-*s }\n", modW, imp.Module, pfxW, imp.Prefix+";")
	}
	w("\n  organization \"MakeMyTechnology Pvt. Ltd.\";\n")
	w("  contact\n    \"MMT Technology Office <oss@makemytechnology.com>\";\n")
	w("  description\n%s;\n\n", quote(4, m.Description))
	w("  revision %s {\n    description\n%s;\n    reference \"%s\";\n  }\n\n", m.Revision, quote(6, m.RevisionDescription), m.ScopeSource)
	for i, r := range m.Revisions {
		if i > 0 {
			w("\n")
		}
		w("  revision %s {\n    description \"%s\";\n  }\n", r.Date, r.Description)
	}
	for _, a := range m.Anchors {
		w("\n  augment \"%s\" {\n", a.AugmentPath)
		w("    description\n%s;\n", quote(6, a.Description))
		for _, s := range m.Sections {
			if s.Anchor != a.Anchor {
				continue
			}
			w("\n    container %s {\n", s.Container)
			former := ""
			if s.YAMLPath != "" {
				former = " Former startup section: " + s.YAMLPath + "."
			}
			w("      description\n%s;\n", quote(8, s.Description+"\n\nActivation: "+string(s.Activation)+"."+former))
			section := s.YAMLPath
			if section == "" {
				section = s.Path()
			}
			for _, lc := range m.VendorLeaves(s) {
				renderField(&b, 6, s.Type.Name(), lc.Field, lc.YAMLKey, lc.Why, docs, section)
			}
			w("    }\n")
		}
		w("  }\n")
	}
	w("}\n")
	return b.String()
}

func renderField(b *strings.Builder, indent int, structName string, f reflect.StructField, key, why string, docs map[string]map[string]string, section string) {
	pad := strings.Repeat(" ", indent)
	name := o1scope.LeafName(key)
	desc := docs[structName][f.Name]
	if desc == "" {
		desc = why
	}
	if desc == "" {
		desc = "Former startup key " + section + "." + key + "."
	} else if why != "" && !strings.Contains(desc, why) {
		desc += "\n\nOwnership basis: " + why
	}
	optional := f.Tag.Get("optional") == "true"
	ft := f.Type
	if ft.Kind() == reflect.Ptr {
		ft = ft.Elem()
	}
	switch ft.Kind() {
	case reflect.Struct:
		fmt.Fprintf(b, "%scontainer %s {\n", pad, name)
		fmt.Fprintf(b, "%s  description\n%s;\n", pad, quote(indent+4, desc))
		renderAllFields(b, indent+2, ft, docs, section+"."+key)
		fmt.Fprintf(b, "%s}\n", pad)
	case reflect.Slice:
		et := ft.Elem()
		if et.Kind() == reflect.Ptr {
			et = et.Elem()
		}
		if et.Kind() == reflect.Struct {
			fmt.Fprintf(b, "%slist %s {\n", pad, name)
			fmt.Fprintf(b, "%s  key \"idx\";\n", pad)
			fmt.Fprintf(b, "%s  description\n%s;\n", pad, quote(indent+4, desc+"\n\nOrdered by idx, the position in the former startup list."))
			fmt.Fprintf(b, "%s  leaf idx {\n%s    type uint16;\n%s    description \"Position of the entry, from 0.\";\n%s  }\n", pad, pad, pad, pad)
			renderAllFields(b, indent+2, et, docs, section+"."+key)
			fmt.Fprintf(b, "%s}\n", pad)
			return
		}
		yt, err := yangType(et, f)
		if err != nil {
			panic(fmt.Sprintf("%s.%s: %v", section, key, err))
		}
		fmt.Fprintf(b, "%sleaf-list %s {\n%s  type %s\n", pad, name, pad, typeStatement(yt, indent+2))
		fmt.Fprintf(b, "%s  description\n%s;\n%s}\n", pad, quote(indent+4, desc), pad)
	default:
		yt, err := yangType(ft, f)
		if err != nil {
			panic(fmt.Sprintf("%s.%s: %v", section, key, err))
		}
		fmt.Fprintf(b, "%sleaf %s {\n%s  type %s\n", pad, name, pad, typeStatement(yt, indent+2))
		if !optional {
			fmt.Fprintf(b, "%s  mandatory true;\n", pad)
		}
		fmt.Fprintf(b, "%s  description\n%s;\n%s}\n", pad, quote(indent+4, desc), pad)
	}
}

func renderAllFields(b *strings.Builder, indent int, t reflect.Type, docs map[string]map[string]string, section string) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		key := o1scope.YAMLKey(f)
		if key == "" {
			if f.Anonymous {
				renderAllFields(b, indent, derefType(f.Type), docs, section)
			}
			continue
		}
		renderField(b, indent, t.Name(), f, key, "", docs, section)
	}
}

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t
}

func yangType(t reflect.Type, f reflect.StructField) (string, error) {
	if t == reflect.TypeOf(time.Duration(0)) {
		return "", fmt.Errorf("time.Duration is not an O1 leaf type; express the value in ms")
	}
	if values := o1scope.EnumValues(f); values != nil {
		if t.Kind() != reflect.String {
			return "", fmt.Errorf("o1enum tag on a non-string field")
		}
		return "enumeration:" + strings.Join(values, ","), nil
	}
	switch t.Kind() {
	case reflect.Bool:
		return "boolean", nil
	case reflect.String:
		return "string", nil
	case reflect.Int8:
		return "int8", nil
	case reflect.Int16:
		return "int16", nil
	case reflect.Int32:
		return "int32", nil
	case reflect.Int, reflect.Int64:
		return "int64", nil
	case reflect.Uint8:
		return "uint8", nil
	case reflect.Uint16:
		return "uint16", nil
	case reflect.Uint32:
		return "uint32", nil
	case reflect.Uint, reflect.Uint64:
		return "uint64", nil
	}
	return "", fmt.Errorf("unsupported Go type %s", t)
}

// typeStatement renders the body of a type statement after the "type"
// keyword: a built-in type with its terminating semicolon, or an
// enumeration block ("enumeration:a,b" from yangType) with one enum
// statement per line at the given indent.
func typeStatement(yt string, indent int) string {
	values, ok := strings.CutPrefix(yt, "enumeration:")
	if !ok {
		return yt + ";"
	}
	pad := strings.Repeat(" ", indent)
	var b strings.Builder
	b.WriteString("enumeration {\n")
	for _, v := range strings.Split(values, ",") {
		b.WriteString(pad + "  enum " + v + ";\n")
	}
	b.WriteString(pad + "}")
	return b.String()
}

// quote renders a YANG double-quoted string at the given indent, one
// line per input line, escaping quotes and backslashes.
func quote(indent int, text string) string {
	pad := strings.Repeat(" ", indent)
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	var b strings.Builder
	for i, line := range lines {
		line = strings.ReplaceAll(line, `\`, `\\`)
		line = strings.ReplaceAll(line, `"`, `\"`)
		if i == 0 {
			b.WriteString(pad + `"` + line)
		} else {
			b.WriteString("\n" + pad + " " + line)
		}
	}
	b.WriteString(`"`)
	return b.String()
}

// ───── YAML loading ───────────────────────────────────────────────

// LoadYAML parses one YAML document into its root node.
func LoadYAML(path string) (*yaml.Node, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, fmt.Errorf("%s: expected one YAML document", path)
	}
	return doc.Content[0], nil
}

func mapChild(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func lookup(n *yaml.Node, path string) *yaml.Node {
	for _, p := range strings.Split(path, ".") {
		n = mapChild(n, p)
		if n == nil {
			return nil
		}
	}
	return n
}

type leafRow struct {
	Path  string
	Value string
}

func flatten(n *yaml.Node, prefix string, out *[]leafRow) {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			flatten(n.Content[i+1], p, out)
		}
	case yaml.SequenceNode:
		*out = append(*out, leafRow{Path: prefix, Value: flowValue(n)})
	default:
		*out = append(*out, leafRow{Path: prefix, Value: n.Value})
	}
}

func flowValue(n *yaml.Node) string {
	var v any
	if err := n.Decode(&v); err != nil {
		return "?"
	}
	b, _ := json.Marshal(v)
	s := string(b)
	if len(s) > 60 {
		s = s[:57] + "..."
	}
	return s
}

// ───── Audit table ────────────────────────────────────────────────

type auditRow struct {
	Path, Value, Scope, Location, Basis string
}

func classify(m *o1scope.Module, path, value string) auditRow {
	row := auditRow{Path: path, Value: value}
	if why, ok := m.RemovedStartupKeys[path]; ok {
		row.Scope, row.Location, row.Basis = "removed", "—", why
		return row
	}
	if attr, ok := m.IdentityBootstrapKeys[path]; ok {
		row.Scope, row.Location, row.Basis = o1scope.ScopeNRM.String(), attr, "3GPP TS 28.541 attribute; the bootstrap reads it from the O1 tree"
		return row
	}
	top := strings.SplitN(path, ".", 2)[0]
	for _, s := range m.Sections {
		if s.YAMLPath == "" || (path != s.YAMLPath && !strings.HasPrefix(path, s.YAMLPath+".")) {
			continue
		}
		rest := strings.TrimPrefix(strings.TrimPrefix(path, s.YAMLPath), ".")
		key := strings.SplitN(rest, ".", 2)[0]
		for _, lc := range m.SectionLeaves(s) {
			if lc.YAMLKey != key && s.FormerKey(lc.YAMLKey) != key {
				continue
			}
			row.Scope = lc.Scope.String()
			row.Basis = lc.Why
			switch lc.Scope {
			case o1scope.ScopeNRM:
				row.Location = lc.NRMAttr
			case o1scope.ScopeVendor:
				row.Location = string(s.Anchor) + "/" + s.Container + "/" + o1scope.LeafName(key)
				if rest != key {
					row.Location += "/…"
				}
				if row.Basis == "" {
					row.Basis = "not modelled by TS 28.541; vendor augmentation per TS 28.532 clause 12.1.3.2.5"
				}
			default:
				row.Location = "—"
			}
			return row
		}
		if why := m.BootstrapSectionReasons[top]; why != "" && s.ConfigPath != "" {
			row.Scope, row.Location, row.Basis = o1scope.ScopeBootstrap.String(), "startup.yaml", why
			return row
		}
		row.Scope, row.Location, row.Basis = "unclassified", "—", "no field of "+s.Type.Name()+" carries this key"
		return row
	}
	row.Scope = o1scope.ScopeBootstrap.String()
	row.Location = "startup.yaml"
	if why := m.BootstrapSectionReasons[top]; why != "" {
		row.Basis = why
		return row
	}
	row.Scope, row.Basis = "unclassified", "no reason recorded"
	return row
}

// RenderAudit renders the audit table of one startup document.
func RenderAudit(m *o1scope.Module, startup string, doc *yaml.Node) string {
	var rows []leafRow
	flatten(doc, "", &rows)
	counts := map[string]int{}
	var out []auditRow
	for _, r := range rows {
		a := classify(m, r.Path, r.Value)
		counts[a.Scope]++
		out = append(out, a)
	}
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	w("# %s startup configuration audit\n\n", m.NE)
	w("GENERATED by `%s audit` from `%s` and the scope table\n", m.Command, filepath.ToSlash(startup))
	w("`%s`; do not edit (`make %s`).\n\n", m.ScopeSource, m.AuditTarget)
	w("Every leaf of the %s startup document before the O1 split, with where it\n", m.NE)
	w("is managed after it. Basis: the standards manage one configuration set per\n")
	w("NF, the NRM datastore over O1 (3GPP TS 28.541 objects, O-RAN WG10 O1NRM,\n")
	w("vendor augmentations per TS 28.532 clause 12.1.3.2.5); day-0 configuration\n")
	w("is installed at NF deployment instantiation under O2 (O-RAN WG10 OAM\n")
	w("Architecture, NF deployment use case) and the element is pre-configured\n")
	w("only with what it needs to register (O1 Interface clause 6.7.2).\n\n")
	w("| Scope | Leaves |\n|---|---|\n")
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w("| %s | %d |\n", k, counts[k])
	}
	w("| total | %d |\n\n", len(out))
	w("| Startup key | Value | Scope | O1 location | Basis |\n|---|---|---|---|---|\n")
	for _, a := range out {
		w("| `%s` | `%s` | %s | %s | %s |\n", a.Path, cell(a.Value), a.Scope, cell(a.Location), cell(a.Basis))
	}
	return b.String()
}

func cell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

// ───── Datastore migration ────────────────────────────────────────

// RenderDatastore fills the vendor containers of the anchor objects of
// the base datastore from the startup document's sections, RFC 7951
// encoded (64-bit integers as strings). Anchors the base does not carry
// are skipped (a CU-UP datastore has no GNBCUCPFunction); sections the
// startup document does not carry keep whatever the base has.
func RenderDatastore(m *o1scope.Module, doc *yaml.Node, base []byte) (string, error) {
	var ds map[string]any
	if err := json.Unmarshal(base, &ds); err != nil {
		return "", fmt.Errorf("base datastore: %w", err)
	}
	for key, why := range m.RemovedStartupKeys {
		if n := lookup(doc, key); n != nil && len(n.Content)+len(n.Value) > 0 {
			return "", fmt.Errorf("startup key %s carries a value but the split removes it: %s", key, why)
		}
	}
	for _, s := range m.Sections {
		def, ok := m.AnchorDef(s.Anchor)
		if !ok {
			return "", fmt.Errorf("section %s names unknown anchor %s", s.Container, s.Anchor)
		}
		target, ok, err := locate(ds, def.JSONPath)
		if err != nil {
			return "", err
		}
		if !ok {
			continue
		}
		prev, _ := target[m.Name+":"+s.Container].(map[string]any)
		obj := map[string]any{}
		if s.YAMLPath != "" {
			if src := lookup(doc, s.YAMLPath); src != nil {
				obj, err = encodeStruct(m, src, s)
				if err != nil {
					return "", fmt.Errorf("%s: %w", s.YAMLPath, err)
				}
			}
		}
		// Leaves the base datastore already carries under this container
		// are kept when the startup document does not state them.
		for k, v := range prev {
			name := m.LeafRenames[k]
			if name == "" {
				name = k
			}
			if _, set := obj[name]; !set {
				obj[name] = v
			}
		}
		if len(obj) == 0 && prev == nil && s.YAMLPath != "" && lookup(doc, s.YAMLPath) == nil {
			return "", fmt.Errorf("startup document has no %s section and the base carries no %s", s.YAMLPath, s.Container)
		}
		target[m.Name+":"+s.Container] = obj
	}
	out, err := json.MarshalIndent(ds, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out) + "\n", nil
}

// locate walks a JSONPath of single-entry lists.
func locate(root map[string]any, path []string) (map[string]any, bool, error) {
	cur := root
	for _, member := range path {
		list, ok := cur[member].([]any)
		if !ok {
			return nil, false, nil
		}
		if len(list) != 1 {
			return nil, false, fmt.Errorf("datastore member %s must carry exactly one entry, has %d", member, len(list))
		}
		cur, ok = list[0].(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf("datastore member %s entry is not an object", member)
		}
	}
	return cur, true, nil
}

func encodeStruct(m *o1scope.Module, src *yaml.Node, s o1scope.Section) (map[string]any, error) {
	obj := map[string]any{}
	for _, lc := range m.VendorLeaves(s) {
		n := mapChild(src, s.FormerKey(lc.YAMLKey))
		if n != nil && n.Kind == yaml.ScalarNode && m.StartupValue != nil {
			text, err := m.StartupValue(s, lc.YAMLKey, n.Value)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", lc.YAMLKey, err)
			}
			conv := *n
			conv.Value = text
			n = &conv
		}
		v, err := encodeField(n, lc.Field)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", lc.YAMLKey, err)
		}
		if v != nil {
			obj[o1scope.LeafName(lc.YAMLKey)] = v
		}
	}
	return obj, nil
}

func encodeAllFields(src *yaml.Node, t reflect.Type) (map[string]any, error) {
	obj := map[string]any{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		key := o1scope.YAMLKey(f)
		if key == "" {
			if f.Anonymous {
				inner, err := encodeAllFields(src, derefType(f.Type))
				if err != nil {
					return nil, err
				}
				for k, v := range inner {
					obj[k] = v
				}
			}
			continue
		}
		v, err := encodeField(mapChild(src, key), f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if v != nil {
			obj[o1scope.LeafName(key)] = v
		}
	}
	return obj, nil
}

func encodeField(n *yaml.Node, f reflect.StructField) (any, error) {
	if n == nil || n.Tag == "!!null" {
		return nil, nil
	}
	ft := derefType(f.Type)
	switch ft.Kind() {
	case reflect.Struct:
		return encodeAllFields(n, ft)
	case reflect.Slice:
		et := derefType(ft.Elem())
		if n.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("expected a sequence")
		}
		var list []any
		for i, item := range n.Content {
			if et.Kind() == reflect.Struct {
				entry, err := encodeAllFields(item, et)
				if err != nil {
					return nil, err
				}
				entry["idx"] = i
				list = append(list, entry)
				continue
			}
			v, err := encodeScalar(item.Value, et)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		if list == nil {
			list = []any{}
		}
		return list, nil
	default:
		return encodeScalar(n.Value, ft)
	}
}

// encodeScalar renders one scalar per RFC 7951: 64-bit integers as
// strings, others as JSON numbers, booleans and strings.
func encodeScalar(text string, t reflect.Type) (any, error) {
	switch t.Kind() {
	case reflect.Bool:
		return strconv.ParseBool(text)
	case reflect.String:
		return text, nil
	case reflect.Int, reflect.Int64, reflect.Uint, reflect.Uint64:
		if _, err := strconv.ParseInt(text, 10, 64); err != nil {
			if _, err2 := strconv.ParseUint(text, 10, 64); err2 != nil {
				return nil, fmt.Errorf("%q is not an integer", text)
			}
		}
		return text, nil
	case reflect.Int8, reflect.Int16, reflect.Int32:
		v, err := strconv.ParseInt(text, 10, 64)
		return v, err
	case reflect.Uint8, reflect.Uint16, reflect.Uint32:
		v, err := strconv.ParseUint(text, 10, 64)
		return v, err
	}
	return nil, fmt.Errorf("unsupported type %s", t)
}

// ───── Startup strip ──────────────────────────────────────────────

// StripStartup removes the O1-managed keys from a startup document,
// line-based so the remaining comments survive: a top-level section is
// removed with the comment block immediately above it; a nested key is
// removed with its indented body.
func StripStartup(m *o1scope.Module, text string) string {
	lines := strings.Split(text, "\n")
	remove := map[string]bool{}
	nested := map[string]bool{}
	for _, s := range m.Sections {
		if s.YAMLPath == "" {
			continue
		}
		if s.ConfigPath != "" {
			// Only the moved keys leave; the section keeps its bootstrap keys.
			for _, lc := range m.SectionLeaves(s) {
				nested[s.YAMLPath+"."+s.FormerKey(lc.YAMLKey)] = true
			}
			continue
		}
		if strings.Contains(s.YAMLPath, ".") {
			nested[s.YAMLPath] = true
		} else {
			remove[s.YAMLPath] = true
		}
	}
	for k := range m.IdentityBootstrapKeys {
		nested[k] = true
	}
	for k := range m.RemovedStartupKeys {
		nested[k] = true
	}
	var out []string
	i := 0
	for i < len(lines) {
		line := lines[i]
		if key, ok := topLevelKey(line); ok && (remove[key] || nested[key]) {
			for len(out) > 0 && strings.HasPrefix(strings.TrimSpace(out[len(out)-1]), "#") {
				out = out[:len(out)-1]
			}
			for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
				out = out[:len(out)-1]
			}
			i++
			for i < len(lines) {
				if _, isTop := topLevelKey(lines[i]); isTop {
					break
				}
				if strings.HasPrefix(lines[i], "#") {
					j := i
					for j < len(lines) && (strings.HasPrefix(lines[j], "#") || strings.TrimSpace(lines[j]) == "") {
						j++
					}
					if j < len(lines) {
						if _, isTop := topLevelKey(lines[j]); isTop {
							break
						}
					}
				}
				i++
			}
			if len(out) > 0 {
				out = append(out, "")
			}
			continue
		}
		out = append(out, line)
		i++
	}
	lines = out
	out = nil
	type frame struct {
		indent int
		key    string
	}
	var stack []frame
	i = 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "- ") {
			out = append(out, line)
			i++
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		key := strings.TrimSpace(strings.SplitN(trimmed, ":", 2)[0])
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		var parts []string
		for _, f := range stack {
			parts = append(parts, f.key)
		}
		path := strings.Join(append(parts, key), ".")
		if nested[path] {
			for len(out) > 0 && strings.HasPrefix(strings.TrimSpace(out[len(out)-1]), "#") &&
				len(out[len(out)-1])-len(strings.TrimLeft(out[len(out)-1], " ")) == indent {
				out = out[:len(out)-1]
			}
			i++
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
				if t != "" && ind <= indent {
					break
				}
				i++
			}
			continue
		}
		stack = append(stack, frame{indent: indent, key: key})
		out = append(out, line)
		i++
	}
	var final []string
	for _, l := range out {
		if strings.TrimSpace(l) == "" && len(final) > 0 && strings.TrimSpace(final[len(final)-1]) == "" {
			continue
		}
		final = append(final, l)
	}
	return strings.TrimRight(strings.Join(final, "\n"), "\n") + "\n"
}

func topLevelKey(line string) (string, bool) {
	if line == "" || line[0] == ' ' || line[0] == '#' || line[0] == '-' {
		return "", false
	}
	idx := strings.Index(line, ":")
	if idx <= 0 {
		return "", false
	}
	return line[:idx], true
}
