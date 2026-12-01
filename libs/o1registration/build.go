// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1registration

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// Identity is what an NF knows about itself when it announces: the
// ManagedElement it serves, its NETCONF endpoint and host key, and the
// vendor management endpoints it exposes.
type Identity struct {
	// ManagedElementIDs are the ManagedElement instances in the running
	// O1 datastore; exactly one is required.
	ManagedElementIDs []string
	// NetconfBindAddr is the NETCONF/SSH listener (ip:port).
	NetconfBindAddr string
	// HostKeyPath is the NETCONF SSH host key file.
	HostKeyPath string
	// Vendor lists the vendor HTTP surfaces this NF serves.
	Vendor          VendorSurfaces
	SoftwareVersion string
	RestartReason   string
}

// VendorSurfaces are the vendor management URLs an NF carries in
// additionalInformation. The observability snapshot is what every NF
// serves; the effective-configuration document and the local
// configuration editor exist only on NFs that have them (the Near-RT
// RIC has no effective startup-configuration contract).
type VendorSurfaces struct {
	ObservabilitySnapshotURL string
	EffectiveConfigURL       string
	EffectiveConfigInstance  string
	LocalConfigURL           string
}

// DashboardSurfaces describes an NF whose single vendor dashboard
// (ip:port) serves /api/v1/observability, /api/v1/effective-config and
// /local-config/ — the O-DU, O-CU-CP and O-CU-UP.
func DashboardSurfaces(dashboardAddr, effectiveConfigInstance string) VendorSurfaces {
	base := "http://" + dashboardAddr
	return VendorSurfaces{
		ObservabilitySnapshotURL: base + "/api/v1/observability",
		EffectiveConfigURL:       base + "/api/v1/effective-config",
		EffectiveConfigInstance:  effectiveConfigInstance,
		LocalConfigURL:           base + "/local-config/",
	}
}

func (v VendorSurfaces) validate() error {
	if err := validateHTTPURL(v.ObservabilitySnapshotURL); err != nil {
		return fmt.Errorf("observability snapshot url: %w", err)
	}
	if (v.EffectiveConfigURL == "") != (v.EffectiveConfigInstance == "") {
		return errors.New("effective-config url and instance must be given together")
	}
	if v.EffectiveConfigURL != "" {
		if err := validateHTTPURL(v.EffectiveConfigURL); err != nil {
			return fmt.Errorf("effective-config url: %w", err)
		}
	}
	if v.LocalConfigURL != "" {
		if err := validateHTTPURL(v.LocalConfigURL); err != nil {
			return fmt.Errorf("local-config url: %w", err)
		}
	}
	return nil
}

func validateHTTPURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" {
		return errors.New("must be an absolute http(s) URL")
	}
	if _, _, err := net.SplitHostPort(parsed.Host); err != nil {
		return errors.New("must carry an explicit host:port")
	}
	return nil
}

// Build assembles the NotifyO1Registration of an NF from its identity and
// registration policy. hostPublicKey reads the SSH host public key of the
// NETCONF listener so the SMO can pin it.
func Build(identity Identity, config SenderConfig, hostPublicKey func(path string) (string, error)) (NotifyO1Registration, error) {
	if len(identity.ManagedElementIDs) != 1 || strings.TrimSpace(identity.ManagedElementIDs[0]) == "" {
		return NotifyO1Registration{}, fmt.Errorf("o1 registration: the running datastore must hold exactly one ManagedElement, found %d", len(identity.ManagedElementIDs))
	}
	host, port, err := net.SplitHostPort(identity.NetconfBindAddr)
	if err != nil || net.ParseIP(host) == nil || port == "" {
		return NotifyO1Registration{}, errors.New("o1 registration: NETCONF bind must be an explicit numeric ip:port")
	}
	if err := identity.Vendor.validate(); err != nil {
		return NotifyO1Registration{}, fmt.Errorf("o1 registration: vendor surfaces: %w", err)
	}
	if hostPublicKey == nil {
		return NotifyO1Registration{}, errors.New("o1 registration: host public key reader is required")
	}
	publicKey, err := hostPublicKey(identity.HostKeyPath)
	if err != nil {
		return NotifyO1Registration{}, fmt.Errorf("o1 registration: host key: %w", err)
	}
	now := time.Now().UTC()
	additional := []AttributeNameValuePair{
		{AttrNetconfPort, port},
		{AttrNetconfSSHHostKey, publicKey},
		{AttrVendorObservabilitySnapshotURL, identity.Vendor.ObservabilitySnapshotURL},
	}
	if identity.Vendor.EffectiveConfigURL != "" {
		additional = append(additional,
			AttributeNameValuePair{AttrVendorEffectiveConfigURL, identity.Vendor.EffectiveConfigURL},
			AttributeNameValuePair{AttrVendorEffectiveConfigInstance, identity.Vendor.EffectiveConfigInstance})
	}
	if identity.Vendor.LocalConfigURL != "" {
		additional = append(additional, AttributeNameValuePair{AttrVendorLocalConfigURL, identity.Vendor.LocalConfigURL})
	}
	return NotifyO1Registration{
		Href:                  identity.Vendor.ObservabilitySnapshotURL,
		NotificationID:        now.UnixNano(),
		NotificationType:      NotificationTypeO1Registration,
		EventTime:             now.Format(time.RFC3339),
		SystemDN:              SystemDN(identity.ManagedElementIDs[0]),
		SerialNumber:          config.SerialNumber,
		VendorName:            config.VendorName,
		OamIPAddress:          host,
		UnitFamily:            config.UnitFamily,
		UnitType:              config.UnitType,
		ModelNumber:           config.ModelNumber,
		SoftwareVersion:       identity.SoftwareVersion,
		SoftwareName:          config.SoftwareName,
		RestartReason:         identity.RestartReason,
		AdditionalInformation: additional,
	}, nil
}
