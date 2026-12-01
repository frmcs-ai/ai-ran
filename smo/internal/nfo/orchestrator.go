// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nfo

import (
	"context"
	"errors"
	"sync"
	"time"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o2"
)

// Config — NFO config.
type Config struct {
	Enable          bool          `yaml:"enable"`
	ReconcileEvery  time.Duration `yaml:"reconcile_every"`
	RetryInitial    time.Duration `yaml:"retry_initial"`
	RetryMax        time.Duration `yaml:"retry_max"`
	RetryMultiplier uint          `yaml:"retry_multiplier"`
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Orchestrator runs the desired-vs-observed reconciliation loop and drives
// the deployment managers' O2dms (ETSI GS NFV-SOL 003 vnflcm) to bring
// the VNF instances in line with desired. O1 onboarding is not an NFO
// side effect; canonical topology is the only managed-endpoint authority.
type Orchestrator struct {
	cfg Config
	log Logger

	o2 *o2.Manager

	mu       sync.RWMutex
	desired  map[string]Desired            // keyed by VNF instance name
	observed map[string]vnflcm.VnfInstance // keyed by VNF instance id
	retry    *retryState                   // per-Desired backoff

	stopOnce sync.Once
	stopCh   chan struct{}
}

// Desired — the SMO's intent for one NF Deployment: a VNF instance named
// Name, based on VnfdID, instantiated by DeploymentManagerID with the
// deployment flavour of the catalog package.
type Desired struct {
	Name                string `json:"name"`
	DeploymentManagerID string `json:"deployment_manager_id"`
	VnfdID              string `json:"vnfd_id"`
	Role                string `json:"role,omitempty"` // expected NF role (O-DU, O-CU-CP, ...)
}

// New constructs an unstarted Orchestrator.
func New(cfg Config, o2m *o2.Manager, log Logger) *Orchestrator {
	return &Orchestrator{
		cfg:      cfg,
		log:      log,
		o2:       o2m,
		desired:  make(map[string]Desired),
		observed: make(map[string]vnflcm.VnfInstance),
		retry:    newRetryState(cfg.RetryInitial, cfg.RetryMax, cfg.RetryMultiplier),
		stopCh:   make(chan struct{}),
	}
}

// Start spins the reconcile loop.
func (o *Orchestrator) Start(ctx context.Context) error {
	if !o.cfg.Enable {
		o.log.Infof("[nfo] disabled")
		return nil
	}
	go o.runReconcile(ctx)
	return nil
}

// Stop signals the loop to wind down.
func (o *Orchestrator) Stop() {
	o.stopOnce.Do(func() {
		close(o.stopCh)
	})
}

// PutDesired registers (or replaces) one Desired entry. The next
// reconcile tick will drive convergence.
func (o *Orchestrator) PutDesired(d Desired) {
	o.mu.Lock()
	o.desired[d.Name] = d
	o.mu.Unlock()
	o.log.Infof("[nfo] desired registered name=%s role=%s", d.Name, d.Role)
}

// DeleteDesired removes one entry (and queues a termination next tick).
func (o *Orchestrator) DeleteDesired(name string) {
	o.mu.Lock()
	delete(o.desired, name)
	o.mu.Unlock()
}

// DesiredList returns a snapshot of the current desired set so the
// dashboard can render desired vs observed side-by-side.
func (o *Orchestrator) DesiredList() []Desired {
	o.mu.RLock()
	defer o.mu.RUnlock()
	out := make([]Desired, 0, len(o.desired))
	for _, d := range o.desired {
		out = append(out, d)
	}
	return out
}

// Snapshot returns the observed VNF instances.
func (o *Orchestrator) Snapshot() []vnflcm.VnfInstance {
	o.mu.RLock()
	defer o.mu.RUnlock()
	out := make([]vnflcm.VnfInstance, 0, len(o.observed))
	for _, d := range o.observed {
		out = append(out, d)
	}
	return out
}

func (o *Orchestrator) runReconcile(ctx context.Context) {
	t := time.NewTicker(o.cfg.ReconcileEvery)
	defer t.Stop()
	o.reconcileOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-o.stopCh:
			return
		case <-t.C:
			o.reconcileOnce(ctx)
		}
	}
}

// nameOf is the VNF instance name the SMO gave an instance.
func nameOf(instance vnflcm.VnfInstance) string {
	if instance.VnfInstanceName == nil {
		return ""
	}
	return *instance.VnfInstanceName
}

// reconcileOnce — desired-vs-observed on every deployment manager of the
// inventory:
//
//   - refresh observed via GET /vnf_instances
//   - for every Desired without an observed match: create and instantiate
//   - for every observed without a Desired match: terminate, then delete
//     once NOT_INSTANTIATED
func (o *Orchestrator) reconcileOnce(ctx context.Context) {
	if o.o2 == nil || !o.o2.Enabled() {
		return
	}
	managers, err := o.o2.Inventory().DeploymentManagers(ctx)
	if err != nil {
		o.log.Warnf("[nfo] deployment managers: %v", err)
		return
	}
	o.mu.RLock()
	desired := make(map[string]Desired, len(o.desired))
	for k, v := range o.desired {
		desired[k] = v
	}
	o.mu.RUnlock()
	byID := map[string]vnflcm.VnfInstance{}
	byName := map[string]vnflcm.VnfInstance{}
	seenByDM := map[string]map[string]bool{}
	for _, dm := range managers {
		dms, err := o.o2.DMS(ctx, dm.DeploymentManagerId)
		if err != nil {
			o.log.Warnf("[nfo] %s: %v", dm.DeploymentManagerId, err)
			continue
		}
		instances, err := dms.VnfInstances(ctx, "")
		if err != nil {
			o.log.Warnf("[nfo] %s list vnf_instances: %v", dm.DeploymentManagerId, err)
			continue
		}
		seenByDM[dm.DeploymentManagerId] = map[string]bool{}
		for _, instance := range instances {
			byID[instance.Id] = instance
			if name := nameOf(instance); name != "" {
				byName[name] = instance
				seenByDM[dm.DeploymentManagerId][name] = true
			}
			// 3) terminate stale instances: observed without desired.
			if _, want := desired[nameOf(instance)]; want {
				continue
			}
			o.retire(ctx, dms, instance)
		}
	}
	o.mu.Lock()
	o.observed = byID
	o.mu.Unlock()

	// 2) create missing deployments — apply per-Desired backoff so
	//    repeated O-Cloud rejections don't spam.
	for name, d := range desired {
		if _, ok := byName[name]; ok {
			o.retry.noteSuccess(name)
			continue
		}
		if !o.retry.eligible(name) {
			continue
		}
		if err := validateDesired(d); err != nil {
			o.log.Warnf("[nfo] validate %s: %v", name, err)
			o.retry.noteFailure(name, err)
			continue
		}
		if _, known := seenByDM[d.DeploymentManagerID]; !known {
			err := errors.New("deployment manager " + d.DeploymentManagerID + " is not in the O-Cloud inventory or was unreachable")
			o.log.Warnf("[nfo] create %s: %v", name, err)
			o.retry.noteFailure(name, err)
			continue
		}
		if err := o.deploy(ctx, d); err != nil {
			o.log.Warnf("[nfo] create %s: %v", name, err)
			o.retry.noteFailure(name, err)
		} else {
			o.retry.noteSuccess(name)
		}
	}
}

// deploy creates the VNF instance and requests its instantiation; the
// operation occurrence completes asynchronously and the next tick
// observes it.
func (o *Orchestrator) deploy(ctx context.Context, d Desired) error {
	pkg, err := o.o2.Catalog().Package(d.VnfdID)
	if err != nil {
		return err
	}
	dms, err := o.o2.DMS(ctx, d.DeploymentManagerID)
	if err != nil {
		return err
	}
	name := d.Name
	instance, err := dms.CreateVnfInstance(ctx, vnflcm.CreateVnfRequest{VnfdId: d.VnfdID, VnfInstanceName: &name})
	if err != nil {
		return err
	}
	opID, err := dms.Instantiate(ctx, instance.Id, vnflcm.InstantiateVnfRequest{FlavourId: pkg.FlavourID})
	if err != nil {
		return err
	}
	o.log.Infof("[nfo] %s: created VNF instance %s, instantiate operation %s", d.Name, instance.Id, opID)
	return nil
}

// retire terminates an INSTANTIATED instance nobody desires and deletes
// a NOT_INSTANTIATED one; an ongoing operation (409) is left to finish.
func (o *Orchestrator) retire(ctx context.Context, dms *o2.VnflcmClient, instance vnflcm.VnfInstance) {
	switch instance.InstantiationState {
	case vnflcm.INSTANTIATED:
		if _, err := dms.Terminate(ctx, instance.Id, vnflcm.TerminateVnfRequest{TerminationType: vnflcm.FORCEFUL}); err != nil {
			o.log.Warnf("[nfo] terminate %s: %v", instance.Id, err)
		}
	case vnflcm.NOTINSTANTIATED:
		if err := dms.DeleteVnfInstance(ctx, instance.Id); err != nil {
			o.log.Warnf("[nfo] delete %s: %v", instance.Id, err)
		}
	}
}
