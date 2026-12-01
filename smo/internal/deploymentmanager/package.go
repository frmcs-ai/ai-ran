// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// PackageManifestFile is the manifest at the root of a VNF package
// artifact.
const PackageManifestFile = "vnfPackage.json"

// PackageSchemaVersion identifies the vendor-defined manifest layout.
const PackageSchemaVersion = "vendor.vnfPackage/v1"

// O-RAN NF roles a VDU realizes.
const (
	RoleODU       = "O-DU"
	RoleOCUCP     = "O-CU-CP"
	RoleOCUUP     = "O-CU-UP"
	RoleORU       = "O-RU"
	RoleNearRTRIC = "Near-RT RIC"
)

var (
	idPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	unitPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}\.service$`)
	shaPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Package is the manifest of one VNF package plus the directory it was
// unpacked into. The attributes named by ETSI GS NFV-SOL 003 are those the
// VnfInstance representation carries from the VNFD (Table 5.5.2.2-1:
// vnfdId, vnfProvider, vnfProductName, vnfSoftwareVersion, vnfdVersion),
// the one deployment flavour the package offers (instantiatedVnfInfo.
// flavourId), its VDUs (VnfcResourceInfo.vduId) and its external
// connection points (VnfExtCpInfo, 1..N).
type Package struct {
	SchemaVersion      string  `json:"schemaVersion"`
	VnfdID             string  `json:"vnfdId"`
	VnfdVersion        string  `json:"vnfdVersion"`
	VnfProvider        string  `json:"vnfProvider"`
	VnfProductName     string  `json:"vnfProductName"`
	VnfSoftwareVersion string  `json:"vnfSoftwareVersion"`
	Description        string  `json:"description"`
	FlavourID          string  `json:"flavourId"`
	Vdus               []VDU   `json:"vdus"`
	ExtCps             []ExtCp `json:"extCps"`

	dir string
}

// VDU is one virtualisation deployment unit of the package: an O-RAN NF
// instance realized, under vendor, as systemd units on the host.
type VDU struct {
	VduID  string         `json:"vduId"`
	Role   string         `json:"role"`
	Vendor InstanceVendor `json:"vendor"`
}

// ExtCp is one external connection point descriptor of the VNFD with the
// addresses the VDU exposes on it.
type ExtCp struct {
	CpdID       string   `json:"cpdId"`
	CpConfigID  string   `json:"cpConfigId"`
	VduID       string   `json:"vduId"`
	IPAddresses []string `json:"ipAddresses"`
}

// InstanceVendor is the vendor realization of one VDU.
type InstanceVendor struct {
	ServiceUnit          string      `json:"serviceUnit"`
	ExtraServiceUnits    []string    `json:"extraServiceUnits,omitempty"`
	StartOrder           int         `json:"startOrder"`
	StopOrder            int         `json:"stopOrder"`
	StopWithVnf          bool        `json:"stopWithVnf"`
	O1Datastore          PackageFile `json:"o1Datastore"`
	StartupConfiguration PackageFile `json:"startupConfiguration"`
}

// PackageFile names a file inside the package and where the host keeps
// the VDU's copy of it.
type PackageFile struct {
	File        string `json:"file"`
	Destination string `json:"destination"`
}

// ValidRole reports whether role is an O-RAN NF role a VDU may realize.
func ValidRole(role string) bool {
	switch role {
	case RoleODU, RoleOCUCP, RoleOCUUP, RoleORU, RoleNearRTRIC:
		return true
	}
	return false
}

// LoadPackage reads and validates the manifest of an unpacked package.
func LoadPackage(dir string) (Package, error) {
	if !filepath.IsAbs(dir) {
		return Package{}, errors.New("package directory must be absolute")
	}
	body, err := os.ReadFile(filepath.Join(dir, PackageManifestFile))
	if err != nil {
		return Package{}, fmt.Errorf("read %s: %w", PackageManifestFile, err)
	}
	if err := rejectDuplicateKeys(body); err != nil {
		return Package{}, fmt.Errorf("%s: %w", PackageManifestFile, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var pkg Package
	if err := decoder.Decode(&pkg); err != nil {
		return Package{}, fmt.Errorf("%s: %w", PackageManifestFile, err)
	}
	if err := requireEOF(decoder); err != nil {
		return Package{}, fmt.Errorf("%s: %w", PackageManifestFile, err)
	}
	pkg.dir = filepath.Clean(dir)
	if err := pkg.Validate(); err != nil {
		return Package{}, err
	}
	return pkg, nil
}

// Dir is the directory the package was unpacked into.
func (p Package) Dir() string { return p.dir }

// FilePath resolves a package-relative file.
func (p Package) FilePath(relative string) string {
	return filepath.Join(p.dir, filepath.FromSlash(relative))
}

// Validate checks the manifest against this O-Cloud's rules.
func (p Package) Validate() error {
	var errs []error
	if p.SchemaVersion != PackageSchemaVersion {
		errs = append(errs, fmt.Errorf("schemaVersion must be %q", PackageSchemaVersion))
	}
	if !idPattern.MatchString(p.VnfdID) {
		errs = append(errs, errors.New("vnfdId must be a lower-case identifier"))
	}
	for name, value := range map[string]string{"vnfdVersion": p.VnfdVersion, "vnfProvider": p.VnfProvider, "vnfProductName": p.VnfProductName,
		"vnfSoftwareVersion": p.VnfSoftwareVersion, "description": p.Description} {
		if strings.TrimSpace(value) == "" {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
	}
	if !idPattern.MatchString(p.FlavourID) {
		errs = append(errs, errors.New("flavourId must be a lower-case identifier"))
	}
	if len(p.Vdus) == 0 {
		errs = append(errs, errors.New("vdus must contain at least one VDU"))
	}
	seen := map[string]bool{}
	units := map[string]bool{}
	for i, vdu := range p.Vdus {
		prefix := fmt.Sprintf("vdus[%d]", i)
		if !idPattern.MatchString(vdu.VduID) || seen[vdu.VduID] {
			errs = append(errs, fmt.Errorf("%s.vduId must be a unique lower-case identifier", prefix))
		}
		seen[vdu.VduID] = true
		if !ValidRole(vdu.Role) {
			errs = append(errs, fmt.Errorf("%s.role %q is not an O-RAN NF role", prefix, vdu.Role))
		}
		v := vdu.Vendor
		for _, unit := range append([]string{v.ServiceUnit}, v.ExtraServiceUnits...) {
			if !unitPattern.MatchString(unit) {
				errs = append(errs, fmt.Errorf("%s.vendor: unit %q is not a systemd service name", prefix, unit))
			}
			if units[unit] {
				errs = append(errs, fmt.Errorf("%s.vendor: unit %q is owned by another VDU", prefix, unit))
			}
			units[unit] = true
		}
		for name, file := range map[string]PackageFile{"o1Datastore": v.O1Datastore, "startupConfiguration": v.StartupConfiguration} {
			if err := p.validateFile(file); err != nil {
				errs = append(errs, fmt.Errorf("%s.vendor.%s: %w", prefix, name, err))
			}
		}
	}
	if len(p.ExtCps) == 0 {
		errs = append(errs, errors.New("extCps must declare at least one external connection point (VnfExtCpInfo is 1..N)"))
	}
	cps := map[string]bool{}
	for i, cp := range p.ExtCps {
		prefix := fmt.Sprintf("extCps[%d]", i)
		if !idPattern.MatchString(cp.CpdID) || cps[cp.CpdID] || !idPattern.MatchString(cp.CpConfigID) {
			errs = append(errs, fmt.Errorf("%s requires a unique lower-case cpdId and a lower-case cpConfigId", prefix))
		}
		cps[cp.CpdID] = true
		if !seen[cp.VduID] {
			errs = append(errs, fmt.Errorf("%s.vduId %q is not a VDU of the package", prefix, cp.VduID))
		}
		if len(cp.IPAddresses) == 0 {
			errs = append(errs, fmt.Errorf("%s.ipAddresses must hold at least one address", prefix))
		}
		for j, address := range cp.IPAddresses {
			if net.ParseIP(address) == nil {
				errs = append(errs, fmt.Errorf("%s.ipAddresses[%d] %q is not an IP address", prefix, j, address))
			}
		}
	}
	return errors.Join(errs...)
}

func (p Package) validateFile(file PackageFile) error {
	clean := filepath.Clean(filepath.FromSlash(file.File))
	if file.File == "" || filepath.IsAbs(clean) || clean == "." || strings.HasPrefix(clean, "..") {
		return errors.New("file must be a package-relative path")
	}
	info, err := os.Lstat(filepath.Join(p.dir, clean))
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("file %q is not a regular file in the package", file.File)
	}
	if !filepath.IsAbs(file.Destination) {
		return errors.New("destination must be an absolute host path")
	}
	return nil
}

// Vdu returns the VDU with the given id.
func (p Package) Vdu(id string) (VDU, bool) {
	for _, vdu := range p.Vdus {
		if vdu.VduID == id {
			return vdu, true
		}
	}
	return VDU{}, false
}

// VduByRole returns the VDU realizing an O-RAN role.
func (p Package) VduByRole(role string) (VDU, bool) {
	for _, vdu := range p.Vdus {
		if vdu.Role == role {
			return vdu, true
		}
	}
	return VDU{}, false
}

// SortedVdus returns the VDUs sorted by vduId.
func (p Package) SortedVdus() []VDU {
	out := append([]VDU(nil), p.Vdus...)
	sort.Slice(out, func(i, j int) bool { return out[i].VduID < out[j].VduID })
	return out
}

// O1Datastore reads the initial O1 datastore document of one VDU.
func (p Package) O1Datastore(vduID string) (json.RawMessage, error) {
	vdu, ok := p.Vdu(vduID)
	if !ok {
		return nil, fmt.Errorf("package %s has no VDU %q", p.VnfdID, vduID)
	}
	body, err := os.ReadFile(p.FilePath(vdu.Vendor.O1Datastore.File))
	if err != nil {
		return nil, err
	}
	if !json.Valid(body) {
		return nil, fmt.Errorf("VDU %s o1Datastore is not a JSON document", vduID)
	}
	return json.RawMessage(body), nil
}

// vduUnits returns a VDU's service unit followed by its extra units, in
// start order.
func vduUnits(vdu VDU) []string {
	units := make([]string, 0, 1+len(vdu.Vendor.ExtraServiceUnits))
	units = append(units, vdu.Vendor.ServiceUnit)
	units = append(units, vdu.Vendor.ExtraServiceUnits...)
	return units
}

func rejectDuplicateKeys(body []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	return inspectValue(decoder, "$")
}

func inspectValue(decoder *json.Decoder, location string) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := map[string]bool{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, _ := keyToken.(string)
			if seen[key] {
				return fmt.Errorf("duplicate key %q at %s", key, location)
			}
			seen[key] = true
			if err := inspectValue(decoder, location+"."+key); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	case '[':
		index := 0
		for decoder.More() {
			if err := inspectValue(decoder, fmt.Sprintf("%s[%d]", location, index)); err != nil {
				return err
			}
			index++
		}
		_, err = decoder.Token()
		return err
	}
	return nil
}

func requireEOF(decoder *json.Decoder) error {
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing data after the JSON document")
	}
	return nil
}
