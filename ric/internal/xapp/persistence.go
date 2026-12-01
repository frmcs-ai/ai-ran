// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xapp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/mmt/mmt-studio-gnb/ric/internal/e2ap"
)

// PersistenceConfig — file-backed Hub state.
type PersistenceConfig struct {
	Enable bool   `yaml:"enable"`
	Path   string `yaml:"path"`
}

// Validate requires the complete state-file identity when persistence is
// enabled; no directory or filename is invented by the implementation.
func (c PersistenceConfig) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.Path == "" {
		return errors.New("xapp/persistence: path required when enabled")
	}
	return nil
}

// PersistedXApp is the on-disk shape of a registered xApp.
type PersistedXApp struct {
	ID          XAppID       `json:"id"`
	Name        string       `json:"name"`
	RequestorID uint16       `json:"requestor_id"`
	FnIDs       []uint16     `json:"fn_ids"`
	Subs        []e2ap.SubID `json:"subs"`
}

// Persistence is a small file-store. It serializes Hub state to a
// configured JSON file; the Hub calls Save on every state change
// and Load at startup. Crash-safety: write to temp file + atomic
// rename.
type Persistence struct {
	cfg PersistenceConfig
	mu  sync.Mutex
}

// NewPersistence returns a configured Persistence; nil error when
// disabled (Save/Load become no-ops).
func NewPersistence(cfg PersistenceConfig) (*Persistence, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if !cfg.Enable {
		return &Persistence{cfg: cfg}, nil
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Path), 0o755); err != nil {
		return nil, err
	}
	return &Persistence{cfg: cfg}, nil
}

// Save commits the current xApp set to disk.
func (p *Persistence) Save(xapps []PersistedXApp) error {
	if !p.cfg.Enable {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	dst := p.cfg.Path
	tmp := dst + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(xapps); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// Load returns the persisted set, or empty/nil when disabled or
// not yet written.
func (p *Persistence) Load() ([]PersistedXApp, error) {
	if !p.cfg.Enable {
		return nil, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	src := p.cfg.Path
	b, err := os.ReadFile(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []PersistedXApp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}
