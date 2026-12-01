// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package intent

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const deltaBase = `{
  "_3gpp-common-managed-element:ManagedElement": [{
    "id": "o-du-1",
    "_3gpp-nr-nrm-gnbdufunction:GNBDUFunction": [{
      "id": "1",
      "_3gpp-nr-nrm-gnbdufunction:attributes": {"gNBId": "12347", "gNBIdLength": 24, "gNBDUName": "oai-du-1"},
      "_3gpp-nr-nrm-nrcelldu:NRCellDU": [{
        "id": "NRCellDU-1",
        "_3gpp-nr-nrm-nrcelldu:attributes": {
          "nRPCI": 0, "arfcnDL": 640008, "bSChannelBwDL": 100,
          "pLMNInfoList": [{"mcc": "001", "mnc": "01", "sd": "FF:FF:FF", "sst": 1}]
        }
      }]
    }]
  }]
}`

func TestDeltaOfIdenticalDocumentsIsEmpty(t *testing.T) {
	reformatted := strings.ReplaceAll(deltaBase, "\n", " ")
	patch, changed, err := Delta([]byte(deltaBase), []byte(reformatted))
	if err != nil || changed || patch != nil {
		t.Fatalf("identical documents: patch=%s changed=%v err=%v", patch, changed, err)
	}
}

func TestDeltaKeepsOnlyChangedLeavesWithHierarchyKeys(t *testing.T) {
	desired := strings.Replace(deltaBase, `"nRPCI": 0`, `"nRPCI": 7`, 1)
	desired = strings.Replace(desired, `"sst": 1`, `"sst": 2`, 1)
	patch, changed, err := Delta([]byte(deltaBase), []byte(desired))
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	var got map[string]any
	if err := json.Unmarshal(patch, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"_3gpp-common-managed-element:ManagedElement": []any{map[string]any{
			"id": "o-du-1",
			"_3gpp-nr-nrm-gnbdufunction:GNBDUFunction": []any{map[string]any{
				"id": "1",
				"_3gpp-nr-nrm-nrcelldu:NRCellDU": []any{map[string]any{
					"id": "NRCellDU-1",
					"_3gpp-nr-nrm-nrcelldu:attributes": map[string]any{
						"nRPCI":        float64(7),
						"pLMNInfoList": []any{map[string]any{"mcc": "001", "mnc": "01", "sd": "FF:FF:FF", "sst": float64(2)}},
					},
				}},
			}},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("patch=%s", patch)
	}
	// The untouched function attributes (gNBId, gNBDUName) must not be claimed.
	if strings.Contains(string(patch), "gNBDUName") || strings.Contains(string(patch), "arfcnDL") {
		t.Fatalf("patch claims untouched leaves: %s", patch)
	}
}

func TestDeltaRoundTripsThroughApplyDelta(t *testing.T) {
	desired := strings.Replace(deltaBase, `"bSChannelBwDL": 100`, `"bSChannelBwDL": 40`, 1)
	patch, changed, err := Delta([]byte(deltaBase), []byte(desired))
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	merged, err := ApplyDelta([]byte(deltaBase), patch)
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(merged, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(desired), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged=%s\nwant=%s", merged, desired)
	}
}

func TestDeltaRejectsRemovals(t *testing.T) {
	noPCI := strings.Replace(deltaBase, `"nRPCI": 0, `, "", 1)
	if _, _, err := Delta([]byte(deltaBase), []byte(noPCI)); err == nil || !strings.Contains(err.Error(), "nRPCI is removed") {
		t.Fatalf("removed leaf accepted: %v", err)
	}
	noCell := strings.Replace(deltaBase, `"_3gpp-nr-nrm-nrcelldu:NRCellDU": [{`, `"_3gpp-nr-nrm-nrcelldu:NRCellDU": [], "x": [{`, 1)
	if _, _, err := Delta([]byte(deltaBase), []byte(noCell)); err == nil || !strings.Contains(err.Error(), "NRCellDU[id=NRCellDU-1] is removed") {
		t.Fatalf("removed hierarchy entry accepted: %v", err)
	}
}

func TestDeltaRejectsNonObjectDocuments(t *testing.T) {
	for _, body := range []string{"", "[]", "{}", "null", "not json"} {
		if _, _, err := Delta([]byte(deltaBase), []byte(body)); err == nil {
			t.Fatalf("accepted desired document %q", body)
		}
	}
}
