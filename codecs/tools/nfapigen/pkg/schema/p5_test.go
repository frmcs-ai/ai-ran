// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package schema

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadP5RejectsConfiguredKindsWithoutSource(t *testing.T) {
	for _, kind := range []string{"u8_list", "u16_list", "raw"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "definition.json")
			definition := []byte(`{
				"package": "nfapi",
				"func": "Build",
				"params_struct": "Params",
				"tlvs": [{
					"tag": "0x1003",
					"name": "configured_value",
					"kind": "` + kind + `"
				}]
			}`)
			if err := os.WriteFile(path, definition, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := LoadP5(path)
			if err == nil {
				t.Fatalf("LoadP5 accepted %s without a configuration source", kind)
			}
			if !strings.Contains(err.Error(), `tlv "configured_value" needs from or const`) {
				t.Fatalf("LoadP5 error = %q, want missing-source error", err)
			}
		})
	}
}
