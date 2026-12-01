// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/oam"
)

// f1UEsAdapter projects f1ap.Manager.UEsSnapshot into the
// dashboard's oam.UERow shape. UeState.String() emits the
// short labels (IDLE / SETUP_SENT / CONFIGURED / ...) directly.
type f1UEsAdapter struct{ m *f1ap.Manager }

func (a f1UEsAdapter) UEsSnapshot() []oam.UERow {
	if a.m == nil {
		return nil
	}
	raw := a.m.UEsSnapshot()
	out := make([]oam.UERow, 0, len(raw))
	for _, u := range raw {
		out = append(out, oam.UERow{
			CUUE:  uint32(u.CUUE),
			DUUE:  uint32(u.DUUE),
			Assoc: uint64(u.Assoc),
			State: u.State.String(),
		})
	}
	return out
}

// e1BearersAdapter projects e1ap.Manager.BearersSnapshot into the
// dashboard's oam.BearerRow shape.
type e1BearersAdapter struct{ m *e1ap.Manager }

func (a e1BearersAdapter) BearersSnapshot() []oam.BearerRow {
	if a.m == nil {
		return nil
	}
	raw := a.m.BearersSnapshot()
	out := make([]oam.BearerRow, 0, len(raw))
	for _, b := range raw {
		out = append(out, oam.BearerRow{
			CUCPUEID: uint32(b.CUCPUEID),
			CUUPUEID: uint32(b.CUUPUEID),
			State:    b.State.String(),
		})
	}
	return out
}
