// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"errors"
	"fmt"
)

// DRBLogicalChannelPolicy owns the DU-local mapping from an F1AP DRB and 5QI
// to the MAC logical-channel policy passed to the scheduler. Every field uses
// presence tracking because zero is a valid LCG, 5QI, and non-GBR PBR.
//
// Checked-in sources for the protocol domains:
//   - codecs/api/asn1/f1ap/F1AP-IEs.asn: DRBID (1..32) and FiveQI (0..255).
//   - specs/3gpp/mac/ts_138321v190300p__NR-MAC.pdf, Table 6.2.1-1:
//     LCID 1..32 identifies a logical channel.
//   - specs/3gpp/rrc/ts_138331v190300p__NR-RRC.pdf,
//     LogicalChannelConfig: priority 1..16, LCG 0..maxLCG-ID, and the
//     bucketSizeDuration value set; maxLCG-ID is 7.
//
// The actual mapping values remain deployment policy: none is invented from
// those specifications.
type DRBLogicalChannelPolicy struct {
	LCIDOffset           *uint8             `yaml:"lcid_offset"`
	DefaultLCG           *uint8             `yaml:"default_lcg"`
	DefaultPriority      *uint8             `yaml:"default_priority"`
	NonGBRPBRKbps        *uint32            `yaml:"non_gbr_pbr_kbps"`
	BucketSizeDurationMS *uint16            `yaml:"bucket_size_duration_ms"`
	FiveQIRules          *[]FiveQIRangeRule `yaml:"five_qi_rules"`
}

// FiveQIRangeRule selects local LCG and LCP-priority policy for an inclusive
// 5QI range. Pointer fields distinguish a configured zero from omission.
type FiveQIRangeRule struct {
	MinFiveQI *uint8 `yaml:"min_five_qi"`
	MaxFiveQI *uint8 `yaml:"max_five_qi"`
	LCG       *uint8 `yaml:"lcg"`
	Priority  *uint8 `yaml:"priority"`
}

// DRBLogicalChannelResolved is the complete scheduler input for one DRB.
type DRBLogicalChannelResolved struct {
	LCID                 uint8
	LCG                  uint8
	Priority             uint8
	PBRKbps              uint32
	BucketSizeDurationMS uint16
}

// Validate rejects an incomplete or ambiguous deployment policy.
func (p DRBLogicalChannelPolicy) Validate() error {
	var problems []error
	require := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Errorf(format, args...))
		}
	}
	require(p.LCIDOffset != nil, "lcid_offset is required")
	require(p.DefaultLCG != nil, "default_lcg is required")
	require(p.DefaultPriority != nil, "default_priority is required")
	require(p.NonGBRPBRKbps != nil, "non_gbr_pbr_kbps is required")
	require(p.BucketSizeDurationMS != nil, "bucket_size_duration_ms is required")
	require(p.FiveQIRules != nil, "five_qi_rules is required (an explicit empty list is valid)")

	if p.LCIDOffset != nil {
		// This DU reserves LCID 0..3 for CCCH/SRBs; its DRBs begin at 4.
		require(*p.LCIDOffset >= 3 && *p.LCIDOffset <= 31,
			"lcid_offset must be in 3..31")
	}
	if p.DefaultLCG != nil {
		require(*p.DefaultLCG <= 7, "default_lcg must be in 0..7")
	}
	if p.DefaultPriority != nil {
		require(validLogicalChannelPriority(*p.DefaultPriority),
			"default_priority must be in 1..16")
	}
	if p.BucketSizeDurationMS != nil {
		require(validBucketSizeDuration(*p.BucketSizeDurationMS),
			"bucket_size_duration_ms must be one of 5,10,20,50,100,150,300,500,1000")
	}
	if p.FiveQIRules != nil {
		rules := *p.FiveQIRules
		for i, rule := range rules {
			prefix := fmt.Sprintf("five_qi_rules[%d]", i)
			require(rule.MinFiveQI != nil, "%s.min_five_qi is required", prefix)
			require(rule.MaxFiveQI != nil, "%s.max_five_qi is required", prefix)
			require(rule.LCG != nil, "%s.lcg is required", prefix)
			require(rule.Priority != nil, "%s.priority is required", prefix)
			if rule.MinFiveQI != nil && rule.MaxFiveQI != nil {
				require(*rule.MinFiveQI <= *rule.MaxFiveQI,
					"%s min_five_qi must not exceed max_five_qi", prefix)
			}
			if rule.LCG != nil {
				require(*rule.LCG <= 7, "%s.lcg must be in 0..7", prefix)
			}
			if rule.Priority != nil {
				require(validLogicalChannelPriority(*rule.Priority),
					"%s.priority must be in 1..16", prefix)
			}
		}
		for i := range rules {
			if rules[i].MinFiveQI == nil || rules[i].MaxFiveQI == nil {
				continue
			}
			for j := i + 1; j < len(rules); j++ {
				if rules[j].MinFiveQI == nil || rules[j].MaxFiveQI == nil {
					continue
				}
				if *rules[i].MinFiveQI <= *rules[j].MaxFiveQI &&
					*rules[j].MinFiveQI <= *rules[i].MaxFiveQI {
					problems = append(problems, fmt.Errorf(
						"five_qi_rules[%d] overlaps five_qi_rules[%d]", i, j))
				}
			}
		}
	}
	return errors.Join(problems...)
}

// Resolve maps one validated F1AP DRB to scheduler logical-channel input.
func (p DRBLogicalChannelPolicy) Resolve(drbID, fiveQI uint8, gbrDLKbps uint32) (DRBLogicalChannelResolved, error) {
	if err := p.Validate(); err != nil {
		return DRBLogicalChannelResolved{}, err
	}
	lcid, err := p.ResolveLCID(drbID)
	if err != nil {
		return DRBLogicalChannelResolved{}, err
	}
	resolved := DRBLogicalChannelResolved{
		LCID:                 lcid,
		LCG:                  *p.DefaultLCG,
		Priority:             *p.DefaultPriority,
		PBRKbps:              gbrDLKbps,
		BucketSizeDurationMS: *p.BucketSizeDurationMS,
	}
	if resolved.PBRKbps == 0 {
		resolved.PBRKbps = *p.NonGBRPBRKbps
	}
	for _, rule := range *p.FiveQIRules {
		if fiveQI >= *rule.MinFiveQI && fiveQI <= *rule.MaxFiveQI {
			resolved.LCG = *rule.LCG
			resolved.Priority = *rule.Priority
			break
		}
	}
	return resolved, nil
}

// ResolveLCID maps an F1AP DRB identity to the MAC logical-channel identity.
// It is intentionally independent of QoS so RLC establishment and MAC QoS
// configuration consume the same deployment-owned mapping.
func (p DRBLogicalChannelPolicy) ResolveLCID(drbID uint8) (uint8, error) {
	if err := p.Validate(); err != nil {
		return 0, err
	}
	if drbID < 1 || drbID > 32 {
		return 0, fmt.Errorf("drb_id must be in 1..32, got %d", drbID)
	}
	lcid := uint16(drbID) + uint16(*p.LCIDOffset)
	if lcid > 32 {
		return 0, fmt.Errorf(
			"drb_id %d plus lcid_offset %d exceeds MAC LCID 32", drbID, *p.LCIDOffset)
	}
	return uint8(lcid), nil
}

func validLogicalChannelPriority(priority uint8) bool {
	return priority >= 1 && priority <= 16
}

func validBucketSizeDuration(ms uint16) bool {
	switch ms {
	case 5, 10, 20, 50, 100, 150, 300, 500, 1000:
		return true
	default:
		return false
	}
}
