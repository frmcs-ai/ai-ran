// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sort"
	"time"

	o2ims_monitoring "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/monitoring"
)

// O2ims_InfrastructureMonitoring Service API (O-RAN.WG6.TS.O2IMS-INTERFACE-
// R005-v12.00 clause 3.3). The one condition this O-Cloud detects is a
// VNFC unit of an INSTANTIATED VNF instance not being active; the alarm is
// raised against the host resource with the alarm definition and probable
// cause the configuration references in the host resource type's alarm
// dictionary.

const (
	collectionAlarms             = "alarms"
	collectionAlarmSubscriptions = "alarmSubscriptions"
	collectionTaskOperations     = "taskOperations"
	collectionAlarmService       = "alarmService"
	alarmServiceConfigurationID  = "configuration"

	alarmRecordSchemaVersion       = "vendor.alarmRecord/v1"
	alarmSubscriptionSchemaVersion = "vendor.alarmSubscription/v1"
	taskOperationSchemaVersion     = "vendor.taskOperation/v1"
	alarmServiceSchemaVersion      = "vendor.alarmServiceConfiguration/v1"
	objectClassInventoryResource   = "oran.o2ims.inventory.Resource"
	extensionVnfInstanceID         = "vnfInstanceId"
	extensionVduID                 = "vduId"
	extensionServiceUnit           = "serviceUnit"
	complexAlarmRecordExtensions   = "extensions"
	complexTaskOperationParams     = "operationParams"
	complexTaskOperationError      = "error"
	hoursPerDay                    = 24
)

var (
	complexAlarmRecord   = []string{complexAlarmRecordExtensions}
	complexTaskOperation = []string{complexTaskOperationParams, complexTaskOperationError}
)

// alarmCondition is the detected condition an open alarm record reports.
type alarmCondition struct {
	VnfInstanceID string `json:"vnfInstanceId"`
	VduID         string `json:"vduId"`
	Unit          string `json:"serviceUnit"`
}

type alarmRecord struct {
	SchemaVersion string                            `json:"schemaVersion"`
	Record        o2ims_monitoring.AlarmEventRecord `json:"record"`
	// Condition is present while the record is the open record of a
	// detected condition; a cleared record has none.
	Condition *alarmCondition `json:"condition,omitempty"`
}

type alarmSubscriptionRecord struct {
	SchemaVersion          string    `json:"schemaVersion"`
	AlarmSubscriptionID    string    `json:"alarmSubscriptionId"`
	ConsumerSubscriptionID *string   `json:"consumerSubscriptionId,omitempty"`
	Filter                 *string   `json:"filter,omitempty"`
	Callback               string    `json:"callback"`
	CreatedAt              time.Time `json:"createdAt"`
}

func (r alarmSubscriptionRecord) info() o2ims_monitoring.AlarmSubscriptionInfo {
	return o2ims_monitoring.AlarmSubscriptionInfo{AlarmSubscriptionId: r.AlarmSubscriptionID, ConsumerSubscriptionId: r.ConsumerSubscriptionID, Filter: r.Filter, Callback: r.Callback}
}

type taskOperationRecord struct {
	SchemaVersion string                             `json:"schemaVersion"`
	Info          o2ims_monitoring.TaskOperationInfo `json:"info"`
}

type alarmServiceRecord struct {
	SchemaVersion string                                     `json:"schemaVersion"`
	Configuration o2ims_monitoring.AlarmServiceConfiguration `json:"configuration"`
}

func (s *Server) serveMonitoring(w http.ResponseWriter, r *http.Request, parts []string) {
	if p := checkVersion(w, r, apiMonitoring); p != nil {
		writeProblem(w, r, p)
		return
	}
	switch {
	case len(parts) == 1 && parts[0] == "alarms":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, r, http.MethodGet)
			return
		}
		records, err := s.evaluateAlarms(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		resources := make([]any, 0, len(records))
		for _, record := range records {
			resources = append(resources, record)
		}
		s.writeList(w, r, resources, complexAlarmRecord, nil)
	case len(parts) == 2 && parts[0] == "alarms" && parts[1] == "purge":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, r, http.MethodPost)
			return
		}
		s.purgeAlarms(w, r)
	case len(parts) == 2 && parts[0] == "alarms":
		s.serveAlarmRecord(w, r, parts[1])
	case parts[0] == "alarmSubscriptions":
		s.serveAlarmSubscriptions(w, r, parts[1:])
	case len(parts) == 1 && parts[0] == "alarmServiceConfiguration":
		s.serveAlarmServiceConfiguration(w, r)
	case parts[0] == "taskOperations":
		s.serveTaskOperations(w, r, parts[1:])
	default:
		writeProblem(w, r, notFound("%s is not a resource of the O2ims_InfrastructureMonitoring API", r.URL.Path))
	}
}

// ───── Alarm list evaluation ──────────────────────────────────────────

// evaluateAlarms detects the current conditions, raises and clears alarm
// records accordingly, applies the retention period, and returns the alarm
// list.
func (s *Server) evaluateAlarms(ctx context.Context) ([]o2ims_monitoring.AlarmEventRecord, error) {
	instances, err := s.vnfInstanceRecords()
	if err != nil {
		return nil, err
	}
	inactive := map[alarmCondition]bool{}
	for _, instance := range instances {
		if instance.InstantiationState != instantiated || s.operationInProgress(instance.ID) {
			continue
		}
		pkg, ok := s.pkg(instance.VnfdID)
		if !ok {
			continue
		}
		for _, vdu := range pkg.Vdus {
			for _, unit := range vduUnits(vdu) {
				active, err := s.Units.Active(ctx, unit)
				if err != nil {
					return nil, err
				}
				if !active {
					inactive[alarmCondition{VnfInstanceID: instance.ID, VduID: vdu.VduID, Unit: unit}] = true
				}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	records, err := s.alarmRecordsLocked()
	if err != nil {
		return nil, err
	}
	configuration, err := s.alarmServiceConfigurationLocked()
	if err != nil {
		return nil, err
	}
	subscriptions, err := s.alarmSubscriptionsLocked()
	if err != nil {
		return nil, err
	}
	now := s.now()
	open := map[alarmCondition]bool{}
	for i := range records {
		record := &records[i]
		if record.Condition == nil {
			continue
		}
		open[*record.Condition] = true
		if inactive[*record.Condition] {
			continue
		}
		s.clearAlarmLocked(record, now)
		if err := s.store.write(collectionAlarms, record.Record.AlarmEventRecordId, *record); err != nil {
			return nil, err
		}
		s.notifyAlarmLocked(ctx, subscriptions, record.Record, o2ims_monitoring.AlarmEventNotificationNotificationEventTypeN2)
	}
	conditions := make([]alarmCondition, 0, len(inactive))
	for condition := range inactive {
		if !open[condition] {
			conditions = append(conditions, condition)
		}
	}
	sort.Slice(conditions, func(i, j int) bool {
		return conditions[i].VnfInstanceID+conditions[i].Unit < conditions[j].VnfInstanceID+conditions[j].Unit
	})
	host := s.Config.HostResource()
	reference := s.Config.Vendor.Alarms.ServiceUnitInactive
	for _, condition := range conditions {
		id, err := randomID()
		if err != nil {
			return nil, err
		}
		condition := condition
		record := alarmRecord{SchemaVersion: alarmRecordSchemaVersion, Condition: &condition, Record: o2ims_monitoring.AlarmEventRecord{
			AlarmEventRecordId: id, ObjectTypeId: host.ResourceTypeID, ObjectId: host.ResourceID, ObjectClass: objectClassInventoryResource,
			AlarmDefinitionId: reference.AlarmDefinitionID, ProbableCauseId: reference.ProbableCauseID,
			AlarmRaisedTime: now, PerceivedSeverity: o2ims_monitoring.PerceivedSeverity(reference.PerceivedSeverity), AlarmAcknowledged: false,
			Extensions: &[]o2ims_monitoring.KeyValuePairs{{extensionVnfInstanceID: condition.VnfInstanceID, extensionVduID: condition.VduID, extensionServiceUnit: condition.Unit}},
		}}
		if err := s.store.write(collectionAlarms, id, record); err != nil {
			return nil, err
		}
		records = append(records, record)
		s.notifyAlarmLocked(ctx, subscriptions, record.Record, o2ims_monitoring.AlarmEventNotificationNotificationEventTypeN0)
	}
	retention := time.Duration(configuration.RetentionPeriod) * hoursPerDay * time.Hour
	out := make([]o2ims_monitoring.AlarmEventRecord, 0, len(records))
	for _, record := range records {
		if record.Record.AlarmClearedTime != nil && record.Record.AlarmClearedTime.Add(retention).Before(now) {
			if err := s.store.delete(collectionAlarms, record.Record.AlarmEventRecordId); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			continue
		}
		out = append(out, record.Record)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].AlarmRaisedTime.Equal(out[j].AlarmRaisedTime) {
			return out[i].AlarmRaisedTime.Before(out[j].AlarmRaisedTime)
		}
		return out[i].AlarmEventRecordId < out[j].AlarmEventRecordId
	})
	return out, nil
}

func (s *Server) clearAlarmLocked(record *alarmRecord, now time.Time) {
	cleared, changed := now, now
	record.Record.PerceivedSeverity = o2ims_monitoring.PerceivedSeverityN5
	record.Record.AlarmClearedTime = &cleared
	record.Record.AlarmChangedTime = &changed
	record.Condition = nil
}

func (s *Server) runAlarmMonitor(ctx context.Context) {
	ticker := time.NewTicker(s.Durations.AlarmPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.evaluateAlarms(ctx); err != nil && s.Log != nil {
				s.Log("alarm evaluation: %v", err)
			}
		}
	}
}

func (s *Server) alarmRecordsLocked() ([]alarmRecord, error) {
	ids, err := s.store.ids(collectionAlarms)
	if err != nil {
		return nil, err
	}
	out := make([]alarmRecord, 0, len(ids))
	for _, id := range ids {
		var record alarmRecord
		if err := s.store.read(collectionAlarms, id, &record); err != nil {
			return nil, err
		}
		if record.SchemaVersion != alarmRecordSchemaVersion || record.Record.AlarmEventRecordId != id {
			return nil, errors.New("alarm record " + id + ": schema or identity mismatch")
		}
		out = append(out, record)
	}
	return out, nil
}

// ───── Alarm Record (clause 3.3.4.3): GET, PATCH ──────────────────────

func (s *Server) serveAlarmRecord(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodGet:
		if len(r.URL.Query()) != 0 {
			writeProblem(w, r, badRequest("this resource supports no URI query parameters"))
			return
		}
		s.mu.Lock()
		var record alarmRecord
		err := s.store.read(collectionAlarms, id, &record)
		s.mu.Unlock()
		if errors.Is(err, os.ErrNotExist) {
			writeProblem(w, r, notFound("alarm %s does not exist", id))
			return
		}
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, record.Record)
	case http.MethodPatch:
		var modifications o2ims_monitoring.AlarmEventRecordModifications
		if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, "application/merge-patch+json", &modifications); p != nil {
			writeProblem(w, r, p)
			return
		}
		if r.Header.Get("If-Match") != "" {
			// This O-Cloud issues no entity tags, so no precondition on one
			// can be fulfilled (Table 3.3.4.3.3.4-2, 412).
			writeProblem(w, r, problem(http.StatusPreconditionFailed, "this O-Cloud issues no entity tags; the If-Match precondition cannot be fulfilled"))
			return
		}
		if (modifications.AlarmAcknowledged == nil) == (modifications.PerceivedSeverity == nil) {
			writeProblem(w, r, badRequest("either alarmAcknowledged or perceivedSeverity shall be included, but not both (Table 3.3.6.2.4-1 note)"))
			return
		}
		if modifications.AlarmAcknowledged != nil && !*modifications.AlarmAcknowledged {
			writeProblem(w, r, badRequest("alarmAcknowledged can only be set to true"))
			return
		}
		if modifications.PerceivedSeverity != nil && *modifications.PerceivedSeverity != o2ims_monitoring.N5 {
			writeProblem(w, r, badRequest("perceivedSeverity can only be set to 5 (CLEARED)"))
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		var record alarmRecord
		err := s.store.read(collectionAlarms, id, &record)
		if errors.Is(err, os.ErrNotExist) {
			writeProblem(w, r, notFound("alarm %s does not exist", id))
			return
		}
		if err != nil {
			writeError(w, r, err)
			return
		}
		now := s.now()
		var eventType o2ims_monitoring.AlarmEventNotificationNotificationEventType
		if modifications.AlarmAcknowledged != nil {
			if record.Record.AlarmAcknowledged {
				writeProblem(w, r, conflict("alarm %s is already acknowledged", id))
				return
			}
			acknowledged, changed := now, now
			record.Record.AlarmAcknowledged = true
			record.Record.AlarmAcknowledgeTime = &acknowledged
			record.Record.AlarmChangedTime = &changed
			eventType = o2ims_monitoring.AlarmEventNotificationNotificationEventTypeN3
		} else {
			if record.Record.AlarmClearedTime != nil {
				writeProblem(w, r, conflict("alarm %s is already cleared", id))
				return
			}
			s.clearAlarmLocked(&record, now)
			eventType = o2ims_monitoring.AlarmEventNotificationNotificationEventTypeN2
		}
		if err := s.store.write(collectionAlarms, id, record); err != nil {
			writeError(w, r, err)
			return
		}
		subscriptions, err := s.alarmSubscriptionsLocked()
		if err != nil {
			writeError(w, r, err)
			return
		}
		s.notifyAlarmLocked(r.Context(), subscriptions, record.Record, eventType)
		writeJSON(w, http.StatusOK, modifications)
	default:
		methodNotAllowed(w, r, http.MethodGet, http.MethodPatch)
	}
}

// ───── Purge Alarms task (clause 3.3.4.7) and Task Operations (3.3.4.8/9) ─

func (s *Server) purgeAlarms(w http.ResponseWriter, r *http.Request) {
	var request o2ims_monitoring.PurgeRequest
	if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, "application/json", &request); p != nil {
		writeProblem(w, r, p)
		return
	}
	if (request.AlarmRecordId == nil || len(*request.AlarmRecordId) == 0) && request.PurgeConditions == nil {
		writeProblem(w, r, badRequest("at least either alarmRecordId or purgeConditions shall be provided (Table 3.3.6.2.6-1 note)"))
		return
	}
	if request.PurgeConditions != nil && request.PurgeConditions.EndWindowTime.IsZero() {
		writeProblem(w, r, badRequest("purgeConditions.endWindowTime is required"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tasks, err := s.taskOperationsLocked()
	if err != nil {
		writeError(w, r, err)
		return
	}
	for _, task := range tasks {
		if task.Info.OperationState == o2ims_monitoring.PROCESSING {
			writeProblem(w, r, conflict("purge task %s is still processing", task.Info.Id))
			return
		}
	}
	id, err := randomID()
	if err != nil {
		writeError(w, r, err)
		return
	}
	now := s.now()
	task := taskOperationRecord{SchemaVersion: taskOperationSchemaVersion, Info: o2ims_monitoring.TaskOperationInfo{Id: id,
		Operation: o2ims_monitoring.PURGE, OperationState: o2ims_monitoring.PROCESSING, StartTime: now, StateEnteredTime: now, OperationParams: &request}}
	if err := s.store.write(collectionTaskOperations, id, task); err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Location", s.Config.Vendor.APIRoot+apiMonitoring.prefix()+"/taskOperations/"+id)
	w.WriteHeader(http.StatusAccepted)
	// The purge itself: "deletes inactive and acknowledged alarms"
	// (clause 2.1.3.1.2.5), intersected with the request's record ids and
	// its alarmClearedTime window.
	records, err := s.alarmRecordsLocked()
	if err == nil {
		selected := map[string]bool{}
		if request.AlarmRecordId != nil {
			for _, recordID := range *request.AlarmRecordId {
				selected[recordID] = true
			}
		}
		for _, record := range records {
			cleared := record.Record.AlarmClearedTime
			if cleared == nil || !record.Record.AlarmAcknowledged {
				continue
			}
			if request.AlarmRecordId != nil && !selected[record.Record.AlarmEventRecordId] {
				continue
			}
			if conditions := request.PurgeConditions; conditions != nil {
				if cleared.After(conditions.EndWindowTime) || (conditions.StartWindowTime != nil && cleared.Before(*conditions.StartWindowTime)) {
					continue
				}
			}
			if err = s.store.delete(collectionAlarms, record.Record.AlarmEventRecordId); err != nil {
				break
			}
		}
	}
	task.Info.StateEnteredTime = s.now()
	if err != nil {
		task.Info.OperationState = o2ims_monitoring.FAILED
		task.Info.Error = &o2ims_monitoring.ProblemDetails{Status: http.StatusInternalServerError, Detail: err.Error()}
	} else {
		task.Info.OperationState = o2ims_monitoring.COMPLETED
	}
	if err := s.store.write(collectionTaskOperations, id, task); err != nil && s.Log != nil {
		s.Log("task operation %s: %v", id, err)
	}
}

func (s *Server) serveTaskOperations(w http.ResponseWriter, r *http.Request, parts []string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, r, http.MethodGet)
		return
	}
	s.mu.Lock()
	tasks, err := s.taskOperationsLocked()
	s.mu.Unlock()
	if err != nil {
		writeError(w, r, err)
		return
	}
	switch len(parts) {
	case 0:
		resources := make([]any, 0, len(tasks))
		for _, task := range tasks {
			resources = append(resources, task.Info)
		}
		s.writeList(w, r, resources, complexTaskOperation, nil)
	case 1:
		if len(r.URL.Query()) != 0 {
			writeProblem(w, r, badRequest("this resource supports no URI query parameters"))
			return
		}
		for _, task := range tasks {
			if task.Info.Id == parts[0] {
				writeJSON(w, http.StatusOK, task.Info)
				return
			}
		}
		writeProblem(w, r, notFound("task operation %s does not exist", parts[0]))
	default:
		writeProblem(w, r, notFound("%s does not exist", r.URL.Path))
	}
}

func (s *Server) taskOperationsLocked() ([]taskOperationRecord, error) {
	ids, err := s.store.ids(collectionTaskOperations)
	if err != nil {
		return nil, err
	}
	out := make([]taskOperationRecord, 0, len(ids))
	for _, id := range ids {
		var task taskOperationRecord
		if err := s.store.read(collectionTaskOperations, id, &task); err != nil {
			return nil, err
		}
		if task.SchemaVersion != taskOperationSchemaVersion || task.Info.Id != id {
			return nil, errors.New("task operation " + id + ": schema or identity mismatch")
		}
		out = append(out, task)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Info.StartTime.Before(out[j].Info.StartTime) })
	return out, nil
}

// ───── Alarm Service Configuration (clause 3.3.4.6): GET, PUT, PATCH ───

func (s *Server) alarmServiceConfigurationLocked() (o2ims_monitoring.AlarmServiceConfiguration, error) {
	var record alarmServiceRecord
	err := s.store.read(collectionAlarmService, alarmServiceConfigurationID, &record)
	if errors.Is(err, os.ErrNotExist) {
		return o2ims_monitoring.AlarmServiceConfiguration{RetentionPeriod: s.Config.AlarmService.RetentionPeriod}, nil
	}
	if err != nil {
		return o2ims_monitoring.AlarmServiceConfiguration{}, err
	}
	if record.SchemaVersion != alarmServiceSchemaVersion {
		return o2ims_monitoring.AlarmServiceConfiguration{}, errors.New("alarm service configuration: schema mismatch")
	}
	return record.Configuration, nil
}

func (s *Server) serveAlarmServiceConfiguration(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if len(r.URL.Query()) != 0 {
			writeProblem(w, r, badRequest("this resource supports no URI query parameters"))
			return
		}
		s.mu.Lock()
		configuration, err := s.alarmServiceConfigurationLocked()
		s.mu.Unlock()
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, configuration)
	case http.MethodPut, http.MethodPatch:
		if r.Header.Get("If-Match") != "" {
			writeProblem(w, r, problem(http.StatusPreconditionFailed, "this O-Cloud issues no entity tags; the If-Match precondition cannot be fulfilled"))
			return
		}
		contentType := "application/json"
		if r.Method == http.MethodPatch {
			contentType = "application/merge-patch+json"
		}
		var body struct {
			RetentionPeriod *int                              `json:"retentionPeriod"`
			Extensions      *[]o2ims_monitoring.KeyValuePairs `json:"extensions"`
		}
		if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, contentType, &body); p != nil {
			writeProblem(w, r, p)
			return
		}
		if r.Method == http.MethodPut && body.RetentionPeriod == nil {
			writeProblem(w, r, badRequest("retentionPeriod is required (Table 3.3.6.2.5-1)"))
			return
		}
		if body.RetentionPeriod != nil && *body.RetentionPeriod < s.Config.Vendor.MinimumRetentionPeriod {
			writeProblem(w, r, unprocessable("retentionPeriod %d days is below this O-Cloud's minimum of %d days (Table 3.3.6.2.5-1 note)", *body.RetentionPeriod, s.Config.Vendor.MinimumRetentionPeriod))
			return
		}
		s.mu.Lock()
		configuration, err := s.alarmServiceConfigurationLocked()
		if err != nil {
			s.mu.Unlock()
			writeError(w, r, err)
			return
		}
		if r.Method == http.MethodPut {
			configuration = o2ims_monitoring.AlarmServiceConfiguration{RetentionPeriod: *body.RetentionPeriod, Extensions: body.Extensions}
		} else {
			if body.RetentionPeriod != nil {
				configuration.RetentionPeriod = *body.RetentionPeriod
			}
			if body.Extensions != nil {
				configuration.Extensions = body.Extensions
			}
		}
		err = s.store.write(collectionAlarmService, alarmServiceConfigurationID, alarmServiceRecord{SchemaVersion: alarmServiceSchemaVersion, Configuration: configuration})
		s.mu.Unlock()
		if err != nil {
			writeError(w, r, err)
			return
		}
		// A reduced retention period purges immediately (clause 2.1.3.1.2.6).
		if _, err := s.evaluateAlarms(r.Context()); err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, configuration)
	default:
		methodNotAllowed(w, r, http.MethodGet, http.MethodPut, http.MethodPatch)
	}
}

// ───── Alarm Subscriptions (clauses 3.3.4.4, 3.3.4.5) and notifications ─

func (s *Server) serveAlarmSubscriptions(w http.ResponseWriter, r *http.Request, parts []string) {
	switch len(parts) {
	case 0:
		switch r.Method {
		case http.MethodGet:
			s.mu.Lock()
			records, err := s.alarmSubscriptionsLocked()
			s.mu.Unlock()
			if err != nil {
				writeError(w, r, err)
				return
			}
			resources := make([]any, 0, len(records))
			for _, record := range records {
				resources = append(resources, record.info())
			}
			s.writeList(w, r, resources, nil, nil)
		case http.MethodPost:
			var request o2ims_monitoring.AlarmSubscriptionRequest
			if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, "application/json", &request); p != nil {
				writeProblem(w, r, p)
				return
			}
			if request.AlarmSubscriptionId != nil {
				writeProblem(w, r, badRequest("alarmSubscriptionId is allocated by the O-Cloud and must not be sent"))
				return
			}
			if _, err := parseCallbackURL(request.Callback); err != nil {
				writeProblem(w, r, badRequest("callback: %v", err))
				return
			}
			if p := validateSubscriptionFilter(request.Filter); p != nil {
				writeProblem(w, r, p)
				return
			}
			id, err := randomID()
			if err != nil {
				writeError(w, r, err)
				return
			}
			record := alarmSubscriptionRecord{SchemaVersion: alarmSubscriptionSchemaVersion, AlarmSubscriptionID: id,
				ConsumerSubscriptionID: request.ConsumerSubscriptionId, Filter: request.Filter, Callback: request.Callback, CreatedAt: s.now()}
			s.mu.Lock()
			err = s.store.write(collectionAlarmSubscriptions, id, record)
			s.mu.Unlock()
			if err != nil {
				writeError(w, r, err)
				return
			}
			w.Header().Set("Location", s.Config.Vendor.APIRoot+apiMonitoring.prefix()+"/alarmSubscriptions/"+id)
			writeJSON(w, http.StatusCreated, record.info())
		default:
			methodNotAllowed(w, r, http.MethodGet, http.MethodPost)
		}
	case 1:
		s.mu.Lock()
		var record alarmSubscriptionRecord
		err := s.store.read(collectionAlarmSubscriptions, parts[0], &record)
		s.mu.Unlock()
		if errors.Is(err, os.ErrNotExist) {
			writeProblem(w, r, notFound("alarm subscription %s does not exist", parts[0]))
			return
		}
		if err != nil {
			writeError(w, r, err)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, record.info())
		case http.MethodDelete:
			s.mu.Lock()
			err := s.store.delete(collectionAlarmSubscriptions, parts[0])
			s.mu.Unlock()
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				writeError(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			methodNotAllowed(w, r, http.MethodGet, http.MethodDelete)
		}
	default:
		writeProblem(w, r, notFound("%s does not exist", r.URL.Path))
	}
}

func (s *Server) alarmSubscriptionsLocked() ([]alarmSubscriptionRecord, error) {
	ids, err := s.store.ids(collectionAlarmSubscriptions)
	if err != nil {
		return nil, err
	}
	out := make([]alarmSubscriptionRecord, 0, len(ids))
	for _, id := range ids {
		var record alarmSubscriptionRecord
		if err := s.store.read(collectionAlarmSubscriptions, id, &record); err != nil {
			return nil, err
		}
		if record.SchemaVersion != alarmSubscriptionSchemaVersion || record.AlarmSubscriptionID != id {
			return nil, errors.New("alarm subscription " + id + ": schema or identity mismatch")
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// notifyAlarmLocked sends the Alarm Change Notification (Table
// 3.3.5.1.2-1) to every subscription whose filter matches it.
func (s *Server) notifyAlarmLocked(ctx context.Context, subscriptions []alarmSubscriptionRecord, record o2ims_monitoring.AlarmEventRecord, eventType o2ims_monitoring.AlarmEventNotificationNotificationEventType) {
	if s.Sender == nil || len(subscriptions) == 0 {
		return
	}
	objectRef := s.Config.Vendor.APIRoot + apiMonitoring.prefix() + "/alarms/" + record.AlarmEventRecordId
	for _, subscription := range subscriptions {
		body := o2ims_monitoring.AlarmEventNotification{GlobalCloudId: s.Config.OCloud.GlobalCloudID, ConsumerSubscriptionId: subscription.ConsumerSubscriptionID,
			NotificationEventType: eventType, ObjectRef: &objectRef, AlarmEventRecordId: record.AlarmEventRecordId,
			ObjectTypeId: record.ObjectTypeId, ObjectId: record.ObjectId, ObjectClass: record.ObjectClass,
			AlarmDefinitionId: record.AlarmDefinitionId, ProbableCauseId: record.ProbableCauseId, AlarmRaisedTime: record.AlarmRaisedTime,
			AlarmChangedTime: record.AlarmChangedTime, AlarmClearedTime: record.AlarmClearedTime, AlarmAcknowledgeTime: record.AlarmAcknowledgeTime,
			AlarmAcknowledged: record.AlarmAcknowledged, PerceivedSeverity: record.PerceivedSeverity, Extensions: record.Extensions}
		if subscription.Filter != nil {
			filters, p := parseFilter(*subscription.Filter)
			if p != nil {
				continue
			}
			rep, err := representation(body)
			if err != nil {
				continue
			}
			if matched, p := matchFilter(rep, filters); p != nil || !matched {
				continue
			}
		}
		s.deliver(ctx, subscription.Callback, body)
	}
}
