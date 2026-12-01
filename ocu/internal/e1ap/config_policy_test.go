// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"testing"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

func TestParseCNSupport(t *testing.T) {
	tests := map[string]e1apgen.CNSupport{
		"epc":  e1apgen.CNSupport_CEpc,
		"5gc":  e1apgen.CNSupport_C5gc,
		"both": e1apgen.CNSupport_Both,
	}
	for value, want := range tests {
		got, err := parseCNSupport(value)
		if err != nil {
			t.Fatalf("parseCNSupport(%q): %v", value, err)
		}
		if got != want {
			t.Errorf("parseCNSupport(%q) = %v, want %v", value, got, want)
		}
	}
	if _, err := parseCNSupport(""); err == nil {
		t.Fatal("parseCNSupport accepted missing policy")
	}
}
