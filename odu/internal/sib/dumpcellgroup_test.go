// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"encoding/hex"
	"os"
	"testing"
)

// TestDumpCellGroupHex writes the masterCellGroup octets to the path in
// GNB_DUMP_CELLGROUP so an INDEPENDENT ASN.1 decoder can check them.
// Our own codec round-tripping a structure only proves the encoder and
// decoder agree with each other; a shared misreading of the spec looks
// identical. Skipped unless the variable is set.
func TestDumpCellGroupHex(t *testing.T) {
	out := os.Getenv("GNB_DUMP_CELLGROUP")
	if out == "" {
		t.Skip("set GNB_DUMP_CELLGROUP=<path> to dump")
	}
	raw, err := buildSetupCellGroup(oracleRRCSetupConfig(t))
	if err != nil {
		t.Fatalf("buildSetupCellGroup: %v", err)
	}
	if err := os.WriteFile(out, []byte(hex.EncodeToString(raw)), 0o644); err != nil {
		t.Fatalf("write %s: %v", out, err)
	}
	t.Logf("wrote %d bytes of masterCellGroup to %s", len(raw), out)
}
