// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package targets

import (
	"context"

	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
)

// O1Bridge is the narrow surface the registry uses to drive the o1
// manager. Production wires it to *o1.Manager; tests pass a fake.
type O1Bridge interface {
	AddTarget(ctx context.Context, t o1.Target)
	RemoveTarget(name string)
}

// UpsertAndDial installs one topology-runtime projection and asks the O1
// manager to dial it. topologyruntime.Controller is the production caller.
// The dial happens on a background goroutine inside o1.Manager.
func (r *Registry) UpsertAndDial(ctx context.Context, br O1Bridge, t Target) bool {
	existed := r.Upsert(t)
	if br != nil {
		// AddTarget tears down the previous client (if any) and dials
		// fresh — exactly what we want on edit.
		br.AddTarget(ctx, toO1Target(t))
	}
	return existed
}

// RemoveAndDisconnect drops a superseded topology-runtime projection and tears
// down its O1 client. topologyruntime.Controller is the production caller.
func (r *Registry) RemoveAndDisconnect(br O1Bridge, name string) bool {
	if br != nil {
		br.RemoveTarget(name)
	}
	return r.Remove(name)
}

func toO1Target(t Target) o1.Target {
	return o1.Target{
		Name:          t.Name,
		Addr:          t.Addr,
		User:          t.User,
		AuthMode:      t.AuthMode,
		CredentialRef: t.CredentialRef,
		HostKey:       t.HostKey,
	}
}
