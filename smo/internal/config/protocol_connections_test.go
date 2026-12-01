package config

import (
	"encoding/json"
	"github.com/mmt/mmt-studio-gnb/smo/internal/protocolscope"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
	"gopkg.in/yaml.v3"
	"os"
	"testing"
)

func TestReviewedProtocolConnectionCatalog(t *testing.T) {
	f, err := os.Open("../../../deployments/aws-devbox/protocol-connections-oai-loopback.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var document struct {
		Connections protocolscope.Catalog `yaml:"protocol_connections"`
	}
	d := yaml.NewDecoder(f)
	d.KnownFields(true)
	if err := d.Decode(&document); err != nil {
		t.Fatal(err)
	}
	if err := document.Connections.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(document.Connections) != 10 {
		t.Fatal("expected six bound interfaces and four explicitly unavailable bindings")
	}
	available := 0
	for _, c := range document.Connections {
		if c.UnavailableReason == "" {
			available++
		}
	}
	if available != 6 {
		t.Fatal("unreviewed connection binding enabled")
	}
}

// Read-only deployment gate, deliberately opt-in. No service is started and no
// startup/credential file is edited. Uses the real host's canonical topology.
func TestProtocolConnectionDeployment(t *testing.T) {
	path := os.Getenv("MMT_PROTOCOL_CONNECTION_CONFIG")
	if path == "" {
		t.Skip("explicit deployment config required")
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateRuntime(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cfg.Dashboard.TopologyFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc topology.Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Dashboard.ProtocolConnections) == 0 {
		t.Fatal("deployment has no explicit connection catalog")
	}
	for _, c := range cfg.Dashboard.ProtocolConnections {
		if err := c.Resolve(doc); err != nil {
			t.Fatal(err)
		}
	}
}
