// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1xml

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

// A GNBDUFunction with its vendor augmentation and an NRCellDU: three
// modules, so the element namespaces switch twice on the way down.
const document = `{
  "_3gpp-common-managed-element:ManagedElement": [{
    "id": "o-du-1",
    "_3gpp-nr-nrm-gnbdufunction:GNBDUFunction": [{
      "id": "1",
      "attributes": {"gNBId": "12347", "gNBIdLength": 22, "gNBDUId": "1", "gNBDUName": "du"},
      "vendor-mmt-odu-extension:mmtSchedulerPolicy": {
        "maxUesPerSlotDl": 3, "maxUesPerSlotUl": 4, "targetBlerPct": 10, "harqMaxRetx": 3
      }
    }]
  }]
}`

func TestJSONToXMLQualifiesElementsWithModuleNamespaces(t *testing.T) {
	xml, err := JSONToXML([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<ManagedElement xmlns="urn:3gpp:sa5:_3gpp-common-managed-element">`,
		`<GNBDUFunction xmlns="urn:3gpp:sa5:_3gpp-nr-nrm-gnbdufunction">`,
		`<mmtSchedulerPolicy xmlns="urn:mmt:tech:yang:vendor:odu-extension">`,
		`<maxUesPerSlotDl>3</maxUesPerSlotDl>`,
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("XML lacks %s:\n%s", want, xml)
		}
	}
	if strings.Contains(xml, `<attributes xmlns=`) {
		t.Errorf("attributes must inherit the GNBDUFunction namespace:\n%s", xml)
	}
	if strings.Contains(xml, "urn:o-ran:_3gpp") {
		t.Errorf("a namespace was derived from a module name instead of the module's declaration:\n%s", xml)
	}
}

func TestXMLToJSONRoundTripsThroughTheBindings(t *testing.T) {
	xml, err := JSONToXML([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	back, err := XMLToJSON([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	dev := &o1nrm.Device{}
	if err := o1nrm.Unmarshal(back, dev); err != nil {
		t.Fatalf("bindings reject the converted document: %v\n%s", err, back)
	}
	du := dev.ManagedElement["o-du-1"].GNBDUFunction["1"]
	if du.MmtSchedulerPolicy == nil || *du.MmtSchedulerPolicy.TargetBlerPct != 10 {
		t.Fatalf("vendor container lost: %+v", du.MmtSchedulerPolicy)
	}
	if *du.Attributes.GNBId != 12347 {
		t.Fatalf("gNBId: %d", *du.Attributes.GNBId)
	}
	var generic map[string]any
	if err := json.Unmarshal(back, &generic); err != nil {
		t.Fatal(err)
	}
	if _, ok := generic["_3gpp-common-managed-element:ManagedElement"]; !ok {
		t.Fatalf("top-level name is not module-qualified: %s", back)
	}
}

func TestXMLToJSONRejectsWhatTheSchemaDoesNotDeclare(t *testing.T) {
	cases := []struct {
		name string
		xml  string
		want error
	}{
		{"unknown element",
			`<ManagedElement xmlns="urn:3gpp:sa5:_3gpp-common-managed-element"><id>x</id><noSuchLeaf>1</noSuchLeaf></ManagedElement>`,
			ErrUnknownElement},
		{"module-name namespace",
			`<ManagedElement xmlns="urn:o-ran:_3gpp-common-managed-element"><id>x</id></ManagedElement>`,
			nil},
		{"no namespace",
			`<ManagedElement><id>x</id></ManagedElement>`,
			nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := XMLToJSON([]byte(tc.xml))
			if err == nil {
				t.Fatal("accepted")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error %v is not %v", err, tc.want)
			}
		})
	}
	if _, err := JSONToXML([]byte(`{"ManagedElement": []}`)); err == nil {
		t.Fatal("unqualified top-level name accepted")
	}
	if _, err := JSONToXML([]byte(`{"no-such-module:ManagedElement": []}`)); !errors.Is(err, ErrUnknownNamespace) {
		t.Fatalf("unknown module: %v", err)
	}
}

func TestXMLToJSONTypesLeavesPerRFC7951(t *testing.T) {
	xml := `<ManagedElement xmlns="urn:3gpp:sa5:_3gpp-common-managed-element"><id>me</id>` +
		`<GNBDUFunction xmlns="urn:3gpp:sa5:_3gpp-nr-nrm-gnbdufunction"><id>1</id>` +
		`<attributes><gNBId>12347</gNBId><gNBIdLength>22</gNBIdLength><gNBDUId>7</gNBDUId></attributes>` +
		`</GNBDUFunction></ManagedElement>`
	out, err := XMLToJSON([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	// gNBIdLength is an int32 leaf → JSON number; gNBId and gNBDUId are
	// int64 leaves → JSON strings (RFC 7951 clause 6.1).
	if !strings.Contains(s, `"gNBIdLength":22`) {
		t.Errorf("int32 not a JSON number: %s", s)
	}
	if !strings.Contains(s, `"gNBId":"12347"`) || !strings.Contains(s, `"gNBDUId":"7"`) {
		t.Errorf("int64 not a JSON string: %s", s)
	}
}
