// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"errors"
	"fmt"
	"time"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	"github.com/mmt/mmt-studio-gnb/libs/o1xml"

	"github.com/mmt/mmt-studio-gnb/smo/internal/cmstore"
	"github.com/mmt/mmt-studio-gnb/smo/internal/intent"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o2"
	"github.com/mmt/mmt-studio-gnb/smo/internal/oam"
	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
)

var (
	errO1Disabled = errors.New("o1 manager not configured")
	errTargetDown = errors.New("target not connected")
)

// ───── Targets adapter ────────────────────────────────────────────

// TargetsAdapter exposes the topology-derived runtime registry read-only.
// All membership and endpoint changes flow through canonical topology.
type TargetsAdapter struct {
	Reg *targets.Registry
}

func (a TargetsAdapter) List() []targets.Target                 { return a.Reg.List() }
func (a TargetsAdapter) Get(name string) (targets.Target, bool) { return a.Reg.Get(name) }

// ───── O1 adapter ─────────────────────────────────────────────────

// O1Adapter satisfies O1Dep by reading target names from the
// registry (single source of truth) and live capabilities via the
// o1.Manager when a client is dialled. Either field may be nil; the
// inventory page degrades gracefully.
type O1Adapter struct {
	M        *o1.Manager
	Registry *targets.Registry
}

func (a O1Adapter) ListTargetNames() []string {
	if a.Registry == nil {
		return nil
	}
	tgs := a.Registry.List()
	out := make([]string, 0, len(tgs))
	for _, t := range tgs {
		out = append(out, t.Name)
	}
	return out
}

// EditCommitXML hands raw XML straight to o1.Client.EditCommit so
// RFC 6241 nc:operation attributes survive the round-trip.
func (a O1Adapter) EditCommitXML(ctx context.Context, name, xmlBody string) error {
	if a.M == nil {
		return errO1Disabled
	}
	c := a.M.Client(name)
	if c == nil {
		return errTargetDown
	}
	return c.EditCommit(ctx, xmlBody)
}

// FetchCM resolves the live o1.Client for `name` and issues a
// <get-config> with the given source/filter. Returns an error when
// the registry doesn't know the target or the client isn't dialled
// (caller's UI surfaces a friendly empty state).
func (a O1Adapter) FetchCM(ctx context.Context, name, source, filter string) (string, []string, error) {
	if a.M == nil {
		return "", nil, errO1Disabled
	}
	c := a.M.Client(name)
	if c == nil {
		return "", nil, errTargetDown
	}
	reply, err := c.GetConfig(ctx, source, filter)
	if err != nil {
		return "", c.Caps(), err
	}
	return string(reply), c.Caps(), nil
}

func (a O1Adapter) GetTarget(name string) (O1TargetView, bool) {
	if a.Registry == nil {
		return O1TargetView{}, false
	}
	t, ok := a.Registry.Get(name)
	if !ok {
		return O1TargetView{}, false
	}
	view := O1TargetView{
		Name:      t.Name,
		Addr:      t.Addr,
		Connected: t.Connected,
		Caps:      t.Caps,
	}
	// Override caps + status with live values when the o1 client is
	// dialled.
	if a.M != nil {
		if c := a.M.Client(name); c != nil {
			if live := c.Caps(); len(live) > 0 {
				view.Caps = live
				view.Connected = true
			}
		}
	}
	return view, true
}

// ───── O2 adapter ─────────────────────────────────────────────────

// O2Adapter wraps *o2.Manager.
type O2Adapter struct{ M *o2.Manager }

func (a O2Adapter) VnfInstances() []vnflcm.VnfInstance {
	if a.M == nil || !a.M.Enabled() {
		return nil
	}
	return a.M.VnfInstances()
}

func (a O2Adapter) IMSResources() []O2IMSResourceView {
	if a.M == nil || !a.M.Enabled() {
		return nil
	}
	snapshot := a.M.Snapshot()
	var out []O2IMSResourceView
	for _, pool := range snapshot.ResourcePools {
		for _, resource := range snapshot.Resources[pool.ResourcePoolId] {
			out = append(out, O2IMSResourceView{ID: resource.ResourceId, Kind: resource.ResourceTypeId, Pool: pool.ResourcePoolId})
		}
	}
	return out
}

// ───── OAM adapter ────────────────────────────────────────────────

// OAMAdapter is the bundled adapter for AlarmCorrelator + KPIEngine +
// Audit + Manager.Healthy.
type OAMAdapter struct {
	Mgr        *oam.Manager
	Correlator *oam.AlarmCorrelator
	KPI        *oam.KPIEngine
	Audit      *oam.Audit
}

func (a OAMAdapter) Alarms() []oam.AlarmRecord {
	if a.Correlator == nil {
		return nil
	}
	return a.Correlator.Snapshot()
}
func (a OAMAdapter) KPIs() []oam.KPISeries {
	if a.KPI == nil {
		return nil
	}
	return a.KPI.Snapshot()
}
func (a OAMAdapter) AuditRecords() []oam.AuditRecord {
	if a.Audit == nil {
		return nil
	}
	return a.Audit.Snapshot()
}
func (a OAMAdapter) Healthy() bool {
	if a.Mgr == nil {
		return true
	}
	// oam.Manager exposes SetHealthy + an HTTP probe; assume healthy
	// when the host hasn't toggled it.
	return true
}

// ───── CM snapshot adapters ───────────────────────────────────────

// CMStoreAdapter satisfies CMDep by delegating to a *cmstore.Store.
type CMStoreAdapter struct{ Store *cmstore.Store }

func (a CMStoreAdapter) Get(target string) (cmstore.Snapshot, bool) {
	if a.Store == nil {
		return cmstore.Snapshot{}, false
	}
	return a.Store.Get(target)
}
func (a CMStoreAdapter) List() []cmstore.Meta {
	if a.Store == nil {
		return nil
	}
	return a.Store.List()
}

// CMStoreFetcher implements cmstore.Fetcher by dialing the o1.Manager's
// live client for `target`. Returns errTargetDown / errO1Disabled in
// the obvious cases so the reconciler can record them in the meta.
type CMStoreFetcher struct{ M *o1.Manager }

func (f CMStoreFetcher) FetchCM(ctx context.Context, target string) (string, error) {
	if f.M == nil {
		return "", errO1Disabled
	}
	c := f.M.Client(target)
	if c == nil {
		return "", errTargetDown
	}
	reply, err := c.GetConfig(ctx, "running", "")
	if err != nil {
		return "", err
	}
	return string(reply), nil
}

// RegistryLister implements cmstore.Lister + intent.Lister by reading
// the names off the targets.Registry — the single source of truth
// for "which targets are managed right now".
type RegistryLister struct{ Reg *targets.Registry }

func (l RegistryLister) TargetNames() []string {
	if l.Reg == nil {
		return nil
	}
	tgs := l.Reg.List()
	out := make([]string, 0, len(tgs))
	for _, t := range tgs {
		out = append(out, t.Name)
	}
	return out
}

// ───── Intent adapters ────────────────────────────────────────────

// IntentApplier implements intent.Applier by calling EditCommit on
// the o1.Client for `target`. The body is the operator's persisted
// RFC 7951 desired state; it is rendered as NETCONF XML (RFC 6241
// clause 7.2 <config> content) by libs/o1xml before it is sent.
type IntentApplier struct{ M *o1.Manager }

func (a IntentApplier) EditCommit(ctx context.Context, target, payload string) error {
	if a.M == nil {
		return errO1Disabled
	}
	c := a.M.Client(target)
	if c == nil {
		return errTargetDown
	}
	config, err := o1xml.JSONToXML([]byte(payload))
	if err != nil {
		return fmt.Errorf("intent %s: %w", target, err)
	}
	// Intent semantic is "make the device match this body" → replace,
	// not merge. This is what lets an operator change a seeded scalar
	// (e.g. userLabel) through /intent without ygot's strict-merge
	// rejecting the overwrite.
	return c.EditCommitReplace(ctx, config)
}

// IntentAdapter satisfies IntentDep. ApplyFn is supplied by main —
// it's the reconciler's ApplyOne. When ApplyFn is nil the "Apply
// now" handler returns a clean error rather than crashing.
type IntentAdapter struct {
	Store   *intent.Store
	ApplyFn func(context.Context, string) error
}

func (a IntentAdapter) Get(target string) (intent.Intent, bool) {
	if a.Store == nil {
		return intent.Intent{}, false
	}
	return a.Store.Get(target)
}
func (a IntentAdapter) GetFragment(target, owner string) (intent.Fragment, bool) {
	if a.Store == nil {
		return intent.Fragment{}, false
	}
	return a.Store.GetFragment(target, owner)
}
func (a IntentAdapter) List() []intent.Meta {
	if a.Store == nil {
		return nil
	}
	return a.Store.List()
}
func (a IntentAdapter) Put(target, body string) (intent.Meta, error) {
	if a.Store == nil {
		return intent.Meta{}, errors.New("intent store disabled")
	}
	return a.Store.Put(target, body)
}
func (a IntentAdapter) Revision(target string) uint64 {
	if a.Store == nil {
		return 0
	}
	return a.Store.Revision(target)
}
func (a IntentAdapter) PutFragment(target string, update intent.FragmentUpdate) (intent.Meta, error) {
	if a.Store == nil {
		return intent.Meta{}, errors.New("intent store disabled")
	}
	return a.Store.PutFragment(target, update)
}
func (a IntentAdapter) DeleteFragment(target, owner, actor, source string, expectedRevision uint64) (uint64, error) {
	if a.Store == nil {
		return 0, errors.New("intent store disabled")
	}
	return a.Store.DeleteFragment(target, owner, actor, source, expectedRevision)
}
func (a IntentAdapter) Delete(target string) error {
	if a.Store == nil {
		return errors.New("intent store disabled")
	}
	return a.Store.Delete(target)
}
func (a IntentAdapter) Apply(ctx context.Context, target string) error {
	if a.ApplyFn == nil {
		return errors.New("intent reconciler not running")
	}
	return a.ApplyFn(ctx, target)
}

// ───── Logs adapter ───────────────────────────────────────────────

// LogsAdapter satisfies LogsDep without maintaining a second log schema.
// TailFn is the upstream ring's Tail
// closure so the adapter stays stateless.
type LogsAdapter struct {
	TailFn  func(limit int, since time.Time) []oam.LogEntry
	ClearFn func()
}

func (a LogsAdapter) Tail(limit int, since time.Time) []LogEntry {
	if a.TailFn == nil {
		return nil
	}
	src := a.TailFn(limit, since)
	out := make([]LogEntry, 0, len(src))
	for _, e := range src {
		e.MessageContext = e.MessageContext.Clone()
		out = append(out, e)
	}
	return out
}

func (a LogsAdapter) Clear() {
	if a.ClearFn != nil {
		a.ClearFn()
	}
}
