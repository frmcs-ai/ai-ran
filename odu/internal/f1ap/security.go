// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"sync"
)

// SecurityContext is the per-UE AS security keys + algorithm IDs the
// CU delivers in UE Context Setup. The DU forwards this to the bridge
// so PDCP-equivalent ciphering on SRB1 / DRB1+ uses the right keys.
type SecurityContext struct {
	UEID         UEID
	CipheringAlg uint8 // 0=NEA0 1=NEA1 2=NEA2 3=NEA3 (TS 33.501)
	IntegrityAlg uint8 // 0=NIA0 1=NIA1 2=NIA2 3=NIA3
	KRRCenc      [16]byte
	KRRCint      [16]byte
	KUPenc       [16]byte
	KUPint       [16]byte
}

// SecuritySink is the bridge-side hook that receives security
// contexts (PDCP key install).
type SecuritySink interface {
	OnSecurityContext(ctx SecurityContext) error
}

// securityRegistry tracks the in-flight contexts so the F1AP layer
// can re-apply them after a reset/handover-prep cycle.
type securityRegistry struct {
	mu       sync.RWMutex
	byUEID   map[UEID]SecurityContext
	sink     SecuritySink
}

func newSecurityRegistry() *securityRegistry {
	return &securityRegistry{byUEID: make(map[UEID]SecurityContext)}
}

// SetSecuritySink wires the bridge hook.
func (m *Manager) SetSecuritySink(s SecuritySink) {
	m.mu.Lock()
	if m.security == nil {
		m.security = newSecurityRegistry()
	}
	m.security.sink = s
	m.mu.Unlock()
}

// InstallSecurityContext caches the security context for a UE and
// (best-effort) forwards it to the bridge. Called by the UE-context
// dispatch after decoding SecurityInformation from UE Context Setup.
func (m *Manager) InstallSecurityContext(ctx SecurityContext) error {
	m.mu.Lock()
	if m.security == nil {
		m.security = newSecurityRegistry()
	}
	reg := m.security
	m.mu.Unlock()
	reg.mu.Lock()
	reg.byUEID[ctx.UEID] = ctx
	sink := reg.sink
	reg.mu.Unlock()
	if sink != nil {
		return sink.OnSecurityContext(ctx)
	}
	return nil
}

// SecurityContextOf returns the cached context for a UE (or zero).
func (m *Manager) SecurityContextOf(ueID UEID) (SecurityContext, bool) {
	m.mu.Lock()
	reg := m.security
	m.mu.Unlock()
	if reg == nil {
		return SecurityContext{}, false
	}
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	c, ok := reg.byUEID[ueID]
	return c, ok
}

// DropSecurityContext removes the cached context (UE released).
func (m *Manager) DropSecurityContext(ueID UEID) {
	m.mu.Lock()
	reg := m.security
	m.mu.Unlock()
	if reg == nil {
		return
	}
	reg.mu.Lock()
	delete(reg.byUEID, ueID)
	reg.mu.Unlock()
}
