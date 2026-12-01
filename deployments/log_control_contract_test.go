package deployments

import (
	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"gopkg.in/yaml.v3"
	"os"
	"testing"
)

func TestShippedLoggingControlPolicies(t *testing.T) {
	for _, tc := range []struct {
		file   string
		path   []string
		native bool
	}{
		{"dev-loopback/ocu-cp.yaml", []string{"oam", "local_config"}, false},
		{"dev-loopback/ocu-up.yaml", []string{"oam", "local_config"}, false},
		{"dev-loopback/odu.yaml", []string{"webservice", "local_config"}, true},
		{"dev-loopback/ric.yaml", []string{"local_console", "policy"}, false},
		{"dev-loopback/smo.yaml", []string{"dashboard", "local_config"}, false},
		{"oai-pnf/odu.yaml", []string{"webservice", "local_config"}, true},
	} {
		t.Run(tc.file, func(t *testing.T) {
			raw, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			var tree map[string]any
			if err = yaml.Unmarshal(raw, &tree); err != nil {
				t.Fatal(err)
			}
			var node any = tree
			for _, key := range tc.path {
				node = node.(map[string]any)[key]
			}
			raw, err = yaml.Marshal(node)
			if err != nil {
				t.Fatal(err)
			}
			var p configconsole.Policy
			if err = yaml.Unmarshal(raw, &p); err != nil {
				t.Fatal(err)
			}
			if p.LogControl == nil {
				t.Fatal("missing explicit live logging policy")
			}
			if err = p.Validate(); err != nil {
				t.Fatal(err)
			}
			required := map[string]bool{"log_level": false, "log_module_levels": false}
			if tc.native {
				required["c_log_module_levels"] = false
			}
			for _, entry := range p.Parameters {
				if _, ok := required[entry.Path]; ok {
					if entry.Activation != configconsole.ActivationRuntime {
						t.Fatal("logging incorrectly marked restart-only", entry.Path)
					}
					required[entry.Path] = true
				}
			}
			for path, found := range required {
				if !found {
					t.Fatal("missing logging allowlist", path)
				}
			}
		})
	}
}
