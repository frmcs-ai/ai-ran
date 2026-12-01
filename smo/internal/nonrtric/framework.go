// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nonrtric

import (
	"context"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/a1"
)

// Config — Non-RT RIC framework config.
type Config struct {
	Enable                     bool          `yaml:"enable"`
	IntentReconcileEvery       time.Duration `yaml:"intent_reconcile_every"`
	StatusGCInterval           time.Duration `yaml:"status_gc_interval"`
	StatusRetention            time.Duration `yaml:"status_retention"`
	ClosedLoopFailureThreshold int           `yaml:"closed_loop_failure_threshold"`
	// StateFile persists the intents across restarts. Empty = no
	// persistence.
	StateFile string `yaml:"state_file"`
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Framework hosts the Non-RT RIC's long-loop policy control: operator
// intents realised as A1 policies on every Near-RT RIC through the A1-P
// Consumer (smo/internal/a1), and the closed loop over the policy status
// the producers report.
type Framework struct {
	cfg Config
	log Logger
	a1  *a1.Manager

	mu      sync.RWMutex
	intents map[string]Intent // keyed by intent ID

	pushMu  sync.RWMutex
	pushErr map[string]string // ric|type|policy -> last PUT error

	loop  *loopState
	store *StateFile

	stopOnce sync.Once
	stopCh   chan struct{}
}

// New constructs an unstarted Framework on the A1 manager.
func New(cfg Config, a1m *a1.Manager, log Logger) *Framework {
	f := &Framework{
		cfg:     cfg,
		log:     log,
		a1:      a1m,
		intents: make(map[string]Intent),
		pushErr: make(map[string]string),
		loop:    newLoopState(),
		stopCh:  make(chan struct{}),
	}
	if cfg.StateFile != "" {
		f.store = NewStateFile(cfg.StateFile)
		f.loadState()
	}
	return f
}

// Start subscribes the framework to the policy status notifications the
// A1-P Producers send and spins the reconcile loop.
func (f *Framework) Start(ctx context.Context) error {
	if !f.cfg.Enable {
		f.log.Infof("[nonrtric] disabled")
		return nil
	}
	if f.a1 != nil {
		f.a1.OnStatus(func(ric string, ev a1.PolicyStatusEvent) {
			f.onPolicyStatus(ric, ev)
			f.onPolicyStatusClosedLoop(ctx, ric, ev)
		})
	}
	f.startStatusGarbage(ctx)
	go f.runIntentReconcile(ctx)
	return nil
}

// Stop signals the reconcile loop to wind down.
func (f *Framework) Stop() {
	f.stopOnce.Do(func() {
		close(f.stopCh)
	})
}

func (f *Framework) onPolicyStatus(ricURL string, ev a1.PolicyStatusEvent) {
	if ev.EnforceReason != "" {
		f.log.Infof("[nonrtric] policy %s/%s on %s: %s (%s)", ev.TypeID, ev.PolicyID, ricURL, ev.EnforceStatus, ev.EnforceReason)
		return
	}
	f.log.Infof("[nonrtric] policy %s/%s on %s: %s", ev.TypeID, ev.PolicyID, ricURL, ev.EnforceStatus)
}
