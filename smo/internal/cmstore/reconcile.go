// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cmstore

import (
	"context"
	"sync"
	"time"
)

// Fetcher abstracts the bit of o1.Client the reconciler needs. The
// production binding is `o1.Manager.Client(name).GetConfig(ctx,
// "running", "")`; tests pass a fake.
type Fetcher interface {
	FetchCM(ctx context.Context, target string) (xml string, err error)
}

// Lister gives the reconciler the current topology-projected runtime targets.
// It wraps targets.Registry to keep the dependency narrow.
type Lister interface {
	TargetNames() []string
}

// Logger is the shared minimal contract used across SMO packages.
type Logger interface {
	Debugf(format string, args ...any)
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Reconciler periodically fans out get-config across every target
// and writes the response into the Store. It writes meta even when
// the fetch fails so the dashboard can surface "last error".
type Reconciler struct {
	store          *Store
	fetcher        Fetcher
	requestTimeout time.Duration
	lister         Lister
	log            Logger

	interval time.Duration

	stopOnce sync.Once
	stop     chan struct{}
}

// NewReconciler wires local deployment policy without fallback values.
func NewReconciler(s *Store, f Fetcher, l Lister, log Logger, interval, requestTimeout time.Duration) *Reconciler {
	return &Reconciler{
		store:          s,
		fetcher:        f,
		lister:         l,
		log:            log,
		interval:       interval,
		requestTimeout: requestTimeout,
		stop:           make(chan struct{}),
	}
}

// Start runs the reconcile loop in a goroutine. Returns immediately;
// teardown via Stop or ctx cancel.
func (r *Reconciler) Start(ctx context.Context) {
	r.log.Infof("[cmstore] reconciler starting interval=%s request_timeout=%s store=%s",
		r.interval, r.requestTimeout, r.store.Dir())
	go r.loop(ctx)
}

// Stop signals the reconcile loop to exit. Idempotent.
func (r *Reconciler) Stop() {
	r.stopOnce.Do(func() {
		close(r.stop)
		r.log.Infof("[cmstore] reconciler stop requested")
	})
}

func (r *Reconciler) loop(ctx context.Context) {
	// Initial tick: pull immediately so the dashboard isn't empty
	// for the first `interval`.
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

// Tick performs one fan-out across every target. Exposed so tests
// and the dashboard's "Refresh now" button can drive it directly.
func (r *Reconciler) Tick(ctx context.Context) {
	started := time.Now()
	names := r.lister.TargetNames()
	if len(names) == 0 {
		r.log.Debugf("[cmstore] reconcile complete targets=0 elapsed=%s", time.Since(started))
		return
	}
	r.log.Debugf("[cmstore] reconcile starting targets=%d request_timeout=%s", len(names), r.requestTimeout)
	var wg sync.WaitGroup
	for _, name := range names {
		name := name
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.one(ctx, name)
		}()
	}
	wg.Wait()
	r.log.Debugf("[cmstore] reconcile complete targets=%d elapsed=%s", len(names), time.Since(started))
}

func (r *Reconciler) one(ctx context.Context, name string) {
	started := time.Now()
	sub, cancel := context.WithTimeout(ctx, r.requestTimeout)
	defer cancel()
	body, err := r.fetcher.FetchCM(sub, name)
	now := time.Now()
	if err != nil {
		// Preserve the prior body when the fetch fails so the page
		// still has something useful to render — only update the
		// error timestamp.
		preserved := false
		if prev, ok := r.store.Get(name); ok {
			body = prev.Body
			preserved = true
		}
		meta, perr := r.store.Put(name, body, now, err.Error())
		if perr != nil {
			r.log.Errorf("[cmstore] snapshot failure not persisted target=%s fetch_elapsed=%s fetch_error=%v persist_error=%v",
				name, time.Since(started), err, perr)
			return
		}
		r.log.Warnf("[cmstore] get-config failed target=%s elapsed=%s timeout=%s prior_snapshot_preserved=%t preserved_bytes=%d sha256=%s error=%v",
			name, time.Since(started), r.requestTimeout, preserved, meta.Size, shortDigest(meta.SHA256), err)
		return
	}
	meta, perr := r.store.Put(name, body, now, "")
	if perr != nil {
		r.log.Errorf("[cmstore] snapshot persist failed target=%s fetched_bytes=%d elapsed=%s error=%v",
			name, len(body), time.Since(started), perr)
		return
	}
	r.log.Debugf("[cmstore] snapshot refreshed target=%s fetched_at=%s bytes=%d sha256=%s elapsed=%s",
		name, meta.FetchedAt.UTC().Format(time.RFC3339Nano), meta.Size, shortDigest(meta.SHA256), time.Since(started))
}

func shortDigest(value string) string {
	if len(value) <= 12 {
		return value
	}
	return value[:12]
}
