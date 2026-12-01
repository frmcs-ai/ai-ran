// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// nf-deployment-packager builds one VNF package artifact: it validates the
// package directory (vnfPackage.json plus the files it names), writes a
// deterministic tar-gzip archive and prints the vnfPackages entry to
// register in the deployment manager configuration (and the SMO's package
// catalog).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
)

func main() {
	source := flag.String("source", "", "package directory holding vnfPackage.json")
	output := flag.String("output", "", "artifact file to create (tar.gz); must not exist")
	flag.Parse()
	if *source == "" || *output == "" {
		log.Fatal("-source and -output are required")
	}
	absSource, err := filepath.Abs(*source)
	if err != nil {
		log.Fatal(err)
	}
	pkg, err := deploymentmanager.LoadPackage(absSource)
	if err != nil {
		log.Fatalf("package: %v", err)
	}
	for _, vdu := range pkg.Vdus {
		if _, err := pkg.O1Datastore(vdu.VduID); err != nil {
			log.Fatalf("package VDU %s: %v", vdu.VduID, err)
		}
	}
	if err := deploymentmanager.DeterministicTarGzip(absSource, *output); err != nil {
		log.Fatalf("artifact: %v", err)
	}
	digest, err := deploymentmanager.FileSHA256(*output)
	if err != nil {
		log.Fatal(err)
	}
	entry := deploymentmanager.VnfPackageConfig{VnfdID: pkg.VnfdID, ArtifactName: filepath.Base(*output),
		Vendor: deploymentmanager.PackageVendor{ArtifactSHA256: digest}}
	encoded, _ := json.MarshalIndent(entry, "", "  ")
	fmt.Fprintf(os.Stdout, "%s\n", encoded)
}
