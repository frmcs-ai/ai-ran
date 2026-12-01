// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package intent

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
)

// Delta computes the sparse IETF-JSON patch that turns `base` (a pinned O1
// template document) into `desired` (the operator's edited copy). The patch
// keeps every hierarchy-list key on the path to a changed value so the NRM
// instance resolves, and nothing else — the fragment claims only the leaves
// the operator actually changed, so per-cell and per-slice owners never
// collide with an untouched template value.
//
// `changed` is false and `patch` is nil when the two documents are equal.
// Removing a key or a hierarchy-list entry has no sparse-merge expression and
// is rejected: an instance is deleted on the running NE, never at creation.
func Delta(base, desired []byte) (patch []byte, changed bool, err error) {
	baseRoot, err := decodeObject(base, "template document")
	if err != nil {
		return nil, false, err
	}
	desiredRoot, err := decodeObject(desired, "desired document")
	if err != nil {
		return nil, false, err
	}
	diff, err := deltaObject(baseRoot, desiredRoot, "$")
	if err != nil {
		return nil, false, err
	}
	if len(diff) == 0 {
		return nil, false, nil
	}
	encoded, err := json.MarshalIndent(diff, "", "  ")
	if err != nil {
		return nil, false, err
	}
	return encoded, true, nil
}

// ApplyDelta merges a patch produced by Delta onto `base` and returns the
// complete document, so an operator edits the whole instance again rather
// than the sparse patch.
func ApplyDelta(base, patch []byte) ([]byte, error) {
	if _, err := decodeObject(base, "template document"); err != nil {
		return nil, err
	}
	if _, err := decodeObject(patch, "stored patch"); err != nil {
		return nil, err
	}
	return mergeOwnedBodies(json.RawMessage(base), string(patch))
}

func decodeObject(body []byte, what string) (map[string]any, error) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, fmt.Errorf("intent: %s must be one JSON object: %w", what, err)
	}
	if len(root) == 0 {
		return nil, errors.New("intent: " + what + " must not be empty")
	}
	return root, nil
}

func deltaObject(base, desired map[string]any, path string) (map[string]any, error) {
	for key := range base {
		if _, ok := desired[key]; !ok {
			return nil, fmt.Errorf("intent: %s/%s is removed; set a value instead (an instance is deleted on the running NE, not at creation)", path, key)
		}
	}
	keys := make([]string, 0, len(desired))
	for key := range desired {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := map[string]any{}
	for _, key := range keys {
		nextPath := path + "/" + key
		incoming := desired[key]
		existing, exists := base[key]
		if !exists {
			out[key] = cloneJSON(incoming)
			continue
		}
		incomingMap, incomingIsMap := incoming.(map[string]any)
		existingMap, existingIsMap := existing.(map[string]any)
		if incomingIsMap && existingIsMap {
			child, err := deltaObject(existingMap, incomingMap, nextPath)
			if err != nil {
				return nil, err
			}
			if len(child) > 0 {
				out[key] = child
			}
			continue
		}
		incomingList, incomingIsList := incoming.([]any)
		existingList, existingIsList := existing.([]any)
		if incomingIsList && existingIsList && isHierarchyList(key) {
			child, err := deltaHierarchyList(existingList, incomingList, nextPath)
			if err != nil {
				return nil, err
			}
			if len(child) > 0 {
				out[key] = child
			}
			continue
		}
		if !reflect.DeepEqual(existing, incoming) {
			// Scalars and non-hierarchy lists (pLMNInfoList, …) replace atomically.
			out[key] = cloneJSON(incoming)
		}
	}
	return out, nil
}

func deltaHierarchyList(base, desired []any, path string) ([]any, error) {
	baseByID := make(map[string]map[string]any, len(base))
	for _, raw := range base {
		entry, id, err := keyedObject(raw, path)
		if err != nil {
			return nil, err
		}
		baseByID[id] = entry
	}
	desiredIDs := map[string]bool{}
	out := make([]any, 0)
	for _, raw := range desired {
		entry, id, err := keyedObject(raw, path)
		if err != nil {
			return nil, err
		}
		desiredIDs[id] = true
		entryPath := path + "[id=" + id + "]"
		existing, ok := baseByID[id]
		if !ok {
			out = append(out, cloneJSON(entry))
			continue
		}
		child, err := deltaObject(existing, entry, entryPath)
		if err != nil {
			return nil, err
		}
		if len(child) == 0 {
			continue
		}
		child["id"] = id
		out = append(out, child)
	}
	for id := range baseByID {
		if !desiredIDs[id] {
			return nil, fmt.Errorf("intent: %s[id=%s] is removed; an instance is deleted on the running NE, not at creation", path, id)
		}
	}
	return out, nil
}
