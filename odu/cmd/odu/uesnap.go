// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"strings"

	"github.com/mmt/mmt-studio-gnb/odu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/odu/internal/webservice"
)

// ueAdapter wraps f1ap.Manager as a webservice.UEs source.
//
// State now comes from the per-UE FSM (see odu/internal/f1ap/uefsm.go).
// The dashboard projects UeState.String() ("IDLE", "INIT_SENT",
// "SETUP_SENT", ...) to lower-case for the existing template
// styling.
type ueAdapter struct{ m *f1ap.Manager }

// Snapshot projects every UE into the dashboard-friendly view.
func (a ueAdapter) Snapshot() []webservice.UESnapshot {
	if a.m == nil {
		return nil
	}
	raw := a.m.UEsSnapshot()
	out := make([]webservice.UESnapshot, 0, len(raw))
	for _, u := range raw {
		out = append(out, webservice.UESnapshot{
			UEID:  uint32(u.UEID),
			State: strings.ToLower(u.State.String()),
		})
	}
	return out
}
