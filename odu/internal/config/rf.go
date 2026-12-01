// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"errors"
	"fmt"

	"github.com/mmt/mmt-studio-gnb/internal/nrrf"
)

// ValidateRFFrequencyConsistency rejects contradictions between SMO-owned
// NR-ARFCNs and the local physical carrier before F1 or PHY startup.
//
// Local TS 38.104 v19.5.0 clause 5.4.2.1 maps NR-ARFCN to F_REF. Clause
// 5.4.2.2 places F_REF at k=0 of PRB floor(N_RB/2) for even N_RB, or k=6
// for odd N_RB. The nFAPI/UI field radio.*_frequency_khz is explicitly the
// carrier center frequency, so it must equal F_REF; Point A is recovered from
// that center and the configured grid when the SSB location is checked.
func (cfg Config) ValidateRFFrequencyConsistency() error {
	var problems []error
	bandN78 := cfg.SIB1.Band != nil && *cfg.SIB1.Band == 78
	n78Raster30 := false
	if bandN78 {
		switch {
		case cfg.Radio.ChannelRasterKHz == nil:
			problems = append(problems, fmt.Errorf("radio.channel_raster_khz is required for band n78"))
		case *cfg.Radio.ChannelRasterKHz != 30:
			problems = append(problems, fmt.Errorf("radio.channel_raster_khz=%d is unsupported for the active n78 profile; configure 30 for TS 38.104 Table 5.4.2.3-1", *cfg.Radio.ChannelRasterKHz))
		default:
			n78Raster30 = true
		}
	}

	validateCarrier := func(name string, arfcn *uint32, centerKHz *uint32) {
		if arfcn == nil {
			return
		}
		frequencyKHz, err := nrrf.ARFCNToFrequencyKHz(*arfcn)
		if err != nil {
			problems = append(problems, fmt.Errorf("radio.%s: %w", name, err))
			return
		}
		if n78Raster30 {
			if err := nrrf.ValidateN78Raster30KHz(*arfcn); err != nil {
				problems = append(problems, fmt.Errorf("radio.%s: %w", name, err))
			}
		}
		if centerKHz == nil {
			return
		}
		if frequencyKHz != uint64(*centerKHz) {
			problems = append(problems, fmt.Errorf(
				"radio.%s=%d maps to F_REF=%d kHz but radio.%s_frequency_khz=%d kHz is the configured carrier center",
				name, *arfcn, frequencyKHz, carrierDirection(name), *centerKHz,
			))
		}
	}

	validateCarrier("arfcn_dl", cfg.Radio.ARFCNDL, cfg.Radio.DLFrequencyKHz)
	validateCarrier("arfcn_ul", cfg.Radio.ARFCNUL, cfg.Radio.ULFrequencyKHz)

	mtc := cfg.Management.Protocols.F1.MeasurementTimingCarrierARFCN
	if mtc != nil {
		ssbFrequencyKHz, err := nrrf.ARFCNToFrequencyKHz(*mtc)
		if err != nil {
			problems = append(problems, fmt.Errorf("management.protocols.f1.measurement_timing_carrier_arfcn: %w", err))
		} else if cfg.Radio.DLFrequencyKHz != nil && cfg.Radio.DLGridSize != nil &&
			cfg.Radio.SCSCommon != nil && cfg.Radio.SSBOffsetPointA != nil &&
			cfg.Radio.SSBSubcarrierOff != nil && *cfg.Radio.SSBSubcarrierOff == 0 &&
			cfg.Radio.SSBSCSKHz != nil {
			scsKHz, scsErr := configuredCommonSCSKHz(*cfg.Radio.SCSCommon)
			if scsErr != nil {
				problems = append(problems, scsErr)
			} else {
				pointAKHz, pointErr := nrrf.PointAFrequencyKHz(
					uint64(*cfg.Radio.DLFrequencyKHz), *cfg.Radio.DLGridSize, scsKHz,
				)
				if pointErr != nil {
					problems = append(problems, fmt.Errorf("radio downlink Point A: %w", pointErr))
				} else {
					wantKHz, ssbErr := nrrf.SSBReferenceFrequencyKHzFR1KSSBZero(
						pointAKHz, *cfg.Radio.SSBOffsetPointA, uint32(*cfg.Radio.SSBSCSKHz),
					)
					if ssbErr != nil {
						problems = append(problems, ssbErr)
					} else if ssbFrequencyKHz != wantKHz {
						problems = append(problems, fmt.Errorf(
							"management.protocols.f1.measurement_timing_carrier_arfcn=%d maps to %d kHz; configured Point A/offsetToPointA/kSSB=0 grid requires cell-defining SSB frequency %d kHz",
							*mtc, ssbFrequencyKHz, wantKHz,
						))
					}
				}
			}
		}
	}

	return errors.Join(problems...)
}

func configuredCommonSCSKHz(mu uint8) (uint32, error) {
	if mu > 3 {
		return 0, fmt.Errorf("radio.scs_common=%d is outside configured numerology enum 0..3", mu)
	}
	return uint32(15) << mu, nil
}

func carrierDirection(arfcnName string) string {
	if arfcnName == "arfcn_ul" {
		return "ul"
	}
	return "dl"
}
