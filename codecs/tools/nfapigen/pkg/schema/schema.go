// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package schema loads the declarative SCF 222.10.x PDU field tables
// that drive codec generation. One definition file per message family;
// a spec revision is a diff there, never a hand-edit of codec source.
package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

// Field kinds understood by the generator.
const (
	KindField       = "field"        // value from a struct member
	KindConst       = "const"        // fixed value, not in the struct
	KindParam       = "param"        // value from an encoder parameter
	KindZeros       = "zeros"        // N zero bytes
	KindArray       = "array"        // fixed-length byte array member
	KindBytes       = "bytes"        // variable-length member, length from bits field
	KindBlock       = "block"        // include a shared block
	KindRepeat      = "repeat"       // repeat fields over an array member
	KindRepeatIndex = "repeat_index" // repeat emitting the loop index
	KindIndex       = "index"        // the enclosing repeat's index
	KindFieldEcho   = "field_echo"   // re-emit a struct member already emitted
	// KindIf gates a group of fields on a bit of an already-decoded
	// field. The SCF indications are built this way: UCI.indication
	// carries its SR, HARQ and CSI parts only when the corresponding
	// bit of pduBitmap is set (SCF 222.10 3.4.9), so the wire length of
	// a PDU is not knowable from its type alone. Without this the
	// indications cannot be described at all, which is why they were
	// hand-parsed.
	KindIf = "if"
	// KindOctets is a payload whose length is a BYTE count in another
	// field (RX_Data's pdu_length, CRC's code-block bitmap). KindBytes
	// takes a BIT count; the SCF messages use both.
	KindOctets = "octets"
	// KindSkip steps over a variable region without interpreting it.
	// The SRS report TLV is vendor and report-type specific; skipping
	// it by its own declared length is honest where guessing at its
	// contents would not be. Align rounds the skip up (that TLV pads
	// its value to 4 bytes).
	KindSkip = "skip"
)

// Scalar wire types.
const (
	U8      = "u8"
	U16     = "u16"
	U32     = "u32"
	U24of32 = "u24_of_u32" // low 3 bytes of a u32 member, MSB first
)

// Field is one entry in a PDU's field table.
type Field struct {
	Kind string `json:"kind"`
	Type string `json:"type,omitempty"`
	Name string `json:"name,omitempty"`
	Note string `json:"note,omitempty"`

	Value *uint32 `json:"value,omitempty"` // const
	Param string  `json:"param,omitempty"` // param
	Len   int     `json:"len,omitempty"`   // zeros / array
	Block string  `json:"block,omitempty"` // block

	// repeat / repeat_index
	Count string `json:"count,omitempty"`
	// CountPow2 makes the repeat count 1<<Count rather than Count — the
	// SCF encoding for SRS symbol reports, where numSymbols is a log2
	// enum (TS 38.211 §6.4.1.4.3 allows 1, 2 or 4 symbols).
	CountPow2 bool `json:"count_pow2,omitempty"`
	// CountPopcountOf names a field whose SET BIT COUNT is the element
	// count — the SCF encoding for lists sized by a capability bitmap
	// (SRS report_type is one entry per set bit of usage).
	CountPopcountOf string  `json:"count_popcount_of,omitempty"`
	Array           string  `json:"array,omitempty"`
	ElemStruct      string  `json:"elem_struct,omitempty"`
	Max             int     `json:"max,omitempty"`
	Fields          []Field `json:"fields,omitempty"`

	// bytes
	LenBitsField string `json:"len_bits_field,omitempty"`

	// if: present when (CondField & CondMask) != 0
	CondField string `json:"cond_field,omitempty"`
	CondMask  uint32 `json:"cond_mask,omitempty"`

	// octets / skip: length in BYTES from another field
	LenField string `json:"len_field,omitempty"`
	LenBytes int    `json:"len_bytes,omitempty"` // octets: capacity
	// LenMacro names the capacity instead of LenBytes: a build-supplied
	// macro (the O-DU sizes its PDU buffers from one capacity header, so
	// the generated array must be declared with that name, not a copy of
	// its value). The file's Includes must bring the macro in.
	LenMacro string `json:"len_macro,omitempty"`
	Align    int    `json:"align,omitempty"`     // skip: round up to
	// BitsToBytes divides the length field by 8, rounding up (CRC's
	// code-block bitmap is one bit per code block).
	BitsToBytes bool `json:"bits_to_bytes,omitempty"`
}

// Block is a reusable field group (beamforming, v3/v4 tails).
type Block struct {
	Spec   string  `json:"spec"`
	Note   string  `json:"note,omitempty"`
	Fields []Field `json:"fields"`
}

// PDU is one SCF PDU body definition.
type PDU struct {
	Name   string  `json:"name"`
	Struct string  `json:"struct"`
	Spec   string  `json:"spec"`
	Doc    string  `json:"doc,omitempty"`
	Fields []Field `json:"fields"`
}

// File is a whole definition file.
type File struct {
	// Provenance records where the definitions came from and which
	// dialect they encode; carried for humans, not used by emitters.
	Provenance json.RawMessage `json:"provenance,omitempty"`
	// DialectDelta records, field by field, how these definitions
	// differ from the spec table they are named after -- checked
	// against a document, with the document and date named. A
	// definition that cites a spec section it does not implement
	// points every later reader at the wrong table, so the difference
	// belongs in the file rather than in someone's memory.
	DialectDelta json.RawMessage  `json:"dialect_delta,omitempty"`
	Spec         string           `json:"spec"`
	Note         string           `json:"note,omitempty"`
	// Includes are emitted after <stdint.h> in the generated header --
	// the headers a len_macro capacity comes from.
	Includes     []string         `json:"includes,omitempty"`
	Blocks       map[string]Block `json:"blocks"`
	PDUs         []PDU            `json:"pdus"`
}

// Load reads and validates a definition file.
func Load(path string) (*File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f File
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := f.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &f, nil
}

func (f *File) validate() error {
	if len(f.PDUs) == 0 {
		return fmt.Errorf("no pdus defined")
	}
	for _, p := range f.PDUs {
		if p.Name == "" || p.Struct == "" {
			return fmt.Errorf("pdu missing name/struct")
		}
		if err := f.validateFields(p.Name, p.Fields); err != nil {
			return err
		}
	}
	return nil
}

func (f *File) validateFields(ctx string, fields []Field) error {
	for _, fl := range fields {
		switch fl.Kind {
		case KindField, KindFieldEcho, KindIndex:
			if fl.Name == "" || fl.Type == "" {
				return fmt.Errorf("%s: %s needs name+type", ctx, fl.Kind)
			}
		case KindConst, KindParam:
			if fl.Type == "" {
				return fmt.Errorf("%s: %s needs type", ctx, fl.Kind)
			}
			if fl.Kind == KindConst && fl.Value == nil {
				return fmt.Errorf("%s: const %q needs value", ctx, fl.Name)
			}
			if fl.Kind == KindParam && fl.Param == "" {
				return fmt.Errorf("%s: param %q needs param", ctx, fl.Name)
			}
		case KindZeros, KindArray:
			if fl.Len <= 0 {
				return fmt.Errorf("%s: %s %q needs len", ctx, fl.Kind, fl.Name)
			}
		case KindBytes:
			if fl.Name == "" || fl.LenBitsField == "" {
				return fmt.Errorf("%s: bytes %q needs name+len_bits_field", ctx, fl.Name)
			}
		case KindBlock:
			if _, ok := f.Blocks[fl.Block]; !ok {
				return fmt.Errorf("%s: unknown block %q", ctx, fl.Block)
			}
		case KindOctets:
			if fl.Name == "" || fl.LenField == "" {
				return fmt.Errorf("%s: octets %q needs name+len_field", ctx, fl.Name)
			}
		case KindSkip:
			if fl.LenField == "" {
				return fmt.Errorf("%s: skip needs len_field", ctx)
			}
		case KindIf:
			if fl.CondField == "" || fl.CondMask == 0 {
				return fmt.Errorf("%s: if needs cond_field and a non-zero cond_mask", ctx)
			}
			if err := f.validateFields(ctx+".if", fl.Fields); err != nil {
				return err
			}
		case KindRepeat, KindRepeatIndex:
			if fl.Count == "" || fl.Max <= 0 {
				return fmt.Errorf("%s: repeat needs count+max", ctx)
			}
			if fl.Kind == KindRepeat && (fl.Array == "" || fl.ElemStruct == "") {
				return fmt.Errorf("%s: repeat needs array+elem_struct", ctx)
			}
			if err := f.validateFields(ctx+"."+fl.Kind, fl.Fields); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: unknown kind %q", ctx, fl.Kind)
		}
	}
	return nil
}

// Resolve expands block references so emitters see a flat field list
// (repeat bodies are expanded in place, keeping their nesting).
func (f *File) Resolve(fields []Field) []Field {
	out := make([]Field, 0, len(fields))
	for _, fl := range fields {
		switch fl.Kind {
		case KindBlock:
			out = append(out, f.Resolve(f.Blocks[fl.Block].Fields)...)
		case KindRepeat, KindRepeatIndex:
			cp := fl
			cp.Fields = f.Resolve(fl.Fields)
			out = append(out, cp)
		default:
			out = append(out, fl)
		}
	}
	return out
}
