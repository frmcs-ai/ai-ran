// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"strings"
	"testing"
)

func TestParseCMReply_HappyPath(t *testing.T) {
	reply := `<?xml version="1.0"?>
<rpc-reply message-id="1" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">
  <data>
    <interfaces xmlns="urn:ietf:params:xml:ns:yang:ietf-interfaces">
      <interface>
        <name>eth0</name>
        <enabled>true</enabled>
      </interface>
    </interfaces>
  </data>
</rpc-reply>`
	got := parseCMReply(reply)
	if got == nil {
		t.Fatal("expected non-nil tree")
	}
	if got.Tag != "data" {
		t.Errorf("root tag = %q, want data", got.Tag)
	}
	if len(got.Children) != 1 {
		t.Fatalf("root children = %d, want 1", len(got.Children))
	}
	ifs := got.Children[0]
	if ifs.Tag != "interfaces" {
		t.Errorf("first child tag = %q, want interfaces", ifs.Tag)
	}
	html := renderCMTreeHTML(got, 0)
	if !strings.Contains(html, "eth0") || !strings.Contains(html, "interface") {
		t.Errorf("rendered html missing expected content: %s", html)
	}
}

func TestParseCMReply_EmptyOrMalformed(t *testing.T) {
	if got := parseCMReply(""); got != nil {
		t.Errorf("empty input should return nil, got %+v", got)
	}
	if got := parseCMReply("not xml"); got != nil {
		t.Errorf("non-xml should return nil, got %+v", got)
	}
	noData := `<rpc-reply><ok/></rpc-reply>`
	if got := parseCMReply(noData); got != nil {
		t.Errorf("reply without <data> should return nil, got %+v", got)
	}
}

func TestPrettyXML_IndentsSingleLineReply(t *testing.T) {
	in := `<rpc-reply message-id="1"><data><a><b>v</b></a></data></rpc-reply>`
	got := prettyXML(in)
	if got == in {
		t.Fatalf("prettyXML returned input unchanged:\n%s", got)
	}
	if !strings.Contains(got, "\n") {
		t.Errorf("output not multiline:\n%s", got)
	}
	if !strings.Contains(got, "  <data>") {
		t.Errorf("data element not indented:\n%s", got)
	}
	if !strings.Contains(got, "<b>v</b>") {
		t.Errorf("leaf body lost:\n%s", got)
	}
}

func TestPrettyXML_MalformedReturnsInput(t *testing.T) {
	in := `<not-xml`
	if got := prettyXML(in); got != in {
		t.Errorf("malformed should pass through, got: %q", got)
	}
}

func TestPrettyXML_EmptyPassthrough(t *testing.T) {
	for _, s := range []string{"", "   "} {
		if got := prettyXML(s); got != s {
			t.Errorf("empty/whitespace mutated: %q -> %q", s, got)
		}
	}
}

func TestComposeNCI_LocalAcceptedRanges(t *testing.T) {
	// The local parser accepts gNB-ID lengths 22..32; the rest is cellLocalId.
	// gNB-ID = 0x123 (291), length 22 → cellBits = 14
	// NCI = (291<<14)|1 = 4,767,745 = 0x48C001
	nci, ok := composeNCI(291, 22, 1)
	if !ok {
		t.Fatal("valid length rejected")
	}
	if nci != 0x48C001 {
		t.Errorf("len=22 nci = 0x%x, want 0x48C001", nci)
	}
	// gNB-ID = 12345 (0x3039), length 24 → cellBits = 12
	// NCI = (12345<<12)|1 = 50,565,121 = 0x3039001
	nci, ok = composeNCI(12345, 24, 1)
	if nci != 0x3039001 {
		t.Errorf("len=24 nci = 0x%x, want 0x3039001", nci)
	}
	// gNB-ID = 12345, length 32 → cellBits = 4; cellLocalId masked to 4 bits.
	nci, ok = composeNCI(12345, 32, 0xF)
	if nci != (12345<<4 | 0xF) {
		t.Errorf("len=32 nci = 0x%x", nci)
	}
}

func TestComposeNCI_RejectsOutOfRangeLength(t *testing.T) {
	if _, ok := composeNCI(1, 50, 1); ok {
		t.Error("out-of-range length was accepted")
	}
	if _, ok := composeNCI(-1, 22, 1); ok {
		t.Error("negative gNB ID was accepted")
	}
	if _, ok := composeNCI(1, 32, 16); ok {
		t.Error("cellLocalId wider than its NCI suffix was accepted")
	}
}

func TestExtractCellSummaries_BuildsNCIAndNCGI(t *testing.T) {
	xml := `<rpc-reply><data>
  <ManagedElement><id>odu1</id>
    <GNBDUFunction><id>1</id>
      <attributes>
        <gNBId>12345</gNBId>
        <gNBIdLength>24</gNBIdLength>
      </attributes>
      <NRCellDU><id>NRCellDU-1</id>
        <attributes>
          <cellLocalId>1</cellLocalId>
          <nRPCI>0</nRPCI>
          <pLMNInfoList><mcc>404</mcc><mnc>10</mnc><sst>1</sst><sd>FF:FF:FF</sd></pLMNInfoList>
          <pLMNInfoList><mcc>404</mcc><mnc>10</mnc><sst>2</sst><sd>00:00:01</sd></pLMNInfoList>
        </attributes>
      </NRCellDU>
    </GNBDUFunction>
  </ManagedElement>
</data></rpc-reply>`
	tree := parseCMReply(xml)
	if tree == nil {
		t.Fatal("parseCMReply nil")
	}
	rows := extractCellSummaries(tree)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.Function != "GNBDUFunction" || r.CellName != "NRCellDU-1" {
		t.Errorf("wrong function/cell: %+v", r)
	}
	if r.NCIHex != "003039001" {
		t.Errorf("NCI hex = %q, want 003039001", r.NCIHex)
	}
	if r.NCIDecimal != "50565121" {
		t.Errorf("NCI decimal = %q, want 50565121", r.NCIDecimal)
	}
	if r.NRPCI != "0" {
		t.Errorf("nRPCI = %q, want 0", r.NRPCI)
	}
	if got := cellRowForTemplate(r)["nrpci"]; got != "0" {
		t.Errorf("template nRPCI = %v, want 0", got)
	}
	if len(r.PLMNs) != 2 {
		t.Fatalf("PLMNs = %d, want 2", len(r.PLMNs))
	}
	if r.PLMNs[0].NCGI != "40410-003039001" {
		t.Errorf("NCGI[0] = %q", r.PLMNs[0].NCGI)
	}
	if r.PLMNs[1].SNSSAI != "sst=2,sd=00:00:01" {
		t.Errorf("SNSSAI[1] = %q", r.PLMNs[1].SNSSAI)
	}
}

func TestExtractCellSummaries_HandlesCUCPCells(t *testing.T) {
	xml := `<rpc-reply><data>
  <ManagedElement><id>ocu1</id>
    <GNBCUCPFunction><id>1</id>
      <attributes>
        <gNBId>12345</gNBId>
        <gNBIdLength>24</gNBIdLength>
      </attributes>
      <NRCellCU><id>NRCellCU-2</id>
        <attributes>
          <cellLocalId>2</cellLocalId>
        </attributes>
      </NRCellCU>
    </GNBCUCPFunction>
  </ManagedElement>
</data></rpc-reply>`
	tree := parseCMReply(xml)
	rows := extractCellSummaries(tree)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].Function != "GNBCUCPFunction" || rows[0].NCIHex != "003039002" {
		t.Errorf("got %+v", rows[0])
	}
}

func TestUniqueModulesFromCaps(t *testing.T) {
	caps := []string{
		"urn:ietf:params:netconf:base:1.0",
		"urn:ietf:params:netconf:capability:writable-running:1.0",
		"urn:ietf:params:xml:ns:yang:ietf-interfaces?module=ietf-interfaces&revision=2018-02-20",
		"urn:o-ran:du:performance?module=o-ran-du-performance",
	}
	got := uniqueModulesFromCaps(caps)
	want := []string{"ietf-interfaces", "o-ran-du-performance"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] got %q, want %q", i, got[i], want[i])
		}
	}
}
