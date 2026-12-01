// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package config — typed gNB configuration.
//
// Precedence (highest to lowest):
//
//  1. CLI flag overrides (via config.ApplyFlags).
//  2. Environment variables (GNB_* ; see field tags).
//  3. YAML file passed via --config / GNB_CONFIG.
//
// There is no built-in operational configuration.
// The YAML file is mandatory. Environment variables and CLI flags may
// override values supplied by that file, but production never overlays
// deployment data on a compiled-in reference profile. Missing operational
// data is rejected at startup.
//
// One flat struct holds every knob a deployment may tune — cell
// radio caps, SON thresholds, OAM, nFAPI transport, webservice bind.
// Each subsystem reads its slice of the struct at boot.
package config

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"gopkg.in/yaml.v3"
)

// Config is the root shape. Sub-types group related knobs.
type Config struct {
	// LogLevel is the required global log threshold.
	LogLevel         string            `yaml:"log_level"`
	LogFormat        string            `yaml:"log_format"`
	LogModuleLevels  map[string]string `yaml:"log_module_levels"`
	CLogModuleLevels map[string]string `yaml:"c_log_module_levels"`
	// Logging destinations and bounds are mandatory local policy.
	LogFile           string               `yaml:"log_file"`
	LogFileMaxBytes   int64                `yaml:"log_file_max_bytes"`
	LogFileMaxBackups int                  `yaml:"log_file_max_backups"`
	LogRingEntries    int                  `yaml:"log_ring_entries"`
	Diagnostics       runobs.CaptureConfig `yaml:"diagnostics"`
	Access            AccessConfig         `yaml:"access"`
	// PMFileDir — directory for TS 28.532 measCollecFile XML
	// (Ph 68). Empty disables the PM file writer.
	PM             PMConfig             `yaml:"pm"`
	Bridge         BridgeConfig         `yaml:"bridge"`
	Cell           CellConfig           `yaml:"-" o1section:"cell"`
	Radio          RadioConfig          `yaml:"-" o1section:"radio"`
	SIB            SIBGenConfig         `yaml:"-" o1section:"sib"`
	SIB1           SIB1Config           `yaml:"-" o1section:"sib1"`
	OtherSI        OtherSIConfig        `yaml:"-" o1section:"other_si"`
	RRCDedicated   RRCDedicatedConfig   `yaml:"-" o1section:"rrc_dedicated"`
	MIB            MIBConfig            `yaml:"-" o1section:"mib"`
	Scheduler      SchedulerConfig      `yaml:"-" o1section:"scheduler"`
	SchedulerRadio SchedulerRadioConfig `yaml:"-" o1section:"scheduler_radio"`
	RRM            RRMConfig            `yaml:"rrm"`
	// SliceAdmission is the O1-managed part of the former rrm: section
	// (mmtSliceAdmission + RRMPolicyRatio), see o1scope.go.
	SliceAdmission SliceAdmissionConfig `yaml:"-" o1section:"slice_admission"`
	SON            SONConfig            `yaml:"son"`
	OAM            OAMConfig            `yaml:"oam"`
	NFAPI          NFAPIConfig          `yaml:"nfapi"`
	GTPU           GTPUConfig           `yaml:"gtpu"`
	Webservice     WebserviceConfig     `yaml:"webservice"`
	Management     ManagementConfig     `yaml:"management"`
}

// AccessConfig owns bounded, time-limited state used while random access is in
// progress. These limits are deployment policy, not values defined by 3GPP.
type AccessConfig struct {
	PendingRAEntries int           `yaml:"pending_ra_entries"`
	PendingRATTL     time.Duration `yaml:"pending_ra_ttl"`
	// The DRB policies are O1-managed (mmtDrbLogicalChannel, mmtDrbRlc).
	DRBLogicalChannel DRBLogicalChannelPolicy `yaml:"-" o1section:"drb_logical_channel"`
	DRBRLC            DRBRLCPolicy            `yaml:"-" o1section:"drb_rlc"`
}

// GTPUConfig — the DU's F1-U GTP-U socket toward the CU-UP (TS 38.425).
// When F1UBindAddr is set ("ip:port"), the DU opens its F1-U socket at
// startup and, on each F1 UE Context Modification carrying a DRB, allocates
// a local F1-U TEID + binds the CU-UP remote endpoint, then forwards each
// reassembled UL DRB SDU as a G-PDU on the tunnel. Empty leaves F1-U closed
// (the UL SDU still surfaces as EV_UL_SDU for the Go side).
type GTPUConfig struct {
	F1UBindAddr string `yaml:"f1u_bind_addr"`
	// F1UPeerPort is the CU-UP UDP port used with the transport address
	// signalled by F1AP. F1AP carries the address and TEID but not a UDP port,
	// so this is mandatory local deployment configuration when F1-U is open.
	F1UPeerPort uint16 `yaml:"f1u_peer_port"`
}

// ManagementConfig selects between standalone (local EMS is
// authoritative; webservice + JSON-RPC accept writes) and external
// (OSS/BSS via NETCONF is authoritative; every other transport
// serves read-only views).
type ManagementConfig struct {
	// Mode: "standalone" (default) | "external".
	// Protocols groups the F1/E2/O1 transport configs. See protocols.go.
	Protocols Extras `yaml:"protocols"`
}

// BridgeConfig seeds internal/bridge.Init.
type BridgeConfig struct {
	HotCores                  []int  `yaml:"hot_cores"`
	SocketMemMB               []int  `yaml:"socket_mem_mb"`
	HugeDir                   string `yaml:"huge_dir"`
	FilePrefix                string `yaml:"file_prefix"`
	MemoryBackend             string `yaml:"memory_backend"`
	CmdRingSlots              uint32 `yaml:"cmd_ring_slots"`
	EventRingSlots            uint32 `yaml:"event_ring_slots"`
	SlotRingSlots             uint32 `yaml:"slot_ring_slots"`
	F1URxRingSlots            uint32 `yaml:"f1u_rx_ring_slots"`
	L2MaxCatchupSlots         uint16 `yaml:"l2_max_catchup_slots"`
	WorkerIdleSleepUS         uint32 `yaml:"worker_idle_sleep_us"`
	ShutdownDrainTimeoutMS    uint32 `yaml:"shutdown_drain_timeout_ms"`
	ShutdownDrainPollUS       uint32 `yaml:"shutdown_drain_poll_us"`
	F1UDDDSPeriodMS           uint32 `yaml:"f1u_ddds_period_ms"`
	F1UDesiredBufferBytes     uint32 `yaml:"f1u_desired_buffer_bytes"`
	RALoadWindowMS            uint32 `yaml:"ra_load_window_ms"`
	GTPKeepaliveEnabled       *bool  `yaml:"gtp_keepalive_enabled"`
	GTPKeepalivePollMS        uint32 `yaml:"gtp_keepalive_poll_ms"`
	GTPKeepaliveEchoPeriodMS  uint32 `yaml:"gtp_keepalive_echo_period_ms"`
	GTPKeepaliveMissThreshold uint32 `yaml:"gtp_keepalive_miss_threshold"`
	NFAPIPhySupportsSRS       *bool  `yaml:"nfapi_phy_supports_srs"`
	NFAPIPhySupportsCSIRS     *bool  `yaml:"nfapi_phy_supports_csi_rs"`
	// The PHY transmits the downlink PRS PDU (SCF 3.4.2.4a); off, a radio
	// profile with a PRS resource is refused.
	NFAPIPhySupportsPRS   *bool `yaml:"nfapi_phy_supports_prs"`
	NFAPIPhySupportsPUCCH *bool `yaml:"nfapi_phy_supports_pucch"`
	// The PHY decodes UCI multiplexed on a PUSCH (the puschUci part of
	// the PUSCH PDU, SCF 3.4.3.2; reported in a UCI.indication PUSCH
	// PDU, 3.4.9.1). false keeps a UE's PUSCH and PUCCH out of one slot;
	// the OAI reference PHY has no such receiver.
	NFAPIPhySupportsUCIOnPUSCH *bool   `yaml:"nfapi_phy_supports_uci_on_pusch"`
	NFAPIPhySupportsDFTSOFDM   *bool   `yaml:"nfapi_phy_supports_dfts_ofdm"`
	NFAPIPhyPUSCHMaxPTRSPorts  *int64  `yaml:"nfapi_phy_pusch_max_ptrs_ports"`
	ULStatsLogEveryPDUs        *uint64 `yaml:"ul_stats_log_every_pdus"`
	OAIStatsLogPeriodFrames    *uint16 `yaml:"oai_stats_log_period_frames"`
	EmitTimingLogEveryErrors   *uint32 `yaml:"emit_timing_log_every_errors"`
}

// PMConfig owns collection cadence, retention, and TS 28.532 file identity.
// None of these values are defined by the radio specifications; they are
// deployment policy and therefore must be present in local configuration.
type PMConfig struct {
	TickInterval           time.Duration `yaml:"tick_interval"`
	BufferLength           int           `yaml:"buffer_length"`
	MeasInfoID             string        `yaml:"meas_info_id"`
	MeasObjectLDN          string        `yaml:"meas_object_ldn"`
	SubscriberQueueEntries int           `yaml:"subscriber_queue_entries"`
	FileDir                string        `yaml:"file_dir"`
	FilePrefix             string        `yaml:"file_prefix"`
	Vendor                 string        `yaml:"vendor"`
	DNPrefix               string        `yaml:"dn_prefix"`
	Mkdirs                 bool          `yaml:"mkdirs"`
}

// CellConfig covers admission budgets — propagated to rrm.Cell at boot.
type CellConfig struct {
	PCI        int   `yaml:"pci"`
	MaxUEs     int32 `yaml:"max_ues"`
	DRBBudget  int   `yaml:"drb_budget"`
	PRBCeiling int   `yaml:"prb_ceiling"`
}

// RadioConfig contains direct inputs to the resolved physical-cell model.
// Pointers distinguish a configured zero from an absent key. Missing required
// values are errors; cell.Resolve never overlays a compiled-in reference cell.
// NRM intents are normalized by the SMO applier, while SCF carrier/grid details
// that the NRM does not model remain local deployment inputs.
// The resolved model is installed before workers or P5 can run.
// SchedulerConfig — how the cell chooses BETWEEN UEs.
//
// These decide which UE gets a slot, how hard to drive its link, and
// how many fit in a TTI. They are not signalled to any UE and the 3GPP
// NRM does not model them, so ownership.Registry classifies every one
// OwnerLocal: deployment configuration, never an SMO parameter.
//
// Pointers distinguish configured zero from omission. Startup coherence
// checks reject an incomplete policy; there is no operational C fallback.
type SchedulerConfig struct {
	// Per-slot UE ceilings, the link-adaptation BLER target and the HARQ
	// retransmission bound: the four values the O1 mmtSchedulerPolicy
	// container carried before the whole policy moved into it.
	MaxUEsPerSlotDL *uint8 `yaml:"max_ues_per_slot_dl"`
	MaxUEsPerSlotUL *uint8 `yaml:"max_ues_per_slot_ul"`
	// SchedPolicy orders the UEs with demand: 1 qos (proportional fairness
	// weighted by 5QI priority, delay budget and GBR deficit), 2 pf, 3 rr.
	SchedPolicy *uint8 `yaml:"sched_policy"`
	// MaxPUCCHsPerSlot bounds the PUCCH receptions of one uplink slot.
	MaxPUCCHsPerSlot *uint8 `yaml:"max_pucchs_per_slot"`
	// MaxActiveUEs: the UEs with a transmission in flight at once -
	// simultaneous users, apart from the UEs connected (cell.max_ues) and
	// the UEs one TTI schedules (max_ues_per_slot_dl/_ul). It sizes the
	// cell's downlink HARQ store; a UE beyond it stays connected and waits.
	// A change at run time takes effect from the next slot; a value above
	// the store sized at the start is bounded by it until the next start.
	MaxActiveUEs  *uint16 `yaml:"max_active_ues"`
	TargetBlerPct *uint8  `yaml:"target_bler_pct"`
	HARQMaxRetx   *uint8  `yaml:"harq_max_retx"`
	SRBMaxMCS     *uint8  `yaml:"srb_max_mcs"`
	// DLInitialMCS is the configured MCS used until the UE supplies a
	// CSI/CQI report. CQI index 0 means out-of-range in TS 38.214 Table
	// 5.2.2.1-2; it is not permission to invent an MCS.
	DLInitialMCS *uint8 `yaml:"dl_initial_mcs"`
	// ULInitialMCS is the connected-grant bootstrap MCS. Index zero is
	// valid, so presence is represented separately from its value.
	ULInitialMCS *uint8 `yaml:"ul_initial_mcs"`
	PollFrames   *uint8 `yaml:"poll_frames"`
	DLMaxLayers  *uint8 `yaml:"dl_max_layers"`
	ULMaxLayers  *uint8 `yaml:"ul_max_layers"`
	// PeerMinK1Slots is the peer's HARQ-ACK turnaround requirement
	// where it exceeds what TS 38.214 Table 5.3-1 requires. It cannot
	// lower the floor: the scheduler derives that from the clause and
	// clamps. Named for what it is -- min_k1 is the derived value and
	// belongs to the clause, not to a deployment.
	PeerMinK1Slots    *uint8  `yaml:"peer_min_k1_slots"`
	ULMinGrantBytes   *uint16 `yaml:"ul_min_grant_bytes"`
	ULFirstGrantBytes *uint16 `yaml:"ul_first_grant_bytes"`
	// Msg3 allocation is a local scheduling decision carried to the UE in
	// the Random Access Response. The same configured values must drive the
	// RAR grant and the PUSCH reception armed in L1.
	Msg3RBStart               *uint16 `yaml:"msg3_rb_start"`
	Msg3RBSize                *uint16 `yaml:"msg3_rb_size"`
	Msg3MCS                   *uint8  `yaml:"msg3_mcs"`
	Msg3MaxRetx               *uint8  `yaml:"msg3_max_retx"`
	Msg3RARTPC                *uint8  `yaml:"msg3_rar_tpc"`
	Msg3RetxTPC               *uint8  `yaml:"msg3_retx_tpc"`
	OLLAStepDownQ4            *uint8  `yaml:"olla_step_down_q4"`
	HARQFeedbackSlotTolerance *uint8  `yaml:"harq_feedback_slot_tolerance"`
	Msg3AbandonMarginMS       *uint16 `yaml:"msg3_abandon_margin_ms"`
	UEIdleReapFrames          *uint16 `yaml:"ue_idle_reap_frames"`
	SRSRankThresholdDB        *uint8  `yaml:"srs_rank_threshold_db"`
	SNRCQIFloorDB             *int8   `yaml:"snr_cqi_floor_db"`
	SNRCQISlopeNum            *uint8  `yaml:"snr_cqi_slope_num"`
	SNRCQISlopeDen            *uint8  `yaml:"snr_cqi_slope_den"`
	ULSNRMCSBackoff           *uint8  `yaml:"ul_snr_mcs_backoff"`
	ULCRCPromoteMinOK         *uint8  `yaml:"ul_crc_promote_min_ok"`
	ULCRCPromoteMaxFailPct    *uint8  `yaml:"ul_crc_promote_max_fail_pct"`
	ULCRCPromoteMCS           *uint8  `yaml:"ul_crc_promote_mcs"`
	// The PUSCH closed loop (TS 38.213 7.1.1); interval 0 turns it off.
	PUSCHTargetSNRDB      *int8   `yaml:"pusch_target_snr_db"`
	PUSCHTPCIntervalSlots *uint16 `yaml:"pusch_tpc_interval_slots"`
	PUSCHTPCMinPHLevel    *uint8  `yaml:"pusch_tpc_min_ph_level"`
	// The PUCCH closed loop (TS 38.213 7.2.1); interval 0 turns it off.
	PUCCHTargetSNRDB      *int8   `yaml:"pucch_target_snr_db"`
	PUCCHTPCIntervalSlots *uint16 `yaml:"pucch_tpc_interval_slots"`
	// Slots a CSI report steers the downlink; 0 = the last report holds.
	CQIMaxAgeSlots *uint16 `yaml:"cqi_max_age_slots"`
	// These are local scheduler arithmetic, QoS weighting, MAC-CE cadence,
	// and bounded-drain policies. Their ranges mirror the C trust boundary;
	// no checked-in air-interface specification assigns deployment values.
	// CellPFEWMAAlphaQ16: the proportional-fair average's step per slot,
	// Q16 (66 is about one part in a thousand: a window of about a
	// thousand slots, the usual PF time constant); applied lazily by the
	// scheduler, so idle UEs cost a slot nothing.
	CellPFEWMAAlphaQ16 *uint16 `yaml:"cell_pf_ewma_alpha_q16"`
	// CellPFBetaQ8: the exponent of the achievable rate in the metric
	// r^beta / average, Q8 (256: beta = 1, proportional fair itself).
	CellPFBetaQ8              *uint16 `yaml:"cell_pf_beta_q8"`
	CellPFRateProbePRBDivisor *uint8  `yaml:"cell_pf_rate_probe_prb_divisor"`
	// SchedCandidatesPerSlot: the UEs the pass ranks for one slot, the
	// best so many of each RRM slice, from which the slot's PDSCHs /
	// PUSCHs and MU-MIMO group members are taken; at least
	// max_ues_per_slot_dl / _ul.
	SchedCandidatesPerSlot *uint8 `yaml:"sched_candidates_per_slot"`
	// MUChanCorrMaxQ8: the largest normalised correlation of two UEs'
	// sounded channels (SRS) that lets them share resource blocks, Q8
	// (256: any).
	MUChanCorrMaxQ8            *uint16 `yaml:"mu_chan_corr_max_q8"`
	QoSPriorityWeightStep      *uint8  `yaml:"qos_priority_weight_step"`
	QoSPDBUrgencyDivisor       *uint8  `yaml:"qos_pdb_urgency_divisor"`
	QoSGBRDeficitMultiplier    *uint8  `yaml:"qos_gbr_deficit_multiplier"`
	TACommandMinIntervalFrames *uint16 `yaml:"ta_command_min_interval_frames"`
	TAKeepaliveMarginFrames    *uint16 `yaml:"ta_keepalive_margin_frames"`
	QoSUrgencyBase             *uint16 `yaml:"qos_urgency_base"`
	DLRetxPriorityBonus        *uint64 `yaml:"dl_retx_priority_bonus"`
	ULSRPriorityBonus          *uint64 `yaml:"ul_sr_priority_bonus"`
	ULRetxPriorityBonus        *uint64 `yaml:"ul_retx_priority_bonus"`
	// CQIMCSOffset is signed and zero is a real setting -- it means
	// "schedule at exactly the spectral efficiency the CQI reports" --
	// so nil and 0 differ here, unlike the fields above.
	CQIMCSOffset *int8 `yaml:"cqi_mcs_offset"`
}

// ToPolicy renders the section as the key/value form the bridge pushes.
// Runtime validation requires the complete set; omission here preserves
// nil-vs-zero only until preflight rejects an incomplete deployment.
func (s SchedulerConfig) ToPolicy() map[string]int64 {
	out := map[string]int64{}
	put8 := func(k string, v *uint8) {
		if v != nil {
			out[k] = int64(*v)
		}
	}
	put16 := func(k string, v *uint16) {
		if v != nil {
			out[k] = int64(*v)
		}
	}
	put8("max-ues-per-slot-dl", s.MaxUEsPerSlotDL)
	put8("max-ues-per-slot-ul", s.MaxUEsPerSlotUL)
	put8("sched-policy", s.SchedPolicy)
	put8("max-pucchs-per-slot", s.MaxPUCCHsPerSlot)
	put16("max-active-ues", s.MaxActiveUEs)
	put8("target-bler-pct", s.TargetBlerPct)
	put8("harq-max-retx", s.HARQMaxRetx)
	put8("srb-max-mcs", s.SRBMaxMCS)
	put8("dl-initial-mcs", s.DLInitialMCS)
	put8("ul-initial-mcs", s.ULInitialMCS)
	put8("poll-frames", s.PollFrames)
	put8("dl-max-layers", s.DLMaxLayers)
	put8("ul-max-layers", s.ULMaxLayers)
	put8("peer-min-k1-slots", s.PeerMinK1Slots)
	put16("ul-min-grant-bytes", s.ULMinGrantBytes)
	put16("ul-first-grant-bytes", s.ULFirstGrantBytes)
	put16("msg3-rb-start", s.Msg3RBStart)
	put16("msg3-rb-size", s.Msg3RBSize)
	put8("msg3-mcs", s.Msg3MCS)
	put8("msg3-max-retx", s.Msg3MaxRetx)
	put8("msg3-rar-tpc", s.Msg3RARTPC)
	put8("msg3-retx-tpc", s.Msg3RetxTPC)
	put8("olla-step-down-q4", s.OLLAStepDownQ4)
	put8("harq-feedback-slot-tolerance", s.HARQFeedbackSlotTolerance)
	put16("msg3-abandon-margin-ms", s.Msg3AbandonMarginMS)
	put16("ue-idle-reap-frames", s.UEIdleReapFrames)
	put8("srs-rank-threshold-db", s.SRSRankThresholdDB)
	if s.SNRCQIFloorDB != nil {
		out["snr-cqi-floor-db"] = int64(*s.SNRCQIFloorDB)
	}
	put8("snr-cqi-slope-num", s.SNRCQISlopeNum)
	put8("snr-cqi-slope-den", s.SNRCQISlopeDen)
	put8("ul-snr-mcs-backoff", s.ULSNRMCSBackoff)
	put8("ul-crc-promote-min-ok", s.ULCRCPromoteMinOK)
	put8("ul-crc-promote-max-fail-pct", s.ULCRCPromoteMaxFailPct)
	put8("ul-crc-promote-mcs", s.ULCRCPromoteMCS)
	if s.PUSCHTargetSNRDB != nil {
		out["pusch-target-snr-db"] = int64(*s.PUSCHTargetSNRDB)
	}
	put16("pusch-tpc-interval-slots", s.PUSCHTPCIntervalSlots)
	put8("pusch-tpc-min-ph-level", s.PUSCHTPCMinPHLevel)
	if s.PUCCHTargetSNRDB != nil {
		out["pucch-target-snr-db"] = int64(*s.PUCCHTargetSNRDB)
	}
	put16("pucch-tpc-interval-slots", s.PUCCHTPCIntervalSlots)
	put16("cqi-max-age-slots", s.CQIMaxAgeSlots)
	put16("cell-pf-ewma-alpha-q16", s.CellPFEWMAAlphaQ16)
	put16("cell-pf-beta-q8", s.CellPFBetaQ8)
	put8("cell-pf-rate-probe-prb-divisor", s.CellPFRateProbePRBDivisor)
	put8("sched-candidates-per-slot", s.SchedCandidatesPerSlot)
	put16("mu-chan-corr-max-q8", s.MUChanCorrMaxQ8)
	put8("qos-priority-weight-step", s.QoSPriorityWeightStep)
	put8("qos-pdb-urgency-divisor", s.QoSPDBUrgencyDivisor)
	put8("qos-gbr-deficit-multiplier", s.QoSGBRDeficitMultiplier)
	put16("ta-command-min-interval-frames", s.TACommandMinIntervalFrames)
	put16("ta-keepalive-margin-frames", s.TAKeepaliveMarginFrames)
	put16("qos-urgency-base", s.QoSUrgencyBase)
	if s.DLRetxPriorityBonus != nil {
		out["dl-retx-priority-bonus"] = int64(*s.DLRetxPriorityBonus)
	}
	if s.ULSRPriorityBonus != nil {
		out["ul-sr-priority-bonus"] = int64(*s.ULSRPriorityBonus)
	}
	if s.ULRetxPriorityBonus != nil {
		out["ul-retx-priority-bonus"] = int64(*s.ULRetxPriorityBonus)
	}
	if s.CQIMCSOffset != nil {
		out["cqi-mcs-offset"] = int64(*s.CQIMCSOffset)
	}
	return out
}

type RadioConfig struct {
	PCI              *uint16 `yaml:"pci"`
	SCSCommon        *uint8  `yaml:"scs_common"`         // mu: 0=15,1=30,2=60,3=120 kHz
	ChannelRasterKHz *uint16 `yaml:"channel_raster_khz"` // selected TS 38.104 channel raster
	FrameDuplexType  *uint8  `yaml:"frame_duplex_type"`  // 0=FDD, 1=TDD
	DLBandwidthMHz   *uint16 `yaml:"dl_bandwidth_mhz"`
	ULBandwidthMHz   *uint16 `yaml:"ul_bandwidth_mhz"`
	DLFrequencyKHz   *uint32 `yaml:"dl_frequency_khz"`
	ULFrequencyKHz   *uint32 `yaml:"ul_frequency_khz"`
	// NR-ARFCN is a separate 3GPP numeric domain from the nFAPI carrier-center
	// frequency in kHz. Local TS 38.104 v19.5.0 clauses 5.4.2.1-2 convert and
	// cross-check both explicit values before F1 or PHY startup.
	ARFCNDL          *uint32 `yaml:"arfcn_dl"`
	ARFCNUL          *uint32 `yaml:"arfcn_ul"`
	DLK0             *uint16 `yaml:"dl_k0"`
	ULK0             *uint16 `yaml:"ul_k0"`
	DLGridSize       *uint16 `yaml:"dl_grid_size"`
	ULGridSize       *uint16 `yaml:"ul_grid_size"`
	NumTxAnt         *uint8  `yaml:"num_tx_ant"`
	NumRxAnt         *uint8  `yaml:"num_rx_ant"`
	SSBOffsetPointA  *uint16 `yaml:"ssb_offset_point_a"`
	SSBSubcarrierOff *uint8  `yaml:"ssb_subcarrier_offset"`
	SSBPeriod        *uint8  `yaml:"ssb_period"`
	BetaPSS          *uint8  `yaml:"beta_pss"`
	SSBSCSKHz        *uint16 `yaml:"ssb_scs_khz"`
	// SSBCase is the TS 38.213 clause 4.1 candidate SS/PBCH block
	// position case (A: 15 kHz; B, C: 30 kHz), fixed per operating band
	// by TS 38.104 Table 5.4.3.3-1. cell.Resolve places every block
	// of ssb-PositionsInBurst, and its SIB1, from it.
	SSBCase             *string `yaml:"ssb_case" o1enum:"A,B,C"`
	PRACHSequenceLength *uint8  `yaml:"prach_sequence_length"`
	PRACHSubCSpacing    *uint8  `yaml:"prach_subcarrier_spacing"`
	PRACHConfigIndex    *uint8  `yaml:"prach_config_index"`
	PRACHRootSeqIndex   *uint16 `yaml:"prach_root_sequence_index"`
	PRACHZeroCorrConf   *uint8  `yaml:"prach_zero_corr_conf"`
	// The PHY half of RACH-ConfigGeneric msg1-FrequencyStart; SIB1
	// carries the UE half. CheckRACHConfig compares them.
	Msg1FrequencyStart *uint16 `yaml:"msg1_frequency_start"`
	PUCCHHoppingID     *uint16 `yaml:"pucch_hopping_id"`
	CORESET0BWPStart   *uint16 `yaml:"coreset0_bwp_start"`
	CORESET0BWPSize    *uint16 `yaml:"coreset0_bwp_size"`
}

// MIBConfig is the master information block a UE reads before it can
// find SIB1. A wrong value here does not degrade the cell, it makes it
// undiscoverable, so every field is explicit rather than derived.
//
// Pointers distinguish "not configured" from "configured to zero":
// cell_barred = 0 means BARRED, which is a real setting.
type MIBConfig struct {
	SSBSubcarrierOffset  *uint8 `yaml:"ssb_subcarrier_offset"`
	DMRSTypeAPosition    *uint8 `yaml:"dmrs_type_a_position"` // 0=pos2, 1=pos3
	Coreset0Index        *uint8 `yaml:"coreset0_index"`       // pdcch-ConfigSIB1
	SearchSpace0         *uint8 `yaml:"search_space0"`
	CellBarred           *uint8 `yaml:"cell_barred"`            // 0=barred, 1=notBarred
	IntraFreqReselection *uint8 `yaml:"intra_freq_reselection"` // 0=allowed, 1=notAllowed
}

// Set reports whether any MIB field was configured.
func (m MIBConfig) Set() bool {
	return m.SSBSubcarrierOffset != nil || m.DMRSTypeAPosition != nil ||
		m.Coreset0Index != nil || m.SearchSpace0 != nil ||
		m.CellBarred != nil || m.IntraFreqReselection != nil
}

// RRCConfig is the DEDICATED configuration handed to a UE in RRCSetup:
// its PUCCH resources, SRS, and CORESET#1.
//
// These are the values the scheduler arms receptions from, so a
// deployment that changes one without the other gets a gNB listening
// where no UE transmits. bridge.CheckRadioConfig compares them at
// bring-up for exactly that reason.
type RRCConfig struct {
	SRPRB            *uint16 `yaml:"sr_prb"`
	SRSym            *uint8  `yaml:"sr_symbol"`
	SROffsetSlots    *uint8  `yaml:"sr_offset_slots"`
	SRInitialCS      *uint8  `yaml:"sr_initial_cs"`
	CSIPRB           *uint16 `yaml:"csi_prb"`
	CSINrofPRBs      *uint8  `yaml:"csi_nrof_prbs"`
	SRSSequenceID    *uint16 `yaml:"srs_sequence_id"`
	SRSCSRS          *uint8  `yaml:"srs_c_srs"`
	Coreset1Duration *uint8  `yaml:"coreset1_duration"`

	// RLC-Config (38.331) for the signalling bearer. The gNB's own RLC
	// entity is configured from the SAME values: a UE polling on a
	// different timer than the gNB expects retransmits into a window
	// that has already closed.
	RLCTPollRetransmit  *uint8 `yaml:"rlc_t_poll_retransmit"`
	RLCPollPDU          *uint8 `yaml:"rlc_poll_pdu"`
	RLCPollByte         *uint8 `yaml:"rlc_poll_byte"`
	RLCMaxRetxThreshold *uint8 `yaml:"rlc_max_retx_threshold"`
	RLCTReassembly      *uint8 `yaml:"rlc_t_reassembly"`
	// MAC dedicated configuration (38.331 MAC-CellGroupConfig and
	// LogicalChannelConfig). The first three and SRTransMax have a
	// gNB-side consumer as well -- see qos_config_srbs, which is
	// configured from these same values -- so they are one value
	// with two consumers, not free parameters.
	// Values are 38.331 ENUMERATED indices, not milliseconds.
	LCPPriority            *int64 `yaml:"lcp_priority"`
	LCPPrioritisedBitRate  *int64 `yaml:"lcp_prioritised_bit_rate"`
	LCPBucketSizeDuration  *int64 `yaml:"lcp_bucket_size_duration"`
	SRTransMax             *int64 `yaml:"sr_trans_max"`
	PeriodicBSRTimer       *int64 `yaml:"periodic_bsr_timer"`
	RetxBSRTimer           *int64 `yaml:"retx_bsr_timer"`
	PHRPeriodicTimer       *int64 `yaml:"phr_periodic_timer"`
	PHRProhibitTimer       *int64 `yaml:"phr_prohibit_timer"`
	PHRTxPowerFactorChange *int64 `yaml:"phr_tx_power_factor_change"`
	RLCTStatusProhibit     *int64 `yaml:"rlc_t_status_prohibit"`

	// PHY dedicated configuration (PDSCH/PUCCH/SRS/CSI). The UE
	// acts on these; the gNB keeps no second copy. Also 38.331
	// ENUMERATED indices. csi_rs_power_control_offset is signed.
	PDSCHHARQACKCodebook           *int64 `yaml:"pdsch_harq_ack_codebook"`
	PrecoderGranularity            *int64 `yaml:"precoder_granularity"`
	RBGSize                        *int64 `yaml:"rbg_size"`
	PUSCHRBGSize                   *int64 `yaml:"pusch_rbg_size"`
	PUCCHClosedLoopIndex           *int64 `yaml:"pucch_closed_loop_index"`
	SRSNrofPorts                   *int64 `yaml:"srs_nrof_ports"`
	SRSGroupOrSequenceHopping      *int64 `yaml:"srs_group_or_sequence_hopping"`
	CSIRSNrofPorts                 *int64 `yaml:"csi_rs_nrof_ports"`
	CSIRSCdmType                   *int64 `yaml:"csi_rs_cdm_type"`
	CSIRSPowerControlOffset        *int64 `yaml:"csi_rs_power_control_offset"`
	CSIReportResourceType          *int64 `yaml:"csi_report_resource_type"`
	CSITimeRestrictionChannel      *int64 `yaml:"csi_time_restriction_channel"`
	CSITimeRestrictionInterference *int64 `yaml:"csi_time_restriction_interference"`
	CSISubbandSize                 *int64 `yaml:"csi_subband_size"`
	PHRModeOtherCG                 *int64 `yaml:"phr_mode_other_cg"`
	PDSCHResourceAllocation        *int64 `yaml:"pdsch_resource_allocation"`
	PUCCHDeltaFFormat0             *int64 `yaml:"pucch_delta_f_format0"`
	PUCCHDeltaFFormat2             *int64 `yaml:"pucch_delta_f_format2"`
	PUCCHP0                        *int64 `yaml:"pucch_p0"`
	PUSCHResourceAllocation        *int64 `yaml:"pusch_resource_allocation"`
	PUSCHCodebookSubset            *int64 `yaml:"pusch_codebook_subset"`
	PUSCHMaxRank                   *int64 `yaml:"pusch_max_rank"`
	SRSUsage                       *int64 `yaml:"srs_usage"`
	PDCCHDciFormats                *int64 `yaml:"pdcch_dci_formats"`
	PDSCHBundleSize                *int64 `yaml:"pdsch_bundle_size"`
	SRNrofSymbols                  *int64 `yaml:"sr_nrof_symbols"`
	SRFormat                       *int64 `yaml:"sr_format"`
	CSIFormat                      *int64 `yaml:"csi_format"`
	CSIAddDMRS                     *int64 `yaml:"csi_add_dmrs"`
	CSIPi2BPSK                     *int64 `yaml:"csi_pi2bpsk"`
	CSIOCCLength                   *int64 `yaml:"csi_occ_length"`
	CSIOCCIndex                    *int64 `yaml:"csi_occ_index"`
	SFIRNTI                        *int64 `yaml:"sfi_rnti"`
	SFIPeriodSlots                 *int64 `yaml:"sfi_period_slots"`
	SFIOffsetSlots                 *int64 `yaml:"sfi_offset_slots"`
	SFIDCIPayloadBits              *int64 `yaml:"sfi_dci_payload_bits"`
	SFICombinationIdx              *int64 `yaml:"sfi_combination_index"`
	CSINrofSymbols                 *int64 `yaml:"csi_nrof_symbols"`
	PUCCHP0Value                   *int64 `yaml:"pucch_p0_value"`
	CSIRSStartingRB                *int64 `yaml:"csi_rs_starting_rb"`
	SearchSpaceAL4Candidates       *int64 `yaml:"dedicated_searchspace_al4_candidates"`
}

// BroadcastConfig is what SIB1 tells every UE in the cell and 3GPP does
// not model in the NRM: the radio-link-failure timers the UE runs, its
// uplink alignment timer, and the paging cycle. The gNB only broadcasts
// these -- it keeps no second copy -- but a deployment still has to be
// able to set them.
// TimeDomainAlloc is one row of a PDSCH time-domain resource allocation
// list (TS 38.331 PDSCH-TimeDomainResourceAllocation): the mapping type,
// the SLIV and, when the deployment states it, k0. TS 38.331 declares
// "k0 INTEGER(0..32) OPTIONAL" with "When the field is absent the UE
// applies the value 0"; a stated k0 is signalled even when it is 0, so
// a cell whose reference broadcasts the explicit form can reproduce it.
type TimeDomainAlloc struct {
	MappingType          int64  `yaml:"mapping_type"`
	StartSymbolAndLength int64  `yaml:"start_symbol_and_length"`
	K0                   *int64 `yaml:"k0" optional:"true"`
}

// PUSCHTimeDomainAlloc is one row of the PUSCH time-domain resource
// allocation list (TS 38.331 PUSCH-TimeDomainResourceAllocation): the
// mapping type, the SLIV and the row's k2 slot offset. The scheduler is
// pushed the whole list and selects, per DCI slot, the row whose k2
// reaches an UL slot, so the list broadcast to the UE is the list it
// schedules from.
type PUSCHTimeDomainAlloc struct {
	MappingType          int64 `yaml:"mapping_type"`
	StartSymbolAndLength int64 `yaml:"start_symbol_and_length"`
	K2                   int64 `yaml:"k2"`
}

type BroadcastConfig struct {
	T310               *uint8 `yaml:"t310"`
	N310               *uint8 `yaml:"n310"`
	T311               *uint8 `yaml:"t311"`
	N311               *uint8 `yaml:"n311"`
	T319               *uint8 `yaml:"t319"`
	TimeAlignmentTimer *uint8 `yaml:"time_alignment_timer"`
	DefaultPagingCycle *uint8 `yaml:"default_paging_cycle"`
	PagingNs           *uint8 `yaml:"paging_ns"`
	// Broadcast values with no NRM attribute behind them.
	// searchspace_al4_candidates and pucch_group_hopping also reach
	// the scheduler and the PHY, so they are one value with two
	// consumers.
	SearchSpaceAL4Candidates    *int64 `yaml:"searchspace_al4_candidates"`
	CellReservedForOperatorUse  *int64 `yaml:"cell_reserved_for_operator_use"`
	BCCHModificationPeriodCoeff *int64 `yaml:"bcch_modification_period_coeff"`
	PucchGroupHopping           *int64 `yaml:"pucch_group_hopping"`
	T300                        *int64 `yaml:"t300"`
	T301                        *int64 `yaml:"t301"`

	// PDSCH/PUSCH time-domain resource allocation lists. Empty
	// means "keep the reference rows": an empty list would
	// otherwise broadcast a SIB1 with no allocation at all.
	PDSCHTimeDomainAlloc []TimeDomainAlloc `yaml:"pdsch_time_domain_allocations"`
	PUSCHTimeDomainAlloc []TimeDomainAlloc `yaml:"pusch_time_domain_allocations"`
}

// Set reports whether any broadcast timer was configured.
func (b BroadcastConfig) Set() bool {
	return b.T310 != nil || b.N310 != nil || b.T311 != nil || b.N311 != nil ||
		b.T319 != nil || b.TimeAlignmentTimer != nil ||
		b.DefaultPagingCycle != nil || b.PagingNs != nil ||
		b.SearchSpaceAL4Candidates != nil ||
		b.CellReservedForOperatorUse != nil ||
		b.BCCHModificationPeriodCoeff != nil ||
		b.PucchGroupHopping != nil ||
		b.T300 != nil ||
		b.T301 != nil ||
		len(b.PDSCHTimeDomainAlloc) > 0 ||
		len(b.PUSCHTimeDomainAlloc) > 0
}

// Set reports whether any dedicated field was configured.
func (r RRCConfig) Set() bool {
	return r.SRPRB != nil || r.SRSym != nil || r.SROffsetSlots != nil ||
		r.SRInitialCS != nil || r.CSIPRB != nil || r.CSINrofPRBs != nil ||
		r.SRSSequenceID != nil || r.SRSCSRS != nil ||
		r.Coreset1Duration != nil || r.RLCTPollRetransmit != nil ||
		r.RLCPollPDU != nil || r.RLCPollByte != nil ||
		r.RLCMaxRetxThreshold != nil || r.RLCTReassembly != nil ||
		r.LCPPriority != nil ||
		r.LCPPrioritisedBitRate != nil ||
		r.LCPBucketSizeDuration != nil ||
		r.SRTransMax != nil ||
		r.PeriodicBSRTimer != nil ||
		r.RetxBSRTimer != nil ||
		r.PHRPeriodicTimer != nil ||
		r.PHRProhibitTimer != nil ||
		r.PHRTxPowerFactorChange != nil ||
		r.RLCTStatusProhibit != nil ||
		r.PDSCHHARQACKCodebook != nil ||
		r.PrecoderGranularity != nil ||
		r.RBGSize != nil ||
		r.PUSCHRBGSize != nil ||
		r.PUCCHClosedLoopIndex != nil ||
		r.SRSNrofPorts != nil ||
		r.SRSGroupOrSequenceHopping != nil ||
		r.CSIRSNrofPorts != nil ||
		r.CSIRSCdmType != nil ||
		r.CSIRSPowerControlOffset != nil ||
		r.CSIReportResourceType != nil ||
		r.CSITimeRestrictionChannel != nil ||
		r.CSITimeRestrictionInterference != nil ||
		r.CSISubbandSize != nil ||
		r.PHRModeOtherCG != nil ||
		r.PDSCHResourceAllocation != nil ||
		r.PUCCHDeltaFFormat0 != nil ||
		r.PUCCHDeltaFFormat2 != nil ||
		r.PUCCHP0 != nil ||
		r.PUSCHResourceAllocation != nil ||
		r.PUSCHCodebookSubset != nil ||
		r.PUSCHMaxRank != nil ||
		r.SRSUsage != nil ||
		r.PDCCHDciFormats != nil ||
		r.PDSCHBundleSize != nil ||
		r.SRNrofSymbols != nil ||
		r.SRFormat != nil ||
		r.CSIFormat != nil ||
		r.CSIAddDMRS != nil ||
		r.CSIPi2BPSK != nil ||
		r.CSIOCCLength != nil ||
		r.CSIOCCIndex != nil ||
		r.SFIRNTI != nil ||
		r.SFIPeriodSlots != nil ||
		r.SFIOffsetSlots != nil ||
		r.SFIDCIPayloadBits != nil ||
		r.SFICombinationIdx != nil ||
		r.CSINrofSymbols != nil ||
		r.PUCCHP0Value != nil ||
		r.CSIRSStartingRB != nil ||
		r.SearchSpaceAL4Candidates != nil
}

// SIBGenConfig schedules additional SI messages (SIB2/3/4/19...).
// MIB, SIB1, and RRCSetup are generated from their separate complete
// explicit blocks.
type SIBGenConfig struct {
	// A pointer distinguishes an explicitly empty schedule (other_si: [])
	// from a missing schedule. An empty schedule is a real deployment
	// decision: this cell broadcasts SIB1 only.
	OtherSI *[]SIEntry `yaml:"other_si"`
}

// SIEntry is one SI message: the SIB types it carries and its
// physical periodicity in radio frames. Conversion to the TS 38.331
// si-Periodicity ENUMERATED index happens only at the SIB1 codec boundary.
type SIEntry struct {
	SIBs          []int64 `yaml:"sibs"`
	PeriodicityRF uint16  `yaml:"periodicity_rf"`
	// ValueTags are the SIB-TypeInfo valueTag (TS 38.331, INTEGER 0..31)
	// of each SIB in sibs, in the same order; empty signals none. A
	// valueTag changes when the SIB's content changes, so it is the
	// operator's statement about the broadcast content, not a counter
	// the DU invents.
	ValueTags []int64 `yaml:"value_tags"`
	// AreaScope signals SIB-TypeInfo areaScope (TS 38.331: "Indicates
	// that a SIB is area specific") on every SIB of this message.
	AreaScope bool `yaml:"area_scope"`
}

// Set reports whether the radio section carries any override.
func (r RadioConfig) Set() bool {
	return r.PCI != nil || r.SCSCommon != nil || r.ChannelRasterKHz != nil || r.FrameDuplexType != nil ||
		r.DLBandwidthMHz != nil || r.ULBandwidthMHz != nil ||
		r.DLFrequencyKHz != nil || r.ULFrequencyKHz != nil ||
		r.DLK0 != nil || r.ULK0 != nil ||
		r.ARFCNDL != nil || r.ARFCNUL != nil ||
		r.DLGridSize != nil || r.ULGridSize != nil ||
		r.NumTxAnt != nil || r.NumRxAnt != nil ||
		r.SSBOffsetPointA != nil || r.SSBSubcarrierOff != nil || r.SSBPeriod != nil ||
		r.BetaPSS != nil || r.SSBSCSKHz != nil ||
		r.PRACHSequenceLength != nil || r.PRACHSubCSpacing != nil ||
		r.PRACHConfigIndex != nil || r.PRACHRootSeqIndex != nil || r.PRACHZeroCorrConf != nil ||
		r.Msg1FrequencyStart != nil ||
		r.PUCCHHoppingID != nil || r.CORESET0BWPStart != nil || r.CORESET0BWPSize != nil
}

// RRMConfig — per-UE RRM defaults (RRC timer overrides).
type RRMConfig struct {
	MetricsPublishInterval time.Duration `yaml:"metrics_publish_interval"`
	// QoSHintEntries is local bounded-memory policy, not an air-interface value.
	// Zero means missing and is rejected before the RRM manager is started.
	QoSHintEntries int `yaml:"qos_hint_entries"`
}

// SliceAdmissionConfig is the slice admission policy of the cell, managed
// over O1: UnknownSlicePolicy and DefaultSliceBudget are the
// mmtSliceAdmission vendor container of the NRCellDU; SliceBudgets are
// its 3GPP RRMPolicyRatio entries (TS 28.541 clause 4.3.44), one budget
// dimension per resourceType (RRC, DRB, PRB) as a percentage of the
// mmtCellCapacity ceiling.
type SliceAdmissionConfig struct {
	// UnknownSlicePolicy is mandatory admission policy: reject or use-default.
	UnknownSlicePolicy string                 `yaml:"unknown_slice_policy"`
	DefaultSliceBudget *RRMSliceLimitsConfig  `yaml:"default_slice_budget"`
	SliceBudgets       []RRMSliceBudgetConfig `yaml:"slice_budgets"`
	// SchedulerSlices is what the scheduler applies per slot: the
	// RRMPolicyRatio entries with resourceType PRB (both directions),
	// PRB_DL or PRB_UL, each S-NSSAI's rRMPolicyMaxRatio / MinRatio /
	// DedicatedRatio per direction (odu/c/include/sched/gnb_slice.h).
	// Derived from the O1 datastore, never written in YAML.
	SchedulerSlices []SchedulerSliceConfig `yaml:"-"`
}

// SchedulerSliceConfig is one RRMPolicyRatio member for the scheduler, in
// percent of the grid per direction (TS 28.541 RRMPolicyRatio semantics:
// max = ceiling, min = prioritized floor, dedicated = reserved floor).
type SchedulerSliceConfig struct {
	SST                                uint8
	SD                                 *uint32
	DLMaxPct, DLMinPct, DLDedicatedPct uint8
	ULMaxPct, ULMinPct, ULDedicatedPct uint8
	// The O-RAN RRMPolicyRBAlloc segment per direction, in carrier PRBs
	// (startCellRBAlloc less the carrier's offsetToCarrier); count 0: none.
	DLRBStart, DLRBCount, ULRBStart, ULRBCount uint16
}

// RRMSliceLimitConfig makes limited versus unlimited operation explicit.
// Value is required only for mode=limited and forbidden for mode=unlimited.
type RRMSliceLimitConfig struct {
	Mode  string `yaml:"mode"`
	Value int64  `yaml:"value"`
}

type RRMSliceLimitsConfig struct {
	MaxUEs     RRMSliceLimitConfig `yaml:"max_ues"`
	DRBBudget  RRMSliceLimitConfig `yaml:"drb_budget"`
	PRBCeiling RRMSliceLimitConfig `yaml:"prb_ceiling"`
}

// RRMSliceBudgetConfig identifies a concrete S-NSSAI. Pointer SD preserves
// the TS 23.003 clause 28.4.2 distinction between absent SD and 000000.
type RRMSliceBudgetConfig struct {
	SST                  uint8   `yaml:"sst"`
	SD                   *uint32 `yaml:"sd"`
	RRMSliceLimitsConfig `yaml:",inline"`
}

// SONConfig — ANR/MRO/MLB thresholds.
type SONConfig struct {
	ANRStaleAfter    time.Duration `yaml:"anr_stale_after"`
	MROBanThreshold  int           `yaml:"mro_ban_threshold"`
	MROBanWindow     time.Duration `yaml:"mro_ban_window"`
	MLBHighPct       int           `yaml:"mlb_high_pct"`
	MLBLowPct        int           `yaml:"mlb_low_pct"`
	MLBNeighbourPCIs []int64       `yaml:"mlb_neighbour_pcis"`
}

// OAMConfig — store path + O1 JSON-RPC listener bind.
type OAMConfig struct {
	DBPath string `yaml:"db_path"`
}

// NFAPIConfig — nFAPI P5 / P7 transport.
type NFAPIConfig struct {
	Enabled  bool    `yaml:"enabled"`
	PhyID    uint16  `yaml:"phy_id"`
	PNFPhyID *uint16 `yaml:"pnf_phy_id"`

	// PeerProfile selects the far-end dialect on the external nFAPI
	// seam: "ue-sim" (default — today's behavior, bit-for-bit) or
	// "oai-pnf" (OAI's PNF: P5 over SCTP with the nFAPI prologue,
	// P7 re-framed to OAI's 18-byte header, PNF is slot-clock master).
	// See docs/oai-pnf-profile-design.md.
	PeerProfile string `yaml:"peer_profile"`
	// P5ListenAddr is where the oai-pnf profile accepts the PNF's
	// SCTP association (OAI VNF convention "127.0.0.1:50001").
	P5ListenAddr string `yaml:"p5_listen_addr"`
	// P5MaxAssociations is explicit listener ownership. This manager has one
	// PNF session state machine, so only one simultaneous association is valid.
	P5MaxAssociations int    `yaml:"p5_max_associations"`
	P5PPID            uint32 `yaml:"p5_ppid"`
	// P7VNFAddr is the IPv4 the PNF should send P7 datagrams to —
	// patched into CONFIG.request; must be reachable from the PNF and
	// match the C data path's UDP bind. Defaults to the host part of
	// P5ListenAddr.
	P7VNFAddr              string        `yaml:"p7_vnf_addr"`
	P5ResponseTimeout      time.Duration `yaml:"p5_response_timeout"`
	P5StartResponseTimeout time.Duration `yaml:"p5_start_response_timeout"`
	// Operator liveness policy for the OAI external slot-clock profile, not a
	// radio-spec timer. Mandatory when that profile is selected.
	P7LivenessTimeout time.Duration `yaml:"p7_liveness_timeout"`
	// PNFPhyConfig is the peer-profile PNF_CONFIG.request PHY/RF mapping
	// encoded as hexadecimal bytes. Its semantics are peer dialect data,
	// not a portable SCF default, so a deployment must state it explicitly.
	PNFPhyConfig string `yaml:"pnf_phy_config"`

	// External P7 transport to a real PHY/PNF over UDP (SCF 222.10
	// §4.2, e.g. the multi-UE simulator). When P7External is set the C
	// nFAPI I/O thread bridges tx_ring/rx_ring to P7PeerAddr:P7PeerPort
	// (the PNF), binding locally on P7BindPort. Independent of Enabled
	// (which gates P5). When false, the explicit internal-PHY simulator
	// consumes the same typed P7 messages.
	P7External bool   `yaml:"p7_external"`
	P7BindAddr string `yaml:"p7_bind_addr"`
	P7PeerAddr string `yaml:"p7_peer_addr"`
	P7PeerPort uint16 `yaml:"p7_peer_port"`
	P7BindPort uint16 `yaml:"p7_bind_port"`

	// MAC-vs-OTA slot timing: on every SLOT.indication N the MAC schedules
	// slot N + SlotAdvance (nFAPI transport + baseband L1 + RU/RF pipeline
	// delay), one fixed number per deployment that differs between rfsim,
	// a fronthaul RU and Aerial. It must sit inside the timing window.
	SlotAdvance    uint16 `yaml:"slot_advance"`
	TimingWindow   *uint8 `yaml:"timing_window"`
	TimingInfoMode *uint8 `yaml:"timing_info_mode"`
	// The explicit internal-PHY simulator keeps a bounded queue of future
	// slot/SRS indications. Its capacity is required only when p7_external
	// is false; external deployments do not carry dormant fallback config.
	InternalPHYPendingEntries uint16 `yaml:"internal_phy_pending_entries"`

	TimingInfoPeriod *uint8 `yaml:"timing_info_period"`

	// Pinned OAI peer CONFIG.request policy. These values are neither part of
	// the resolved physical cell nor safely inferable from the peer name.
	// They are explicit local peer-profile configuration.
	BCHPayloadFlag  *uint8  `yaml:"bch_payload_flag"`
	MIB             *uint32 `yaml:"mib"`
	BeamIDs         []uint8 `yaml:"beam_ids"`
	RSSIMeasurement *uint8  `yaml:"rssi_measurement"`
	VendorTagF002   *uint32 `yaml:"vendor_tag_f002"`
	VendorTagA002   *uint8  `yaml:"vendor_tag_a002"`

	// LocalL1, when present, makes this O-DU own its OAI L1: the PNF
	// process is launched, supervised and stopped by the O-DU as one
	// bundle (docs/du-l1-bundle.md). Absent means the PNF is supervised
	// outside this process (a rig, another host) and only the P5/P7
	// transport above applies. Valid only with peer_profile oai-pnf.
	LocalL1 *LocalL1Config `yaml:"local_l1"`
}

// LocalL1Config is the local deployment policy for the OAI L1 process the
// O-DU owns. Every value is an explicit deployment input and none is a
// radio parameter; the L1 reads its own radio configuration from
// ConfigFile.
type LocalL1Config struct {
	// Executable is the absolute path of nr-softmodem.
	Executable string `yaml:"executable"`
	// ConfigFile is the OAI configuration document passed as `-O`.
	ConfigFile string `yaml:"config_file"`
	// Args follow `-O <config_file>` verbatim (for the PNF: --nfapi PNF and
	// the radio front-end selection such as --rfsim).
	Args []string `yaml:"args"`
	// WorkingDir is the process working directory; the OAI build resolves
	// its plug-ins relative to it.
	WorkingDir string `yaml:"working_dir"`
	// Environment is added to the O-DU's environment for the L1
	// (LD_LIBRARY_PATH for the plug-ins, NFAPI_TRACE_LEVEL).
	Environment map[string]string `yaml:"environment"`
	// RestartDelay, RestartLimit and RestartInterval are the supervision
	// policy: an exit is relaunched after RestartDelay; RestartLimit
	// launches within RestartInterval stop supervision until the O-DU
	// restarts (the StartLimitBurst / StartLimitIntervalSec contract the
	// separate L1 unit carried before the bundle).
	RestartDelay    time.Duration `yaml:"restart_delay"`
	RestartLimit    int           `yaml:"restart_limit"`
	RestartInterval time.Duration `yaml:"restart_interval"`
	// StopTimeout bounds the wait after SIGTERM before SIGKILL when the
	// O-DU stops.
	StopTimeout time.Duration `yaml:"stop_timeout"`
	// LogLineMaxBytes bounds one relayed L1 output line.
	LogLineMaxBytes int `yaml:"log_line_max_bytes"`
}

// L1Args is the complete argument vector for the owned L1: the OAI `-O`
// configuration option followed by the configured arguments.
func (l LocalL1Config) L1Args() []string {
	return append([]string{"-O", l.ConfigFile}, l.Args...)
}

// WebserviceConfig — Chi + pongo2 HTTP service.
type WebserviceConfig struct {
	Enabled           bool                 `yaml:"enabled"`
	ListenAddr        string               `yaml:"listen_addr"`
	TemplateDir       string               `yaml:"template_dir"`
	StaticDir         string               `yaml:"static_dir"`
	LogDefaultEntries int                  `yaml:"log_default_entries"`
	LogMaxEntries     int                  `yaml:"log_max_entries"`
	LocalConfig       configconsole.Policy `yaml:"local_config"`
}

// LoadFile reads one complete strict YAML document into an empty Config.
// An absent path or file is an error; no factory profile is overlaid.
func LoadFile(path string) (Config, error) {
	var cfg Config
	if path == "" {
		return cfg, fmt.Errorf("config: path is required")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("config: read %s: %w", path, err)
	}
	return Decode(b)
}

// Decode strictly decodes one complete O-DU startup document. The local
// maintenance console uses this same decoder before every atomic commit.
func Decode(b []byte) (Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config: parse: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return cfg, fmt.Errorf("config: parse: multiple YAML documents are not allowed")
		}
		return cfg, fmt.Errorf("config: parse trailing data: %w", err)
	}
	return cfg, nil
}

// ApplyEnv overlays supported GNB_* environment variables onto cfg.
// Invalid values are rejected instead of being silently ignored.
func (cfg *Config) ApplyEnv() error {
	if v := os.Getenv("GNB_DB_PATH"); v != "" {
		cfg.OAM.DBPath = v
	}
	if v := os.Getenv("GNB_O1_LISTEN"); v != "" {
		cfg.Management.Protocols.O1.RESTBindAddr = v
	}
	if v := os.Getenv("GNB_WEB_LISTEN"); v != "" {
		cfg.Webservice.ListenAddr = v
	}
	if v := os.Getenv("GNB_WEB_ENABLED"); v != "" {
		value, err := parseBool(v)
		if err != nil {
			return fmt.Errorf("GNB_WEB_ENABLED: %w", err)
		}
		cfg.Webservice.Enabled = value
	}
	if v := os.Getenv("GNB_NFAPI_ENABLED"); v != "" {
		value, err := parseBool(v)
		if err != nil {
			return fmt.Errorf("GNB_NFAPI_ENABLED: %w", err)
		}
		cfg.NFAPI.Enabled = value
	}
	if v := os.Getenv("GNB_CELL_MAX_UES"); v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			return fmt.Errorf("GNB_CELL_MAX_UES: %w", err)
		}
		cfg.Cell.MaxUEs = int32(n)
	}
	if v := os.Getenv("GNB_CELL_PRB_CEILING"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("GNB_CELL_PRB_CEILING: %w", err)
		}
		cfg.Cell.PRBCeiling = n
	}
	if v := os.Getenv("GNB_NETCONF_LISTEN"); v != "" {
		cfg.Management.Protocols.O1.BindAddr = v
	}
	if v := os.Getenv("GNB_ODU_F1U_BIND_ADDR"); v != "" {
		cfg.GTPU.F1UBindAddr = v
	}
	if v := os.Getenv("GNB_ODU_F1U_PEER_PORT"); v != "" {
		n, err := strconv.ParseUint(v, 10, 16)
		if err != nil {
			return fmt.Errorf("GNB_ODU_F1U_PEER_PORT: %w", err)
		}
		cfg.GTPU.F1UPeerPort = uint16(n)
	}
	return nil
}

// ApplyFlags binds CLI overrides. The returned function applies only flags
// explicitly supplied by the operator; call it after YAML and environment
// processing so precedence is YAML -> environment -> CLI.
func (cfg *Config) ApplyFlags(fs *flag.FlagSet) func() {
	var dbPath, o1Listen, webListen, templateDir, staticDir string
	var webEnabled, nfapiEnabled bool
	var maxUEs int
	fs.StringVar(&dbPath, "db", "",
		"SQLite store path")
	fs.StringVar(&o1Listen, "o1-listen", "",
		"O1 JSON-RPC listen address")
	fs.StringVar(&webListen, "web-listen", "", "webservice listen address")
	fs.BoolVar(&webEnabled, "web", false,
		"enable the webservice")
	fs.StringVar(&templateDir, "template-dir", "", "pongo2 template directory")
	fs.StringVar(&staticDir, "static-dir", "", "static asset directory")
	fs.BoolVar(&nfapiEnabled, "nfapi", false,
		"bring up the nFAPI P5 association at boot")
	fs.IntVar(&maxUEs, "max-ues", 0, "cell admission cap")

	return func() {
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "db":
				cfg.OAM.DBPath = dbPath
			case "o1-listen":
				cfg.Management.Protocols.O1.RESTBindAddr = o1Listen
			case "web-listen":
				cfg.Webservice.ListenAddr = webListen
			case "web":
				cfg.Webservice.Enabled = webEnabled
			case "template-dir":
				cfg.Webservice.TemplateDir = templateDir
			case "static-dir":
				cfg.Webservice.StaticDir = staticDir
			case "nfapi":
				cfg.NFAPI.Enabled = nfapiEnabled
			case "max-ues":
				cfg.Cell.MaxUEs = int32(maxUEs)
			}
		})
	}
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on", "y":
		return true, nil
	case "0", "false", "no", "off", "n":
		return false, nil
	}
	return false, fmt.Errorf("invalid boolean %q", s)
}
