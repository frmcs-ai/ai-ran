// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"github.com/mmt/mmt-studio-gnb/ocu/internal/cho"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

// choXnAPAdapter bridges cho.XnAPDispatcher → xnap.PeerManager.
// Phase-22 wiring: cho.Manager needs a per-name peer lookup; the
// PeerManager already provides PeerByName.
type choXnAPAdapter struct{ xnpm *xnap.PeerManager }

func (a *choXnAPAdapter) PeerByName(name string) cho.HandoverPeer {
	if a == nil || a.xnpm == nil {
		return nil
	}
	p := a.xnpm.PeerByName(name)
	if p == nil {
		return nil
	}
	return p
}
