// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include "gnb_cell.h"
#include "up_api.h"

// The cell parameters are held behind an opaque accessor, so read the
// RACH fields through a shim rather than exposing the whole struct to
// cgo. Returns 0 if no cell is configured yet.
static int gnb_rach_snapshot(unsigned *out) {
    const struct gnb_cell_params *c = gnb_up_cell();
    if (!c) return 0;
    out[0] = c->prach_config_index;
    out[1] = c->prach_zero_corr_conf;
    out[2] = c->prach_root_sequence_index;
    out[3] = c->num_prach_fd_occasions;
    out[4] = c->prach_k1;
    out[5] = c->restricted_set_config;
    out[6] = c->prach_sub_c_spacing;
    out[7] = c->prach_sequence_length;
    return 1;
}
*/
import "C"

import "fmt"

// SchedulerRACH is the PHY's view of random access: the values the DU
// puts in CONFIG.request, which decide where the PHY runs preamble
// detection.
//
// Read from the COMPILED library, not from the header. Go does not
// invalidate its build cache when a C header changes, so a check that
// parsed the header could pass against a stale copy -- a guard that
// cannot fail is worse than no guard.
type SchedulerRACH struct {
	PRACHConfigIndex      int64
	ZeroCorrZoneConfig    int64
	RootSequenceIndex     int64
	Msg1FDM               int64 // count of FD occasions, NOT the RRC enum
	Msg1FrequencyStart    int64
	RestrictedSetConfig   int64
	Msg1SubcarrierSpacing int64
	SequenceLength        int64 // 0 = long (839), 1 = short (139)
}

// SchedulerRACHConfig returns what the running cell holds, and whether
// a cell is configured at all.
func SchedulerRACHConfig() (SchedulerRACH, bool) {
	var raw [8]C.uint
	if C.gnb_rach_snapshot(&raw[0]) == 0 {
		return SchedulerRACH{}, false
	}
	return SchedulerRACH{
		PRACHConfigIndex:      int64(raw[0]),
		ZeroCorrZoneConfig:    int64(raw[1]),
		RootSequenceIndex:     int64(raw[2]),
		Msg1FDM:               int64(raw[3]),
		Msg1FrequencyStart:    int64(raw[4]),
		RestrictedSetConfig:   int64(raw[5]),
		Msg1SubcarrierSpacing: int64(raw[6]),
		SequenceLength:        int64(raw[7]),
	}, true
}

// msg1FDMCount converts the RRC msg1-FDM ENUM to the occasion COUNT the
// PHY is configured with. RRC signals an enumerated {one, two, four,
// eight}; the cell parameters carry the number itself. Comparing the
// two without this conversion is how "0 != 1" gets reported for a pair
// that actually agrees.
func msg1FDMCount(rrcEnum int64) int64 {
	switch rrcEnum {
	case 0:
		return 1
	case 1:
		return 2
	case 2:
		return 4
	case 3:
		return 8
	default:
		return -1 // not a valid enum value
	}
}

// CheckRACHConfig compares what SIB1 tells the UE against what
// CONFIG.request tells the PHY, and returns one string per
// disagreement.
//
// These are two independent copies of the same parameters: SIB1 decides
// where the UE sends its preamble, CONFIG.request decides where the PHY
// listens for it. Nothing else forces them to agree, and when they do
// not, random access fails COMPLETELY and silently -- no counter moves,
// no error is logged, UEs simply never attach. That failure is
// indistinguishable from a dead cell, which is why it is worth a guard
// of its own rather than trusting that two files hold the same literal.
//
// Returns nil when they agree, or when no cell is configured yet (there
// is nothing to compare against, which is not a mismatch).
func CheckRACHConfig(toUE map[string]int64) []string {
	phy, ok := SchedulerRACHConfig()
	if !ok {
		return nil
	}
	var bad []string
	cmp := func(name string, ue, got int64) {
		if ue != got {
			bad = append(bad, fmt.Sprintf(
				"%s: SIB1 tells the UE %d, the PHY is configured for %d",
				name, ue, got))
		}
	}
	cmp("prach-ConfigurationIndex", toUE["prach-config-index"], phy.PRACHConfigIndex)
	cmp("zeroCorrelationZoneConfig", toUE["zero-corr-zone"], phy.ZeroCorrZoneConfig)
	cmp("prach-RootSequenceIndex", toUE["root-sequence-index"], phy.RootSequenceIndex)
	cmp("msg1-FrequencyStart", toUE["msg1-frequency-start"], phy.Msg1FrequencyStart)
	cmp("restrictedSetConfig", toUE["restricted-set-config"], phy.RestrictedSetConfig)
	cmp("msg1-SubcarrierSpacing", toUE["msg1-scs"], phy.Msg1SubcarrierSpacing)

	// msg1-FDM crosses an enum/count boundary, so convert before
	// comparing rather than reporting a difference of representation.
	if n := msg1FDMCount(toUE["msg1-fdm"]); n < 0 {
		bad = append(bad, fmt.Sprintf(
			"msg1-FDM: SIB1 carries %d, which is not a valid enum value",
			toUE["msg1-fdm"]))
	} else {
		cmp("msg1-FDM (occasions)", n, phy.Msg1FDM)
	}
	return bad
}
