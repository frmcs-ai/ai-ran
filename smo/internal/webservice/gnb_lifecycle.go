// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"

	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

var topologyFormFields = func() map[string]struct{} {
	out := map[string]struct{}{
		"action": {}, "csrf_token": {}, "expected_revision": {},
		"id": {}, "id_length": {}, "mcc": {}, "mnc": {}, "user_label": {},
		"ric_enabled":           {},
		"deployment_manager_id": {}, "vnfd_id": {}, "desired_run_state": {},
	}
	for _, prefix := range []string{"cu_cp", "cu_up", "du", "ric"} {
		for _, suffix := range []string{"name", "managed_element_id", "function_id"} {
			out[prefix+"_"+suffix] = struct{}{}
		}
	}
	for _, spec := range gnbComponentRoles {
		out[spec.prefix+"_o1_document"] = struct{}{}
	}
	return out
}()

var topologyDeleteFormFields = map[string]struct{}{
	"csrf_token": {}, "confirm_id": {}, "expected_revision": {},
}

func (s *Server) handleGNBCreateForm(w http.ResponseWriter, r *http.Request) {
	if !s.canManageTopology() {
		http.Error(w, "topology management requires authenticated mode", http.StatusForbidden)
		return
	}
	gnb := topology.GNB{Lifecycle: topology.LifecycleDraft, DesiredRunState: topology.DesiredStopped,
		PLMNs: []topology.PLMN{}, CUUPComponents: []string{}, DUComponents: []string{}, RICComponents: []string{},
		DeploymentManagerID: strings.TrimSpace(r.URL.Query().Get("deploymentManagerId")),
		VnfdID:              strings.TrimSpace(r.URL.Query().Get("vnfdId"))}
	var components []topology.Component
	if gnb.DeploymentManagerID != "" && gnb.VnfdID != "" {
		if s.deps.NfDeployment == nil {
			http.Error(w, "NF deployment is not configured", http.StatusServiceUnavailable)
			return
		}
		pkg, err := s.deps.NfDeployment.Package(gnb.VnfdID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		gnb, components, err = candidateFromPackage(gnb, pkg)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
	}
	s.renderTopologyForm(w, r, false, gnb, components, nil)
}

func (s *Server) handleGNBEditForm(w http.ResponseWriter, r *http.Request) {
	if !s.canManageTopology() {
		http.Error(w, "topology management requires authenticated mode", http.StatusForbidden)
		return
	}
	document := s.deps.Topology.Snapshot()
	gnb, ok := findTopologyGNB(document, chi.URLParam(r, "id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	components, err := topologyComponents(document, gnb)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if len(gnb.CUUPComponents) != 1 || len(gnb.DUComponents) != 1 || len(gnb.RICComponents) > 1 {
		http.Error(w, "this topology uses component multiplicity not supported by the single-component editor", http.StatusConflict)
		return
	}
	s.renderTopologyForm(w, r, true, gnb, components, nil)
}

func (s *Server) handleGNBCreate(w http.ResponseWriter, r *http.Request) {
	s.handleGNBMutation(w, r, false)
}

func (s *Server) handleGNBEdit(w http.ResponseWriter, r *http.Request) {
	s.handleGNBMutation(w, r, true)
}

func (s *Server) handleGNBMutation(w http.ResponseWriter, r *http.Request, isEdit bool) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.TopologyFormMaxBytes)
	if !s.requireTopologyMutator(w, r) {
		return
	}
	if err := parseStrictTopologyForm(r); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.validateTopologyCSRF(r); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	document := s.deps.Topology.Snapshot()
	expected, err := parseTopologyRevision(r.PostFormValue("expected_revision"))
	if err != nil {
		s.renderPostedTopologyError(w, r, isEdit, http.StatusBadRequest, err)
		return
	}
	action := r.PostFormValue("action")
	if action != "save-draft" && action != "validate" {
		s.renderPostedTopologyError(w, r, isEdit, http.StatusBadRequest, errors.New("action must be save-draft or validate"))
		return
	}
	gnb, components, err := topologyCandidateFromForm(r)
	if err != nil {
		s.renderPostedTopologyError(w, r, isEdit, http.StatusUnprocessableEntity, err)
		return
	}
	for i := range components {
		if err := s.resolveComponent(&components[i]); err != nil {
			// A draft may be saved before the NF exists: the O-RAN order is
			// deploy over O2 first, then the NF registers, then validate.
			if action == "save-draft" && errors.Is(err, errNotAnnounced) {
				continue
			}
			s.renderPostedTopologyError(w, r, isEdit, http.StatusUnprocessableEntity, fmt.Errorf("%s: %w", components[i].ID, err))
			return
		}
	}
	if s.deps.NfDeployment == nil {
		s.renderPostedTopologyError(w, r, isEdit, http.StatusServiceUnavailable, errors.New("NF deployment is not configured"))
		return
	}
	pkg, err := s.deps.NfDeployment.Package(gnb.VnfdID)
	if err != nil {
		s.renderPostedTopologyError(w, r, isEdit, http.StatusUnprocessableEntity, fmt.Errorf("VNF package: %w", err))
		return
	}
	day0Docs, err := s.day0O1DocumentsFromForm(r, pkg, components)
	if err != nil {
		s.renderPostedTopologyError(w, r, isEdit, http.StatusUnprocessableEntity, err)
		return
	}

	routeID := chi.URLParam(r, "id")
	before, existed := findTopologyGNB(document, gnb.ID)
	if isEdit {
		if routeID == "" || gnb.ID != routeID {
			s.renderPostedTopologyError(w, r, true, http.StatusBadRequest, errors.New("gNB identity does not match the edit route"))
			return
		}
		if !existed {
			http.NotFound(w, r)
			return
		}
		if gnb.IDLength != before.IDLength {
			s.renderPostedTopologyError(w, r, true, http.StatusConflict, errors.New("gNB ID length is immutable after registration"))
			return
		}
		if gnb.DeploymentManagerID != before.DeploymentManagerID || gnb.VnfdID != before.VnfdID {
			s.renderPostedTopologyError(w, r, true, http.StatusConflict, errors.New("deployment manager and VNFD are immutable after registration"))
			return
		}
		if gnb.DesiredRunState != before.DesiredRunState {
			s.renderPostedTopologyError(w, r, true, http.StatusConflict, errors.New("start and stop actions exclusively own desired run state"))
			return
		}
		if before.Lifecycle == topology.LifecycleActive && action == "save-draft" {
			s.renderPostedTopologyError(w, r, true, http.StatusConflict, errors.New("an active gNB cannot be demoted to a draft; validate and commit its changes atomically"))
			return
		}
	} else if existed {
		s.renderPostedTopologyError(w, r, false, http.StatusConflict, fmt.Errorf("gNB %s is already registered", gnb.ID))
		return
	}
	if !isEdit && gnb.DesiredRunState != topology.DesiredStopped {
		s.renderPostedTopologyError(w, r, false, http.StatusUnprocessableEntity, errors.New("a new gNB must be created stopped"))
		return
	}
	if expected != document.Revision {
		s.renderPostedTopologyError(w, r, isEdit, http.StatusConflict,
			fmt.Errorf("topology revision changed: submitted %d, current %d; reload before retrying", expected, document.Revision))
		return
	}
	if err := rejectSharedRICRewrite(document, gnb.ID, components); err != nil {
		s.renderPostedTopologyError(w, r, isEdit, http.StatusConflict, err)
		return
	}

	if action == "validate" {
		if s.deps.TopologyPreflight == nil {
			s.renderPostedTopologyError(w, r, isEdit, http.StatusServiceUnavailable, errors.New("topology preflight is not configured"))
			return
		}
		gnb.Lifecycle = topology.LifecycleActive
		if err := candidateDocumentValidate(document, gnb, components); err != nil {
			s.renderPostedTopologyError(w, r, isEdit, http.StatusUnprocessableEntity, err)
			return
		}
		if err := s.deps.TopologyPreflight.Validate(r.Context(), gnb, components); err != nil {
			s.renderPostedTopologyError(w, r, isEdit, http.StatusBadGateway, fmt.Errorf("activation preflight failed: %w", err))
			return
		}
	} else {
		gnb.Lifecycle = topology.LifecycleDraft
		if err := candidateDocumentValidate(document, gnb, components); err != nil {
			s.renderPostedTopologyError(w, r, isEdit, http.StatusUnprocessableEntity, err)
			return
		}
	}

	if err := s.storeDay0O1Documents(r, day0Docs); err != nil {
		s.rollbackDay0O1Documents(r, day0Docs)
		s.renderPostedTopologyError(w, r, isEdit, http.StatusConflict, err)
		return
	}
	after, err := s.deps.Topology.ApplyGNB(expected, gnb, components)
	if err != nil {
		var convergence *TopologyConvergencePendingError
		if errors.As(err, &convergence) {
			s.recordTopologyAudit(r, mutationAction(existed), gnb.ID, before, gnb, "pending", err)
			s.log.Warnf("[topology] committed gNB=%s lifecycle=%s revision=%d; runtime convergence pending: %v",
				gnb.ID, gnb.Lifecycle, convergence.Revision, convergence.Err)
			http.Redirect(w, r, "/gnb/"+gnb.ID, http.StatusSeeOther)
			return
		}
		s.rollbackDay0O1Documents(r, day0Docs)
		status := http.StatusInternalServerError
		if errors.Is(err, topology.ErrRevisionConflict) {
			status = http.StatusConflict
		}
		s.recordTopologyAudit(r, mutationAction(existed), gnb.ID, before, gnb, "error", err)
		s.renderPostedTopologyError(w, r, isEdit, status, err)
		return
	}
	s.recordTopologyAudit(r, mutationAction(existed), gnb.ID, before, gnb, "ok", nil)
	s.log.Infof("[topology] committed gNB=%s lifecycle=%s revision=%d", gnb.ID, gnb.Lifecycle, after.Revision)
	http.Redirect(w, r, "/gnb/"+gnb.ID, http.StatusSeeOther)
}

func (s *Server) handleGNBDeleteForm(w http.ResponseWriter, r *http.Request) {
	if !s.canManageTopology() {
		http.Error(w, "topology management requires authenticated mode", http.StatusForbidden)
		return
	}
	document := s.deps.Topology.Snapshot()
	gnb, ok := findTopologyGNB(document, chi.URLParam(r, "id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	token, err := s.issueTopologyCSRF(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	blockers := s.topologyDeleteBlockers(gnb)
	s.render(w, "gnb_delete.html", "gnb", pongo2.Context{
		"gnb_id": gnb.ID, "user_label": gnb.Label,
		"expected_revision": strconv.FormatUint(document.Revision, 10),
		"csrf_token":        token, "blockers": blockers,
		"impacts": []map[string]any{
			{"title": "Logical gNB relationship", "detail": "The desired registration is removed.", "count": 1},
			{"title": "Exclusive CU/DU components", "detail": "Its CU-CP, CU-UP, and DU runtime projections are disconnected.", "count": 1 + len(gnb.CUUPComponents) + len(gnb.DUComponents)},
			{"title": "Shared Near-RT RIC", "detail": "The association is removed; shared RIC inventory is retained.", "count": len(gnb.RICComponents)},
		},
	})
}

func (s *Server) handleGNBDelete(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.TopologyDeleteFormMaxBytes)
	if !s.requireTopologyMutator(w, r) {
		return
	}
	if err := parseStrictTopologyDeleteForm(r); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.validateTopologyCSRF(r); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	id := chi.URLParam(r, "id")
	if values := r.PostForm["confirm_id"]; len(values) != 1 || values[0] != id {
		http.Error(w, "gNB confirmation does not match", http.StatusBadRequest)
		return
	}
	expected, err := parseTopologyRevision(r.PostFormValue("expected_revision"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	document := s.deps.Topology.Snapshot()
	gnb, ok := findTopologyGNB(document, id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if blockers := s.topologyDeleteBlockers(gnb); len(blockers) > 0 {
		http.Error(w, "gNB deletion is blocked by dependent desired state", http.StatusConflict)
		return
	}
	if _, err := s.deps.Topology.DeleteGNB(expected, id); err != nil {
		var convergence *TopologyConvergencePendingError
		if errors.As(err, &convergence) {
			s.recordTopologyAudit(r, "delete", id, gnb, topology.GNB{}, "pending", err)
			s.log.Warnf("[topology] deleted gNB=%s at revision=%d; runtime convergence pending: %v",
				id, convergence.Revision, convergence.Err)
			http.Redirect(w, r, "/gnb/", http.StatusSeeOther)
			return
		}
		status := http.StatusInternalServerError
		if errors.Is(err, topology.ErrRevisionConflict) {
			status = http.StatusConflict
		}
		s.recordTopologyAudit(r, "delete", id, gnb, topology.GNB{}, "error", err)
		http.Error(w, err.Error(), status)
		return
	}
	s.recordTopologyAudit(r, "delete", id, gnb, topology.GNB{}, "ok", nil)
	http.Redirect(w, r, "/gnb/", http.StatusSeeOther)
}

func parseStrictTopologyForm(r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	for key, values := range r.PostForm {
		if _, ok := topologyFormFields[key]; !ok {
			return fmt.Errorf("unexpected form field %q", key)
		}
		if len(values) != 1 {
			return fmt.Errorf("form field %q must occur exactly once", key)
		}
	}
	return nil
}

func parseStrictTopologyDeleteForm(r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	for key := range r.PostForm {
		if _, ok := topologyDeleteFormFields[key]; !ok {
			return fmt.Errorf("unexpected form field %q", key)
		}
	}
	for key := range topologyDeleteFormFields {
		if values := r.PostForm[key]; len(values) != 1 {
			return fmt.Errorf("form field %q must occur exactly once", key)
		}
	}
	return nil
}

func topologyCandidateFromForm(r *http.Request) (topology.GNB, []topology.Component, error) {
	idLength, err := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("id_length")), 10, 32)
	if err != nil {
		return topology.GNB{}, nil, errors.New("id_length must be a decimal integer")
	}
	gnb := topology.GNB{
		ID: strings.TrimSpace(r.PostFormValue("id")), IDLength: int32(idLength),
		Label:          strings.TrimSpace(r.PostFormValue("user_label")),
		PLMNs:          []topology.PLMN{{MCC: strings.TrimSpace(r.PostFormValue("mcc")), MNC: strings.TrimSpace(r.PostFormValue("mnc"))}},
		CUUPComponents: []string{}, DUComponents: []string{}, RICComponents: []string{},
		DeploymentManagerID: strings.TrimSpace(r.PostFormValue("deployment_manager_id")),
		VnfdID:              strings.TrimSpace(r.PostFormValue("vnfd_id")),
		DesiredRunState:     topology.DesiredRunState(strings.TrimSpace(r.PostFormValue("desired_run_state"))),
	}
	specs := []struct {
		prefix string
		role   topology.Role
	}{
		{"cu_cp", topology.RoleOCUCP}, {"cu_up", topology.RoleOCUUP}, {"du", topology.RoleODU},
	}
	components := make([]topology.Component, 0, 4)
	for _, spec := range specs {
		component := topologyComponentFromForm(r, spec.prefix, spec.role)
		components = append(components, component)
		switch spec.role {
		case topology.RoleOCUCP:
			gnb.CUCPComponent = component.ID
		case topology.RoleOCUUP:
			gnb.CUUPComponents = append(gnb.CUUPComponents, component.ID)
		case topology.RoleODU:
			gnb.DUComponents = append(gnb.DUComponents, component.ID)
		}
	}
	if r.PostFormValue("ric_enabled") == "true" {
		component := topologyComponentFromForm(r, "ric", topology.RoleRIC)
		components = append(components, component)
		gnb.RICComponents = append(gnb.RICComponents, component.ID)
	}
	return gnb, components, nil
}

// topologyComponentFromForm reads a component's identity. Its endpoints
// and credentials are never typed: they come from the NF's
// notifyO1Registration and the SMO's O1 access policy (resolveComponent).
func topologyComponentFromForm(r *http.Request, prefix string, role topology.Role) topology.Component {
	value := func(name string) string { return strings.TrimSpace(r.PostFormValue(prefix + "_" + name)) }
	scope := topology.ScopeGNB
	if role == topology.RoleRIC {
		scope = topology.ScopeRICDomain
	}
	return topology.Component{
		ID: value("name"), Role: role,
		ExpectedFunction: topology.ManagedFunctionIdentity{
			ManagedElementID: value("managed_element_id"), FunctionID: value("function_id"),
		},
		Observability: topology.ObservabilityEndpoint{Scope: scope},
	}
}

// errNotAnnounced marks a component whose NF has not registered yet.
var errNotAnnounced = errors.New("has not sent notifyO1Registration to this SMO; deploy the gNB over O2 and wait for the NF to register")

// resolveComponent fills a component's O1 endpoint, vendor surface
// endpoints and credentials from the NF's notifyO1Registration (looked
// up by systemDN = ManagedElement=<managed element id>) and the SMO's O1
// access policy. An NF that has not announced itself cannot be
// registered.
func (s *Server) resolveComponent(component *topology.Component) error {
	if s.deps.O1Registrations == nil {
		return errors.New("O1 registration receiver is not configured on this SMO; NFs cannot announce themselves")
	}
	systemDN := o1registration.SystemDN(component.ExpectedFunction.ManagedElementID)
	registration, ok := s.deps.O1Registrations.Lookup(systemDN)
	if !ok {
		return fmt.Errorf("%s %w", systemDN, errNotAnnounced)
	}
	notification := registration.Notification
	port, ok := notification.Attribute(o1registration.AttrNetconfPort)
	if !ok {
		return fmt.Errorf("%s announced no %s", systemDN, o1registration.AttrNetconfPort)
	}
	hostKey, ok := notification.Attribute(o1registration.AttrNetconfSSHHostKey)
	if !ok {
		return fmt.Errorf("%s announced no %s", systemDN, o1registration.AttrNetconfSSHHostKey)
	}
	access := s.deps.O1Access
	policy, ok := access.NFs[component.ExpectedFunction.ManagedElementID]
	if !ok {
		return fmt.Errorf("%s registered but the SMO has no o1.access.nfs entry for ManagedElement %q", systemDN, component.ExpectedFunction.ManagedElementID)
	}
	component.O1 = topology.O1Endpoint{
		Address: net.JoinHostPort(notification.OamIPAddress, port), Username: access.Username,
		AuthMode: topology.AuthMode(access.AuthMode), PasswordFile: access.PasswordFile, PrivateKeyFile: access.PrivateKeyFile,
		HostKey: hostKey,
	}
	// Vendor surfaces are whatever the NF announced; which of them a role
	// must have is the topology model's rule, not this resolver's.
	snapshot, _ := notification.Attribute(o1registration.AttrVendorObservabilitySnapshotURL)
	effective, _ := notification.Attribute(o1registration.AttrVendorEffectiveConfigURL)
	instance, _ := notification.Attribute(o1registration.AttrVendorEffectiveConfigInstance)
	localConfig, _ := notification.Attribute(o1registration.AttrVendorLocalConfigURL)
	component.Observability = topology.ObservabilityEndpoint{
		Scope: component.Observability.Scope, SnapshotURL: snapshot, EffectiveConfigURL: effective, EffectiveConfigInstance: instance,
		AuthMode: topology.ObservabilityAuthMode(policy.ObservabilityAuthMode), BearerTokenFile: policy.ObservabilityBearerTokenFile,
	}
	if (localConfig == "") != (policy.LocalConfigMaintenanceCredentialFile == "") {
		return fmt.Errorf("%s announces local configuration editor %q but o1.access.nfs.%s.local_config_maintenance_credential_file is %q; the policy must name a credential exactly when the NF announces an editor",
			systemDN, localConfig, component.ExpectedFunction.ManagedElementID, policy.LocalConfigMaintenanceCredentialFile)
	}
	component.LocalOperator = topology.LocalOperatorEndpoint{URL: localConfig, MaintenanceCredentialFile: policy.LocalConfigMaintenanceCredentialFile}
	return nil
}

// registrationPrefixes are the form prefixes whose ManagedElement is
// resolved against the received registrations.
var registrationPrefixes = []string{"cu_cp", "cu_up", "du", "ric"}

// registrationContext renders what the NF announced for one component.
func (s *Server) registrationContext(ctx pongo2.Context, prefix, managedElementID string) {
	if s.deps.O1Registrations == nil || managedElementID == "" {
		return
	}
	registration, ok := s.deps.O1Registrations.Lookup(o1registration.SystemDN(managedElementID))
	if !ok {
		ctx[prefix+"_registration_missing"] = true
		return
	}
	n := registration.Notification
	port, _ := n.Attribute(o1registration.AttrNetconfPort)
	attributes := make([]map[string]string, 0, len(n.AdditionalInformation))
	for _, pair := range n.AdditionalInformation {
		attributes = append(attributes, map[string]string{"name": pair.AttributeName, "value": pair.AttributeValue})
	}
	ctx[prefix+"_registration"] = map[string]any{
		"system_dn": n.SystemDN, "oam_ip_address": n.OamIPAddress, "netconf_port": port, "href": n.Href,
		"vendor_name": n.VendorName, "unit_type": n.UnitType, "software_name": n.SoftwareName, "software_version": n.SoftwareVersion,
		"event_time": n.EventTime, "received_at": registration.ReceivedAt.UTC().Format(time.RFC3339), "attributes": attributes,
	}
}

func candidateDocumentValidate(current topology.Document, gnb topology.GNB, components []topology.Component) error {
	candidate := current
	candidate.Components = append([]topology.Component(nil), current.Components...)
	candidate.GNBs = append([]topology.GNB(nil), current.GNBs...)
	for _, component := range components {
		found := false
		for i := range candidate.Components {
			if candidate.Components[i].ID == component.ID {
				candidate.Components[i] = component
				found = true
				break
			}
		}
		if !found {
			candidate.Components = append(candidate.Components, component)
		}
	}
	found := false
	for i := range candidate.GNBs {
		if candidate.GNBs[i].ID == gnb.ID {
			candidate.GNBs[i] = gnb
			found = true
			break
		}
	}
	if !found {
		candidate.GNBs = append(candidate.GNBs, gnb)
	}
	return candidate.Validate()
}

func (s *Server) renderTopologyForm(w http.ResponseWriter, r *http.Request, edit bool, gnb topology.GNB, components []topology.Component, formErrors []string) {
	token, err := s.issueTopologyCSRF(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	document := s.deps.Topology.Snapshot()
	ctx := pongo2.Context{
		"is_edit": edit, "is_active": gnb.Lifecycle == topology.LifecycleActive,
		"id": gnb.ID, "id_length": numericOrEmpty(gnb.IDLength), "user_label": gnb.Label,
		"expected_revision": strconv.FormatUint(document.Revision, 10),
		"csrf_token":        token, "errors": formErrors,
		"deployment_manager_id": gnb.DeploymentManagerID,
		"vnfd_id":               gnb.VnfdID,
		"desired_run_state":     string(gnb.DesiredRunState),
	}
	pkg, havePackage := s.deploymentContext(r, ctx, gnb)
	if len(gnb.PLMNs) > 0 {
		ctx["mcc"], ctx["mnc"] = gnb.PLMNs[0].MCC, gnb.PLMNs[0].MNC
	}
	byID := make(map[string]topology.Component, len(components))
	for _, component := range components {
		byID[component.ID] = component
	}
	if component, ok := byID[gnb.CUCPComponent]; ok {
		componentToTopologyForm(ctx, "cu_cp", component)
	}
	if len(gnb.CUUPComponents) == 1 {
		componentToTopologyForm(ctx, "cu_up", byID[gnb.CUUPComponents[0]])
	}
	if len(gnb.DUComponents) == 1 {
		componentToTopologyForm(ctx, "du", byID[gnb.DUComponents[0]])
	}
	for _, prefix := range registrationPrefixes {
		managedElementID, _ := ctx[prefix+"_managed_element_id"].(string)
		s.registrationContext(ctx, prefix, managedElementID)
	}
	if havePackage {
		for _, spec := range gnbComponentRoles {
			target, _ := ctx[spec.prefix+"_name"].(string)
			s.day0O1FormContext(ctx, spec.prefix, pkg, target, spec.role)
		}
	}
	if len(gnb.RICComponents) == 1 {
		ctx["ric_enabled"] = true
		componentToTopologyForm(ctx, "ric", byID[gnb.RICComponents[0]])
	}
	s.render(w, "gnb_form.html", "gnb", ctx)
}

func componentToTopologyForm(ctx pongo2.Context, prefix string, component topology.Component) {
	ctx[prefix+"_name"] = component.ID
	ctx[prefix+"_managed_element_id"] = component.ExpectedFunction.ManagedElementID
	ctx[prefix+"_function_id"] = component.ExpectedFunction.FunctionID
	ctx[prefix+"_o1_addr"] = component.O1.Address
	ctx[prefix+"_operator_url"] = component.LocalOperator.URL
}

func (s *Server) renderPostedTopologyError(w http.ResponseWriter, r *http.Request, edit bool, status int, err error) {
	token, tokenErr := s.issueTopologyCSRF(w, r)
	if tokenErr != nil {
		http.Error(w, tokenErr.Error(), http.StatusInternalServerError)
		return
	}
	ctx := pongo2.Context{
		"is_edit": edit, "id": strings.TrimSpace(r.PostFormValue("id")),
		"expected_revision": r.PostFormValue("expected_revision"),
		"csrf_token":        token, "errors": flattenErrors(err),
	}
	for key := range topologyFormFields {
		if key == "csrf_token" || key == "action" || key == "expected_revision" {
			continue
		}
		ctx[key] = r.PostFormValue(key)
	}
	ctx["ric_enabled"] = r.PostFormValue("ric_enabled") == "true"
	for _, prefix := range registrationPrefixes {
		s.registrationContext(ctx, prefix, strings.TrimSpace(r.PostFormValue(prefix+"_managed_element_id")))
	}
	postedGNB := topology.GNB{DeploymentManagerID: strings.TrimSpace(r.PostFormValue("deployment_manager_id")),
		VnfdID: strings.TrimSpace(r.PostFormValue("vnfd_id"))}
	if pkg, ok := s.deploymentContext(r, ctx, postedGNB); ok {
		for _, spec := range gnbComponentRoles {
			if _, ok := vduByRole(pkg, spec.role); ok {
				if template, ok := day0O1Template(pkg, spec.role); ok {
					ctx[spec.prefix+"_o1_template"] = template
				}
			}
		}
	}
	w.WriteHeader(status)
	s.render(w, "gnb_form.html", "gnb", ctx)
}

func findTopologyGNB(document topology.Document, id string) (topology.GNB, bool) {
	for _, gnb := range document.GNBs {
		if gnb.ID == id {
			return gnb, true
		}
	}
	return topology.GNB{}, false
}

func topologyComponents(document topology.Document, gnb topology.GNB) ([]topology.Component, error) {
	byID := make(map[string]topology.Component, len(document.Components))
	for _, component := range document.Components {
		byID[component.ID] = component
	}
	ids := append([]string{gnb.CUCPComponent}, gnb.CUUPComponents...)
	ids = append(ids, gnb.DUComponents...)
	ids = append(ids, gnb.RICComponents...)
	out := make([]topology.Component, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		component, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("topology references missing component %q", id)
		}
		out = append(out, component)
	}
	return out, nil
}

func rejectSharedRICRewrite(document topology.Document, currentGNB string, submitted []topology.Component) error {
	byID := make(map[string]topology.Component, len(document.Components))
	for _, component := range document.Components {
		byID[component.ID] = component
	}
	for _, candidate := range submitted {
		if candidate.Role != topology.RoleRIC {
			continue
		}
		existing, ok := byID[candidate.ID]
		if !ok || reflect.DeepEqual(existing, candidate) {
			continue
		}
		for _, gnb := range document.GNBs {
			if gnb.ID == currentGNB {
				continue
			}
			for _, id := range gnb.RICComponents {
				if id == candidate.ID {
					return fmt.Errorf("RIC %q is shared by gNB %s; edit it through a dedicated shared-component workflow", id, gnb.ID)
				}
			}
		}
	}
	return nil
}

func (s *Server) topologyDeleteBlockers(gnb topology.GNB) []map[string]any {
	exclusive := map[string]struct{}{gnb.CUCPComponent: {}}
	for _, id := range gnb.CUUPComponents {
		exclusive[id] = struct{}{}
	}
	for _, id := range gnb.DUComponents {
		exclusive[id] = struct{}{}
	}
	var out []map[string]any
	if gnb.DesiredRunState != topology.DesiredStopped {
		out = append(out, map[string]any{"kind": "process lifecycle", "count": 1,
			"detail": "Terminate the gNB's VNF instance and confirm the deployment manager reports it NOT_INSTANTIATED before deleting the registration."})
	}
	if s.deps.Intent != nil {
		count := 0
		for _, meta := range s.deps.Intent.List() {
			if _, ok := exclusive[meta.Target]; ok {
				count++
			}
		}
		if count > 0 {
			out = append(out, map[string]any{"title": "Desired intents remain", "detail": fmt.Sprintf("Remove %d component intent(s) before deleting this registration.", count)})
		}
	}
	return out
}

func parseTopologyRevision(raw string) (uint64, error) {
	if raw == "" {
		return 0, errors.New("expected_revision is required")
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, errors.New("expected_revision must be an unsigned decimal integer")
	}
	return value, nil
}

func flattenErrors(err error) []string {
	if err == nil {
		return nil
	}
	type multiUnwrapper interface{ Unwrap() []error }
	if joined, ok := err.(multiUnwrapper); ok {
		var out []string
		for _, child := range joined.Unwrap() {
			out = append(out, flattenErrors(child)...)
		}
		return out
	}
	return []string{err.Error()}
}

func (s *Server) recordTopologyAudit(r *http.Request, action, id string, before, after topology.GNB, status string, eventErr error) {
	principal := auth.PrincipalFromContext(r.Context())
	beforeJSON, _ := json.Marshal(before)
	afterJSON, _ := json.Marshal(after)
	event := audit.Event{
		Actor: principal.Username, Subsystem: "topology", Action: action,
		Resource: "gnb:" + id, Before: string(beforeJSON), After: string(afterJSON), Status: status,
	}
	if eventErr != nil {
		event.Error = eventErr.Error()
	} else {
		event.Message = action + " logical gNB topology"
	}
	s.audit(event)
}

func mutationAction(existed bool) string {
	if existed {
		return "update"
	}
	return "create"
}

func numericOrEmpty(value int32) any {
	if value == 0 {
		return ""
	}
	return value
}

// deploymentContext lists the O-Cloud's deployment managers (O2ims
// inventory) and the SMO's VNF package catalog; when a package is selected
// its VDUs are rendered. Errors are shown in the form rather than failing
// the page.
func (s *Server) deploymentContext(r *http.Request, ctx pongo2.Context, gnb topology.GNB) (deploymentmanager.Package, bool) {
	ctx["deployment_managers"] = []any{}
	ctx["packages"] = []any{}
	if s.deps.NfDeployment == nil {
		ctx["deployment_managers_error"] = "NF deployment is not configured on this SMO"
		return deploymentmanager.Package{}, false
	}
	managers, err := s.deps.NfDeployment.DeploymentManagers(r.Context())
	if err != nil {
		ctx["deployment_managers_error"] = err.Error()
	} else {
		rows := make([]map[string]any, 0, len(managers))
		for _, manager := range managers {
			rows = append(rows, map[string]any{"id": manager.DeploymentManagerId, "name": manager.Name, "description": manager.Description, "service_uri": manager.ServiceUri})
		}
		ctx["deployment_managers"] = rows
	}
	rows := make([]map[string]any, 0)
	var selected deploymentmanager.Package
	found := false
	for _, pkg := range s.deps.NfDeployment.Packages() {
		rows = append(rows, map[string]any{"id": pkg.VnfdID, "name": pkg.VnfProductName, "provider": pkg.VnfProvider,
			"software_version": pkg.VnfSoftwareVersion, "vnfd_version": pkg.VnfdVersion, "description": pkg.Description})
		if pkg.VnfdID == gnb.VnfdID {
			selected, found = pkg, true
		}
	}
	ctx["packages"] = rows
	if gnb.DeploymentManagerID == "" {
		return deploymentmanager.Package{}, false
	}
	if !found {
		if gnb.VnfdID != "" {
			ctx["packages_error"] = "the package catalog holds no VNFD " + gnb.VnfdID
		}
		return deploymentmanager.Package{}, false
	}
	vduRows := make([]map[string]any, 0, len(selected.Vdus))
	for _, vdu := range selected.SortedVdus() {
		vduRows = append(vduRows, map[string]any{"id": vdu.VduID, "role": vdu.Role, "unit": vdu.Vendor.ServiceUnit})
	}
	ctx["package_vdus"] = vduRows
	ctx["flavour_id"] = selected.FlavourID
	return selected, true
}

// candidateFromPackage seeds the registration with one component per gNB
// VDU of the package (id and role); endpoints, credentials and identity
// are the operator's to declare.
func candidateFromPackage(gnb topology.GNB, pkg deploymentmanager.Package) (topology.GNB, []topology.Component, error) {
	var components []topology.Component
	for _, vdu := range pkg.SortedVdus() {
		role, ok := topologyRoleFor(vdu.Role)
		if !ok {
			continue
		}
		component := topology.Component{ID: vdu.VduID, Role: role,
			Observability: topology.ObservabilityEndpoint{Scope: topology.ScopeGNB}}
		components = append(components, component)
		switch role {
		case topology.RoleOCUCP:
			gnb.CUCPComponent = vdu.VduID
		case topology.RoleOCUUP:
			gnb.CUUPComponents = append(gnb.CUUPComponents, vdu.VduID)
		case topology.RoleODU:
			gnb.DUComponents = append(gnb.DUComponents, vdu.VduID)
		}
	}
	if len(components) == 0 {
		return topology.GNB{}, nil, errors.New("VNFD " + pkg.VnfdID + " declares no gNB VDU (O-CU-CP, O-CU-UP or O-DU)")
	}
	return gnb, components, nil
}
