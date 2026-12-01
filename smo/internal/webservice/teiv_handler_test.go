// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"testing"

	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

func TestFunctionAttributesOfReadsOnlyWhatTheDatastoreHolds(t *testing.T) {
	tree := parseCMReply(`<rpc-reply><data>
  <ManagedElement><id>o-cu-cp-1</id>
    <GNBCUCPFunction><id>1</id>
      <attributes>
        <gNBId>12347</gNBId><gNBIdLength>24</gNBIdLength><gNBCUName>dev-cu-cp</gNBCUName>
        <pLMNId><mcc>001</mcc><mnc>01</mnc></pLMNId>
      </attributes>
    </GNBCUCPFunction>
    <GNBCUUPFunction><id>1</id>
      <attributes>
        <gNBId>12347</gNBId><gNBIdLength>24</gNBIdLength>
        <pLMNInfoList><mcc>001</mcc><mnc>01</mnc><sst>1</sst></pLMNInfoList>
        <pLMNInfoList><mcc>001</mcc><mnc>01</mnc><sst>2</sst></pLMNInfoList>
      </attributes>
    </GNBCUUPFunction>
    <GNBDUFunction><id>1</id><attributes><gNBId>12347</gNBId><gNBIdLength>24</gNBIdLength><gNBDUId>7</gNBDUId></attributes></GNBDUFunction>
    <NearRTRICFunction><id>1</id><attributes><nearRTRICId>3</nearRTRICId><nearRTRICPLMNID><mcc>001</mcc><mnc>01</mnc></nearRTRICPLMNID></attributes></NearRTRICFunction>
  </ManagedElement>
</data></rpc-reply>`)
	me := childrenWith(tree, "ManagedElement")[0]
	cucp := functionAttributesOf(childrenWith(me, "GNBCUCPFunction")[0], topology.RoleOCUCP)
	if *cucp.GNBId != 12347 || *cucp.GNBIdLength != 24 || *cucp.GNBCUName != "dev-cu-cp" || cucp.PLMNId == nil || cucp.PLMNId.MCC != "001" || cucp.PLMNId.MNC != "01" {
		t.Fatalf("cu-cp: %+v", cucp)
	}
	cuup := functionAttributesOf(childrenWith(me, "GNBCUUPFunction")[0], topology.RoleOCUUP)
	if len(cuup.PLMNIdList) != 1 || cuup.PLMNIdList[0].MCC != "001" || cuup.GNBCUName != nil {
		t.Fatalf("cu-up: %+v", cuup)
	}
	du := functionAttributesOf(childrenWith(me, "GNBDUFunction")[0], topology.RoleODU)
	if *du.GNBDUId != 7 || du.PLMNId != nil {
		t.Fatalf("du: %+v", du)
	}
	ric := functionAttributesOf(childrenWith(me, "NearRTRICFunction")[0], topology.RoleRIC)
	if *ric.NearRtRicId != 3 || ric.PLMNId == nil || ric.PLMNId.MNC != "01" || ric.GNBId != nil {
		t.Fatalf("ric: %+v", ric)
	}
	if functionAttributesOf(&cmNode{Tag: "GNBDUFunction"}, topology.RoleODU) != nil {
		t.Fatal("a function without an attributes container must observe nothing")
	}
}
