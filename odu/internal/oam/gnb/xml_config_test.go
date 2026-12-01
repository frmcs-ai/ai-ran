// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"os"
	"path/filepath"
	"testing"
)

const sampleXML = `<?xml version="1.0" encoding="UTF-8"?>
<root xmlns="urn:edgeq:com:nr:gnb">
  <NRCellDU>
    <nCI>1</nCI>
    <nRPCI>137</nRPCI>
    <nRTAC>10</nRTAC>
  </NRCellDU>
  <pLMNInfoList>
    <MCC>404</MCC>
    <MNC>10</MNC>
    <sst>1</sst>
    <sd>0xFFFFFF</sd>
  </pLMNInfoList>
</root>
`

func TestReadXMLField_AndWildcardLocalName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "me_config.xml")
	if err := os.WriteFile(path, []byte(sampleXML), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadXMLField(path, "NRCellDU", "nRPCI", 0)
	if err != nil {
		t.Fatalf("ReadXMLField: %v", err)
	}
	if got != "137" {
		t.Errorf("PCI = %q, want 137", got)
	}
	got, err = ReadXMLField(path, "pLMNInfoList", "MCC", 0)
	if err != nil || got != "404" {
		t.Errorf("MCC = %q err=%v, want 404", got, err)
	}
}

func TestWriteXMLField_AtomicallyUpdatesAndPreserves(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "me_config.xml")
	if err := os.WriteFile(path, []byte(sampleXML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteXMLField(path, "NRCellDU", "nRPCI", "200", 0); err != nil {
		t.Fatalf("WriteXMLField: %v", err)
	}
	got, _ := ReadXMLField(path, "NRCellDU", "nRPCI", 0)
	if got != "200" {
		t.Errorf("after write, PCI = %q, want 200", got)
	}
	// Other fields untouched
	tac, _ := ReadXMLField(path, "NRCellDU", "nRTAC", 0)
	if tac != "10" {
		t.Errorf("TAC = %q, want 10 (unchanged)", tac)
	}
}

func TestReadXMLField_FieldNotFound(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "me_config.xml")
	if err := os.WriteFile(path, []byte(sampleXML), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadXMLField(path, "NRCellDU", "doesNotExist", 0); err == nil {
		t.Error("expected error for missing field")
	}
}
