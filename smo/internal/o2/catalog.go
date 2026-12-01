// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o2

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"

	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
)

// PackageRef registers one VNF package in the SMO's catalog: the vnfdId
// its manifest declares, its artifact in the repository and the digest
// pin — the same triple the deployment manager registers.
type PackageRef struct {
	VnfdID         string `yaml:"vnfd_id"`
	ArtifactName   string `yaml:"artifact_name"`
	ArtifactSHA256 string `yaml:"artifact_sha256"`
}

// Catalog is the SMO's copy of the on-boarded VNF packages, keyed by
// vnfdId. The ETSI NFV profile carries no package management API, so the
// SMO materializes the same artifacts the deployment manager registers
// and reads the VNFD-derived data (deployment flavour, VDUs, vendor
// additional parameters, initial O1 datastores) from them.
type Catalog struct {
	packages map[string]deploymentmanager.Package
}

// LoadCatalog fetches, verifies and unpacks every registered package.
func LoadCatalog(ctx context.Context, repositoryURL, storeDirectory string, refs []PackageRef, httpClient *http.Client) (*Catalog, error) {
	if len(refs) == 0 {
		return nil, errors.New("o2: the VNF package catalog must register at least one package")
	}
	if !filepath.IsAbs(storeDirectory) {
		return nil, errors.New("o2: package_store_directory must be absolute")
	}
	store := deploymentmanager.ArtifactStore{Directory: storeDirectory, HTTP: httpClient}
	catalog := &Catalog{packages: map[string]deploymentmanager.Package{}}
	for _, ref := range refs {
		if _, dup := catalog.packages[ref.VnfdID]; dup {
			return nil, fmt.Errorf("o2: package %s is registered twice", ref.VnfdID)
		}
		dir, err := store.Materialize(ctx, repositoryURL, ref.ArtifactName, ref.ArtifactSHA256)
		if err != nil {
			return nil, fmt.Errorf("o2: package %s: %w", ref.VnfdID, err)
		}
		pkg, err := deploymentmanager.LoadPackage(dir)
		if err != nil {
			return nil, fmt.Errorf("o2: package %s: %w", ref.VnfdID, err)
		}
		if pkg.VnfdID != ref.VnfdID {
			return nil, fmt.Errorf("o2: artifact %s declares vnfdId %q, registered as %q", ref.ArtifactName, pkg.VnfdID, ref.VnfdID)
		}
		catalog.packages[ref.VnfdID] = pkg
	}
	return catalog, nil
}

// Packages lists the catalog sorted by vnfdId.
func (c *Catalog) Packages() []deploymentmanager.Package {
	out := make([]deploymentmanager.Package, 0, len(c.packages))
	for _, pkg := range c.packages {
		out = append(out, pkg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].VnfdID < out[j].VnfdID })
	return out
}

// Package returns one package.
func (c *Catalog) Package(vnfdID string) (deploymentmanager.Package, error) {
	pkg, ok := c.packages[vnfdID]
	if !ok {
		return deploymentmanager.Package{}, fmt.Errorf("o2: the package catalog holds no VNFD %q", vnfdID)
	}
	return pkg, nil
}
