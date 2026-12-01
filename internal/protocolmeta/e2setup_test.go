// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package protocolmeta

import (
	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"strings"
	"testing"
)

func TestE2SetupSummaryIncludesIdentifiersNotOpaquePayload(t *testing.T) {
	tx := e2apgen.TransactionID(0)
	functions := e2apgen.RANfunctionsList{{Value: e2apgen.RANfunctionItemIEsValue{RANfunctionItem: &e2apgen.RANfunctionItem{RanFunctionID: 2, RanFunctionRevision: 3, RanFunctionDefinition: []byte("SECRET")}}}}
	req := &e2apgen.E2setupRequest{ProtocolIEs: []e2apgen.E2setupRequestIEsEntry{{Value: e2apgen.E2setupRequestIEsValue{TransactionID: &tx}}, {Value: e2apgen.E2setupRequestIEsValue{RANfunctionsList: &functions}}}}
	got := E2SetupRequestSummary(req)
	for _, want := range []string{"transaction_id=0", "id=2 revision=3 definition_bytes=6"} {
		if !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
	if strings.Contains(got, "SECRET") {
		t.Fatal("opaque definition leaked")
	}
	if !strings.Contains(E2SetupRequestSummary(&e2apgen.E2setupRequest{}), "transaction_id=absent") {
		t.Fatal("absent transaction was invented")
	}
}
