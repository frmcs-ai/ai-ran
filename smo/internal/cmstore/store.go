// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package cmstore is the SMO's per-target CM snapshot cache.
//
// Each registered O1 target has a `cm/{name}/running.xml` file plus
// a `meta.json` carrying fetched-at, sha256, byte-size and any
// last-error. The store is the source of truth for:
//
//   - the dashboard's /cm page (one row per target, with drift dot),
//   - the per-target "Snapshot" tab on /targets/{name}/cm,
//   - the intent reconciler in smo/internal/intent (which compares
//     the desired tree against the most recent snapshot rather than
//     dialing the device every tick).
//
// The Reconciler periodically pulls `<get-config source=running/>`
// from every target and writes a fresh snapshot when the body
// changes. Atomic write-tmp-then-rename keeps the on-disk file
// internally consistent even across crashes.
package cmstore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/localid"
)

// Meta is the per-target sidecar (`meta.json`) that records when the
// snapshot was last refreshed and what the current body fingerprint
// is. The dashboard reads this for the "drift dot" / "stale" badge.
type Meta struct {
	Target    string    `json:"target"`
	FetchedAt time.Time `json:"fetched_at"`
	SHA256    string    `json:"sha256"`
	Size      int64     `json:"size"`
	LastError string    `json:"last_error,omitempty"`
}

// Snapshot bundles the on-disk body + its sidecar metadata. Body is
// the raw rpc-reply XML returned by the device.
type Snapshot struct {
	Meta
	Body string
}

// Store is the file-backed CM snapshot cache rooted at Dir. All
// public methods are safe for concurrent use.
type Store struct {
	mu  sync.RWMutex
	dir string
}

// New constructs a Store anchored at `dir`. The directory is created
// on first write; callers don't need to pre-mkdir.
func New(dir string) *Store {
	return &Store{dir: dir}
}

// Dir returns the configured root directory.
func (s *Store) Dir() string { return s.dir }

// Put writes `body` (rpc-reply XML) for `target`. Returns the
// resulting Meta so callers can log fetched_at / sha. lastErr is
// optional: when non-empty the body is still written but the meta
// records the error so the dashboard can surface it.
func (s *Store) Put(target, body string, fetchedAt time.Time, lastErr string) (Meta, error) {
	if err := validateTarget(target); err != nil {
		return Meta{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.dir, target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Meta{}, fmt.Errorf("cmstore: mkdir %s: %w", dir, err)
	}
	sum := sha256.Sum256([]byte(body))
	meta := Meta{
		Target:    target,
		FetchedAt: fetchedAt,
		SHA256:    hex.EncodeToString(sum[:]),
		Size:      int64(len(body)),
		LastError: lastErr,
	}
	if err := atomicWrite(filepath.Join(dir, "running.xml"), []byte(body), 0o644); err != nil {
		return Meta{}, err
	}
	mb, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return Meta{}, err
	}
	if err := atomicWrite(filepath.Join(dir, "meta.json"), mb, 0o644); err != nil {
		return Meta{}, err
	}
	return meta, nil
}

// Get returns the most recent Snapshot for `target` or (zero, false)
// when no snapshot has been written yet.
func (s *Store) Get(target string) (Snapshot, bool) {
	if validateTarget(target) != nil {
		return Snapshot{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readLocked(target)
}

func (s *Store) readLocked(target string) (Snapshot, bool) {
	if validateTarget(target) != nil {
		return Snapshot{}, false
	}
	dir := filepath.Join(s.dir, target)
	mb, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return Snapshot{}, false
	}
	var meta Meta
	if err := json.Unmarshal(mb, &meta); err != nil {
		return Snapshot{}, false
	}
	if meta.Target != target {
		return Snapshot{}, false
	}
	body, err := os.ReadFile(filepath.Join(dir, "running.xml"))
	if err != nil {
		return Snapshot{}, false
	}
	return Snapshot{Meta: meta, Body: string(body)}, true
}

// List returns the metadata for every snapshotted target sorted by
// name. The bodies are not loaded — callers needing a body call Get.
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
		if snap, ok := s.readLocked(e.Name()); ok {
			out = append(out, snap.Meta)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Target < out[j].Target })
	return out
}

// Delete removes a target's snapshot directory. Used when the
// operator removes a target from the registry.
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
		return fmt.Errorf("cmstore: invalid target %q: %w", target, err)
	}
	return nil
}

// atomicWrite is the same write-tmp-then-rename pattern used in
// targets.Registry.Save — keeps the on-disk file consistent under
// crash/concurrent-reader scenarios.
func atomicWrite(path string, body []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, mode); err != nil {
		return fmt.Errorf("cmstore: write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("cmstore: rename %s: %w", path, err)
	}
	return nil
}
