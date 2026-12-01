// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include "sched/gnb_ue_sched.h"
#include "mac/mac_sched.h"
*/
import "C"

import "fmt"

// The scheduling policy an operator retunes, pushed into the scheduler
// the same way the radio resources are.
//
// These are the decisions a gNB makes BETWEEN UEs -- which one gets the
// slot, how hard to drive the link, how many fit in a TTI -- as opposed
// to what it tells any single UE. config.Registry classifies every one
// of them OwnerLocal: the NRM models a cell's identity, frequencies,
// bandwidths and SSB, and models nothing about scheduling, so an
// operator cannot reach them through O1.
//
// They are not signalled to a UE either, which is what separates them
// from the RACH and RLC timers: those are local too, but the UE is told
// them, so ApplyRadioConfig exists to stop the two copies disagreeing.
// Nothing can disagree with these -- they only have to be settable,
// which they were not while they lived as literals in gnb_sched_reset().
type SchedulerPolicy struct {
	SRBMaxMCS                  int64
	DLInitialMCS               int64
	ULInitialMCS               int64
	PollFrames                 int64
	MaxUEsPerSlotDL            int64
	MaxActiveUEs               int64
	MaxUEsPerSlotUL            int64
	SchedPolicy                int64
	MaxPUCCHsPerSlot           int64
	DLMaxLayers                int64
	ULMaxLayers                int64
	PeerMinK1Slots             int64
	TargetBLERPct              int64
	ULMinGrantBytes            int64
	ULFirstGrantBytes          int64
	Msg3RBStart                int64
	Msg3RBSize                 int64
	Msg3MCS                    int64
	HARQMaxRetx                int64
	Msg3MaxRetx                int64
	Msg3RARTPC                 int64
	Msg3RetxTPC                int64
	OLLAStepDownQ4             int64
	HARQFeedbackSlotTolerance  int64
	Msg3AbandonMarginMS        int64
	UEIdleReapFrames           int64
	SRSRankThresholdDB         int64
	SNRCQIFloorDB              int64
	SNRCQISlopeNum             int64
	SNRCQISlopeDen             int64
	ULSNRMCSBackoff            int64
	ULCRCPromoteMinOK          int64
	ULCRCPromoteMaxFailPct     int64
	ULCRCPromoteMCS            int64
	PUSCHTargetSNRDB           int64
	PUSCHTPCIntervalSlots      int64
	PUCCHTargetSNRDB           int64
	PUCCHTPCIntervalSlots      int64
	PUSCHTPCMinPHLevel         int64
	CQIMaxAgeSlots             int64
	CellPFEWMAAlphaQ16         int64
	CellPFBetaQ8               int64
	SchedCandidatesPerSlot     int64
	MUChanCorrMaxQ8            int64
	CellPFRateProbePRBDivisor  int64
	QoSPriorityWeightStep      int64
	QoSPDBUrgencyDivisor       int64
	QoSGBRDeficitMultiplier    int64
	TACommandMinIntervalFrames int64
	TAKeepaliveMarginFrames    int64
	QoSUrgencyBase             int64
	DLRetxPriorityBonus        int64
	ULSRPriorityBonus          int64
	ULRetxPriorityBonus        int64
	// CQIMCSOffset lives in the MAC's link adaptation rather than the
	// scheduler struct, but it is the same kind of decision and the
	// same owner, so it is set through here rather than by a second
	// path nobody would remember to call.
	CQIMCSOffset int64
}

// policyKeys maps a configuration key to the field it sets. Listing them
// once is what lets ApplySchedulerPolicy and CheckSchedulerPolicy agree
// by construction rather than by two hand-maintained switch statements.
//
// It is also the list of what a deployment MUST supply. The C scheduler
// no longer carries a default for any of these, so a key absent from
// the configuration is not "keep what was there" -- there is nothing
// there. Every key here has to be present or the push is refused whole.
var policyKeys = []struct {
	Key string
	Get func(SchedulerPolicy) int64
}{
	{"srb-max-mcs", func(p SchedulerPolicy) int64 { return p.SRBMaxMCS }},
	{"dl-initial-mcs", func(p SchedulerPolicy) int64 { return p.DLInitialMCS }},
	{"ul-initial-mcs", func(p SchedulerPolicy) int64 { return p.ULInitialMCS }},
	{"poll-frames", func(p SchedulerPolicy) int64 { return p.PollFrames }},
	{"max-ues-per-slot-dl", func(p SchedulerPolicy) int64 { return p.MaxUEsPerSlotDL }},
	{"max-active-ues", func(p SchedulerPolicy) int64 { return p.MaxActiveUEs }},
	{"max-ues-per-slot-ul", func(p SchedulerPolicy) int64 { return p.MaxUEsPerSlotUL }},
	{"sched-policy", func(p SchedulerPolicy) int64 { return p.SchedPolicy }},
	{"max-pucchs-per-slot", func(p SchedulerPolicy) int64 { return p.MaxPUCCHsPerSlot }},
	{"dl-max-layers", func(p SchedulerPolicy) int64 { return p.DLMaxLayers }},
	{"ul-max-layers", func(p SchedulerPolicy) int64 { return p.ULMaxLayers }},
	{"peer-min-k1-slots", func(p SchedulerPolicy) int64 { return p.PeerMinK1Slots }},
	{"target-bler-pct", func(p SchedulerPolicy) int64 { return p.TargetBLERPct }},
	{"ul-min-grant-bytes", func(p SchedulerPolicy) int64 { return p.ULMinGrantBytes }},
	{"ul-first-grant-bytes", func(p SchedulerPolicy) int64 { return p.ULFirstGrantBytes }},
	{"msg3-rb-start", func(p SchedulerPolicy) int64 { return p.Msg3RBStart }},
	{"msg3-rb-size", func(p SchedulerPolicy) int64 { return p.Msg3RBSize }},
	{"msg3-mcs", func(p SchedulerPolicy) int64 { return p.Msg3MCS }},
	{"harq-max-retx", func(p SchedulerPolicy) int64 { return p.HARQMaxRetx }},
	{"msg3-max-retx", func(p SchedulerPolicy) int64 { return p.Msg3MaxRetx }},
	{"msg3-rar-tpc", func(p SchedulerPolicy) int64 { return p.Msg3RARTPC }},
	{"msg3-retx-tpc", func(p SchedulerPolicy) int64 { return p.Msg3RetxTPC }},
	{"olla-step-down-q4", func(p SchedulerPolicy) int64 { return p.OLLAStepDownQ4 }},
	{"harq-feedback-slot-tolerance", func(p SchedulerPolicy) int64 { return p.HARQFeedbackSlotTolerance }},
	{"msg3-abandon-margin-ms", func(p SchedulerPolicy) int64 { return p.Msg3AbandonMarginMS }},
	{"ue-idle-reap-frames", func(p SchedulerPolicy) int64 { return p.UEIdleReapFrames }},
	{"srs-rank-threshold-db", func(p SchedulerPolicy) int64 { return p.SRSRankThresholdDB }},
	{"snr-cqi-floor-db", func(p SchedulerPolicy) int64 { return p.SNRCQIFloorDB }},
	{"snr-cqi-slope-num", func(p SchedulerPolicy) int64 { return p.SNRCQISlopeNum }},
	{"snr-cqi-slope-den", func(p SchedulerPolicy) int64 { return p.SNRCQISlopeDen }},
	{"ul-snr-mcs-backoff", func(p SchedulerPolicy) int64 { return p.ULSNRMCSBackoff }},
	{"ul-crc-promote-min-ok", func(p SchedulerPolicy) int64 { return p.ULCRCPromoteMinOK }},
	{"ul-crc-promote-max-fail-pct", func(p SchedulerPolicy) int64 { return p.ULCRCPromoteMaxFailPct }},
	{"ul-crc-promote-mcs", func(p SchedulerPolicy) int64 { return p.ULCRCPromoteMCS }},
	{"pusch-target-snr-db", func(p SchedulerPolicy) int64 { return p.PUSCHTargetSNRDB }},
	{"pusch-tpc-interval-slots", func(p SchedulerPolicy) int64 { return p.PUSCHTPCIntervalSlots }},
	{"pusch-tpc-min-ph-level", func(p SchedulerPolicy) int64 { return p.PUSCHTPCMinPHLevel }},
	{"pucch-target-snr-db", func(p SchedulerPolicy) int64 { return p.PUCCHTargetSNRDB }},
	{"pucch-tpc-interval-slots", func(p SchedulerPolicy) int64 { return p.PUCCHTPCIntervalSlots }},
	{"cqi-max-age-slots", func(p SchedulerPolicy) int64 { return p.CQIMaxAgeSlots }},
	{"cqi-mcs-offset", func(p SchedulerPolicy) int64 { return p.CQIMCSOffset }},
	{"cell-pf-ewma-alpha-q16", func(p SchedulerPolicy) int64 { return p.CellPFEWMAAlphaQ16 }},
	{"cell-pf-beta-q8", func(p SchedulerPolicy) int64 { return p.CellPFBetaQ8 }},
	{"sched-candidates-per-slot", func(p SchedulerPolicy) int64 { return p.SchedCandidatesPerSlot }},
	{"mu-chan-corr-max-q8", func(p SchedulerPolicy) int64 { return p.MUChanCorrMaxQ8 }},
	{"cell-pf-rate-probe-prb-divisor", func(p SchedulerPolicy) int64 { return p.CellPFRateProbePRBDivisor }},
	{"qos-priority-weight-step", func(p SchedulerPolicy) int64 { return p.QoSPriorityWeightStep }},
	{"qos-pdb-urgency-divisor", func(p SchedulerPolicy) int64 { return p.QoSPDBUrgencyDivisor }},
	{"qos-gbr-deficit-multiplier", func(p SchedulerPolicy) int64 { return p.QoSGBRDeficitMultiplier }},
	{"ta-command-min-interval-frames", func(p SchedulerPolicy) int64 { return p.TACommandMinIntervalFrames }},
	{"ta-keepalive-margin-frames", func(p SchedulerPolicy) int64 { return p.TAKeepaliveMarginFrames }},
	{"qos-urgency-base", func(p SchedulerPolicy) int64 { return p.QoSUrgencyBase }},
	{"dl-retx-priority-bonus", func(p SchedulerPolicy) int64 { return p.DLRetxPriorityBonus }},
	{"ul-sr-priority-bonus", func(p SchedulerPolicy) int64 { return p.ULSRPriorityBonus }},
	{"ul-retx-priority-bonus", func(p SchedulerPolicy) int64 { return p.ULRetxPriorityBonus }},
}

// SchedulerPolicyActive returns what the scheduler is using.
func SchedulerPolicyActive() SchedulerPolicy {
	var c C.struct_gnb_sched_policy
	C.gnb_sched_policy_get(&c)
	return SchedulerPolicy{
		SRBMaxMCS:                  int64(c.srb_max_mcs),
		DLInitialMCS:               int64(c.dl_initial_mcs),
		ULInitialMCS:               int64(c.ul_initial_mcs),
		PollFrames:                 int64(c.poll_frames),
		MaxUEsPerSlotDL:            int64(c.max_ues_per_slot_dl),
		MaxActiveUEs:               int64(c.max_active_ues),
		MaxUEsPerSlotUL:            int64(c.max_ues_per_slot_ul),
		SchedPolicy:                int64(c.sched_policy),
		MaxPUCCHsPerSlot:           int64(c.max_pucchs_per_slot),
		DLMaxLayers:                int64(c.dl_max_layers),
		ULMaxLayers:                int64(c.ul_max_layers),
		PeerMinK1Slots:             int64(c.peer_min_k1_slots),
		TargetBLERPct:              int64(c.target_bler_pct),
		ULMinGrantBytes:            int64(c.ul_min_grant_bytes),
		ULFirstGrantBytes:          int64(c.ul_first_grant_bytes),
		CQIMCSOffset:               int64(C.mac_mcs_cqi_offset()),
		Msg3RBStart:                int64(c.msg3_rb_start),
		Msg3RBSize:                 int64(c.msg3_rb_size),
		Msg3MCS:                    int64(c.msg3_mcs),
		HARQMaxRetx:                int64(c.harq_max_retx),
		Msg3MaxRetx:                int64(c.msg3_max_retx),
		Msg3RARTPC:                 int64(c.msg3_rar_tpc),
		Msg3RetxTPC:                int64(c.msg3_retx_tpc),
		OLLAStepDownQ4:             int64(c.olla_step_down_q4),
		HARQFeedbackSlotTolerance:  int64(c.harq_feedback_slot_tolerance),
		Msg3AbandonMarginMS:        int64(c.msg3_abandon_margin_ms),
		UEIdleReapFrames:           int64(c.ue_idle_reap_frames),
		SRSRankThresholdDB:         int64(c.srs_rank_threshold_db),
		SNRCQIFloorDB:              int64(c.snr_cqi_floor_db),
		SNRCQISlopeNum:             int64(c.snr_cqi_slope_num),
		SNRCQISlopeDen:             int64(c.snr_cqi_slope_den),
		ULSNRMCSBackoff:            int64(c.ul_snr_mcs_backoff),
		ULCRCPromoteMinOK:          int64(c.ul_crc_promote_min_ok),
		ULCRCPromoteMaxFailPct:     int64(c.ul_crc_promote_max_fail_pct),
		ULCRCPromoteMCS:            int64(c.ul_crc_promote_mcs),
		PUSCHTargetSNRDB:           int64(c.pusch_target_snr_db),
		PUSCHTPCIntervalSlots:      int64(c.pusch_tpc_interval_slots),
		PUSCHTPCMinPHLevel:         int64(c.pusch_tpc_min_ph_level),
		PUCCHTargetSNRDB:           int64(c.pucch_target_snr_db),
		PUCCHTPCIntervalSlots:      int64(c.pucch_tpc_interval_slots),
		CQIMaxAgeSlots:             int64(c.cqi_max_age_slots),
		CellPFEWMAAlphaQ16:         int64(c.cell_pf_ewma_alpha_q16),
		CellPFBetaQ8:               int64(c.cell_pf_beta_q8),
		SchedCandidatesPerSlot:     int64(c.sched_candidates_per_slot),
		MUChanCorrMaxQ8:            int64(c.mu_chan_corr_max_q8),
		CellPFRateProbePRBDivisor:  int64(c.cell_pf_rate_probe_prb_divisor),
		QoSPriorityWeightStep:      int64(c.qos_priority_weight_step),
		QoSPDBUrgencyDivisor:       int64(c.qos_pdb_urgency_divisor),
		QoSGBRDeficitMultiplier:    int64(c.qos_gbr_deficit_multiplier),
		TACommandMinIntervalFrames: int64(c.ta_command_min_interval_frames),
		TAKeepaliveMarginFrames:    int64(c.ta_keepalive_margin_frames),
		QoSUrgencyBase:             int64(c.qos_urgency_base),
		DLRetxPriorityBonus:        int64(c.dl_retx_priority_bonus),
		ULSRPriorityBonus:          int64(c.ul_sr_priority_bonus),
		ULRetxPriorityBonus:        int64(c.ul_retx_priority_bonus),
	}
}

// SchedulerPolicyReady reports whether the C scheduler has ACCEPTED a
// policy. It carries none of its own, so until this is true every field
// reads zero and gnb_sched_reset marks the cell unconfigured -- it will
// refuse to schedule rather than run at zero layers and zero UEs per
// slot.
func SchedulerPolicyReady() bool { return C.gnb_sched_policy_ready() != 0 }

// ApplySchedulerPolicy installs the policy.
//
// It used to say an absent or zero key "keeps the built-in default".
// There are no built-in defaults any more -- that fallback is what made
// a configured scheduler and an unconfigured one look identical, and it
// is how dl_max_layers ran at 1 for a whole campaign while the RRCSetup
// told the UE 2. So the push is all or nothing: every key in policyKeys
// must be present, and a map missing one installs NOTHING rather than
// installing zeros under the missing names.
//
// The policy takes effect at the next gnb_sched_reset(), so call it
// before the cell starts serving.
func ApplySchedulerPolicy(cfg map[string]int64) error {
	for _, k := range policyKeys {
		if _, ok := cfg[k.Key]; !ok {
			// Nothing is pushed. CheckSchedulerPolicy says which keys
			// were missing.
			return fmt.Errorf("scheduler policy: %s is not set; nothing was pushed", k.Key)
		}
	}
	c := C.struct_gnb_sched_policy{
		srb_max_mcs:                    C.uint8_t(cfg["srb-max-mcs"]),
		dl_initial_mcs:                 C.uint8_t(cfg["dl-initial-mcs"]),
		ul_initial_mcs:                 C.uint8_t(cfg["ul-initial-mcs"]),
		poll_frames:                    C.uint8_t(cfg["poll-frames"]),
		max_ues_per_slot_dl:            C.uint8_t(cfg["max-ues-per-slot-dl"]),
		max_active_ues:                 C.uint16_t(cfg["max-active-ues"]),
		max_ues_per_slot_ul:            C.uint8_t(cfg["max-ues-per-slot-ul"]),
		sched_policy:                   C.uint8_t(cfg["sched-policy"]),
		max_pucchs_per_slot:            C.uint8_t(cfg["max-pucchs-per-slot"]),
		dl_max_layers:                  C.uint8_t(cfg["dl-max-layers"]),
		ul_max_layers:                  C.uint8_t(cfg["ul-max-layers"]),
		peer_min_k1_slots:              C.uint8_t(cfg["peer-min-k1-slots"]),
		target_bler_pct:                C.uint8_t(cfg["target-bler-pct"]),
		ul_min_grant_bytes:             C.uint16_t(cfg["ul-min-grant-bytes"]),
		ul_first_grant_bytes:           C.uint16_t(cfg["ul-first-grant-bytes"]),
		msg3_rb_start:                  C.uint16_t(cfg["msg3-rb-start"]),
		msg3_rb_size:                   C.uint16_t(cfg["msg3-rb-size"]),
		msg3_mcs:                       C.uint8_t(cfg["msg3-mcs"]),
		harq_max_retx:                  C.uint8_t(cfg["harq-max-retx"]),
		msg3_max_retx:                  C.uint8_t(cfg["msg3-max-retx"]),
		msg3_rar_tpc:                   C.uint8_t(cfg["msg3-rar-tpc"]),
		msg3_retx_tpc:                  C.uint8_t(cfg["msg3-retx-tpc"]),
		olla_step_down_q4:              C.uint8_t(cfg["olla-step-down-q4"]),
		harq_feedback_slot_tolerance:   C.uint8_t(cfg["harq-feedback-slot-tolerance"]),
		msg3_abandon_margin_ms:         C.uint16_t(cfg["msg3-abandon-margin-ms"]),
		ue_idle_reap_frames:            C.uint16_t(cfg["ue-idle-reap-frames"]),
		srs_rank_threshold_db:          C.uint8_t(cfg["srs-rank-threshold-db"]),
		snr_cqi_floor_db:               C.int8_t(cfg["snr-cqi-floor-db"]),
		snr_cqi_slope_num:              C.uint8_t(cfg["snr-cqi-slope-num"]),
		snr_cqi_slope_den:              C.uint8_t(cfg["snr-cqi-slope-den"]),
		ul_snr_mcs_backoff:             C.uint8_t(cfg["ul-snr-mcs-backoff"]),
		ul_crc_promote_min_ok:          C.uint8_t(cfg["ul-crc-promote-min-ok"]),
		ul_crc_promote_max_fail_pct:    C.uint8_t(cfg["ul-crc-promote-max-fail-pct"]),
		ul_crc_promote_mcs:             C.uint8_t(cfg["ul-crc-promote-mcs"]),
		pusch_target_snr_db:            C.int8_t(cfg["pusch-target-snr-db"]),
		pusch_tpc_interval_slots:       C.uint16_t(cfg["pusch-tpc-interval-slots"]),
		pusch_tpc_min_ph_level:         C.uint8_t(cfg["pusch-tpc-min-ph-level"]),
		pucch_target_snr_db:            C.int8_t(cfg["pucch-target-snr-db"]),
		pucch_tpc_interval_slots:       C.uint16_t(cfg["pucch-tpc-interval-slots"]),
		cqi_max_age_slots:              C.uint16_t(cfg["cqi-max-age-slots"]),
		cell_pf_ewma_alpha_q16:         C.uint16_t(cfg["cell-pf-ewma-alpha-q16"]),
		cell_pf_beta_q8:                C.uint16_t(cfg["cell-pf-beta-q8"]),
		sched_candidates_per_slot:      C.uint8_t(cfg["sched-candidates-per-slot"]),
		mu_chan_corr_max_q8:            C.uint16_t(cfg["mu-chan-corr-max-q8"]),
		cell_pf_rate_probe_prb_divisor: C.uint8_t(cfg["cell-pf-rate-probe-prb-divisor"]),
		qos_priority_weight_step:       C.uint8_t(cfg["qos-priority-weight-step"]),
		qos_pdb_urgency_divisor:        C.uint8_t(cfg["qos-pdb-urgency-divisor"]),
		qos_gbr_deficit_multiplier:     C.uint8_t(cfg["qos-gbr-deficit-multiplier"]),
		ta_command_min_interval_frames: C.uint16_t(cfg["ta-command-min-interval-frames"]),
		ta_keepalive_margin_frames:     C.uint16_t(cfg["ta-keepalive-margin-frames"]),
		qos_urgency_base:               C.uint16_t(cfg["qos-urgency-base"]),
		dl_retx_priority_bonus:         C.uint64_t(cfg["dl-retx-priority-bonus"]),
		ul_sr_priority_bonus:           C.uint64_t(cfg["ul-sr-priority-bonus"]),
		ul_retx_priority_bonus:         C.uint64_t(cfg["ul-retx-priority-bonus"]),
	}
	if rc := C.gnb_sched_policy_set(&c); rc != 0 {
		// Refused whole: the policy in force stays, and so does the CQI
		// offset that goes with it.
		return fmt.Errorf("scheduler policy refused (rc=%d); the policy in force stays", int(rc))
	}
	// Zero is a meaningful value here -- it is the spec-matched choice,
	// "ask for exactly the efficiency the UE reported" -- so it cannot
	// also mean "unset". The C side keeps its own flag for that, and the
	// setter is only reached once the policy is accepted.
	C.mac_mcs_cqi_offset_set(C.int8_t(cfg["cqi-mcs-offset"]))
	return nil
}

// CheckSchedulerPolicy reports keys the deployment set that the
// scheduler did not take, keys it set that nothing here knows how to
// apply, and keys the scheduler needs that the deployment never named.
// All three are silent failures otherwise: a value in a file that
// reaches nothing looks exactly like a value that was applied, and a
// value nobody supplied used to look exactly like a chosen default.
func CheckSchedulerPolicy(cfg map[string]int64) []string {
	live := SchedulerPolicyActive()
	known := map[string]func(SchedulerPolicy) int64{}
	var bad []string
	for _, k := range policyKeys {
		known[k.Key] = k.Get
		if _, ok := cfg[k.Key]; !ok {
			bad = append(bad, fmt.Sprintf(
				"%s: the scheduler needs this value and the deployment "+
					"does not set it; there is no built-in default to fall "+
					"back to", k.Key))
		}
	}
	if !SchedulerPolicyReady() {
		bad = append(bad,
			"the C scheduler holds NO scheduling policy: the push was "+
				"absent, incomplete or rejected, so the cell will refuse "+
				"to schedule")
	}
	for key, want := range cfg {
		get, ok := known[key]
		if !ok {
			bad = append(bad, fmt.Sprintf(
				"%s: configured %d, but the scheduler has no such policy", key, want))
			continue
		}
		// Zero is no longer "keep the default" -- there is no default --
		// so every configured value is compared, including zero.
		if got := get(live); got != want {
			bad = append(bad, fmt.Sprintf(
				"%s: configured %d, scheduler uses %d", key, want, got))
		}
	}
	return bad
}
