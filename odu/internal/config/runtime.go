// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ValidateRuntime rejects missing or incoherent deployment policy before any
// socket, EAL instance, worker, or protocol manager is started. Specification
// constants and derived cell values are validated in cell.Resolve; this method
// covers deployment-owned runtime values only.
func (cfg Config) ValidateRuntime() error {
	var problems []error
	require := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Errorf(format, args...))
		}
	}
	switch strings.ToUpper(strings.TrimSpace(cfg.LogLevel)) {
	case "DEBUG", "INFO", "WARN", "WARNING", "ERROR", "OFF":
	default:
		problems = append(problems, fmt.Errorf("log_level must be DEBUG, INFO, WARN, WARNING, ERROR, or OFF"))
	}
	switch strings.ToLower(strings.TrimSpace(cfg.LogFormat)) {
	case "text", "json":
	default:
		problems = append(problems, fmt.Errorf("log_format must be text or json"))
	}
	for module, level := range cfg.LogModuleLevels {
		require(strings.TrimSpace(module) != "", "log_module_levels contains an empty module name")
		switch strings.ToUpper(strings.TrimSpace(level)) {
		case "DEBUG", "INFO", "WARN", "WARNING", "ERROR", "OFF":
		default:
			problems = append(problems, fmt.Errorf("log_module_levels.%s has invalid level %q", module, level))
		}
	}
	cLogModules := map[string]bool{
		"common": true, "mac": true, "rlc": true, "sched": true,
		"up": true, "nfapi": true, "gtp": true, "ra": true,
	}
	for module, level := range cfg.CLogModuleLevels {
		name := strings.ToLower(strings.TrimSpace(module))
		require(cLogModules[name], "c_log_module_levels contains unknown C data-path module %q", module)
		switch strings.ToUpper(strings.TrimSpace(level)) {
		case "DEBUG", "INFO", "WARN", "WARNING", "ERROR", "OFF":
		default:
			problems = append(problems, fmt.Errorf("c_log_module_levels.%s has invalid level %q", module, level))
		}
	}
	if err := cfg.Diagnostics.Validate(); err != nil {
		problems = append(problems, fmt.Errorf("diagnostics: %w", err))
	}
	require(strings.TrimSpace(cfg.LogFile) != "", "log_file is required")
	require(cfg.LogFileMaxBytes > 0, "log_file_max_bytes must be greater than zero")
	require(cfg.LogFileMaxBackups > 0, "log_file_max_backups must be greater than zero")
	require(cfg.LogRingEntries > 0, "log_ring_entries must be greater than zero")
	require(cfg.Access.PendingRAEntries > 0, "access.pending_ra_entries must be greater than zero")
	require(cfg.Access.PendingRATTL > 0, "access.pending_ra_ttl must be greater than zero")
	if err := cfg.Access.DRBLogicalChannel.Validate(); err != nil {
		problems = append(problems, fmt.Errorf("access.drb_logical_channel: %w", err))
	}
	if err := cfg.Access.DRBRLC.Validate(); err != nil {
		problems = append(problems, fmt.Errorf("access.drb_rlc: %w", err))
	}
	if err := cfg.SIB.Validate(); err != nil {
		problems = append(problems, err)
	}
	require(len(cfg.Bridge.HotCores) > 0, "bridge.hot_cores is required")
	require(strings.TrimSpace(cfg.Bridge.FilePrefix) != "", "bridge.file_prefix is required")
	require(cfg.Bridge.MemoryBackend == "heap" || cfg.Bridge.MemoryBackend == "dpdk",
		"bridge.memory_backend must be heap or dpdk")
	require(cfg.Bridge.NFAPIPhySupportsSRS != nil,
		"bridge.nfapi_phy_supports_srs is required")
	require(cfg.Bridge.NFAPIPhySupportsCSIRS != nil,
		"bridge.nfapi_phy_supports_csi_rs is required")
	require(cfg.Bridge.NFAPIPhySupportsPRS != nil,
		"bridge.nfapi_phy_supports_prs is required")
	require(cfg.Bridge.NFAPIPhySupportsPUCCH != nil,
		"bridge.nfapi_phy_supports_pucch is required")
	require(cfg.Bridge.NFAPIPhySupportsUCIOnPUSCH != nil,
		"bridge.nfapi_phy_supports_uci_on_pusch is required")
	require(cfg.Bridge.NFAPIPhySupportsDFTSOFDM != nil,
		"bridge.nfapi_phy_supports_dfts_ofdm is required")
	require(cfg.Bridge.NFAPIPhyPUSCHMaxPTRSPorts != nil && *cfg.Bridge.NFAPIPhyPUSCHMaxPTRSPorts >= 0 &&
		*cfg.Bridge.NFAPIPhyPUSCHMaxPTRSPorts <= 2,
		"bridge.nfapi_phy_pusch_max_ptrs_ports is required, 0..2 (SCF pusch-Max-PTRS-Ports)")
	require(cfg.Bridge.ULStatsLogEveryPDUs != nil,
		"bridge.ul_stats_log_every_pdus is required (zero disables periodic summaries)")
	require(cfg.Bridge.OAIStatsLogPeriodFrames != nil,
		"bridge.oai_stats_log_period_frames is required (zero disables periodic summaries)")
	if cfg.Bridge.OAIStatsLogPeriodFrames != nil {
		require(*cfg.Bridge.OAIStatsLogPeriodFrames <= 1024,
			"bridge.oai_stats_log_period_frames must be zero or in 1..1024")
	}
	require(cfg.Bridge.EmitTimingLogEveryErrors != nil,
		"bridge.emit_timing_log_every_errors is required (zero disables sampled timing-error logs)")
	require(powerOfTwo(cfg.Bridge.CmdRingSlots), "bridge.cmd_ring_slots must be a non-zero power of two")
	require(powerOfTwo(cfg.Bridge.EventRingSlots), "bridge.event_ring_slots must be a non-zero power of two")
	require(powerOfTwo(cfg.Bridge.SlotRingSlots), "bridge.slot_ring_slots must be a non-zero power of two")
	require(powerOfTwo(cfg.Bridge.F1URxRingSlots), "bridge.f1u_rx_ring_slots must be a non-zero power of two")
	require(cfg.Bridge.L2MaxCatchupSlots > 0 && cfg.Bridge.L2MaxCatchupSlots <= 1024,
		"bridge.l2_max_catchup_slots must be in 1..1024")
	require(cfg.Bridge.WorkerIdleSleepUS > 0 && cfg.Bridge.WorkerIdleSleepUS <= 1_000_000,
		"bridge.worker_idle_sleep_us must be in 1..1000000")
	require(cfg.Bridge.ShutdownDrainTimeoutMS > 0 && cfg.Bridge.ShutdownDrainTimeoutMS <= 60_000,
		"bridge.shutdown_drain_timeout_ms must be in 1..60000")
	require(cfg.Bridge.ShutdownDrainPollUS > 0 && cfg.Bridge.ShutdownDrainPollUS <= 1_000_000,
		"bridge.shutdown_drain_poll_us must be in 1..1000000")
	if cfg.Bridge.ShutdownDrainTimeoutMS > 0 {
		require(uint64(cfg.Bridge.ShutdownDrainPollUS) <= uint64(cfg.Bridge.ShutdownDrainTimeoutMS)*1000,
			"bridge.shutdown_drain_poll_us must not exceed shutdown_drain_timeout_ms")
	}
	require(cfg.Bridge.F1UDDDSPeriodMS > 0 && cfg.Bridge.F1UDDDSPeriodMS <= 60_000,
		"bridge.f1u_ddds_period_ms must be in 1..60000")
	require(cfg.Bridge.F1UDesiredBufferBytes > 0,
		"bridge.f1u_desired_buffer_bytes must be greater than zero")
	require(cfg.Bridge.RALoadWindowMS > 0,
		"bridge.ra_load_window_ms must be greater than zero")
	require(cfg.Bridge.GTPKeepaliveEnabled != nil,
		"bridge.gtp_keepalive_enabled is required")
	if cfg.Bridge.GTPKeepaliveEnabled != nil && *cfg.Bridge.GTPKeepaliveEnabled {
		require(cfg.Bridge.GTPKeepalivePollMS > 0 && cfg.Bridge.GTPKeepalivePollMS <= 60_000,
			"bridge.gtp_keepalive_poll_ms must be in 1..60000 when enabled")
		// Local TS 29.281 V19.2.0 section 7.2.1 says an Echo Request
		// shall not be sent more often than every 60 seconds per path.
		require(cfg.Bridge.GTPKeepaliveEchoPeriodMS >= 60_000 &&
			cfg.Bridge.GTPKeepaliveEchoPeriodMS <= 86_400_000,
			"bridge.gtp_keepalive_echo_period_ms must be in 60000..86400000 when enabled")
		require(cfg.Bridge.GTPKeepaliveMissThreshold > 0 && cfg.Bridge.GTPKeepaliveMissThreshold <= 255,
			"bridge.gtp_keepalive_miss_threshold must be in 1..255 when enabled")
	} else if cfg.Bridge.GTPKeepaliveEnabled != nil {
		require(cfg.Bridge.GTPKeepalivePollMS == 0 && cfg.Bridge.GTPKeepaliveEchoPeriodMS == 0 &&
			cfg.Bridge.GTPKeepaliveMissThreshold == 0,
			"disabled bridge GTP keepalive requires poll, echo period, and miss threshold all zero")
	}

	require(cfg.PM.TickInterval > 0, "pm.tick_interval must be greater than zero")
	require(cfg.Radio.ARFCNDL != nil, "radio.arfcn_dl is required")
	require(cfg.Radio.ARFCNUL != nil, "radio.arfcn_ul is required")
	if err := cfg.ValidateRFFrequencyConsistency(); err != nil {
		problems = append(problems, fmt.Errorf("radio frequency consistency: %w", err))
	}
	if cfg.Radio.FrameDuplexType != nil && *cfg.Radio.FrameDuplexType == 1 &&
		cfg.Radio.ARFCNDL != nil && cfg.Radio.ARFCNUL != nil {
		require(*cfg.Radio.ARFCNDL == *cfg.Radio.ARFCNUL, "TDD requires equal radio DL/UL NR-ARFCN")
	}
	require(cfg.PM.BufferLength > 0, "pm.buffer_length must be greater than zero")
	require(cfg.PM.SubscriberQueueEntries > 0, "pm.subscriber_queue_entries must be greater than zero")
	require(strings.TrimSpace(cfg.PM.FilePrefix) != "", "pm.file_prefix is required")
	require(strings.TrimSpace(cfg.PM.MeasInfoID) != "", "pm.meas_info_id is required")
	require(strings.TrimSpace(cfg.PM.MeasObjectLDN) != "", "pm.meas_object_ldn is required")
	require(strings.TrimSpace(cfg.PM.Vendor) != "", "pm.vendor is required")
	require(strings.TrimSpace(cfg.PM.DNPrefix) != "", "pm.dn_prefix is required")

	require(cfg.Cell.MaxUEs > 0, "cell.max_ues must be greater than zero")
	require(cfg.Cell.DRBBudget > 0, "cell.drb_budget must be greater than zero")
	require(cfg.Cell.PRBCeiling > 0, "cell.prb_ceiling must be greater than zero")
	require(cfg.RRM.MetricsPublishInterval > 0, "rrm.metrics_publish_interval must be greater than zero")
	require(cfg.RRM.QoSHintEntries > 0, "rrm.qos_hint_entries must be greater than zero")
	unknownSlicePolicy := strings.ToLower(strings.TrimSpace(cfg.SliceAdmission.UnknownSlicePolicy))
	require(unknownSlicePolicy == "reject" || unknownSlicePolicy == "use-default",
		"mmtSliceAdmission.unknownSlicePolicy must be reject or use-default")
	if unknownSlicePolicy == "use-default" {
		if cfg.SliceAdmission.DefaultSliceBudget == nil {
			problems = append(problems, fmt.Errorf("mmtSliceAdmission.defaultSliceBudget is required for use-default policy"))
		} else if err := validateRRMSliceLimits(*cfg.SliceAdmission.DefaultSliceBudget); err != nil {
			problems = append(problems, fmt.Errorf("mmtSliceAdmission.defaultSliceBudget: %w", err))
		}
	} else if cfg.SliceAdmission.DefaultSliceBudget != nil {
		problems = append(problems, fmt.Errorf("mmtSliceAdmission.defaultSliceBudget is only valid with use-default policy"))
	}
	seenSlices := make(map[string]struct{}, len(cfg.SliceAdmission.SliceBudgets))
	for i, budget := range cfg.SliceAdmission.SliceBudgets {
		// TS 23.003 V19.6.0 clause 28.4.2 assigns 0..127 to the
		// standardized range; TS 23.501 V19.8.0 Table 5.15.2.2-1 defines
		// only 1..7. Operator-specific SST values 128..255 remain valid.
		if budget.SST == 0 || (budget.SST > 7 && budget.SST < 128) {
			problems = append(problems, fmt.Errorf("RRMPolicyRatio budget[%d].sst must be standardized 1..7 or operator-specific 128..255", i))
		}
		sdKey := "absent"
		if budget.SD != nil {
			if *budget.SD >= 0xFFFFFF {
				problems = append(problems, fmt.Errorf("RRMPolicyRatio budget[%d].sd must be 000000..FFFFFE; FFFFFF is reserved by TS 23.003 clause 28.4.2", i))
			}
			sdKey = fmt.Sprintf("%06X", *budget.SD)
		}
		key := fmt.Sprintf("%d/%s", budget.SST, sdKey)
		if _, duplicate := seenSlices[key]; duplicate {
			problems = append(problems, fmt.Errorf("RRMPolicyRatio budget[%d] duplicates S-NSSAI %s", i, key))
		}
		seenSlices[key] = struct{}{}
		if err := validateRRMSliceLimits(budget.RRMSliceLimitsConfig); err != nil {
			problems = append(problems, fmt.Errorf("RRMPolicyRatio budget[%d]: %w", i, err))
		}
	}
	if cfg.Webservice.Enabled {
		require(strings.TrimSpace(cfg.Webservice.ListenAddr) != "", "webservice.listen_addr is required when enabled")
		require(cfg.Webservice.LogDefaultEntries > 0, "webservice.log_default_entries must be greater than zero")
		require(cfg.Webservice.LogMaxEntries >= cfg.Webservice.LogDefaultEntries,
			"webservice.log_max_entries must be at least log_default_entries")
	}
	if cfg.Webservice.LocalConfig.Enabled {
		require(cfg.Webservice.Enabled, "webservice.local_config requires the webservice")
		if err := cfg.Webservice.LocalConfig.Validate(); err != nil {
			problems = append(problems, fmt.Errorf("webservice.local_config: %w", err))
		}
	}

	missingScheduler := []struct {
		name string
		set  bool
	}{
		{"srb_max_mcs", cfg.Scheduler.SRBMaxMCS != nil},
		{"dl_initial_mcs", cfg.Scheduler.DLInitialMCS != nil},
		{"ul_initial_mcs", cfg.Scheduler.ULInitialMCS != nil},
		{"poll_frames", cfg.Scheduler.PollFrames != nil},
		{"dl_max_layers", cfg.Scheduler.DLMaxLayers != nil},
		{"ul_max_layers", cfg.Scheduler.ULMaxLayers != nil},
		{"peer_min_k1_slots", cfg.Scheduler.PeerMinK1Slots != nil},
		{"ul_min_grant_bytes", cfg.Scheduler.ULMinGrantBytes != nil},
		{"ul_first_grant_bytes", cfg.Scheduler.ULFirstGrantBytes != nil},
		{"msg3_rb_start", cfg.Scheduler.Msg3RBStart != nil},
		{"msg3_rb_size", cfg.Scheduler.Msg3RBSize != nil},
		{"msg3_mcs", cfg.Scheduler.Msg3MCS != nil},
		{"msg3_max_retx", cfg.Scheduler.Msg3MaxRetx != nil},
		{"msg3_rar_tpc", cfg.Scheduler.Msg3RARTPC != nil},
		{"msg3_retx_tpc", cfg.Scheduler.Msg3RetxTPC != nil},
		{"olla_step_down_q4", cfg.Scheduler.OLLAStepDownQ4 != nil},
		{"harq_feedback_slot_tolerance", cfg.Scheduler.HARQFeedbackSlotTolerance != nil},
		{"msg3_abandon_margin_ms", cfg.Scheduler.Msg3AbandonMarginMS != nil},
		{"ue_idle_reap_frames", cfg.Scheduler.UEIdleReapFrames != nil},
		{"srs_rank_threshold_db", cfg.Scheduler.SRSRankThresholdDB != nil},
		{"snr_cqi_floor_db", cfg.Scheduler.SNRCQIFloorDB != nil},
		{"snr_cqi_slope_num", cfg.Scheduler.SNRCQISlopeNum != nil},
		{"snr_cqi_slope_den", cfg.Scheduler.SNRCQISlopeDen != nil},
		{"ul_snr_mcs_backoff", cfg.Scheduler.ULSNRMCSBackoff != nil},
		{"ul_crc_promote_min_ok", cfg.Scheduler.ULCRCPromoteMinOK != nil},
		{"ul_crc_promote_max_fail_pct", cfg.Scheduler.ULCRCPromoteMaxFailPct != nil},
		{"ul_crc_promote_mcs", cfg.Scheduler.ULCRCPromoteMCS != nil},
		{"pusch_target_snr_db", cfg.Scheduler.PUSCHTargetSNRDB != nil},
		{"pusch_tpc_interval_slots", cfg.Scheduler.PUSCHTPCIntervalSlots != nil},
		{"pusch_tpc_min_ph_level", cfg.Scheduler.PUSCHTPCMinPHLevel != nil},
		{"pucch_target_snr_db", cfg.Scheduler.PUCCHTargetSNRDB != nil},
		{"pucch_tpc_interval_slots", cfg.Scheduler.PUCCHTPCIntervalSlots != nil},
		{"cqi_max_age_slots", cfg.Scheduler.CQIMaxAgeSlots != nil},
		{"cell_pf_ewma_alpha_q16", cfg.Scheduler.CellPFEWMAAlphaQ16 != nil},
		{"cell_pf_beta_q8", cfg.Scheduler.CellPFBetaQ8 != nil},
		{"sched_candidates_per_slot", cfg.Scheduler.SchedCandidatesPerSlot != nil},
		{"mu_chan_corr_max_q8", cfg.Scheduler.MUChanCorrMaxQ8 != nil},
		{"cell_pf_rate_probe_prb_divisor", cfg.Scheduler.CellPFRateProbePRBDivisor != nil},
		{"qos_priority_weight_step", cfg.Scheduler.QoSPriorityWeightStep != nil},
		{"qos_pdb_urgency_divisor", cfg.Scheduler.QoSPDBUrgencyDivisor != nil},
		{"qos_gbr_deficit_multiplier", cfg.Scheduler.QoSGBRDeficitMultiplier != nil},
		{"ta_command_min_interval_frames", cfg.Scheduler.TACommandMinIntervalFrames != nil},
		{"ta_keepalive_margin_frames", cfg.Scheduler.TAKeepaliveMarginFrames != nil},
		{"qos_urgency_base", cfg.Scheduler.QoSUrgencyBase != nil},
		{"dl_retx_priority_bonus", cfg.Scheduler.DLRetxPriorityBonus != nil},
		{"ul_sr_priority_bonus", cfg.Scheduler.ULSRPriorityBonus != nil},
		{"ul_retx_priority_bonus", cfg.Scheduler.ULRetxPriorityBonus != nil},
		{"cqi_mcs_offset", cfg.Scheduler.CQIMCSOffset != nil},
	}
	for _, field := range missingScheduler {
		require(field.set, "scheduler.%s is required", field.name)
	}
	if err := cfg.SchedulerRadio.Validate(); err != nil {
		problems = append(problems, fmt.Errorf("scheduler_radio: %w", err))
	}
	const schedulerPriorityBonusMax = uint64(1) << 56
	if cfg.Scheduler.SRBMaxMCS != nil {
		if cfg.Scheduler.CellPFEWMAAlphaQ16 != nil {
			require(*cfg.Scheduler.CellPFEWMAAlphaQ16 >= 1,
				"scheduler.cell_pf_ewma_alpha_q16 must be in 1..65535")
		}
		if cfg.Scheduler.CellPFBetaQ8 != nil {
			require(*cfg.Scheduler.CellPFBetaQ8 >= 1,
				"scheduler.cell_pf_beta_q8 must be in 1..65535 (256 is beta = 1)")
		}
		if cfg.Scheduler.SchedCandidatesPerSlot != nil {
			require(*cfg.Scheduler.SchedCandidatesPerSlot >= 1,
				"scheduler.sched_candidates_per_slot must be in 1..255")
		}
		if cfg.Scheduler.MUChanCorrMaxQ8 != nil {
			require(*cfg.Scheduler.MUChanCorrMaxQ8 >= 1 && *cfg.Scheduler.MUChanCorrMaxQ8 <= 256,
				"scheduler.mu_chan_corr_max_q8 must be in 1..256")
		}
		if cfg.Scheduler.CellPFRateProbePRBDivisor != nil {
			require(*cfg.Scheduler.CellPFRateProbePRBDivisor >= 1,
				"scheduler.cell_pf_rate_probe_prb_divisor must be in 1..255")
		}
		if cfg.Scheduler.QoSPriorityWeightStep != nil {
			require(*cfg.Scheduler.QoSPriorityWeightStep >= 1 && *cfg.Scheduler.QoSPriorityWeightStep <= 64,
				"scheduler.qos_priority_weight_step must be in 1..64")
		}
		if cfg.Scheduler.QoSPDBUrgencyDivisor != nil {
			require(*cfg.Scheduler.QoSPDBUrgencyDivisor >= 1,
				"scheduler.qos_pdb_urgency_divisor must be in 1..255")
		}
		if cfg.Scheduler.QoSGBRDeficitMultiplier != nil {
			require(*cfg.Scheduler.QoSGBRDeficitMultiplier >= 1 && *cfg.Scheduler.QoSGBRDeficitMultiplier <= 64,
				"scheduler.qos_gbr_deficit_multiplier must be in 1..64")
		}
		if cfg.Scheduler.TACommandMinIntervalFrames != nil {
			require(*cfg.Scheduler.TACommandMinIntervalFrames >= 1,
				"scheduler.ta_command_min_interval_frames must be in 1..65535")
		}
		if cfg.Scheduler.TAKeepaliveMarginFrames != nil {
			require(*cfg.Scheduler.TAKeepaliveMarginFrames >= 1,
				"scheduler.ta_keepalive_margin_frames must be in 1..65535")
		}
		require(*cfg.Scheduler.SRBMaxMCS > 0 && *cfg.Scheduler.SRBMaxMCS <= 28,
			"scheduler.srb_max_mcs must select TS 38.214 MCS table-1 index 1..28")
	}
	if cfg.Scheduler.ULInitialMCS != nil {
		require(*cfg.Scheduler.ULInitialMCS <= 28,
			"scheduler.ul_initial_mcs must be in 0..28")
	}
	if cfg.Scheduler.DLInitialMCS != nil {
		require(*cfg.Scheduler.DLInitialMCS <= 28,
			"scheduler.dl_initial_mcs must be in 0..28")
	}
	if cfg.Scheduler.QoSUrgencyBase != nil {
		require(*cfg.Scheduler.QoSUrgencyBase > 0,
			"scheduler.qos_urgency_base must be in 1..65535")
	}
	for _, bonus := range []struct {
		name  string
		value *uint64
	}{
		{"dl_retx_priority_bonus", cfg.Scheduler.DLRetxPriorityBonus},
		{"ul_sr_priority_bonus", cfg.Scheduler.ULSRPriorityBonus},
		{"ul_retx_priority_bonus", cfg.Scheduler.ULRetxPriorityBonus},
	} {
		if bonus.value != nil {
			require(*bonus.value > 0 && *bonus.value <= schedulerPriorityBonusMax,
				"scheduler.%s must be in 1..2^56", bonus.name)
		}
	}
	if cfg.Scheduler.ULRetxPriorityBonus != nil && cfg.Scheduler.ULSRPriorityBonus != nil {
		require(*cfg.Scheduler.ULRetxPriorityBonus > *cfg.Scheduler.ULSRPriorityBonus,
			"scheduler.ul_retx_priority_bonus must exceed ul_sr_priority_bonus")
	}
	if cfg.Scheduler.PollFrames != nil {
		require(*cfg.Scheduler.PollFrames > 0,
			"scheduler.poll_frames must be in 1..255")
	}
	if cfg.Scheduler.DLMaxLayers != nil {
		require(*cfg.Scheduler.DLMaxLayers > 0,
			"scheduler.dl_max_layers must be in 1..255")
	}
	if cfg.Scheduler.ULMaxLayers != nil {
		require(*cfg.Scheduler.ULMaxLayers > 0,
			"scheduler.ul_max_layers must be in 1..255")
	}
	if cfg.Scheduler.ULMinGrantBytes != nil {
		require(*cfg.Scheduler.ULMinGrantBytes > 0,
			"scheduler.ul_min_grant_bytes must be in 1..65535")
	}
	if cfg.Scheduler.ULFirstGrantBytes != nil {
		require(*cfg.Scheduler.ULFirstGrantBytes > 0,
			"scheduler.ul_first_grant_bytes must be in 1..65535")
	}
	if cfg.Scheduler.Msg3MaxRetx != nil {
		require(*cfg.Scheduler.Msg3MaxRetx > 0 && *cfg.Scheduler.Msg3MaxRetx <= 127,
			"scheduler.msg3_max_retx must be in 1..127")
	}
	if cfg.Scheduler.Msg3RARTPC != nil {
		require(*cfg.Scheduler.Msg3RARTPC <= 7,
			"scheduler.msg3_rar_tpc must fit the 3-bit RAR field (0..7)")
	}
	if cfg.Scheduler.Msg3RetxTPC != nil {
		require(*cfg.Scheduler.Msg3RetxTPC <= 3,
			"scheduler.msg3_retx_tpc must fit the 2-bit DCI field (0..3)")
	}
	if cfg.Scheduler.OLLAStepDownQ4 != nil {
		require(*cfg.Scheduler.OLLAStepDownQ4 > 0 && *cfg.Scheduler.OLLAStepDownQ4 <= 64,
			"scheduler.olla_step_down_q4 must be in 1..64")
	}
	if cfg.Scheduler.HARQFeedbackSlotTolerance != nil {
		require(*cfg.Scheduler.HARQFeedbackSlotTolerance <= 8,
			"scheduler.harq_feedback_slot_tolerance must be in 0..8")
	}
	if cfg.Scheduler.Msg3AbandonMarginMS != nil {
		require(*cfg.Scheduler.Msg3AbandonMarginMS > 0 && *cfg.Scheduler.Msg3AbandonMarginMS <= 60_000,
			"scheduler.msg3_abandon_margin_ms must be in 1..60000")
	}
	if cfg.Scheduler.UEIdleReapFrames != nil {
		require(*cfg.Scheduler.UEIdleReapFrames > 0,
			"scheduler.ue_idle_reap_frames must be in 1..65535")
	}
	if cfg.Scheduler.SRSRankThresholdDB != nil {
		require(*cfg.Scheduler.SRSRankThresholdDB <= 60,
			"scheduler.srs_rank_threshold_db must be in 0..60")
	}
	if cfg.Scheduler.PUSCHTPCMinPHLevel != nil {
		require(*cfg.Scheduler.PUSCHTPCMinPHLevel <= 63,
			"scheduler.pusch_tpc_min_ph_level must be in 0..63 (TS 38.321 Table 6.1.3.8-1)")
	}
	if cfg.Scheduler.SNRCQIFloorDB != nil {
		require(*cfg.Scheduler.SNRCQIFloorDB >= -64 && *cfg.Scheduler.SNRCQIFloorDB <= 63,
			"scheduler.snr_cqi_floor_db must be in -64..63")
	}
	for _, ratio := range []struct {
		name  string
		value *uint8
	}{
		{"snr_cqi_slope_num", cfg.Scheduler.SNRCQISlopeNum},
		{"snr_cqi_slope_den", cfg.Scheduler.SNRCQISlopeDen},
	} {
		if ratio.value != nil {
			require(*ratio.value > 0 && *ratio.value <= 64,
				"scheduler.%s must be in 1..64", ratio.name)
		}
	}
	if cfg.Scheduler.ULSNRMCSBackoff != nil {
		require(*cfg.Scheduler.ULSNRMCSBackoff <= 28,
			"scheduler.ul_snr_mcs_backoff must be in 0..28")
	}
	if cfg.Scheduler.ULCRCPromoteMinOK != nil {
		require(*cfg.Scheduler.ULCRCPromoteMinOK > 0,
			"scheduler.ul_crc_promote_min_ok must be in 1..255")
	}
	if cfg.Scheduler.ULCRCPromoteMaxFailPct != nil {
		require(*cfg.Scheduler.ULCRCPromoteMaxFailPct > 0 && *cfg.Scheduler.ULCRCPromoteMaxFailPct < 100,
			"scheduler.ul_crc_promote_max_fail_pct must be in 1..99")
	}
	if cfg.Scheduler.ULCRCPromoteMCS != nil {
		require(*cfg.Scheduler.ULCRCPromoteMCS <= 28,
			"scheduler.ul_crc_promote_mcs must be in 0..28")
	}
	if cfg.Scheduler.Msg3RBSize != nil {
		require(*cfg.Scheduler.Msg3RBSize > 0,
			"scheduler.msg3_rb_size must be greater than zero")
	}
	// The RAR UL grant's 4-bit MCS field: TS 38.213 8.2, "The UE determines
	// the MCS of the PUSCH transmission from the first sixteen indexes of
	// the applicable MCS index table for PUSCH" (the C policy refuses the
	// rest too, GNB_MSG3_MCS_INDEXES).
	if cfg.Scheduler.Msg3MCS != nil {
		require(*cfg.Scheduler.Msg3MCS <= 15,
			"scheduler.msg3_mcs must be one of the first sixteen MCS indexes, 0..15 (TS 38.213 8.2)")
	}
	if cfg.Scheduler.Msg3RBStart != nil && cfg.Scheduler.Msg3RBSize != nil &&
		cfg.Radio.ULGridSize != nil {
		end := uint32(*cfg.Scheduler.Msg3RBStart) + uint32(*cfg.Scheduler.Msg3RBSize)
		require(end <= uint32(*cfg.Radio.ULGridSize),
			"scheduler Msg3 PRBs [%d,%d) exceed radio.ul_grid_size %d",
			*cfg.Scheduler.Msg3RBStart, end, *cfg.Radio.ULGridSize)
	}

	// Antenna capability, scheduler behavior, and UE-dedicated signalling are
	// one deployed fact. Reject split-brain 2x2 profiles before either side runs.
	if cfg.Radio.NumTxAnt != nil && cfg.Scheduler.DLMaxLayers != nil {
		require(*cfg.Scheduler.DLMaxLayers <= *cfg.Radio.NumTxAnt,
			"scheduler.dl_max_layers must not exceed radio.num_tx_ant")
	}
	if cfg.Radio.NumRxAnt != nil && cfg.Scheduler.ULMaxLayers != nil {
		require(*cfg.Scheduler.ULMaxLayers <= *cfg.Radio.NumRxAnt,
			"scheduler.ul_max_layers must not exceed radio.num_rx_ant")
	}
	if cfg.RRCDedicated.DLMaxLayers != nil && cfg.Scheduler.DLMaxLayers != nil {
		require(*cfg.RRCDedicated.DLMaxLayers == int64(*cfg.Scheduler.DLMaxLayers),
			"rrc_dedicated.dl_max_layers must equal scheduler.dl_max_layers")
	}
	if cfg.RRCDedicated.PUSCHMaxRank != nil && cfg.Scheduler.ULMaxLayers != nil {
		require(*cfg.RRCDedicated.PUSCHMaxRank > 0 &&
			*cfg.RRCDedicated.PUSCHMaxRank <= int64(*cfg.Scheduler.ULMaxLayers),
			"rrc_dedicated.pusch_max_rank must be in 1..scheduler.ul_max_layers")
	}

	require(cfg.NFAPI.PhyID != 0, "nfapi.phy_id must be non-zero")
	require(cfg.NFAPI.TimingWindow != nil, "nfapi.timing_window is required")
	if !cfg.NFAPI.P7External {
		require(cfg.NFAPI.InternalPHYPendingEntries > 0,
			"nfapi.internal_phy_pending_entries must be greater than zero when p7_external is false")
	} else {
		require(cfg.NFAPI.InternalPHYPendingEntries == 0,
			"nfapi.internal_phy_pending_entries must be omitted when p7_external is true")
	}
	if cfg.NFAPI.TimingWindow != nil {
		require(*cfg.NFAPI.TimingWindow > 0,
			"nfapi.timing_window must be greater than zero")
		require(cfg.NFAPI.SlotAdvance > 0 && cfg.NFAPI.SlotAdvance < uint16(*cfg.NFAPI.TimingWindow),
			"nfapi.slot_advance must be in 1..timing_window-1")
		if cfg.SIB1.PUSCHTimeDomainAlloc != nil {
			for i, row := range *cfg.SIB1.PUSCHTimeDomainAlloc {
				require(row.K2 <= int64(*cfg.NFAPI.TimingWindow),
					"sib1.pusch_time_domain_allocations[%d].k2 must not exceed nfapi.timing_window", i)
			}
		}
	}

	switch cfg.NFAPI.PeerProfile {
	case "ue-sim":
	case "oai-pnf":
		require(cfg.NFAPI.Enabled, "nfapi.enabled must be true for peer_profile oai-pnf")
		require(cfg.NFAPI.P7External, "nfapi.p7_external must be true for peer_profile oai-pnf")
		require(cfg.NFAPI.PhyID != 0, "nfapi.phy_id must be non-zero for peer_profile oai-pnf")
		require(cfg.NFAPI.PNFPhyID != nil, "nfapi.pnf_phy_id is required for peer_profile oai-pnf")
		require(validHostPort(cfg.NFAPI.P5ListenAddr), "nfapi.p5_listen_addr must be an IP:port")
		require(cfg.NFAPI.P5MaxAssociations == 1, "nfapi.p5_max_associations must be 1 for the single-PNF manager")
		require(cfg.NFAPI.P5PPID != 0, "nfapi.p5_ppid must be explicitly configured and non-zero")
		require(validIPv4(cfg.NFAPI.P7VNFAddr), "nfapi.p7_vnf_addr must be an IPv4 address")
		require(cfg.NFAPI.P5ResponseTimeout > 0, "nfapi.p5_response_timeout must be greater than zero")
		require(cfg.NFAPI.P5StartResponseTimeout > 0, "nfapi.p5_start_response_timeout must be greater than zero")
		require(cfg.NFAPI.P7LivenessTimeout >= time.Millisecond && cfg.NFAPI.P7LivenessTimeout <= time.Minute, "nfapi.p7_liveness_timeout must be in 1ms..1m for oai-pnf")
		if _, err := cfg.DecodePNFPhyConfig(); err != nil {
			problems = append(problems, err)
		}
		require(cfg.NFAPI.TimingWindow != nil, "nfapi.timing_window is required for peer_profile oai-pnf")
		require(cfg.NFAPI.TimingInfoMode != nil, "nfapi.timing_info_mode is required for peer_profile oai-pnf")
		require(cfg.NFAPI.TimingInfoPeriod != nil, "nfapi.timing_info_period is required for peer_profile oai-pnf")
		require(cfg.NFAPI.SlotAdvance > 0, "nfapi.slot_advance must be greater than zero for peer_profile oai-pnf")
		require(cfg.NFAPI.BCHPayloadFlag != nil, "nfapi.bch_payload_flag is required for peer_profile oai-pnf")
		require(cfg.NFAPI.MIB != nil, "nfapi.mib is required for peer_profile oai-pnf")
		require(len(cfg.NFAPI.BeamIDs) > 0, "nfapi.beam_ids is required for peer_profile oai-pnf")
		require(cfg.NFAPI.RSSIMeasurement != nil, "nfapi.rssi_measurement is required for peer_profile oai-pnf")
		require(cfg.NFAPI.VendorTagF002 != nil, "nfapi.vendor_tag_f002 is required for peer_profile oai-pnf")
		require(cfg.NFAPI.VendorTagA002 != nil, "nfapi.vendor_tag_a002 is required for peer_profile oai-pnf")
		if l1 := cfg.NFAPI.LocalL1; l1 != nil {
			require(filepath.IsAbs(l1.Executable), "nfapi.local_l1.executable must be an absolute path")
			require(filepath.IsAbs(l1.ConfigFile), "nfapi.local_l1.config_file must be an absolute path")
			require(filepath.IsAbs(l1.WorkingDir), "nfapi.local_l1.working_dir must be an absolute path")
			for i, a := range l1.Args {
				require(a != "", "nfapi.local_l1.args[%d] must not be empty", i)
			}
			for k := range l1.Environment {
				require(k != "" && !strings.Contains(k, "="), "nfapi.local_l1.environment key %q must be a variable name", k)
			}
			require(l1.RestartDelay > 0, "nfapi.local_l1.restart_delay must be greater than zero")
			require(l1.RestartLimit > 0, "nfapi.local_l1.restart_limit must be greater than zero")
			require(l1.RestartInterval > 0, "nfapi.local_l1.restart_interval must be greater than zero")
			require(l1.StopTimeout > 0, "nfapi.local_l1.stop_timeout must be greater than zero")
			require(l1.LogLineMaxBytes > 0, "nfapi.local_l1.log_line_max_bytes must be greater than zero")
		}
	default:
		require(false, "nfapi.peer_profile must be ue-sim or oai-pnf")
	}
	if cfg.NFAPI.PeerProfile != "oai-pnf" {
		require(cfg.NFAPI.LocalL1 == nil, "nfapi.local_l1 is only valid for peer_profile oai-pnf")
	}
	if cfg.NFAPI.P7External {
		require(validIPv4(cfg.NFAPI.P7BindAddr), "nfapi.p7_bind_addr must be an IPv4 address when external P7 is enabled")
		require(validIPv4(cfg.NFAPI.P7PeerAddr), "nfapi.p7_peer_addr must be an IPv4 address when external P7 is enabled")
		require(cfg.NFAPI.P7PeerPort != 0, "nfapi.p7_peer_port must be non-zero when external P7 is enabled")
		require(cfg.NFAPI.P7BindPort != 0, "nfapi.p7_bind_port must be non-zero when external P7 is enabled")
	}

	if cfg.GTPU.F1UBindAddr != "" {
		require(validHostPort(cfg.GTPU.F1UBindAddr), "gtpu.f1u_bind_addr must be an IP:port")
		require(cfg.GTPU.F1UPeerPort != 0, "gtpu.f1u_peer_port must be non-zero when f1u_bind_addr is configured")
	} else {
		require(cfg.GTPU.F1UPeerPort == 0, "gtpu.f1u_peer_port requires gtpu.f1u_bind_addr")
	}
	f1 := cfg.Management.Protocols.F1
	if f1.Enable {
		if err := f1.Validate(); err != nil {
			problems = append(problems, fmt.Errorf("management.protocols.f1: %w", err))
		}
	}
	e2 := cfg.Management.Protocols.E2
	if e2.Enable {
		if err := e2.Validate(); err != nil {
			problems = append(problems, err)
		}
		if identity, err := e2.Identity(); err == nil {
			require(identity.HasDUID, "management.protocols.e2.global_e2_node_id must include gNB-DU ID")
			if f1.Enable {
				require(identity.DUID == f1.GNBDUID,
					"management.protocols.e2 gNB-DU ID must equal management.protocols.f1.gnb_du_id")
			}
		}
		parts := strings.Split(e2.GlobalE2NodeID, "/")
		if len(parts) > 0 && cfg.SIB1.MCC != nil && cfg.SIB1.MNC != nil {
			require(parts[0] == *cfg.SIB1.MCC+*cfg.SIB1.MNC,
				"management.protocols.e2 PLMN must equal sib1.mcc+sib1.mnc")
		}
	}
	o1 := cfg.Management.Protocols.O1
	if err := o1.Validate(); err != nil {
		problems = append(problems, fmt.Errorf("management.protocols.o1: %w", err))
	}
	if o1.Enable {
		require(validHostPort(o1.BindAddr), "management.protocols.o1.bind must be an IP:port when enabled")
		if o1.RESTEnable {
			require(validHostPort(o1.RESTBindAddr), "management.protocols.o1.rest_bind must be an IP:port when enabled")
		}
	}
	// The cell is built from the O1 datastore alone (o1scope.go), so the
	// NETCONF server and its persisted store are not optional.
	require(o1.Enable, "management.protocols.o1.enable must be true: the O-DU builds its cell from the O1 datastore")
	require(strings.TrimSpace(o1.StorePath) != "",
		"management.protocols.o1.store_path is required: the O-DU builds its cell from the O1 datastore")
	e3 := cfg.Management.Protocols.E3
	require(e3.LakeULTBRingBytes > 0,
		"management.protocols.e3.lake_ul_tb_ring_bytes must be greater than zero")
	if e3.Enable {
		require(validHostPort(e3.SetupAddr), "management.protocols.e3.setup_addr must be an IP:port when enabled")
		require(validHostPort(e3.InboundAddr), "management.protocols.e3.inbound_addr must be an IP:port when enabled")
		require(validHostPort(e3.OutboundAddr), "management.protocols.e3.outbound_addr must be an IP:port when enabled")
		require(strings.TrimSpace(e3.RANIdentifier) != "" && len(e3.RANIdentifier) <= 64,
			"management.protocols.e3.ran_identifier must contain 1..64 bytes when enabled")
		require(e3.DefaultPeriodicityMs >= 1 && e3.DefaultPeriodicityMs <= 1000,
			"management.protocols.e3.default_periodicity_ms must be in 1..1000")
		require(e3.RawPDUBufferBytes > 32768,
			"management.protocols.e3.raw_pdu_buffer_bytes must exceed 32768")
		if err := e3.Acceleration.Validate(); err != nil {
			problems = append(problems, fmt.Errorf("management.protocols.e3.acceleration: %w", err))
		}
		require(e3.BroadcastWriteTimeout > 0,
			"management.protocols.e3.broadcast_write_timeout must be greater than zero")
	}

	return errors.Join(problems...)
}

func validateRRMSliceLimits(l RRMSliceLimitsConfig) error {
	limits := []struct {
		name  string
		limit RRMSliceLimitConfig
	}{
		{"max_ues", l.MaxUEs},
		{"drb_budget", l.DRBBudget},
		{"prb_ceiling", l.PRBCeiling},
	}
	for _, item := range limits {
		switch strings.ToLower(strings.TrimSpace(item.limit.Mode)) {
		case "limited":
			if item.limit.Value <= 0 {
				return fmt.Errorf("%s.value must be greater than zero for limited mode", item.name)
			}
		case "unlimited":
			if item.limit.Value != 0 {
				return fmt.Errorf("%s.value must be omitted/zero for unlimited mode", item.name)
			}
		default:
			return fmt.Errorf("%s.mode must be explicitly limited or unlimited", item.name)
		}
	}
	return nil
}

// DecodePNFPhyConfig decodes the deployment-owned OAI PNF_CONFIG.request
// PHY/RF mapping. Whitespace is ignored to permit readable YAML block scalars.
func (cfg Config) DecodePNFPhyConfig() ([]byte, error) {
	raw := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, cfg.NFAPI.PNFPhyConfig)
	raw = strings.TrimPrefix(raw, "0x")
	if raw == "" {
		return nil, fmt.Errorf("nfapi.pnf_phy_config is required for peer_profile oai-pnf")
	}
	b, err := hex.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("nfapi.pnf_phy_config: %w", err)
	}
	return b, nil
}

func powerOfTwo(v uint32) bool { return v != 0 && v&(v-1) == 0 }

func validIPv4(value string) bool {
	ip := net.ParseIP(strings.TrimSpace(value))
	return ip != nil && ip.To4() != nil
}

func validHostPort(value string) bool {
	host, port, err := net.SplitHostPort(strings.TrimSpace(value))
	if err != nil || net.ParseIP(host) == nil {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n != 0
}
