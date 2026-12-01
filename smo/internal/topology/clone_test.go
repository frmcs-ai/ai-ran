// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package topology

import "testing"

func TestCloneDocumentKeepsEmptyReferenceListsAsArrays(t *testing.T) {
	in := Document{SchemaVersion: CurrentSchemaVersion, Components: []Component{{ID: "du-1"}},
		GNBs: []GNB{{ID: "12347", CUUPComponents: []string{"up-1"}, DUComponents: []string{"du-1"}, RICComponents: []string{}, PLMNs: []PLMN{}}}}
	out := cloneDocument(in)
	if out.GNBs[0].RICComponents == nil {
		t.Fatal("clone turned an empty rics array into null; a gNB without a RIC could not be reconciled after restart")
	}
	out.GNBs[0].DUComponents[0] = "du-2"
	if in.GNBs[0].DUComponents[0] != "du-1" {
		t.Fatal("clone shares the component reference list with the original")
	}
}
