// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"encoding/hex"
	"fmt"
	"time"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/config"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/orchestrator"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
)

// validateEffective rebuilds the O-CU-CP configuration from a startup
// document and an O1 tree the way the process does at start, and
// validates the result. The NETCONF datastore runs it on every
// candidate before a commit is accepted; the local console runs it on
// every startup-document draft against the running tree.
func validateEffective(startup config.Config, dev *o1nrm.Device) error {
	candidate := startup
	if _, err := config.ApplyO1Datastore(&candidate, dev, config.RoleCUCP); err != nil {
		return fmt.Errorf("O1 datastore: %w", err)
	}
	if err := candidate.ValidateCP(); err != nil {
		return err
	}
	if _, err := mobilityPolicy(candidate.Mobility); err != nil {
		return err
	}
	return nil
}

// mobilityPolicy maps the mmtMobilityPolicy container onto the
// orchestrator's policy: the ranPagingCycle enumeration names are the
// TS 38.331 PagingCycle values the RRC layer encodes.
func mobilityPolicy(m config.MobilityPolicyConfig) (orchestrator.MobilityPolicy, error) {
	var cycle rrcgen.PagingCycle
	switch m.RANPagingCycle {
	case "rf32":
		cycle = rrcgen.PagingCycle_Rf32
	case "rf64":
		cycle = rrcgen.PagingCycle_Rf64
	case "rf128":
		cycle = rrcgen.PagingCycle_Rf128
	case "rf256":
		cycle = rrcgen.PagingCycle_Rf256
	default:
		return orchestrator.MobilityPolicy{}, fmt.Errorf("mmtMobilityPolicy/ranPagingCycle %q is not a TS 38.331 PagingCycle", m.RANPagingCycle)
	}
	if m.CHOCandidateTTLMs == 0 {
		return orchestrator.MobilityPolicy{}, fmt.Errorf("mmtMobilityPolicy/choCandidateTtlMs must be non-zero")
	}
	trig, err := choTrigger(m)
	if err != nil {
		return orchestrator.MobilityPolicy{}, err
	}
	return orchestrator.MobilityPolicy{
		CHOCandidateTTL: time.Duration(m.CHOCandidateTTLMs) * time.Millisecond,
		RANPagingCycle:  cycle,
		CHOTrigger:      trig,
	}, nil
}

// choTrigger maps the mmtMobilityPolicy choTrigger* leaves onto the RRC
// layer's execution condition (TS 38.331 CondTriggerConfig-r16); nil when
// the event is none. The measurement, report and measId identities are
// the first of their ranges: this MeasConfig is the only one a UE with a
// conditional handover holds from this O-CU (BuildA3MeasConfig, which
// would take the same identities, is not wired to a UE).
func choTrigger(m config.MobilityPolicyConfig) (*rrc.CHOTriggerParams, error) {
	p := rrc.CHOTriggerParams{
		MeasObjectID: 1, ReportConfigID: 1, MeasID: 1,
		SsbARFCN:          int64(m.CHOTriggerSSBARFCN),
		D1DistanceThresh1: int64(m.CHOD1DistanceThresh1),
		D1DistanceThresh2: int64(m.CHOD1DistanceThresh2),
		D1HysteresisLoc:   int64(m.CHOD1HysteresisLocation),
		D1TimeToTrigger:   int64(m.CHOD1TimeToTrigger),
		T1Threshold:       int64(m.CHOT1Threshold),
		T1Duration:        int64(m.CHOT1Duration),
	}
	switch m.CHOTriggerEvent {
	case "", "none":
		return nil, nil
	case "condEventD1":
		p.Event = rrc.CHOTriggerD1
		var err error
		if p.D1ReferenceLoc1, err = hex.DecodeString(m.CHOD1ReferenceLocation1); err != nil {
			return nil, fmt.Errorf("mmtMobilityPolicy/choD1ReferenceLocation1: %w", err)
		}
		if p.D1ReferenceLoc2, err = hex.DecodeString(m.CHOD1ReferenceLocation2); err != nil {
			return nil, fmt.Errorf("mmtMobilityPolicy/choD1ReferenceLocation2: %w", err)
		}
	case "condEventT1":
		p.Event = rrc.CHOTriggerT1
	default:
		return nil, fmt.Errorf("mmtMobilityPolicy/choTriggerEvent %q is not none, condEventD1 or condEventT1", m.CHOTriggerEvent)
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("mmtMobilityPolicy: %w", err)
	}
	return &p, nil
}
