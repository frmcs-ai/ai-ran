// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

var lifecycleOperationFields = map[string]struct{}{
	"csrf_token": {}, "expected_revision": {},
}

func (s *Server) handleGNBStart(w http.ResponseWriter, r *http.Request) {
	s.handleGNBRunState(w, r, topology.DesiredRunning)
}

func (s *Server) handleGNBStop(w http.ResponseWriter, r *http.Request) {
	s.handleGNBRunState(w, r, topology.DesiredStopped)
}

func (s *Server) handleGNBRunState(w http.ResponseWriter, r *http.Request, desired topology.DesiredRunState) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.TopologyDeleteFormMaxBytes)
	if !s.requireTopologyMutator(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	for key, values := range r.PostForm {
		if _, ok := lifecycleOperationFields[key]; !ok || len(values) != 1 {
			http.Error(w, fmt.Sprintf("invalid lifecycle form field %q", key), http.StatusBadRequest)
			return
		}
	}
	for key := range lifecycleOperationFields {
		if len(r.PostForm[key]) != 1 {
			http.Error(w, fmt.Sprintf("lifecycle form field %q is required exactly once", key), http.StatusBadRequest)
			return
		}
	}
	if err := s.validateTopologyCSRF(r); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	expected, err := parseTopologyRevision(r.PostFormValue("expected_revision"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id := chi.URLParam(r, "id")
	document := s.deps.Topology.Snapshot()
	gnb, ok := findTopologyGNB(document, id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if expected != document.Revision {
		http.Error(w, "topology revision changed; reload before retrying", http.StatusConflict)
		return
	}
	// O2 deployment does not wait for O1 activation: the NF is deployed
	// first, registers with notifyO1Registration, and only then can the
	// topology be validated and activated (O-RAN WG10 O1).
	if s.deps.NfDeployment == nil {
		http.Error(w, "NF deployment is not configured", http.StatusServiceUnavailable)
		return
	}
	components, err := topologyComponents(document, gnb)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	previous := gnb.DesiredRunState
	gnb.DesiredRunState = desired
	after := document
	var applyErr error
	if previous != desired {
		after, applyErr = s.deps.Topology.ApplyGNB(expected, gnb, components)
	}
	var convergence *TopologyConvergencePendingError
	if applyErr != nil && !errors.As(applyErr, &convergence) {
		http.Error(w, applyErr.Error(), http.StatusConflict)
		return
	}
	if convergence != nil {
		after = s.deps.Topology.Snapshot()
	}
	var statusErr error
	if desired == topology.DesiredRunning {
		_, statusErr = s.deps.NfDeployment.Create(r.Context(), gnb.DeploymentManagerID, gnb.VnfdID, id)
	} else {
		_, statusErr = s.deps.NfDeployment.Terminate(r.Context(), gnb.DeploymentManagerID, id)
	}
	action := "stop"
	if desired == topology.DesiredRunning {
		action = "start"
	}
	status := "ok"
	if statusErr != nil {
		status = "error"
	}
	if s.deps.Audit != nil {
		principal := auth.PrincipalFromContext(r.Context())
		beforeJSON, _ := json.Marshal(map[string]any{"desired_run_state": previous})
		afterJSON, _ := json.Marshal(map[string]any{"desired_run_state": desired, "revision": after.Revision})
		event := audit.Event{Actor: principal.Username, Subsystem: "topology", Action: action,
			Resource: "gnb:" + id, Before: string(beforeJSON), After: string(afterJSON), Status: status,
			Message: "reconcile the gNB's VNF instance through the O-Cloud deployment manager (O2dms)"}
		if statusErr != nil {
			event.Error = statusErr.Error()
		}
		s.deps.Audit.Record(event)
	}
	if statusErr != nil {
		s.log.Warnf("[lifecycle] gNB=%s desired=%s pending: %v", id, desired, statusErr)
		http.Error(w, "desired state was saved but lifecycle convergence is pending: "+statusErr.Error(), http.StatusBadGateway)
		return
	}
	s.log.Infof("[lifecycle] gNB=%s desired=%s topology_revision=%s", id, desired, strconv.FormatUint(after.Revision, 10))
	http.Redirect(w, r, "/gnb/"+id, http.StatusSeeOther)
}
