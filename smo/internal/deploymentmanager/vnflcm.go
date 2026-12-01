// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	lccn "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms/notification"
)

// O2dms_DeploymentLifecycle Service API: ETSI GS NFV-SOL 003 V5.1.1 clause
// 5 "vnflcm" as profiled by O-RAN.WG6.TS.O2DMS-INTERFACE-ETSI-NFV-PROFILE-
// R005-v10.00 clause 5.2. An "Individual VNF instance" represents one NF
// Deployment; a VNFC is one VDU of the package realized as systemd units.
//
// Lifecycle operation occurrences follow clause 5.6.2: STARTING →
// PROCESSING → COMPLETED, with FAILED_TEMP as the transient error state
// from which retry (→ PROCESSING), rollback (→ ROLLING_BACK → ROLLED_BACK)
// and fail (→ FAILED) are reachable; a "start" notification is sent on
// entering STARTING, PROCESSING and ROLLING_BACK, a "result" notification
// on entering COMPLETED, FAILED_TEMP, FAILED and ROLLED_BACK.

const (
	collectionVnfInstances      = "vnfInstances"
	collectionVnfLcmOpOccs      = "vnfLcmOpOccs"
	collectionLccnSubscriptions = "lccnSubscriptions"

	vnfInstanceSchemaVersion      = "vendor.vnfInstance/v1"
	opOccSchemaVersion            = "vendor.vnfLcmOpOcc/v1"
	lccnSubscriptionSchemaVersion = "vendor.lccnSubscription/v1"

	instantiated    = string(vnflcm.INSTANTIATED)
	notInstantiated = string(vnflcm.NOTINSTANTIATED)

	// Vendor keys under VnfcResourceInfo.metadata (Table 5.5.3.5-1:
	// "Metadata about this resource").
	metadataVendor         = "vendor"
	metadataServiceUnits   = "serviceUnits"
	metadataUnitsActive    = "unitsActive"
	metadataUnitsTotal     = "unitsTotal"
	metadataConfiguration  = "configuration"
	configurationInstalled = "installed"
	configurationMissing   = "missing"

	taskInstantiate   = "instantiate"
	taskTerminate     = "terminate"
	taskHeal          = "heal"
	taskScale         = "scale"
	taskScaleToLevel  = "scale_to_level"
	taskChangeFlavour = "change_flavour"
	taskChangeExtConn = "change_ext_conn"
	taskChangeVnfPkg  = "change_vnfpkg"
	actionRetry       = "retry"
	actionRollback    = "rollback"
	actionFail        = "fail"
	actionCancel      = "cancel"
)

// Omittable complex attributes and default exclude sets (Tables
// 5.4.2.3.2-1 and 5.4.12.3.2-1).
var (
	complexVnfInstance        = []string{"vnfConfigurableProperties", "vimConnectionInfo", "cirConnectionInfo", "instantiatedVnfInfo", "metadata", "extensions", "certificateInfo"}
	defaultExcludeVnfInstance = []string{"vnfConfigurableProperties", "vimConnectionInfo", "instantiatedVnfInfo", "metadata", "extensions"}
	complexOpOcc              = []string{"operationParams", "error", "resourceChanges", "changedInfo", "changedExtConnectivity", "lcmCoordinations", "modificationsTriggeredByVnfPkgChange", "affectedVipCps", "rejectedLcmCoordinations", "warnings"}
	defaultExcludeOpOcc       = []string{"operationParams", "error", "resourceChanges", "changedInfo", "changedExtConnectivity", "lcmCoordinations", "modificationsTriggeredByVnfPkgChange"}
)

// CancelRequest is the CancelMode data type of ETSI GS NFV-SOL 003 Table
// 5.5.2.14-1 (the ETSI OpenAPI source declares the cancel task without a
// request body schema).
type CancelRequest struct {
	CancelMode vnflcm.CancelModeType `json:"cancelMode"`
}

// HealRequest is HealVnfRequest as the profile extends it (clause 5.2.6.2.7
// referencing ETSI GS NFV-SOL 002 V5.1.1 Table 5.5.2.9-1): vnfcInstanceId
// selects the VNFCs to heal and healScript names a script of the VNF
// package.
type HealRequest struct {
	vnflcm.HealVnfRequest
	VnfcInstanceId *[]string `json:"vnfcInstanceId,omitempty"`
	HealScript     *string   `json:"healScript,omitempty"`
}

type vnfInstanceRecord struct {
	SchemaVersion          string         `json:"schemaVersion"`
	ID                     string         `json:"id"`
	VnfdID                 string         `json:"vnfdId"`
	VnfInstanceName        *string        `json:"vnfInstanceName,omitempty"`
	VnfInstanceDescription *string        `json:"vnfInstanceDescription,omitempty"`
	Metadata               map[string]any `json:"metadata,omitempty"`
	InstantiationState     string         `json:"instantiationState"`
	FlavourID              string         `json:"flavourId,omitempty"`
	VnfState               string         `json:"vnfState,omitempty"`
	CreatedAt              time.Time      `json:"createdAt"`
	UpdatedAt              time.Time      `json:"updatedAt"`
}

type affectedVnfcRecord struct {
	ID         string `json:"id"`
	VduID      string `json:"vduId"`
	Unit       string `json:"serviceUnit"`
	ChangeType string `json:"changeType"`
}

type opOccRecord struct {
	SchemaVersion    string               `json:"schemaVersion"`
	ID               string               `json:"id"`
	VnfInstanceID    string               `json:"vnfInstanceId"`
	Operation        string               `json:"operation"`
	OperationState   string               `json:"operationState"`
	StateEnteredTime time.Time            `json:"stateEnteredTime"`
	StartTime        time.Time            `json:"startTime"`
	OperationParams  json.RawMessage      `json:"operationParams,omitempty"`
	IsCancelPending  bool                 `json:"isCancelPending"`
	CancelMode       *string              `json:"cancelMode,omitempty"`
	Error            *problemDetails      `json:"error,omitempty"`
	StartedUnits     []string             `json:"startedUnits,omitempty"`
	StoppedUnits     []string             `json:"stoppedUnits,omitempty"`
	AffectedVnfcs    []affectedVnfcRecord `json:"affectedVnfcs,omitempty"`
	TargetVdus       []string             `json:"targetVdus,omitempty"`
	ChangedInfo      json.RawMessage      `json:"changedInfo,omitempty"`
}

type lccnSubscriptionRecord struct {
	SchemaVersion string          `json:"schemaVersion"`
	ID            string          `json:"id"`
	CallbackURI   string          `json:"callbackUri"`
	Filter        json.RawMessage `json:"filter,omitempty"`
	Verbosity     string          `json:"verbosity"`
	CreatedAt     time.Time       `json:"createdAt"`
}

func (s *Server) vnflcmRoot() string { return s.Config.Vendor.APIRoot + apiVnflcm.prefix() }

// ───── Routing ────────────────────────────────────────────────────────

func (s *Server) serveVnflcm(w http.ResponseWriter, r *http.Request, parts []string) {
	if p := checkVersion(w, r, apiVnflcm); p != nil {
		writeProblem(w, r, p)
		return
	}
	switch {
	case len(parts) == 1 && parts[0] == "vnf_instances":
		switch r.Method {
		case http.MethodGet:
			s.listVnfInstances(w, r)
		case http.MethodPost:
			s.createVnfInstance(w, r)
		default:
			methodNotAllowed(w, r, http.MethodGet, http.MethodPost)
		}
	case len(parts) == 2 && parts[0] == "vnf_instances":
		s.serveVnfInstance(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "vnf_instances":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, r, http.MethodPost)
			return
		}
		s.serveVnfTask(w, r, parts[1], parts[2])
	case len(parts) == 1 && parts[0] == "vnf_lcm_op_occs":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, r, http.MethodGet)
			return
		}
		s.listOpOccs(w, r)
	case len(parts) == 2 && parts[0] == "vnf_lcm_op_occs":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, r, http.MethodGet)
			return
		}
		if len(r.URL.Query()) != 0 {
			writeProblem(w, r, badRequest("this resource supports no URI query parameters"))
			return
		}
		s.mu.Lock()
		op, err := s.opOccLocked(parts[1])
		s.mu.Unlock()
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, s.opOccRepresentation(op))
	case len(parts) == 3 && parts[0] == "vnf_lcm_op_occs":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, r, http.MethodPost)
			return
		}
		s.serveOpOccAction(w, r, parts[1], parts[2])
	case parts[0] == "subscriptions":
		s.serveLccnSubscriptions(w, r, parts[1:])
	default:
		writeProblem(w, r, notFound("%s is not a resource of the O2dms_DeploymentLifecycle API", r.URL.Path))
	}
}

// ───── VNF instances ───────────────────────────────────────────────────

func (s *Server) listVnfInstances(w http.ResponseWriter, r *http.Request) {
	query, p := parseListQuery(r.URL.Query(), true)
	if p != nil {
		writeProblem(w, r, p)
		return
	}
	records, err := s.vnfInstanceRecords()
	if err != nil {
		writeError(w, r, err)
		return
	}
	resources := make([]any, 0, len(records))
	for _, record := range records {
		representation, err := s.vnfInstanceRepresentation(r.Context(), record)
		if err != nil {
			writeError(w, r, err)
			return
		}
		resources = append(resources, representation)
	}
	out, p := query.run(resources, s.Config.Vendor.MaxQueryResultEntries, complexVnfInstance, defaultExcludeVnfInstance)
	if p != nil {
		writeProblem(w, r, p)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// createVnfInstance is POST /vnf_instances (clause 5.4.2.3.1): 201 with
// the new resource in NOT_INSTANTIATED state and a
// VnfIdentifierCreationNotification.
func (s *Server) createVnfInstance(w http.ResponseWriter, r *http.Request) {
	var request vnflcm.CreateVnfRequest
	if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, "application/json", &request); p != nil {
		writeProblem(w, r, p)
		return
	}
	pkg, ok := s.pkg(request.VnfdId)
	if !ok {
		writeProblem(w, r, unprocessable("vnfdId %q names no VNF package on-boarded to this DMS", request.VnfdId))
		return
	}
	if request.CertificateConfigurationData != nil {
		writeProblem(w, r, unprocessable("VNFD %s declares no certificate management; certificateConfigurationData is not accepted", pkg.VnfdID))
		return
	}
	id, err := randomID()
	if err != nil {
		writeError(w, r, err)
		return
	}
	now := s.now()
	record := vnfInstanceRecord{SchemaVersion: vnfInstanceSchemaVersion, ID: id, VnfdID: pkg.VnfdID, VnfInstanceName: request.VnfInstanceName,
		VnfInstanceDescription: request.VnfInstanceDescription, InstantiationState: notInstantiated, CreatedAt: now, UpdatedAt: now}
	if request.Metadata != nil {
		record.Metadata = map[string]any(*request.Metadata)
	}
	s.mu.Lock()
	err = s.store.write(collectionVnfInstances, id, record)
	s.mu.Unlock()
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.notifyIdentifier(r.Context(), record, true)
	representation, err := s.vnfInstanceRepresentation(r.Context(), record)
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Location", s.vnflcmRoot()+"/vnf_instances/"+id)
	writeJSON(w, http.StatusCreated, representation)
}

func (s *Server) serveVnfInstance(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodGet:
		if len(r.URL.Query()) != 0 {
			writeProblem(w, r, badRequest("this resource supports no URI query parameters"))
			return
		}
		s.mu.Lock()
		record, err := s.vnfInstanceLocked(id)
		s.mu.Unlock()
		if err != nil {
			writeError(w, r, err)
			return
		}
		representation, err := s.vnfInstanceRepresentation(r.Context(), record)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, representation)
	case http.MethodPatch:
		s.modifyVnfInstance(w, r, id)
	case http.MethodDelete:
		s.deleteVnfInstance(w, r, id)
	default:
		methodNotAllowed(w, r, http.MethodGet, http.MethodPatch, http.MethodDelete)
	}
}

// modifyVnfInstance is PATCH (clause 5.4.3.3.4): the modification is a VNF
// LCM operation occurrence of type MODIFY_INFO starting in PROCESSING
// (clause 5.6.2.2), answered 202 with its Location.
func (s *Server) modifyVnfInstance(w http.ResponseWriter, r *http.Request, id string) {
	var request vnflcm.VnfInfoModificationRequest
	if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, "application/merge-patch+json", &request); p != nil {
		writeProblem(w, r, p)
		return
	}
	if r.Header.Get("If-Match") != "" {
		writeProblem(w, r, problem(http.StatusPreconditionFailed, "this DMS issues no entity tags; the If-Match precondition cannot be fulfilled"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.vnfInstanceLocked(id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	pkg := s.Packages[record.VnfdID]
	switch {
	case request.VnfdId != nil && *request.VnfdId != record.VnfdID:
		writeProblem(w, r, unprocessable("vnfdId cannot be changed by modification; VNFD %s offers no successor version", record.VnfdID))
		return
	case request.Extensions != nil:
		writeProblem(w, r, unprocessable("VNFD %s declares no extensions (Table 5.5.2.2-1: extension attributes not declared in the VNFD are rejected)", pkg.VnfdID))
		return
	case request.VnfConfigurableProperties != nil:
		writeProblem(w, r, unprocessable("VNFD %s declares no VNF configurable properties", pkg.VnfdID))
		return
	case request.VimConnectionInfo != nil:
		writeProblem(w, r, unprocessable("this DMS realizes VNFs on its own host; vimConnectionInfo is not accepted"))
		return
	}
	if p := s.operationBlockingLocked(id); p != nil {
		writeProblem(w, r, p)
		return
	}
	op, err := s.newOpOccLocked(record.ID, string(vnflcm.MODIFYINFO), request, string(vnflcm.PROCESSING))
	if err != nil {
		writeError(w, r, err)
		return
	}
	changed := vnflcm.VnfInfoModifications{}
	if request.VnfInstanceName != nil {
		record.VnfInstanceName = request.VnfInstanceName
		changed.VnfInstanceName = request.VnfInstanceName
	}
	if request.VnfInstanceDescription != nil {
		record.VnfInstanceDescription = request.VnfInstanceDescription
		changed.VnfInstanceDescription = request.VnfInstanceDescription
	}
	if request.Metadata != nil {
		// JSON Merge Patch (IETF RFC 7396) onto the existing metadata.
		if record.Metadata == nil {
			record.Metadata = map[string]any{}
		}
		for key, value := range *request.Metadata {
			if value == nil {
				delete(record.Metadata, key)
			} else {
				record.Metadata[key] = value
			}
		}
		metadata := vnflcm.KeyValuePairs(record.Metadata)
		changed.Metadata = &metadata
	}
	record.UpdatedAt = s.now()
	if err := s.store.write(collectionVnfInstances, record.ID, record); err != nil {
		writeError(w, r, err)
		return
	}
	op.ChangedInfo, _ = json.Marshal(changed)
	s.transitionLocked(r.Context(), op, string(vnflcm.COMPLETED), nil)
	w.Header().Set("Location", s.vnflcmRoot()+"/vnf_lcm_op_occs/"+op.ID)
	w.WriteHeader(http.StatusAccepted)
}

// deleteVnfInstance is DELETE (clause 5.4.3.3.5): 204 for a
// NOT_INSTANTIATED instance without an ongoing operation, with a
// VnfIdentifierDeletionNotification.
func (s *Server) deleteVnfInstance(w http.ResponseWriter, r *http.Request, id string) {
	s.mu.Lock()
	record, err := s.vnfInstanceLocked(id)
	if err != nil {
		s.mu.Unlock()
		writeError(w, r, err)
		return
	}
	if record.InstantiationState != notInstantiated {
		s.mu.Unlock()
		writeProblem(w, r, conflict("VNF instance %s is INSTANTIATED; terminate it before deleting the resource", id))
		return
	}
	if p := s.operationBlockingLocked(id); p != nil {
		s.mu.Unlock()
		writeProblem(w, r, p)
		return
	}
	err = s.store.delete(collectionVnfInstances, id)
	s.mu.Unlock()
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.notifyIdentifier(r.Context(), record, false)
	w.WriteHeader(http.StatusNoContent)
}

// ───── Task resources (clause 5.4.1.2) ────────────────────────────────

func (s *Server) serveVnfTask(w http.ResponseWriter, r *http.Request, id, task string) {
	var request any
	switch task {
	case taskInstantiate:
		request = &vnflcm.InstantiateVnfRequest{}
	case taskTerminate:
		request = &vnflcm.TerminateVnfRequest{}
	case taskHeal:
		request = &HealRequest{}
	case taskScale:
		request = &vnflcm.ScaleVnfRequest{}
	case taskScaleToLevel:
		request = &vnflcm.ScaleVnfToLevelRequest{}
	case taskChangeFlavour:
		request = &vnflcm.ChangeVnfFlavourRequest{}
	case taskChangeExtConn:
		request = &vnflcm.ChangeExtVnfConnectivityRequest{}
	case taskChangeVnfPkg:
		request = &vnflcm.ChangeCurrentVnfPkgRequest{}
	default:
		writeProblem(w, r, notFound("%s is not a task resource of an individual VNF instance", r.URL.Path))
		return
	}
	if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, "application/json", request); p != nil {
		writeProblem(w, r, p)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.vnfInstanceLocked(id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	pkg := s.Packages[record.VnfdID]
	// Preconditions of Table 5.4.1.2-1 and the 409 of each task clause.
	if task == taskInstantiate && record.InstantiationState != notInstantiated {
		writeProblem(w, r, conflict("VNF instance %s is already INSTANTIATED", id))
		return
	}
	if task != taskInstantiate && record.InstantiationState != instantiated {
		writeProblem(w, r, conflict("VNF instance %s is NOT_INSTANTIATED", id))
		return
	}
	if p := s.operationBlockingLocked(id); p != nil {
		writeProblem(w, r, p)
		return
	}
	var operation string
	switch typed := request.(type) {
	case *vnflcm.InstantiateVnfRequest:
		if p := validateInstantiateRequest(typed, pkg); p != nil {
			writeProblem(w, r, p)
			return
		}
		operation = string(vnflcm.INSTANTIATE)
	case *vnflcm.TerminateVnfRequest:
		switch typed.TerminationType {
		case vnflcm.FORCEFUL:
			if typed.GracefulTerminationTimeout != nil {
				writeProblem(w, r, badRequest("gracefulTerminationTimeout is only applicable to GRACEFUL termination"))
				return
			}
		case vnflcm.GRACEFUL:
			if typed.GracefulTerminationTimeout != nil && *typed.GracefulTerminationTimeout < 0 {
				writeProblem(w, r, badRequest("gracefulTerminationTimeout must not be negative"))
				return
			}
		default:
			writeProblem(w, r, badRequest("terminationType %q is not FORCEFUL or GRACEFUL", typed.TerminationType))
			return
		}
		operation = string(vnflcm.TERMINATE)
	case *HealRequest:
		if typed.HealScript != nil {
			writeProblem(w, r, unprocessable("VNF package %s carries no heal script; healScript is not accepted", pkg.VnfdID))
			return
		}
		if typed.VnfcInstanceId != nil {
			for _, vnfcID := range *typed.VnfcInstanceId {
				if _, ok := pkg.Vdu(vnfcID); !ok {
					writeProblem(w, r, unprocessable("vnfcInstanceId %q is not a VNFC of VNF instance %s", vnfcID, id))
					return
				}
			}
		}
		operation = string(vnflcm.HEAL)
	case *vnflcm.ScaleVnfRequest:
		writeProblem(w, r, unprocessable("VNFD %s declares no scaling aspects; the VNF cannot be scaled", pkg.VnfdID))
		return
	case *vnflcm.ScaleVnfToLevelRequest:
		writeProblem(w, r, unprocessable("VNFD %s declares no instantiation levels or scaling aspects", pkg.VnfdID))
		return
	case *vnflcm.ChangeVnfFlavourRequest:
		writeProblem(w, r, unprocessable("VNFD %s declares the single deployment flavour %s", pkg.VnfdID, pkg.FlavourID))
		return
	case *vnflcm.ChangeExtVnfConnectivityRequest:
		writeProblem(w, r, unprocessable("the external connection points of VNFD %s are bound to the host's addresses and cannot be reconnected", pkg.VnfdID))
		return
	case *vnflcm.ChangeCurrentVnfPkgRequest:
		writeProblem(w, r, unprocessable("VNFD %s declares no package change path; on-board a package and instantiate it instead", pkg.VnfdID))
		return
	}
	op, err := s.newOpOccLocked(record.ID, operation, request, string(vnflcm.STARTING))
	if err != nil {
		writeError(w, r, err)
		return
	}
	if heal, ok := request.(*HealRequest); ok && heal.VnfcInstanceId != nil {
		op.TargetVdus = append([]string(nil), *heal.VnfcInstanceId...)
		if err := s.store.write(collectionVnfLcmOpOccs, op.ID, *op); err != nil {
			writeError(w, r, err)
			return
		}
	}
	s.startExecution(r.Context(), op.ID)
	w.Header().Set("Location", s.vnflcmRoot()+"/vnf_lcm_op_occs/"+op.ID)
	w.WriteHeader(http.StatusAccepted)
}

// validateInstantiateRequest checks the request against what the VNFD
// (the package) declares; anything it does not declare is a 422.
func validateInstantiateRequest(request *vnflcm.InstantiateVnfRequest, pkg Package) *Problem {
	if request.FlavourId != pkg.FlavourID {
		return unprocessable("flavourId %q is not a deployment flavour of VNFD %s (it declares %s)", request.FlavourId, pkg.VnfdID, pkg.FlavourID)
	}
	switch {
	case request.InstantiationLevelId != nil || request.TargetScaleLevelInfo != nil:
		return unprocessable("VNFD %s declares no instantiation levels or scaling aspects", pkg.VnfdID)
	case request.ExtVirtualLinks != nil || request.ExtManagedVirtualLinks != nil:
		return unprocessable("the external connection points of VNFD %s are bound to the host's addresses; extVirtualLinks and extManagedVirtualLinks are not accepted", pkg.VnfdID)
	case request.VimConnectionInfo != nil:
		return unprocessable("this DMS realizes VNFs on its own host; vimConnectionInfo is not accepted")
	case request.Extensions != nil || request.VnfConfigurableProperties != nil:
		return unprocessable("VNFD %s declares no extensions or VNF configurable properties", pkg.VnfdID)
	case request.LocalizationLanguage != nil || request.SelectedDeployableModule != nil || request.ResourceCapacityDefinition != nil:
		return unprocessable("VNFD %s declares no localization languages, deployable modules or resource capacity definitions", pkg.VnfdID)
	}
	if request.AdditionalParams != nil {
		// Every value the NF consumes is either in the package (initial O1
		// datastore, startup configuration) or managed over O1; the VNFD
		// declares no additional input parameters.
		return unprocessable("VNFD %s declares no additionalParams", pkg.VnfdID)
	}
	return nil
}

// ───── Operation occurrences ──────────────────────────────────────────

func (s *Server) newOpOccLocked(instanceID, operation string, params any, initialState string) (*opOccRecord, error) {
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	now := s.now()
	op := &opOccRecord{SchemaVersion: opOccSchemaVersion, ID: id, VnfInstanceID: instanceID, Operation: operation,
		OperationState: initialState, StateEnteredTime: now, StartTime: now, OperationParams: encoded}
	if err := s.store.write(collectionVnfLcmOpOccs, id, *op); err != nil {
		return nil, err
	}
	s.notifyOperationLocked(context.Background(), *op, lccn.START)
	return op, nil
}

// transitionLocked moves an operation occurrence into a state, stores it
// and sends the notification clause 5.6.2.2 requires for that state.
func (s *Server) transitionLocked(ctx context.Context, op *opOccRecord, state string, failure *Problem) {
	op.OperationState = state
	op.StateEnteredTime = s.now()
	op.Error = nil
	if failure != nil {
		op.Error = &problemDetails{Title: failure.Title, Status: failure.Status, Detail: failure.Detail}
	}
	if state != string(vnflcm.STARTING) && state != string(vnflcm.PROCESSING) && state != string(vnflcm.ROLLINGBACK) {
		op.IsCancelPending = false
		op.CancelMode = nil
	}
	if err := s.store.write(collectionVnfLcmOpOccs, op.ID, *op); err != nil && s.Log != nil {
		s.Log("operation %s: %v", op.ID, err)
	}
	status := lccn.RESULT
	if state == string(vnflcm.STARTING) || state == string(vnflcm.PROCESSING) || state == string(vnflcm.ROLLINGBACK) {
		status = lccn.START
	}
	s.notifyOperationLocked(ctx, *op, status)
}

func (s *Server) opOccLocked(id string) (opOccRecord, error) {
	var op opOccRecord
	err := s.store.read(collectionVnfLcmOpOccs, id, &op)
	if errors.Is(err, os.ErrNotExist) {
		return opOccRecord{}, notFound("VNF LCM operation occurrence %s does not exist", id)
	}
	if err != nil {
		return opOccRecord{}, err
	}
	if op.SchemaVersion != opOccSchemaVersion || op.ID != id {
		return opOccRecord{}, errors.New("operation occurrence " + id + ": schema or identity mismatch")
	}
	return op, nil
}

func (s *Server) opOccsLocked() ([]opOccRecord, error) {
	ids, err := s.store.ids(collectionVnfLcmOpOccs)
	if err != nil {
		return nil, err
	}
	out := make([]opOccRecord, 0, len(ids))
	for _, id := range ids {
		op, err := s.opOccLocked(id)
		if err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartTime.Before(out[j].StartTime) })
	return out, nil
}

func isTransient(state string) bool {
	return state == string(vnflcm.STARTING) || state == string(vnflcm.PROCESSING) || state == string(vnflcm.ROLLINGBACK)
}

// operationInProgress reports an operation of the instance being executed
// (a transient state).
func (s *Server) operationInProgress(instanceID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ops, err := s.opOccsLocked()
	if err != nil {
		return true
	}
	for _, op := range ops {
		if op.VnfInstanceID == instanceID && isTransient(op.OperationState) {
			return true
		}
	}
	return false
}

// operationBlockingLocked is the 409 of every task and modification: an
// operation in a transient state or in FAILED_TEMP (clause 5.6.2.2: it may
// block other operations) is ongoing on the instance.
func (s *Server) operationBlockingLocked(instanceID string) *Problem {
	ops, err := s.opOccsLocked()
	if err != nil {
		return problem(http.StatusInternalServerError, "%v", err)
	}
	for _, op := range ops {
		if op.VnfInstanceID == instanceID && (isTransient(op.OperationState) || op.OperationState == string(vnflcm.FAILEDTEMP)) {
			return conflict("VNF LCM operation occurrence %s (%s) is %s on VNF instance %s", op.ID, op.Operation, op.OperationState, instanceID)
		}
	}
	return nil
}

func (s *Server) serveOpOccAction(w http.ResponseWriter, r *http.Request, id, action string) {
	switch action {
	case actionRetry, actionRollback, actionFail, actionCancel:
	default:
		writeProblem(w, r, notFound("%s is not a task resource of an individual VNF LCM operation occurrence", r.URL.Path))
		return
	}
	var cancel CancelRequest
	if action == actionCancel {
		if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, "application/json", &cancel); p != nil {
			writeProblem(w, r, p)
			return
		}
		if cancel.CancelMode != vnflcm.CancelModeTypeFORCEFUL && cancel.CancelMode != vnflcm.CancelModeTypeGRACEFUL {
			writeProblem(w, r, badRequest("cancelMode %q is not GRACEFUL or FORCEFUL", cancel.CancelMode))
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	op, err := s.opOccLocked(id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	switch action {
	case actionCancel:
		if !isTransient(op.OperationState) {
			writeProblem(w, r, conflict("operation occurrence %s is %s; cancel applies in STARTING, PROCESSING or ROLLING_BACK", id, op.OperationState))
			return
		}
		mode := string(cancel.CancelMode)
		op.IsCancelPending = true
		op.CancelMode = &mode
		if err := s.store.write(collectionVnfLcmOpOccs, op.ID, op); err != nil {
			writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if op.OperationState != string(vnflcm.FAILEDTEMP) {
		writeProblem(w, r, conflict("operation occurrence %s is %s; %s applies in FAILED_TEMP", id, op.OperationState, action))
		return
	}
	switch action {
	case actionFail:
		s.transitionLocked(r.Context(), &op, string(vnflcm.FAILED), nil)
		writeJSON(w, http.StatusOK, s.opOccRepresentation(op))
	case actionRetry:
		s.transitionLocked(r.Context(), &op, string(vnflcm.PROCESSING), nil)
		s.startExecution(r.Context(), op.ID)
		w.WriteHeader(http.StatusAccepted)
	case actionRollback:
		s.transitionLocked(r.Context(), &op, string(vnflcm.ROLLINGBACK), nil)
		s.startExecution(r.Context(), op.ID)
		w.WriteHeader(http.StatusAccepted)
	}
}

func (s *Server) listOpOccs(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	ops, err := s.opOccsLocked()
	s.mu.Unlock()
	if err != nil {
		writeError(w, r, err)
		return
	}
	resources := make([]any, 0, len(ops))
	for _, op := range ops {
		resources = append(resources, s.opOccRepresentation(op))
	}
	s.writeList(w, r, resources, complexOpOcc, defaultExcludeOpOcc)
}

// ───── Execution ──────────────────────────────────────────────────────

// startExecution runs an operation occurrence asynchronously (the task
// resource has already answered 202).
func (s *Server) startExecution(ctx context.Context, opID string) {
	s.running[opID] = true
	go s.execute(context.WithoutCancel(ctx), opID)
}

// recoverOperations moves operation occurrences a previous process left in
// a transient state into FAILED_TEMP: their unit changes are unknown and
// the operator decides between retry, rollback and fail.
func (s *Server) recoverOperations(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ops, err := s.opOccsLocked()
	if err != nil {
		return err
	}
	for i := range ops {
		if isTransient(ops[i].OperationState) && !s.running[ops[i].ID] {
			s.transitionLocked(ctx, &ops[i], string(vnflcm.FAILEDTEMP), problem(http.StatusInternalServerError, "the deployment manager restarted while the operation was executing"))
		}
	}
	return nil
}

func (s *Server) execute(ctx context.Context, opID string) {
	defer func() {
		s.mu.Lock()
		delete(s.running, opID)
		s.mu.Unlock()
	}()
	for {
		s.mu.Lock()
		op, err := s.opOccLocked(opID)
		if err != nil {
			s.mu.Unlock()
			return
		}
		record, err := s.vnfInstanceLocked(op.VnfInstanceID)
		if err != nil {
			s.transitionLocked(ctx, &op, string(vnflcm.FAILED), problem(http.StatusInternalServerError, "%v", err))
			s.mu.Unlock()
			return
		}
		pkg := s.Packages[record.VnfdID]
		s.mu.Unlock()
		switch op.OperationState {
		case string(vnflcm.STARTING):
			// The preparation phase (clause 5.4.4.3.1): the request was
			// validated against the VNFD when it was accepted, and the
			// package declares no additional input parameters, so nothing
			// remains to validate here; a pending cancel rolls back since
			// nothing was changed yet.
			s.mu.Lock()
			if op.IsCancelPending {
				s.transitionLocked(ctx, &op, string(vnflcm.ROLLEDBACK), problem(http.StatusConflict, "the operation was cancelled in STARTING state"))
				s.mu.Unlock()
				return
			}
			s.transitionLocked(ctx, &op, string(vnflcm.PROCESSING), nil)
			s.mu.Unlock()
		case string(vnflcm.PROCESSING):
			failure := s.process(ctx, &op, &record, pkg)
			s.mu.Lock()
			if failure != nil {
				s.transitionLocked(ctx, &op, string(vnflcm.FAILEDTEMP), failure)
				s.mu.Unlock()
				return
			}
			if err := s.store.write(collectionVnfInstances, record.ID, record); err != nil {
				s.transitionLocked(ctx, &op, string(vnflcm.FAILEDTEMP), problem(http.StatusInternalServerError, "%v", err))
				s.mu.Unlock()
				return
			}
			s.transitionLocked(ctx, &op, string(vnflcm.COMPLETED), nil)
			s.mu.Unlock()
			return
		case string(vnflcm.ROLLINGBACK):
			failure := s.undo(ctx, &op, pkg)
			s.mu.Lock()
			if failure != nil {
				s.transitionLocked(ctx, &op, string(vnflcm.FAILEDTEMP), failure)
				s.mu.Unlock()
				return
			}
			s.transitionLocked(ctx, &op, string(vnflcm.ROLLEDBACK), nil)
			s.mu.Unlock()
			return
		default:
			return
		}
	}
}

// cancelled reports a pending cancellation and records the outcome: the
// operation stops initiating new unit commands and ends in FAILED_TEMP
// (clause 5.6.2.3).
func (s *Server) cancelled(op *opOccRecord) *Problem {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.opOccLocked(op.ID)
	if err != nil {
		return problem(http.StatusInternalServerError, "%v", err)
	}
	if !current.IsCancelPending {
		return nil
	}
	op.IsCancelPending, op.CancelMode = current.IsCancelPending, current.CancelMode
	return problem(http.StatusConflict, "the operation was cancelled (%s) while %s", *current.CancelMode, current.OperationState)
}

// progress persists the unit changes made so far so a retry, rollback or
// restart sees them.
func (s *Server) progress(op *opOccRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.write(collectionVnfLcmOpOccs, op.ID, *op); err != nil && s.Log != nil {
		s.Log("operation %s: %v", op.ID, err)
	}
}

func (s *Server) process(ctx context.Context, op *opOccRecord, record *vnfInstanceRecord, pkg Package) *Problem {
	switch op.Operation {
	case string(vnflcm.INSTANTIATE):
		vdus := append([]VDU(nil), pkg.Vdus...)
		sort.SliceStable(vdus, func(i, j int) bool { return vdus[i].Vendor.StartOrder < vdus[j].Vendor.StartOrder })
		for _, vdu := range vdus {
			if err := stageVdu(pkg, vdu); err != nil {
				return problem(http.StatusInternalServerError, "VDU %s configuration: %v", vdu.VduID, err)
			}
		}
		for _, vdu := range vdus {
			for _, unit := range vduUnits(vdu) {
				if p := s.startUnit(ctx, op, vdu, unit); p != nil {
					return p
				}
			}
		}
		record.InstantiationState, record.FlavourID, record.VnfState = instantiated, pkg.FlavourID, string(vnflcm.STARTED)
		record.UpdatedAt = s.now()
		op.AffectedVnfcs = affected(pkg, vdus, string(vnflcm.ADDED))
		return nil
	case string(vnflcm.TERMINATE):
		var request vnflcm.TerminateVnfRequest
		_ = json.Unmarshal(op.OperationParams, &request)
		if request.TerminationType == vnflcm.GRACEFUL && request.GracefulTerminationTimeout != nil && len(op.StoppedUnits) == 0 {
			// "the time to wait for the VNF to be taken out of service
			// before shutting down" (Table 5.5.2.8-1).
			select {
			case <-ctx.Done():
				return problem(http.StatusInternalServerError, "%v", ctx.Err())
			case <-time.After(time.Duration(*request.GracefulTerminationTimeout) * time.Second):
			}
		}
		vdus := append([]VDU(nil), pkg.Vdus...)
		sort.SliceStable(vdus, func(i, j int) bool { return vdus[i].Vendor.StopOrder < vdus[j].Vendor.StopOrder })
		for _, vdu := range vdus {
			if !vdu.Vendor.StopWithVnf {
				continue
			}
			for _, unit := range vduUnits(vdu) {
				if p := s.stopUnit(ctx, op, unit); p != nil {
					return p
				}
			}
		}
		record.InstantiationState, record.FlavourID, record.VnfState = notInstantiated, "", ""
		record.UpdatedAt = s.now()
		op.AffectedVnfcs = affected(pkg, vdus, string(vnflcm.REMOVED))
		return nil
	case string(vnflcm.HEAL):
		vdus := append([]VDU(nil), pkg.Vdus...)
		sort.SliceStable(vdus, func(i, j int) bool { return vdus[i].Vendor.StartOrder < vdus[j].Vendor.StartOrder })
		targets := map[string]bool{}
		for _, vduID := range op.TargetVdus {
			targets[vduID] = true
		}
		var healed []VDU
		for _, vdu := range vdus {
			if len(targets) > 0 && !targets[vdu.VduID] {
				continue
			}
			if err := stageVdu(pkg, vdu); err != nil {
				return problem(http.StatusInternalServerError, "VDU %s configuration: %v", vdu.VduID, err)
			}
			healed = append(healed, vdu)
		}
		for _, vdu := range healed {
			for _, unit := range vduUnits(vdu) {
				if p := s.startUnit(ctx, op, vdu, unit); p != nil {
					return p
				}
			}
		}
		record.VnfState, record.UpdatedAt = string(vnflcm.STARTED), s.now()
		op.AffectedVnfcs = affected(pkg, healed, string(vnflcm.MODIFIED))
		return nil
	}
	return problem(http.StatusInternalServerError, "operation %s cannot be processed", op.Operation)
}

// startUnit starts one unit unless it is active, recording it for
// rollback.
func (s *Server) startUnit(ctx context.Context, op *opOccRecord, vdu VDU, unit string) *Problem {
	if p := s.cancelled(op); p != nil {
		return p
	}
	active, err := s.Units.Active(ctx, unit)
	if err != nil {
		return problem(http.StatusInternalServerError, "VDU %s: %v", vdu.VduID, err)
	}
	if active {
		return nil
	}
	if err := s.Units.Start(ctx, unit); err != nil {
		return problem(http.StatusInternalServerError, "VDU %s start: %v", vdu.VduID, err)
	}
	op.StartedUnits = append(op.StartedUnits, unit)
	s.progress(op)
	return nil
}

func (s *Server) stopUnit(ctx context.Context, op *opOccRecord, unit string) *Problem {
	if p := s.cancelled(op); p != nil {
		return p
	}
	active, err := s.Units.Active(ctx, unit)
	if err != nil {
		return problem(http.StatusInternalServerError, "%v", err)
	}
	if !active {
		return nil
	}
	if err := s.Units.Stop(ctx, unit); err != nil {
		return problem(http.StatusInternalServerError, "stop: %v", err)
	}
	op.StoppedUnits = append(op.StoppedUnits, unit)
	s.progress(op)
	return nil
}

// undo reverts the unit changes an operation made: units it started are
// stopped, units it stopped are started (clause 5.6.2.3 Rollback).
func (s *Server) undo(ctx context.Context, op *opOccRecord, pkg Package) *Problem {
	for i := len(op.StartedUnits) - 1; i >= 0; i-- {
		if err := s.Units.Stop(ctx, op.StartedUnits[i]); err != nil {
			return problem(http.StatusInternalServerError, "rollback stop: %v", err)
		}
		op.StartedUnits = op.StartedUnits[:i]
		s.progress(op)
	}
	for i := len(op.StoppedUnits) - 1; i >= 0; i-- {
		if err := s.Units.Start(ctx, op.StoppedUnits[i]); err != nil {
			return problem(http.StatusInternalServerError, "rollback start: %v", err)
		}
		op.StoppedUnits = op.StoppedUnits[:i]
		s.progress(op)
	}
	op.AffectedVnfcs = nil
	return nil
}

func affected(pkg Package, vdus []VDU, changeType string) []affectedVnfcRecord {
	out := make([]affectedVnfcRecord, 0, len(vdus))
	for _, vdu := range vdus {
		out = append(out, affectedVnfcRecord{ID: vdu.VduID, VduID: vdu.VduID, Unit: vdu.Vendor.ServiceUnit, ChangeType: changeType})
	}
	return out
}

// ───── Staging (vendor realization) ───────────────────────────────────

// stageVdu stages both files of a VDU from the package: the O1 datastore
// then the startup configuration, each only if its destination is missing
// (initialize-missing). The files are copied as the package carries
// them; per-instance values reach the NF over O1 (the SMO's day-0 O1
// delta), never through the deployment manager.
func stageVdu(pkg Package, vdu VDU) error {
	if err := stageFile(pkg.FilePath(vdu.Vendor.O1Datastore.File), vdu.Vendor.O1Datastore.Destination); err != nil {
		return fmt.Errorf("o1Datastore: %w", err)
	}
	if err := stageFile(pkg.FilePath(vdu.Vendor.StartupConfiguration.File), vdu.Vendor.StartupConfiguration.Destination); err != nil {
		return fmt.Errorf("startupConfiguration: %w", err)
	}
	return nil
}

func stageFile(source, destination string) error {
	destinationInfo, destinationErr := os.Lstat(destination)
	if destinationErr == nil {
		if !destinationInfo.Mode().IsRegular() || destinationInfo.Mode()&os.ModeSymlink != 0 {
			return errors.New("destination must be a regular non-symbolic-link file")
		}
		return nil
	} else if !errors.Is(destinationErr, os.ErrNotExist) {
		return destinationErr
	}
	directory := filepath.Dir(destination)
	directoryInfo, err := os.Lstat(directory)
	if err != nil || !directoryInfo.IsDir() || directoryInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("destination parent must be an existing non-symbolic-link directory")
	}
	body, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return atomicWriteFile(directory, destination, body)
}

// ───── Records ────────────────────────────────────────────────────────

func (s *Server) vnfInstanceLocked(id string) (vnfInstanceRecord, error) {
	var record vnfInstanceRecord
	err := s.store.read(collectionVnfInstances, id, &record)
	if errors.Is(err, os.ErrNotExist) {
		return vnfInstanceRecord{}, notFound("VNF instance %s does not exist", id)
	}
	if err != nil {
		return vnfInstanceRecord{}, err
	}
	if record.SchemaVersion != vnfInstanceSchemaVersion || record.ID != id {
		return vnfInstanceRecord{}, errors.New("VNF instance " + id + ": schema or identity mismatch")
	}
	if _, ok := s.Packages[record.VnfdID]; !ok {
		return vnfInstanceRecord{}, errors.New("VNF instance " + id + " references VNFD " + record.VnfdID + ", which is no longer on-boarded")
	}
	return record, nil
}

func (s *Server) vnfInstanceRecords() ([]vnfInstanceRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, err := s.store.ids(collectionVnfInstances)
	if err != nil {
		return nil, err
	}
	out := make([]vnfInstanceRecord, 0, len(ids))
	for _, id := range ids {
		record, err := s.vnfInstanceLocked(id)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// ───── Representations ────────────────────────────────────────────────

// setJSON assigns a JSON-shaped value to a field whose Go type is an
// anonymous struct of the generated representation.
func setJSON(destination any, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, destination)
}

func link(href string) vnflcm.Link { return vnflcm.Link{Href: href} }

// vnfInstanceRepresentation builds the VnfInstance (Table 5.5.2.2-1) of a
// record from the package and the live unit state.
func (s *Server) vnfInstanceRepresentation(ctx context.Context, record vnfInstanceRecord) (vnflcm.VnfInstance, error) {
	pkg := s.Packages[record.VnfdID]
	self := s.vnflcmRoot() + "/vnf_instances/" + record.ID
	instance := vnflcm.VnfInstance{Id: record.ID, VnfdId: record.VnfdID, VnfProvider: pkg.VnfProvider, VnfProductName: pkg.VnfProductName,
		VnfSoftwareVersion: pkg.VnfSoftwareVersion, VnfdVersion: pkg.VnfdVersion, InstantiationState: vnflcm.VnfInstanceInstantiationState(record.InstantiationState),
		VnfInstanceName: record.VnfInstanceName, VnfInstanceDescription: record.VnfInstanceDescription}
	if record.Metadata != nil {
		metadata := vnflcm.KeyValuePairs(record.Metadata)
		instance.Metadata = &metadata
	}
	links := map[string]any{"self": link(self)}
	if record.InstantiationState == notInstantiated {
		links["instantiate"] = link(self + "/" + taskInstantiate)
	} else {
		links["terminate"] = link(self + "/" + taskTerminate)
		links["heal"] = link(self + "/" + taskHeal)
		vnfcs := make([]vnflcm.VnfcResourceInfo, 0, len(pkg.Vdus))
		for _, vdu := range pkg.SortedVdus() {
			units := vduUnits(vdu)
			active := 0
			for _, unit := range units {
				isActive, err := s.Units.Active(ctx, unit)
				if err != nil {
					return vnflcm.VnfInstance{}, err
				}
				if isActive {
					active++
				}
			}
			configuration := configurationMissing
			if regularFileExists(vdu.Vendor.O1Datastore.Destination) && regularFileExists(vdu.Vendor.StartupConfiguration.Destination) {
				configuration = configurationInstalled
			}
			metadata := vnflcm.KeyValuePairs{metadataVendor: map[string]any{
				metadataServiceUnits: units, metadataUnitsActive: active, metadataUnitsTotal: len(units), metadataConfiguration: configuration}}
			vnfcs = append(vnfcs, vnflcm.VnfcResourceInfo{Id: vdu.VduID, VduId: vdu.VduID, ComputeResource: vnflcm.ResourceHandle{ResourceId: vdu.Vendor.ServiceUnit}, Metadata: &metadata})
		}
		extCps := make([]vnflcm.VnfExtCpInfo, 0, len(pkg.ExtCps))
		for _, cp := range pkg.ExtCps {
			var v4, v6 []vnflcm.IpAddress
			for _, address := range cp.IPAddresses {
				if parsed := net.ParseIP(address); parsed != nil && parsed.To4() != nil {
					v4 = append(v4, address)
				} else {
					v6 = append(v6, address)
				}
			}
			var items []vnflcm.IpOverEthernetAddressInfo_IpAddresses_Item
			if len(v4) > 0 {
				addresses := v4
				items = append(items, vnflcm.IpOverEthernetAddressInfo_IpAddresses_Item{Type: vnflcm.IpOverEthernetAddressInfoIpAddressesTypeIPV4, Addresses: &addresses})
			}
			if len(v6) > 0 {
				addresses := v6
				items = append(items, vnflcm.IpOverEthernetAddressInfo_IpAddresses_Item{Type: vnflcm.IpOverEthernetAddressInfoIpAddressesTypeIPV6, Addresses: &addresses})
			}
			extCps = append(extCps, vnflcm.VnfExtCpInfo{Id: cp.CpdID, CpdId: cp.CpdID, CpConfigId: cp.CpConfigID,
				CpProtocolInfo: []vnflcm.CpProtocolInfo{{LayerProtocol: vnflcm.CpProtocolInfoLayerProtocolIPOVERETHERNET, IpOverEthernet: &vnflcm.IpOverEthernetAddressInfo{IpAddresses: &items}}}})
		}
		info := map[string]any{"flavourId": record.FlavourID, "vnfState": record.VnfState, "extCpInfo": extCps, "vnfcResourceInfo": vnfcs}
		if err := setJSON(&instance.InstantiatedVnfInfo, info); err != nil {
			return vnflcm.VnfInstance{}, err
		}
	}
	if err := setJSON(&instance.UnderscoreLinks, links); err != nil {
		return vnflcm.VnfInstance{}, err
	}
	return instance, nil
}

// opOccRepresentation builds the VnfLcmOpOcc (Table 5.5.2.13-1).
func (s *Server) opOccRepresentation(op opOccRecord) vnflcm.VnfLcmOpOcc {
	self := s.vnflcmRoot() + "/vnf_lcm_op_occs/" + op.ID
	out := vnflcm.VnfLcmOpOcc{Id: op.ID, OperationState: vnflcm.LcmOperationStateType(op.OperationState), StateEnteredTime: op.StateEnteredTime,
		StartTime: op.StartTime, VnfInstanceId: op.VnfInstanceID, Operation: vnflcm.LcmOperationType(op.Operation),
		IsAutomaticInvocation: false, IsCancelPending: op.IsCancelPending}
	if op.CancelMode != nil {
		mode := vnflcm.CancelModeType(*op.CancelMode)
		out.CancelMode = &mode
	}
	if len(op.OperationParams) > 0 {
		var params map[string]any
		if json.Unmarshal(op.OperationParams, &params) == nil {
			out.OperationParams = &params
		}
	}
	if op.Error != nil {
		out.Error = &vnflcm.ProblemDetails{Status: op.Error.Status, Detail: op.Error.Detail, Title: &op.Error.Title}
	}
	if len(op.AffectedVnfcs) > 0 {
		vnfcs := make([]vnflcm.AffectedVnfc, 0, len(op.AffectedVnfcs))
		for _, vnfc := range op.AffectedVnfcs {
			vnfcs = append(vnfcs, vnflcm.AffectedVnfc{Id: vnfc.ID, VduId: vnfc.VduID, ChangeType: vnflcm.AffectedVnfcChangeType(vnfc.ChangeType), ComputeResource: vnflcm.ResourceHandle{ResourceId: vnfc.Unit}})
		}
		_ = setJSON(&out.ResourceChanges, map[string]any{"affectedVnfcs": vnfcs})
	}
	if len(op.ChangedInfo) > 0 {
		var changed vnflcm.VnfInfoModifications
		if json.Unmarshal(op.ChangedInfo, &changed) == nil {
			out.ChangedInfo = &changed
		}
	}
	links := map[string]any{"self": link(self), "vnfInstance": link(s.vnflcmRoot() + "/vnf_instances/" + op.VnfInstanceID)}
	switch {
	case op.OperationState == string(vnflcm.FAILEDTEMP):
		links[actionRetry] = link(self + "/" + actionRetry)
		links[actionRollback] = link(self + "/" + actionRollback)
		links[actionFail] = link(self + "/" + actionFail)
	case isTransient(op.OperationState):
		links[actionCancel] = link(self + "/" + actionCancel)
	}
	_ = setJSON(&out.UnderscoreLinks, links)
	return out
}

// ───── Subscriptions (clauses 5.4.18, 5.4.19) and notifications (5.4.20) ─

func (s *Server) serveLccnSubscriptions(w http.ResponseWriter, r *http.Request, parts []string) {
	switch len(parts) {
	case 0:
		switch r.Method {
		case http.MethodGet:
			s.mu.Lock()
			records, err := s.lccnSubscriptionsLocked()
			s.mu.Unlock()
			if err != nil {
				writeError(w, r, err)
				return
			}
			query, p := parseListQuery(r.URL.Query(), false)
			if p != nil {
				writeProblem(w, r, p)
				return
			}
			resources := make([]any, 0, len(records))
			for _, record := range records {
				resources = append(resources, s.lccnSubscriptionRepresentation(record))
			}
			out, p := query.run(resources, s.Config.Vendor.MaxQueryResultEntries, nil, nil)
			if p != nil {
				writeProblem(w, r, p)
				return
			}
			writeJSON(w, http.StatusOK, out)
		case http.MethodPost:
			s.createLccnSubscription(w, r)
		default:
			methodNotAllowed(w, r, http.MethodGet, http.MethodPost)
		}
	case 1:
		s.mu.Lock()
		record, err := s.lccnSubscriptionLocked(parts[0])
		s.mu.Unlock()
		if err != nil {
			writeError(w, r, err)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, s.lccnSubscriptionRepresentation(record))
		case http.MethodDelete:
			s.mu.Lock()
			err := s.store.delete(collectionLccnSubscriptions, parts[0])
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

// createLccnSubscription is POST /subscriptions (clause 5.4.18.3.1): the
// notification endpoint is tested with GET (204), a subscription with the
// same callbackUri and filter is not duplicated (303), verbosity defaults
// to FULL.
func (s *Server) createLccnSubscription(w http.ResponseWriter, r *http.Request) {
	var request vnflcm.LccnSubscriptionRequest
	if p := decodeBody(w, r, s.Config.Vendor.MaxBodyBytes, "application/json", &request); p != nil {
		writeProblem(w, r, p)
		return
	}
	if _, err := parseCallbackURL(request.CallbackUri); err != nil {
		writeProblem(w, r, badRequest("callbackUri: %v", err))
		return
	}
	if request.Authentication != nil {
		writeProblem(w, r, unprocessable("this DMS authenticates notifications with the deployment policy's bearer token; subscription-specific authentication is not supported"))
		return
	}
	verbosity := vnflcm.FULL
	if request.Verbosity != nil {
		switch *request.Verbosity {
		case vnflcm.FULL, vnflcm.SHORT:
			verbosity = *request.Verbosity
		default:
			writeProblem(w, r, badRequest("verbosity %q is not FULL or SHORT", *request.Verbosity))
			return
		}
	}
	var filter json.RawMessage
	if request.Filter != nil {
		if p := validateLccnFilter(*request.Filter); p != nil {
			writeProblem(w, r, p)
			return
		}
		encoded, err := json.Marshal(request.Filter)
		if err != nil {
			writeError(w, r, err)
			return
		}
		filter = encoded
	}
	s.mu.Lock()
	existing, err := s.lccnSubscriptionsLocked()
	s.mu.Unlock()
	if err != nil {
		writeError(w, r, err)
		return
	}
	for _, record := range existing {
		if record.CallbackURI == request.CallbackUri && string(record.Filter) == string(filter) {
			w.Header().Set("Location", s.vnflcmRoot()+"/subscriptions/"+record.ID)
			w.WriteHeader(http.StatusSeeOther)
			return
		}
	}
	testCtx, cancel := context.WithTimeout(r.Context(), s.Durations.Callback)
	defer cancel()
	if err := s.Sender.Test(testCtx, request.CallbackUri); err != nil {
		writeProblem(w, r, unprocessable("the notification endpoint test failed (clause 5.4.20.3.2): %v", err))
		return
	}
	id, err := randomID()
	if err != nil {
		writeError(w, r, err)
		return
	}
	record := lccnSubscriptionRecord{SchemaVersion: lccnSubscriptionSchemaVersion, ID: id, CallbackURI: request.CallbackUri, Filter: filter, Verbosity: string(verbosity), CreatedAt: s.now()}
	s.mu.Lock()
	err = s.store.write(collectionLccnSubscriptions, id, record)
	s.mu.Unlock()
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Location", s.vnflcmRoot()+"/subscriptions/"+id)
	writeJSON(w, http.StatusCreated, s.lccnSubscriptionRepresentation(record))
}

// validateLccnFilter enforces Table 5.5.3.12-1: operationTypes and
// operationStates only with notificationTypes containing
// VnfLcmOperationOccurrenceNotification.
func validateLccnFilter(filter vnflcm.LifecycleChangeNotificationsFilter) *Problem {
	hasOpOcc := false
	if filter.NotificationTypes != nil {
		for _, kind := range *filter.NotificationTypes {
			switch kind {
			case vnflcm.VnfLcmOperationOccurrenceNotification:
				hasOpOcc = true
			case vnflcm.VnfIdentifierCreationNotification, vnflcm.VnfIdentifierDeletionNotification:
			default:
				return badRequest("filter.notificationTypes %q is not a notification type of this API", kind)
			}
		}
	}
	if (filter.OperationTypes != nil || filter.OperationStates != nil) && !hasOpOcc {
		return badRequest("filter.operationTypes and filter.operationStates may be present only if notificationTypes contains VnfLcmOperationOccurrenceNotification")
	}
	return nil
}

func (s *Server) lccnSubscriptionRepresentation(record lccnSubscriptionRecord) vnflcm.LccnSubscription {
	out := vnflcm.LccnSubscription{Id: record.ID, CallbackUri: record.CallbackURI, Verbosity: vnflcm.LcmOpOccNotificationVerbosityType(record.Verbosity)}
	if len(record.Filter) > 0 {
		var filter vnflcm.LifecycleChangeNotificationsFilter
		if json.Unmarshal(record.Filter, &filter) == nil {
			out.Filter = &filter
		}
	}
	out.UnderscoreLinks.Self = link(s.vnflcmRoot() + "/subscriptions/" + record.ID)
	return out
}

func (s *Server) lccnSubscriptionLocked(id string) (lccnSubscriptionRecord, error) {
	var record lccnSubscriptionRecord
	err := s.store.read(collectionLccnSubscriptions, id, &record)
	if errors.Is(err, os.ErrNotExist) {
		return lccnSubscriptionRecord{}, notFound("subscription %s does not exist", id)
	}
	if err != nil {
		return lccnSubscriptionRecord{}, err
	}
	if record.SchemaVersion != lccnSubscriptionSchemaVersion || record.ID != id {
		return lccnSubscriptionRecord{}, errors.New("subscription " + id + ": schema or identity mismatch")
	}
	return record, nil
}

func (s *Server) lccnSubscriptionsLocked() ([]lccnSubscriptionRecord, error) {
	ids, err := s.store.ids(collectionLccnSubscriptions)
	if err != nil {
		return nil, err
	}
	out := make([]lccnSubscriptionRecord, 0, len(ids))
	for _, id := range ids {
		record, err := s.lccnSubscriptionLocked(id)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// subscriptionMatches applies a subscription's filter (Table 5.5.3.12-1)
// to a notification about an instance.
func subscriptionMatches(record lccnSubscriptionRecord, notificationType string, instance vnfInstanceRecord, pkg Package, operation, state string) bool {
	if len(record.Filter) == 0 {
		return true
	}
	var filter vnflcm.LifecycleChangeNotificationsFilter
	if err := json.Unmarshal(record.Filter, &filter); err != nil {
		return false
	}
	if filter.NotificationTypes != nil && !containsString(stringsOf(*filter.NotificationTypes), notificationType) {
		return false
	}
	if operation != "" && filter.OperationTypes != nil && !containsString(stringsOf(*filter.OperationTypes), operation) {
		return false
	}
	if state != "" && filter.OperationStates != nil && !containsString(stringsOf(*filter.OperationStates), state) {
		return false
	}
	if f := filter.VnfInstanceSubscriptionFilter; f != nil {
		if f.VnfdIds != nil && !containsString(*f.VnfdIds, instance.VnfdID) {
			return false
		}
		if f.VnfInstanceIds != nil && !containsString(*f.VnfInstanceIds, instance.ID) {
			return false
		}
		if f.VnfInstanceNames != nil && (instance.VnfInstanceName == nil || !containsString(*f.VnfInstanceNames, *instance.VnfInstanceName)) {
			return false
		}
		if f.VnfProductsFromProviders != nil {
			matched := false
			for _, provider := range *f.VnfProductsFromProviders {
				if provider.VnfProvider != pkg.VnfProvider {
					continue
				}
				if provider.VnfProducts == nil {
					matched = true
					break
				}
				for _, product := range *provider.VnfProducts {
					if product.VnfProductName != pkg.VnfProductName {
						continue
					}
					if product.Versions == nil {
						matched = true
						break
					}
					for _, version := range *product.Versions {
						if version.VnfSoftwareVersion != pkg.VnfSoftwareVersion {
							continue
						}
						if version.VnfdVersions == nil || containsString(*version.VnfdVersions, pkg.VnfdVersion) {
							matched = true
							break
						}
					}
				}
			}
			if !matched {
				return false
			}
		}
	}
	return true
}

func stringsOf[T ~string](values []T) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, string(value))
	}
	return out
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// notifyOperationLocked sends the VnfLcmOperationOccurrenceNotification
// (Table 5.5.2.17-1) of an operation occurrence state to every matching
// subscription.
func (s *Server) notifyOperationLocked(ctx context.Context, op opOccRecord, status lccn.VnfLcmOperationOccurrenceNotificationNotificationStatus) {
	subscriptions, err := s.lccnSubscriptionsLocked()
	if err != nil || len(subscriptions) == 0 {
		return
	}
	instance, err := s.vnfInstanceLocked(op.VnfInstanceID)
	if err != nil {
		return
	}
	pkg := s.Packages[instance.VnfdID]
	for _, subscription := range subscriptions {
		if !subscriptionMatches(subscription, string(lccn.VnfLcmOperationOccurrenceNotificationNotificationTypeVnfLcmOperationOccurrenceNotification), instance, pkg, op.Operation, op.OperationState) {
			continue
		}
		id, err := randomID()
		if err != nil {
			continue
		}
		verbosity := lccn.LcmOpOccNotificationVerbosityType(subscription.Verbosity)
		body := lccn.VnfLcmOperationOccurrenceNotification{Id: id, NotificationType: lccn.VnfLcmOperationOccurrenceNotificationNotificationTypeVnfLcmOperationOccurrenceNotification,
			SubscriptionId: subscription.ID, TimeStamp: s.now(), NotificationStatus: status, OperationState: lccn.LcmOperationStateType(op.OperationState),
			VnfInstanceId: op.VnfInstanceID, Operation: lccn.LcmOperationType(op.Operation), IsAutomaticInvocation: false, VnfLcmOpOccId: op.ID, Verbosity: &verbosity,
			UnderscoreLinks: lccn.LccnLinks{VnfInstance: lccn.NotificationLink{Href: s.vnflcmRoot() + "/vnf_instances/" + op.VnfInstanceID},
				Subscription: lccn.NotificationLink{Href: s.vnflcmRoot() + "/subscriptions/" + subscription.ID},
				VnfLcmOpOcc:  &lccn.NotificationLink{Href: s.vnflcmRoot() + "/vnf_lcm_op_occs/" + op.ID}}}
		if op.Error != nil {
			title := op.Error.Title
			body.Error = &lccn.ProblemDetails{Status: op.Error.Status, Detail: op.Error.Detail, Title: &title}
		}
		if status == lccn.RESULT && verbosity == lccn.FULL {
			if len(op.AffectedVnfcs) > 0 {
				vnfcs := make([]lccn.AffectedVnfc, 0, len(op.AffectedVnfcs))
				for _, vnfc := range op.AffectedVnfcs {
					vnfcs = append(vnfcs, lccn.AffectedVnfc{Id: vnfc.ID, VduId: vnfc.VduID, ChangeType: lccn.AffectedVnfcChangeType(vnfc.ChangeType), ComputeResource: lccn.ResourceHandle{ResourceId: vnfc.Unit}})
				}
				body.AffectedVnfcs = &vnfcs
			}
			if len(op.ChangedInfo) > 0 {
				var changed lccn.VnfInfoModifications
				if json.Unmarshal(op.ChangedInfo, &changed) == nil {
					body.ChangedInfo = &changed
				}
			}
		}
		s.deliver(ctx, subscription.CallbackURI, body)
	}
}

// notifyIdentifier sends VnfIdentifierCreationNotification or
// VnfIdentifierDeletionNotification (Tables 5.5.2.18-1, 5.5.2.19-1).
func (s *Server) notifyIdentifier(ctx context.Context, instance vnfInstanceRecord, created bool) {
	s.mu.Lock()
	subscriptions, err := s.lccnSubscriptionsLocked()
	s.mu.Unlock()
	if err != nil || len(subscriptions) == 0 {
		return
	}
	pkg := s.Packages[instance.VnfdID]
	kind := string(lccn.VnfIdentifierDeletionNotificationNotificationTypeVnfIdentifierDeletionNotification)
	if created {
		kind = string(lccn.VnfIdentifierCreationNotificationNotificationTypeVnfIdentifierCreationNotification)
	}
	for _, subscription := range subscriptions {
		if !subscriptionMatches(subscription, kind, instance, pkg, "", "") {
			continue
		}
		id, err := randomID()
		if err != nil {
			continue
		}
		links := lccn.LccnLinks{VnfInstance: lccn.NotificationLink{Href: s.vnflcmRoot() + "/vnf_instances/" + instance.ID},
			Subscription: lccn.NotificationLink{Href: s.vnflcmRoot() + "/subscriptions/" + subscription.ID}}
		if created {
			s.deliver(ctx, subscription.CallbackURI, lccn.VnfIdentifierCreationNotification{Id: id, NotificationType: lccn.VnfIdentifierCreationNotificationNotificationTypeVnfIdentifierCreationNotification,
				SubscriptionId: subscription.ID, TimeStamp: s.now(), VnfInstanceId: instance.ID, UnderscoreLinks: links})
		} else {
			s.deliver(ctx, subscription.CallbackURI, lccn.VnfIdentifierDeletionNotification{Id: id, NotificationType: lccn.VnfIdentifierDeletionNotificationNotificationTypeVnfIdentifierDeletionNotification,
				SubscriptionId: subscription.ID, TimeStamp: s.now(), VnfInstanceId: instance.ID, UnderscoreLinks: links})
		}
	}
}
