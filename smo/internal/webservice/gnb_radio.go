// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// gNB radio helpers. Catalog values are injected from the strict SMO YAML
// document; this file contains no production band, bandwidth, SCS, or ARFCN
// defaults.

package webservice

import (
	"strconv"
	"strings"

	"github.com/mmt/mmt-studio-gnb/smo/internal/radiocatalog"
)

// deriveBand returns only values present in the injected local catalog. It
// deliberately does not infer duplex from equality of DL/UL ARFCNs.
func deriveBand(catalog radiocatalog.Catalog, rawDLARFCN string) (band, duplex string) {
	arfcn, ok := parseDLARFCN(rawDLARFCN)
	if !ok {
		return "", ""
	}
	entry, err := catalog.ResolveDLARFCN(arfcn)
	if err != nil {
		return "", ""
	}
	return entry.Name, entry.Duplex
}

// radioOptions selects the configured range policy associated with the
// highest-priority catalog band containing the current downlink NR-ARFCN.
func radioOptions(catalog radiocatalog.Catalog, rawDLARFCN string) (bandwidthsMHz, ssbSCSKHz []int) {
	arfcn, ok := parseDLARFCN(rawDLARFCN)
	if !ok {
		return nil, nil
	}
	band, err := catalog.ResolveDLARFCN(arfcn)
	if err != nil {
		return nil, nil
	}
	rangePolicy, ok := catalog.Range(band.FrequencyRange)
	if !ok {
		return nil, nil
	}
	return append([]int(nil), rangePolicy.ChannelBandwidthsMHz...),
		append([]int(nil), rangePolicy.SSBSubcarrierSpacingsKHz...)
}

func parseDLARFCN(raw string) (int64, bool) {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return value, err == nil && value >= 0
}
