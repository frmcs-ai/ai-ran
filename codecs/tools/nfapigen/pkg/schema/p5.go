// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
)

// P5TLV is one TLV in a P5 message table.
type P5TLV struct {
	Tag   string `json:"tag"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	From  string `json:"from,omitempty"`
	Const *int64 `json:"const,omitempty"`
	Count int    `json:"count,omitempty"`
	Raw   string `json:"raw,omitempty"`
	Note  string `json:"note,omitempty"`
}

// TagValue parses the hex tag.
func (t P5TLV) TagValue() uint16 {
	v, _ := strconv.ParseUint(t.Tag, 0, 16)
	return uint16(v)
}

// P5File is a P5 message definition file.
type P5File struct {
	// Provenance records where the definitions came from and which
	// dialect they encode; carried for humans, not used by emitters.
	Provenance   json.RawMessage `json:"provenance,omitempty"`
	Spec         string          `json:"spec"`
	Note         string          `json:"note,omitempty"`
	Package      string          `json:"package"`
	Func         string          `json:"func"`
	ParamsStruct string          `json:"params_struct"`
	NumTLV       int             `json:"num_tlv"`
	TLVs         []P5TLV         `json:"tlvs"`
}

// LoadP5 reads and validates a P5 definition file.
func LoadP5(path string) (*P5File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f P5File
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Func == "" || f.Package == "" {
		return nil, fmt.Errorf("%s: needs package+func", path)
	}
	for _, t := range f.TLVs {
		if t.Tag == "" || t.Kind == "" {
			return nil, fmt.Errorf("%s: tlv %q needs tag+kind", path, t.Name)
		}
		if t.From == "" && t.Const == nil && t.Raw == "" && t.Kind != "slot_config" {
			return nil, fmt.Errorf("%s: tlv %q needs from or const", path, t.Name)
		}
	}
	return &f, nil
}

// GoType returns the params-struct member type for a TLV kind.
func (t P5TLV) GoType() string {
	switch t.Kind {
	case "u8", "u8_repeat":
		return "uint8"
	case "u8_list", "raw":
		return "[]uint8"
	case "u16", "scs_array_u16":
		return "uint16"
	case "u16_list":
		return "[]uint16"
	case "u32":
		return "uint32"
	case "i32":
		return "int32"
	case "u32_list":
		return "[]uint32"
	case "ipv4":
		return "string"
	}
	return ""
}
