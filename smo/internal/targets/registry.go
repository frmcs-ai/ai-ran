// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package targets is the SMO's runtime registry of O1-managed functions.
// Desired identity, relationships, endpoints, and persistence are owned by
// the versioned topology document. This registry contains only the live
// projection used by the O1 manager and dashboard status cache.
//
// The dashboard reads this projection when rendering inventory and
// connection status. Topology reconciliation owns membership and endpoint
// changes; the O1 connection loop owns the live status fields.
//
// The registry is concurrent-safe.
package targets

import (
	"sort"
	"sync"
	"time"
)

// Role identifies the kind of managed function for UI grouping. The
// O1 layer doesn't enforce it — it's there so operators can filter.
type Role string

const (
	RoleODU   Role = "o-du"
	RoleOCUCP Role = "o-cu-cp"
	RoleOCUUP Role = "o-cu-up"
	RoleRIC   Role = "near-rt-ric"
	RoleORU   Role = "o-ru"
	RoleOther Role = "other"
)

// Target stores one topology-derived runtime endpoint plus its live status.
type Target struct {
	Name          string   `json:"name"`
	Role          Role     `json:"role"`
	Scope         string   `json:"scope"`
	GNBIDs        []string `json:"gnb_ids"`
	Addr          string   `json:"addr"` // "host:port"
	User          string   `json:"user"`
	AuthMode      string   `json:"auth_mode"`
	CredentialRef string   `json:"credential_ref"`
	HostKey       string   `json:"host_key"` // pinned OpenSSH public key

	SnapshotURL        string `json:"snapshot_url"`
	EffectiveConfigURL string `json:"effective_config_url"`
	OperatorURL        string `json:"operator_url"`
	BearerTokenFile    string `json:"bearer_token_file"`

	// Live status is process-local and updated by the O1 connection loop.
	Connected  bool      `json:"connected"`
	Caps       []string  `json:"caps,omitempty"`
	LastSeenAt time.Time `json:"last_seen_at,omitempty"`
	LastError  string    `json:"last_error,omitempty"`
}

// Registry is a concurrent-safe, process-local projection of topology.
type Registry struct {
	mu     sync.RWMutex
	byName map[string]*Target
}

// New constructs an empty runtime registry. The topology reconciler hydrates
// it explicitly; this package has no independent persistence path.
func New() *Registry {
	return &Registry{byName: make(map[string]*Target)}
}

// snapshot returns the targets as a slice sorted by name. Caller
// must hold r.mu.RLock at minimum.
func (r *Registry) snapshot() []Target {
	out := make([]Target, 0, len(r.byName))
	for _, t := range r.byName {
		out = append(out, cloneTarget(*t))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// List returns detached copies of every topology-projected target.
func (r *Registry) List() []Target {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.snapshot()
}

// Get looks up a target by name and returns a detached copy.
func (r *Registry) Get(name string) (Target, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if t, ok := r.byName[name]; ok {
		return cloneTarget(*t), true
	}
	return Target{}, false
}

// Upsert creates or replaces a runtime projection. Topology reconciliation is
// the sole membership caller; this method is not an independent desired-state
// mutation surface. It returns whether the entry existed before.
func (r *Registry) Upsert(t Target) bool {
	if t.Name == "" {
		return false
	}
	r.mu.Lock()
	_, existed := r.byName[t.Name]
	cp := cloneTarget(t)
	r.byName[t.Name] = &cp
	r.mu.Unlock()
	return existed
}

// Remove drops a runtime projection during topology reconciliation. Returns
// whether it existed.
func (r *Registry) Remove(name string) bool {
	r.mu.Lock()
	_, ok := r.byName[name]
	delete(r.byName, name)
	r.mu.Unlock()
	return ok
}

// MarkConnected updates the live status. Persisted opportunistically.
func (r *Registry) MarkConnected(name string, caps []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.byName[name]; ok {
		t.Connected = true
		t.LastSeenAt = time.Now()
		t.LastError = ""
		if caps != nil {
			t.Caps = append([]string(nil), caps...)
		}
	}
}

// MarkDisconnected updates the live status with a cause.
func (r *Registry) MarkDisconnected(name, cause string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.byName[name]; ok {
		t.Connected = false
		t.LastError = cause
	}
}

func cloneTarget(t Target) Target {
	t.GNBIDs = append([]string(nil), t.GNBIDs...)
	t.Caps = append([]string(nil), t.Caps...)
	return t
}
