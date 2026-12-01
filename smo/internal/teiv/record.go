// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package teiv builds the SMO's topology and inventory record in the shape
// of the local O-RAN TE&IV data model (codecs/api/yang/teiv-dm,
// O-RAN.WG10.TS.TE&IV-DM.0-R005-v05.00, specs/oran/wg10/):
//
//   - RAN domain entities ODUFunction, OCUCPFunction, OCUUPFunction and
//     NearRTRICFunction — one per registered gNB component; their
//     attributes are what the NF's running O1 datastore holds (TS 28.541
//     GNBDUFunction / GNBCUCPFunction / GNBCUUPFunction, O-RAN
//     NearRTRICFunction), never what an operator typed;
//   - Physical domain PhysicalAppliance — one per NF that has sent
//     notifyO1Registration (vendorName, modelNumber → modelName,
//     serialNumber, unitType → applianceType);
//   - Cloud domain NFDeployment — one per O2 NfDeployment the SMO created
//     (nfDeploymentId, resourceOrchestrationId = the O2 deployment manager,
//     serviceOrchestrationId = this SMO);
//   - the PHYSICALAPPLIANCE_SERVES_* relationships of
//     o-ran-smo-teiv-rel-physical-ran between an appliance and the functions
//     its ManagedElement serves.
//
// The local model carries no RAN↔cloud relationship, so no relationship
// between NFDeployment and the functions is emitted; its cloud-internal
// relationships need namespace, cluster, site or CloudifiedNF sources this
// deployment does not have.
//
// Entity instance identifiers are the native source identifiers
// (Origin_Entity_Mapping_Grp.sourceIds): the 3GPP DN of the managed
// function for RAN entities, the registration's systemDN for appliances
// and the O2 nfDeploymentId for deployments. Entities are encoded per RFC
// 7951 through the ygot types generated from the modules; relationship
// instances are encoded per the biDirectionalTopologyRelationship
// substatements of their module (id, sourceIds, and the aSide/bSide role
// leaf-lists holding instance-identifiers).
package teiv

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/openconfig/ygot/ygot"

	teivdm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/teiv-dm"
	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// Module names of the local TE&IV data model (RFC 7951 member prefixes).
const (
	ModuleRAN             = "o-ran-smo-teiv-ran"
	ModulePhysical        = "o-ran-smo-teiv-physical"
	ModuleCloud           = "o-ran-smo-teiv-cloud"
	ModuleRelPhysicalRAN  = "o-ran-smo-teiv-rel-physical-ran"
	relationshipBSideRole = "serving-physicalAppliance"
)

// PLMN is a mcc/mnc pair as carried by types3gpp:PLMNId.
type PLMN struct {
	MCC string
	MNC string
}

// FunctionAttributes are the attributes of one managed function as read
// from the NF's running O1 datastore — only those the TE&IV RAN entities
// carry. A nil pointer means the datastore does not hold that leaf.
type FunctionAttributes struct {
	GNBId       *int64
	GNBIdLength *int32
	GNBDUId     *int64
	GNBCUName   *string
	PLMNId      *PLMN
	PLMNIdList  []PLMN
	NearRtRicId *int32
}

// Component is one registered gNB component: its topology identity plus
// what has been observed of its managed function. Observed is nil until
// the SMO has mirrored the NF's running datastore.
type Component struct {
	ID               string
	Role             topology.Role
	ManagedElementID string
	FunctionID       string
	Observed         *FunctionAttributes
}

// Deployment is one O2 NfDeployment the SMO created for a gNB.
type Deployment struct {
	NfDeploymentID      string
	DeploymentManagerID string
}

// Input is everything the record is derived from.
type Input struct {
	SMOID         string
	Components    []Component
	Registrations []o1registration.Registration
	Deployments   []Deployment
}

// Relationship is one instance of a biDirectionalTopologyRelationship.
// ASideRole / BSideRole are the leaf-list identifiers the module declares
// on each side; ASideRef / BSideRef are the instance-identifiers those
// leaf-lists hold — the aSide role names the entity served, the bSide
// role names the appliance serving it.
type Relationship struct {
	Module    string
	Name      string
	ID        string
	SourceIds []string
	ASideRole string
	ASideRef  string
	BSideRole string
	BSideRef  string
}

// Record is the TE&IV-shaped topology and inventory of this SMO.
type Record struct {
	Entities      *teivdm.Device
	Relationships []Relationship
}

// function describes how one component role maps onto the model.
type function struct {
	ioc          string // TS 28.541 / O-RAN IOC that the O1 DN names
	entity       string // TE&IV RAN entity type
	relationship string
	aSideRole    string
}

var functions = map[topology.Role]function{
	topology.RoleODU:   {"GNBDUFunction", "ODUFunction", "PHYSICALAPPLIANCE_SERVES_ODUFUNCTION", "served-oduFunction"},
	topology.RoleOCUCP: {"GNBCUCPFunction", "OCUCPFunction", "PHYSICALAPPLIANCE_SERVES_OCUCPFUNCTION", "served-ocucpFunction"},
	topology.RoleOCUUP: {"GNBCUUPFunction", "OCUUPFunction", "PHYSICALAPPLIANCE_SERVES_OCUUPFUNCTION", "served-ocuupFunction"},
	topology.RoleRIC:   {"NearRTRICFunction", "NearRTRICFunction", "PHYSICALAPPLIANCE_SERVES_NEARRTRICFUNCTION", "served-nearRTRICFunction"},
}

// FunctionDN is the 3GPP distinguished name of a component's managed
// function under its ManagedElement — the native identifier of the RAN
// entity and its only sourceId.
func FunctionDN(role topology.Role, managedElementID, functionID string) (string, error) {
	spec, ok := functions[role]
	if !ok {
		return "", fmt.Errorf("teiv: role %q has no RAN entity in the local model", role)
	}
	if strings.TrimSpace(managedElementID) == "" || strings.TrimSpace(functionID) == "" {
		return "", errors.New("teiv: a managed function needs a ManagedElement id and a function id")
	}
	return o1registration.SystemDN(managedElementID) + "," + spec.ioc + "=" + functionID, nil
}

// InstanceIdentifier is the RFC 7951 instance-identifier of a top-level
// TE&IV entity.
func InstanceIdentifier(module, entity, id string) string {
	return "/" + module + ":" + entity + "[id='" + strings.ReplaceAll(id, "'", "''") + "']"
}

// Build derives the record. It fails on a component the model cannot
// represent; it never invents an attribute the sources do not hold.
func Build(in Input) (*Record, error) {
	if strings.TrimSpace(in.SMOID) == "" {
		return nil, errors.New("teiv: the SMO identity (serviceOrchestrationId) is required")
	}
	record := &Record{Entities: &teivdm.Device{}}
	registrations := make(map[string]o1registration.Registration, len(in.Registrations))
	for _, registration := range in.Registrations {
		registrations[registration.Notification.SystemDN] = registration
	}
	for _, component := range in.Components {
		spec, ok := functions[component.Role]
		if !ok {
			return nil, fmt.Errorf("teiv: component %q: role %q has no RAN entity in the local model", component.ID, component.Role)
		}
		dn, err := FunctionDN(component.Role, component.ManagedElementID, component.FunctionID)
		if err != nil {
			return nil, fmt.Errorf("teiv: component %q: %w", component.ID, err)
		}
		if err := addFunction(record.Entities, component, dn); err != nil {
			return nil, fmt.Errorf("teiv: component %q: %w", component.ID, err)
		}
		systemDN := o1registration.SystemDN(component.ManagedElementID)
		registration, ok := registrations[systemDN]
		if !ok {
			continue
		}
		if err := addAppliance(record.Entities, systemDN, registration.Notification); err != nil {
			return nil, fmt.Errorf("teiv: component %q: %w", component.ID, err)
		}
		record.Relationships = append(record.Relationships, Relationship{
			Module: ModuleRelPhysicalRAN, Name: spec.relationship,
			ID:        spec.relationship + "/" + systemDN + "/" + dn,
			SourceIds: []string{systemDN, dn},
			ASideRole: spec.aSideRole, ASideRef: InstanceIdentifier(ModuleRAN, spec.entity, dn),
			BSideRole: relationshipBSideRole, BSideRef: InstanceIdentifier(ModulePhysical, "PhysicalAppliance", systemDN),
		})
	}
	for _, deployment := range in.Deployments {
		if strings.TrimSpace(deployment.NfDeploymentID) == "" || strings.TrimSpace(deployment.DeploymentManagerID) == "" {
			return nil, errors.New("teiv: an NFDeployment needs the O2 nfDeploymentId and its deployment manager")
		}
		if _, exists := record.Entities.NFDeployment[deployment.NfDeploymentID]; exists {
			return nil, fmt.Errorf("teiv: NFDeployment %q listed twice", deployment.NfDeploymentID)
		}
		entity, err := record.Entities.NewNFDeployment(deployment.NfDeploymentID)
		if err != nil {
			return nil, err
		}
		entity.SourceIds = []string{deployment.NfDeploymentID}
		entity.Attributes = &teivdm.ORanSmoTeivCloud_NFDeployment_Attributes{
			NfDeploymentId:          ygot.String(deployment.NfDeploymentID),
			ResourceOrchestrationId: ygot.String(deployment.DeploymentManagerID),
			ServiceOrchestrationId:  ygot.String(in.SMOID),
		}
	}
	sort.Slice(record.Relationships, func(i, j int) bool { return record.Relationships[i].ID < record.Relationships[j].ID })
	if err := record.Entities.Validate(); err != nil {
		return nil, fmt.Errorf("teiv: record does not satisfy the local model: %w", err)
	}
	return record, nil
}

func addFunction(device *teivdm.Device, component Component, dn string) error {
	observed := component.Observed
	switch component.Role {
	case topology.RoleODU:
		if _, exists := device.ODUFunction[dn]; exists {
			return fmt.Errorf("managed function %s listed twice", dn)
		}
		entity, err := device.NewODUFunction(dn)
		if err != nil {
			return err
		}
		entity.SourceIds = []string{dn}
		if observed != nil {
			entity.Attributes = &teivdm.ORanSmoTeivRan_ODUFunction_Attributes{GNBDUId: observed.GNBDUId, GNBId: observed.GNBId, GNBIdLength: observed.GNBIdLength}
		}
	case topology.RoleOCUCP:
		if _, exists := device.OCUCPFunction[dn]; exists {
			return fmt.Errorf("managed function %s listed twice", dn)
		}
		entity, err := device.NewOCUCPFunction(dn)
		if err != nil {
			return err
		}
		entity.SourceIds = []string{dn}
		if observed != nil {
			attributes := &teivdm.ORanSmoTeivRan_OCUCPFunction_Attributes{GNBCUName: observed.GNBCUName, GNBId: observed.GNBId, GNBIdLength: observed.GNBIdLength}
			if observed.PLMNId != nil {
				attributes.PLMNId = &teivdm.ORanSmoTeivRan_OCUCPFunction_Attributes_PLMNId{Mcc: ygot.String(observed.PLMNId.MCC), Mnc: ygot.String(observed.PLMNId.MNC)}
			}
			entity.Attributes = attributes
		}
	case topology.RoleOCUUP:
		if _, exists := device.OCUUPFunction[dn]; exists {
			return fmt.Errorf("managed function %s listed twice", dn)
		}
		entity, err := device.NewOCUUPFunction(dn)
		if err != nil {
			return err
		}
		entity.SourceIds = []string{dn}
		if observed != nil {
			attributes := &teivdm.ORanSmoTeivRan_OCUUPFunction_Attributes{GNBId: observed.GNBId, GNBIdLength: observed.GNBIdLength}
			for _, plmn := range observed.PLMNIdList {
				if _, err := attributes.NewPLMNIdList(plmn.MCC, plmn.MNC); err != nil {
					return err
				}
			}
			entity.Attributes = attributes
		}
	case topology.RoleRIC:
		if _, exists := device.NearRTRICFunction[dn]; exists {
			return fmt.Errorf("managed function %s listed twice", dn)
		}
		entity, err := device.NewNearRTRICFunction(dn)
		if err != nil {
			return err
		}
		entity.SourceIds = []string{dn}
		if observed != nil {
			attributes := &teivdm.ORanSmoTeivRan_NearRTRICFunction_Attributes{NearRtRicId: observed.NearRtRicId}
			if observed.PLMNId != nil {
				attributes.PLMNId = &teivdm.ORanSmoTeivRan_NearRTRICFunction_Attributes_PLMNId{Mcc: ygot.String(observed.PLMNId.MCC), Mnc: ygot.String(observed.PLMNId.MNC)}
			}
			entity.Attributes = attributes
		}
	default:
		return fmt.Errorf("role %q has no RAN entity in the local model", component.Role)
	}
	return nil
}

func addAppliance(device *teivdm.Device, systemDN string, notification o1registration.NotifyO1Registration) error {
	if _, exists := device.PhysicalAppliance[systemDN]; exists {
		return nil // one appliance per registered ManagedElement, shared by its functions
	}
	entity, err := device.NewPhysicalAppliance(systemDN)
	if err != nil {
		return err
	}
	entity.SourceIds = []string{systemDN}
	attributes := &teivdm.ORanSmoTeivPhysical_PhysicalAppliance_Attributes{}
	set := func(target **string, value string) {
		if value != "" {
			*target = ygot.String(value)
		}
	}
	set(&attributes.VendorName, notification.VendorName)
	set(&attributes.ModelName, notification.ModelNumber)
	set(&attributes.SerialNumber, notification.SerialNumber)
	set(&attributes.ApplianceType, notification.UnitType)
	if attributes.VendorName != nil || attributes.ModelName != nil || attributes.SerialNumber != nil || attributes.ApplianceType != nil {
		entity.Attributes = attributes
	}
	return nil
}

// MarshalJSON encodes the record as one RFC 7951 JSON object: the entity
// lists as emitted from the generated types (module-qualified member
// names, int64 as strings), and each relationship list under its
// module-qualified relationship name.
func (r *Record) MarshalJSON() ([]byte, error) {
	if r == nil || r.Entities == nil {
		return nil, errors.New("teiv: empty record")
	}
	encoded, err := ygot.EmitJSON(r.Entities, &ygot.EmitJSONConfig{
		Format: ygot.RFC7951, RFC7951Config: &ygot.RFC7951JSONConfig{AppendModuleName: true},
	})
	if err != nil {
		return nil, fmt.Errorf("teiv: encode entities: %w", err)
	}
	document := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(encoded), &document); err != nil {
		return nil, fmt.Errorf("teiv: entities are not a JSON object: %w", err)
	}
	byName := map[string][]map[string]any{}
	for _, relationship := range r.Relationships {
		key := relationship.Module + ":" + relationship.Name
		byName[key] = append(byName[key], map[string]any{
			"id":                   relationship.ID,
			"sourceIds":            relationship.SourceIds,
			relationship.ASideRole: []string{relationship.ASideRef},
			relationship.BSideRole: []string{relationship.BSideRef},
		})
	}
	for key, instances := range byName {
		raw, err := json.Marshal(instances)
		if err != nil {
			return nil, err
		}
		document[key] = raw
	}
	return json.Marshal(document)
}
