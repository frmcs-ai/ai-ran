// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// checkedInDeployments is the repository deployments tree relative to this package.
const checkedInDeployments = "../../../deployments"

// TestVnfPackagesMatchTheDeploymentManagerRegistration guards the
// "manifest is not the deployment" trap: every VNF package the checked-in
// deployment manager configuration registers must be buildable from its
// package source into an artifact with exactly the pinned digest, must
// declare the registered vnfdId, and must realize the three gNB roles.
func TestVnfPackagesMatchTheDeploymentManagerRegistration(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(checkedInDeployments, "oai-pnf", "o2-deployment-manager.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		SchemaVersion string `json:"schemaVersion"`
		VnfPackages   []struct {
			VnfdID       string `json:"vnfdId"`
			ArtifactName string `json:"artifactName"`
			Vendor       struct {
				ArtifactSHA256 string `json:"artifactSha256"`
			} `json:"vendor"`
		} `json:"vnfPackages"`
		Vendor struct {
			ArtifactRepositoryURL string `json:"artifactRepositoryUrl"`
		} `json:"vendor"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&config); err != nil {
		t.Fatal(err)
	}
	if config.SchemaVersion != ConfigSchemaVersion || len(config.VnfPackages) == 0 {
		t.Fatalf("deployment manager configuration: schema %q, %d packages", config.SchemaVersion, len(config.VnfPackages))
	}
	for _, registered := range config.VnfPackages {
		source, err := filepath.Abs(filepath.Join(checkedInDeployments, "oai-pnf", "nf-deployment-packages", registered.VnfdID))
		if err != nil {
			t.Fatal(err)
		}
		pkg, err := LoadPackage(source)
		if err != nil {
			t.Fatalf("package %s: %v", registered.VnfdID, err)
		}
		if pkg.VnfdID != registered.VnfdID {
			t.Fatalf("package %s carries vnfdId %q", source, pkg.VnfdID)
		}
		roles := map[string]bool{}
		for _, vdu := range pkg.Vdus {
			roles[vdu.Role] = true
			if _, err := pkg.O1Datastore(vdu.VduID); err != nil {
				t.Fatalf("package %s VDU %s O1 datastore: %v", registered.VnfdID, vdu.VduID, err)
			}
		}
		for _, role := range []string{RoleOCUCP, RoleOCUUP, RoleODU} {
			if !roles[role] {
				t.Fatalf("package %s deploys no %s VDU", registered.VnfdID, role)
			}
		}
		artifact := filepath.Join(t.TempDir(), registered.ArtifactName)
		if err := DeterministicTarGzip(source, artifact); err != nil {
			t.Fatal(err)
		}
		digest, err := FileSHA256(artifact)
		if err != nil {
			t.Fatal(err)
		}
		if digest != registered.Vendor.ArtifactSHA256 {
			t.Fatalf("package %s builds to %s but the deployment manager registers %s; rebuild with nf-deployment-packager and update o2-deployment-manager.json, the SMO catalog and the installation seed",
				registered.VnfdID, digest, registered.Vendor.ArtifactSHA256)
		}
	}
}
