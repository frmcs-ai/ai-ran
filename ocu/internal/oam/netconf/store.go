// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// File-backed persistence for the O-CU NETCONF datastore. Mirrors
// odu/internal/oam/netconf/store.go in shape; see that file for the
// design notes. The running tier is serialized as IETF-JSON (RFC
// 7951) on every Commit() and reloaded on boot when SetStorePath
// points at an existing file.

package netconf

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/openconfig/ygot/ygot"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

// SetStorePath enables disk persistence. When `p` exists it replaces
// the seeded tiers; otherwise the next Commit() creates the file.
func (d *Datastore) SetStorePath(p string) error {
	d.mu.Lock()
	d.storePath = p
	d.mu.Unlock()
	return d.loadFromDisk()
}

// StorePath returns the currently configured persistence path.
func (d *Datastore) StorePath() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.storePath
}

func (d *Datastore) loadFromDisk() error {
	d.mu.RLock()
	p := d.storePath
	d.mu.RUnlock()
	if p == "" {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("netconf: read %s: %w", p, err)
	}
	dev := &o1nrm.Device{}
	if err := o1nrm.Unmarshal(b, dev); err != nil {
		return fmt.Errorf("netconf: parse %s: %w", p, err)
	}
	// RFC 7950 §7.6.1: materialise schema defaults for any leaf the
	// persisted config left absent. Without this, leaves that became
	// defaults in a newer schema stay nil after a load until the next
	// commit — mirrors the edit-config path.
	populateDefaults(dev)
	if err := dev.Validate(); err != nil {
		return fmt.Errorf("netconf: validate %s: %w", p, err)
	}
	d.mu.Lock()
	d.running = dev
	cp := *dev
	d.candidate = &cp
	d.mu.Unlock()
	return nil
}

func (d *Datastore) saveToDisk() error {
	d.mu.RLock()
	p := d.storePath
	dev := d.running
	d.mu.RUnlock()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("netconf: mkdir %s: %w", p, err)
	}
	s, err := ygot.EmitJSON(dev, &ygot.EmitJSONConfig{
		Format:        ygot.RFC7951,
		Indent:        "  ",
		RFC7951Config: &ygot.RFC7951JSONConfig{AppendModuleName: true},
	})
	if err != nil {
		return fmt.Errorf("netconf: emit %s: %w", p, err)
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(s), 0o600); err != nil {
		return fmt.Errorf("netconf: write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, p); err != nil {
		return fmt.Errorf("netconf: rename %s: %w", p, err)
	}
	return nil
}
