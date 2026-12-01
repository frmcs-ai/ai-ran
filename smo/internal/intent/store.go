// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package intent stores and composes independently owned desired-state
// fragments for each managed target. state.json is the sole read authority;
// desired.json and meta.json are compatibility projections for operators.
//
// Boundaries:
//
//   - cmstore is the cache of "what the NE currently has".
//   - intent is the source of "what the SMO wants the NE to have".
//   - Reconciler bridges the two through o1.Client.EditCommit.
//
// The compositor understands only the checked-in NRM hierarchy list keys.
// Every other configured leaf/list has exclusive ownership. Full schema
// validation remains at the target's generated-yang candidate datastore.
package intent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/localid"
)

// Meta is the per-target sidecar tracking when the intent was last
// edited and last successfully applied to the NE.
type Meta struct {
	Target      string    `json:"target"`
	Revision    uint64    `json:"revision"`
	UpdatedAt   time.Time `json:"updated_at"`
	SHA256      string    `json:"sha256"`
	Size        int64     `json:"size"`
	LastApply   time.Time `json:"last_apply,omitempty"`
	LastApplyOK bool      `json:"last_apply_ok"`
	LastError   string    `json:"last_error,omitempty"`
	// AppliedSHA256 is the hash of the most recent body the
	// reconciler successfully pushed via EditCommit. The drift
	// detector compares the current desired hash against this to
	// avoid replaying the same edit forever.
	AppliedSHA256 string         `json:"applied_sha256,omitempty"`
	Fragments     []FragmentMeta `json:"fragments"`
}

// Intent bundles the persisted JSON body plus its sidecar metadata.
type Intent struct {
	Meta
	Body string
}

// Store is the file-backed intent store rooted at Dir. All public
// methods are safe for concurrent use.
type Store struct {
	mu  sync.RWMutex
	dir string
}

// New constructs a Store anchored at `dir`. Created on first write.
func New(dir string) *Store {
	return &Store{dir: dir}
}

// Dir returns the configured root directory.
func (s *Store) Dir() string { return s.dir }

// Put is intentionally unavailable to production writers. Desired state must
// name an owner/domain and participate in optimistic revision control.
func (s *Store) Put(target, body string) (Meta, error) {
	return Meta{}, errors.New("intent: unowned Put is disabled; use PutFragment")
}

// Revision returns the current atomic target revision, including a retained
// empty state after the last fragment is removed.
func (s *Store) Revision(target string) uint64 {
	if validateTarget(target) != nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	state, _ := s.readStateLocked(target)
	return state.Revision
}

// PutFragment updates exactly one owner/domain at the expected target revision,
// composes every fragment, rejects ownership conflicts, and commits the new
// revision in one canonical state.json rename.
func (s *Store) PutFragment(target string, update FragmentUpdate) (Meta, error) {
	if err := validateTarget(target); err != nil {
		return Meta{}, err
	}
	if err := validateFragmentUpdate(update); err != nil {
		return Meta{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.dir, target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Meta{}, fmt.Errorf("intent: mkdir %s: %w", dir, err)
	}
	state, _ := s.readStateLocked(target)
	if update.ExpectedRevision != state.Revision {
		return Meta{}, &RevisionConflictError{Expected: update.ExpectedRevision, Current: state.Revision}
	}
	if state.Fragments == nil {
		state.Fragments = map[string]persistedFragment{}
	}
	fragmentBody := json.RawMessage(update.Body)
	if current, exists := state.Fragments[update.Owner]; exists && update.Mode == FragmentMergeOwned {
		if current.Domain != update.Domain {
			return Meta{}, fmt.Errorf("intent: owner %q cannot change domain from %q to %q", update.Owner, current.Domain, update.Domain)
		}
		merged, err := mergeOwnedBodies(current.Body, update.Body)
		if err != nil {
			return Meta{}, err
		}
		fragmentBody = merged
	}
	state.Fragments[update.Owner] = persistedFragment{
		FragmentMeta: FragmentMeta{Owner: update.Owner, Domain: update.Domain, Actor: update.Actor, Source: update.Source, UpdatedAt: time.Now().UTC()},
		Body:         fragmentBody,
	}
	body, err := composeFragments(state.Fragments)
	if err != nil {
		return Meta{}, err
	}
	sum := sha256.Sum256(body)
	meta := Meta{
		Target:        target,
		Revision:      state.Revision + 1,
		UpdatedAt:     time.Now(),
		SHA256:        hex.EncodeToString(sum[:]),
		Size:          int64(len(body)),
		LastApply:     state.Meta.LastApply,
		LastApplyOK:   state.Meta.LastApplyOK,
		LastError:     state.Meta.LastError,
		AppliedSHA256: state.Meta.AppliedSHA256,
		Fragments:     sortedFragmentMeta(state.Fragments),
	}
	state.Revision, state.Meta, state.Composed = meta.Revision, meta, body
	state.Audit = append(state.Audit, FragmentAudit{
		Revision: meta.Revision, Action: string(update.Mode), Owner: update.Owner,
		Domain: update.Domain, Actor: update.Actor, Source: update.Source,
		At: meta.UpdatedAt,
	})
	if err := persistStateLocked(dir, state); err != nil {
		return Meta{}, err
	}
	return meta, nil
}

// DeleteFragment removes one owner at an expected revision. Removing the last
// fragment retains the monotonically increasing state revision but produces no
// reconcilable Intent.
func (s *Store) DeleteFragment(target, owner, actor, source string, expectedRevision uint64) (uint64, error) {
	if err := validateTarget(target); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.readStateLocked(target)
	if !ok {
		return 0, fmt.Errorf("intent: %s has no fragment state", target)
	}
	if expectedRevision != state.Revision {
		return state.Revision, &RevisionConflictError{Expected: expectedRevision, Current: state.Revision}
	}
	if _, exists := state.Fragments[owner]; !exists {
		return state.Revision, nil
	}
	if actor == "" || source == "" {
		return state.Revision, errors.New("intent: delete actor and source are required")
	}
	removed := state.Fragments[owner]
	delete(state.Fragments, owner)
	body, err := composeFragments(state.Fragments)
	if err != nil {
		return state.Revision, err
	}
	state.Revision++
	state.Audit = append(state.Audit, FragmentAudit{
		Revision: state.Revision, Action: "delete", Owner: owner,
		Domain: removed.Domain, Actor: actor, Source: source, At: time.Now().UTC(),
	})
	state.Meta.Revision = state.Revision
	state.Meta.Target = target
	state.Meta.UpdatedAt = time.Now().UTC()
	state.Meta.Fragments = sortedFragmentMeta(state.Fragments)
	state.Meta.LastApplyOK = false
	state.Meta.LastError = ""
	state.Composed = body
	if len(state.Fragments) == 0 {
		state.Meta.SHA256, state.Meta.Size = "", 0
		state.Composed = nil
	} else {
		sum := sha256.Sum256(body)
		state.Meta.SHA256, state.Meta.Size = hex.EncodeToString(sum[:]), int64(len(body))
	}
	if err := persistStateLocked(filepath.Join(s.dir, target), state); err != nil {
		return state.Revision, err
	}
	return state.Revision, nil
}

// MarkApplied records that a reconcile push succeeded. Bumps
// LastApply + LastApplyOK; clears LastError.
func (s *Store) MarkApplied(target, sha string, at time.Time) error {
	if err := validateTarget(target); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.dir, target)
	state, ok := s.readStateLocked(target)
	if !ok {
		return fmt.Errorf("intent: %s not found", target)
	}
	state.Meta.LastApply = at
	state.Meta.LastApplyOK = true
	state.Meta.LastError = ""
	state.Meta.AppliedSHA256 = sha
	return persistStateLocked(dir, state)
}

// MarkFailed records a failed reconcile push.
func (s *Store) MarkFailed(target string, at time.Time, cause string) error {
	if err := validateTarget(target); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.dir, target)
	state, ok := s.readStateLocked(target)
	if !ok {
		return fmt.Errorf("intent: %s not found", target)
	}
	state.Meta.LastApply = at
	state.Meta.LastApplyOK = false
	state.Meta.LastError = cause
	return persistStateLocked(dir, state)
}

// Get returns the persisted intent for `target` or (zero, false)
// when none has been stored.
func (s *Store) Get(target string) (Intent, bool) {
	if validateTarget(target) != nil {
		return Intent{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readLocked(target)
}

// GetFragment returns the exact document owned by owner. Editors must use this
// instead of the composed projection, otherwise saving would claim peer-owned
// leaves and correctly trigger a conflict.
func (s *Store) GetFragment(target, owner string) (Fragment, bool) {
	if validateTarget(target) != nil || owner == "" {
		return Fragment{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	state, ok := s.readStateLocked(target)
	if !ok {
		return Fragment{}, false
	}
	stored, ok := state.Fragments[owner]
	if !ok {
		return Fragment{}, false
	}
	return Fragment{FragmentMeta: stored.FragmentMeta, Body: string(stored.Body)}, true
}

func (s *Store) readLocked(target string) (Intent, bool) {
	if validateTarget(target) != nil {
		return Intent{}, false
	}
	state, ok := s.readStateLocked(target)
	if !ok || len(state.Fragments) == 0 || len(state.Composed) == 0 {
		return Intent{}, false
	}
	return Intent{Meta: state.Meta, Body: string(state.Composed)}, true
}

func (s *Store) readStateLocked(target string) (persistedState, bool) {
	var state persistedState
	body, err := os.ReadFile(filepath.Join(s.dir, target, "state.json"))
	if err != nil || json.Unmarshal(body, &state) != nil || state.Meta.Target != target || state.Revision != state.Meta.Revision {
		return persistedState{}, false
	}
	if state.Fragments == nil {
		state.Fragments = map[string]persistedFragment{}
	}
	return state, true
}

// FragmentTargets lists targets currently carrying a fragment for owner.
func (s *Store) FragmentTargets(owner string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	var targets []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		state, ok := s.readStateLocked(entry.Name())
		if ok {
			if _, exists := state.Fragments[owner]; exists {
				targets = append(targets, entry.Name())
			}
		}
	}
	sort.Strings(targets)
	return targets
}

// List returns metadata for every persisted intent sorted by target.
func (s *Store) List() []Meta {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	out := make([]Meta, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if it, ok := s.readLocked(e.Name()); ok {
			out = append(out, it.Meta)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Target < out[j].Target })
	return out
}

// Delete removes a target's intent directory. Used when the operator
// removes a target from the registry.
func (s *Store) Delete(target string) error {
	if err := validateTarget(target); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(filepath.Join(s.dir, target))
}

func validateTarget(target string) error {
	if err := localid.Validate(target); err != nil {
		return fmt.Errorf("intent: invalid target %q: %w", target, err)
	}
	return nil
}

func writeMeta(dir string, m Meta) error {
	mb, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(dir, "meta.json"), mb, 0o644)
}

func sortedFragmentMeta(fragments map[string]persistedFragment) []FragmentMeta {
	owners := make([]string, 0, len(fragments))
	for owner := range fragments {
		owners = append(owners, owner)
	}
	sort.Strings(owners)
	out := make([]FragmentMeta, 0, len(owners))
	for _, owner := range owners {
		out = append(out, fragments[owner].FragmentMeta)
	}
	return out
}

// persistStateLocked writes compatibility projections first and commits the
// canonical revision last by atomically renaming state.json. Readers consume
// state.json only, so a crash cannot expose a new body with an old revision.
func persistStateLocked(dir string, state persistedState) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if len(state.Composed) > 0 {
		if err := atomicWrite(filepath.Join(dir, "desired.json"), state.Composed, 0o644); err != nil {
			return err
		}
	} else {
		// Keep the operator projection consistent with the canonical empty state.
		if err := atomicWrite(filepath.Join(dir, "desired.json"), []byte("{}\n"), 0o644); err != nil {
			return err
		}
	}
	if err := writeMeta(dir, state.Meta); err != nil {
		return err
	}
	body, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(dir, "state.json"), body, 0o644)
}

func atomicWrite(path string, body []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, mode); err != nil {
		return fmt.Errorf("intent: write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("intent: rename %s: %w", path, err)
	}
	return nil
}
