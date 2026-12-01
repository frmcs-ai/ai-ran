// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
package runtime

import (
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
)

// traceDecode, gated by ASN1GO_TRACE_DECODE, prints each SEQUENCE field
// name + bit offset during reflective decode — a diagnostic for locating
// where a foreign encoding desyncs from our field model.
var traceDecode = os.Getenv("ASN1GO_TRACE_DECODE") != ""

// maxAllocLen caps reflective slice / make calls driven by length
// determinants read off the wire. Larger values likely indicate a
// malformed peer frame; bounding the alloc prevents OOM/DoS via
// crafted PDUs while staying generous for legitimate 3GPP lists
// (e.g. 65536-element RANfunctionsList).
const maxAllocLen uint64 = 1 << 24 // 16M entries / bytes

// metaCache caches parseMeta results keyed by raw tag string so the
// reflection-driven encoder/decoder doesn't re-tokenise the same tag
// on every PDU. Cache is process-wide and free of mutation; the
// generator emits each tag as a constant literal so the keys are
// stable for the lifetime of a binary.
var metaCache sync.Map // map[string]fieldMeta

// cachedMeta returns parseMeta(tag) using the process-wide cache.
func cachedMeta(tag string) fieldMeta {
	if v, ok := metaCache.Load(tag); ok {
		return v.(fieldMeta)
	}
	m := parseMeta(tag)
	metaCache.Store(tag, m)
	return m
}

// fieldMeta is parsed from `aper:"..."` struct tags.
type fieldMeta struct {
	ValueLB, ValueUB int64
	HasValueLB       bool
	// SeqExt marks a field whose type is an inline (anonymous)
	// extensible SEQUENCE — anonymous structs cannot carry the
	// APERExtensibleMarker method, so the extension flag rides the tag.
	SeqExt bool
	HasValueUB       bool
	SizeLB, SizeUB   uint64
	HasSizeLB        bool
	HasSizeUB        bool
	ValueExt         bool
	SizeExt          bool
	Optional         bool
	IsExt            bool
	OpenType         bool
	Skip             bool
	DirectChoice     bool

	// Element-level value constraint of a SEQUENCE/SET OF whose
	// elements are constrained primitives (e.g. SEQUENCE (SIZE
	// (0..100)) OF INTEGER (1..100)) — the SIZE tags describe the
	// list, these describe each element.
	ElemLB, ElemUB     int64
	HasElemLB          bool
	HasElemUB          bool
	ElemExt            bool

	// ExtAlt marks a CHOICE alternative that sits after the "..."
	// marker (X.691 §22.7 extension addition).
	ExtAlt bool

	// ExtGroup is the [[...]] extension-addition-group ordinal this ext
	// field belongs to (-1 = ungrouped: the field is its own addition).
	// Grouped fields are encoded per X.691 §18.9: the whole group is ONE
	// addition whose open type contains the group as a sequence
	// fragment (optional-preamble bits + member values).
	ExtGroup int
}

// elemMeta projects the element-level constraint of a SEQUENCE/SET OF
// into the fieldMeta its elements are encoded with.
func elemMeta(m fieldMeta) fieldMeta {
	return fieldMeta{
		ValueLB:    m.ElemLB,
		ValueUB:    m.ElemUB,
		HasValueLB: m.HasElemLB,
		HasValueUB: m.HasElemUB,
		ValueExt:   m.ElemExt,
	}
}

func parseMeta(tag string) fieldMeta {
	m, err := parseMetaStrict(tag)
	if err != nil {
		// Surface the bad tag once via panic — corrupt generator
		// output should never silently propagate to wire bytes.
		panic(fmt.Sprintf("runtime: bad aper tag %q: %v", tag, err))
	}
	return m
}

// parseMetaStrict is the underlying parser; parseMeta wraps it with
// panic-on-error so the generator stays the source of truth for tags.
// Tests use parseMetaStrict directly to assert error behaviour.
func parseMetaStrict(tag string) (fieldMeta, error) {
	var m fieldMeta
	m.ExtGroup = -1
	for _, part := range strings.Split(tag, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if kv := strings.SplitN(part, ":", 2); len(kv) == 2 {
			switch kv[0] {
			case "valueLB":
				v, err := strconv.ParseInt(kv[1], 10, 64)
				if err != nil {
					return m, fmt.Errorf("valueLB=%q: %w", kv[1], err)
				}
				m.ValueLB = v
				m.HasValueLB = true
			case "valueUB":
				v, err := strconv.ParseInt(kv[1], 10, 64)
				if err != nil {
					return m, fmt.Errorf("valueUB=%q: %w", kv[1], err)
				}
				m.ValueUB = v
				m.HasValueUB = true
			case "sizeLB":
				v, err := strconv.ParseUint(kv[1], 10, 64)
				if err != nil {
					return m, fmt.Errorf("sizeLB=%q: %w", kv[1], err)
				}
				m.SizeLB = v
				m.HasSizeLB = true
			case "sizeUB":
				v, err := strconv.ParseUint(kv[1], 10, 64)
				if err != nil {
					return m, fmt.Errorf("sizeUB=%q: %w", kv[1], err)
				}
				m.SizeUB = v
				m.HasSizeUB = true
			case "elemLB":
				v, err := strconv.ParseInt(kv[1], 10, 64)
				if err != nil {
					return m, fmt.Errorf("elemLB=%q: %w", kv[1], err)
				}
				m.ElemLB = v
				m.HasElemLB = true
			case "extGroup":
				v, err := strconv.ParseInt(kv[1], 10, 32)
				if err != nil {
					return m, fmt.Errorf("extGroup=%q: %w", kv[1], err)
				}
				m.ExtGroup = int(v)
			case "elemUB":
				v, err := strconv.ParseInt(kv[1], 10, 64)
				if err != nil {
					return m, fmt.Errorf("elemUB=%q: %w", kv[1], err)
				}
				m.ElemUB = v
				m.HasElemUB = true
			default:
				return m, fmt.Errorf("unknown key %q", kv[0])
			}
			continue
		}
		switch part {
		case "valueExt":
			m.ValueExt = true
		case "sizeExt":
			m.SizeExt = true
		case "optional":
			m.Optional = true
		case "ext":
			m.IsExt = true
		case "openType":
			m.OpenType = true
		case "skip":
			m.Skip = true
		case "directChoice":
			m.DirectChoice = true
		case "seqExt":
			m.SeqExt = true
		case "elemExt":
			m.ElemExt = true
		case "extAlt":
			m.ExtAlt = true
		default:
			return m, fmt.Errorf("unknown token %q", part)
		}
	}
	return m, nil
}

func MarshalAPER(v any) ([]byte, error) { return marshalPER(v, true) }
func MarshalUPER(v any) ([]byte, error) { return marshalPER(v, false) }

func UnmarshalAPER(b []byte, v any) error { return unmarshalPER(b, v, true) }
func UnmarshalUPER(b []byte, v any) error { return unmarshalPER(b, v, false) }

func marshalPER(v any, aligned bool) ([]byte, error) {
	w := NewWriter(aligned)
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	if err := encodeValue(w, rv, fieldMeta{}); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

func unmarshalPER(b []byte, v any, aligned bool) error {
	r := NewReader(b, aligned)
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer {
		return fmt.Errorf("Unmarshal target must be a pointer")
	}
	return decodeValue(r, rv.Elem(), fieldMeta{})
}

// encodeValue dispatches on the reflect.Kind of rv and uses meta from the
// enclosing struct tag (if any) for constraints.
func encodeValue(w *PerBitData, rv reflect.Value, meta fieldMeta) error {
	switch rv.Kind() {
	case reflect.Bool:
		b := uint64(0)
		if rv.Bool() {
			b = 1
		}
		return w.PutBits(b, 1)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return encodeInt(w, rv.Int(), meta)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return encodeInt(w, int64(rv.Uint()), meta)
	case reflect.Float64, reflect.Float32:
		return fmt.Errorf("REAL encoding not yet implemented")
	case reflect.String:
		return w.PutKMString(rv.String(), 7,
			meta.SizeExt, meta.SizeLB, meta.SizeUB, meta.HasSizeUB)
	case reflect.Slice:
		// []byte = OCTET STRING
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return w.PutOctetString(rv.Bytes(),
				meta.SizeExt, meta.SizeLB, meta.SizeUB, meta.HasSizeUB)
		}
		return encodeSequenceOf(w, rv, meta)
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		return encodeValue(w, rv.Elem(), meta)
	case reflect.Struct:
		return encodeStruct(w, rv, meta)
	}
	return fmt.Errorf("encodeValue: unsupported kind %s", rv.Kind())
}

func encodeInt(w *PerBitData, v int64, meta fieldMeta) error {
	switch {
	case meta.HasValueLB && meta.HasValueUB:
		if meta.ValueExt {
			inExt := v < meta.ValueLB || v > meta.ValueUB
			b := uint64(0)
			if inExt {
				b = 1
			}
			if err := w.PutBits(b, 1); err != nil {
				return err
			}
			if inExt {
				return w.PutUnconstrainedWhole(v)
			}
		}
		return w.PutConstrainedWhole(v, meta.ValueLB, meta.ValueUB)
	case meta.HasValueLB:
		return w.PutSemiConstrainedWhole(v, meta.ValueLB)
	default:
		return w.PutUnconstrainedWhole(v)
	}
}

// encodeSequenceOf: length + each element.
func encodeSequenceOf(w *PerBitData, rv reflect.Value, meta fieldMeta) error {
	length := uint64(rv.Len())
	// Validate SEQUENCE OF size constraint
	if meta.HasSizeUB && !meta.SizeExt && (length < meta.SizeLB || length > meta.SizeUB) {
		return fmt.Errorf("SEQUENCE OF length %d violates constraint SIZE(%d..%d)", length, meta.SizeLB, meta.SizeUB)
	}
	if meta.SizeExt {
		inExt := meta.HasSizeUB && (length < meta.SizeLB || length > meta.SizeUB)
		b := uint64(0)
		if inExt {
			b = 1
			meta.HasSizeUB = false
		}
		if err := w.PutBits(b, 1); err != nil {
			return err
		}
	}
	if err := w.PutLengthDeterminant(length, meta.SizeLB, meta.SizeUB, meta.HasSizeUB); err != nil {
		return err
	}
	em := elemMeta(meta)
	for i := 0; i < rv.Len(); i++ {
		if err := encodeValue(w, rv.Index(i), em); err != nil {
			return fmt.Errorf("[%d]: %w", i, err)
		}
	}
	return nil
}

// encodeStruct handles SEQUENCE, SET, and CHOICE.
// CHOICE is detected by the presence of an int field named "Present".
// bitStringType is cached for ConvertibleTo checks.
var bitStringType = reflect.TypeOf(BitString{})

func encodeStruct(w *PerBitData, rv reflect.Value, meta fieldMeta) error {
	rt := rv.Type()
	// Detect BitString and all named types derived from it (e.g.
	// NRCellIdentity, AMFSetID, TransportLayerAddress). These are defined
	// as 'type X runtime.BitString' in the generated code. The struct has
	// exactly 2 fields (Bytes []byte, BitLength uint64) and is convertible
	// to BitString. Pass the parent field's size constraint from the aper
	// tag so PutBitString uses the correct constrained encoding.
	if rt.ConvertibleTo(bitStringType) && rt.NumField() == 2 {
		bs := rv.Convert(bitStringType).Interface().(BitString)
		return w.PutBitString(bs, meta.SizeExt, meta.SizeLB, meta.SizeUB, meta.HasSizeUB)
	}
	// CHOICE detection
	if f, ok := rt.FieldByName("Present"); ok && f.Type.Kind() == reflect.Int {
		return encodeChoice(w, rv)
	}
	return encodeSequence(w, rv, meta)
}

// APERExtensibleMarker is implemented by every generated type that
// corresponds to an extensible ASN.1 SEQUENCE / SET / CHOICE. The runtime
// uses it to decide whether to emit the leading 1-bit extension marker
// per X.691.
type APERExtensibleMarker interface {
	APERExtensible()
}

func isExtensible(rv reflect.Value) bool {
	if rv.CanAddr() {
		if _, ok := rv.Addr().Interface().(APERExtensibleMarker); ok {
			return true
		}
	}
	return false
}

// extGroupsOf partitions extension-addition fields into X.691 addition
// groups: consecutive fields tagged with the same extGroup:N form one
// [[...]] group; untagged ext fields each form their own single-member
// legacy addition (encoded as the bare component, preserving the
// behaviour every already-generated protocol relies on).
func extGroupsOf(rt reflect.Type, extFields []int) (groups [][]int, grouped []bool) {
	last := -1
	haveLast := false
	for _, i := range extFields {
		m := cachedMeta(rt.Field(i).Tag.Get("aper"))
		if m.ExtGroup >= 0 && haveLast && m.ExtGroup == last {
			groups[len(groups)-1] = append(groups[len(groups)-1], i)
			continue
		}
		groups = append(groups, []int{i})
		grouped = append(grouped, m.ExtGroup >= 0)
		haveLast = m.ExtGroup >= 0
		last = m.ExtGroup
	}
	return groups, grouped
}

// marshalExtGroup encodes one [[...]] group as a sequence fragment:
// a presence bit per OPTIONAL member, then the present members.
func marshalExtGroup(rv reflect.Value, rt reflect.Type, group []int, aligned bool) ([]byte, error) {
	w := NewWriter(aligned)
	for _, i := range group {
		m := cachedMeta(rt.Field(i).Tag.Get("aper"))
		if !m.Optional {
			continue
		}
		present := uint64(0)
		if !isNilLike(rv.Field(i)) {
			present = 1
		}
		if err := w.PutBits(present, 1); err != nil {
			return nil, err
		}
	}
	for _, i := range group {
		m := cachedMeta(rt.Field(i).Tag.Get("aper"))
		f := rv.Field(i)
		if m.Optional && isNilLike(f) {
			continue
		}
		if err := encodeValue(w, f, m); err != nil {
			return nil, fmt.Errorf("field %s: %w", rt.Field(i).Name, err)
		}
	}
	_ = w.AlignToByte()
	return w.Bytes(), nil
}

func encodeSequence(w *PerBitData, rv reflect.Value, meta fieldMeta) error {
	rt := rv.Type()
	var rootFields, extFields []int
	for i := 0; i < rt.NumField(); i++ {
		m := cachedMeta(rt.Field(i).Tag.Get("aper"))
		if m.Skip {
			continue
		}
		if m.IsExt {
			extFields = append(extFields, i)
		} else {
			rootFields = append(rootFields, i)
		}
	}
	hasExtensions := len(extFields) > 0
	extensible := isExtensible(rv) || hasExtensions || meta.SeqExt
	anyExtPresent := false
	for _, i := range extFields {
		if !isNilLike(rv.Field(i)) {
			anyExtPresent = true
			break
		}
	}
	if extensible {
		b := uint64(0)
		if anyExtPresent {
			b = 1
		}
		if err := w.PutBits(b, 1); err != nil {
			return err
		}
	}
	// Optional preamble (1 bit per OPTIONAL/DEFAULT root field)
	for _, i := range rootFields {
		m := cachedMeta(rt.Field(i).Tag.Get("aper"))
		if !m.Optional {
			continue
		}
		present := uint64(0)
		if !isNilLike(rv.Field(i)) {
			present = 1
		}
		if err := w.PutBits(present, 1); err != nil {
			return err
		}
	}
	// Root components
	for _, i := range rootFields {
		m := cachedMeta(rt.Field(i).Tag.Get("aper"))
		f := rv.Field(i)
		if m.Optional && isNilLike(f) {
			continue
		}
		if m.OpenType {
			var inner []byte
			var err error
			if m.DirectChoice && f.Kind() == reflect.Struct {
				// 3GPP-style: encode just the alternative selected by
				// `Present`, no CHOICE index. The receiver disambiguates
				// from a sibling `id` field via the table constraint.
				inner, err = marshalDirectChoice(f, w.Aligned)
			} else {
				inner, err = marshalFieldToBytes(f, m, w.Aligned)
			}
			if err != nil {
				return fmt.Errorf("field %s: %w", rt.Field(i).Name, err)
			}
			if err := w.PutOpenType(inner); err != nil {
				return fmt.Errorf("field %s: %w", rt.Field(i).Name, err)
			}
			continue
		}
		if err := encodeValue(w, f, m); err != nil {
			return fmt.Errorf("field %s: %w", rt.Field(i).Name, err)
		}
	}
	// Extensions: the count + presence bitmap + values follow ONLY
	// when the extension bit was set (at least one extension addition
	// present) — X.691 §18. Writing them unconditionally (whenever the
	// type merely *has* extension fields) desynchronises decode, which
	// reads the bitmap only when the extension bit is 1; harmless at a
	// byte-aligned/EOF boundary but corrupts a following field in an
	// unaligned (UPER) nested sequence.
	if anyExtPresent {
		// X.691 §18.7-18.9: normally-small count of addition GROUPS, a
		// presence bit per group, then each present group as an open
		// type. A [[...]] group's open type holds the group encoded as a
		// sequence fragment; an ungrouped (legacy) addition holds the
		// bare component.
		groups, grouped := extGroupsOf(rt, extFields)
		n := uint64(len(groups))
		if err := w.PutNormallySmallNonNegative(n - 1); err != nil {
			return err
		}
		presence := make([]bool, len(groups))
		for gi, grp := range groups {
			for _, i := range grp {
				if !isNilLike(rv.Field(i)) {
					presence[gi] = true
					break
				}
			}
		}
		for _, p := range presence {
			b := uint64(0)
			if p {
				b = 1
			}
			if err := w.PutBits(b, 1); err != nil {
				return err
			}
		}
		for gi, grp := range groups {
			if !presence[gi] {
				continue
			}
			var inner []byte
			var err error
			if grouped[gi] {
				inner, err = marshalExtGroup(rv, rt, grp, w.Aligned)
			} else {
				inner, err = marshalFieldToBytes(rv.Field(grp[0]), cachedMeta(rt.Field(grp[0]).Tag.Get("aper")), w.Aligned)
			}
			if err != nil {
				return err
			}
			if err := w.PutOpenType(inner); err != nil {
				return err
			}
		}
	}
	return nil
}

// isExtensionAlt reports whether the named alternative on a CHOICE
// struct represents an extension addition rather than a root choice.
// The generator emits the extension wrapper as a field named
// "ChoiceExtension" / "ChoiceExtensions" or with a type whose name
// suffix is "ExtIEsEntry"; we honour both forms.
func isExtensionAlt(f reflect.StructField) bool {
	// Generator-marked X.691 §22.7 extension addition (alternatives
	// after the "..." marker) — the authoritative signal.
	if tag := f.Tag.Get("aper"); tag != "" && cachedMeta(tag).ExtAlt {
		return true
	}
	if f.Name == "ChoiceExtension" || f.Name == "ChoiceExtensions" {
		return true
	}
	t := f.Type
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	name := t.Name()
	return strings.HasSuffix(name, "ExtIEsEntry")
}

// splitChoiceAlts partitions the CHOICE alternatives into root and
// extension index lists, both holding the struct-field indices into
// the CHOICE struct.
func splitChoiceAlts(rt reflect.Type) (root, ext []int) {
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if f.Name == "Present" {
			continue
		}
		if isExtensionAlt(f) {
			ext = append(ext, i)
		} else {
			root = append(root, i)
		}
	}
	return
}

func encodeChoice(w *PerBitData, rv reflect.Value) error {
	present := int(rv.FieldByName("Present").Int())
	if present <= 0 {
		return fmt.Errorf("CHOICE: no alternative selected")
	}
	rt := rv.Type()
	root, ext := splitChoiceAlts(rt)
	// A "choice-extension" ProtocolIE-SingleContainer arm inside a
	// NON-extensible CHOICE (the modern 3GPP pattern — the container
	// replaces "...") is a root alternative, not an X.691 §22.7
	// extension addition. Only extensible CHOICEs have true
	// extension alternatives.
	if !isExtensible(rv) && len(ext) > 0 {
		root = append(root, ext...)
		ext = nil
	}
	all := append(append([]int{}, root...), ext...)
	idx := present - 1
	if idx < 0 || idx >= len(all) {
		return fmt.Errorf("CHOICE: Present=%d out of range", present)
	}
	inExt := idx >= len(root)
	if isExtensible(rv) {
		bit := uint64(0)
		if inExt {
			bit = 1
		}
		if err := w.PutBits(bit, 1); err != nil {
			return err
		}
	} else if inExt {
		return fmt.Errorf("CHOICE: Present=%d selects extension alternative but type is not extensible", present)
	}
	if inExt {
		// Extension alternative — encoded as a normally-small
		// non-negative whole number (zero-based) per X.691 §22.7,
		// followed by the value as an open type.
		extIdx := idx - len(root)
		if err := w.PutNormallySmallNonNegative(uint64(extIdx)); err != nil {
			return err
		}
		inner, err := marshalFieldToBytes(rv.Field(all[idx]), cachedMeta(rt.Field(all[idx]).Tag.Get("aper")), w.Aligned)
		if err != nil {
			return err
		}
		return w.PutOpenType(inner)
	}
	if err := w.PutConstrainedWhole(int64(idx), 0, int64(len(root)-1)); err != nil {
		return err
	}
	return encodeValue(w, rv.Field(all[idx]), cachedMeta(rt.Field(all[idx]).Tag.Get("aper")))
}

func marshalFieldToBytes(rv reflect.Value, meta fieldMeta, aligned bool) ([]byte, error) {
	w := NewWriter(aligned)
	if err := encodeValue(w, rv, meta); err != nil {
		return nil, err
	}
	_ = w.AlignToByte()
	return w.Bytes(), nil
}

// APERAlternativeChooser is implemented by every generated `<ObjectSet>Value`
// type. Given the sibling Id field's integer value, it returns the Present
// index of the alternative that should be decoded.
type APERAlternativeChooser interface {
	APERAlternativeForID(id int64) int
}

// decodeDirectChoice reads JUST the alternative chosen by the sibling id,
// then sets Present + the alternative pointer to the freshly-decoded value.
func decodeDirectChoice(r *PerBitData, rv reflect.Value, id int64) error {
	if !rv.CanAddr() {
		return fmt.Errorf("directChoice decode: value not addressable")
	}
	if !rv.CanSet() {
		return fmt.Errorf("directChoice decode: value not settable")
	}
	chooser, ok := rv.Addr().Interface().(APERAlternativeChooser)
	if !ok {
		return fmt.Errorf("directChoice decode: %s lacks APERAlternativeForID", rv.Type().Name())
	}
	present := chooser.APERAlternativeForID(id)
	if present <= 0 {
		return fmt.Errorf("directChoice decode: no alternative for id=%d", id)
	}
	rt := rv.Type()
	var alts []int
	for i := 0; i < rt.NumField(); i++ {
		if rt.Field(i).Name == "Present" {
			continue
		}
		alts = append(alts, i)
	}
	idx := present - 1
	if idx >= len(alts) {
		return fmt.Errorf("directChoice decode: Present=%d out of range", present)
	}
	rv.FieldByName("Present").SetInt(int64(present))
	fi := alts[idx]
	f := rv.Field(fi)
	if f.Kind() == reflect.Pointer && f.IsNil() {
		f.Set(reflect.New(f.Type().Elem()))
	}
	return decodeValue(r, f, cachedMeta(rt.Field(fi).Tag.Get("aper")))
}

// marshalDirectChoice encodes only the alternative selected by `Present` of
// a CHOICE-shaped struct, without writing a CHOICE index. Used inside open-
// type wrappers whose receiver-side type is determined by an &id sibling.
func marshalDirectChoice(rv reflect.Value, aligned bool) ([]byte, error) {
	rt := rv.Type()
	pf := rv.FieldByName("Present")
	if !pf.IsValid() {
		return nil, fmt.Errorf("directChoice: no Present field")
	}
	present := int(pf.Int())
	if present <= 0 {
		return nil, fmt.Errorf("directChoice: nothing selected")
	}
	var alts []int
	for i := 0; i < rt.NumField(); i++ {
		if rt.Field(i).Name == "Present" {
			continue
		}
		alts = append(alts, i)
	}
	idx := present - 1
	if idx >= len(alts) {
		return nil, fmt.Errorf("directChoice: Present=%d out of range", present)
	}
	w := NewWriter(aligned)
	fi := alts[idx]
	if err := encodeValue(w, rv.Field(fi), cachedMeta(rt.Field(fi).Tag.Get("aper"))); err != nil {
		return nil, err
	}
	_ = w.AlignToByte()
	return w.Bytes(), nil
}

func isNilLike(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		return v.IsNil()
	}
	return false
}

// --- decode ---

func decodeValue(r *PerBitData, rv reflect.Value, meta fieldMeta) error {
	switch rv.Kind() {
	case reflect.Bool:
		b, err := r.GetBits(1)
		if err != nil {
			return err
		}
		rv.SetBool(b == 1)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v, err := decodeInt(r, meta)
		if err != nil {
			return err
		}
		rv.SetInt(v)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v, err := decodeInt(r, meta)
		if err != nil {
			return err
		}
		rv.SetUint(uint64(v))
		return nil
	case reflect.String:
		s, err := r.GetKMString(7, meta.SizeExt, meta.SizeLB, meta.SizeUB, meta.HasSizeUB)
		if err != nil {
			return err
		}
		rv.SetString(s)
		return nil
	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			b, err := r.GetOctetString(meta.SizeExt, meta.SizeLB, meta.SizeUB, meta.HasSizeUB)
			if err != nil {
				return err
			}
			rv.SetBytes(b)
			return nil
		}
		return decodeSequenceOf(r, rv, meta)
	case reflect.Pointer:
		if rv.IsNil() {
			rv.Set(reflect.New(rv.Type().Elem()))
		}
		return decodeValue(r, rv.Elem(), meta)
	case reflect.Struct:
		return decodeStruct(r, rv, meta)
	}
	return fmt.Errorf("decodeValue: unsupported kind %s", rv.Kind())
}

func decodeInt(r *PerBitData, meta fieldMeta) (int64, error) {
	switch {
	case meta.HasValueLB && meta.HasValueUB:
		if meta.ValueExt {
			ext, err := r.GetBits(1)
			if err != nil {
				return 0, err
			}
			if ext == 1 {
				return r.GetUnconstrainedWhole()
			}
		}
		return r.GetConstrainedWhole(meta.ValueLB, meta.ValueUB)
	case meta.HasValueLB:
		return r.GetSemiConstrainedWhole(meta.ValueLB)
	default:
		return r.GetUnconstrainedWhole()
	}
}

func decodeSequenceOf(r *PerBitData, rv reflect.Value, meta fieldMeta) error {
	if meta.SizeExt {
		ext, err := r.GetBits(1)
		if err != nil {
			return err
		}
		if ext == 1 {
			meta.HasSizeUB = false
		}
	}
	length, err := r.GetLengthDeterminant(meta.SizeLB, meta.SizeUB, meta.HasSizeUB)
	if err != nil {
		return err
	}
	if length > maxAllocLen {
		return fmt.Errorf("decodeSequenceOf: length %d exceeds max %d", length, maxAllocLen)
	}
	slice := reflect.MakeSlice(rv.Type(), int(length), int(length))
	em := elemMeta(meta)
	for i := 0; i < int(length); i++ {
		if err := decodeValue(r, slice.Index(i), em); err != nil {
			return fmt.Errorf("[%d]: %w", i, err)
		}
	}
	rv.Set(slice)
	return nil
}

func decodeStruct(r *PerBitData, rv reflect.Value, meta fieldMeta) error {
	rt := rv.Type()
	if rt.ConvertibleTo(bitStringType) && rt.NumField() == 2 {
		bs, err := r.GetBitString(meta.SizeExt, meta.SizeLB, meta.SizeUB, meta.HasSizeUB)
		if err != nil {
			return err
		}
		rv.Set(reflect.ValueOf(bs).Convert(rt))
		return nil
	}
	if f, ok := rt.FieldByName("Present"); ok && f.Type.Kind() == reflect.Int {
		return decodeChoice(r, rv)
	}
	return decodeSequence(r, rv, meta)
}

func decodeSequence(r *PerBitData, rv reflect.Value, meta fieldMeta) error {
	rt := rv.Type()
	var rootFields, extFields []int
	for i := 0; i < rt.NumField(); i++ {
		m := cachedMeta(rt.Field(i).Tag.Get("aper"))
		if m.Skip {
			continue
		}
		if m.IsExt {
			extFields = append(extFields, i)
		} else {
			rootFields = append(rootFields, i)
		}
	}
	hasExtensions := len(extFields) > 0
	extensible := isExtensible(rv) || hasExtensions || meta.SeqExt
	extPresent := false
	if extensible {
		b, err := r.GetBits(1)
		if err != nil {
			return err
		}
		extPresent = b == 1
	}
	// Optional preamble
	optBits := make(map[int]bool)
	for _, i := range rootFields {
		m := cachedMeta(rt.Field(i).Tag.Get("aper"))
		if !m.Optional {
			continue
		}
		b, err := r.GetBits(1)
		if err != nil {
			return err
		}
		optBits[i] = b == 1
	}
	for _, i := range rootFields {
		m := cachedMeta(rt.Field(i).Tag.Get("aper"))
		if m.Optional && !optBits[i] {
			continue
		}
		f := rv.Field(i)
		if m.Optional {
			if f.Kind() == reflect.Pointer && f.IsNil() {
				f.Set(reflect.New(f.Type().Elem()))
			}
		}
		if m.OpenType {
			inner, err := r.GetOpenType()
			if err != nil {
				return fmt.Errorf("field %s: %w", rt.Field(i).Name, err)
			}
			subR := NewReader(inner, r.Aligned)
			if m.DirectChoice && f.Kind() == reflect.Struct {
				// Use the previously-decoded Id sibling to choose the alternative.
				idVal := int64(0)
				if idF := rv.FieldByName("Id"); idF.IsValid() {
					idVal = idF.Int()
				}
				if err := decodeDirectChoice(subR, f, idVal); err != nil {
					return fmt.Errorf("field %s: %w", rt.Field(i).Name, err)
				}
				continue
			}
			if err := decodeValue(subR, f, m); err != nil {
				return fmt.Errorf("field %s: %w", rt.Field(i).Name, err)
			}
			continue
		}
		if traceDecode {
			fmt.Fprintf(os.Stderr, "[dec] %s.%s @bit=%d\n", rt.Name(), rt.Field(i).Name, r.Pos)
		}
		if err := decodeValue(r, f, m); err != nil {
			return fmt.Errorf("field %s: %w", rt.Field(i).Name, err)
		}
	}
	if extPresent {
		n1, err := r.GetNormallySmallNonNegative()
		if err != nil {
			return err
		}
		n := int(n1 + 1)
		presence := make([]bool, n)
		for i := 0; i < n; i++ {
			b, err := r.GetBits(1)
			if err != nil {
				return err
			}
			presence[i] = b == 1
		}
		groups, grouped := extGroupsOf(rt, extFields)
		for gi := 0; gi < n && gi < len(groups); gi++ {
			if !presence[gi] {
				continue
			}
			inner, err := r.GetOpenType()
			if err != nil {
				return err
			}
			subR := NewReader(inner, r.Aligned)
			grp := groups[gi]
			if grouped[gi] {
				// [[...]] group: presence bit per OPTIONAL member, then
				// the present members in order.
				pres := make([]bool, len(grp))
				for k, i := range grp {
					m := cachedMeta(rt.Field(i).Tag.Get("aper"))
					if !m.Optional {
						pres[k] = true
						continue
					}
					bit, err := subR.GetBits(1)
					if err != nil {
						return err
					}
					pres[k] = bit == 1
				}
				for k, i := range grp {
					if !pres[k] {
						continue
					}
					f := rv.Field(i)
					if f.Kind() == reflect.Pointer && f.IsNil() {
						f.Set(reflect.New(f.Type().Elem()))
					}
					if err := decodeValue(subR, f, cachedMeta(rt.Field(i).Tag.Get("aper"))); err != nil {
						return err
					}
				}
			} else {
				f := rv.Field(grp[0])
				if f.Kind() == reflect.Pointer && f.IsNil() {
					f.Set(reflect.New(f.Type().Elem()))
				}
				if err := decodeValue(subR, f, cachedMeta(rt.Field(grp[0]).Tag.Get("aper"))); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func decodeChoice(r *PerBitData, rv reflect.Value) error {
	rt := rv.Type()
	root, ext := splitChoiceAlts(rt)
	// Mirror of encodeChoice: in a non-extensible CHOICE the
	// "choice-extension" container arm is a root alternative.
	if !isExtensible(rv) && len(ext) > 0 {
		root = append(root, ext...)
		ext = nil
	}
	all := append(append([]int{}, root...), ext...)
	inExt := false
	if isExtensible(rv) {
		bit, err := r.GetBits(1)
		if err != nil {
			return err
		}
		inExt = bit == 1
	}
	var idx int64
	if inExt {
		// Extension alternative: normally-small index, then open-type.
		extIdx, err := r.GetNormallySmallNonNegative()
		if err != nil {
			return err
		}
		if int(extIdx) >= len(ext) {
			return fmt.Errorf("CHOICE: extension index %d out of range (have %d)", extIdx, len(ext))
		}
		idx = int64(len(root)) + int64(extIdx)
		fi := all[idx]
		rv.FieldByName("Present").SetInt(idx + 1)
		f := rv.Field(fi)
		if f.Kind() == reflect.Pointer && f.IsNil() {
			f.Set(reflect.New(f.Type().Elem()))
		}
		inner, err := r.GetOpenType()
		if err != nil {
			return err
		}
		subR := NewReader(inner, r.Aligned)
		return decodeValue(subR, f, cachedMeta(rt.Field(fi).Tag.Get("aper")))
	}
	if len(root) == 0 {
		return fmt.Errorf("CHOICE: no root alternatives but extension bit not set")
	}
	idx, err := r.GetConstrainedWhole(0, int64(len(root)-1))
	if err != nil {
		return err
	}
	rv.FieldByName("Present").SetInt(idx + 1)
	fi := all[idx]
	f := rv.Field(fi)
	if f.Kind() == reflect.Pointer && f.IsNil() {
		f.Set(reflect.New(f.Type().Elem()))
	}
	return decodeValue(r, f, cachedMeta(rt.Field(fi).Tag.Get("aper")))
}
