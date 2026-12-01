// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package intent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

// OwnerKey creates a stable, filesystem-safe owner key from an explicit
// domain prefix and managed-object identity. The unhashed identity remains in
// FragmentMeta.Source for audit readability.
func OwnerKey(prefix string, identity ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(identity, "\x00")))
	return fmt.Sprintf("%s-%x", prefix, sum[:8])
}

// Domain identifies one typed desired-state producer. These are ownership
// domains, not priority levels: two domains claiming the same writable leaf is
// rejected instead of resolved by precedence.
type Domain string

const (
	DomainOperatorDocument Domain = "operator-document"
	DomainCellNRM          Domain = "cell-nrm"
	DomainSliceNRM         Domain = "slice-nrm"
)

// FragmentUpdate is one optimistic update to a target/owner fragment.
type FragmentUpdate struct {
	Owner            string
	Domain           Domain
	Body             string
	ExpectedRevision uint64
	Actor            string
	Source           string
	Mode             FragmentWriteMode
}

// FragmentWriteMode is explicit because replacing a complete owner document
// and applying a sparse patch to that same owner have different semantics.
type FragmentWriteMode string

const (
	FragmentReplace    FragmentWriteMode = "replace"
	FragmentMergeOwned FragmentWriteMode = "merge-owned"
)

// Fragment is one independently owned desired-state input. Body is the exact
// owner document; it is never reconstructed from the composed projection.
type Fragment struct {
	FragmentMeta
	Body string
}

// FragmentMeta is persisted audit provenance for one composed input.
type FragmentMeta struct {
	Owner     string    `json:"owner"`
	Domain    Domain    `json:"domain"`
	Actor     string    `json:"actor"`
	Source    string    `json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
}

type persistedFragment struct {
	FragmentMeta
	Body json.RawMessage `json:"body"`
}

type persistedState struct {
	Revision  uint64                       `json:"revision"`
	Meta      Meta                         `json:"meta"`
	Fragments map[string]persistedFragment `json:"fragments"`
	Composed  json.RawMessage              `json:"composed"`
	Audit     []FragmentAudit              `json:"audit"`
}

// FragmentAudit is the immutable provenance trail for fragment mutations.
type FragmentAudit struct {
	Revision uint64    `json:"revision"`
	Action   string    `json:"action"`
	Owner    string    `json:"owner"`
	Domain   Domain    `json:"domain"`
	Actor    string    `json:"actor"`
	Source   string    `json:"source"`
	At       time.Time `json:"at"`
}

// RevisionConflictError reports an optimistic-concurrency mismatch.
type RevisionConflictError struct {
	Expected uint64
	Current  uint64
}

func (e *RevisionConflictError) Error() string {
	return fmt.Sprintf("intent: revision conflict: expected %d, current %d", e.Expected, e.Current)
}

func validateFragmentUpdate(update FragmentUpdate) error {
	if update.Owner == "" || update.Actor == "" || update.Source == "" {
		return fmt.Errorf("intent: fragment owner, actor, and source are required")
	}
	for i, r := range update.Owner {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (i > 0 && (r == '-' || r == '_' || r == '.'))) {
			return fmt.Errorf("intent: invalid fragment owner %q", update.Owner)
		}
	}
	switch update.Domain {
	case DomainOperatorDocument, DomainCellNRM, DomainSliceNRM:
	default:
		return fmt.Errorf("intent: unsupported fragment domain %q", update.Domain)
	}
	if update.Mode != FragmentReplace && update.Mode != FragmentMergeOwned {
		return fmt.Errorf("intent: fragment write mode must be %q or %q", FragmentReplace, FragmentMergeOwned)
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(update.Body), &root); err != nil {
		return fmt.Errorf("intent: fragment body must be one JSON object: %w", err)
	}
	if len(root) == 0 {
		return fmt.Errorf("intent: fragment body must not be empty")
	}
	return nil
}

// mergeOwnedBodies applies a sparse update within one already-established
// owner. Only the modeled NRM hierarchy lists are keyed/merged; all other
// values, including pLMNInfoList, replace atomically.
func mergeOwnedBodies(current json.RawMessage, incoming string) ([]byte, error) {
	var dst, src map[string]any
	if err := json.Unmarshal(current, &dst); err != nil {
		return nil, fmt.Errorf("intent: stored owner fragment is invalid: %w", err)
	}
	if err := json.Unmarshal([]byte(incoming), &src); err != nil {
		return nil, fmt.Errorf("intent: incoming owner fragment is invalid: %w", err)
	}
	if err := mergeOwnedObject(dst, src, "$"); err != nil {
		return nil, err
	}
	return json.MarshalIndent(dst, "", "  ")
}

func mergeOwnedObject(dst, src map[string]any, path string) error {
	for key, incoming := range src {
		nextPath := path + "/" + key
		existing, exists := dst[key]
		if !exists {
			dst[key] = cloneJSON(incoming)
			continue
		}
		if key == "id" {
			if !reflect.DeepEqual(existing, incoming) {
				return fmt.Errorf("intent: hierarchy key changed at %s", nextPath)
			}
			continue
		}
		incomingMap, incomingIsMap := incoming.(map[string]any)
		existingMap, existingIsMap := existing.(map[string]any)
		if incomingIsMap && existingIsMap {
			if err := mergeOwnedObject(existingMap, incomingMap, nextPath); err != nil {
				return err
			}
			continue
		}
		incomingList, incomingIsList := incoming.([]any)
		existingList, existingIsList := existing.([]any)
		if incomingIsList && existingIsList && isHierarchyList(key) {
			merged, err := mergeOwnedHierarchyList(existingList, incomingList, nextPath)
			if err != nil {
				return err
			}
			dst[key] = merged
			continue
		}
		dst[key] = cloneJSON(incoming)
	}
	return nil
}

func mergeOwnedHierarchyList(dst, src []any, path string) ([]any, error) {
	byID := make(map[string]map[string]any, len(dst)+len(src))
	for _, raw := range dst {
		entry, id, err := keyedObject(raw, path)
		if err != nil {
			return nil, err
		}
		byID[id] = entry
	}
	for _, raw := range src {
		entry, id, err := keyedObject(raw, path)
		if err != nil {
			return nil, err
		}
		if existing, ok := byID[id]; ok {
			if err := mergeOwnedObject(existing, entry, path+"[id="+id+"]"); err != nil {
				return nil, err
			}
		} else {
			byID[id] = cloneJSON(entry).(map[string]any)
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, byID[id])
	}
	return out, nil
}

// composeFragments deterministically merges only the modeled IETF-JSON
// hierarchy lists. Writable leaf and non-hierarchy list ownership is exclusive;
// conflicting owners fail with a precise path.
func composeFragments(fragments map[string]persistedFragment) ([]byte, error) {
	owners := make([]string, 0, len(fragments))
	for owner := range fragments {
		owners = append(owners, owner)
	}
	sort.Strings(owners)
	composed := map[string]any{}
	claims := map[string]string{}
	for _, owner := range owners {
		var root map[string]any
		if err := json.Unmarshal(fragments[owner].Body, &root); err != nil {
			return nil, fmt.Errorf("intent: stored fragment %q is invalid: %w", owner, err)
		}
		if err := mergeObject(composed, root, "$", owner, claims); err != nil {
			return nil, err
		}
	}
	return json.MarshalIndent(composed, "", "  ")
}

func mergeObject(dst, src map[string]any, path, owner string, claims map[string]string) error {
	keys := make([]string, 0, len(src))
	for key := range src {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		nextPath := path + "/" + key
		incoming := src[key]
		existing, exists := dst[key]
		if !exists {
			if incomingList, ok := incoming.([]any); ok && isHierarchyList(key) {
				merged, err := mergeHierarchyList(nil, incomingList, nextPath, owner, claims)
				if err != nil {
					return err
				}
				dst[key] = merged
				continue
			}
			dst[key] = cloneJSON(incoming)
			claimLeaves(incoming, nextPath, owner, claims)
			continue
		}
		if key == "id" {
			if !reflect.DeepEqual(existing, incoming) {
				return fmt.Errorf("intent: hierarchy key changed at %s", nextPath)
			}
			continue
		}
		incomingMap, incomingIsMap := incoming.(map[string]any)
		existingMap, existingIsMap := existing.(map[string]any)
		if incomingIsMap && existingIsMap {
			if err := mergeObject(existingMap, incomingMap, nextPath, owner, claims); err != nil {
				return err
			}
			continue
		}
		incomingList, incomingIsList := incoming.([]any)
		existingList, existingIsList := existing.([]any)
		if incomingIsList && existingIsList && isHierarchyList(key) {
			merged, err := mergeHierarchyList(existingList, incomingList, nextPath, owner, claims)
			if err != nil {
				return err
			}
			dst[key] = merged
			continue
		}
		if prior, claimed := claims[nextPath]; claimed && prior != owner {
			return fmt.Errorf("intent: ownership conflict at %s between %q and %q", nextPath, prior, owner)
		}
		if !reflect.DeepEqual(existing, incoming) {
			return fmt.Errorf("intent: conflicting values at %s for owner %q", nextPath, owner)
		}
		claims[nextPath] = owner
	}
	return nil
}

func isHierarchyList(key string) bool {
	local := key
	if i := strings.LastIndexByte(local, ':'); i >= 0 {
		local = local[i+1:]
	}
	switch local {
	case "ManagedElement", "GNBDUFunction", "GNBCUCPFunction", "GNBCUUPFunction", "NRCellDU", "NRCellCU":
		return true
	default:
		return false
	}
}

func mergeHierarchyList(dst, src []any, path, owner string, claims map[string]string) ([]any, error) {
	byID := make(map[string]map[string]any, len(dst)+len(src))
	for _, raw := range dst {
		entry, id, err := keyedObject(raw, path)
		if err != nil {
			return nil, err
		}
		byID[id] = entry
	}
	for _, raw := range src {
		entry, id, err := keyedObject(raw, path)
		if err != nil {
			return nil, err
		}
		entryPath := path + "[id=" + id + "]"
		if existing, ok := byID[id]; ok {
			if err := mergeObject(existing, entry, entryPath, owner, claims); err != nil {
				return nil, err
			}
		} else {
			cloned := cloneJSON(entry).(map[string]any)
			byID[id] = cloned
			claimLeaves(cloned, entryPath, owner, claims)
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, byID[id])
	}
	return out, nil
}

func keyedObject(raw any, path string) (map[string]any, string, error) {
	entry, ok := raw.(map[string]any)
	if !ok {
		return nil, "", fmt.Errorf("intent: %s must contain objects", path)
	}
	id, ok := entry["id"].(string)
	if !ok || strings.TrimSpace(id) == "" {
		return nil, "", fmt.Errorf("intent: %s entry requires a non-empty string id", path)
	}
	return entry, id, nil
}

func claimLeaves(value any, path, owner string, claims map[string]string) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			claimLeaves(child, path+"/"+key, owner, claims)
		}
	case []any:
		// Non-hierarchy arrays are one atomic configured leaf-list/list claim.
		claims[path] = owner
	default:
		claims[path] = owner
	}
}

func cloneJSON(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			out[key] = cloneJSON(child)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = cloneJSON(child)
		}
		return out
	default:
		return typed
	}
}
