// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// PersistedRApp is the on-disk shape of one registered rApp.
type PersistedRApp struct {
	ID       RAppID   `json:"id"`
	Name     string   `json:"name"`
	Services []string `json:"services"`
}

// statePersist serializes the Hub registry to a JSON file.
type statePersist struct {
	path string
	mu   sync.Mutex
}

func newStatePersist(path string) *statePersist {
	if path == "" {
		return nil
	}
	return &statePersist{path: path}
}

func (s *statePersist) save(rapps []PersistedRApp) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rapps, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *statePersist) load() ([]PersistedRApp, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []PersistedRApp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}
