// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/intent"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nfdeployment"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// handleGNBList renders only canonical topology gNBs. Cached CM is joined as
// observed state and can never create a managed row.
func (s *Server) handleGNBList(w http.ResponseWriter, _ *http.Request) {
	views, err := s.canonicalGNBViews()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	rows := make([]map[string]any, 0, len(views))
	for _, view := range views {
		rows = append(rows, view.listContext())
	}
	s.render(w, "gnb_index.html", "gnb", pongo2.Context{
		"rows":                rows,
		"can_manage_topology": s.canManageTopology(),
		"topology_revision":   viewsRevision(views),
	})
}

// handleGNBDetail renders the canonical gNB plus separately joined CM state.
// A CM-only identifier is not addressable as managed inventory.
func (s *Server) handleGNBDetail(w http.ResponseWriter, r *http.Request) {
	gnbID := chi.URLParam(r, "id")
	views, err := s.canonicalGNBViews()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	view, ok := findCanonicalGNBView(views, gnbID)
	if !ok {
		http.NotFound(w, r)
		return
	}

	opsCtx := s.gnbOperationsContext(gnbID)
	opsCtx["gnb_tab"] = "summary"
	for key, value := range view.detailContext(s.canManageTopology()) {
		opsCtx[key] = value
	}
	if components, err := topologyComponents(s.deps.Topology.Snapshot(), view.Desired); err == nil {
		for key, value := range s.gnbTEIVContext(r.Context(), view.Desired, components) {
			opsCtx[key] = value
		}
	}
	if s.canManageTopology() && s.deps.NfDeployment != nil {
		token, tokenErr := s.issueTopologyCSRF(w, r)
		if tokenErr != nil {
			http.Error(w, tokenErr.Error(), http.StatusInternalServerError)
			return
		}
		opsCtx["lifecycle_csrf_token"] = token
		opsCtx["lifecycle_expected_revision"] = view.Revision
		if status, statusErr := s.deps.NfDeployment.Status(r.Context(), view.Desired.DeploymentManagerID, gnbID); statusErr == nil {
			opsCtx["process_observed_state"] = status.ObservedState
			opsCtx["process_last_error"] = status.LastError
			opsCtx["vnf_instance_id"] = status.VnfInstanceID
			opsCtx["vnf_instance_state"] = status.InstantiationState
			opsCtx["vnf_state"] = status.VnfState
			opsCtx["vnf_operation"] = status.Operation
			opsCtx["vnf_operation_state"] = status.OperationState
			vnfcs := make([]map[string]any, 0, len(status.Vnfcs))
			for _, vnfc := range status.Vnfcs {
				vnfcs = append(vnfcs, map[string]any{
					"id": vnfc.VduID, "role": vnfc.Role, "health": vnfc.Health, "unit": vnfc.ServiceUnit,
					"units_active": vnfc.UnitsActive, "units_total": vnfc.UnitsTotal, "configuration": vnfc.Configuration,
				})
			}
			opsCtx["vnfcs"] = vnfcs
			// Start stays offered while the desired run state is not
			// observed: the same Start converges the deployment (Heal VNF).
			if view.Desired.DesiredRunState == topology.DesiredRunning && status.ObservedState != nfdeployment.ObservedRunning {
				opsCtx["can_start_gnb"] = true
			}
		} else {
			opsCtx["process_observed_state"] = "unreachable"
			opsCtx["process_last_error"] = statusErr.Error()
			if view.Desired.DesiredRunState == topology.DesiredRunning {
				opsCtx["can_start_gnb"] = true
			}
		}
	}

	if view.Observed == nil {
		s.render(w, "gnb_detail.html", "gnb", opsCtx)
		return
	}
	g := *view.Observed
	cells := make([]map[string]any, 0, len(g.Cells))
	for _, c := range g.Cells {
		row := cellRowForTemplate(c)
		row["editable"] = s.canManageTopology() && view.cellIsManaged(c)
		cells = append(cells, row)
	}
	contribs := make([]map[string]any, 0, len(g.Contributors))
	for _, c := range g.Contributors {
		nfs := make([]map[string]any, 0, len(c.NFServices))
		for _, n := range c.NFServices {
			nfs = append(nfs, map[string]any{
				"id":    n.ID,
				"type":  n.NFServiceType,
				"label": n.UserLabel,
				"admin": n.AdminState,
				"op":    n.OperationalState,
			})
		}
		bwps := make([]map[string]any, 0, len(c.BWPs))
		for _, b := range c.BWPs {
			bwps = append(bwps, map[string]any{
				"id":       b.ID,
				"label":    b.UserLabel,
				"context":  b.BwpContext,
				"initial":  b.IsInitial,
				"cp":       b.CyclicPrefix,
				"scs":      b.SubCarrierSpacing,
				"start_rb": b.StartRB,
				"num_rbs":  b.NumberOfRBs,
			})
		}
		scs := make([]map[string]any, 0, len(c.SectorCarriers))
		for _, s := range c.SectorCarriers {
			scs = append(scs, map[string]any{
				"id":        s.ID,
				"label":     s.UserLabel,
				"direction": s.TxDirection,
				"arfcn_dl":  s.ArfcnDL,
				"arfcn_ul":  s.ArfcnUL,
				"bw_dl":     s.BSChannelBwDL,
				"bw_ul":     s.BSChannelBwUL,
				"eirp_dbm":  s.ConfiguredMaxTxEIRP,
				"power_mw":  s.ConfiguredMaxTxPower,
			})
		}
		vendorAugments := make([]map[string]any, 0, len(c.VendorAugments))
		for _, aug := range c.VendorAugments {
			leaves := make([]map[string]any, 0, len(aug.Leaves))
			for _, leaf := range aug.Leaves {
				leaves = append(leaves, map[string]any{"name": leaf.Name, "value": leaf.Value})
			}
			vendorAugments = append(vendorAugments, map[string]any{
				"namespace": aug.Namespace,
				"container": aug.Container,
				"scope":     aug.Scope,
				"leaves":    leaves,
			})
		}
		rrms := make([]map[string]any, 0, len(c.RRMPolicies))
		for _, p := range c.RRMPolicies {
			rrms = append(rrms, map[string]any{
				"id":            p.ID,
				"scope":         p.Scope,
				"resource_type": p.ResourceType,
				"min":           p.Min,
				"max":           p.Max,
				"dedicated":     p.Dedicated,
				"members":       p.Members,
			})
		}
		rballocs := make([]map[string]any, 0, len(c.RBAllocs))
		for _, a := range c.RBAllocs {
			rballocs = append(rballocs, map[string]any{
				"id":        a.ID,
				"cell":      a.Cell,
				"direction": a.Direction,
				"start_rb":  a.StartRB,
				"num_prbs":  a.NumPRBs,
				"members":   a.Members,
			})
		}
		status, managed := view.contributorStatus(c)
		contribs = append(contribs, map[string]any{
			"target":              c.Target,
			"role":                c.Role,
			"me_id":               c.MEId,
			"function":            c.Function,
			"func_id":             c.FunctionID,
			"label":               c.UserLabel,
			"nf":                  nfs,
			"bwps":                bwps,
			"sector_carriers":     scs,
			"vendor_augments":     vendorAugments,
			"rrm":                 rrms,
			"rballocs":            rballocs,
			"managed_exact":       managed,
			"relationship_status": status,
		})
	}

	detailCtx := pongo2.Context{
		"contributors":   contribs,
		"cells":          cells,
		"slices":         sliceLabels(g.Slices),
		"observed_plmns": append([]string(nil), g.PLMNs...),
	}
	for key, value := range detailCtx {
		opsCtx[key] = value
	}
	s.render(w, "gnb_detail.html", "gnb", opsCtx)
}

// handleGNBCellEdit — GET /gnb/{id}/cells/{target}/{cellid}/edit:
// renders the form prefilled with the cell's current attributes.
func (s *Server) handleGNBCellEdit(w http.ResponseWriter, r *http.Request) {
	gnbID := chi.URLParam(r, "id")
	target := chi.URLParam(r, "target")
	cellID := chi.URLParam(r, "cellid")

	agg := newGNBAggregator(s.deps.Targets, s.deps.CM)
	if agg == nil {
		http.Error(w, "aggregator unavailable", http.StatusServiceUnavailable)
		return
	}
	g, ok := agg.Get(gnbID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var cell *cmCellRow
	for i := range g.Cells {
		if g.Cells[i].TargetName == target && g.Cells[i].CellName == cellID {
			cell = &g.Cells[i]
			break
		}
	}
	if cell == nil {
		http.NotFound(w, r)
		return
	}
	band, duplex := deriveBand(s.cfg.RadioCatalog, cell.ArfcnDL)
	bwOptions, scsOptions := radioOptions(s.cfg.RadioCatalog, cell.ArfcnDL)
	duRadioEdit := cell.Function == "GNBDUFunction"
	if !duRadioEdit {
		// The checked-in NRCellCU YANG has no DU radio leaves. Do not show
		// catalog-derived radio controls on a CU-owned cell.
		band, duplex = "", ""
		bwOptions, scsOptions = nil, nil
	}
	s.render(w, "gnb_cell_edit.html", "gnb", pongo2.Context{
		"gnb_id": gnbID,
		"target": target,
		"cell":   cellRowForTemplate(*cell),
		// ManagedFunctionGrp uses BasicAdministrativeState in the checked-in
		// common YANG; its complete enum is LOCKED and UNLOCKED.
		"admin_states":  []string{"UNLOCKED", "LOCKED"},
		"du_radio_edit": duRadioEdit,
		"scs_options":   scsOptions,
		"bw_options":    bwOptions,
		"band":          band,
		"duplex":        duplex,
		"intent_revision": func() uint64 {
			if s.deps.Intent == nil {
				return 0
			}
			return s.deps.Intent.Revision(target)
		}(),
	})
}

// handleGNBSliceAdd — POST .../slices/add: append one PLMN/S-NSSAI
// tuple to the cell's pLMNInfoList. Intent apply uses NETCONF replace
// semantics, so the payload carries the complete observed list plus the new
// key; sending only the new entry would silently remove the existing entries.
func (s *Server) handleGNBSliceAdd(w http.ResponseWriter, r *http.Request) {
	cell, ok := s.resolveGNBCell(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	add := slicePLMN{
		MCC: strings.TrimSpace(r.FormValue("mcc")),
		MNC: strings.TrimSpace(r.FormValue("mnc")),
		SST: strings.TrimSpace(r.FormValue("sst")),
		SD:  strings.TrimSpace(r.FormValue("sd")),
	}
	current := currentPLMNs(cell)
	for _, p := range current {
		if samePLMN(p, add) {
			http.Error(w, "slice already present on this cell", http.StatusConflict)
			return
		}
	}
	next := append(current, add)
	revision, err := formIntentRevision(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err := s.applySlicePatch(r.Context(), cell, next, revision); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r,
		"/gnb/"+chi.URLParam(r, "id")+"/cells/"+cell.TargetName+"/"+cell.CellName+"/edit",
		http.StatusSeeOther)
}

// handleGNBSliceRemove — POST .../slices/remove?mcc=&mnc=&sst=&sd=.
//
// Removal writes the complete remaining list through the same persisted intent
// pipeline as Add. This keeps the SMO desired document authoritative; a direct
// one-off NETCONF delete would leave desired state stale and could be undone by
// the next reconcile.
func (s *Server) handleGNBSliceRemove(w http.ResponseWriter, r *http.Request) {
	cell, ok := s.resolveGNBCell(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rm := slicePLMN{
		MCC: strings.TrimSpace(r.FormValue("mcc")),
		MNC: strings.TrimSpace(r.FormValue("mnc")),
		SST: strings.TrimSpace(r.FormValue("sst")),
		SD:  strings.TrimSpace(r.FormValue("sd")),
	}
	current := currentPLMNs(cell)
	if len(current) == 0 {
		http.Error(w, "current CM snapshot has no pLMNInfoList entry", http.StatusConflict)
		return
	}
	next := make([]slicePLMN, 0, len(current))
	found := false
	for _, entry := range current {
		if samePLMN(entry, rm) {
			found = true
			continue
		}
		next = append(next, entry)
	}
	if !found {
		http.Error(w, "slice entry is not present in the current CM snapshot", http.StatusConflict)
		return
	}
	// Both checked-in NRCellCU and NRCellDU YANG declare pLMNInfoList with
	// min-elements 1. Reject a last-entry deletion instead of creating an
	// invalid managed object.
	if len(next) == 0 {
		http.Error(w, "cannot remove the final pLMNInfoList entry (NRCell YANG min-elements 1)", http.StatusConflict)
		return
	}
	revision, err := formIntentRevision(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err := s.applySlicePatch(r.Context(), cell, next, revision); err != nil {
		http.Error(w, "delete: "+err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r,
		"/gnb/"+chi.URLParam(r, "id")+"/cells/"+cell.TargetName+"/"+cell.CellName+"/edit",
		http.StatusSeeOther)
}

// resolveGNBCell is the shared lookup the slice handlers use to find
// the underlying cmCellRow from the URL params.
func (s *Server) resolveGNBCell(w http.ResponseWriter, r *http.Request) (*cmCellRow, bool) {
	gnbID := chi.URLParam(r, "id")
	target := chi.URLParam(r, "target")
	cellID := chi.URLParam(r, "cellid")
	agg := newGNBAggregator(s.deps.Targets, s.deps.CM)
	if agg == nil {
		http.Error(w, "aggregator unavailable", http.StatusServiceUnavailable)
		return nil, false
	}
	g, ok := agg.Get(gnbID)
	if !ok {
		http.NotFound(w, r)
		return nil, false
	}
	for i := range g.Cells {
		if g.Cells[i].TargetName == target && g.Cells[i].CellName == cellID {
			return &g.Cells[i], true
		}
	}
	http.NotFound(w, r)
	return nil, false
}

// applySlicePatch compiles the new PLMN list into an IETF-JSON
// patch, writes it to intent and triggers Apply.
func (s *Server) applySlicePatch(ctx context.Context, cell *cmCellRow, plmns []slicePLMN, expectedRevision uint64) error {
	if s.deps.Intent == nil {
		return errIntentDisabled
	}
	patch, err := buildCellSliceListPatch(cell.MEId, cell.Function, cell.FunctionID, cell.CellName, plmns)
	if err != nil {
		return err
	}
	owner := intent.OwnerKey("slice", cell.MEId, cell.Function, cell.FunctionID, cell.CellName)
	if _, err := s.deps.Intent.PutFragment(cell.TargetName, intent.FragmentUpdate{
		Owner: owner, Domain: intent.DomainSliceNRM, Body: patch,
		Mode:             intent.FragmentReplace,
		ExpectedRevision: expectedRevision, Actor: "operator",
		Source: cell.MEId + "/" + cell.Function + "[" + cell.FunctionID + "]/" + cell.CellName + "/pLMNInfoList",
	}); err != nil {
		return err
	}
	applyCtx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	defer cancel()
	if err := s.deps.Intent.Apply(applyCtx, cell.TargetName); err != nil {
		return fmt.Errorf("apply persisted slice fragment: %w", err)
	}
	return nil
}

// currentPLMNs reflects the slices a cell carries today, as observed
// in the cmstore snapshot. The handler unions / minuses against this.
func currentPLMNs(cell *cmCellRow) []slicePLMN {
	out := make([]slicePLMN, 0, len(cell.PLMNs))
	for _, p := range cell.PLMNs {
		out = append(out, slicePLMN{MCC: p.MCC, MNC: p.MNC, SST: p.SST, SD: p.SD})
	}
	return out
}

func samePLMN(a, b slicePLMN) bool {
	return a.MCC == b.MCC && a.MNC == b.MNC && a.SST == b.SST && a.SD == b.SD
}

var errIntentDisabled = errors.New("intent store disabled")

// handleGNBCellEditPost — POST: compiles the form values into an
// IETF-JSON patch, writes it to intent.Store.Put for the underlying
// target, and triggers ApplyOne so the change reaches the NE on the
// next reconcile tick (or immediately).
func (s *Server) handleGNBCellEditPost(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intent == nil {
		http.Error(w, "intent store disabled", http.StatusServiceUnavailable)
		return
	}
	gnbID := chi.URLParam(r, "id")
	target := chi.URLParam(r, "target")
	cellID := chi.URLParam(r, "cellid")
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	agg := newGNBAggregator(s.deps.Targets, s.deps.CM)
	g, ok := agg.Get(gnbID)
	if !ok {
		http.Error(w, "unknown gNB id", http.StatusNotFound)
		return
	}
	var cell *cmCellRow
	for i := range g.Cells {
		if g.Cells[i].TargetName == target && g.Cells[i].CellName == cellID {
			cell = &g.Cells[i]
			break
		}
	}
	if cell == nil {
		http.Error(w, "unknown cell", http.StatusNotFound)
		return
	}

	vals := cellEditValues{
		UserLabel:            strings.TrimSpace(r.FormValue("user_label")),
		AdminState:           strings.TrimSpace(r.FormValue("admin_state")),
		NRPCI:                strings.TrimSpace(r.FormValue("nrpci")),
		NRTAC:                strings.TrimSpace(r.FormValue("nrtac")),
		ArfcnDL:              strings.TrimSpace(r.FormValue("arfcn_dl")),
		ArfcnUL:              strings.TrimSpace(r.FormValue("arfcn_ul")),
		BSChannelBwDL:        strings.TrimSpace(r.FormValue("bw_dl")),
		BSChannelBwUL:        strings.TrimSpace(r.FormValue("bw_ul")),
		SsbFrequency:         strings.TrimSpace(r.FormValue("ssb_freq")),
		SsbSubCarrierSpacing: strings.TrimSpace(r.FormValue("ssb_scs")),
	}
	// The label input is prefilled. Preserve an explicit clear while avoiding
	// an unnecessary write when the submitted value is unchanged.
	vals.UserLabelSet = vals.UserLabel != strings.TrimSpace(cell.UserLabel)
	if vals.AdminState == strings.TrimSpace(cell.AdminState) {
		vals.AdminState = ""
	}

	patch, err := buildCellEditPatch(
		cell.MEId,
		cell.Function,
		cell.FunctionID,
		cell.CellName,
		cell.ArfcnDL,
		s.cfg.RadioCatalog,
		vals,
	)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	revision, err := formIntentRevision(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	owner := intent.OwnerKey("cell", cell.MEId, cell.Function, cell.FunctionID, cell.CellName)
	if _, err := s.deps.Intent.PutFragment(target, intent.FragmentUpdate{
		Owner: owner, Domain: intent.DomainCellNRM, Body: patch,
		Mode:             intent.FragmentMergeOwned,
		ExpectedRevision: revision, Actor: "operator",
		Source: cell.MEId + "/" + cell.Function + "[" + cell.FunctionID + "]/" + cell.CellName,
	}); err != nil {
		http.Error(w, "save intent fragment: "+err.Error(), http.StatusConflict)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()
	if err := s.deps.Intent.Apply(ctx, target); err != nil {
		http.Error(w, "intent fragment persisted but target apply failed: "+err.Error(), http.StatusBadGateway)
		return
	}

	http.Redirect(w, r, "/gnb/"+gnbID, http.StatusSeeOther)
}

func formIntentRevision(r *http.Request) (uint64, error) {
	raw := strings.TrimSpace(r.FormValue("intent_revision"))
	if raw == "" {
		return 0, errors.New("intent revision is required; reload the form")
	}
	revision, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, errors.New("intent revision is invalid; reload the form")
	}
	return revision, nil
}

// cellRowForTemplate flattens cmCellRow into a pongo2-friendly map.
func cellRowForTemplate(c cmCellRow) map[string]any {
	plmns := make([]map[string]any, 0, len(c.PLMNs))
	for _, p := range c.PLMNs {
		plmns = append(plmns, map[string]any{
			"mcc":    p.MCC,
			"mnc":    p.MNC,
			"sst":    p.SST,
			"sd":     p.SD,
			"ncgi":   p.NCGI,
			"snssai": p.SNSSAI,
		})
	}
	return map[string]any{
		"function":    c.Function,
		"function_id": c.FunctionID,
		"target":      c.TargetName,
		"me_id":       c.MEId,
		"name":        c.CellName,
		"local_id":    c.CellLocalID,
		"nci_hex":     c.NCIHex,
		"nci_dec":     c.NCIDecimal,
		"user_label":  c.UserLabel,
		"admin_state": c.AdminState,
		"op_state":    c.OperationalState,
		"cell_state":  c.CellState,
		"nrpci":       c.NRPCI,
		"nrtac":       c.NRTAC,
		"arfcn_dl":    c.ArfcnDL,
		"arfcn_ul":    c.ArfcnUL,
		"bw_dl":       c.BSChannelBwDL,
		"bw_ul":       c.BSChannelBwUL,
		"ssb_freq":    c.SsbFrequency,
		"ssb_scs":     c.SsbSubCarrierSpacing,
		"plmns":       plmns,
		"gnb_id":      c.GNBId,
	}
}

func sliceLabels(in []gnbSlice) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		label := s.MCC + "-" + s.MNC
		if s.SST != "" {
			label += " / sst=" + s.SST
		}
		if s.SD != "" {
			label += ",sd=" + s.SD
		}
		out = append(out, label)
	}
	return out
}
