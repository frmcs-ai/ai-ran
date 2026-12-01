// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"errors"
	"fmt"
)

// SIListFamily identifies the two TS 38.331 v19.3.0 clause 6.3.2
// scheduling lists implemented by this DU.
type SIListFamily uint8

const (
	SIListRel15 SIListFamily = iota + 1 // schedulingInfoList / SIB-Mapping
	SIListRel17                         // schedulingInfoList2-r17 / SIB-Mapping-v1700
)

func siTypeFamily(sibType int64) (SIListFamily, bool) {
	switch sibType {
	case 2, 3, 4, 5:
		return SIListRel15, true
	case 19:
		return SIListRel17, true
	default:
		return 0, false
	}
}

// Family returns the one ASN.1 scheduling-list family used by the entry.
// One SystemInformation message cannot be split across SIB-Mapping and
// SIB-Mapping-v1700; doing that would advertise two windows for one payload.
func (e SIEntry) Family() (SIListFamily, error) {
	if len(e.SIBs) == 0 {
		return 0, errors.New("sibs must contain at least one SIB type")
	}
	var family SIListFamily
	for _, sibType := range e.SIBs {
		current, ok := siTypeFamily(sibType)
		if !ok {
			return 0, fmt.Errorf(
				"SIB%d is unsupported; this DU implements Other-SI payloads for SIB2, SIB3, SIB4, SIB5, and SIB19",
				sibType)
		}
		if family == 0 {
			family = current
			continue
		}
		if family != current {
			return 0, fmt.Errorf(
				"sibs mixes Rel-15 SIB-Mapping and Rel-17 SIB-Mapping-v1700 types")
		}
	}
	return family, nil
}

func validSIPeriodicityRF(rf uint16) bool {
	switch rf {
	case 8, 16, 32, 64, 128, 256, 512:
		return true
	default:
		return false
	}
}

// Validate rejects an absent, ambiguous, or unencodable Other-SI schedule.
// TS 38.331 v19.3.0 clause 6.3.2 defines si-Periodicity as rf8 through
// rf512. These are physical radio-frame values here; ASN.1 indexes are not
// accepted as configuration.
func (c SIBGenConfig) Validate() error {
	if c.OtherSI == nil {
		return errors.New("sib.other_si is required (use [] for a SIB1-only cell)")
	}
	if len(*c.OtherSI) > 32 {
		return fmt.Errorf("sib.other_si has %d messages, maximum is 32", len(*c.OtherSI))
	}

	var problems []error
	seen := make(map[int64]int)
	for i, entry := range *c.OtherSI {
		if _, err := entry.Family(); err != nil {
			problems = append(problems, fmt.Errorf("sib.other_si[%d]: %w", i, err))
		}
		if !validSIPeriodicityRF(entry.PeriodicityRF) {
			problems = append(problems, fmt.Errorf(
				"sib.other_si[%d].periodicity_rf=%d must be one of 8,16,32,64,128,256,512 radio frames",
				i, entry.PeriodicityRF))
		}
		if len(entry.SIBs) > 32 {
			problems = append(problems, fmt.Errorf(
				"sib.other_si[%d].sibs has %d entries, maximum is 32",
				i, len(entry.SIBs)))
		}
		if len(entry.ValueTags) != 0 && len(entry.ValueTags) != len(entry.SIBs) {
			problems = append(problems, fmt.Errorf(
				"sib.other_si[%d].value_tags has %d entries for %d SIBs; state one per SIB or none",
				i, len(entry.ValueTags), len(entry.SIBs)))
		}
		for j, tag := range entry.ValueTags {
			if tag < 0 || tag > 31 {
				problems = append(problems, fmt.Errorf(
					"sib.other_si[%d].value_tags[%d]=%d is outside the 38.331 range 0..31", i, j, tag))
			}
		}
		for _, sibType := range entry.SIBs {
			if first, duplicate := seen[sibType]; duplicate {
				problems = append(problems, fmt.Errorf(
					"sib.other_si[%d] repeats SIB%d already scheduled by entry %d",
					i, sibType, first))
				continue
			}
			seen[sibType] = i
		}
	}
	return errors.Join(problems...)
}
