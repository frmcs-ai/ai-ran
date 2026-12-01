// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrm

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// sliceMetricPrefix is the format used by PM gauges: "rrm.slice.<sst>.<sd>".
func sliceMetricPrefix(k SliceKey) string {
	if !k.SDPresent {
		return fmt.Sprintf("rrm.slice.%d.absent", k.SST)
	}
	return fmt.Sprintf("rrm.slice.%d.%d", k.SST, k.SD)
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Counters is the optional bridge that exports gauges to PM. Manager
// keeps RRM-owned gauges in sync with the Cell snapshot.
type Counters interface {
	Set(name string, v int64)
}

// Manager wraps the per-cell admission state and exposes it as a
// single dependency the protocol layers (F1AP, NETCONF, webservice)
// can consult.
type Manager struct {
	cfg       Config
	log       Logger
	cnt       Counters
	configErr error

	mu   sync.RWMutex
	cell *Cell

	stopOnce sync.Once
	stopCh   chan struct{}
}

// Config seeds the cell's admission budgets.
type Config struct {
	MaxUEs                 int32
	DRBBudget              int
	PRBCeiling             int
	MetricsPublishInterval time.Duration
	QoSHintEntries         int
	SlicePolicy            SliceAdmissionPolicy
}

// New constructs a Manager with a single Cell pre-configured per cfg.
// Pass `counters=nil` to skip PM gauge publishing.
// newCellWithLog builds the Cell and attaches the Manager's logger, so
// admission decisions are attributable to the same module as the rest
// of RRM's output.
func newCellWithLog(cfg Config, log Logger) (*Cell, error) {
	c := NewCell(cfg.MaxUEs, cfg.DRBBudget, cfg.PRBCeiling)
	c.configureQoSHintCapacity(cfg.QoSHintEntries)
	c.SetLogger(log)
	if err := c.Slices().ConfigurePolicy(cfg.SlicePolicy); err != nil {
		return c, err
	}
	return c, nil
}

func New(cfg Config, counters Counters, log Logger) *Manager {
	cell, configErr := newCellWithLog(cfg, log)
	return &Manager{
		cfg:       cfg,
		log:       log,
		cnt:       counters,
		cell:      cell,
		configErr: configErr,
		stopCh:    make(chan struct{}),
	}
}

// Cell returns the underlying admission Cell so callers (NETCONF
// edit-config apply, webservice dashboard) can read/Reconfigure it.
func (m *Manager) Cell() *Cell {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cell
}

// Start kicks off background gauge publishing — pulls Cell.Snapshot
// at the configured cadence and writes named gauges into the Counters sink.
func (m *Manager) Start(ctx context.Context) error {
	if m.configErr != nil {
		return fmt.Errorf("rrm: slice admission policy: %w", m.configErr)
	}
	if m.cfg.MaxUEs <= 0 || m.cfg.DRBBudget <= 0 || m.cfg.PRBCeiling <= 0 {
		return fmt.Errorf("rrm: max UEs, DRB budget, and PRB ceiling must be configured and positive")
	}
	if m.cfg.QoSHintEntries <= 0 {
		return fmt.Errorf("rrm: QoS hint entries must be configured and positive")
	}
	if m.cfg.MetricsPublishInterval <= 0 {
		return fmt.Errorf("rrm: metrics publish interval must be configured and positive")
	}
	if m.cnt == nil {
		return nil
	}
	go m.publishLoop(ctx)
	return nil
}

// Stop terminates the publishing loop.
func (m *Manager) Stop() {
	m.stopOnce.Do(func() { close(m.stopCh) })
}

func (m *Manager) publishLoop(ctx context.Context) {
	t := newTicker(m.cfg.MetricsPublishInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		case <-t.C:
			s := m.Cell().Snapshot()
			m.cnt.Set("rrm.activeUEs", int64(s.ActiveUEs))
			m.cnt.Set("rrm.drbInUse", int64(s.DRBInUse))
			m.cnt.Set("rrm.drbBudget", int64(s.DRBBudget))
			m.cnt.Set("rrm.prbEstimate", int64(s.PRBEstimate))
			m.cnt.Set("rrm.prbCeiling", int64(s.PRBCeiling))
			m.cnt.Set("rrm.prbMeasured", int64(s.PRBMeasured))
			for _, sl := range s.Slices {
				prefix := sliceMetricPrefix(sl.Slice)
				m.cnt.Set(prefix+".activeUEs", int64(sl.ActiveUEs))
				m.cnt.Set(prefix+".drbInUse", int64(sl.DRBInUse))
				m.cnt.Set(prefix+".prbEstimate", int64(sl.PRBEstimate))
			}
		}
	}
}

// gate adapts Cell.AdmitUE/ReleaseUE to the bool-returning shape the
// f1ap.AdmissionGate interface expects (avoids leaking the Verdict
// enum into the protocol layer).
type gate struct{ c *Cell }

// AdmitUE returns (admit, err). admit=true iff the verdict is accept.
//
// A rejection ALWAYS carries a non-nil error, even if the Cell did not
// supply one. The protocol layer logs this error and nothing else, so a
// nil here becomes a warning that says "rejected: <nil>" -- which is
// how a cell that was refusing every UE past its cap read as silence.
func (g gate) AdmitUE() (bool, error) {
	v, err := g.c.AdmitUE()
	if v == VerdictAccept {
		return true, err
	}
	if err == nil {
		err = fmt.Errorf("rrm: admission verdict %v without a stated cause", v)
	}
	return false, err
}

// Occupancy reports the cell as admission sees it, for the log line on
// a rejection: "cell full" is not actionable without the numbers.
func (g gate) Occupancy() (active, max int32) {
	return g.c.ActiveUEs(), g.c.MaxUEs()
}

// ReleaseUE forwards to the Cell.
func (g gate) ReleaseUE() { g.c.ReleaseUE() }

// F1APGate returns an admission gate satisfying f1ap.AdmissionGate.
func (m *Manager) F1APGate() any { return gate{c: m.Cell()} }
