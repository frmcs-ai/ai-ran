// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package radiocatalog validates the operator-owned radio choices exposed by
// the SMO cell editor.
//
// Local normative anchors:
//   - specs/3gpp/rf/ts_138104v190500p__NR-BS-RadioTxRx.pdf clauses
//     5.4.2.1-5.4.2.3 define the global NR-ARFCN mapping and band raster.
//   - components/mmt-studio-bss-oss/specs/3gpp/provisioning/yang/
//     _3gpp-nr-nrm-nrcelldu.yang defines arfcnDL/arfcnUL,
//     bSChannelBwDL/bSChannelBwUL, and ssbSubCarrierSpacing.
//   - specs/3gpp/rf/ts_13810101v190600p__NR-UE-Radio-FR1.pdf clause 5.3.5
//     states that UE requirements apply to combinations of channel bandwidth,
//     subcarrier spacing, and operating band.
//
// The operator's enabled band catalog remains strict SMO configuration. Rows
// covered by a checked-in local base-station table are additionally checked
// against that normative raster so configuration cannot weaken the standard.
package radiocatalog

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mmt/mmt-studio-gnb/internal/nrrf"
)

// Range contains the operator-selected choices for one local frequency-range
// category. The lists are options, not a claim that every combination applies
// to every configured band.
type Range struct {
	ChannelBandwidthsMHz     []int `yaml:"channel_bandwidths_mhz"`
	SSBSubcarrierSpacingsKHz []int `yaml:"ssb_subcarrier_spacings_khz"`
}

// Band is one local downlink NR-ARFCN lookup entry. MatchPriority is explicit
// because configured operating-band ranges can overlap; a higher value wins.
type Band struct {
	Name             string `yaml:"name"`
	Duplex           string `yaml:"duplex"`
	FrequencyRange   string `yaml:"frequency_range"`
	ChannelRasterKHz int    `yaml:"channel_raster_khz"`
	DLARFCNMin       int64  `yaml:"dl_arfcn_min"`
	DLARFCNMax       int64  `yaml:"dl_arfcn_max"`
	MatchPriority    int    `yaml:"match_priority"`
}

// Catalog is the complete runtime radio policy consumed by the SMO dashboard.
type Catalog struct {
	FR1   Range  `yaml:"fr1"`
	FR2   Range  `yaml:"fr2"`
	Bands []Band `yaml:"bands"`
}

// Validate rejects missing, malformed, duplicated, or ambiguously overlapping
// policy. It never fills defaults.
func (c Catalog) Validate() error {
	var errs []error
	errs = append(errs, validateRange("fr1", c.FR1)...)
	errs = append(errs, validateRange("fr2", c.FR2)...)
	if len(c.Bands) == 0 {
		errs = append(errs, errors.New("bands: at least one entry is required"))
	}

	seenNames := make(map[string]int, len(c.Bands))
	for i, band := range c.Bands {
		prefix := fmt.Sprintf("bands[%d]", i)
		name := strings.TrimSpace(band.Name)
		if name == "" {
			errs = append(errs, fmt.Errorf("%s.name: is required", prefix))
		} else if prior, exists := seenNames[name]; exists {
			errs = append(errs, fmt.Errorf("%s.name: duplicate %q (already used by bands[%d])", prefix, name, prior))
		} else {
			seenNames[name] = i
		}
		switch strings.ToUpper(strings.TrimSpace(band.Duplex)) {
		case "FDD", "TDD":
		default:
			errs = append(errs, fmt.Errorf("%s.duplex: must be FDD or TDD", prefix))
		}
		if _, ok := c.Range(band.FrequencyRange); !ok {
			errs = append(errs, fmt.Errorf("%s.frequency_range: must be FR1 or FR2", prefix))
		}
		if band.DLARFCNMin < 0 {
			errs = append(errs, fmt.Errorf("%s.dl_arfcn_min: must not be negative", prefix))
		}
		if band.DLARFCNMax < band.DLARFCNMin {
			errs = append(errs, fmt.Errorf("%s.dl_arfcn_max: must be at least dl_arfcn_min", prefix))
		}
		if band.DLARFCNMax > int64(nrrf.MaxNRARFCN) {
			errs = append(errs, fmt.Errorf("%s.dl_arfcn_max: must not exceed global NR-ARFCN maximum %d", prefix, nrrf.MaxNRARFCN))
		}
		if band.MatchPriority <= 0 {
			errs = append(errs, fmt.Errorf("%s.match_priority: must be greater than zero", prefix))
		}
		if strings.EqualFold(name, "n78") {
			if band.ChannelRasterKHz != 30 {
				errs = append(errs, fmt.Errorf("%s.channel_raster_khz: band n78 active profile must select 30", prefix))
			}
			if !strings.EqualFold(strings.TrimSpace(band.Duplex), "TDD") {
				errs = append(errs, fmt.Errorf("%s.duplex: band n78 must be TDD per local TS 38.104 Table 5.2-1", prefix))
			}
			if !strings.EqualFold(strings.TrimSpace(band.FrequencyRange), "FR1") {
				errs = append(errs, fmt.Errorf("%s.frequency_range: band n78 must be FR1", prefix))
			}
			if band.DLARFCNMin != int64(nrrf.N78Raster30KHzFirst) ||
				band.DLARFCNMax != int64(nrrf.N78Raster30KHzLast) {
				errs = append(errs, fmt.Errorf(
					"%s: band n78 30 kHz raster must use dl_arfcn_min=%d and dl_arfcn_max=%d per local TS 38.104 Table 5.4.2.3-1",
					prefix, nrrf.N78Raster30KHzFirst, nrrf.N78Raster30KHzLast,
				))
			}
		}
	}

	for i := 0; i < len(c.Bands); i++ {
		for j := i + 1; j < len(c.Bands); j++ {
			a, b := c.Bands[i], c.Bands[j]
			if rangesOverlap(a, b) && a.MatchPriority == b.MatchPriority {
				errs = append(errs, fmt.Errorf(
					"bands[%d] %q and bands[%d] %q ambiguously overlap at match_priority %d",
					i, a.Name, j, b.Name, a.MatchPriority,
				))
			}
		}
	}

	return errors.Join(errs...)
}

func validateRange(name string, r Range) []error {
	var errs []error
	errs = append(errs, validateIncreasingPositive(name+".channel_bandwidths_mhz", r.ChannelBandwidthsMHz, nil)...)
	errs = append(errs, validateIncreasingPositive(
		name+".ssb_subcarrier_spacings_khz",
		r.SSBSubcarrierSpacingsKHz,
		func(v int) bool {
			// Workspace-local _3gpp-nr-nrm-nrcelldu.yang, leaf
			// ssbSubCarrierSpacing: 15/30 kHz below 6 GHz and 120/240 kHz
			// above 6 GHz. 60 kHz is not an applicable SSB value there.
			switch v {
			case 15, 30, 120, 240:
				return true
			default:
				return false
			}
		},
	)...)
	return errs
}

func validateIncreasingPositive(name string, values []int, allowed func(int) bool) []error {
	if len(values) == 0 {
		return []error{fmt.Errorf("%s: at least one value is required", name)}
	}
	var errs []error
	for i, value := range values {
		if value <= 0 {
			errs = append(errs, fmt.Errorf("%s[%d]: must be greater than zero", name, i))
		}
		if allowed != nil && !allowed(value) {
			errs = append(errs, fmt.Errorf("%s[%d]: %d is not applicable to ssbSubCarrierSpacing in the workspace-local NRCellDU YANG", name, i, value))
		}
		if i > 0 && value <= values[i-1] {
			errs = append(errs, fmt.Errorf("%s: values must be unique and strictly increasing", name))
			break
		}
	}
	return errs
}

func rangesOverlap(a, b Band) bool {
	return a.DLARFCNMin <= b.DLARFCNMax && b.DLARFCNMin <= a.DLARFCNMax
}

// Range returns one explicitly configured frequency-range policy.
func (c Catalog) Range(name string) (Range, bool) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "FR1":
		return c.FR1, true
	case "FR2":
		return c.FR2, true
	default:
		return Range{}, false
	}
}

// ResolveDLARFCN applies configured overlap priorities and the normative
// raster for locally covered bands. A validated catalog cannot tie at the
// highest priority for an overlapping ARFCN.
func (c Catalog) ResolveDLARFCN(arfcn int64) (Band, error) {
	var best Band
	found := false
	ambiguous := false
	for _, band := range c.Bands {
		if arfcn < band.DLARFCNMin || arfcn > band.DLARFCNMax {
			continue
		}
		if !found || band.MatchPriority > best.MatchPriority {
			best = band
			found = true
			ambiguous = false
			continue
		}
		if band.MatchPriority == best.MatchPriority {
			ambiguous = true
		}
	}
	if !found {
		return Band{}, fmt.Errorf("NR-ARFCN %d is not covered by dashboard.radio_catalog.bands", arfcn)
	}
	if ambiguous {
		return Band{}, fmt.Errorf("NR-ARFCN %d ambiguously matches dashboard.radio_catalog.bands", arfcn)
	}
	if strings.EqualFold(strings.TrimSpace(best.Name), "n78") && best.ChannelRasterKHz == 30 {
		if arfcn < 0 || arfcn > int64(nrrf.MaxNRARFCN) {
			return Band{}, fmt.Errorf("NR-ARFCN %d is outside the global range", arfcn)
		}
		if err := nrrf.ValidateN78Raster30KHz(uint32(arfcn)); err != nil {
			return Band{}, err
		}
	}
	return best, nil
}

// ValidateGlobalARFCN validates the N_REF domain in local TS 38.104 v19.5.0
// clause 5.4.2.1 without applying an operating-band channel raster.
func ValidateGlobalARFCN(arfcn int64) error {
	if arfcn < 0 || arfcn > int64(nrrf.MaxNRARFCN) {
		return fmt.Errorf("NR-ARFCN %d is outside TS 38.104 clause 5.4.2.1 range 0..%d", arfcn, nrrf.MaxNRARFCN)
	}
	_, err := nrrf.ARFCNToFrequencyKHz(uint32(arfcn))
	return err
}

// Contains reports membership in an explicitly configured option list.
func Contains(values []int, want int) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
