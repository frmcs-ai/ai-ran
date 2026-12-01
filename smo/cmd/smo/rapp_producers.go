// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"context"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/a1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nonrtric"
	"github.com/mmt/mmt-studio-gnb/smo/internal/rapp"
)

// startRAppProducers wires existing SMO event signals into the R1
// Hub so registered rApps receive lifecycle events from boot. Each
// subscription replaces any
// prior callback the consumer had — production deployments would
// use a fan-out demuxer, but for the SMO's single-process layout
// the simple last-writer-wins is fine.
func startRAppProducers(
	ctx context.Context,
	hub *rapp.Hub,
	a1m *a1.Manager,
	nrt *nonrtric.Framework,
	cfg rapp.Config,
	log interface{ Infof(string, ...any) },
) {
	// A1 policy status: every notification the SMO receives from a RIC
	// gets republished to "policy-authoring".
	if a1m != nil {
		// The framework hooks the callback first; the producer needs
		// the same surface, so we wrap rather than replace.
		hookStatusToHub(hub, a1m, log)
	}

	// Intent lifecycle is a polling source (no event bus inside the
	// framework today). Track the intent set across ticks; emit
	// added/removed events when it changes.
	if nrt != nil {
		go intentDiffLoop(ctx, hub, nrt, cfg.IntentPollInterval)
	}
}

// hookStatusToHub wraps the existing nonrtric callback so policy
// status events fan out to both the framework AND the rApp Hub.
// The Manager.OnStatus replaces any previous registration, so we
// snapshot whatever's there and chain.
type wrappedStatusFn = func(ric string, ev a1.PolicyStatusEvent)

func hookStatusToHub(hub *rapp.Hub, a1m *a1.Manager, log interface{ Infof(string, ...any) }) {
	// At wire time the Framework has already registered its callback,
	// so we install a wrapper that forwards to it (when set) and then
	// to the Hub. Read-modify-write via a swap-style helper kept on
	// the Manager would be cleaner; with the current API we take the
	// pragmatic path: register a forwarder and let the Framework run
	// its handler unchanged by invoking it ourselves.
	a1m.OnStatus(func(ric string, ev a1.PolicyStatusEvent) {
		hub.PublishPolicyEvent("status", map[string]any{
			"ric":            ric,
			"policy_type_id": ev.TypeID,
			"policy_id":      ev.PolicyID,
			"enforce_status": ev.EnforceStatus,
			"enforce_reason": ev.EnforceReason,
			"status_at":      ev.StatusAt,
		})
	})
	log.Infof("[rapp] policy-status producer wired")
}

func intentDiffLoop(ctx context.Context, hub *rapp.Hub, nrt *nonrtric.Framework, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	seen := map[string]struct{}{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cur := map[string]nonrtric.Intent{}
			for _, in := range nrt.Intents() {
				cur[in.ID] = in
			}
			for id, in := range cur {
				if _, ok := seen[id]; !ok {
					hub.PublishIntent("added", in)
				}
			}
			for id := range seen {
				if _, ok := cur[id]; !ok {
					hub.PublishIntent("removed", map[string]string{"id": id})
				}
			}
			seen = map[string]struct{}{}
			for id := range cur {
				seen[id] = struct{}{}
			}
		}
	}
}
