// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package teiv

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openconfig/ygot/ygot"

	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

func registration(managedElement, unitType, serial string) o1registration.Registration {
	return o1registration.Registration{Notification: o1registration.NotifyO1Registration{
		SystemDN: "ManagedElement=" + managedElement, OamIPAddress: "127.0.0.3", VendorName: "MakeMyTechnology",
		UnitType: unitType, ModelNumber: "mmt-studio-gnb-" + strings.ToLower(unitType), SerialNumber: serial,
	}}
}

func TestBuildShapesEntitiesAndRelationshipsPerTheLocalModel(t *testing.T) {
	record, err := Build(Input{
		SMOID: "dev-loopback",
		Components: []Component{
			{ID: "o-du-1", Role: topology.RoleODU, ManagedElementID: "o-du-1", FunctionID: "1",
				Observed: &FunctionAttributes{GNBId: ygot.Int64(12347), GNBIdLength: ygot.Int32(24), GNBDUId: ygot.Int64(1)}},
			{ID: "o-cu-cp-1", Role: topology.RoleOCUCP, ManagedElementID: "o-cu-cp-1", FunctionID: "1"},
			{ID: "o-cu-up-1", Role: topology.RoleOCUUP, ManagedElementID: "o-cu-up-1", FunctionID: "1",
				Observed: &FunctionAttributes{GNBId: ygot.Int64(12347), GNBIdLength: ygot.Int32(24), PLMNIdList: []PLMN{{"001", "01"}}}},
			{ID: "near-rt-ric-1", Role: topology.RoleRIC, ManagedElementID: "near-rt-ric-1", FunctionID: "1",
				Observed: &FunctionAttributes{NearRtRicId: ygot.Int32(1), PLMNId: &PLMN{"001", "01"}}},
		},
		Registrations: []o1registration.Registration{registration("o-du-1", "O-DU", "o-du-1"), registration("near-rt-ric-1", "Near-RT-RIC", "near-rt-ric-1")},
		Deployments:   []Deployment{{NfDeploymentID: "6f1c2b7e", DeploymentManagerID: "aws-gnb-host-1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"o-ran-smo-teiv-ran:ODUFunction", "o-ran-smo-teiv-ran:OCUCPFunction", "o-ran-smo-teiv-ran:OCUUPFunction", "o-ran-smo-teiv-ran:NearRTRICFunction",
		"o-ran-smo-teiv-physical:PhysicalAppliance", "o-ran-smo-teiv-cloud:NFDeployment",
		"o-ran-smo-teiv-rel-physical-ran:PHYSICALAPPLIANCE_SERVES_ODUFUNCTION", "o-ran-smo-teiv-rel-physical-ran:PHYSICALAPPLIANCE_SERVES_NEARRTRICFUNCTION",
	} {
		if _, ok := document[key]; !ok {
			t.Fatalf("missing %s in %s", key, raw)
		}
	}
	for _, absent := range []string{"PHYSICALAPPLIANCE_SERVES_OCUCPFUNCTION", "PHYSICALAPPLIANCE_SERVES_OCUUPFUNCTION", "CloudifiedNF", "Site", "ORUFunction"} {
		if strings.Contains(string(raw), absent) {
			t.Fatalf("%s must not appear: no source holds it: %s", absent, raw)
		}
	}
	var dus []struct {
		ID         string   `json:"id"`
		SourceIds  []string `json:"sourceIds"`
		Attributes struct {
			GNBId       string `json:"gNBId"`
			GNBIdLength int32  `json:"gNBIdLength"`
			GNBDUId     string `json:"gNBDUId"`
		} `json:"attributes"`
	}
	if err := json.Unmarshal(document["o-ran-smo-teiv-ran:ODUFunction"], &dus); err != nil {
		t.Fatal(err)
	}
	if len(dus) != 1 || dus[0].ID != "ManagedElement=o-du-1,GNBDUFunction=1" || dus[0].SourceIds[0] != dus[0].ID ||
		dus[0].Attributes.GNBId != "12347" || dus[0].Attributes.GNBIdLength != 24 || dus[0].Attributes.GNBDUId != "1" {
		t.Fatalf("ODUFunction: %+v", dus)
	}
	var cucps []map[string]any
	if err := json.Unmarshal(document["o-ran-smo-teiv-ran:OCUCPFunction"], &cucps); err != nil {
		t.Fatal(err)
	}
	if _, has := cucps[0]["attributes"]; has || cucps[0]["id"] != "ManagedElement=o-cu-cp-1,GNBCUCPFunction=1" {
		t.Fatalf("an unobserved function must carry no attributes: %+v", cucps)
	}
	if !strings.Contains(string(document["o-ran-smo-teiv-ran:OCUUPFunction"]), `"pLMNIdList":[{"mcc":"001","mnc":"01"}]`) {
		t.Fatalf("OCUUPFunction pLMNIdList: %s", document["o-ran-smo-teiv-ran:OCUUPFunction"])
	}
	if !strings.Contains(string(document["o-ran-smo-teiv-ran:NearRTRICFunction"]), `"nearRtRicId":1`) ||
		!strings.Contains(string(document["o-ran-smo-teiv-ran:NearRTRICFunction"]), `"pLMNId":{"mcc":"001","mnc":"01"}`) {
		t.Fatalf("NearRTRICFunction: %s", document["o-ran-smo-teiv-ran:NearRTRICFunction"])
	}
	appliances := string(document["o-ran-smo-teiv-physical:PhysicalAppliance"])
	for _, want := range []string{`"id":"ManagedElement=o-du-1"`, `"applianceType":"O-DU"`, `"modelName":"mmt-studio-gnb-o-du"`, `"serialNumber":"o-du-1"`, `"vendorName":"MakeMyTechnology"`, `"sourceIds":["ManagedElement=o-du-1"]`} {
		if !strings.Contains(appliances, want) {
			t.Fatalf("PhysicalAppliance lacks %s: %s", want, appliances)
		}
	}
	var relationships []map[string]any
	if err := json.Unmarshal(document["o-ran-smo-teiv-rel-physical-ran:PHYSICALAPPLIANCE_SERVES_ODUFUNCTION"], &relationships); err != nil {
		t.Fatal(err)
	}
	relationship := relationships[0]
	if relationship["id"] != "PHYSICALAPPLIANCE_SERVES_ODUFUNCTION/ManagedElement=o-du-1/ManagedElement=o-du-1,GNBDUFunction=1" ||
		len(relationship["sourceIds"].([]any)) != 2 ||
		relationship["served-oduFunction"].([]any)[0] != "/o-ran-smo-teiv-ran:ODUFunction[id='ManagedElement=o-du-1,GNBDUFunction=1']" ||
		relationship["serving-physicalAppliance"].([]any)[0] != "/o-ran-smo-teiv-physical:PhysicalAppliance[id='ManagedElement=o-du-1']" {
		t.Fatalf("relationship: %+v", relationship)
	}
	deployments := string(document["o-ran-smo-teiv-cloud:NFDeployment"])
	for _, want := range []string{`"id":"6f1c2b7e"`, `"nfDeploymentId":"6f1c2b7e"`, `"resourceOrchestrationId":"aws-gnb-host-1"`, `"serviceOrchestrationId":"dev-loopback"`} {
		if !strings.Contains(deployments, want) {
			t.Fatalf("NFDeployment lacks %s: %s", want, deployments)
		}
	}
}

func TestBuildRefusesWhatTheModelCannotRepresent(t *testing.T) {
	if _, err := Build(Input{Components: []Component{{ID: "x", Role: topology.RoleODU, ManagedElementID: "me", FunctionID: "1"}}}); err == nil {
		t.Fatal("missing SMO identity accepted")
	}
	if _, err := Build(Input{SMOID: "s", Components: []Component{{ID: "x", Role: topology.RoleODU, ManagedElementID: "me"}}}); err == nil {
		t.Fatal("missing function id accepted")
	}
	if _, err := Build(Input{SMOID: "s", Components: []Component{{ID: "x", Role: topology.Role("o-ru"), ManagedElementID: "me", FunctionID: "1"}}}); err == nil {
		t.Fatal("unknown role accepted")
	}
	if _, err := Build(Input{SMOID: "s", Deployments: []Deployment{{NfDeploymentID: "d"}}}); err == nil {
		t.Fatal("deployment without its deployment manager accepted")
	}
	if _, err := Build(Input{SMOID: "s", Components: []Component{
		{ID: "a", Role: topology.RoleODU, ManagedElementID: "me", FunctionID: "1"}, {ID: "b", Role: topology.RoleODU, ManagedElementID: "me", FunctionID: "1"},
	}}); err == nil {
		t.Fatal("two components on one managed function accepted")
	}
}
