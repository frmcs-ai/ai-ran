// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nonrtric

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// StateFile — file-backed persistence for the intents.
type StateFile struct {
	path string
	mu   sync.Mutex
}

// NewStateFile returns a configured store.
func NewStateFile(path string) *StateFile { return &StateFile{path: path} }

type persisted struct {
	Intents map[string]Intent `json:"intents"`
}

// Save commits the framework's current intents.
func (s *StateFile) Save(f *Framework) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f.mu.RLock()
	state := persisted{Intents: copyMap(f.intents)}
	f.mu.RUnlock()
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Load returns the persisted state, or empty defaults.
func (s *StateFile) Load() (persisted, error) {
	if s == nil {
		return persisted{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return persisted{}, nil
		}
		return persisted{}, err
	}
	var p persisted
	if err := json.Unmarshal(b, &p); err != nil {
		return persisted{}, err
	}
	return p, nil
}

func (f *Framework) loadState() {
	state, err := f.store.Load()
	if err != nil {
		f.log.Warnf("[nonrtric] load state: %v", err)
		return
	}
	f.mu.Lock()
	for id, in := range state.Intents {
		if in.PolicyType == "" {
			// An intent written by a version that keyed policy types by
			// integer carries no A1TD identifier and cannot be realised.
			f.log.Warnf("[nonrtric] state: intent %s has no policy type identifier and is dropped", id)
			continue
		}
		f.intents[id] = in
	}
	f.mu.Unlock()
}

func (f *Framework) saveStateAsync() {
	if f.store == nil {
		return
	}
	go func() {
		if err := f.store.Save(f); err != nil {
			f.log.Warnf("[nonrtric] save state: %v", err)
		}
	}()
}

func copyMap[K comparable, V any](m map[K]V) map[K]V {
	out := make(map[K]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
