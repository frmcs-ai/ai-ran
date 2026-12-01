// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package a1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	a1policy "github.com/mmt/mmt-studio-gnb/codecs/gen/a1/policy"
)

// ErrNotFound is returned when the A1-P Producer answers 404 (unknown
// policy type or policy).
var ErrNotFound = errors.New("a1: not found")

// ProblemError carries the ProblemDetails an A1-P Producer returned
// (A1AP clause 6.2.7, RFC 7807).
type ProblemError struct {
	StatusCode int
	Problem    *a1policy.ProblemDetails
	Body       string
}

func (e *ProblemError) Error() string {
	if e.Problem != nil && e.Problem.Detail != nil {
		return fmt.Sprintf("a1: %d: %s", e.StatusCode, *e.Problem.Detail)
	}
	return fmt.Sprintf("a1: %d: %s", e.StatusCode, e.Body)
}

func (e *ProblemError) Unwrap() error {
	if e.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	return nil
}

func problem(status int, body []byte, problems ...*a1policy.ProblemDetails) error {
	e := &ProblemError{StatusCode: status, Body: string(body)}
	for _, p := range problems {
		if p != nil {
			e.Problem = p
			break
		}
	}
	return e
}

// PolicyTypes implements A1AP clause 5.2.3.2 (query policy type
// identifiers) toward one RIC.
func (m *Manager) PolicyTypes(ctx context.Context, ric string) ([]string, error) {
	r, err := m.ric(ric)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.GetPolicytypesWithResponse(ctx)
	r.record(err)
	if err != nil {
		return nil, err
	}
	if resp.JSON200 == nil {
		return nil, problem(resp.StatusCode(), resp.Body)
	}
	return *resp.JSON200, nil
}

// PolicyType implements clause 5.2.3.3 (query policy type: schemas).
func (m *Manager) PolicyType(ctx context.Context, ric, typeID string) (a1policy.PolicyTypeObject, error) {
	r, err := m.ric(ric)
	if err != nil {
		return a1policy.PolicyTypeObject{}, err
	}
	resp, err := r.client.GetPolicytypesPolicyTypeIdWithResponse(ctx, typeID)
	r.record(err)
	if err != nil {
		return a1policy.PolicyTypeObject{}, err
	}
	if resp.JSON200 == nil {
		return a1policy.PolicyTypeObject{}, problem(resp.StatusCode(), resp.Body, resp.ApplicationproblemJSON404)
	}
	return *resp.JSON200, nil
}

// Policies implements clause 5.2.4.2 (query policy identifiers).
func (m *Manager) Policies(ctx context.Context, ric, typeID string) ([]string, error) {
	r, err := m.ric(ric)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.GetPolicytypesPolicyTypeIdPoliciesWithResponse(ctx, typeID)
	r.record(err)
	if err != nil {
		return nil, err
	}
	if resp.JSON200 == nil {
		return nil, problem(resp.StatusCode(), resp.Body, resp.ApplicationproblemJSON404)
	}
	return *resp.JSON200, nil
}

// Policy implements clause 5.2.4.5 (query policy).
func (m *Manager) Policy(ctx context.Context, ric, typeID, policyID string) (json.RawMessage, error) {
	r, err := m.ric(ric)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.GetPolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(ctx, typeID, policyID)
	r.record(err)
	if err != nil {
		return nil, err
	}
	if resp.JSON200 == nil {
		return nil, problem(resp.StatusCode(), resp.Body, resp.ApplicationproblemJSON404)
	}
	return json.RawMessage(resp.Body), nil
}

// NotificationDestination is the URI the A1-P Producer POSTs the
// PolicyStatusObject of one policy to (clause 5.2.4.8); it addresses
// this consumer's receiver by RIC, policy type and policy.
func (m *Manager) NotificationDestination(ric, typeID, policyID string) string {
	return m.cfg.StatusCallbackURL + "/" + url.PathEscape(ric) + "/" + url.PathEscape(typeID) + "/" + url.PathEscape(policyID)
}

// PutPolicy implements clauses 5.2.4.3 (create policy) and 5.2.4.4
// (update policy) toward one RIC. body is the PolicyObject JSON, which
// the producer validates against the policy type's schema. created
// reports whether the producer answered 201 rather than 200.
func (m *Manager) PutPolicy(ctx context.Context, ric, typeID, policyID string, body json.RawMessage) (created bool, err error) {
	r, err := m.ric(ric)
	if err != nil {
		return false, err
	}
	if !json.Valid(body) {
		return false, errors.New("a1: policy object is not valid JSON")
	}
	dest := m.NotificationDestination(r.base, typeID, policyID)
	resp, err := r.client.PutPolicytypesPolicyTypeIdPoliciesPolicyIdWithBodyWithResponse(ctx, typeID, policyID,
		&a1policy.PutPolicytypesPolicyTypeIdPoliciesPolicyIdParams{NotificationDestination: &dest},
		"application/json", bytes.NewReader(body))
	r.record(err)
	if err != nil {
		return false, err
	}
	switch resp.StatusCode() {
	case http.StatusCreated:
		return true, nil
	case http.StatusOK:
		return false, nil
	}
	return false, problem(resp.StatusCode(), resp.Body, resp.ApplicationproblemJSON400, resp.ApplicationproblemJSON404, resp.ApplicationproblemJSON409)
}

// DeletePolicy implements clause 5.2.4.6.
func (m *Manager) DeletePolicy(ctx context.Context, ric, typeID, policyID string) error {
	r, err := m.ric(ric)
	if err != nil {
		return err
	}
	resp, err := r.client.DeletePolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(ctx, typeID, policyID)
	r.record(err)
	if err != nil {
		return err
	}
	if resp.StatusCode() != http.StatusNoContent {
		return problem(resp.StatusCode(), resp.Body, resp.ApplicationproblemJSON404)
	}
	return nil
}

// PolicyStatus implements clause 5.2.4.7 (query policy status).
func (m *Manager) PolicyStatus(ctx context.Context, ric, typeID, policyID string) (PolicyStatus, error) {
	r, err := m.ric(ric)
	if err != nil {
		return PolicyStatus{}, err
	}
	resp, err := r.client.GetPolicytypesPolicyTypeIdPoliciesPolicyIdStatusWithResponse(ctx, typeID, policyID)
	r.record(err)
	if err != nil {
		return PolicyStatus{}, err
	}
	if resp.JSON200 == nil {
		return PolicyStatus{}, problem(resp.StatusCode(), resp.Body, resp.ApplicationproblemJSON404)
	}
	return policyStatusFromObject(*resp.JSON200)
}

// PutPolicyAll fans the same policy out to every configured RIC.
// Per-RIC failures are joined; the fan-out is not short-circuited.
func (m *Manager) PutPolicyAll(ctx context.Context, typeID, policyID string, body json.RawMessage) error {
	var errs []error
	for _, ric := range m.RICs() {
		if _, err := m.PutPolicy(ctx, ric, typeID, policyID, body); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ric, err))
			m.log.Warnf("[a1] PUT policy %s/%s on %s: %v", typeID, policyID, ric, err)
		}
	}
	return errors.Join(errs...)
}

// DeletePolicyAll fans deletion out to every configured RIC. A policy
// the RIC does not hold is not an error.
func (m *Manager) DeletePolicyAll(ctx context.Context, typeID, policyID string) error {
	var errs []error
	for _, ric := range m.RICs() {
		if err := m.DeletePolicy(ctx, ric, typeID, policyID); err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, fmt.Errorf("%s: %w", ric, err))
		}
	}
	return errors.Join(errs...)
}
