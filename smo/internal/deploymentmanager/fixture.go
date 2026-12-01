// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
)

// PackageFixture describes a VNF package to write for tests: one VDU per
// entry, each with a startup configuration and an initial O1 datastore.
type PackageFixture struct {
	VnfdID string
	// Vdus lists vduId → role. Units are named <vduId>.service; the
	// destinations are placed under Destinations/<vduId>/.
	Vdus         []PackageFixtureVDU
	Destinations string
}

// PackageFixtureVDU is one VDU of the fixture.
type PackageFixtureVDU struct {
	VduID       string
	Role        string
	ExtraUnits  []string
	StartOrder  int
	StopOrder   int
	StopWithVnf bool
	// StartupYAML is the startup configuration; when empty a minimal
	// document is written.
	StartupYAML string
	// O1DatastoreJSON is the initial O1 datastore; when empty a minimal
	// ManagedElement document is written.
	O1DatastoreJSON string
}

// WritePackageFixture writes the package into dir and returns its loaded
// form. Tests of this package and of its consumers share it so the shape
// of a package is defined once.
func WritePackageFixture(dir string, fixture PackageFixture) (Package, error) {
	if fixture.VnfdID == "" || len(fixture.Vdus) == 0 || !filepath.IsAbs(fixture.Destinations) {
		return Package{}, fmt.Errorf("package fixture needs a vnfdId, at least one VDU and an absolute destination directory")
	}
	manifest := Package{SchemaVersion: PackageSchemaVersion, VnfdID: fixture.VnfdID, VnfdVersion: "1.0.0", VnfProvider: "MakeMyTechnology",
		VnfProductName: "Test gNB " + fixture.VnfdID, VnfSoftwareVersion: "0.0.0-test", Description: "test package " + fixture.VnfdID, FlavourID: "single-host"}
	for i, vdu := range fixture.Vdus {
		if err := os.MkdirAll(filepath.Join(dir, vdu.VduID), 0o755); err != nil {
			return Package{}, err
		}
		if err := os.MkdirAll(filepath.Join(fixture.Destinations, vdu.VduID), 0o755); err != nil {
			return Package{}, err
		}
		startup := vdu.StartupYAML
		if startup == "" {
			startup = "# test startup configuration\nlog_level: INFO\n"
		}
		if err := os.WriteFile(filepath.Join(dir, vdu.VduID, "startup.yaml"), []byte(startup), 0o644); err != nil {
			return Package{}, err
		}
		datastore := vdu.O1DatastoreJSON
		if datastore == "" {
			datastore = `{"ManagedElement":{"id":"` + vdu.VduID + `"}}`
		}
		if err := os.WriteFile(filepath.Join(dir, vdu.VduID, "o1-datastore.json"), []byte(datastore), 0o644); err != nil {
			return Package{}, err
		}
		manifest.Vdus = append(manifest.Vdus, VDU{VduID: vdu.VduID, Role: vdu.Role, Vendor: InstanceVendor{
			ServiceUnit: vdu.VduID + ".service", ExtraServiceUnits: vdu.ExtraUnits, StartOrder: vdu.StartOrder, StopOrder: vdu.StopOrder, StopWithVnf: vdu.StopWithVnf,
			O1Datastore:          PackageFile{File: vdu.VduID + "/o1-datastore.json", Destination: filepath.Join(fixture.Destinations, vdu.VduID, "o1-cm.json")},
			StartupConfiguration: PackageFile{File: vdu.VduID + "/startup.yaml", Destination: filepath.Join(fixture.Destinations, vdu.VduID, "startup.yaml")},
		}})
		if i == 0 {
			manifest.ExtCps = []ExtCp{{CpdID: "o1", CpConfigID: "o1-config", VduID: vdu.VduID, IPAddresses: []string{"127.0.0.3"}}}
		}
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Package{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, PackageManifestFile), append(encoded, '\n'), 0o644); err != nil {
		return Package{}, err
	}
	return LoadPackage(dir)
}

// FixtureConfig builds a valid deployment manager configuration around
// one fixture package for tests; apiRoot is the O-Cloud's origin.
func FixtureConfig(apiRoot, stateDirectory, artifactStoreDirectory, systemctlPath string, packages ...Package) Config {
	config := Config{SchemaVersion: ConfigSchemaVersion,
		OCloud:      OCloudConfig{OCloudID: "test-cloud", GlobalCloudID: "test-cloud-global", Name: "Test O-Cloud", Description: "one host"},
		Locations:   []LocationConfig{{GlobalLocationID: "lab", Name: "Lab", Description: "the lab"}},
		OCloudSites: []OCloudSiteConfig{{OCloudSiteID: "lab-site", GlobalLocationID: "lab", Name: "Lab site", Description: "the lab site"}},
		ResourceTypes: []ResourceTypeConfig{{ResourceTypeID: "compute-host", Name: "Compute host", Description: "a bare host", Vendor: "test", Model: "vm", Version: "1",
			ResourceKind: "PHYSICAL", ResourceClass: "COMPUTE", AlarmDictionary: fixtureAlarmDictionary()}},
		ResourcePools: []ResourcePoolConfig{{ResourcePoolID: "host-pool", GlobalLocationID: "lab", OCloudSiteID: "lab-site", Name: "Host pool", Description: "the host",
			Resources: []ResourceConfig{{ResourceID: "host-1", ResourceTypeID: "compute-host", Description: "the one host"}}}},
		DeploymentManager: DeploymentManagerConfig{DeploymentManagerID: "host-1", Name: "host 1", Description: "the host's deployment manager", SupportedLocations: []string{"lab"}},
		AlarmService:      AlarmServiceConfig{RetentionPeriod: 7},
		Vendor: VendorConfig{APIRoot: apiRoot, ListenAddress: "127.0.0.1:0", StateDirectory: stateDirectory, ArtifactStoreDirectory: artifactStoreDirectory,
			ArtifactRepositoryURL: "file:///nonexistent/", SystemctlPath: systemctlPath, SoftwareReleasePolicyFile: "/nonexistent/policy.json", AuthMode: "bearer-file",
			BearerTokenFile: "/nonexistent/token", MaxBodyBytes: 1 << 20, MaxQueryResultEntries: 100, MinimumRetentionPeriod: 1,
			ReadHeaderTimeout: "5s", ReadTimeout: "30s", WriteTimeout: "30s", ShutdownTimeout: "5s", AlarmPollInterval: "1h", CallbackTimeout: "5s",
			HostResource: HostResourceConfig{ResourcePoolID: "host-pool", ResourceID: "host-1"},
			Alarms:       AlarmsConfig{ServiceUnitInactive: AlarmReference{AlarmDefinitionID: fixtureAlarmDefinitionID, ProbableCauseID: "unit-inactive", PerceivedSeverity: 1}}},
	}
	for _, pkg := range packages {
		config.VnfPackages = append(config.VnfPackages, VnfPackageConfig{VnfdID: pkg.VnfdID, ArtifactName: pkg.VnfdID + ".tar.gz",
			Vendor: PackageVendor{ArtifactSHA256: strings.Repeat("0", 64)}})
	}
	return config
}

const fixtureAlarmDefinitionID = "6f1d2c3b-0000-4000-8000-000000000001"

// fixtureAlarmDictionary is a complete AlarmDictionary (Table 3.2.6.2.6-1)
// with the one definition and probable cause the fixture configuration
// references.
func fixtureAlarmDictionary() o2ims_inventory.AlarmDictionary {
	return o2ims_inventory.AlarmDictionary{
		AlarmDictionaryId: "compute-host-alarms", AlarmDictionaryVersion: "1.0.0", AlarmDictionarySchemaVersion: "1.0.0",
		EntityType: "compute-host", Vendor: "test",
		ManagementInterfaceId: []o2ims_inventory.AlarmDictionaryManagementInterfaceId{o2ims_inventory.AlarmDictionaryManagementInterfaceIdO2IMS},
		PkNotificationField:   []o2ims_inventory.AlarmDictionaryPkNotificationField{o2ims_inventory.AlarmDictionaryPkNotificationFieldAlarmDefinitionId},
		AlarmDefinition: []o2ims_inventory.AlarmDefinition{{AlarmDefinitionId: uuid.MustParse(fixtureAlarmDefinitionID), AlarmName: "unit-inactive",
			AlarmLastChange: "1.0.0", AlarmChangeType: o2ims_inventory.Added, AlarmDescription: "a VNFC service unit is not active",
			ProposedRepairActions: "heal the VNF instance", ClearingType: o2ims_inventory.Automatic}},
		ProbableCauses: []o2ims_inventory.ProbableCause{{ProbableCauseCode: "unit-inactive", ProbableCauseDescription: "systemd reports the unit inactive"}},
	}
}
