// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

// DCIField is one bit-field in a DCI format table (TS 38.212 §7.3.1).
type DCIField struct {
	Name string `json:"name"`
	Note string `json:"note,omitempty"`
	// Bits is the fixed width; BitsParam names a runtime width
	// parameter instead (e.g. the RIV field's fsize).
	Bits      int    `json:"bits,omitempty"`
	BitsParam string `json:"bits_param,omitempty"`
	// Const marks a field emitted with a fixed value (format
	// identifier); such fields take no function parameter.
	Const *uint32 `json:"const,omitempty"`
	// CType overrides the generated parameter type (default uint8_t).
	CType string `json:"ctype,omitempty"`
}

// DCIFormat is one DCI format.
type DCIFormat struct {
	Name   string     `json:"name"`
	Func   string     `json:"func"`
	Spec   string     `json:"spec"`
	Doc    string     `json:"doc,omitempty"`
	Fields []DCIField `json:"fields"`
}

// DCIFile is a DCI definition file.
type DCIFile struct {
	// Provenance records where the definitions came from and which
	// dialect they encode; carried for humans, not used by emitters.
	Provenance json.RawMessage `json:"provenance,omitempty"`
	Spec    string      `json:"spec"`
	Note    string      `json:"note,omitempty"`
	Prelude string      `json:"prelude,omitempty"` // "riv" adds RIV/fsize helpers
	Formats []DCIFormat `json:"formats"`
}

// LoadDCI reads and validates a DCI definition file.
func LoadDCI(path string) (*DCIFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f DCIFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(f.Formats) == 0 {
		return nil, fmt.Errorf("%s: no formats defined", path)
	}
	for _, fm := range f.Formats {
		if fm.Func == "" || fm.Name == "" {
			return nil, fmt.Errorf("%s: format missing name/func", path)
		}
		for _, fl := range fm.Fields {
			if fl.Name == "" {
				return nil, fmt.Errorf("%s/%s: field missing name", path, fm.Name)
			}
			if fl.Bits == 0 && fl.BitsParam == "" {
				return nil, fmt.Errorf("%s/%s: field %q needs bits or bits_param",
					path, fm.Name, fl.Name)
			}
		}
	}
	return &f, nil
}

// Params returns the generated function parameters for a format:
// every non-const field, then any width parameters, then dci_size.
func (fm DCIFormat) Params() ([]DCIField, []string) {
	var fields []DCIField
	var widths []string
	seen := map[string]bool{}
	for _, fl := range fm.Fields {
		if fl.Const == nil {
			fields = append(fields, fl)
		}
		if fl.BitsParam != "" && !seen[fl.BitsParam] {
			seen[fl.BitsParam] = true
			widths = append(widths, fl.BitsParam)
		}
	}
	return fields, widths
}
