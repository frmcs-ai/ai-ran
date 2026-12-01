package configconsole

import (
	"gopkg.in/yaml.v3"
	"reflect"
	"strings"
	"testing"
)

func TestConfigurationCopyPreservesExactIntegers(t *testing.T) {
	before, err := normalizeYAML([]byte("rrm:\n  t380_ms: 3600000\nmax_counter: 18446744073709551615\nitems:\n  - identity: 9007199254740993\n"))
	if err != nil {
		t.Fatal(err)
	}
	after := cloneMap(before)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("copy changed scalar types: %#v %#v", before, after)
	}
	raw, err := yaml.Marshal(after)
	if err != nil {
		t.Fatal(err)
	}
	for _, number := range []string{"3600000", "18446744073709551615", "9007199254740993"} {
		if !strings.Contains(string(raw), number) {
			t.Fatalf("integer drift: %s", raw)
		}
	}
	after["rrm"].(map[string]any)["t380_ms"] = 8
	if before["rrm"].(map[string]any)["t380_ms"] != 3600000 {
		t.Fatal("copy aliases nested input")
	}
}
