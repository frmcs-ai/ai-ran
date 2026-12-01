// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import "testing"

// The details pane is tshark's PDML: every kept line is the dissector's
// showname with its byte range; hidden fields and geninfo are dropped and
// nesting is preserved.
func TestParsePDMLKeepsWiresharkLinesAndByteRanges(t *testing.T) {
	raw := []byte(`<?xml version="1.0" encoding="utf-8"?>
<pdml version="0" creator="wireshark/4.2.2">
<packet>
  <proto name="geninfo" pos="0" showname="General information" size="234"><field name="num" pos="0" show="12" showname="Number" size="234"/></proto>
  <proto name="frame" showname="Frame 12: 234 bytes on wire (1872 bits), 234 bytes captured (1872 bits)" size="234" pos="0">
    <field name="frame.len" showname="Frame Length: 234 bytes (1872 bits)" size="0" pos="0" show="234"/>
    <field name="frame.protocols" showname="Protocols in frame: eth:ethertype:ip:sctp:f1ap" hide="yes" size="0" pos="0" show="eth:ethertype:ip:sctp:f1ap"/>
  </proto>
  <proto name="fake-field-wrapper" showname="" size="0" pos="0"><field name="_ws.lua.text" showname="Lua expert holder" size="0" pos="0"/></proto>
  <proto name="f1ap" showname="F1 Application Protocol (F1SetupRequest)" size="172" pos="62">
    <field name="f1ap.F1AP_PDU" showname="F1AP-PDU: initiatingMessage (0)" size="172" pos="62" show="0" value="00">
      <field name="f1ap.initiatingMessage_element" showname="initiatingMessage" size="172" pos="62" show="" value="">
        <field name="f1ap.procedureCode" showname="procedureCode: id-F1Setup (1)" size="1" pos="63" show="1" value="01"/>
        <field name="f1ap.criticality" showname="criticality: reject (0)" size="1" pos="64" show="0" value="00"/>
      </field>
    </field>
  </proto>
</packet>
</pdml>`)
	nodes, err := parsePDML(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].Name != "frame" || nodes[1].Name != "f1ap" {
		t.Fatalf("protocols: %+v", nodes)
	}
	if nodes[0].Show != "Frame 12: 234 bytes on wire (1872 bits), 234 bytes captured (1872 bits)" || len(nodes[0].Children) != 1 {
		t.Fatalf("frame node: %+v", nodes[0])
	}
	pdu := nodes[1].Children[0]
	if pdu.Show != "F1AP-PDU: initiatingMessage (0)" || pdu.Pos != 62 || pdu.Size != 172 {
		t.Fatalf("pdu node: %+v", pdu)
	}
	code := pdu.Children[0].Children[0]
	if code.Name != "f1ap.procedureCode" || code.Show != "procedureCode: id-F1Setup (1)" || code.Pos != 63 || code.Size != 1 {
		t.Fatalf("procedureCode node: %+v", code)
	}
	if _, err := parsePDML([]byte("<pdml></pdml>")); err == nil {
		t.Fatal("a PDML document without exactly one packet must be rejected")
	}
}
