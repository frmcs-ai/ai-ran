// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o2

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
)

// InventoryClient consumes the O2ims_InfrastructureInventory Service API
// (O-RAN.WG6.TS.O2IMS-INTERFACE-R005-v12.00 clause 3.2). Every method maps
// to one resource method of Table 3.2.3-1 and accepts the codes its
// clause lists.
type InventoryClient struct{ t Transport }

// NewInventoryClient binds the client to {apiRoot}/O2ims_infrastructureInventory/v2.
func NewInventoryClient(apiRoot string, httpClient *http.Client, bearerToken string, responseMaxBytes int64) *InventoryClient {
	return &InventoryClient{t: NewTransport(apiRoot, InventoryAPIName, InventoryAPIVersion, httpClient, bearerToken, responseMaxBytes)}
}

// OCloud — GET / (Cloud Description, clause 3.2.4.10).
func (c *InventoryClient) OCloud(ctx context.Context) (o2ims_inventory.OCloudInfo, error) {
	var out o2ims_inventory.OCloudInfo
	if _, err := c.t.do(ctx, http.MethodGet, "", nil, nil, "", &out, http.StatusOK); err != nil {
		return o2ims_inventory.OCloudInfo{}, err
	}
	if err := errors.Join(requireString("oCloudId", out.OCloudId), requireString("globalCloudId", out.GlobalCloudId), requireString("name", out.Name), requireURI("serviceUri", out.ServiceUri)); err != nil {
		return o2ims_inventory.OCloudInfo{}, fmt.Errorf("o2/ims: OCloudInfo: %w", err)
	}
	return out, nil
}

// DeploymentManagers — GET /deploymentManagers with all_fields.
func (c *InventoryClient) DeploymentManagers(ctx context.Context) ([]o2ims_inventory.DeploymentManagerInfo, error) {
	var out []o2ims_inventory.DeploymentManagerInfo
	if _, err := c.t.do(ctx, http.MethodGet, "/deploymentManagers", url.Values{"all_fields": {""}}, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	for i, dm := range out {
		if err := ValidateDeploymentManagerInfo(dm); err != nil {
			return nil, fmt.Errorf("o2/ims: deploymentManagers[%d]: %w", i, err)
		}
	}
	return out, nil
}

// DeploymentManager — GET /deploymentManagers/{id} (200, 404 → ErrNotFound).
func (c *InventoryClient) DeploymentManager(ctx context.Context, id string) (o2ims_inventory.DeploymentManagerInfo, error) {
	segment, err := pathSegment(id)
	if err != nil {
		return o2ims_inventory.DeploymentManagerInfo{}, err
	}
	var out o2ims_inventory.DeploymentManagerInfo
	if _, err := c.t.do(ctx, http.MethodGet, "/deploymentManagers/"+segment, nil, nil, "", &out, http.StatusOK); err != nil {
		return o2ims_inventory.DeploymentManagerInfo{}, err
	}
	if err := ValidateDeploymentManagerInfo(out); err != nil {
		return o2ims_inventory.DeploymentManagerInfo{}, fmt.Errorf("o2/ims: deploymentManager %s: %w", id, err)
	}
	return out, nil
}

// ResourceTypes — GET /resourceTypes with all_fields (the alarm dictionary
// inline).
func (c *InventoryClient) ResourceTypes(ctx context.Context) ([]o2ims_inventory.ResourceTypeInfo, error) {
	var out []o2ims_inventory.ResourceTypeInfo
	if _, err := c.t.do(ctx, http.MethodGet, "/resourceTypes", url.Values{"all_fields": {""}}, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	for i, resourceType := range out {
		if err := errors.Join(requireString("resourceTypeId", resourceType.ResourceTypeId), requireString("name", resourceType.Name)); err != nil {
			return nil, fmt.Errorf("o2/ims: resourceTypes[%d]: %w", i, err)
		}
	}
	return out, nil
}

// ResourcePools — GET /resourcePools.
func (c *InventoryClient) ResourcePools(ctx context.Context) ([]o2ims_inventory.ResourcePoolInfo, error) {
	var out []o2ims_inventory.ResourcePoolInfo
	if _, err := c.t.do(ctx, http.MethodGet, "/resourcePools", nil, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	for i, pool := range out {
		if err := errors.Join(requireString("resourcePoolId", pool.ResourcePoolId), requireString("name", pool.Name), requireString("oCloudId", pool.OCloudId)); err != nil {
			return nil, fmt.Errorf("o2/ims: resourcePools[%d]: %w", i, err)
		}
	}
	return out, nil
}

// Resources — GET /resourcePools/{id}/resources.
func (c *InventoryClient) Resources(ctx context.Context, poolID string) ([]o2ims_inventory.ResourceInfo, error) {
	segment, err := pathSegment(poolID)
	if err != nil {
		return nil, err
	}
	var out []o2ims_inventory.ResourceInfo
	if _, err := c.t.do(ctx, http.MethodGet, "/resourcePools/"+segment+"/resources", nil, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	for i, resource := range out {
		if err := errors.Join(requireString("resourceId", resource.ResourceId), requireString("resourceTypeId", resource.ResourceTypeId), requireString("resourcePoolId", resource.ResourcePoolId)); err != nil {
			return nil, fmt.Errorf("o2/ims: resourcePools/%s/resources[%d]: %w", poolID, i, err)
		}
	}
	return out, nil
}

// Subscriptions — GET /subscriptions with an optional filter.
func (c *InventoryClient) Subscriptions(ctx context.Context, filter string) ([]o2ims_inventory.InventorySubscriptionInfo, error) {
	query := url.Values{}
	if filter != "" {
		query.Set("filter", filter)
	}
	var out []o2ims_inventory.InventorySubscriptionInfo
	if _, err := c.t.do(ctx, http.MethodGet, "/subscriptions", query, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	return out, nil
}

// Subscribe — POST /subscriptions (201).
func (c *InventoryClient) Subscribe(ctx context.Context, request o2ims_inventory.InventorySubscriptionRequest) (o2ims_inventory.InventorySubscriptionInfo, error) {
	if err := requireURI("callback", request.Callback); err != nil {
		return o2ims_inventory.InventorySubscriptionInfo{}, fmt.Errorf("o2/ims: subscription: %w", err)
	}
	var out o2ims_inventory.InventorySubscriptionInfo
	if _, err := c.t.do(ctx, http.MethodPost, "/subscriptions", nil, request, "application/json", &out, http.StatusCreated); err != nil {
		return o2ims_inventory.InventorySubscriptionInfo{}, err
	}
	if out.SubscriptionId == "" {
		return o2ims_inventory.InventorySubscriptionInfo{}, errors.New("o2/ims: created subscription lacks a subscriptionId")
	}
	return out, nil
}

// Unsubscribe — DELETE /subscriptions/{id} (204).
func (c *InventoryClient) Unsubscribe(ctx context.Context, id string) error {
	segment, err := pathSegment(id)
	if err != nil {
		return err
	}
	_, err = c.t.do(ctx, http.MethodDelete, "/subscriptions/"+segment, nil, nil, "", nil, http.StatusNoContent)
	return err
}

// ValidateDeploymentManagerInfo enforces the required attributes of
// DeploymentManagerInfo (Table 3.2.6.2.5-1).
func ValidateDeploymentManagerInfo(dm o2ims_inventory.DeploymentManagerInfo) error {
	errs := []error{requireString("deploymentManagerId", dm.DeploymentManagerId), requireString("name", dm.Name),
		requireString("oCloudId", dm.OCloudId), requireURI("serviceUri", dm.ServiceUri)}
	if len(dm.SupportedLocations) == 0 {
		errs = append(errs, errors.New("supportedLocations must hold at least one location"))
	}
	return errors.Join(errs...)
}
