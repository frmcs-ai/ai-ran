// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/flosch/pongo2/v6"

	"github.com/mmt/mmt-studio-gnb/smo/internal/teiv"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// teivRecord derives the TE&IV-shaped topology and inventory record from
// the canonical topology, the mirrored O1 datastores, the received
// notifyO1Registration records and the O2 deployments.
func (s *Server) teivRecord(ctx context.Context) (*teiv.Record, error) {
	input := teiv.Input{SMOID: s.deps.SMOID}
	document := s.deps.Topology.Snapshot()
	for _, component := range document.Components {
		input.Components = append(input.Components, teiv.Component{
			ID: component.ID, Role: component.Role,
			ManagedElementID: component.ExpectedFunction.ManagedElementID, FunctionID: component.ExpectedFunction.FunctionID,
			Observed: s.observedFunctionAttributes(component),
		})
	}
	if s.deps.O1Registrations != nil {
		input.Registrations = s.deps.O1Registrations.List()
	}
	if s.deps.NfDeployment != nil {
		for _, gnb := range document.GNBs {
			status, err := s.deps.NfDeployment.Status(ctx, gnb.DeploymentManagerID, gnb.ID)
			if err != nil || status.VnfInstanceID == "" {
				continue // no VNF instance observed for this gNB
			}
			input.Deployments = append(input.Deployments, teiv.Deployment{NfDeploymentID: status.VnfInstanceID, DeploymentManagerID: gnb.DeploymentManagerID})
		}
	}
	return teiv.Build(input)
}

// observedFunctionAttributes reads the TE&IV-relevant attributes of the
// component's managed function from the SMO's mirror of the NF's running
// datastore. Nil when the datastore has not been mirrored or does not
// hold the expected function.
func (s *Server) observedFunctionAttributes(component topology.Component) *teiv.FunctionAttributes {
	if s.deps.CM == nil {
		return nil
	}
	snapshot, ok := s.deps.CM.Get(component.ID)
	if !ok {
		return nil
	}
	root := parseCMReply(snapshot.Body)
	if root == nil {
		return nil
	}
	ioc := component.Role.ManagedFunctionClass()
	for _, managedElement := range childrenWith(root, "ManagedElement") {
		if findChildText(managedElement, "id") != component.ExpectedFunction.ManagedElementID {
			continue
		}
		for _, function := range childrenWith(managedElement, ioc) {
			if findChildText(function, "id") != component.ExpectedFunction.FunctionID {
				continue
			}
			return functionAttributesOf(function, component.Role)
		}
	}
	return nil
}

func functionAttributesOf(function *cmNode, role topology.Role) *teiv.FunctionAttributes {
	attributes := findChild(function, "attributes")
	if attributes == nil {
		return nil
	}
	out := &teiv.FunctionAttributes{}
	int64Leaf := func(tag string) *int64 {
		text := findChildText(attributes, tag)
		if text == "" {
			return nil
		}
		value, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil
		}
		return &value
	}
	int32Leaf := func(tag string) *int32 {
		text := findChildText(attributes, tag)
		if text == "" {
			return nil
		}
		value, err := strconv.ParseInt(text, 10, 32)
		if err != nil {
			return nil
		}
		narrowed := int32(value)
		return &narrowed
	}
	stringLeaf := func(tag string) *string {
		text := findChildText(attributes, tag)
		if text == "" {
			return nil
		}
		return &text
	}
	plmnOf := func(node *cmNode) (teiv.PLMN, bool) {
		plmn := teiv.PLMN{MCC: findChildText(node, "mcc"), MNC: findChildText(node, "mnc")}
		return plmn, plmn.MCC != "" && plmn.MNC != ""
	}
	switch role {
	case topology.RoleODU:
		out.GNBId, out.GNBIdLength, out.GNBDUId = int64Leaf("gNBId"), int32Leaf("gNBIdLength"), int64Leaf("gNBDUId")
	case topology.RoleOCUCP:
		out.GNBId, out.GNBIdLength, out.GNBCUName = int64Leaf("gNBId"), int32Leaf("gNBIdLength"), stringLeaf("gNBCUName")
		// TS 28.541 GNBCUCPFunction.pLMNId is a list keyed mcc/mnc; the
		// TE&IV OCUCPFunction.pLMNId is one container. Only a single
		// entry maps without loss.
		if entries := childrenWith(attributes, "pLMNId"); len(entries) == 1 {
			if plmn, ok := plmnOf(entries[0]); ok {
				out.PLMNId = &plmn
			}
		}
	case topology.RoleOCUUP:
		out.GNBId, out.GNBIdLength = int64Leaf("gNBId"), int32Leaf("gNBIdLength")
		seen := map[teiv.PLMN]bool{}
		for _, entry := range childrenWith(attributes, "pLMNInfoList") {
			if plmn, ok := plmnOf(entry); ok && !seen[plmn] {
				seen[plmn] = true
				out.PLMNIdList = append(out.PLMNIdList, plmn)
			}
		}
	case topology.RoleRIC:
		out.NearRtRicId = int32Leaf("nearRTRICId")
		if node := findChild(attributes, "nearRTRICPLMNID"); node != nil {
			if plmn, ok := plmnOf(node); ok {
				out.PLMNId = &plmn
			}
		}
	}
	return out
}

// teivRow is one entity or relationship as the inventory page lists it.
type teivRow struct {
	Domain     string
	Type       string
	ID         string
	SourceIds  []string
	Attributes []teivAttribute
}

type teivAttribute struct{ Name, Value string }

func teivRows(record *teiv.Record) (entities []teivRow, relationships []teivRow) {
	device := record.Entities
	attribute := func(rows *[]teivAttribute, name string, value any) {
		switch v := value.(type) {
		case nil:
			return
		case *string:
			if v != nil {
				*rows = append(*rows, teivAttribute{name, *v})
			}
		case *int64:
			if v != nil {
				*rows = append(*rows, teivAttribute{name, strconv.FormatInt(*v, 10)})
			}
		case *int32:
			if v != nil {
				*rows = append(*rows, teivAttribute{name, strconv.FormatInt(int64(*v), 10)})
			}
		case string:
			if v != "" {
				*rows = append(*rows, teivAttribute{name, v})
			}
		}
	}
	plmn := func(mcc, mnc *string) string {
		if mcc == nil || mnc == nil {
			return ""
		}
		return *mcc + "/" + *mnc
	}
	for id, entity := range device.ODUFunction {
		row := teivRow{Domain: "RAN", Type: "ODUFunction", ID: id, SourceIds: entity.SourceIds}
		if a := entity.Attributes; a != nil {
			attribute(&row.Attributes, "gNBDUId", a.GNBDUId)
			attribute(&row.Attributes, "gNBId", a.GNBId)
			attribute(&row.Attributes, "gNBIdLength", a.GNBIdLength)
		}
		entities = append(entities, row)
	}
	for id, entity := range device.OCUCPFunction {
		row := teivRow{Domain: "RAN", Type: "OCUCPFunction", ID: id, SourceIds: entity.SourceIds}
		if a := entity.Attributes; a != nil {
			attribute(&row.Attributes, "gNBCUName", a.GNBCUName)
			attribute(&row.Attributes, "gNBId", a.GNBId)
			attribute(&row.Attributes, "gNBIdLength", a.GNBIdLength)
			if a.PLMNId != nil {
				attribute(&row.Attributes, "pLMNId", plmn(a.PLMNId.Mcc, a.PLMNId.Mnc))
			}
		}
		entities = append(entities, row)
	}
	for id, entity := range device.OCUUPFunction {
		row := teivRow{Domain: "RAN", Type: "OCUUPFunction", ID: id, SourceIds: entity.SourceIds}
		if a := entity.Attributes; a != nil {
			attribute(&row.Attributes, "gNBId", a.GNBId)
			attribute(&row.Attributes, "gNBIdLength", a.GNBIdLength)
			var plmns []string
			for key := range a.PLMNIdList {
				plmns = append(plmns, key.Mcc+"/"+key.Mnc)
			}
			sort.Strings(plmns)
			attribute(&row.Attributes, "pLMNIdList", strings.Join(plmns, ", "))
		}
		entities = append(entities, row)
	}
	for id, entity := range device.NearRTRICFunction {
		row := teivRow{Domain: "RAN", Type: "NearRTRICFunction", ID: id, SourceIds: entity.SourceIds}
		if a := entity.Attributes; a != nil {
			attribute(&row.Attributes, "nearRtRicId", a.NearRtRicId)
			if a.PLMNId != nil {
				attribute(&row.Attributes, "pLMNId", plmn(a.PLMNId.Mcc, a.PLMNId.Mnc))
			}
		}
		entities = append(entities, row)
	}
	for id, entity := range device.PhysicalAppliance {
		row := teivRow{Domain: "PHYSICAL", Type: "PhysicalAppliance", ID: id, SourceIds: entity.SourceIds}
		if a := entity.Attributes; a != nil {
			attribute(&row.Attributes, "vendorName", a.VendorName)
			attribute(&row.Attributes, "modelName", a.ModelName)
			attribute(&row.Attributes, "serialNumber", a.SerialNumber)
			attribute(&row.Attributes, "applianceType", a.ApplianceType)
		}
		entities = append(entities, row)
	}
	for id, entity := range device.NFDeployment {
		row := teivRow{Domain: "CLOUD", Type: "NFDeployment", ID: id, SourceIds: entity.SourceIds}
		if a := entity.Attributes; a != nil {
			attribute(&row.Attributes, "nfDeploymentId", a.NfDeploymentId)
			attribute(&row.Attributes, "resourceOrchestrationId", a.ResourceOrchestrationId)
			attribute(&row.Attributes, "serviceOrchestrationId", a.ServiceOrchestrationId)
		}
		entities = append(entities, row)
	}
	sort.Slice(entities, func(i, j int) bool {
		if entities[i].Type != entities[j].Type {
			return entities[i].Type < entities[j].Type
		}
		return entities[i].ID < entities[j].ID
	})
	for _, relationship := range record.Relationships {
		relationships = append(relationships, teivRow{
			Domain: "REL_PHYSICAL_RAN", Type: relationship.Name, ID: relationship.ID, SourceIds: relationship.SourceIds,
			Attributes: []teivAttribute{{relationship.ASideRole, relationship.ASideRef}, {relationship.BSideRole, relationship.BSideRef}},
		})
	}
	return entities, relationships
}

// handleInventoryTEIV — GET /inventory/teiv: the TE&IV-shaped record as a page.
func (s *Server) handleInventoryTEIV(w http.ResponseWriter, r *http.Request) {
	ctx := pongo2.Context{"modules": teivModules()}
	record, err := s.teivRecord(r.Context())
	if err != nil {
		ctx["error"] = err.Error()
	} else {
		ctx["entities"], ctx["relationships"] = teivRows(record)
	}
	s.render(w, "inventory_teiv.html", "inventory-teiv", ctx)
}

// handleInventoryTEIVJSON — GET /inventory/teiv.json: the record as RFC 7951 JSON.
func (s *Server) handleInventoryTEIVJSON(w http.ResponseWriter, r *http.Request) {
	record, err := s.teivRecord(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/yang-data+json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(record)
}

// teivModules names the local modules the record is shaped by, with the
// revision each declares.
func teivModules() []map[string]string {
	var out []map[string]string
	for _, name := range []string{teiv.ModuleRAN, teiv.ModulePhysical, teiv.ModuleCloud, teiv.ModuleRelPhysicalRAN} {
		out = append(out, map[string]string{"name": name, "path": "codecs/api/yang/teiv-dm/" + name + ".yang"})
	}
	return out
}

// gnbTEIVContext adds the gNB's own TE&IV entities to a detail page.
func (s *Server) gnbTEIVContext(ctx context.Context, gnb topology.GNB, components []topology.Component) pongo2.Context {
	out := pongo2.Context{"teiv_json_url": "/inventory/teiv.json"}
	record, err := s.teivRecord(ctx)
	if err != nil {
		out["teiv_error"] = err.Error()
		return out
	}
	own := map[string]bool{}
	for _, component := range components {
		if dn, err := teiv.FunctionDN(component.Role, component.ExpectedFunction.ManagedElementID, component.ExpectedFunction.FunctionID); err == nil {
			own[dn] = true
		}
		own["ManagedElement="+component.ExpectedFunction.ManagedElementID] = true
	}
	if s.deps.NfDeployment != nil {
		if status, err := s.deps.NfDeployment.Status(ctx, gnb.DeploymentManagerID, gnb.ID); err == nil && status.VnfInstanceID != "" {
			own[status.VnfInstanceID] = true
		}
	}
	entities, relationships := teivRows(record)
	var mine []teivRow
	for _, row := range entities {
		if own[row.ID] {
			mine = append(mine, row)
		}
	}
	for _, row := range relationships {
		if len(row.SourceIds) == 2 && own[row.SourceIds[0]] && own[row.SourceIds[1]] {
			mine = append(mine, row)
		}
	}
	out["teiv_rows"] = mine
	return out
}
