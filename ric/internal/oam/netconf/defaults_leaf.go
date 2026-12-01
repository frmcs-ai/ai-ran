// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// YANG default-leaf population (RFC 7950 §7.6.1). When an operator
// creates a container via <edit-config> but omits an optional leaf
// that carries a `default` statement, the datastore must materialise
// the schema default — otherwise <get-config> and the applier see a
// nil where the model guarantees a value.
//
// ygot v0.34 has no built-in default populator, so this walks the
// generated GoStruct against the SchemaTree (keyed by struct type
// name, the same lookup Unmarshal/Validate use) and fills nil scalar
// leaves and unset enum leaves whose schema entry declares a default.
// ytypes.StringToType converts the schema's string default into the
// leaf's concrete Go type (enums included).

package netconf

import (
	"reflect"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/openconfig/goyang/pkg/yang"
	"github.com/openconfig/ygot/ygot"
	"github.com/openconfig/ygot/ytypes"
)

var goEnumType = reflect.TypeOf((*ygot.GoEnum)(nil)).Elem()

// populateDefaults fills schema defaults across the whole device
// tree. Returns the number of leaves set. Safe on a nil tree.
func populateDefaults(dev *o1nrm.Device) int {
	if dev == nil {
		return 0
	}
	return applyDefaults(reflect.ValueOf(dev))
}

// applyDefaults recurses over one struct pointer value, setting
// defaults on its leaves and descending into nested containers and
// list entries. `sp` is a pointer to a generated GoStruct.
func applyDefaults(sp reflect.Value) int {
	if sp.Kind() != reflect.Ptr || sp.IsNil() {
		return 0
	}
	sv := sp.Elem()
	if sv.Kind() != reflect.Struct {
		return 0
	}
	entry := o1nrm.SchemaTree[sv.Type().Name()]
	set := 0
	st := sv.Type()
	for i := 0; i < sv.NumField(); i++ {
		f := sv.Field(i)
		name := pathName(st.Field(i).Tag.Get("path"))
		var ce *yang.Entry
		if entry != nil && name != "" {
			ce = entry.Dir[name]
		}

		switch f.Kind() {
		case reflect.Ptr:
			if f.Type().Elem().Kind() == reflect.Struct {
				set += applyDefaults(f) // nested container
			} else if f.IsNil() && hasDefault(ce) {
				if setLeafPtr(f, ce.Default[0]) {
					set++
				}
			}
		case reflect.Map:
			iter := f.MapRange()
			for iter.Next() {
				set += applyDefaults(iter.Value()) // list entries
			}
		default:
			// Non-pointer value leaf — ygot models enums this way.
			// Fill only when currently at the zero (unset) value.
			if f.Type().Implements(goEnumType) && f.CanSet() &&
				f.Int() == 0 && hasDefault(ce) {
				if v, err := ytypes.StringToType(f.Type(), ce.Default[0]); err == nil {
					f.Set(v)
					set++
				}
			}
		}
	}
	return set
}

// setLeafPtr allocates *T and stores the default parsed into T.
func setLeafPtr(f reflect.Value, def string) bool {
	elemT := f.Type().Elem()
	v, err := ytypes.StringToType(elemT, def)
	if err != nil {
		return false
	}
	p := reflect.New(elemT)
	// StringToType may return an assignable-but-not-identical kind
	// (e.g. plain uint64 for a defined uint type); convert to be safe.
	if v.Type() != elemT && v.Type().ConvertibleTo(elemT) {
		v = v.Convert(elemT)
	}
	p.Elem().Set(v)
	f.Set(p)
	return true
}

func hasDefault(e *yang.Entry) bool { return e != nil && len(e.Default) > 0 }

// pathName returns the leaf/container name from a ygot `path` tag.
// These 3GPP models use single-segment paths; guard for a compressed
// "a/b" by taking the last segment.
func pathName(tag string) string {
	if tag == "" {
		return ""
	}
	for i := len(tag) - 1; i >= 0; i-- {
		if tag[i] == '/' {
			return tag[i+1:]
		}
	}
	return tag
}
