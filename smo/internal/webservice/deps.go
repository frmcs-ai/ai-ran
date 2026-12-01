// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"time"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"

	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/smo/internal/a1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/cmstore"
	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
	"github.com/mmt/mmt-studio-gnb/smo/internal/intent"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nfdeployment"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nfo"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nonrtric"
	"github.com/mmt/mmt-studio-gnb/smo/internal/oam"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/rapp"
	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// TargetsDep is the read-only dashboard view of the topology-derived O1
// runtime projection. Topology reconciliation alone owns membership.
type TargetsDep interface {
	List() []targets.Target
	Get(name string) (targets.Target, bool)
}

// TopologyDep is the single persistent authority for logical gNB identity,
// component relationships, endpoint contracts, and lifecycle. Implementations
// persist one revision before reconciling their runtime projections.
type TopologyDep interface {
	Snapshot() topology.Document
	ApplyGNB(expectedRevision uint64, gnb topology.GNB, components []topology.Component) (topology.Document, error)
	DeleteGNB(expectedRevision uint64, id string) (topology.Document, error)
}

// TopologyPreflightDep performs read-only endpoint and observed-identity
// validation on a complete candidate before its lifecycle may become active.
type TopologyPreflightDep interface {
	Validate(context.Context, topology.GNB, []topology.Component) error
}

// O1RegistrationDep exposes the notifyO1Registration records the SMO has
// received (O-RAN WG10 O1), keyed by systemDN.
type O1RegistrationDep interface {
	Lookup(systemDN string) (o1registration.Registration, bool)
	List() []o1registration.Registration
}

// NfDeploymentDep is the O2 consumer for gNB deployment: deployment
// managers (O2ims inventory), the SMO's VNF package catalog, and the gNB's
// VNF instance through the deployment manager's O2dms. Topology
// registration remains owned by TopologyDep.
type NfDeploymentDep interface {
	DeploymentManagers(context.Context) ([]o2ims_inventory.DeploymentManagerInfo, error)
	Packages() []deploymentmanager.Package
	Package(vnfdID string) (deploymentmanager.Package, error)
	Create(context.Context, string, string, string) (nfdeployment.Status, error)
	Terminate(context.Context, string, string) (nfdeployment.Status, error)
	Status(context.Context, string, string) (nfdeployment.Status, error)
}

// CMDep exposes the per-target CM snapshot cache. May be nil; the
// /cm page degrades to "snapshots disabled" when so.
type CMDep interface {
	Get(target string) (cmstore.Snapshot, bool)
	List() []cmstore.Meta
}

// IntentDep exposes the per-target desired-state store + a way to
// kick the reconciler for one target ("Apply now" button).
type IntentDep interface {
	Get(target string) (intent.Intent, bool)
	GetFragment(target, owner string) (intent.Fragment, bool)
	List() []intent.Meta
	Put(target, body string) (intent.Meta, error)
	Revision(target string) uint64
	PutFragment(target string, update intent.FragmentUpdate) (intent.Meta, error)
	DeleteFragment(target, owner, actor, source string, expectedRevision uint64) (uint64, error)
	Delete(target string) error
	Apply(ctx context.Context, target string) error
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Debugf(format string, args ...any)
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// NonRTRICDep is the narrow surface the dashboard reads from the
// Non-RT RIC framework.
type NonRTRICDep interface {
	Intents() []nonrtric.Intent
	PutIntent(nonrtric.Intent) error
	DeleteIntent(context.Context, string) error

	// Derived policy view: one row per intent × RIC, joined with the
	// most recent PolicyStatusObject observed for the policy.
	Policies() []nonrtric.PolicyRow
	// Per-RIC policy type view (A1AP clauses 5.2.3.2/5.2.3.3): the
	// identifiers each RIC offers with their schemas. Hits each RIC's
	// A1-P Producer fresh; ctx caps the fan-out.
	PolicyTypesPerRIC(ctx context.Context) []nonrtric.PolicyTypeRow
}

// A1Dep — what the dashboard reads from the A1 manager: the A1-P
// Consumer's view of the RICs and the A1-EI Producer's types and jobs.
type A1Dep interface {
	HealthSnapshot() map[string]a1.Health
	RICs() []string
	EITypes() []string
	EIJobs() []a1.EIJob
}

// O1Dep — what the dashboard reads from the O1 manager.
type O1Dep interface {
	ListTargetNames() []string
	GetTarget(name string) (O1TargetView, bool)
	// FetchCM issues a NETCONF <get-config> against the named target's
	// datastore (`source` defaults to "running"). `filter` is the
	// subtree filter XML (empty pulls the full config). Returns the
	// raw rpc-reply XML and the peer-advertised capabilities, or an
	// error when the target is unknown or not connected.
	FetchCM(ctx context.Context, name, source, filter string) (xml string, caps []string, err error)
	// EditCommitXML wraps `xmlBody` in <edit-config>+<commit> against
	// the candidate datastore. Used by the gNB form when it needs
	// RFC 6241 nc:operation semantics (delete/replace at element
	// level) that the IETF-JSON path can't express.
	EditCommitXML(ctx context.Context, name, xmlBody string) error
}

// O1TargetView is the dashboard-friendly projection of one O1 target.
type O1TargetView struct {
	Name      string
	Addr      string
	Connected bool
	Caps      []string
}

// O2Dep — what the dashboard reads from the O2 manager.
type O2Dep interface {
	VnfInstances() []vnflcm.VnfInstance
	IMSResources() []O2IMSResourceView
}

// O2IMSResourceView is the dashboard projection of one O-Cloud resource
// (ResourceInfo): its id, resourceTypeId and pool.
type O2IMSResourceView struct {
	ID   string
	Kind string
	Pool string
}

// NFODep — what the dashboard reads from / drives on the NF
// Orchestrator. Both observed (Snapshot — current O2 state) and
// desired (DesiredList) so the dashboard can render the gap.
type NFODep interface {
	Snapshot() []vnflcm.VnfInstance
	DesiredList() []nfo.Desired
	PutDesired(nfo.Desired)
	DeleteDesired(name string)
}

// RAppDep — what the dashboard reads from and drives on the rApp Hub.
// "Drives" because the page supports register + publish actions, not
// only read.
type RAppDep interface {
	List() []rapp.RAppInfo
	Services() []string
	RecentEvents(n int) []rapp.RecentEvent
	Register(name string, services []string, inboxSize int) (rapp.RAppID, <-chan rapp.Event)
	Publish(rapp.Event)
	Unregister(rapp.RAppID)
	RevokeToken(string)
}

// OAMDep — what the dashboard reads from oam.Manager + KPI + FM + Audit.
type OAMDep interface {
	Alarms() []oam.AlarmRecord
	KPIs() []oam.KPISeries
	AuditRecords() []oam.AuditRecord
	Healthy() bool
}

// ObservabilityDep is the normalized, configuration-owned component view used
// by each logical gNB operations page and its JSON twin.
type ObservabilityDep interface {
	Snapshots(gnbID string) []observability.Snapshot
	EffectiveConfigs(gnbID string) []observability.EffectiveSnapshot
}

// StreamingPMDep is the provider for the SMO's local live-KPI dashboard feed.
// Subscribers receive KPI samples over the dashboard's SSE transport.
// Optional; nil renders the local feed as unavailable. This interface is not
// the TS 28.532 Streaming Data Reporting MnS.
type StreamingPMDep interface {
	Subscribe(buf int) (<-chan oam.KPIEvent, func(), error)
}

// LogsDep — pull recent structured log lines for the /logs page.
// Optional; pass nil to disable the page. Clear() wipes the
// in-memory ring; the dashboard's "Clear" button calls it.
type LogsDep interface {
	Tail(limit int, since time.Time) []LogEntry
	Clear()
}

// LogFileDep — surface the on-disk rotating file path + size to
// the /logs dashboard page. Clear truncates the active file
// (rotated backups are left alone). Optional; nil hides the
// "Disk log" section from the page.
type LogFileDep interface {
	Path() string
	Size() int64
	Clear() error
}

// LogEntry uses the source contract so dashboard adapters cannot silently
// discard new protocol, association or UE context fields.
type LogEntry = logpkg.Entry
