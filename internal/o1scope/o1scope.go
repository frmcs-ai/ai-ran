// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package o1scope is the shared vocabulary of the O1 split of an NE's
// configuration: which former startup sections are managed over O1 as
// vendor augmentation containers of the 3GPP objects, which of their
// leaves are 3GPP attributes or derived, and how the containers map back
// into the NE's Go configuration by their YANG leaf names.
//
// The standards manage one configuration set per NF: the NRM datastore
// served over O1 (3GPP TS 28.541 IOCs, the O-RAN WG10 O1NRM additions,
// and vendor YANG augmentations of the 3GPP objects per TS 28.532 clause
// 12.1.3.2.5). A value the NRM does not model is therefore not a reason
// to keep it out of O1: it is a reason to model it in the vendor
// augmentation. The startup document keeps only what the process needs
// before its NETCONF server exists and what is not RAN configuration at
// all (O-RAN WG10 OAM Architecture: day-0 configuration takes place at
// NF deployment instantiation, under O2; O1 Interface clause 6.7.2: the
// element is pre-configured with its network-layer parameters, then
// registers and is managed over O1).
//
// Each NE declares one Module (its vendor YANG module and sections);
// internal/o1schema derives the module text, the audit table, the
// migrated datastore and the stripped startup document from it, and
// MapSections fills the NE's configuration from the O1 tree.
package o1scope

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// Scope is where one configuration leaf is managed.
type Scope int

const (
	// ScopeNRM: a 3GPP TS 28.541 attribute; the NE's bootstrap reads it
	// from the O1 tree.
	ScopeNRM Scope = iota
	// ScopeVendor: a leaf of a vendor augmentation container in the O1
	// tree, read by MapSections.
	ScopeVendor
	// ScopeDerived: computed from other O1 data; never configured.
	ScopeDerived
	// ScopeBootstrap: process-local startup value the NE needs before its
	// NETCONF server exists or that is not RAN configuration.
	ScopeBootstrap
	// ScopeRemoved: a startup key the split removes outright.
	ScopeRemoved
)

func (s Scope) String() string {
	switch s {
	case ScopeNRM:
		return "O1 3GPP NRM"
	case ScopeVendor:
		return "O1 vendor augmentation"
	case ScopeDerived:
		return "derived"
	case ScopeBootstrap:
		return "startup (bootstrap)"
	case ScopeRemoved:
		return "removed"
	}
	return "unknown"
}

// Anchor is the 3GPP object a vendor container augments, by the object's
// YANG list name ("GNBDUFunction", "NRCellDU", "GNBCUCPFunction").
type Anchor string

// Activation says when a committed change of a container takes effect.
type Activation string

const (
	// ActivationRuntime: applied by the commit applier without a restart.
	ActivationRuntime Activation = "runtime"
	// ActivationRestart: recorded in the running datastore and applied
	// when the NE next starts.
	ActivationRestart Activation = "restart"
)

// AnchorDef describes one augmentable 3GPP object of a module.
type AnchorDef struct {
	Anchor Anchor
	// AugmentPath is the YANG augment target path with module prefixes.
	AugmentPath string
	// JSONPath is the RFC 7951 member path from the document root to the
	// object list, e.g. ["_3gpp-common-managed-element:ManagedElement",
	// "_3gpp-nr-nrm-gnbdufunction:GNBDUFunction"]; each member is a list
	// of which the single-instance NE runtime holds exactly one entry.
	JSONPath []string
	// Description is the augment statement's description.
	Description string
}

// Import is one YANG import of the module.
type Import struct{ Module, Prefix string }

// Section is one former startup section managed over O1 as one vendor
// container.
type Section struct {
	// YAMLPath is the section's former startup key ("scheduler",
	// "access.drb_rlc"); empty for a container that never had one.
	YAMLPath string
	// ConfigPath is the section's place in the NE configuration when it
	// differs from YAMLPath (yaml keys, or `o1section` tags for sections
	// the startup document no longer carries).
	ConfigPath string
	// Container is the YANG container name in the vendor module.
	Container string
	Anchor    Anchor
	// Type is the Go section struct; its yaml tags name the leaves.
	Type       reflect.Type
	Activation Activation
	// Description is the container description in the module.
	Description string
	// NRM names the yaml keys of the struct that are 3GPP attributes
	// (key → attribute); they are not leaves of the container.
	NRM map[string]string
	// Derived names the yaml keys computed from other O1 data (key →
	// basis); not leaves of the container.
	Derived map[string]string
	// Why gives the ownership basis (specification reference) of vendor
	// leaves, by yaml key.
	Why map[string]string
	// Former maps a yaml key of the struct to the startup key it replaces
	// under YAMLPath when the two differ (a duration became a millisecond
	// count). The audit, the strip and the datastore migration read the
	// former key; StartupValue converts its text.
	Former map[string]string
}

// FormerKey returns the startup key a struct yaml key had.
func (s Section) FormerKey(key string) string {
	if f, ok := s.Former[key]; ok {
		return f
	}
	return key
}

// Path returns the section's place in the NE configuration.
func (s Section) Path() string {
	if s.ConfigPath != "" {
		return s.ConfigPath
	}
	return s.YAMLPath
}

// Module is one NE's vendor YANG module and its sections.
type Module struct {
	// NE names the element ("O-DU"); Command its o1-schema command
	// ("odu/cmd/odu-o1-schema"); ScopeSource the file declaring the
	// module (the revision reference); AuditTarget the make target
	// rendering the audit table.
	NE, Command, ScopeSource, AuditTarget string

	Name, Namespace, Prefix, Revision string
	// Description is the module description; RevisionDescription the
	// current revision's; Revisions the earlier revisions kept verbatim.
	Description         string
	RevisionDescription string
	Revisions           []Revision
	Imports             []Import
	Anchors             []AnchorDef
	Sections            []Section
	// IdentityBootstrapKeys are startup keys of bootstrap sections that
	// carry NRM identity data (key → 3GPP attribute); the bootstrap reads
	// them from the O1 tree and the startup document must not carry them.
	IdentityBootstrapKeys map[string]string
	// RemovedStartupKeys are startup keys the split removes outright
	// (key → reason).
	RemovedStartupKeys map[string]string
	// BootstrapSectionReasons say why each remaining top-level startup
	// section stays outside O1.
	BootstrapSectionReasons map[string]string
	// LeafRenames maps container leaf names of an earlier module revision
	// to their current names, for datastore migration.
	LeafRenames map[string]string
	// ConfigSrc is the directory of the NE configuration package sources
	// (field documentation for the module).
	ConfigSrc string
	// StartupValue converts the startup text of one section leaf to the
	// leaf's value text during datastore migration (a "10s" duration to
	// "10000" for a millisecond leaf, an ASN.1 index to its enum name).
	// nil keeps every value verbatim.
	StartupValue func(s Section, key, text string) (string, error)
}

// Revision is an earlier module revision.
type Revision struct{ Date, Description string }

// AnchorDef returns the definition of an anchor.
func (m *Module) AnchorDef(a Anchor) (AnchorDef, bool) {
	for _, d := range m.Anchors {
		if d.Anchor == a {
			return d, true
		}
	}
	return AnchorDef{}, false
}

// LeafClass is the classification of one field of a section struct.
type LeafClass struct {
	YAMLKey string
	Field   reflect.StructField
	Scope   Scope
	// NRMAttr names the 3GPP attribute for ScopeNRM leaves.
	NRMAttr string
	// Why is the basis (specification reference).
	Why string
}

// SectionLeaves classifies every yaml-tagged field of a section struct.
func (m *Module) SectionLeaves(s Section) []LeafClass {
	var out []LeafClass
	t := s.Type
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		key := YAMLKey(f)
		if key == "" {
			continue
		}
		lc := LeafClass{YAMLKey: key, Field: f, Scope: ScopeVendor, Why: s.Why[key]}
		if attr, ok := s.NRM[key]; ok {
			lc.Scope, lc.NRMAttr = ScopeNRM, attr
		}
		if why, ok := s.Derived[key]; ok {
			lc.Scope, lc.Why = ScopeDerived, why
		}
		if s.YAMLPath != "" {
			if why, ok := m.RemovedStartupKeys[s.YAMLPath+"."+key]; ok {
				lc.Scope, lc.Why = ScopeRemoved, why
			}
			if attr, ok := m.IdentityBootstrapKeys[s.YAMLPath+"."+key]; ok {
				lc.Scope, lc.NRMAttr = ScopeNRM, attr
				lc.Why = "3GPP TS 28.541 attribute; the bootstrap reads it from the O1 tree"
			}
		}
		out = append(out, lc)
	}
	return out
}

// VendorLeaves returns the section's fields that are leaves of its
// vendor container.
func (m *Module) VendorLeaves(s Section) []LeafClass {
	var out []LeafClass
	for _, lc := range m.SectionLeaves(s) {
		if lc.Scope == ScopeVendor {
			out = append(out, lc)
		}
	}
	return out
}

// YAMLKey returns the yaml key of a struct field, "" when the field is
// not serialized ("-") or inline.
func YAMLKey(f reflect.StructField) string {
	tag := f.Tag.Get("yaml")
	if tag == "" {
		return ""
	}
	parts := strings.Split(tag, ",")
	if parts[0] == "-" {
		return ""
	}
	for _, p := range parts[1:] {
		if p == "inline" {
			return ""
		}
	}
	return parts[0]
}

// SectionTag reads the `o1section` tag of a configuration field: the
// former yaml key of a section the startup document no longer carries.
func SectionTag(f reflect.StructField) string { return f.Tag.Get("o1section") }

// EnumValues returns the YANG enumeration of a string field declared with
// an `o1enum:"a,b,c"` tag, nil for a plain string.
func EnumValues(f reflect.StructField) []string {
	tag := f.Tag.Get("o1enum")
	if tag == "" {
		return nil
	}
	return strings.Split(tag, ",")
}

// LeafName is the YANG leaf name of a yaml key: lower camel case, the
// convention of the 3GPP NRM modules ("dl_max_layers" → "dlMaxLayers").
func LeafName(yamlKey string) string {
	parts := strings.Split(yamlKey, "_")
	var b strings.Builder
	for i, p := range parts {
		if p == "" {
			continue
		}
		if i == 0 {
			b.WriteString(p)
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]))
		b.WriteString(p[1:])
	}
	return b.String()
}

// ───── O1 tree → configuration mapping ────────────────────────────

// MapSections fills every section of cfg (a pointer to the NE
// configuration struct) from the vendor containers carried by the
// anchor objects given (Anchor → pointer to the ygot struct of the
// object). Sections whose anchor is not given are skipped: a CU-UP tree
// carries no GNBCUCPFunction. The containers have no presence statement
// (RFC 7950 clause 7.5.1), so an absent container is the empty one and
// every mandatory leaf it lacks is an error: the datastore is the only
// source of these values and the NE never substitutes a built-in.
//
// The vendor YANG module is generated from the section structs, so every
// leaf of a container corresponds to exactly one yaml-tagged field of
// its section struct: the leaf name is LeafName(yaml key). The ygot
// bindings tag each Go field with the YANG name (`path:"dlMaxLayers"`),
// which is what the mapper resolves on; no name is guessed.
func MapSections(m *Module, cfg any, anchors map[Anchor]any) error {
	for _, s := range m.Sections {
		obj, ok := anchors[s.Anchor]
		if !ok || obj == nil {
			continue
		}
		anchor := reflect.ValueOf(obj)
		if anchor.Kind() != reflect.Ptr || anchor.IsNil() {
			return fmt.Errorf("%s: anchor object must be a non-nil pointer", s.Anchor)
		}
		src, ok := FieldByPath(anchor.Elem(), s.Container)
		if !ok {
			return fmt.Errorf("O1 bindings carry no %s container under %s (regenerate codecs/gen/o1)", s.Container, s.Anchor)
		}
		if src.Kind() == reflect.Ptr && src.IsNil() {
			// RFC 7950 clause 7.5.1: a container without a presence
			// statement exists whenever the tree exists; an absent one is
			// the empty container. Its mandatory leaves report their own
			// absence below, and a container of lists alone (an empty SI
			// schedule) is complete.
			src = reflect.New(src.Type().Elem())
		}
		dst, err := SectionValue(cfg, s.Path())
		if err != nil {
			return err
		}
		if err := mapStruct(dst, src.Elem(), m.VendorLeaves(s), s.Path()); err != nil {
			return fmt.Errorf("%s/%s: %w", s.Anchor, s.Container, err)
		}
	}
	return nil
}

// SectionValue returns the addressable section struct of cfg named by
// its path ("access.drb_rlc"): yaml keys or `o1section` tags.
func SectionValue(cfg any, path string) (reflect.Value, error) {
	v := reflect.ValueOf(cfg)
	if v.Kind() != reflect.Ptr || v.IsNil() {
		return reflect.Value{}, fmt.Errorf("configuration must be a non-nil pointer")
	}
	v = v.Elem()
	for _, key := range strings.Split(path, ".") {
		found := false
		for i := 0; i < v.NumField(); i++ {
			f := v.Type().Field(i)
			if YAMLKey(f) == key || SectionTag(f) == key {
				v = v.Field(i)
				found = true
				break
			}
		}
		if !found {
			return reflect.Value{}, fmt.Errorf("configuration carries no section %q", path)
		}
		for v.Kind() == reflect.Ptr {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
	}
	return v, nil
}

// FieldByPath finds the field of a ygot struct value by its YANG name.
func FieldByPath(v reflect.Value, name string) (reflect.Value, bool) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).Tag.Get("path") == name {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

// mapStruct copies the leaves of a ygot container struct into a section
// struct. leaves restricts the fields at this level (the vendor leaves
// of a section); nil maps every yaml-tagged field (nested structs).
func mapStruct(dst, src reflect.Value, leaves []LeafClass, where string) error {
	t := dst.Type()
	wanted := map[string]bool{}
	for _, lc := range leaves {
		wanted[lc.YAMLKey] = true
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		key := YAMLKey(f)
		if key == "" {
			if f.Anonymous {
				if err := mapStruct(dst.Field(i), src, nil, where); err != nil {
					return err
				}
			}
			continue
		}
		if leaves != nil && !wanted[key] {
			continue
		}
		leaf := LeafName(key)
		sv, ok := FieldByPath(src, leaf)
		if !ok {
			return fmt.Errorf("%s.%s: bindings carry no leaf %q", where, key, leaf)
		}
		if err := mapField(dst.Field(i), sv, f); err != nil {
			return fmt.Errorf("%s.%s: %w", where, key, err)
		}
	}
	return nil
}

func mapField(dst, src reflect.Value, f reflect.StructField) error {
	dt := dst.Type()
	switch {
	case dt.Kind() == reflect.Ptr && dt.Elem().Kind() == reflect.Struct:
		if src.Kind() != reflect.Ptr || src.IsNil() {
			dst.Set(reflect.Zero(dt))
			return nil
		}
		n := reflect.New(dt.Elem())
		if err := mapStruct(n.Elem(), src.Elem(), nil, f.Name); err != nil {
			return err
		}
		dst.Set(n)
		return nil
	case dt.Kind() == reflect.Struct:
		if src.Kind() != reflect.Ptr || src.IsNil() {
			return fmt.Errorf("container is absent")
		}
		return mapStruct(dst, src.Elem(), nil, f.Name)
	case dt.Kind() == reflect.Ptr && dt.Elem().Kind() == reflect.Slice:
		sl, err := mapSlice(dt.Elem(), src)
		if err != nil {
			return err
		}
		p := reflect.New(dt.Elem())
		p.Elem().Set(sl)
		dst.Set(p)
		return nil
	case dt.Kind() == reflect.Slice:
		sl, err := mapSlice(dt, src)
		if err != nil {
			return err
		}
		dst.Set(sl)
		return nil
	case dt.Kind() == reflect.Ptr:
		// pointer scalar: absent stays nil (the section's own checks report it)
		if src.Kind() == reflect.Ptr && src.IsNil() {
			dst.Set(reflect.Zero(dt))
			return nil
		}
		if isEnum(src) && src.Int() == 0 {
			dst.Set(reflect.Zero(dt))
			return nil
		}
		v, err := convertScalar(src, dt.Elem())
		if err != nil {
			return err
		}
		p := reflect.New(dt.Elem())
		p.Elem().Set(v)
		dst.Set(p)
		return nil
	default:
		if src.Kind() == reflect.Ptr {
			if src.IsNil() {
				return fmt.Errorf("mandatory leaf is absent")
			}
			src = src.Elem()
		}
		if isEnum(src) && src.Int() == 0 {
			return fmt.Errorf("mandatory leaf is absent")
		}
		v, err := convertScalar(src, dt)
		if err != nil {
			return err
		}
		dst.Set(v)
		return nil
	}
}

// mapSlice builds a Go slice from a ygot leaf-list ([]T) or list
// (map[key]*Elem ordered by the idx leaf).
func mapSlice(st reflect.Type, src reflect.Value) (reflect.Value, error) {
	et := st.Elem()
	out := reflect.MakeSlice(st, 0, src.Len())
	switch src.Kind() {
	case reflect.Slice:
		for i := 0; i < src.Len(); i++ {
			v, err := convertScalar(src.Index(i), et)
			if err != nil {
				return reflect.Value{}, err
			}
			out = reflect.Append(out, v)
		}
		return out, nil
	case reflect.Map:
		type entry struct {
			idx uint64
			v   reflect.Value
		}
		var entries []entry
		iter := src.MapRange()
		for iter.Next() {
			e := iter.Value()
			if e.Kind() == reflect.Ptr {
				if e.IsNil() {
					continue
				}
				e = e.Elem()
			}
			idxV, ok := FieldByPath(e, "idx")
			if !ok || idxV.IsNil() {
				return reflect.Value{}, fmt.Errorf("list entry carries no idx")
			}
			entries = append(entries, entry{idx: idxV.Elem().Uint(), v: e})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].idx < entries[j].idx })
		for i, e := range entries {
			if e.idx != uint64(i) {
				return reflect.Value{}, fmt.Errorf("list idx values must be 0..n-1 without gaps (got %d at position %d)", e.idx, i)
			}
			elem := reflect.New(derefType(et)).Elem()
			if err := mapStruct(elem, e.v, nil, "list entry"); err != nil {
				return reflect.Value{}, err
			}
			if et.Kind() == reflect.Ptr {
				p := reflect.New(et.Elem())
				p.Elem().Set(elem)
				out = reflect.Append(out, p)
			} else {
				out = reflect.Append(out, elem)
			}
		}
		return out, nil
	}
	return reflect.Value{}, fmt.Errorf("bindings field is %s, expected a list or leaf-list", src.Type())
}

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t
}

// isEnum reports whether a bindings value is a ygot enumeration (an
// integer type with a String method returning the YANG enum name).
func isEnum(v reflect.Value) bool {
	if v.Kind() != reflect.Int64 && v.Kind() != reflect.Int {
		return false
	}
	_, ok := v.Type().MethodByName("String")
	return ok && v.Type().PkgPath() != ""
}

// convertScalar converts a bindings scalar to the section's scalar
// type, refusing narrowing that would change the value. A ygot
// enumeration converts to a string by its YANG enum name.
func convertScalar(src reflect.Value, dt reflect.Type) (reflect.Value, error) {
	if src.Kind() == reflect.Ptr {
		if src.IsNil() {
			return reflect.Value{}, fmt.Errorf("leaf is absent")
		}
		src = src.Elem()
	}
	if dt.Kind() == reflect.String && isEnum(src) {
		name := src.MethodByName("String").Call(nil)[0].String()
		return reflect.ValueOf(name).Convert(dt), nil
	}
	if !src.Type().ConvertibleTo(dt) {
		return reflect.Value{}, fmt.Errorf("bindings type %s is not convertible to %s", src.Type(), dt)
	}
	out := src.Convert(dt)
	switch {
	case isInt(src.Kind()) && isInt(dt.Kind()):
		if out.Int() != src.Int() {
			return reflect.Value{}, fmt.Errorf("value %d does not fit %s", src.Int(), dt)
		}
	case isUint(src.Kind()) && isUint(dt.Kind()):
		if out.Uint() != src.Uint() {
			return reflect.Value{}, fmt.Errorf("value %d does not fit %s", src.Uint(), dt)
		}
	case isInt(src.Kind()) && isUint(dt.Kind()):
		if src.Int() < 0 || uint64(src.Int()) != out.Uint() {
			return reflect.Value{}, fmt.Errorf("value %d does not fit %s", src.Int(), dt)
		}
	case isUint(src.Kind()) && isInt(dt.Kind()):
		if out.Int() < 0 || uint64(out.Int()) != src.Uint() {
			return reflect.Value{}, fmt.Errorf("value %d does not fit %s", src.Uint(), dt)
		}
	}
	return out, nil
}

func isInt(k reflect.Kind) bool {
	return k == reflect.Int || k == reflect.Int8 || k == reflect.Int16 || k == reflect.Int32 || k == reflect.Int64
}

func isUint(k reflect.Kind) bool {
	return k == reflect.Uint || k == reflect.Uint8 || k == reflect.Uint16 || k == reflect.Uint32 || k == reflect.Uint64
}
