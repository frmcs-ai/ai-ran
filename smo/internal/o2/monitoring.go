// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o2

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	o2ims_monitoring "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/monitoring"
)

// MonitoringClient consumes the O2ims_InfrastructureMonitoring Service API
// (O-RAN.WG6.TS.O2IMS-INTERFACE-R005-v12.00 clause 3.3).
type MonitoringClient struct{ t Transport }

// NewMonitoringClient binds the client to {apiRoot}/O2ims_infrastructureMonitoring/v2.
func NewMonitoringClient(apiRoot string, httpClient *http.Client, bearerToken string, responseMaxBytes int64) *MonitoringClient {
	return &MonitoringClient{t: NewTransport(apiRoot, MonitoringAPIName, MonitoringAPIVersion, httpClient, bearerToken, responseMaxBytes)}
}

// Alarms — GET /alarms with all_fields and an optional filter.
func (c *MonitoringClient) Alarms(ctx context.Context, filter string) ([]o2ims_monitoring.AlarmEventRecord, error) {
	query := url.Values{"all_fields": {""}}
	if filter != "" {
		query.Set("filter", filter)
	}
	var out []o2ims_monitoring.AlarmEventRecord
	if _, err := c.t.do(ctx, http.MethodGet, "/alarms", query, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	for i, record := range out {
		if err := ValidateAlarmEventRecord(record); err != nil {
			return nil, fmt.Errorf("o2/ims: alarms[%d]: %w", i, err)
		}
	}
	return out, nil
}

// Acknowledge — PATCH /alarms/{id} with alarmAcknowledged=true (200; a
// 409 means it already was).
func (c *MonitoringClient) Acknowledge(ctx context.Context, id string) error {
	segment, err := pathSegment(id)
	if err != nil {
		return err
	}
	acknowledged := true
	var out o2ims_monitoring.AlarmEventRecordModifications
	_, err = c.t.do(ctx, http.MethodPatch, "/alarms/"+segment, nil, o2ims_monitoring.AlarmEventRecordModifications{AlarmAcknowledged: &acknowledged}, "application/merge-patch+json", &out, http.StatusOK)
	return err
}

// Subscriptions — GET /alarmSubscriptions with an optional filter.
func (c *MonitoringClient) Subscriptions(ctx context.Context, filter string) ([]o2ims_monitoring.AlarmSubscriptionInfo, error) {
	query := url.Values{}
	if filter != "" {
		query.Set("filter", filter)
	}
	var out []o2ims_monitoring.AlarmSubscriptionInfo
	if _, err := c.t.do(ctx, http.MethodGet, "/alarmSubscriptions", query, nil, "", &out, http.StatusOK); err != nil {
		return nil, err
	}
	return out, nil
}

// Subscribe — POST /alarmSubscriptions (201).
func (c *MonitoringClient) Subscribe(ctx context.Context, request o2ims_monitoring.AlarmSubscriptionRequest) (o2ims_monitoring.AlarmSubscriptionInfo, error) {
	if err := requireURI("callback", request.Callback); err != nil {
		return o2ims_monitoring.AlarmSubscriptionInfo{}, fmt.Errorf("o2/ims: alarm subscription: %w", err)
	}
	var out o2ims_monitoring.AlarmSubscriptionInfo
	if _, err := c.t.do(ctx, http.MethodPost, "/alarmSubscriptions", nil, request, "application/json", &out, http.StatusCreated); err != nil {
		return o2ims_monitoring.AlarmSubscriptionInfo{}, err
	}
	if out.AlarmSubscriptionId == "" {
		return o2ims_monitoring.AlarmSubscriptionInfo{}, errors.New("o2/ims: created alarm subscription lacks an alarmSubscriptionId")
	}
	return out, nil
}

// Unsubscribe — DELETE /alarmSubscriptions/{id} (204).
func (c *MonitoringClient) Unsubscribe(ctx context.Context, id string) error {
	segment, err := pathSegment(id)
	if err != nil {
		return err
	}
	_, err = c.t.do(ctx, http.MethodDelete, "/alarmSubscriptions/"+segment, nil, nil, "", nil, http.StatusNoContent)
	return err
}

// ValidateAlarmEventRecord enforces the required attributes of
// AlarmEventRecord (Table 3.3.6.2.2-1).
func ValidateAlarmEventRecord(record o2ims_monitoring.AlarmEventRecord) error {
	errs := []error{requireString("alarmEventRecordId", record.AlarmEventRecordId), requireString("objectTypeId", record.ObjectTypeId),
		requireString("objectId", record.ObjectId), requireString("objectClass", record.ObjectClass),
		requireString("alarmDefinitionId", record.AlarmDefinitionId), requireString("probableCauseId", record.ProbableCauseId)}
	if record.AlarmRaisedTime.IsZero() {
		errs = append(errs, errors.New("alarmRaisedTime is required"))
	}
	if record.PerceivedSeverity < o2ims_monitoring.PerceivedSeverityN0 || record.PerceivedSeverity > o2ims_monitoring.PerceivedSeverityN5 {
		errs = append(errs, fmt.Errorf("perceivedSeverity %d is not 0 (CRITICAL) to 5 (CLEARED)", record.PerceivedSeverity))
	}
	return errors.Join(errs...)
}

// SeverityName spells a perceivedSeverity (Table 3.3.6.2.2-1).
func SeverityName(severity o2ims_monitoring.PerceivedSeverity) string {
	switch severity {
	case o2ims_monitoring.PerceivedSeverityN0:
		return "CRITICAL"
	case o2ims_monitoring.PerceivedSeverityN1:
		return "MAJOR"
	case o2ims_monitoring.PerceivedSeverityN2:
		return "MINOR"
	case o2ims_monitoring.PerceivedSeverityN3:
		return "WARNING"
	case o2ims_monitoring.PerceivedSeverityN4:
		return "INDETERMINATE"
	case o2ims_monitoring.PerceivedSeverityN5:
		return "CLEARED"
	}
	return fmt.Sprintf("%d", severity)
}
