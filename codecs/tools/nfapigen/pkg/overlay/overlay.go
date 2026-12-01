// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package overlay composes a vendor profile onto an SCF baseline
// definition.
//
// FAPI has no published machine-readable schema, but it does have a
// published shape: everyone implements SCF 222.10.02 or .04 and then
// deviates. Describing each vendor as a separate full transcription is
// what produced two independent descriptions of the same eight PDUs
// that nothing could prove agreed. A baseline plus a small, declarative
// delta says the same thing without the duplication, and the delta IS
// the interop documentation.
//
// Overlays are applied to the JSON DOCUMENT, before any file-kind
// specific loading. One implementation therefore serves every kind --
// pdu, msg, p5, dci, fapi -- and adding a kind needs no work here.
//
// Anchors are NAMES, never indices. A missing anchor is a hard error
// rather than a silently skipped edit: when the baseline moves under an
// overlay, the build must fail instead of quietly applying the change
// to the wrong field.
package overlay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

// Op is one edit against the baseline.
type Op struct {
	// Op is set | remove | insert_after | insert_before.
	Op string `json:"op"`
	// Where addresses the target by NAME at each level, e.g.
	// {"messages": "dl_tti_req", "fields": "n_pdus"}. Every level must
	// resolve or the overlay fails.
	Where map[string]string `json:"where"`
	// Set holds the properties to overwrite (op set).
	Set map[string]json.RawMessage `json:"set,omitempty"`
	// Field is the object to insert (op insert_*).
	Field json.RawMessage `json:"field,omitempty"`
	// Reason is required. An overlay entry without a stated reason is
	// an undocumented deviation, which is the thing this replaces.
	Reason string `json:"reason"`
}

// File is a profile overlay.
type File struct {
	Overlay    string          `json:"overlay"`
	Extends    string          `json:"extends"`
	Spec       string          `json:"spec"`
	Note       string          `json:"note,omitempty"`
	Provenance json.RawMessage `json:"provenance,omitempty"`
	Operations []Op            `json:"operations"`
}

// Load reads an overlay file.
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
	if f.Overlay == "" || f.Extends == "" {
		return nil, fmt.Errorf("%s: needs overlay + extends", path)
	}
	for i, op := range f.Operations {
		if op.Reason == "" {
			return nil, fmt.Errorf("%s: operation %d has no reason; an "+
				"overlay entry without one is an undocumented deviation", path, i)
		}
		switch op.Op {
		case "set", "remove", "insert_after", "insert_before":
		default:
			return nil, fmt.Errorf("%s: operation %d: unknown op %q", path, i, op.Op)
		}
	}
	return &f, nil
}

// Apply composes the overlay onto the baseline document and returns the
// merged JSON.
func Apply(base []byte, ov *File) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(base, &doc); err != nil {
		return nil, fmt.Errorf("baseline: %w", err)
	}
	for i, op := range ov.Operations {
		if err := applyOne(doc, op); err != nil {
			return nil, fmt.Errorf("%s op %d (%s): %w", ov.Overlay, i, op.Reason, err)
		}
	}
	return json.MarshalIndent(doc, "", " ")
}

// walk resolves all but the last level of Where, returning the slice
// that holds the final target and the name to find in it.
func walk(doc map[string]any, where map[string]string) ([]any, string, string, error) {
	// Deterministic order: containers are addressed outermost first,
	// and JSON maps have no order, so follow the document instead --
	// take whichever key of Where exists at this level.
	cur := any(doc)
	var lastSlice []any
	var lastKey, lastName string
	remaining := map[string]string{}
	for k, v := range where {
		remaining[k] = v
	}
	for len(remaining) > 0 {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, "", "", fmt.Errorf("expected an object while resolving %v", remaining)
		}
		progressed := false
		for k, name := range remaining {
			raw, present := m[k]
			if !present {
				continue
			}
			arr, ok := raw.([]any)
			if !ok {
				return nil, "", "", fmt.Errorf("%q is not a list", k)
			}
			idx := indexByName(arr, name)
			if idx < 0 {
				return nil, "", "", fmt.Errorf("no entry named %q in %q", name, k)
			}
			delete(remaining, k)
			lastSlice, lastKey, lastName = arr, k, name
			if len(remaining) == 0 {
				return lastSlice, lastKey, lastName, nil
			}
			cur = arr[idx]
			progressed = true
			break
		}
		if !progressed {
			return nil, "", "", fmt.Errorf("could not resolve %v at this level", remaining)
		}
	}
	return lastSlice, lastKey, lastName, nil
}

func indexByName(arr []any, name string) int {
	for i, e := range arr {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if s, _ := m["name"].(string); s == name {
			return i
		}
	}
	return -1
}

func applyOne(doc map[string]any, op Op) error {
	if len(op.Where) == 0 {
		return fmt.Errorf("no where clause")
	}
	arr, key, name, err := walk(doc, op.Where)
	if err != nil {
		return err
	}
	idx := indexByName(arr, name)
	if idx < 0 {
		return fmt.Errorf("no entry named %q in %q", name, key)
	}

	switch op.Op {
	case "set":
		tgt, _ := arr[idx].(map[string]any)
		if tgt == nil {
			return fmt.Errorf("%q is not an object", name)
		}
		for k, raw := range op.Set {
			var v any
			if err := json.Unmarshal(raw, &v); err != nil {
				return fmt.Errorf("set %s: %w", k, err)
			}
			if _, present := tgt[k]; !present && k != "value" {
				// Setting a property the baseline never declared is
				// usually a typo in the overlay, not an intended edit.
				return fmt.Errorf("set %s: baseline field %q has no such "+
					"property; overlays edit what the baseline declares", k, name)
			}
			tgt[k] = v
		}
	case "remove", "insert_after", "insert_before":
		// These change the length of the parent list, so they must be
		// written back through the document rather than the local copy.
		return applyListOp(doc, op, key, name)
	}
	return nil
}

// applyListOp re-resolves the parent object so the modified slice can be
// stored back; Go slices are values and a local append would be lost.
func applyListOp(doc map[string]any, op Op, key, name string) error {
	parent, err := parentOf(doc, op.Where, key)
	if err != nil {
		return err
	}
	arr, _ := parent[key].([]any)
	idx := indexByName(arr, name)
	if idx < 0 {
		return fmt.Errorf("no entry named %q in %q", name, key)
	}
	switch op.Op {
	case "remove":
		parent[key] = append(append([]any{}, arr[:idx]...), arr[idx+1:]...)
	case "insert_after", "insert_before":
		if len(op.Field) == 0 {
			return fmt.Errorf("%s needs a field", op.Op)
		}
		var v any
		if err := json.Unmarshal(op.Field, &v); err != nil {
			return err
		}
		at := idx
		if op.Op == "insert_after" {
			at = idx + 1
		}
		out := append([]any{}, arr[:at]...)
		out = append(out, v)
		parent[key] = append(out, arr[at:]...)
	}
	return nil
}

// parentOf resolves the object that directly holds list `key`.
func parentOf(doc map[string]any, where map[string]string, key string) (map[string]any, error) {
	cur := any(doc)
	remaining := map[string]string{}
	for k, v := range where {
		if k != key {
			remaining[k] = v
		}
	}
	for len(remaining) > 0 {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("expected an object")
		}
		progressed := false
		for k, name := range remaining {
			raw, present := m[k]
			if !present {
				continue
			}
			arr, ok := raw.([]any)
			if !ok {
				return nil, fmt.Errorf("%q is not a list", k)
			}
			i := indexByName(arr, name)
			if i < 0 {
				return nil, fmt.Errorf("no entry named %q in %q", name, k)
			}
			delete(remaining, k)
			cur = arr[i]
			progressed = true
			break
		}
		if !progressed {
			return nil, fmt.Errorf("could not resolve %v", remaining)
		}
	}
	m, ok := cur.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("resolved to a non-object")
	}
	if _, present := m[key]; !present {
		return nil, fmt.Errorf("no %q list at the resolved level", key)
	}
	return m, nil
}
