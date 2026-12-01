// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/flosch/pongo2/v6"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// canonicalGNBView keeps desired topology and observed CM separate. Observed
// data is attached only after the desired gNB ID is selected; it cannot create
// a managed row or supply missing desired identity fields.
type canonicalGNBView struct {
	Desired             topology.GNB
	Revision            uint64
	Observed            *gnbAggregate
	ExecutionStates     []canonicalComponentState
	DesiredStates       []canonicalComponentState
	ObservedStatus      string
	ObservedMessage     string
	ValidationStatus    string
	ValidationMessage   string
	ObservedCount       int
	Convergence         TopologyConvergenceStatus
	ConvergenceReported bool
}

type canonicalComponentState struct {
	Component             topology.Component
	ObservationApplicable bool
	Ready                 bool
	Status                string
	Observed              *gnbContributor
}

func (s *Server) canonicalGNBViews() ([]canonicalGNBView, error) {
	if s == nil || s.deps.Topology == nil {
		return nil, errors.New("canonical topology is unavailable")
	}
	document := s.deps.Topology.Snapshot()
	var observed []gnbAggregate
	if aggregator := newGNBAggregator(s.deps.Targets, s.deps.CM); aggregator != nil {
		observed = aggregator.List()
	}
	views, err := buildCanonicalGNBViews(document, observed)
	if err != nil {
		return nil, err
	}
	if dependency, ok := s.deps.Topology.(TopologyConvergenceDep); ok {
		status := dependency.ConvergenceStatus()
		for i := range views {
			views[i].Convergence = status
			views[i].ConvergenceReported = true
		}
	}
	return views, nil
}

func buildCanonicalGNBViews(document topology.Document, observed []gnbAggregate) ([]canonicalGNBView, error) {
	if err := document.Validate(); err != nil {
		return nil, fmt.Errorf("canonical topology is invalid: %w", err)
	}

	components := make(map[string]topology.Component, len(document.Components))
	for _, component := range document.Components {
		components[component.ID] = component
	}
	observedByID := make(map[string]gnbAggregate, len(observed))
	for _, aggregate := range observed {
		if _, duplicate := observedByID[aggregate.GNBId]; duplicate {
			return nil, fmt.Errorf("observed CM contains duplicate aggregate for gNB ID %q", aggregate.GNBId)
		}
		observedByID[aggregate.GNBId] = aggregate
	}

	views := make([]canonicalGNBView, 0, len(document.GNBs))
	for _, desired := range document.GNBs {
		view := canonicalGNBView{Desired: desired, Revision: document.Revision}
		if aggregate, ok := observedByID[desired.ID]; ok {
			copyOfAggregate := aggregate
			view.Observed = &copyOfAggregate
		}
		view.buildStates(components)
		view.classifyObservation()
		if desired.Lifecycle == topology.LifecycleActive {
			view.ValidationStatus = "passed"
			view.ValidationMessage = "Complete-model and endpoint preflight passed when this desired topology was activated. Live CM health is reported separately."
		} else {
			view.ValidationStatus = "not-run"
			view.ValidationMessage = "Activation preflight has not run for this draft. The draft can be deployed over O2; once every NF has sent notifyO1Registration, validate and activate to project it into O1 and observability runtime."
		}
		views = append(views, view)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Desired.ID < views[j].Desired.ID })
	return views, nil
}

func (v *canonicalGNBView) buildStates(components map[string]topology.Component) {
	executionRefs := make([]string, 0, 1+len(v.Desired.CUUPComponents)+len(v.Desired.DUComponents))
	if v.Desired.CUCPComponent != "" {
		executionRefs = append(executionRefs, v.Desired.CUCPComponent)
	}
	executionRefs = append(executionRefs, v.Desired.CUUPComponents...)
	executionRefs = append(executionRefs, v.Desired.DUComponents...)

	for _, id := range executionRefs {
		component := components[id]
		state := v.executionState(component)
		v.ExecutionStates = append(v.ExecutionStates, state)
		v.DesiredStates = append(v.DesiredStates, state)
		if state.Ready {
			v.ObservedCount++
		}
	}
	for _, id := range v.Desired.RICComponents {
		v.DesiredStates = append(v.DesiredStates, canonicalComponentState{
			Component: components[id], Status: "configured relationship",
		})
	}
}

func (v canonicalGNBView) executionState(component topology.Component) canonicalComponentState {
	state := canonicalComponentState{
		Component: component, ObservationApplicable: true, Status: "not observed",
	}
	if v.Observed == nil {
		if v.Desired.Lifecycle == topology.LifecycleDraft {
			state.Status = "not active"
		}
		return state
	}
	candidates := contributorsForTarget(v.Observed.Contributors, component.ID)
	if v.Desired.Lifecycle == topology.LifecycleDraft {
		if len(candidates) > 0 {
			state.Status = "unexpected while draft"
		} else {
			state.Status = "not active"
		}
		return state
	}
	if len(candidates) == 0 {
		return state
	}
	exact := make([]gnbContributor, 0, len(candidates))
	for _, candidate := range candidates {
		if exactContributor(component, candidate) {
			exact = append(exact, candidate)
		}
	}
	if len(candidates) != 1 || len(exact) != 1 {
		if len(exact) > 0 {
			state.Status = "ambiguous observation"
		} else {
			state.Status = "identity mismatch"
		}
		return state
	}
	observed := exact[0]
	state.Ready = true
	state.Status = "observed"
	state.Observed = &observed
	return state
}

func (v *canonicalGNBView) classifyObservation() {
	if v.Desired.Lifecycle == topology.LifecycleDraft {
		v.ObservedStatus = "not active"
		v.ObservedMessage = "Draft topology is intentionally absent from runtime projections."
		if v.Observed != nil && len(v.Observed.Contributors) > 0 {
			v.ObservedStatus = "unexpected CM"
			v.ObservedMessage = "CM exists for this draft gNB ID, but it is observation only and is not adopted into desired topology."
		}
		return
	}
	if v.Observed == nil || len(v.Observed.Contributors) == 0 {
		v.ObservedStatus = "awaiting CM"
		v.ObservedMessage = "No current CM contributor has reported this active gNB ID."
		return
	}

	for _, state := range v.ExecutionStates {
		if state.Status == "identity mismatch" || state.Status == "ambiguous observation" {
			v.ObservedStatus = "identity mismatch"
			v.ObservedMessage = "At least one CM contributor does not match the exact desired target and managed-function identity."
			return
		}
	}
	expectedTargets := make(map[string]struct{}, len(v.ExecutionStates))
	for _, state := range v.ExecutionStates {
		expectedTargets[state.Component.ID] = struct{}{}
	}
	for _, contributor := range v.Observed.Contributors {
		if _, expected := expectedTargets[contributor.Target]; !expected {
			v.ObservedStatus = "identity mismatch"
			v.ObservedMessage = "CM includes a contributor that is not referenced by this desired gNB topology."
			return
		}
	}
	if v.Observed.GNBIdLength == "" || v.Observed.GNBIdLength != strconv.Itoa(int(v.Desired.IDLength)) {
		v.ObservedStatus = "identity mismatch"
		v.ObservedMessage = "The observed gNB ID length is missing or differs from desired topology."
		return
	}
	if v.ObservedCount != len(v.ExecutionStates) {
		v.ObservedStatus = fmt.Sprintf("partial %d/%d", v.ObservedCount, len(v.ExecutionStates))
		v.ObservedMessage = "Only an exact subset of desired CU/DU managed functions is present in current CM."
		return
	}
	desiredPLMNs := desiredPLMNLabels(v.Desired.PLMNs)
	if len(v.Observed.PLMNs) == 0 {
		v.ObservedStatus = "incomplete"
		v.ObservedMessage = "All desired CU/DU identities are present, but PLMN state is absent from current CM cells."
		return
	}
	if !sameStrings(desiredPLMNs, uniqueSortedStrings(v.Observed.PLMNs)) {
		v.ObservedStatus = "identity mismatch"
		v.ObservedMessage = "Observed cell PLMN identities differ from desired topology."
		return
	}
	v.ObservedStatus = "ready"
	v.ObservedMessage = "All desired CU/DU managed-function identities and cell PLMNs are present in current CM."
}

func (v canonicalGNBView) listContext() map[string]any {
	contributors := make([]map[string]any, 0)
	slices := []string{}
	observedPLMNs := []string{}
	cellCount := 0
	if v.Observed != nil {
		contributors = make([]map[string]any, 0, len(v.Observed.Contributors))
		for _, contributor := range v.Observed.Contributors {
			status, managed := v.contributorStatus(contributor)
			contributors = append(contributors, map[string]any{
				"target": contributor.Target, "role": contributor.Role,
				"function": contributor.Function, "managed_exact": managed,
				"relationship_status": status,
			})
		}
		slices = sliceLabels(v.Observed.Slices)
		observedPLMNs = uniqueSortedStrings(v.Observed.PLMNs)
		cellCount = len(v.Observed.Cells)
	}
	row := map[string]any{
		"gnb_id": v.Desired.ID, "gnb_id_len": v.Desired.IDLength,
		"user_label": v.Desired.Label, "lifecycle_state": string(v.Desired.Lifecycle),
		"deployment_manager_id": v.Desired.DeploymentManagerID, "vnfd_id": v.Desired.VnfdID,
		"desired_run_state": string(v.Desired.DesiredRunState),
		"plmns":             desiredPLMNLabels(v.Desired.PLMNs), "observed_plmns": observedPLMNs,
		"contributors": contributors, "slices": slices, "cell_count": cellCount,
		"validation_status": v.ValidationStatus, "validation_message": v.ValidationMessage,
		"observed_status": v.ObservedStatus, "observed_message": v.ObservedMessage,
		"component_states":         componentStateContexts(v.ExecutionStates),
		"expected_component_count": len(v.ExecutionStates), "observed_component_count": v.ObservedCount,
		"desired_component_count": len(v.DesiredStates), "ric_relationship_count": len(v.Desired.RICComponents),
		"revision": v.Revision, "has_pending_changes": false,
	}
	for key, value := range v.convergenceContext() {
		row[key] = value
	}
	return row
}

func (v canonicalGNBView) detailContext(canManage bool) pongo2.Context {
	lifecycleMessage := fmt.Sprintf("Topology revision %d is active and eligible for runtime reconciliation.", v.Revision)
	if v.Desired.Lifecycle == topology.LifecycleDraft {
		lifecycleMessage = fmt.Sprintf("Topology revision %d is a saved draft and is not projected into runtime.", v.Revision)
	}
	ctx := pongo2.Context(v.listContext())
	ctx["desired_components"] = componentStateContexts(v.DesiredStates)
	ctx["can_edit_topology"] = canManage
	ctx["can_delete_topology"] = canManage
	ctx["can_activate_topology"] = canManage && v.Desired.Lifecycle == topology.LifecycleDraft
	ctx["can_manage_topology"] = canManage
	ctx["can_start_gnb"] = canManage && v.Desired.DesiredRunState == topology.DesiredStopped
	ctx["can_stop_gnb"] = canManage && v.Desired.DesiredRunState == topology.DesiredRunning
	ctx["lifecycle_message"] = lifecycleMessage
	ctx["contributors"] = []map[string]any{}
	ctx["cells"] = []map[string]any{}
	return ctx
}

func (v canonicalGNBView) convergenceContext() map[string]any {
	if !v.ConvergenceReported {
		return map[string]any{}
	}
	status := v.Convergence
	state := "status-stale"
	message := fmt.Sprintf(
		"Runtime convergence status describes desired revision %d while canonical topology is revision %d.",
		status.DesiredRevision, v.Revision,
	)
	if status.Pending {
		state = "pending"
		message = fmt.Sprintf(
			"Desired topology revision %d is durable; runtime projections remain at revision %d and automatic reconciliation will retry.",
			status.DesiredRevision, status.ConvergedRevision,
		)
	} else if status.DesiredRevision == v.Revision && status.ConvergedRevision == v.Revision {
		state = "converged"
		message = fmt.Sprintf("All runtime projections have converged to topology revision %d.", v.Revision)
	} else if status.DesiredRevision == 0 && status.ConvergedRevision == 0 {
		state = "not-attempted"
		message = "Runtime convergence has not recorded an attempt for this process."
	}
	return map[string]any{
		"convergence_state": state, "convergence_message": message,
		"convergence_desired_revision":   status.DesiredRevision,
		"convergence_converged_revision": status.ConvergedRevision,
		"convergence_last_attempt":       formatOpsTime(status.LastAttemptAt),
		"convergence_error":              status.LastError,
	}
}

func componentStateContexts(states []canonicalComponentState) []map[string]any {
	rows := make([]map[string]any, 0, len(states))
	for _, state := range states {
		row := map[string]any{
			"id": state.Component.ID, "role": string(state.Component.Role),
			"expected_me":            state.Component.ExpectedFunction.ManagedElementID,
			"expected_function":      state.Component.Role.ManagedFunctionClass(),
			"expected_function_id":   state.Component.ExpectedFunction.FunctionID,
			"observation_applicable": state.ObservationApplicable,
			"ready":                  state.Ready, "status": state.Status,
		}
		if state.Observed != nil {
			row["observed_me"] = state.Observed.MEId
			row["observed_function"] = state.Observed.Function
			row["observed_function_id"] = state.Observed.FunctionID
		}
		rows = append(rows, row)
	}
	return rows
}

func (v canonicalGNBView) contributorStatus(contributor gnbContributor) (string, bool) {
	for _, state := range v.ExecutionStates {
		if state.Component.ID != contributor.Target {
			continue
		}
		if state.Ready && exactContributor(state.Component, contributor) {
			return "exact desired identity", true
		}
		return state.Status, false
	}
	return "not in desired topology", false
}

func (v canonicalGNBView) cellIsManaged(cell cmCellRow) bool {
	if v.Desired.Lifecycle != topology.LifecycleActive {
		return false
	}
	for _, state := range v.ExecutionStates {
		component := state.Component
		if !state.Ready || component.ID != cell.TargetName {
			continue
		}
		return component.ExpectedFunction.ManagedElementID == cell.MEId &&
			component.ExpectedFunction.FunctionID == cell.FunctionID &&
			component.Role.ManagedFunctionClass() == cell.Function
	}
	return false
}

func exactContributor(component topology.Component, contributor gnbContributor) bool {
	return contributor.Target == component.ID && contributor.Role == string(component.Role) &&
		contributor.MEId == component.ExpectedFunction.ManagedElementID &&
		contributor.Function == component.Role.ManagedFunctionClass() &&
		contributor.FunctionID == component.ExpectedFunction.FunctionID
}

func contributorsForTarget(contributors []gnbContributor, target string) []gnbContributor {
	out := make([]gnbContributor, 0, 1)
	for _, contributor := range contributors {
		if contributor.Target == target {
			out = append(out, contributor)
		}
	}
	return out
}

func desiredPLMNLabels(plmns []topology.PLMN) []string {
	out := make([]string, 0, len(plmns))
	for _, plmn := range plmns {
		out = append(out, plmn.MCC+"-"+plmn.MNC)
	}
	sort.Strings(out)
	return out
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	leftCopy := append([]string(nil), left...)
	rightCopy := append([]string(nil), right...)
	sort.Strings(leftCopy)
	sort.Strings(rightCopy)
	for i := range leftCopy {
		if leftCopy[i] != rightCopy[i] {
			return false
		}
	}
	return true
}

func uniqueSortedStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		seen[value] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for value := range seen {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func findCanonicalGNBView(views []canonicalGNBView, id string) (canonicalGNBView, bool) {
	index := sort.Search(len(views), func(i int) bool { return views[i].Desired.ID >= id })
	if index >= len(views) || views[index].Desired.ID != id {
		return canonicalGNBView{}, false
	}
	return views[index], true
}

func viewsRevision(views []canonicalGNBView) uint64 {
	if len(views) == 0 {
		return 0
	}
	return views[0].Revision
}
