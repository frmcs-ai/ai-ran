// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o2

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
)

// VnflcmClient consumes the O2dms_DeploymentLifecycle Service API
// (O-RAN.WG6.TS.O2DMS-INTERFACE-ETSI-NFV-PROFILE-R005-v10.00 clause 5.2;
// ETSI GS NFV-SOL 003 V5.1.1 clause 5) of one deployment manager at
// {serviceUri}/vnflcm/v2.
type VnflcmClient struct {
	t         Transport
	pollEvery time.Duration
}

// NewVnflcmClient binds the client to a deployment manager's serviceUri.
func NewVnflcmClient(serviceURI string, httpClient *http.Client, bearerToken string, responseMaxBytes int64, pollEvery time.Duration) *VnflcmClient {
	return &VnflcmClient{t: NewTransport(serviceURI, VnflcmAPIName, VnflcmAPIVersion, httpClient, bearerToken, responseMaxBytes), pollEvery: pollEvery}
}

// VnfInstances — GET /vnf_instances with all_fields and an optional filter.
func (c *VnflcmClient) VnfInstances(ctx context.Context, filter string) ([]vnflcm.VnfInstance, error) {
	query := url.Values{"all_fields": {""}}
	if filter != "" {
		query.Set("filter", filter)
	}
	var out []vnflcm.VnfInstance
	if _, err := c.t.do(ctx, http.MethodGet, "/vnf_instances", query, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	for i, instance := range out {
		if err := ValidateVnfInstance(instance); err != nil {
			return nil, fmt.Errorf("o2/dms: vnf_instances[%d]: %w", i, err)
		}
	}
	return out, nil
}

// VnfInstance — GET /vnf_instances/{id} (200, 404 → ErrNotFound).
func (c *VnflcmClient) VnfInstance(ctx context.Context, id string) (vnflcm.VnfInstance, error) {
	segment, err := pathSegment(id)
	if err != nil {
		return vnflcm.VnfInstance{}, err
	}
	var out vnflcm.VnfInstance
	if _, err := c.t.do(ctx, http.MethodGet, "/vnf_instances/"+segment, nil, nil, "", &out, http.StatusOK); err != nil {
		return vnflcm.VnfInstance{}, err
	}
	if err := ValidateVnfInstance(out); err != nil {
		return vnflcm.VnfInstance{}, fmt.Errorf("o2/dms: vnf_instance %s: %w", id, err)
	}
	return out, nil
}

// CreateVnfInstance — POST /vnf_instances (201).
func (c *VnflcmClient) CreateVnfInstance(ctx context.Context, request vnflcm.CreateVnfRequest) (vnflcm.VnfInstance, error) {
	if err := requireString("vnfdId", request.VnfdId); err != nil {
		return vnflcm.VnfInstance{}, fmt.Errorf("o2/dms: create: %w", err)
	}
	var out vnflcm.VnfInstance
	if _, err := c.t.do(ctx, http.MethodPost, "/vnf_instances", nil, request, "application/json", &out, http.StatusCreated); err != nil {
		return vnflcm.VnfInstance{}, err
	}
	if err := ValidateVnfInstance(out); err != nil {
		return vnflcm.VnfInstance{}, fmt.Errorf("o2/dms: created vnf_instance: %w", err)
	}
	return out, nil
}

// DeleteVnfInstance — DELETE /vnf_instances/{id} (204; 404 → ErrNotFound).
func (c *VnflcmClient) DeleteVnfInstance(ctx context.Context, id string) error {
	segment, err := pathSegment(id)
	if err != nil {
		return err
	}
	_, err = c.t.do(ctx, http.MethodDelete, "/vnf_instances/"+segment, nil, nil, "", nil, http.StatusNoContent)
	return err
}

// task POSTs one task resource of an individual VNF instance (202 with the
// Location of the operation occurrence) and returns the occurrence id.
func (c *VnflcmClient) task(ctx context.Context, id, task string, request any) (string, error) {
	segment, err := pathSegment(id)
	if err != nil {
		return "", err
	}
	res, err := c.t.do(ctx, http.MethodPost, "/vnf_instances/"+segment+"/"+task, nil, request, "application/json", nil, http.StatusAccepted)
	if err != nil {
		return "", err
	}
	return opOccIDFromLocation(res.Location)
}

// opOccIDFromLocation extracts {vnfLcmOpOccId} from the Location header
// of a task response.
func opOccIDFromLocation(location string) (string, error) {
	const marker = "/vnf_lcm_op_occs/"
	index := strings.LastIndex(location, marker)
	if location == "" || index < 0 {
		return "", fmt.Errorf("o2/dms: the 202 response carries no Location of an operation occurrence (%q)", location)
	}
	id := strings.Trim(location[index+len(marker):], "/")
	if id == "" || strings.ContainsAny(id, "/?#") {
		return "", fmt.Errorf("o2/dms: Location %q does not name one operation occurrence", location)
	}
	return id, nil
}

// Instantiate — POST /vnf_instances/{id}/instantiate.
func (c *VnflcmClient) Instantiate(ctx context.Context, id string, request vnflcm.InstantiateVnfRequest) (string, error) {
	if err := requireString("flavourId", request.FlavourId); err != nil {
		return "", fmt.Errorf("o2/dms: instantiate: %w", err)
	}
	return c.task(ctx, id, "instantiate", request)
}

// Terminate — POST /vnf_instances/{id}/terminate.
func (c *VnflcmClient) Terminate(ctx context.Context, id string, request vnflcm.TerminateVnfRequest) (string, error) {
	if request.TerminationType != vnflcm.FORCEFUL && request.TerminationType != vnflcm.GRACEFUL {
		return "", errors.New("o2/dms: terminate: terminationType must be FORCEFUL or GRACEFUL")
	}
	return c.task(ctx, id, "terminate", request)
}

// Heal — POST /vnf_instances/{id}/heal.
func (c *VnflcmClient) Heal(ctx context.Context, id string, request vnflcm.HealVnfRequest) (string, error) {
	return c.task(ctx, id, "heal", request)
}

// Scale — POST /vnf_instances/{id}/scale.
func (c *VnflcmClient) Scale(ctx context.Context, id string, request vnflcm.ScaleVnfRequest) (string, error) {
	return c.task(ctx, id, "scale", request)
}

// OpOccs — GET /vnf_lcm_op_occs with all_fields and an optional filter.
func (c *VnflcmClient) OpOccs(ctx context.Context, filter string) ([]vnflcm.VnfLcmOpOcc, error) {
	query := url.Values{"all_fields": {""}}
	if filter != "" {
		query.Set("filter", filter)
	}
	var out []vnflcm.VnfLcmOpOcc
	if _, err := c.t.do(ctx, http.MethodGet, "/vnf_lcm_op_occs", query, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	return out, nil
}

// OpOcc — GET /vnf_lcm_op_occs/{id}.
func (c *VnflcmClient) OpOcc(ctx context.Context, id string) (vnflcm.VnfLcmOpOcc, error) {
	segment, err := pathSegment(id)
	if err != nil {
		return vnflcm.VnfLcmOpOcc{}, err
	}
	var out vnflcm.VnfLcmOpOcc
	if _, err := c.t.do(ctx, http.MethodGet, "/vnf_lcm_op_occs/"+segment, nil, nil, "", &out, http.StatusOK); err != nil {
		return vnflcm.VnfLcmOpOcc{}, err
	}
	if out.Id != id {
		return vnflcm.VnfLcmOpOcc{}, fmt.Errorf("o2/dms: operation occurrence %s answered with id %q", id, out.Id)
	}
	return out, nil
}

// OperationError reports an operation occurrence that ended in an error
// state (FAILED_TEMP, FAILED or ROLLED_BACK).
type OperationError struct {
	OpOcc vnflcm.VnfLcmOpOcc
}

func (e *OperationError) Error() string {
	detail := "no error details"
	if e.OpOcc.Error != nil {
		detail = e.OpOcc.Error.Detail
	}
	return fmt.Sprintf("o2/dms: %s operation %s is %s: %s", e.OpOcc.Operation, e.OpOcc.Id, e.OpOcc.OperationState, detail)
}

// WaitForOperation polls the operation occurrence until it leaves the
// transient states STARTING, PROCESSING and ROLLING_BACK (ETSI GS NFV-SOL
// 003 clause 5.6.2.2). COMPLETED returns the occurrence; FAILED_TEMP,
// FAILED and ROLLED_BACK return it inside an OperationError.
func (c *VnflcmClient) WaitForOperation(ctx context.Context, id string) (vnflcm.VnfLcmOpOcc, error) {
	if c.pollEvery <= 0 {
		return vnflcm.VnfLcmOpOcc{}, errors.New("o2/dms: poll interval must be positive")
	}
	for {
		op, err := c.OpOcc(ctx, id)
		if err != nil {
			return vnflcm.VnfLcmOpOcc{}, err
		}
		switch op.OperationState {
		case vnflcm.COMPLETED:
			return op, nil
		case vnflcm.FAILEDTEMP, vnflcm.FAILED, vnflcm.ROLLEDBACK:
			return op, &OperationError{OpOcc: op}
		}
		select {
		case <-ctx.Done():
			return op, fmt.Errorf("o2/dms: operation %s still %s: %w", id, op.OperationState, ctx.Err())
		case <-time.After(c.pollEvery):
		}
	}
}

// Subscriptions — GET /subscriptions with an optional filter.
func (c *VnflcmClient) Subscriptions(ctx context.Context, filter string) ([]vnflcm.LccnSubscription, error) {
	query := url.Values{}
	if filter != "" {
		query.Set("filter", filter)
	}
	var out []vnflcm.LccnSubscription
	if _, err := c.t.do(ctx, http.MethodGet, "/subscriptions", query, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	return out, nil
}

// Subscribe — POST /subscriptions: 201 with the subscription, or 303 when
// one with the same callbackUri and filter exists (its id is taken from
// the Location header).
func (c *VnflcmClient) Subscribe(ctx context.Context, request vnflcm.LccnSubscriptionRequest) (string, error) {
	if err := requireURI("callbackUri", request.CallbackUri); err != nil {
		return "", fmt.Errorf("o2/dms: subscription: %w", err)
	}
	var out vnflcm.LccnSubscription
	res, err := c.t.do(ctx, http.MethodPost, "/subscriptions", nil, request, "application/json", nil, http.StatusCreated, http.StatusSeeOther)
	if err != nil {
		return "", err
	}
	if res.Status == http.StatusSeeOther {
		id := strings.Trim(res.Location[strings.LastIndex(res.Location, "/")+1:], "/")
		if id == "" {
			return "", errors.New("o2/dms: 303 without the Location of the existing subscription")
		}
		return id, nil
	}
	segment := strings.Trim(res.Location[strings.LastIndex(res.Location, "/")+1:], "/")
	if segment == "" {
		return "", errors.New("o2/dms: 201 without the Location of the created subscription")
	}
	_ = out
	return segment, nil
}

// Unsubscribe — DELETE /subscriptions/{id} (204).
func (c *VnflcmClient) Unsubscribe(ctx context.Context, id string) error {
	segment, err := pathSegment(id)
	if err != nil {
		return err
	}
	_, err = c.t.do(ctx, http.MethodDelete, "/subscriptions/"+segment, nil, nil, "", nil, http.StatusNoContent)
	return err
}

// ValidateVnfInstance enforces the required attributes of VnfInstance
// (Table 5.5.2.2-1).
func ValidateVnfInstance(instance vnflcm.VnfInstance) error {
	errs := []error{requireString("id", instance.Id), requireString("vnfdId", instance.VnfdId), requireString("vnfProvider", instance.VnfProvider),
		requireString("vnfProductName", instance.VnfProductName), requireString("vnfSoftwareVersion", instance.VnfSoftwareVersion), requireString("vnfdVersion", instance.VnfdVersion)}
	switch instance.InstantiationState {
	case vnflcm.INSTANTIATED:
		if instance.InstantiatedVnfInfo == nil {
			errs = append(errs, errors.New("instantiatedVnfInfo is required in INSTANTIATED state"))
		}
	case vnflcm.NOTINSTANTIATED:
	default:
		errs = append(errs, fmt.Errorf("instantiationState %q is not INSTANTIATED or NOT_INSTANTIATED", instance.InstantiationState))
	}
	return errors.Join(errs...)
}
