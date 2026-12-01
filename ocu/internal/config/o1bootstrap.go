// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/mmt/mmt-studio-gnb/internal/o1scope"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/ngap"
)

// Role selects which function of the O1 tree an O-CU process serves.
type Role string

const (
	RoleCUCP Role = "o-cu-cp"
	RoleCUUP Role = "o-cu-up"
)

// SMOBootstrapSource identifies the exact O1 objects selected for the
// runtime, for an auditable startup log.
type SMOBootstrapSource struct {
	ManagedElementID string
	FunctionID       string
}

// LoadO1Datastore decodes a persisted O1 datastore (RFC 7951 JSON, the
// file oam.netconf_store_path names) into the ygot tree and validates it
// against the schema.
func LoadO1Datastore(path string) (*o1nrm.Device, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dev := &o1nrm.Device{}
	if err := o1nrm.Unmarshal(raw, dev); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := dev.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return dev, nil
}

// LoadDeployment builds the complete configuration of one O-CU role the
// way the process does at start: the startup document (bootstrap
// values) plus the O1 datastore (identities and the o1scope.go
// sections). Tests and tools use it; the process reads the datastore
// through the NETCONF datastore so later commits are the same tree.
func LoadDeployment(startupPath, datastorePath string, role Role) (Config, SMOBootstrapSource, error) {
	cfg, err := LoadFile(startupPath)
	if err != nil {
		return Config{}, SMOBootstrapSource{}, err
	}
	dev, err := LoadO1Datastore(datastorePath)
	if err != nil {
		return Config{}, SMOBootstrapSource{}, err
	}
	source, err := ApplyO1Datastore(&cfg, dev, role)
	if err != nil {
		return Config{}, SMOBootstrapSource{}, fmt.Errorf("%s: %w", datastorePath, err)
	}
	return cfg, source, nil
}

// ApplyO1Datastore builds the O1-managed part of cfg from the O1 running
// datastore: the identities of the single GNBCUCPFunction (O-CU-CP) or
// GNBCUUPFunction (O-CU-UP) and the vendor augmentation containers of
// o1scope.go. It is strict: this runtime serves one function, so an
// empty, incomplete or ambiguous tree is rejected before any interface
// is brought up. The startup document contributes no identity and no
// RAN parameter.
func ApplyO1Datastore(cfg *Config, dev *o1nrm.Device, role Role) (SMOBootstrapSource, error) {
	var zero SMOBootstrapSource
	if cfg == nil {
		return zero, fmt.Errorf("SMO bootstrap: nil runtime configuration")
	}
	if dev == nil {
		return zero, fmt.Errorf("SMO bootstrap: O1 running tree is empty")
	}
	switch role {
	case RoleCUCP:
		return applyCUCP(cfg, dev)
	case RoleCUUP:
		return applyCUUP(cfg, dev)
	}
	return zero, fmt.Errorf("SMO bootstrap: unknown role %q", role)
}

type nrmCUCP = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction
type nrmCUUP = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUUPFunction

func applyCUCP(cfg *Config, dev *o1nrm.Device) (SMOBootstrapSource, error) {
	var zero SMOBootstrapSource
	var fn *nrmCUCP
	var source SMOBootstrapSource
	count := 0
	for meID, me := range dev.ManagedElement {
		if me == nil {
			continue
		}
		for fnID, f := range me.GNBCUCPFunction {
			if f == nil {
				continue
			}
			count++
			fn = f
			source = SMOBootstrapSource{ManagedElementID: meID, FunctionID: fnID}
		}
	}
	if count != 1 {
		return zero, fmt.Errorf("SMO bootstrap: the O1 tree must carry exactly one GNBCUCPFunction, has %d", count)
	}
	a := fn.Attributes
	if a == nil {
		return zero, fmt.Errorf("SMO bootstrap: GNBCUCPFunction %q has no attributes", source.FunctionID)
	}
	if a.GNBId == nil || a.GNBIdLength == nil || a.GNBCUName == nil {
		return zero, fmt.Errorf("SMO bootstrap: GNBCUCPFunction %q requires gNBId, gNBIdLength and gNBCUName", source.FunctionID)
	}
	if *a.GNBId < 0 {
		return zero, fmt.Errorf("SMO bootstrap: GNBCUCPFunction %q gNBId %d is negative", source.FunctionID, *a.GNBId)
	}
	if len(a.PLMNId) != 1 {
		return zero, fmt.Errorf("SMO bootstrap: GNBCUCPFunction %q must carry exactly one pLMNId, has %d", source.FunctionID, len(a.PLMNId))
	}
	var plmn string
	for _, p := range a.PLMNId {
		if p == nil || p.Mcc == nil || p.Mnc == nil {
			return zero, fmt.Errorf("SMO bootstrap: GNBCUCPFunction %q pLMNId requires mcc and mnc", source.FunctionID)
		}
		plmn = *p.Mcc + *p.Mnc
	}
	if err := setIdentity(cfg, plmn, uint64(*a.GNBId), *a.GNBIdLength); err != nil {
		return zero, fmt.Errorf("SMO bootstrap: GNBCUCPFunction %q: %w", source.FunctionID, err)
	}
	name := *a.GNBCUName
	cfg.NGAP.NodeName = name
	cfg.F1AP.GNBCUName = name
	cfg.F1AP.GNBCUID = uint64(*a.GNBId)
	cfg.E1AP.GNBCUCPName = name

	if err := o1scope.MapSections(O1Module(), cfg, map[o1scope.Anchor]any{AnchorGNBCUCPFunction: fn}); err != nil {
		return zero, fmt.Errorf("O1 vendor augmentations: %w", err)
	}
	cfg.RRC.T300 = time.Duration(cfg.RRCTimers.T300GuardMs) * time.Millisecond
	cfg.RRC.T301 = time.Duration(cfg.RRCTimers.T301GuardMs) * time.Millisecond
	cfg.RRC.T304 = time.Duration(cfg.RRCTimers.T304GuardMs) * time.Millisecond
	cfg.RRC.T319 = time.Duration(cfg.RRCTimers.T319GuardMs) * time.Millisecond

	drx, err := enumIndex(NGSetupPolicy{}, "PagingDRX", cfg.NGSetup.PagingDRX)
	if err != nil {
		return zero, fmt.Errorf("mmtNgSetupPolicy/pagingDrx: %w", err)
	}
	drx64 := int64(drx)
	cfg.NGAP.PagingDRX = &drx64
	cfg.NGAP.TALs = nil
	for i, ta := range cfg.NGSetup.TAs {
		slices := make([]ngap.SNSSAI, 0, len(ta.Slices))
		for j, s := range ta.Slices {
			snssai, err := ngap.NewSNSSAI(s.SST, s.SD)
			if err != nil {
				return zero, fmt.Errorf("mmtNgSetupPolicy/tas[%d]/slices[%d]: %w", i, j, err)
			}
			slices = append(slices, snssai)
		}
		entry, err := ngap.NewTAEntry(ta.PLMN, ta.TAC, slices)
		if err != nil {
			return zero, fmt.Errorf("mmtNgSetupPolicy/tas[%d]: %w", i, err)
		}
		cfg.NGAP.TALs = append(cfg.NGAP.TALs, entry)
	}
	return source, nil
}

func applyCUUP(cfg *Config, dev *o1nrm.Device) (SMOBootstrapSource, error) {
	var zero SMOBootstrapSource
	var fn *nrmCUUP
	var source SMOBootstrapSource
	count := 0
	for meID, me := range dev.ManagedElement {
		if me == nil {
			continue
		}
		for fnID, f := range me.GNBCUUPFunction {
			if f == nil {
				continue
			}
			count++
			fn = f
			source = SMOBootstrapSource{ManagedElementID: meID, FunctionID: fnID}
		}
	}
	if count != 1 {
		return zero, fmt.Errorf("SMO bootstrap: the O1 tree must carry exactly one GNBCUUPFunction, has %d", count)
	}
	a := fn.Attributes
	if a == nil {
		return zero, fmt.Errorf("SMO bootstrap: GNBCUUPFunction %q has no attributes", source.FunctionID)
	}
	if a.GNBId == nil || a.GNBIdLength == nil || a.GNBCUUPId == nil {
		return zero, fmt.Errorf("SMO bootstrap: GNBCUUPFunction %q requires gNBId, gNBIdLength and gNBCUUPId", source.FunctionID)
	}
	plmns := map[string]bool{}
	for _, p := range a.PLMNInfoList {
		if p == nil || p.Mcc == nil || p.Mnc == nil {
			return zero, fmt.Errorf("SMO bootstrap: GNBCUUPFunction %q pLMNInfoList entries require mcc and mnc", source.FunctionID)
		}
		plmns[*p.Mcc+*p.Mnc] = true
	}
	if len(plmns) != 1 {
		return zero, fmt.Errorf("SMO bootstrap: GNBCUUPFunction %q pLMNInfoList must name exactly one PLMN for the global gNB identity, names %d", source.FunctionID, len(plmns))
	}
	var plmn string
	for p := range plmns {
		plmn = p
	}
	if err := setIdentity(cfg, plmn, uint64(*a.GNBId), *a.GNBIdLength); err != nil {
		return zero, fmt.Errorf("SMO bootstrap: GNBCUUPFunction %q: %w", source.FunctionID, err)
	}
	cfg.E1AP.GNBCUUPID = *a.GNBCUUPId

	if err := o1scope.MapSections(O1Module(), cfg, map[o1scope.Anchor]any{AnchorGNBCUUPFunction: fn}); err != nil {
		return zero, fmt.Errorf("O1 vendor augmentations: %w", err)
	}
	cfg.E1AP.GNBCUUPName = cfg.E1Setup.GNBCUUPName
	cfg.E1AP.CNSupport = cfg.E1Setup.CNSupport
	return source, nil
}

// setIdentity composes the global gNB identity strings the protocol
// packages consume from the 3GPP attributes.
func setIdentity(cfg *Config, plmn string, gnbID uint64, length int32) error {
	if length < 22 || length > 32 {
		return fmt.Errorf("gNBIdLength %d is not 22..32 (TS 38.413 clause 9.3.1.6)", length)
	}
	if gnbID >= uint64(1)<<uint(length) {
		return fmt.Errorf("gNBId %d does not fit gNBIdLength %d", gnbID, length)
	}
	plmn = strings.TrimSpace(plmn)
	if len(plmn) != 5 && len(plmn) != 6 {
		return fmt.Errorf("PLMN %q must be 5 or 6 decimal digits", plmn)
	}
	global := fmt.Sprintf("%s/%d/%d", plmn, gnbID, length)
	cfg.GlobalGNBID = global
	cfg.NGAP.GlobalGNBID = global
	cfg.XnAP.GlobalGNBID = global
	cfg.E2AP.GlobalE2NodeID = fmt.Sprintf("%s/%d", plmn, gnbID)
	bits := uint8(length)
	cfg.E2AP.GNBIDBits = &bits
	return nil
}
