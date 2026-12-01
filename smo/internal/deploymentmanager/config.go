// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
)

// ConfigSchemaVersion identifies the vendor-defined configuration layout.
const ConfigSchemaVersion = "vendor.o2DeploymentManagerConfig/v2"

// Config is the O-Cloud's configuration. Keys named by the O2ims document
// carry the attributes of the data type they project onto
// (O-RAN.WG6.TS.O2IMS-INTERFACE-R005-v12.00 clause 3.2.6); everything the
// documents do not name is under vendor.
type Config struct {
	SchemaVersion     string                  `json:"schemaVersion"`
	OCloud            OCloudConfig            `json:"oCloud"`
	Locations         []LocationConfig        `json:"locations"`
	OCloudSites       []OCloudSiteConfig      `json:"oCloudSites"`
	ResourceTypes     []ResourceTypeConfig    `json:"resourceTypes"`
	ResourcePools     []ResourcePoolConfig    `json:"resourcePools"`
	DeploymentManager DeploymentManagerConfig `json:"deploymentManager"`
	AlarmService      AlarmServiceConfig      `json:"alarmService"`
	VnfPackages       []VnfPackageConfig      `json:"vnfPackages"`
	Vendor            VendorConfig            `json:"vendor"`
}

// OCloudConfig projects onto OCloudInfo (Table 3.2.6.2.2-1). serviceUri is
// vendor.apiRoot.
type OCloudConfig struct {
	OCloudID      string `json:"oCloudId"`
	GlobalCloudID string `json:"globalCloudId"`
	Name          string `json:"name"`
	Description   string `json:"description"`
}

// LocationConfig projects onto LocationInfo (Table 3.2.6.2.11-1).
type LocationConfig struct {
	GlobalLocationID string `json:"globalLocationId"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	Address          string `json:"address,omitempty"`
}

// OCloudSiteConfig projects onto OCloudSiteInfo (Table 3.2.6.2.12-1); its
// resourcePools are the pools declaring this site.
type OCloudSiteConfig struct {
	OCloudSiteID     string `json:"oCloudSiteId"`
	GlobalLocationID string `json:"globalLocationId"`
	Name             string `json:"name"`
	Description      string `json:"description"`
}

// ResourceTypeConfig projects onto ResourceTypeInfo (Table 3.2.6.2.3-1)
// with its AlarmDictionary (Table 3.2.6.2.6-1) inline.
type ResourceTypeConfig struct {
	ResourceTypeID  string                          `json:"resourceTypeId"`
	Name            string                          `json:"name"`
	Description     string                          `json:"description"`
	Vendor          string                          `json:"vendor"`
	Model           string                          `json:"model"`
	Version         string                          `json:"version"`
	ResourceKind    string                          `json:"resourceKind"`
	ResourceClass   string                          `json:"resourceClass"`
	AlarmDictionary o2ims_inventory.AlarmDictionary `json:"alarmDictionary"`
}

// ResourcePoolConfig projects onto ResourcePoolInfo (Table 3.2.6.2.4-1)
// with its resources.
type ResourcePoolConfig struct {
	ResourcePoolID   string           `json:"resourcePoolId"`
	GlobalLocationID string           `json:"globalLocationId"`
	OCloudSiteID     string           `json:"oCloudSiteId"`
	Name             string           `json:"name"`
	Description      string           `json:"description"`
	Resources        []ResourceConfig `json:"resources"`
}

// ResourceConfig projects onto ResourceInfo (Table 3.2.6.2.7-1).
type ResourceConfig struct {
	ResourceID     string `json:"resourceId"`
	ResourceTypeID string `json:"resourceTypeId"`
	GlobalAssetID  string `json:"globalAssetId,omitempty"`
	Description    string `json:"description"`
}

// DeploymentManagerConfig projects onto DeploymentManagerInfo (Table
// 3.2.6.2.5-1). serviceUri is vendor.apiRoot: the O2dms_DeploymentLifecycle
// API is produced at {apiRoot}/vnflcm/v2 by this same process.
type DeploymentManagerConfig struct {
	DeploymentManagerID string                          `json:"deploymentManagerId"`
	Name                string                          `json:"name"`
	Description         string                          `json:"description"`
	SupportedLocations  []string                        `json:"supportedLocations"`
	Capabilities        []o2ims_inventory.KeyValuePairs `json:"capabilities,omitempty"`
}

// AlarmServiceConfig is the initial AlarmServiceConfiguration (Table
// 3.3.6.2.5-1): retentionPeriod in days. The note of that table gives the
// value a producer-side minimum; vendor.minimumRetentionPeriod is it.
type AlarmServiceConfig struct {
	RetentionPeriod int `json:"retentionPeriod"`
}

// VnfPackageConfig registers one VNF package: the vnfdId its manifest
// declares, the artifact in the repository, and the vendor digest pin.
type VnfPackageConfig struct {
	VnfdID       string        `json:"vnfdId"`
	ArtifactName string        `json:"artifactName"`
	Vendor       PackageVendor `json:"vendor"`
}

type PackageVendor struct {
	ArtifactSHA256 string `json:"artifactSha256"`
}

// VendorConfig is the host-side operational policy.
type VendorConfig struct {
	// APIRoot is {apiRoot} of every API this process produces
	// (ETSI GS NFV-SOL 013 clause 4.1): scheme, host and port, no path.
	APIRoot                   string             `json:"apiRoot"`
	ListenAddress             string             `json:"listenAddress"`
	StateDirectory            string             `json:"stateDirectory"`
	ArtifactStoreDirectory    string             `json:"artifactStoreDirectory"`
	ArtifactRepositoryURL     string             `json:"artifactRepositoryUrl"`
	SystemctlPath             string             `json:"systemctlPath"`
	SoftwareReleasePolicyFile string             `json:"softwareReleasePolicyFile"`
	AuthMode                  string             `json:"authMode"`
	BearerTokenFile           string             `json:"bearerTokenFile"`
	MaxBodyBytes              int64              `json:"maxBodyBytes"`
	MaxQueryResultEntries     int                `json:"maxQueryResultEntries"`
	MinimumRetentionPeriod    int                `json:"minimumRetentionPeriod"`
	ReadHeaderTimeout         string             `json:"readHeaderTimeout"`
	ReadTimeout               string             `json:"readTimeout"`
	WriteTimeout              string             `json:"writeTimeout"`
	ShutdownTimeout           string             `json:"shutdownTimeout"`
	AlarmPollInterval         string             `json:"alarmPollInterval"`
	CallbackTimeout           string             `json:"callbackTimeout"`
	HostResource              HostResourceConfig `json:"hostResource"`
	Alarms                    AlarmsConfig       `json:"alarms"`
}

// HostResourceConfig names the inventory resource alarms are raised
// against: the host every VNFC unit runs on.
type HostResourceConfig struct {
	ResourcePoolID string `json:"resourcePoolId"`
	ResourceID     string `json:"resourceId"`
}

// AlarmsConfig maps the one condition this O-Cloud detects onto the
// AlarmDefinition and ProbableCause of the host resource type's alarm
// dictionary.
type AlarmsConfig struct {
	ServiceUnitInactive AlarmReference `json:"serviceUnitInactive"`
}

// AlarmReference is an alarmDefinitionId of the dictionary, a
// probableCauseCode of its probableCauses, and the perceivedSeverity the
// alarm is raised with (Table 3.3.6.2.2-1: 0 CRITICAL, 1 MAJOR, 2 MINOR,
// 3 WARNING, 4 INDETERMINATE).
type AlarmReference struct {
	AlarmDefinitionID string `json:"alarmDefinitionId"`
	ProbableCauseID   string `json:"probableCauseId"`
	PerceivedSeverity int    `json:"perceivedSeverity"`
}

// Durations are the parsed vendor timeouts.
type Durations struct {
	ReadHeader, Read, Write, Shutdown, AlarmPoll, Callback time.Duration
}

// LoadConfig reads and validates the configuration file.
func LoadConfig(filePath string) (Config, Durations, error) {
	if !filepath.IsAbs(filePath) {
		return Config{}, Durations{}, errors.New("configuration path must be absolute")
	}
	body, err := os.ReadFile(filePath)
	if err != nil {
		return Config{}, Durations{}, err
	}
	return ParseConfig(body)
}

// ParseConfig decodes and validates one configuration document.
func ParseConfig(body []byte) (Config, Durations, error) {
	if err := rejectDuplicateKeys(body); err != nil {
		return Config{}, Durations{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var config Config
	if err := decoder.Decode(&config); err != nil {
		return Config{}, Durations{}, err
	}
	if err := requireEOF(decoder); err != nil {
		return Config{}, Durations{}, err
	}
	durations, err := config.validate()
	if err != nil {
		return Config{}, Durations{}, err
	}
	return config, durations, nil
}

func (c Config) validate() (Durations, error) {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if c.SchemaVersion != ConfigSchemaVersion {
		fail("schemaVersion must be %q", ConfigSchemaVersion)
	}
	if !idPattern.MatchString(c.OCloud.OCloudID) || !idPattern.MatchString(c.OCloud.GlobalCloudID) {
		fail("oCloud.oCloudId and oCloud.globalCloudId must be lower-case identifiers")
	}
	if strings.TrimSpace(c.OCloud.Name) == "" || strings.TrimSpace(c.OCloud.Description) == "" {
		fail("oCloud.name and oCloud.description are required")
	}
	locations := map[string]bool{}
	for i, location := range c.Locations {
		if !idPattern.MatchString(location.GlobalLocationID) || locations[location.GlobalLocationID] || strings.TrimSpace(location.Name) == "" || strings.TrimSpace(location.Description) == "" {
			fail("locations[%d] requires a unique lower-case globalLocationId, a name and a description", i)
		}
		locations[location.GlobalLocationID] = true
	}
	if len(c.Locations) == 0 {
		fail("locations must declare at least one location")
	}
	sites := map[string]bool{}
	for i, site := range c.OCloudSites {
		if !idPattern.MatchString(site.OCloudSiteID) || sites[site.OCloudSiteID] || strings.TrimSpace(site.Name) == "" || strings.TrimSpace(site.Description) == "" {
			fail("oCloudSites[%d] requires a unique lower-case oCloudSiteId, a name and a description", i)
		}
		if !locations[site.GlobalLocationID] {
			fail("oCloudSites[%d].globalLocationId %q is not a declared location", i, site.GlobalLocationID)
		}
		sites[site.OCloudSiteID] = true
	}
	if len(c.OCloudSites) == 0 {
		fail("oCloudSites must declare at least one site")
	}
	types := map[string]ResourceTypeConfig{}
	for i, resourceType := range c.ResourceTypes {
		if _, dup := types[resourceType.ResourceTypeID]; !idPattern.MatchString(resourceType.ResourceTypeID) || dup {
			fail("resourceTypes[%d].resourceTypeId must be a unique lower-case identifier", i)
		}
		for name, value := range map[string]string{"name": resourceType.Name, "description": resourceType.Description, "vendor": resourceType.Vendor, "model": resourceType.Model, "version": resourceType.Version} {
			if strings.TrimSpace(value) == "" {
				fail("resourceTypes[%d].%s is required", i, name)
			}
		}
		switch o2ims_inventory.ResourceTypeInfoResourceKind(resourceType.ResourceKind) {
		case o2ims_inventory.ResourceTypeInfoResourceKindUNDEFINED, o2ims_inventory.ResourceTypeInfoResourceKindPHYSICAL, o2ims_inventory.ResourceTypeInfoResourceKindLOGICAL:
		default:
			fail("resourceTypes[%d].resourceKind %q is not UNDEFINED, PHYSICAL or LOGICAL", i, resourceType.ResourceKind)
		}
		switch o2ims_inventory.ResourceTypeInfoResourceClass(resourceType.ResourceClass) {
		case o2ims_inventory.ResourceTypeInfoResourceClassUNDEFINED, o2ims_inventory.ResourceTypeInfoResourceClassCOMPUTE, o2ims_inventory.ResourceTypeInfoResourceClassNETWORKING, o2ims_inventory.ResourceTypeInfoResourceClassSTORAGE:
		default:
			fail("resourceTypes[%d].resourceClass %q is not UNDEFINED, COMPUTE, NETWORKING or STORAGE", i, resourceType.ResourceClass)
		}
		if err := validateAlarmDictionary(resourceType.AlarmDictionary); err != nil {
			fail("resourceTypes[%d].alarmDictionary: %w", i, err)
		}
		types[resourceType.ResourceTypeID] = resourceType
	}
	if len(c.ResourceTypes) == 0 {
		fail("resourceTypes must declare at least one resource type")
	}
	pools := map[string]bool{}
	resources := map[string]map[string]ResourceConfig{}
	for i, pool := range c.ResourcePools {
		if !idPattern.MatchString(pool.ResourcePoolID) || pools[pool.ResourcePoolID] || strings.TrimSpace(pool.Name) == "" || strings.TrimSpace(pool.Description) == "" {
			fail("resourcePools[%d] requires a unique lower-case resourcePoolId, a name and a description", i)
		}
		if !locations[pool.GlobalLocationID] {
			fail("resourcePools[%d].globalLocationId %q is not a declared location", i, pool.GlobalLocationID)
		}
		if !sites[pool.OCloudSiteID] {
			fail("resourcePools[%d].oCloudSiteId %q is not a declared site", i, pool.OCloudSiteID)
		}
		pools[pool.ResourcePoolID] = true
		if len(pool.Resources) == 0 {
			fail("resourcePools[%d].resources must declare at least one resource", i)
		}
		byID := map[string]ResourceConfig{}
		for j, resource := range pool.Resources {
			if _, dup := byID[resource.ResourceID]; !idPattern.MatchString(resource.ResourceID) || dup || strings.TrimSpace(resource.Description) == "" {
				fail("resourcePools[%d].resources[%d] requires a unique lower-case resourceId and a description", i, j)
			}
			if _, ok := types[resource.ResourceTypeID]; !ok {
				fail("resourcePools[%d].resources[%d].resourceTypeId %q is not a declared resource type", i, j, resource.ResourceTypeID)
			}
			byID[resource.ResourceID] = resource
		}
		resources[pool.ResourcePoolID] = byID
	}
	if len(c.ResourcePools) == 0 {
		fail("resourcePools must declare at least one pool")
	}
	dm := c.DeploymentManager
	if !idPattern.MatchString(dm.DeploymentManagerID) || strings.TrimSpace(dm.Name) == "" || strings.TrimSpace(dm.Description) == "" {
		fail("deploymentManager requires a lower-case deploymentManagerId, a name and a description")
	}
	if len(dm.SupportedLocations) == 0 {
		fail("deploymentManager.supportedLocations must name at least one location")
	}
	for i, location := range dm.SupportedLocations {
		if !locations[location] {
			fail("deploymentManager.supportedLocations[%d] %q is not a declared location", i, location)
		}
	}
	if c.Vendor.MinimumRetentionPeriod <= 0 || c.AlarmService.RetentionPeriod < c.Vendor.MinimumRetentionPeriod {
		fail("alarmService.retentionPeriod (days) must be at least vendor.minimumRetentionPeriod, which must be positive")
	}
	packages := map[string]bool{}
	for i, pkg := range c.VnfPackages {
		if !idPattern.MatchString(pkg.VnfdID) || packages[pkg.VnfdID] {
			fail("vnfPackages[%d].vnfdId must be a unique lower-case identifier", i)
		}
		packages[pkg.VnfdID] = true
		if pkg.ArtifactName == "" || strings.ContainsAny(pkg.ArtifactName, "/\\") {
			fail("vnfPackages[%d].artifactName must be a single path segment", i)
		}
		if !shaPattern.MatchString(pkg.Vendor.ArtifactSHA256) {
			fail("vnfPackages[%d].vendor.artifactSha256 must be a lower-case SHA-256", i)
		}
	}
	if len(c.VnfPackages) == 0 {
		fail("vnfPackages must register at least one package")
	}
	v := c.Vendor
	if root, err := url.Parse(v.APIRoot); err != nil || (root.Scheme != "http" && root.Scheme != "https") || root.Host == "" || root.Path != "" || root.RawQuery != "" || root.Fragment != "" || root.User != nil {
		fail("vendor.apiRoot must be an absolute HTTP(S) origin without path, query, fragment or credentials")
	}
	host, port, err := net.SplitHostPort(v.ListenAddress)
	if err != nil || net.ParseIP(host) == nil || port == "" {
		fail("vendor.listenAddress must be an explicit numeric IP and port")
	}
	for name, value := range map[string]string{"vendor.stateDirectory": v.StateDirectory, "vendor.artifactStoreDirectory": v.ArtifactStoreDirectory,
		"vendor.systemctlPath": v.SystemctlPath, "vendor.softwareReleasePolicyFile": v.SoftwareReleasePolicyFile} {
		if !filepath.IsAbs(value) {
			fail("%s must be absolute", name)
		}
	}
	if repo, err := url.Parse(v.ArtifactRepositoryURL); err != nil || (repo.Scheme != "file" && repo.Scheme != "https" && repo.Scheme != "http") || repo.RawQuery != "" || repo.Fragment != "" || repo.User != nil {
		fail("vendor.artifactRepositoryUrl must be a file://, https:// or loopback http:// URL without credentials, query or fragment")
	}
	if info, err := os.Lstat(v.SystemctlPath); err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o111 == 0 {
		fail("vendor.systemctlPath must be an executable regular non-symbolic-link file")
	}
	if v.MaxBodyBytes <= 0 || v.MaxQueryResultEntries <= 0 {
		fail("vendor.maxBodyBytes and vendor.maxQueryResultEntries must be positive")
	}
	switch v.AuthMode {
	case "bearer-file":
		if !filepath.IsAbs(v.BearerTokenFile) {
			fail("vendor.authMode bearer-file requires an absolute vendor.bearerTokenFile")
		}
	default:
		fail("vendor.authMode must be bearer-file")
	}
	hostResource, ok := resources[v.HostResource.ResourcePoolID][v.HostResource.ResourceID]
	if !ok {
		fail("vendor.hostResource must name a declared resource of a declared pool")
	} else if dictionary, ok := types[hostResource.ResourceTypeID]; ok {
		if !alarmDictionaryDefines(dictionary.AlarmDictionary, v.Alarms.ServiceUnitInactive) {
			fail("vendor.alarms.serviceUnitInactive must reference an alarmDefinitionId and a probableCauseCode of the host resource type's alarm dictionary")
		}
		if severity := v.Alarms.ServiceUnitInactive.PerceivedSeverity; severity < 0 || severity > 4 {
			fail("vendor.alarms.serviceUnitInactive.perceivedSeverity must be 0 (CRITICAL) to 4 (INDETERMINATE)")
		}
	}
	durations := Durations{}
	for name, item := range map[string]struct {
		raw string
		dst *time.Duration
	}{
		"vendor.readHeaderTimeout": {v.ReadHeaderTimeout, &durations.ReadHeader},
		"vendor.readTimeout":       {v.ReadTimeout, &durations.Read},
		"vendor.writeTimeout":      {v.WriteTimeout, &durations.Write},
		"vendor.shutdownTimeout":   {v.ShutdownTimeout, &durations.Shutdown},
		"vendor.alarmPollInterval": {v.AlarmPollInterval, &durations.AlarmPoll},
		"vendor.callbackTimeout":   {v.CallbackTimeout, &durations.Callback},
	} {
		parsed, parseErr := time.ParseDuration(item.raw)
		if parseErr != nil || parsed <= 0 {
			fail("%s must be a positive duration", name)
			continue
		}
		*item.dst = parsed
	}
	return durations, errors.Join(errs...)
}

// validateAlarmDictionary enforces the required attributes and
// enumerations of AlarmDictionary and AlarmDefinition (Tables 3.2.6.2.6-1,
// 3.2.6.2.8-1) and ProbableCause (Table 3.2.6.2.10-1).
func validateAlarmDictionary(d o2ims_inventory.AlarmDictionary) error {
	var errs []error
	for name, value := range map[string]string{"alarmDictionaryId": d.AlarmDictionaryId, "alarmDictionaryVersion": d.AlarmDictionaryVersion,
		"alarmDictionarySchemaVersion": d.AlarmDictionarySchemaVersion, "entityType": d.EntityType, "vendor": d.Vendor} {
		if strings.TrimSpace(value) == "" {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
	}
	if len(d.ManagementInterfaceId) == 0 || len(d.PkNotificationField) == 0 || len(d.AlarmDefinition) == 0 || len(d.ProbableCauses) == 0 {
		errs = append(errs, errors.New("managementInterfaceId, pkNotificationField, alarmDefinition and probableCauses must each hold at least one entry"))
	}
	for i, id := range d.ManagementInterfaceId {
		switch id {
		case o2ims_inventory.AlarmDictionaryManagementInterfaceIdO1, o2ims_inventory.AlarmDictionaryManagementInterfaceIdO2DMS, o2ims_inventory.AlarmDictionaryManagementInterfaceIdO2IMS, o2ims_inventory.AlarmDictionaryManagementInterfaceIdOpenFH:
		default:
			errs = append(errs, fmt.Errorf("managementInterfaceId[%d] %q is not O1, O2DMS, O2IMS or OpenFH", i, id))
		}
	}
	for i, field := range d.PkNotificationField {
		if field != o2ims_inventory.AlarmDictionaryPkNotificationFieldAlarmDefinitionId {
			errs = append(errs, fmt.Errorf("pkNotificationField[%d] %q is not alarmDefinitionId", i, field))
		}
	}
	definitions := map[string]bool{}
	for i, definition := range d.AlarmDefinition {
		id := definition.AlarmDefinitionId.String()
		if definitions[id] {
			errs = append(errs, fmt.Errorf("alarmDefinition[%d].alarmDefinitionId %s is duplicated", i, id))
		}
		definitions[id] = true
		for name, value := range map[string]string{"alarmName": definition.AlarmName, "alarmLastChange": definition.AlarmLastChange,
			"alarmDescription": definition.AlarmDescription, "proposedRepairActions": definition.ProposedRepairActions} {
			if strings.TrimSpace(value) == "" {
				errs = append(errs, fmt.Errorf("alarmDefinition[%d].%s is required", i, name))
			}
		}
		switch definition.AlarmChangeType {
		case o2ims_inventory.Added, o2ims_inventory.Deleted, o2ims_inventory.Modified:
		default:
			errs = append(errs, fmt.Errorf("alarmDefinition[%d].alarmChangeType %q is not added, deleted or modified", i, definition.AlarmChangeType))
		}
		switch definition.ClearingType {
		case o2ims_inventory.Automatic, o2ims_inventory.Manual:
		default:
			errs = append(errs, fmt.Errorf("alarmDefinition[%d].clearingType %q is not automatic or manual", i, definition.ClearingType))
		}
	}
	for i, cause := range d.ProbableCauses {
		if strings.TrimSpace(cause.ProbableCauseCode) == "" || strings.TrimSpace(cause.ProbableCauseDescription) == "" {
			errs = append(errs, fmt.Errorf("probableCauses[%d] requires probableCauseCode and probableCauseDescription", i))
		}
	}
	return errors.Join(errs...)
}

func alarmDictionaryDefines(d o2ims_inventory.AlarmDictionary, reference AlarmReference) bool {
	definition, cause := false, false
	for _, item := range d.AlarmDefinition {
		if item.AlarmDefinitionId.String() == reference.AlarmDefinitionID {
			definition = true
		}
	}
	for _, item := range d.ProbableCauses {
		if item.ProbableCauseCode == reference.ProbableCauseID {
			cause = true
		}
	}
	return definition && cause
}

// ───── Projections onto the O2ims_InfrastructureInventory data types ─────

// OCloudInfo projects the configuration onto OCloudInfo.
func (c Config) OCloudInfo() o2ims_inventory.OCloudInfo {
	return o2ims_inventory.OCloudInfo{OCloudId: c.OCloud.OCloudID, GlobalCloudId: c.OCloud.GlobalCloudID,
		Name: c.OCloud.Name, Description: c.OCloud.Description, ServiceUri: c.Vendor.APIRoot}
}

// DeploymentManagerInfo projects this deployment manager.
func (c Config) DeploymentManagerInfo() o2ims_inventory.DeploymentManagerInfo {
	info := o2ims_inventory.DeploymentManagerInfo{DeploymentManagerId: c.DeploymentManager.DeploymentManagerID,
		Name: c.DeploymentManager.Name, Description: c.DeploymentManager.Description, OCloudId: c.OCloud.OCloudID,
		ServiceUri: c.Vendor.APIRoot, SupportedLocations: append([]string(nil), c.DeploymentManager.SupportedLocations...)}
	if len(c.DeploymentManager.Capabilities) > 0 {
		capabilities := append([]o2ims_inventory.KeyValuePairs(nil), c.DeploymentManager.Capabilities...)
		info.Capabilities = &capabilities
	}
	return info
}

// ResourceTypeInfos projects every resource type; the alarm dictionary is
// referenced by id and, per Table 3.2.6.2.3-1, may also be carried inline.
func (c Config) ResourceTypeInfos() []o2ims_inventory.ResourceTypeInfo {
	out := make([]o2ims_inventory.ResourceTypeInfo, 0, len(c.ResourceTypes))
	for _, resourceType := range c.ResourceTypes {
		dictionary := resourceType.AlarmDictionary
		dictionaryID := dictionary.AlarmDictionaryId
		out = append(out, o2ims_inventory.ResourceTypeInfo{ResourceTypeId: resourceType.ResourceTypeID, Name: resourceType.Name,
			Description: resourceType.Description, Vendor: resourceType.Vendor, Model: resourceType.Model, Version: resourceType.Version,
			ResourceKind: o2ims_inventory.ResourceTypeInfoResourceKind(resourceType.ResourceKind), ResourceClass: o2ims_inventory.ResourceTypeInfoResourceClass(resourceType.ResourceClass),
			AlarmDictionaryId: &dictionaryID, AlarmDictionary: &dictionary})
	}
	return out
}

// AlarmDictionaries lists every alarm dictionary of the resource types.
func (c Config) AlarmDictionaries() []o2ims_inventory.AlarmDictionary {
	out := make([]o2ims_inventory.AlarmDictionary, 0, len(c.ResourceTypes))
	for _, resourceType := range c.ResourceTypes {
		out = append(out, resourceType.AlarmDictionary)
	}
	return out
}

// ResourcePoolInfos projects every pool.
func (c Config) ResourcePoolInfos() []o2ims_inventory.ResourcePoolInfo {
	out := make([]o2ims_inventory.ResourcePoolInfo, 0, len(c.ResourcePools))
	for _, pool := range c.ResourcePools {
		out = append(out, o2ims_inventory.ResourcePoolInfo{ResourcePoolId: pool.ResourcePoolID, OCloudId: c.OCloud.OCloudID,
			GlobalLocationId: pool.GlobalLocationID, OCloudSiteId: pool.OCloudSiteID, Name: pool.Name, Description: pool.Description})
	}
	return out
}

// ResourceInfos projects the resources of one pool.
func (c Config) ResourceInfos(poolID string) ([]o2ims_inventory.ResourceInfo, bool) {
	for _, pool := range c.ResourcePools {
		if pool.ResourcePoolID != poolID {
			continue
		}
		out := make([]o2ims_inventory.ResourceInfo, 0, len(pool.Resources))
		for _, resource := range pool.Resources {
			info := o2ims_inventory.ResourceInfo{ResourceId: resource.ResourceID, ResourcePoolId: poolID, ResourceTypeId: resource.ResourceTypeID, Description: resource.Description}
			if resource.GlobalAssetID != "" {
				asset := resource.GlobalAssetID
				info.GlobalAssetId = &asset
			}
			out = append(out, info)
		}
		return out, true
	}
	return nil, false
}

// LocationInfos projects every location with the sites it hosts.
func (c Config) LocationInfos() []o2ims_inventory.LocationInfo {
	out := make([]o2ims_inventory.LocationInfo, 0, len(c.Locations))
	for _, location := range c.Locations {
		info := o2ims_inventory.LocationInfo{GlobalLocationId: location.GlobalLocationID, Name: location.Name, Description: location.Description}
		if location.Address != "" {
			address := location.Address
			info.Address = &address
		}
		var sites []string
		for _, site := range c.OCloudSites {
			if site.GlobalLocationID == location.GlobalLocationID {
				sites = append(sites, site.OCloudSiteID)
			}
		}
		if len(sites) > 0 {
			info.OCloudSiteIds = &sites
		}
		out = append(out, info)
	}
	return out
}

// OCloudSiteInfos projects every site with the pools declaring it.
func (c Config) OCloudSiteInfos() []o2ims_inventory.OCloudSiteInfo {
	out := make([]o2ims_inventory.OCloudSiteInfo, 0, len(c.OCloudSites))
	for _, site := range c.OCloudSites {
		pools := []string{}
		for _, pool := range c.ResourcePools {
			if pool.OCloudSiteID == site.OCloudSiteID {
				pools = append(pools, pool.ResourcePoolID)
			}
		}
		out = append(out, o2ims_inventory.OCloudSiteInfo{OCloudSiteId: site.OCloudSiteID, GlobalLocationId: site.GlobalLocationID,
			Name: site.Name, Description: site.Description, ResourcePools: pools})
	}
	return out
}

// HostResource is the resource alarms are raised against.
func (c Config) HostResource() ResourceConfig {
	for _, pool := range c.ResourcePools {
		if pool.ResourcePoolID != c.Vendor.HostResource.ResourcePoolID {
			continue
		}
		for _, resource := range pool.Resources {
			if resource.ResourceID == c.Vendor.HostResource.ResourceID {
				return resource
			}
		}
	}
	return ResourceConfig{}
}
