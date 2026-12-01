// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package o1xml converts between the two encodings of the O1
// datastore: NETCONF XML (RFC 6241 clause 7, elements qualified by the
// YANG module namespace) and RFC 7951 JSON (names qualified by the
// module name, clause 4). Both directions are driven by the generated
// O1 schema (codecs/gen/o1/o1-data-models) and the generated module
// namespace table (codecs/gen/o1/namespaces): an element the schema
// does not know, a namespace no checked-in module declares, or a leaf
// value that does not fit its YANG type is an error, and leaf values
// are encoded exactly as RFC 7951 clause 6 prescribes for their type.
package o1xml

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/openconfig/goyang/pkg/yang"
	"github.com/openconfig/ygot/util"

	o1ns "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/namespaces"
	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

// ErrUnknownElement marks an XML element the O1 schema does not
// define at that position (NETCONF error-tag unknown-element).
var ErrUnknownElement = errors.New("unknown element")

// ErrUnknownNamespace marks a namespace no checked-in module declares
// or a module name no checked-in module carries (error-tag
// unknown-namespace).
var ErrUnknownNamespace = errors.New("unknown namespace")

// ───── RFC 7951 JSON → NETCONF XML ────────────────────────────────

// JSONToXML renders an RFC 7951 document as NETCONF XML content: each
// module-qualified name opens an element in that module's namespace,
// unqualified names inherit the enclosing namespace, arrays repeat the
// element, and scalars become element text. Top-level names must be
// module-qualified (RFC 7951 clause 4).
func JSONToXML(rfc7951 []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(rfc7951))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil {
		return "", fmt.Errorf("o1xml: decode RFC 7951 JSON: %w", err)
	}
	var b strings.Builder
	if err := writeObject(&b, "", root, true); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeObject(b *strings.Builder, parentNS string, obj map[string]any, top bool) error {
	keys := make([]string, 0, len(obj))
	for key := range obj {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		name, namespace := key, parentNS
		if module, local, qualified := strings.Cut(key, ":"); qualified {
			resolved, known := o1ns.ModuleNamespace[module]
			if !known {
				return fmt.Errorf("o1xml: %q: %w: no checked-in YANG module is named %q", key, ErrUnknownNamespace, module)
			}
			name, namespace = local, resolved
		} else if top {
			return fmt.Errorf("o1xml: top-level name %q lacks its module name (RFC 7951 clause 4)", key)
		}
		if err := writeValue(b, name, namespace, parentNS, obj[key]); err != nil {
			return err
		}
	}
	return nil
}

func writeValue(b *strings.Builder, name, namespace, parentNS string, value any) error {
	switch x := value.(type) {
	case map[string]any:
		openElement(b, name, namespace, parentNS)
		if err := writeObject(b, namespace, x, false); err != nil {
			return err
		}
		closeElement(b, name)
	case []any:
		for _, item := range x {
			if err := writeValue(b, name, namespace, parentNS, item); err != nil {
				return err
			}
		}
	case nil:
		// RFC 7951 clause 6.9: the empty type is encoded as [null]; the
		// element carries no content.
		openElement(b, name, namespace, parentNS)
		closeElement(b, name)
	case json.Number:
		openElement(b, name, namespace, parentNS)
		b.WriteString(x.String())
		closeElement(b, name)
	case bool:
		openElement(b, name, namespace, parentNS)
		b.WriteString(strconv.FormatBool(x))
		closeElement(b, name)
	case string:
		openElement(b, name, namespace, parentNS)
		escapeText(b, x)
		closeElement(b, name)
	default:
		return fmt.Errorf("o1xml: %s: unsupported JSON value %T", name, value)
	}
	return nil
}

func openElement(b *strings.Builder, name, namespace, parentNS string) {
	b.WriteByte('<')
	b.WriteString(name)
	if namespace != parentNS {
		b.WriteString(` xmlns="`)
		escapeText(b, namespace)
		b.WriteByte('"')
	}
	b.WriteByte('>')
}

func closeElement(b *strings.Builder, name string) {
	b.WriteString("</")
	b.WriteString(name)
	b.WriteByte('>')
}

func escapeText(b *strings.Builder, s string) {
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		default:
			b.WriteRune(r)
		}
	}
}

// ───── NETCONF XML → RFC 7951 JSON ────────────────────────────────

type node struct {
	name     string
	ns       string
	text     string
	children []*node
}

// XMLToJSON converts NETCONF XML content (one or more top-level
// elements, as carried inside <config> or <data>) into the RFC 7951
// document the generated bindings unmarshal. Every element is resolved
// against the generated bindings: the element must name a field of the
// struct at that position, its namespace must be the one declared by
// the field's module (the module ygot recorded per field — for a node
// obtained through a grouping that is the module using the grouping,
// as RFC 7951 clause 4 requires), and its text is typed by the leaf's
// YANG type from the schema tree.
func XMLToJSON(payload []byte) ([]byte, error) {
	tops, err := parse(payload)
	if err != nil {
		return nil, err
	}
	object, err := objectOf(reflect.TypeOf(o1nrm.Device{}), "", tops, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(object)
}

func parse(payload []byte) ([]*node, error) {
	decoder := xml.NewDecoder(bytes.NewReader(payload))
	var tops []*node
	var stack []*node
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("o1xml: xml parse: %w", err)
		}
		switch t := token.(type) {
		case xml.StartElement:
			n := &node{name: t.Name.Local, ns: t.Name.Space}
			if len(stack) == 0 {
				tops = append(tops, n)
			} else {
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, errors.New("o1xml: xml parse: unbalanced end element")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text += string(t)
			}
		}
	}
	if len(stack) != 0 {
		return nil, errors.New("o1xml: xml parse: unterminated element")
	}
	if len(tops) == 0 {
		return nil, errors.New("o1xml: xml parse: no element")
	}
	return tops, nil
}

// fieldCache indexes the YANG-named fields of each generated struct.
var fieldCache sync.Map // reflect.Type → map[string]reflect.StructField

func fieldsOf(t reflect.Type) map[string]reflect.StructField {
	if cached, ok := fieldCache.Load(t); ok {
		return cached.(map[string]reflect.StructField)
	}
	fields := map[string]reflect.StructField{}
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if name := field.Tag.Get("path"); name != "" {
			fields[name] = field
		}
	}
	fieldCache.Store(t, fields)
	return fields
}

// objectOf builds the JSON object for the children of one generated
// struct (the fake root, a container or one list entry). path names
// the enclosing element for errors.
func objectOf(t reflect.Type, parentModule string, children []*node, path string) (map[string]any, error) {
	fields := fieldsOf(t)
	schema := o1nrm.SchemaTree[t.Name()]
	if schema == nil {
		return nil, fmt.Errorf("o1xml: %s: the schema tree has no entry for %s", path, t.Name())
	}
	object := map[string]any{}
	var order []string
	groups := map[string][]*node{}
	for _, child := range children {
		if _, seen := groups[child.name]; !seen {
			order = append(order, child.name)
		}
		groups[child.name] = append(groups[child.name], child)
	}
	for _, name := range order {
		siblings := groups[name]
		field, ok := fields[name]
		if !ok {
			return nil, fmt.Errorf("o1xml: %s: %w: %q", location(path, name), ErrUnknownElement, name)
		}
		module := field.Tag.Get("module")
		if module == "" {
			return nil, fmt.Errorf("o1xml: %s: the bindings record no module for the field", location(path, name))
		}
		namespace, known := o1ns.ModuleNamespace[module]
		if !known {
			return nil, fmt.Errorf("o1xml: %s: %w: module %q", location(path, name), ErrUnknownNamespace, module)
		}
		for _, sibling := range siblings {
			if sibling.ns == "" {
				return nil, fmt.Errorf("o1xml: %s: element carries no namespace; module %s declares %s", location(path, name), module, namespace)
			}
			if sibling.ns != namespace {
				return nil, fmt.Errorf("o1xml: %s: namespace %s, module %s declares %s", location(path, name), sibling.ns, module, namespace)
			}
		}
		key := name
		if module != parentModule {
			key = module + ":" + name
		}
		value, err := valueOf(field.Type, schema, name, module, siblings, location(path, name))
		if err != nil {
			return nil, err
		}
		object[key] = value
	}
	return object, nil
}

// valueOf converts the elements named by one field according to the
// field's generated type: keyed and unkeyed lists, ordered lists,
// containers, leaf-lists and leaves.
func valueOf(ft reflect.Type, schema *yang.Entry, name, module string, siblings []*node, path string) (any, error) {
	switch {
	case ft.Kind() == reflect.Map && isStructPointer(ft.Elem()):
		return listOf(ft.Elem().Elem(), module, siblings, path)
	case ft.Kind() == reflect.Slice && isStructPointer(ft.Elem()):
		return listOf(ft.Elem().Elem(), module, siblings, path)
	case isStructPointer(ft) && isOrderedList(ft):
		values, _ := ft.MethodByName("Values")
		return listOf(values.Type.Out(0).Elem().Elem(), module, siblings, path)
	case isStructPointer(ft):
		if len(siblings) != 1 {
			return nil, fmt.Errorf("o1xml: %s: container occurs %d times", path, len(siblings))
		}
		return objectOf(ft.Elem(), module, siblings[0].children, path)
	case ft.Kind() == reflect.Slice && ft.Name() != "Binary":
		entry, err := leafEntry(schema, name, path)
		if err != nil {
			return nil, err
		}
		items := make([]any, 0, len(siblings))
		for _, sibling := range siblings {
			value, err := scalarOf(entry, strings.TrimSpace(sibling.text), path)
			if err != nil {
				return nil, err
			}
			items = append(items, value)
		}
		return items, nil
	default:
		if len(siblings) != 1 {
			return nil, fmt.Errorf("o1xml: %s: leaf occurs %d times", path, len(siblings))
		}
		entry, err := leafEntry(schema, name, path)
		if err != nil {
			return nil, err
		}
		return scalarOf(entry, strings.TrimSpace(siblings[0].text), path)
	}
}

func listOf(elem reflect.Type, module string, siblings []*node, path string) ([]any, error) {
	items := make([]any, 0, len(siblings))
	for _, sibling := range siblings {
		item, err := objectOf(elem, module, sibling.children, path)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func isStructPointer(t reflect.Type) bool {
	return t.Kind() == reflect.Ptr && t.Elem().Kind() == reflect.Struct
}

// isOrderedList reports whether a generated pointer type is the
// ordered map ygot emits for an ordered-by-user list.
func isOrderedList(t reflect.Type) bool {
	_, ok := t.MethodByName("IsYANGOrderedList")
	return ok
}

func leafEntry(schema *yang.Entry, name, path string) (*yang.Entry, error) {
	entry := findChild(schema, name)
	if entry == nil {
		return nil, fmt.Errorf("o1xml: %s: the schema tree lacks the leaf", path)
	}
	return entry, nil
}

func location(path, name string) string {
	if path == "" {
		return name
	}
	return path + "/" + name
}

// findChild resolves a data node child by YANG name, descending
// through choice and case nodes, which have no XML representation
// (RFC 7950 clause 7.9).
func findChild(schema *yang.Entry, name string) *yang.Entry {
	if entry, ok := schema.Dir[name]; ok && !entry.IsChoice() && !entry.IsCase() {
		return entry
	}
	for _, entry := range schema.Dir {
		if entry.IsChoice() || entry.IsCase() {
			if found := findChild(entry, name); found != nil {
				return found
			}
		}
	}
	return nil
}

// scalarOf encodes a leaf's text per RFC 7951 clause 6 for the leaf's
// resolved YANG type.
func scalarOf(entry *yang.Entry, text, path string) (any, error) {
	resolved := entry
	if util.IsLeafRef(entry) {
		target, err := util.ResolveIfLeafRef(entry)
		if err != nil {
			return nil, fmt.Errorf("o1xml: %s: leafref: %w", path, err)
		}
		resolved = target
	}
	value, err := encodeScalar(resolved.Type, text)
	if err != nil {
		return nil, fmt.Errorf("o1xml: %s: %w", path, err)
	}
	return value, nil
}

func encodeScalar(t *yang.YangType, text string) (any, error) {
	switch t.Kind {
	case yang.Yint8, yang.Yint16, yang.Yint32:
		if _, err := strconv.ParseInt(text, 10, intBits(t.Kind)); err != nil {
			return nil, fmt.Errorf("%q is not a %s", text, t.Kind)
		}
		return json.Number(text), nil
	case yang.Yuint8, yang.Yuint16, yang.Yuint32:
		if _, err := strconv.ParseUint(text, 10, intBits(t.Kind)); err != nil {
			return nil, fmt.Errorf("%q is not a %s", text, t.Kind)
		}
		return json.Number(text), nil
	case yang.Yint64:
		// RFC 7951 clause 6.1: 64-bit integers are JSON strings.
		if _, err := strconv.ParseInt(text, 10, 64); err != nil {
			return nil, fmt.Errorf("%q is not an int64", text)
		}
		return text, nil
	case yang.Yuint64:
		if _, err := strconv.ParseUint(text, 10, 64); err != nil {
			return nil, fmt.Errorf("%q is not a uint64", text)
		}
		return text, nil
	case yang.Ydecimal64:
		if _, err := strconv.ParseFloat(text, 64); err != nil {
			return nil, fmt.Errorf("%q is not a decimal64", text)
		}
		return text, nil
	case yang.Ybool:
		switch text {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		return nil, fmt.Errorf("%q is not a boolean", text)
	case yang.Yempty:
		if text != "" {
			return nil, fmt.Errorf("empty leaf carries text %q", text)
		}
		return []any{nil}, nil
	case yang.Yunion:
		for _, member := range t.Type {
			if value, err := encodeScalar(member, text); err == nil {
				return value, nil
			}
		}
		return nil, fmt.Errorf("%q matches no member type of union %s", text, t.Name)
	case yang.Ystring, yang.Yenum, yang.Yidentityref, yang.Ybinary, yang.Ybits, yang.YinstanceIdentifier:
		return text, nil
	}
	return nil, fmt.Errorf("YANG type %s (%s) has no RFC 7951 encoding here", t.Name, t.Kind)
}

func intBits(kind yang.TypeKind) int {
	switch kind {
	case yang.Yint8, yang.Yuint8:
		return 8
	case yang.Yint16, yang.Yuint16:
		return 16
	default:
		return 32
	}
}
