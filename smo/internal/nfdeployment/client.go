// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package nfdeployment drives gNB deployment through O2: the SMO reads the
// O-Cloud's deployment managers from O2ims inventory, offers the VNF
// packages of its catalog, and creates, instantiates, terminates and reads
// the gNB's VNF instance through the deployment manager's O2dms
// (ETSI GS NFV-SOL 003 vnflcm). Nothing is inferred: the deployment
// manager, the vnfdId and the additional parameters are named by the
// registration, and the deployment's status is read from the VnfInstance
// and VnfLcmOpOcc representations the deployment manager returns.
package nfdeployment

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o2"
)

// Config is the SMO-side client policy.
type Config struct {
	// RequestTimeout bounds one lifecycle request including the wait for
	// its operation occurrence to reach a terminal state.
	RequestTimeout time.Duration
}

// packageCatalog is the SMO's VNF package catalog (o2.Catalog).
type packageCatalog interface {
	Packages() []deploymentmanager.Package
	Package(vnfdID string) (deploymentmanager.Package, error)
}

// Client is the O2 consumer for gNB deployment.
type Client struct {
	config    Config
	inventory *o2.InventoryClient
	catalog   packageCatalog
	// dms resolves a deployment manager to its O2dms client.
	dms func(ctx context.Context, deploymentManagerID string) (*o2.VnflcmClient, error)
}

// New binds the client to the configured O-Cloud.
func New(manager *o2.Manager, config Config) (*Client, error) {
	if manager == nil || !manager.Enabled() || manager.Catalog() == nil {
		return nil, errors.New("nf deployment requires the configured O-Cloud and its VNF package catalog")
	}
	if config.RequestTimeout <= 0 {
		return nil, errors.New("nf deployment requires a positive request timeout")
	}
	return &Client{config: config, inventory: manager.Inventory(), catalog: manager.Catalog(), dms: manager.DMS}, nil
}

// Presentation of a VNFC's unit state.
const (
	HealthUp       = "UP"
	HealthDegraded = "DEGRADED"
	HealthDown     = "DOWN"

	ObservedRunning  = "running"
	ObservedStopped  = "stopped"
	ObservedDegraded = "degraded"
)

// VnfcStatus is one VNFC (one VDU of the package) of the deployment with
// the vendor detail the deployment manager publishes under
// VnfcResourceInfo.metadata.
type VnfcStatus struct {
	VduID         string
	Role          string
	Health        string
	ServiceUnit   string
	UnitsActive   int
	UnitsTotal    int
	Configuration string
}

// Status is the SMO's reading of one gNB's VNF instance.
type Status struct {
	VnfInstanceID      string
	VnfdID             string
	InstantiationState string
	VnfState           string
	// Operation is the state of the latest lifecycle operation occurrence
	// on the instance, and LastError its error detail when it is in an
	// error state.
	Operation      string
	OperationState string
	LastError      string
	ObservedState  string
	Vnfcs          []VnfcStatus
}

// DeploymentManagers lists the O-Cloud's deployment managers (O2ims
// inventory).
func (c *Client) DeploymentManagers(ctx context.Context) ([]o2ims_inventory.DeploymentManagerInfo, error) {
	return c.inventory.DeploymentManagers(ctx)
}

// Packages lists the SMO's VNF package catalog.
func (c *Client) Packages() []deploymentmanager.Package {
	return c.catalog.Packages()
}

// Package returns one catalog package.
func (c *Client) Package(vnfdID string) (deploymentmanager.Package, error) {
	return c.catalog.Package(vnfdID)
}

// find reads the gNB's VNF instance by name (the gNB identifier is the
// vnfInstanceName the SMO gives it), using an attribute-based filter.
func (c *Client) find(ctx context.Context, dms *o2.VnflcmClient, gnbID string) (*vnflcm.VnfInstance, error) {
	instances, err := dms.VnfInstances(ctx, o2.FilterEq("vnfInstanceName", gnbID))
	if err != nil {
		return nil, err
	}
	switch len(instances) {
	case 0:
		return nil, nil
	case 1:
		return &instances[0], nil
	}
	ids := make([]string, 0, len(instances))
	for _, instance := range instances {
		ids = append(ids, instance.Id)
	}
	sort.Strings(ids)
	return nil, fmt.Errorf("deployment manager holds %d VNF instances named %s (%v); resolve the duplicate before continuing", len(instances), gnbID, ids)
}

// Create creates the gNB's VNF instance if it does not exist and
// instantiates it when it is NOT_INSTANTIATED, waiting for the operation
// occurrence. An INSTANTIATED instance whose VNFCs are not all running
// (their service units were stopped outside the deployment manager, or
// died) is healed: "Heal VNF" is the lifecycle operation that recovers an
// instantiated VNF or its VNFCs (ETSI GS NFV-SOL 003 V5.1.1 clause 5.4.11;
// O-RAN.WG6.TS.O2DMS-INTERFACE-ETSI-NFV-PROFILE clause 5.2). An operation
// ending in an error state is returned as an error alongside the status so
// the dashboard keeps the desired state and offers Start again.
func (c *Client) Create(ctx context.Context, deploymentManagerID, vnfdID, gnbID string) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, c.config.RequestTimeout)
	defer cancel()
	pkg, err := c.Package(vnfdID)
	if err != nil {
		return Status{}, err
	}
	dms, err := c.dms(ctx, deploymentManagerID)
	if err != nil {
		return Status{}, err
	}
	instance, err := c.find(ctx, dms, gnbID)
	if err != nil {
		return Status{}, err
	}
	if instance == nil {
		name, description := gnbID, "gNB "+gnbID+" ("+pkg.VnfProductName+")"
		created, err := dms.CreateVnfInstance(ctx, vnflcm.CreateVnfRequest{VnfdId: vnfdID, VnfInstanceName: &name, VnfInstanceDescription: &description})
		if err != nil {
			return Status{}, err
		}
		instance = &created
	}
	if instance.VnfdId != vnfdID {
		return Status{}, fmt.Errorf("VNF instance %s of gNB %s is based on VNFD %s, not %s", instance.Id, gnbID, instance.VnfdId, vnfdID)
	}
	if instance.InstantiationState == vnflcm.NOTINSTANTIATED {
		opID, err := dms.Instantiate(ctx, instance.Id, vnflcm.InstantiateVnfRequest{FlavourId: pkg.FlavourID})
		if err != nil {
			return Status{}, err
		}
		if _, err := dms.WaitForOperation(ctx, opID); err != nil {
			return c.statusAfter(ctx, dms, gnbID, err)
		}
		return c.read(ctx, dms, gnbID)
	}
	status, err := c.read(ctx, dms, gnbID)
	if err != nil {
		return Status{}, err
	}
	if status.InstantiationState != string(vnflcm.INSTANTIATED) || status.ObservedState == ObservedRunning {
		return status, nil
	}
	cause := "gNB " + gnbID + " is " + status.ObservedState + " while its desired run state is running"
	opID, err := dms.Heal(ctx, instance.Id, vnflcm.HealVnfRequest{Cause: &cause})
	if err != nil {
		return Status{}, err
	}
	if _, err := dms.WaitForOperation(ctx, opID); err != nil {
		return c.statusAfter(ctx, dms, gnbID, err)
	}
	return c.read(ctx, dms, gnbID)
}

// statusAfter pairs a failed operation with the instance's current
// status; the status carries the operation's error state.
func (c *Client) statusAfter(ctx context.Context, dms *o2.VnflcmClient, gnbID string, opErr error) (Status, error) {
	status, statusErr := c.read(ctx, dms, gnbID)
	if statusErr != nil {
		return Status{}, errors.Join(opErr, statusErr)
	}
	return status, opErr
}

// Terminate terminates the gNB's VNF instance when it is INSTANTIATED and
// deletes the resource afterwards. A VNF instance the manager never
// created is already terminated.
func (c *Client) Terminate(ctx context.Context, deploymentManagerID, gnbID string) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, c.config.RequestTimeout)
	defer cancel()
	dms, err := c.dms(ctx, deploymentManagerID)
	if err != nil {
		return Status{}, err
	}
	instance, err := c.find(ctx, dms, gnbID)
	if err != nil {
		return Status{}, err
	}
	if instance == nil {
		return terminatedStatus(), nil
	}
	if instance.InstantiationState == vnflcm.INSTANTIATED {
		opID, err := dms.Terminate(ctx, instance.Id, vnflcm.TerminateVnfRequest{TerminationType: vnflcm.FORCEFUL})
		if err != nil {
			return Status{}, err
		}
		if _, err := dms.WaitForOperation(ctx, opID); err != nil {
			return c.statusAfter(ctx, dms, gnbID, err)
		}
	}
	if err := dms.DeleteVnfInstance(ctx, instance.Id); err != nil && !errors.Is(err, o2.ErrNotFound) {
		return Status{}, err
	}
	return terminatedStatus(), nil
}

// Status reads the gNB's VNF instance.
func (c *Client) Status(ctx context.Context, deploymentManagerID, gnbID string) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, c.config.RequestTimeout)
	defer cancel()
	dms, err := c.dms(ctx, deploymentManagerID)
	if err != nil {
		return Status{}, err
	}
	return c.read(ctx, dms, gnbID)
}

func (c *Client) read(ctx context.Context, dms *o2.VnflcmClient, gnbID string) (Status, error) {
	instance, err := c.find(ctx, dms, gnbID)
	if err != nil {
		return Status{}, err
	}
	if instance == nil {
		return terminatedStatus(), nil
	}
	ops, err := dms.OpOccs(ctx, o2.FilterEq("vnfInstanceId", instance.Id))
	if err != nil {
		return Status{}, err
	}
	pkg, _ := c.Package(instance.VnfdId)
	return StatusOf(*instance, ops, pkg), nil
}

func terminatedStatus() Status {
	return Status{InstantiationState: string(vnflcm.NOTINSTANTIATED), ObservedState: ObservedStopped, Vnfcs: []VnfcStatus{}}
}

// StatusOf projects a VnfInstance, its operation occurrences and the
// catalog package onto the dashboard's reading.
func StatusOf(instance vnflcm.VnfInstance, ops []vnflcm.VnfLcmOpOcc, pkg deploymentmanager.Package) Status {
	status := Status{VnfInstanceID: instance.Id, VnfdID: instance.VnfdId, InstantiationState: string(instance.InstantiationState), Vnfcs: []VnfcStatus{}}
	if len(ops) > 0 {
		sort.Slice(ops, func(i, j int) bool { return ops[i].StartTime.Before(ops[j].StartTime) })
		latest := ops[len(ops)-1]
		status.Operation, status.OperationState = string(latest.Operation), string(latest.OperationState)
		switch latest.OperationState {
		case vnflcm.FAILEDTEMP, vnflcm.FAILED, vnflcm.ROLLEDBACK:
			if latest.Error != nil {
				status.LastError = latest.Error.Detail
			} else {
				status.LastError = string(latest.Operation) + " ended " + string(latest.OperationState)
			}
		}
	}
	if instance.InstantiationState != vnflcm.INSTANTIATED || instance.InstantiatedVnfInfo == nil {
		status.ObservedState = ObservedStopped
		return status
	}
	status.VnfState = string(instance.InstantiatedVnfInfo.VnfState)
	allActive, anyActive := true, false
	if instance.InstantiatedVnfInfo.VnfcResourceInfo != nil {
		for _, vnfc := range *instance.InstantiatedVnfInfo.VnfcResourceInfo {
			entry := VnfcStatus{VduID: vnfc.VduId, ServiceUnit: vnfc.ComputeResource.ResourceId, UnitsTotal: 1}
			if vdu, ok := pkg.Vdu(vnfc.VduId); ok {
				entry.Role = vdu.Role
			}
			if vnfc.Metadata != nil {
				if vendor, ok := (*vnfc.Metadata)["vendor"].(map[string]any); ok {
					entry.UnitsActive = intOf(vendor["unitsActive"])
					entry.UnitsTotal = intOf(vendor["unitsTotal"])
					entry.Configuration, _ = vendor["configuration"].(string)
				}
			}
			switch {
			case entry.UnitsTotal > 0 && entry.UnitsActive == entry.UnitsTotal:
				entry.Health = HealthUp
			case entry.UnitsActive > 0:
				entry.Health = HealthDegraded
			default:
				entry.Health = HealthDown
			}
			allActive = allActive && entry.Health == HealthUp
			anyActive = anyActive || entry.UnitsActive > 0
			status.Vnfcs = append(status.Vnfcs, entry)
		}
	}
	switch {
	case allActive && len(status.Vnfcs) > 0:
		status.ObservedState = ObservedRunning
	case anyActive:
		status.ObservedState = ObservedDegraded
	default:
		status.ObservedState = ObservedStopped
	}
	return status
}

func intOf(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	}
	return 0
}
