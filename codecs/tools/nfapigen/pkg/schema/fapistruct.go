// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

// FAPIField is one field of an Aerial FAPI packed struct.
type FAPIField struct {
	Name string `json:"name"`
	// Type is one of: u8 | u16 | u32 | struct:<name> | flex_u8 |
	// flex_u16 | flex_struct:<name>. With Len>0, a fixed array.
	Type string `json:"type"`
	Len  int    `json:"len,omitempty"`
	Note string `json:"note,omitempty"`
}

// FAPIStruct is one packed struct.
type FAPIStruct struct {
	Name   string      `json:"name"`
	C      string      `json:"c"`   // the cuPHY struct name it mirrors
	Doc    string      `json:"doc,omitempty"`
	Fields []FAPIField `json:"fields"`
}

// FAPIFile is an Aerial FAPI struct definition file.
type FAPIFile struct {
	Provenance json.RawMessage `json:"provenance,omitempty"`
	Spec       string          `json:"spec"`
	Note       string          `json:"note,omitempty"`
	Profile    string          `json:"profile"`
	Prefix     string          `json:"prefix"`
	Structs    []FAPIStruct    `json:"structs"`
}

// LoadFAPI reads and validates an Aerial FAPI definition file.
func LoadFAPI(path string) (*FAPIFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f FAPIFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Prefix == "" {
		return nil, fmt.Errorf("%s: needs prefix", path)
	}
	known := map[string]bool{}
	for _, s := range f.Structs {
		known[s.Name] = true
	}
	for _, s := range f.Structs {
		if s.Name == "" {
			return nil, fmt.Errorf("%s: struct missing name", path)
		}
		for i, fl := range s.Fields {
			if fl.Name == "" || fl.Type == "" {
				return nil, fmt.Errorf("%s/%s: field missing name/type", path, s.Name)
			}
			if ref, ok := structRef(fl.Type); ok && !known[ref] {
				return nil, fmt.Errorf("%s/%s: unknown struct ref %q", path, s.Name, ref)
			}
			if isFlex(fl.Type) && i != len(s.Fields)-1 {
				return nil, fmt.Errorf("%s/%s: flexible field %q must be last", path, s.Name, fl.Name)
			}
		}
	}
	return &f, nil
}

func isFlex(t string) bool {
	return t == "flex_u8" || t == "flex_u16" || len(t) > 12 && t[:12] == "flex_struct:"
}

// structRef returns the referenced struct name for struct: / flex_struct: types.
func structRef(t string) (string, bool) {
	const s1, s2 = "struct:", "flex_struct:"
	if len(t) > len(s2) && t[:len(s2)] == s2 {
		return t[len(s2):], true
	}
	if len(t) > len(s1) && t[:len(s1)] == s1 {
		return t[len(s1):], true
	}
	return "", false
}

// StructRefExported is the exported form of structRef for emitters.
func StructRefExported(t string) (string, bool) { return structRef(t) }
