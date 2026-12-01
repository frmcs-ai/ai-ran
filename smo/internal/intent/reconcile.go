// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package intent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// Applier abstracts the bit of o1.Client the reconciler needs.
// Production binding: o1.Manager.Client(name).EditCommit(ctx, payload).
type Applier interface {
	// EditCommit renders the given RFC 7951 payload as NETCONF XML,
	// pushes it as an <edit-config> against the device's candidate
	// datastore and then commits. Returns the error from NETCONF (or
	// transport).
	EditCommit(ctx context.Context, target, payload string) error
}

// Lister gives the reconciler the current topology-projected runtime targets.
type Lister interface {
	TargetNames() []string
}

// Logger is the shared minimal contract used across SMO packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Reconciler periodically diffs each target's persisted intent
// against the last successfully-applied hash and pushes the new
// payload when they don't match. Idempotent: a re-tick after a
// successful push is a no-op until the operator edits the intent
// again.
type Reconciler struct {
	store          *Store
	requestTimeout time.Duration
	applier        Applier
	lister         Lister
	log            Logger

	interval time.Duration

	stopOnce sync.Once
	stop     chan struct{}
}

// NewReconciler wires local deployment policy without fallback values.
func NewReconciler(s *Store, a Applier, l Lister, log Logger, interval, requestTimeout time.Duration) *Reconciler {
	return &Reconciler{
		store:          s,
		applier:        a,
		lister:         l,
		log:            log,
		interval:       interval,
		requestTimeout: requestTimeout,
		stop:           make(chan struct{}),
	}
}

// Start runs the reconcile loop in a goroutine.
func (r *Reconciler) Start(ctx context.Context) {
	go r.loop(ctx)
}

// Stop signals the reconcile loop to exit. Idempotent.
func (r *Reconciler) Stop() {
	r.stopOnce.Do(func() { close(r.stop) })
}

func (r *Reconciler) loop(ctx context.Context) {
	r.Tick(ctx)
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.stop:
			return
		case <-t.C:
			r.Tick(ctx)
		}
	}
}

// Tick walks every target and pushes the intent when its hash
// differs from the last-applied hash. Exposed so the dashboard's
// "Apply now" button can drive a single target without rate-limiting.
func (r *Reconciler) Tick(ctx context.Context) {
	for _, name := range r.lister.TargetNames() {
		r.one(ctx, name)
	}
}

// ApplyOne pushes the persisted intent for `target` once and updates
// the metadata. Bypasses the "no drift" short-circuit so the operator
// can force a re-push even when hashes match.
func (r *Reconciler) ApplyOne(ctx context.Context, target string) error {
	if err := validateTarget(target); err != nil {
		return err
	}
	intent, ok := r.store.Get(target)
	if !ok {
		return nil
	}
	return r.push(ctx, target, intent.Body)
}

func (r *Reconciler) one(ctx context.Context, name string) {
	intent, ok := r.store.Get(name)
	if !ok {
		return // no intent set for this target — nothing to do
	}
	if intent.SHA256 == intent.AppliedSHA256 && intent.LastApplyOK {
		return // no drift — skip
	}
	if err := r.push(ctx, name, intent.Body); err != nil {
		r.log.Warnf("[intent] %s push failed: %v", name, err)
	}
}

func (r *Reconciler) push(ctx context.Context, target, body string) error {
	sub, cancel := context.WithTimeout(ctx, r.requestTimeout)
	defer cancel()
	now := time.Now()
	if err := r.applier.EditCommit(sub, target, body); err != nil {
		if mErr := r.store.MarkFailed(target, now, err.Error()); mErr != nil {
			r.log.Warnf("[intent] %s mark-failed: %v", target, mErr)
		}
		return err
	}
	sum := sha256.Sum256([]byte(body))
	if mErr := r.store.MarkApplied(target, hex.EncodeToString(sum[:]), now); mErr != nil {
		r.log.Warnf("[intent] %s mark-applied: %v", target, mErr)
	}
	r.log.Infof("[intent] %s applied", target)
	return nil
}
