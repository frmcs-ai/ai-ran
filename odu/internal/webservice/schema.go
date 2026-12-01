// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// CM schema registry for the webservice forms.
//
// The generic /config/:moc/:dn form renders + validates input based
// on a typed Field list per MOC. Every feature area below has been
// enumerated so "all required configuration" is reachable through
// the GUI. Adding a new MOC means adding one entry here — the form
// handlers consume the schema without per-MOC code.

package webservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// FieldKind names the wire-level shape of a CM attribute so the
// form handler can render + parse it uniformly.
type FieldKind int

const (
	FieldInt FieldKind = iota
	FieldUint64
	FieldString
	FieldBool
	FieldIntList    // JSON []int
	FieldStringList // JSON []string
	FieldEnum       // one-of the supplied Values list
)

// Field describes one CM attribute for the forms.
type Field struct {
	Attr     string
	Label    string
	Kind     FieldKind
	Required bool
	Help     string
	Values   []string // only populated for FieldEnum
	Section  string   // grouping inside the edit form (e.g. "Radio", "SON")
}

// MOC groups every field that lives under one managed object class.
type MOC struct {
	Name   string
	Label  string
	Help   string
	DNHint string // example DN to show as the placeholder
	Group  string // high-level card on the /config index
	Fields []Field
}

// Group names used by the /config index. Kept as constants so the
// schema entries and the index template stay in sync.
const (
	GroupRadio        = "Radio & Cell"
	GroupMobility     = "Mobility"
	GroupQoS          = "QoS & Bearers"
	GroupSlicing      = "Slicing"
	GroupServices     = "Services"
	GroupInterconnect = "Interconnect"
	GroupSON          = "SON / Auto-tuning"
	GroupSystem       = "System"
)

// groupOrder fixes the display order of the cards on the index page.
var groupOrder = []string{
	GroupRadio,
	GroupMobility,
	GroupQoS,
	GroupSlicing,
	GroupServices,
	GroupInterconnect,
	GroupSON,
	GroupSystem,
}

// Section names used on the NRCellDU edit form. The same constant
// drives the schema tagging and the template's `{% ifequal %}` blocks.
const (
	SectionCore     = "Core radio & identity"
	SectionFrame    = "Duplex & frame structure"
	SectionRRM      = "RRM budgets"
	SectionMeas     = "Measurement policy"
	SectionRACH     = "SON — RACH optimisation"
	SectionCCO      = "SON — Coverage/Capacity"
	SectionES       = "SON — Energy saving"
	SectionRedCap   = "RedCap admission"
	SectionLTMTune  = "LTM tuning"
	SectionNeighbor = "Neighbour"
	SectionSlice    = "Slice"
	SectionQoS      = "QoS"
	SectionBearer   = "Bearer"
	SectionMBS      = "MBS"
	SectionXn       = "Xn peer"
	SectionSL       = "Sidelink"
	SectionSystem   = "System"
	SectionGeneral  = "General"
)

// schema is the registry. Every feature-area MOC appears here so the
// /config form exposes it. Fields declared `Required: true` are
// treated as hard prerequisites by the form submit path. Fields
// carry a `Section` tag that drives the edit-form layout.
var schema = []MOC{
	{
		Name:   "NRCellDU",
		Label:  "NR cell (NRCellDU)",
		Help:   "Per-cell configuration: PCI, identity, SCS, band, BW, duplex.",
		DNHint: "cell=1",
		Group:  GroupRadio,
		Fields: []Field{
			// Core radio/identity
			{Section: SectionCore, Attr: "pci", Label: "PCI", Kind: FieldInt, Required: true},
			{Section: SectionCore, Attr: "cellId", Label: "Cell ID", Kind: FieldUint64, Required: true},
			{Section: SectionCore, Attr: "tac", Label: "TAC", Kind: FieldInt, Required: true},
			{Section: SectionCore, Attr: "mcc", Label: "MCC", Kind: FieldString, Required: true},
			{Section: SectionCore, Attr: "mnc", Label: "MNC", Kind: FieldString, Required: true},
			{Section: SectionCore, Attr: "scs", Label: "SCS (kHz)", Kind: FieldEnum, Required: true,
				Values: []string{"15", "30", "60", "120", "240"}},
			{Section: SectionCore, Attr: "nrBand", Label: "NR band", Kind: FieldInt, Required: true},
			{Section: SectionCore, Attr: "dlBwPRB", Label: "DL BW (PRB)", Kind: FieldInt, Required: true},
			{Section: SectionCore, Attr: "ulBwPRB", Label: "UL BW (PRB)", Kind: FieldInt, Required: true},
			{Section: SectionCore, Attr: "siPeriodMs", Label: "SI period (ms)", Kind: FieldInt, Required: true},

			// Duplex + frame structure (FDD-TDD)
			{Section: SectionFrame, Attr: "duplexMode", Label: "Duplex mode", Kind: FieldEnum,
				Values: []string{"FDD", "TDD"}},
			{Section: SectionFrame, Attr: "tddUlDlPattern", Label: "TDD UL/DL pattern", Kind: FieldString,
				Help: "e.g. DDDSU, DDDDDDDSUU"},
			{Section: SectionFrame, Attr: "tddPeriodicityMs", Label: "TDD periodicity (ms)", Kind: FieldInt},
			{Section: SectionFrame, Attr: "tddSpecialSlotULSyms", Label: "S-slot UL symbols", Kind: FieldInt},

			// RRM budgets
			{Section: SectionRRM, Attr: "maxUEs", Label: "Max UEs", Kind: FieldInt},
			{Section: SectionRRM, Attr: "drbBudget", Label: "DRB budget", Kind: FieldInt},
			{Section: SectionRRM, Attr: "prbCeiling", Label: "PRB ceiling", Kind: FieldInt},

			// Measurement policy
			{Section: SectionMeas, Attr: "measA1ThresholdDBm", Label: "Meas A1 threshold (dBm)", Kind: FieldInt},
			{Section: SectionMeas, Attr: "measA2ThresholdDBm", Label: "Meas A2 threshold (dBm)", Kind: FieldInt},
			{Section: SectionMeas, Attr: "measA3OffsetDB", Label: "Meas A3 offset (dB)", Kind: FieldInt},
			{Section: SectionMeas, Attr: "measA4ThresholdDBm", Label: "Meas A4 threshold (dBm)", Kind: FieldInt},
			{Section: SectionMeas, Attr: "measA5ThresholdServingDBm", Label: "Meas A5 serving (dBm)", Kind: FieldInt},
			{Section: SectionMeas, Attr: "measA5ThresholdNeighbourDBm", Label: "Meas A5 neighbour (dBm)", Kind: FieldInt},
			{Section: SectionMeas, Attr: "measHysteresisDB", Label: "Meas hysteresis (dB)", Kind: FieldInt},

			// SON — RACH-opt
			{Section: SectionRACH, Attr: "rachCollisionThresholdPct", Label: "RACH collision threshold (%)", Kind: FieldInt},
			{Section: SectionRACH, Attr: "rachWindowSec", Label: "RACH window (s)", Kind: FieldInt},
			{Section: SectionRACH, Attr: "rachPreambleRootCount", Label: "RACH preamble root count", Kind: FieldInt},
			{Section: SectionRACH, Attr: "rachResponseWindowMs", Label: "RACH response window (ms)", Kind: FieldInt},

			// SON — CCO
			{Section: SectionCCO, Attr: "ccoMROWindowSec", Label: "CCO MRO window (s)", Kind: FieldInt},
			{Section: SectionCCO, Attr: "ccoMROThreshold", Label: "CCO MRO threshold", Kind: FieldInt},
			{Section: SectionCCO, Attr: "txPowerDBm", Label: "Tx power (dBm)", Kind: FieldInt},
			{Section: SectionCCO, Attr: "ccoTxPowerStepDB", Label: "CCO tx-power step (dB)", Kind: FieldInt},
			{Section: SectionCCO, Attr: "antennaTiltDeg", Label: "Antenna tilt (°)", Kind: FieldInt},
			{Section: SectionCCO, Attr: "ccoTiltStepDeg", Label: "CCO tilt step (°)", Kind: FieldInt},
			{Section: SectionCCO, Attr: "txPowerMaxDBm", Label: "Tx power max (dBm)", Kind: FieldInt},
			{Section: SectionCCO, Attr: "txPowerMinDBm", Label: "Tx power min (dBm)", Kind: FieldInt},
			{Section: SectionCCO, Attr: "antennaTiltMaxDeg", Label: "Tilt max (°)", Kind: FieldInt},
			{Section: SectionCCO, Attr: "antennaTiltMinDeg", Label: "Tilt min (°)", Kind: FieldInt},

			// SON — Energy Saving
			{Section: SectionES, Attr: "esLoadLowPct", Label: "ES load-low threshold (%)", Kind: FieldInt},
			{Section: SectionES, Attr: "esWindowSec", Label: "ES window (s)", Kind: FieldInt},
			{Section: SectionES, Attr: "cellEnergyState", Label: "Cell energy state", Kind: FieldEnum,
				Values: []string{"ACTIVE", "SLEEP"}},
			{Section: SectionES, Attr: "esOverlappingPCIs", Label: "ES overlapping PCIs (int list)", Kind: FieldIntList},

			// RedCap admission
			{Section: SectionRedCap, Attr: "redCapEnabled", Label: "RedCap enabled", Kind: FieldBool},
			{Section: SectionRedCap, Attr: "redCapMaxBwMHz", Label: "RedCap max BW (MHz)", Kind: FieldInt},
			{Section: SectionRedCap, Attr: "redCapMaxLayers", Label: "RedCap max layers", Kind: FieldInt},
			{Section: SectionRedCap, Attr: "redCapRejectWhenBusy", Label: "RedCap reject when busy", Kind: FieldBool},

			// LTM tuning
			{Section: SectionLTMTune, Attr: "ltmWindowMs", Label: "LTM sample window (ms)", Kind: FieldInt},
			{Section: SectionLTMTune, Attr: "ltmMaxCandidates", Label: "LTM max candidates", Kind: FieldInt},
			{Section: SectionLTMTune, Attr: "ltmSwitchHoldMs", Label: "LTM switch hold (ms)", Kind: FieldInt},
		},
	},

	{
		Name: "NRCellRelation", Label: "NR neighbour relation",
		Help:   "Target NR cell for handover / ANR.",
		DNHint: "nbr=1",
		Group:  GroupMobility,
		Fields: []Field{
			{Section: SectionNeighbor, Attr: "parentCell", Label: "Parent cell DN", Kind: FieldString, Required: true},
			{Section: SectionNeighbor, Attr: "targetPCI", Label: "Target PCI", Kind: FieldInt, Required: true},
			{Section: SectionNeighbor, Attr: "targetCellId", Label: "Target Cell ID", Kind: FieldUint64, Required: true},
			{Section: SectionNeighbor, Attr: "targetTAC", Label: "Target TAC", Kind: FieldInt, Required: true},
			{Section: SectionNeighbor, Attr: "targetMCC", Label: "Target MCC", Kind: FieldString, Required: true},
			{Section: SectionNeighbor, Attr: "targetMNC", Label: "Target MNC", Kind: FieldString, Required: true},
		},
	},

	{
		Name: "EUTRANeighbourRelation", Label: "E-UTRA neighbour (inter-RAT)",
		Help:   "Target LTE cell for inter-RAT handover.",
		DNHint: "eutraNbr=1",
		Group:  GroupMobility,
		Fields: []Field{
			{Section: SectionNeighbor, Attr: "eutraTargetPLMN", Label: "Target PLMN", Kind: FieldString, Required: true},
			{Section: SectionNeighbor, Attr: "eutraTargetECGI", Label: "Target ECGI", Kind: FieldUint64, Required: true},
			{Section: SectionNeighbor, Attr: "eutraTargetEARFCN", Label: "Target EARFCN", Kind: FieldInt, Required: true},
			{Section: SectionNeighbor, Attr: "eutraTargetT304Ms", Label: "T304 (ms)", Kind: FieldInt, Required: true},
		},
	},

	{
		Name: "LTMCandidate", Label: "LTM candidate cell",
		Help:   "Pre-configured beam target for L1/L2 mobility.",
		DNHint: "cell=1/ltmCandidate=0",
		Group:  GroupMobility,
		Fields: []Field{
			{Section: SectionGeneral, Attr: "ltmCandidatePCI", Label: "Candidate PCI", Kind: FieldInt, Required: true},
			{Section: SectionGeneral, Attr: "ltmCandidateTCI", Label: "TCI state id (0..127)", Kind: FieldInt, Required: true},
			{Section: SectionGeneral, Attr: "ltmCandidateRSRPThr", Label: "RSRP threshold (dBm)", Kind: FieldInt, Required: true},
		},
	},

	{
		Name: "SliceSupport", Label: "Slice support (per-cell)",
		Help:   "Declare one S-NSSAI the cell is willing to serve.",
		DNHint: "cell=1/sliceSupport=0",
		Group:  GroupSlicing,
		Fields: []Field{
			{Section: SectionSlice, Attr: "sliceSST", Label: "SST", Kind: FieldInt, Required: true},
			{Section: SectionSlice, Attr: "sliceSD", Label: "SD (24-bit int)", Kind: FieldInt},
		},
	},

	{
		Name: "UEAllowedNSSAI", Label: "UE allowed NSSAI",
		Help:   "Per-UE allowed-slice list pushed by the AMF.",
		DNHint: "ue=1",
		Group:  GroupSlicing,
		Fields: []Field{
			{Section: SectionSlice, Attr: "ueAllowedSSTs", Label: "Allowed SSTs (int list)", Kind: FieldIntList, Required: true},
			{Section: SectionSlice, Attr: "ueAllowedSDs", Label: "Allowed SDs (int list, parallel)", Kind: FieldIntList},
		},
	},

	{
		Name: "QoSProfile", Label: "QoS profile (per-5QI)",
		Help:   "TS 23.501 Table 5.7.4-1 knobs. URLLC 5QIs 82-85.",
		DNHint: "qos=82",
		Group:  GroupQoS,
		Fields: []Field{
			{Section: SectionQoS, Attr: "qos5QI", Label: "5QI", Kind: FieldInt, Required: true},
			{Section: SectionQoS, Attr: "qosResourceType", Label: "Resource type", Kind: FieldEnum,
				Values: []string{"Non-GBR", "GBR", "DelayCritical-GBR"}},
			{Section: SectionQoS, Attr: "qosPriorityLevel", Label: "Priority level", Kind: FieldInt},
			{Section: SectionQoS, Attr: "qosPacketDelayBudgetMs", Label: "Packet delay budget (ms)", Kind: FieldInt},
			{Section: SectionQoS, Attr: "qosPacketErrorRatePpm", Label: "Packet error rate (ppm)", Kind: FieldInt},
			{Section: SectionQoS, Attr: "qosDefaultAveragingWindowMs", Label: "Default averaging window (ms)", Kind: FieldInt},
			{Section: SectionQoS, Attr: "qosMaxDataBurstVolumeBytes", Label: "Max data burst volume (B)", Kind: FieldInt},
		},
	},

	{
		Name: "ConfiguredGrant", Label: "Configured grant (URLLC)",
		Help:   "Grant-free UL for a URLLC UE.",
		DNHint: "cg=1",
		Group:  GroupQoS,
		Fields: []Field{
			{Section: SectionQoS, Attr: "cgEnabled", Label: "Enabled", Kind: FieldBool},
			{Section: SectionQoS, Attr: "cgPeriodicitySlots", Label: "Periodicity (slots)", Kind: FieldInt},
			{Section: SectionQoS, Attr: "cgMCS", Label: "MCS (0-31)", Kind: FieldInt},
			{Section: SectionQoS, Attr: "cgTBSBytes", Label: "TBS (bytes)", Kind: FieldInt},
			{Section: SectionQoS, Attr: "cgTimeDomainOffset", Label: "Time-domain offset", Kind: FieldInt},
		},
	},

	{
		Name: "DRBQoS", Label: "DRB QoS binding",
		Help:   "Bind a DRB to a 5QI and toggle PDCP duplication.",
		DNHint: "drbQos=1/drb=1",
		Group:  GroupQoS,
		Fields: []Field{
			{Section: SectionBearer, Attr: "drbQoS5QI", Label: "Associated 5QI", Kind: FieldInt, Required: true},
			{Section: SectionBearer, Attr: "drbPdcpDuplication", Label: "PDCP duplication", Kind: FieldBool},
		},
	},

	{
		Name: "UERadioBearer", Label: "UE radio bearer",
		Help:   "Per-UE DRB descriptor table.",
		DNHint: "ue=1",
		Group:  GroupQoS,
		Fields: []Field{
			{Section: SectionBearer, Attr: "drbCount", Label: "DRB count", Kind: FieldInt, Required: true},
			{Section: SectionBearer, Attr: "drbId", Label: "DRB ID (on drb=N child DN)", Kind: FieldInt},
			{Section: SectionBearer, Attr: "drb5qi", Label: "DRB 5QI", Kind: FieldInt},
			{Section: SectionBearer, Attr: "drbRLCMode", Label: "RLC mode (0=UM,1=AM,2=TM)", Kind: FieldInt},
			{Section: SectionBearer, Attr: "drbLogChannel", Label: "Logical channel", Kind: FieldInt},
		},
	},

	{
		Name: "MBSSession", Label: "MBS session",
		Help:   "Multicast/broadcast session advertised on the cell.",
		DNHint: "mbsSession=0",
		Group:  GroupServices,
		Fields: []Field{
			{Section: SectionMBS, Attr: "mbsTMGI", Label: "TMGI (hex)", Kind: FieldString, Required: true},
			{Section: SectionMBS, Attr: "mbsActive", Label: "Active", Kind: FieldBool},
			{Section: SectionMBS, Attr: "mbsSessionType", Label: "Session type", Kind: FieldEnum,
				Values: []string{"broadcast", "multicast"}},
			{Section: SectionMBS, Attr: "mbsMRBID", Label: "MRB ID (1..512)", Kind: FieldInt},
			{Section: SectionMBS, Attr: "mbsPriority", Label: "Priority", Kind: FieldInt},
		},
	},

	{
		Name: "SidelinkConfig", Label: "Sidelink (NR-V2X)",
		Help:   "Cell-level PC5 / sidelink enable + destinations.",
		DNHint: "cell=1",
		Group:  GroupServices,
		Fields: []Field{
			{Section: SectionSL, Attr: "slEnabled", Label: "Sidelink enabled", Kind: FieldBool},
			{Section: SectionSL, Attr: "slMode", Label: "SL mode (0=disabled,1=Mode1,2=Mode2)", Kind: FieldInt},
			{Section: SectionSL, Attr: "slDestinationList", Label: "Destination L2 IDs (int list)", Kind: FieldIntList},
			{Section: SectionSL, Attr: "slPoolIDs", Label: "Resource pool IDs (int list)", Kind: FieldIntList},
		},
	},

	{
		Name: "XnPeer", Label: "Xn peer gNB",
		Help:   "Address + enable flag for an Xn association.",
		DNHint: "xnPeer=remote",
		Group:  GroupInterconnect,
		Fields: []Field{
			{Section: SectionXn, Attr: "xnPeerAddr", Label: "SCTP address (host:port)", Kind: FieldString, Required: true},
			{Section: SectionXn, Attr: "xnPeerName", Label: "Display name", Kind: FieldString},
			{Section: SectionXn, Attr: "xnPeerEnabled", Label: "Enabled", Kind: FieldBool},
		},
	},

	{
		Name: "SystemSettings", Label: "System-wide settings",
		Help:   "Cross-cell policy (EDT, self-heal).",
		DNHint: "system",
		Group:  GroupSystem,
		Fields: []Field{
			{Section: SectionSystem, Attr: "edtEnabled", Label: "EDT enabled", Kind: FieldBool},
			{Section: SectionSystem, Attr: "edtMaxBytes", Label: "EDT max bytes (NAS)", Kind: FieldInt},
			{Section: SectionSystem, Attr: "edtHoldMs", Label: "EDT hold (ms)", Kind: FieldInt},
			{Section: SectionSystem, Attr: "selfHealAgeSec", Label: "Self-heal age (s)", Kind: FieldInt},
			{Section: SectionSystem, Attr: "selfHealTransientTypes", Label: "Self-heal transient types (string list)", Kind: FieldStringList},
		},
	},
}

// findMOC returns the schema entry for a given MOC name. The registry
// is small enough that a linear scan is clearer than a map.
func findMOC(name string) *MOC {
	for i := range schema {
		if schema[i].Name == name {
			return &schema[i]
		}
	}
	return nil
}

// moduleList returns the registry ordered by MOC display label so
// the /config index page is deterministic.
func moduleList() []MOC {
	out := make([]MOC, len(schema))
	copy(out, schema)
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// GroupedModules is one card on the /config index: a logical
// group + the MOCs it holds, in display order.
type GroupedModules struct {
	Name    string
	Modules []MOC
}

// groupedModuleList returns the registry bucketed by Group, with
// cards in the order defined by groupOrder. Any MOC missing a Group
// tag lands in GroupSystem so it still surfaces.
func groupedModuleList() []GroupedModules {
	bucket := map[string][]MOC{}
	for _, m := range schema {
		g := m.Group
		if g == "" {
			g = GroupSystem
		}
		bucket[g] = append(bucket[g], m)
	}
	for k := range bucket {
		sort.Slice(bucket[k], func(i, j int) bool {
			return bucket[k][i].Label < bucket[k][j].Label
		})
	}
	out := make([]GroupedModules, 0, len(groupOrder))
	for _, g := range groupOrder {
		if mocs, ok := bucket[g]; ok {
			out = append(out, GroupedModules{Name: g, Modules: mocs})
		}
	}
	return out
}

// FieldRow is one pre-rendered row for the edit template: the Field
// plus the current value read from CM. Grouped below.
type FieldRow struct {
	Field Field
	Value string
}

// GroupedRows buckets FieldRows by their Section, preserving the
// order the sections first appear in the MOC.Fields slice so the
// edit form reads top-to-bottom the way the schema declared them.
type GroupedRows struct {
	Section string
	Rows    []FieldRow
}

// groupRowsBySection keeps the first-seen section order from the
// schema so operators read the form the way we tagged it.
func groupRowsBySection(rows []FieldRow) []GroupedRows {
	order := make([]string, 0, 8)
	idx := map[string]int{}
	for _, r := range rows {
		s := r.Field.Section
		if s == "" {
			s = SectionGeneral
		}
		if _, ok := idx[s]; !ok {
			idx[s] = len(order)
			order = append(order, s)
		}
	}
	out := make([]GroupedRows, len(order))
	for i, s := range order {
		out[i] = GroupedRows{Section: s}
	}
	for _, r := range rows {
		s := r.Field.Section
		if s == "" {
			s = SectionGeneral
		}
		i := idx[s]
		out[i].Rows = append(out[i].Rows, r)
	}
	return out
}

// parseField converts a raw form value into the JSON-friendly Go
// type the CM store expects.
func parseField(f Field, raw string) (any, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if f.Required {
			return nil, fmt.Errorf("%s is required", f.Label)
		}
		return nil, errSkipField
	}
	switch f.Kind {
	case FieldInt:
		v, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: expected integer, got %q", f.Label, raw)
		}
		return v, nil
	case FieldUint64:
		v, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: expected unsigned integer, got %q", f.Label, raw)
		}
		return v, nil
	case FieldString:
		return raw, nil
	case FieldBool:
		switch strings.ToLower(raw) {
		case "1", "true", "on", "yes":
			return true, nil
		case "0", "false", "off", "no":
			return false, nil
		}
		return nil, fmt.Errorf("%s: expected boolean", f.Label)
	case FieldEnum:
		for _, v := range f.Values {
			if v == raw {
				return raw, nil
			}
		}
		return nil, fmt.Errorf("%s: %q not in {%s}", f.Label, raw, strings.Join(f.Values, ","))
	case FieldIntList:
		var list []int
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			// accept comma-separated shorthand too
			parts := strings.Split(raw, ",")
			list = make([]int, 0, len(parts))
			for _, p := range parts {
				n, err := strconv.Atoi(strings.TrimSpace(p))
				if err != nil {
					return nil, fmt.Errorf("%s: expected JSON [..] or CSV of ints", f.Label)
				}
				list = append(list, n)
			}
		}
		return list, nil
	case FieldStringList:
		var list []string
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			list = strings.Split(raw, ",")
			for i := range list {
				list[i] = strings.TrimSpace(list[i])
			}
		}
		return list, nil
	}
	return nil, fmt.Errorf("%s: unknown field kind", f.Label)
}

// errSkipField is a sentinel meaning "this optional field was left
// blank — don't write anything to CM for it".
var errSkipField = errors.New("skip field")
