// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package sib

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// oracleRRCDedicated is the configuration the byte oracle below is an
// oracle FOR, written out in the form a deployment ships it.
//
// It used to say DefaultRRCSetupConfig(), which made the oracle circular
// in the way that matters: the pinned bytes were whatever the built-in
// happened to encode, so a value moving in the builder moved the oracle
// with it and the test still passed. Nothing in this file now depends on
// a value living in Go -- every value is the configuration, stated
// here, and the bytes are what the rig validated them producing.
const oracleRRCDedicatedYAML = `
rrc_dedicated:
    transaction_id: 1
    scheduling_request_id: 0
    first_active_dl_bwp_id: 0
    first_active_ul_bwp_id: 0
    tag_id: 0
    coreset1_id: 1
    pucch_pathloss_reference_rs_id: 0
    pucch_p0_id: 1
    pusch_pathloss_reference_rs_id: 0
    spatial_relation_ssb_index: 0
    lcp_logical_channel_group: 0
    sr_prb: 8
    sr_symbol: 13
    sr_nrof_symbols: 1
    sr_format: 0
    csi_format: 2
    csi_add_dmrs: 0
    csi_pi2bpsk: 0
    csi_occ_length: 0
    csi_occ_index: 0
    sfi_rnti: 0
    sfi_period_slots: 0
    sfi_offset_slots: 0
    sfi_dci_payload_bits: 0
    sfi_combination_index: 0
    sr_offset_slots: 7
    sr_period_slots: 40
    csi_prb: 0
    csi_resources: 2
    csi_prb_stride: 4
    csi_nrof_symbols: 1
    csi_max_code_rate: 1
    csi_report_period_slots: 40
    csi_report_offset_slots: 19
    dl_max_layers: 2
    csi_rs_nrof_resources: 1
    nrof_sr_configs: 1
    harq_ack_bits: 1
    srs_sequence_id: 40
    srs_c_srs: 25
    srs_nrof_ports: 1
    srs_group_or_sequence_hopping: 0
    srs_usage: 1
    srs_aperiodic_trigger: 1
    srs_slot_offset: 6
    srs_p0: -80
    coreset1_freq_domain: 35183835217920
    coreset1_duration: 1
    pdcch_dci_formats: 1
    precoder_granularity: 0
    dedicated_searchspace_al4_candidates: 6
    dedicated_ss5_al2_candidates: 2
    dedicated_ss5_al4_candidates: 0
    dedicated_searchspace_monitoring_symbols: 8192
    dedicated_searchspace_monitoring_slot_periodicity: 0
    dedicated_searchspace_monitoring_slot_offset: 0
    rlc_t_poll_retransmit: 7
    rlc_poll_pdu: 3
    rlc_poll_byte: 43
    rlc_max_retx_threshold: 7
    rlc_t_reassembly: 8
    rlc_t_status_prohibit: 7
    rlc_sn_field_length: 0
    lcp_priority: 1
    lcp_prioritised_bit_rate: 15
    lcp_bucket_size_duration: 8
    sr_trans_max: 4
    periodic_bsr_timer: 1
    retx_bsr_timer: 3
    phr_periodic_timer: 3
    phr_prohibit_timer: 2
    phr_tx_power_factor_change: 1
    phr_mode_other_cg: 0
    pdsch_harq_ack_codebook: 1
    pdsch_resource_allocation: 1
    pdsch_bundle_size: 1
    rbg_size: 0
    pusch_rbg_size: 0
    pdsch_nrof_harq_processes: 5
    pdsch_dmrs_additional_position: 1
    pdsch_dmrs_type: 1
    pdsch_dmrs_max_length: 1
    dci_harq_process_bits: 4
    pucch_closed_loop_index: 0
    pucch_delta_f_format0: 0
    pucch_delta_f_format2: 0
    pucch_p0_value: 0
    pusch_resource_allocation: 1
    pusch_codebook_subset: 2
    pusch_max_rank: 1
    pusch_tx_config: 0
    uci_on_pusch_scaling: 3
    beta_offset_ack_index1: 11
    beta_offset_ack_index2: 11
    beta_offset_ack_index3: 11
    beta_offset_csi_part1_index1: 13
    beta_offset_csi_part1_index2: 13
    beta_offset_csi_part2_index1: 13
    beta_offset_csi_part2_index2: 13
    power_control_alpha: 7
    pucch_p0: 0
    csi_rs_nrof_ports: 1
    csi_codebook_mode: 1
    csi_codebook_n1: 1
    csi_codebook_n2: 1
    csi_rs_cdm_type: 1
    csi_rs_power_control_offset: 0
    csi_rs_power_control_offset_ss: 1
    csi_rs_starting_rb: 0
    csi_rs_nrof_rbs: 64
    csi_rs_symbol: 8
    csi_rs_period_slots: 40
    csi_rs_offset_slots: 5
    csi_rs_scrambling_id: 0
    csi_rs_freq_domain_row: 0
    csi_rs_freq_domain_bitmap: 1
    csi_rs_density: 2
    csi_report_resource_type: 2
    csi_time_restriction_channel: 0
    csi_time_restriction_interference: 0
    csi_subband_size: 0
    csi_cqi_format_indicator: 0
`

// rrcDedicatedRoot is the one-key document the block sits in, so the
// text above is parsed exactly as the gNB's own configuration file
// parses it rather than through a shape only the tests understand.
type rrcDedicatedRoot struct {
	RRCDedicated config.RRCDedicatedConfig `yaml:"rrc_dedicated"`
}

func parseRRCDedicated(t *testing.T, text string) config.RRCDedicatedConfig {
	t.Helper()
	var root rrcDedicatedRoot
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		t.Fatalf("parse rrc_dedicated: %v", err)
	}
	return root.RRCDedicated
}

// oracleRRCSetupConfig is the dedicated configuration under test, built
// the way the gNB builds it: parse the file, then RRCSetupConfigFrom.
func oracleRRCSetupConfig(t *testing.T) RRCSetupConfig {
	t.Helper()
	cfg, err := RRCSetupConfigFrom(parseRRCDedicated(t, oracleRRCDedicatedYAML))
	if err != nil {
		t.Fatalf("RRCSetupConfigFrom: %v", err)
	}
	if cfg, err = cfg.WithDLDataToULACKList([]int64{6, 7, 8, 9, 10, 11, 12, 13}); err != nil { // the dl-DataToUL-ACK of the captured Msg4 the pinned bytes come from
		t.Fatal(err)
	}
	return cfg
}

// refRRCSetup pins the RRCSetup this DU builds from configuration, so a
// codec or config change that silently alters the radio configuration the
// UE applies fails here rather than on the air.
//
// Provenance: originally the captured Msg4 the rfsim UE entered
// RRC_CONNECTED on. Regenerated 2026-08-22 when the CSI chain was
// completed - the setup now carries an NZP-CSI-RS resource and a
// periodic cri-RI-PMI-CQI report config (buildSetupCSIMeas), without
// which the UE reports no CQI and DL link adaptation has no input. The
// new bytes are validated three ways: our own decoder
// (TestRRCSetupCSIConfigRoundTrip), an independent ASN.1 decoder
// (pycrate) and OAI's own asn1c grammar - all reading the same
// pucch-CSI-ResourceList and CSI-RS resource - and live, where the UE
// applies them and reports measuring this cell's CSI-RS. Regenerated
// again the same day when the CSI-RS occasion moved off slot 3
// (rrc_dedicated.csi_rs_offset_slots, projected to the scheduler): slot 3 is
// the DL SRB slot, and the PNF holds ONE DL_TTI.request per slot, so
// whichever of the two was written last destroyed the other.
//
// Regenerated 2026-08-25 for the per-UE scheduling-request occasion.
// Every UE used to be told the same periodicityAndOffset (sl10, offset
// 7), so every connected UE's SR reception landed in one slot; at seven
// UEs that slot reached eight PDUs and the whole UL_TTI was lost,
// taking any Msg3 riding it and capping the cell. The setup now carries
// sl40 with an offset the SCHEDULER chose for this C-RNTI
// (gnb_pucch_sr_offset), which is what TS 38.331 makes
// SchedulingRequestResourceConfig dedicated configuration for. Only the
// periodicityAndOffset changed; validated live, by UEs applying it and
// attaching.
// Regenerated 2026-08-26 for the PUCCH format-2 width. One byte moved,
// byte 71, the nrofPRBs field: 2 -> 3.
//
// The rig's UE refused the old value outright and aborted while applying
// the CellGroupConfig -- "MaxCodeRate 0.15 can't support 6 UCI bits and 0
// CRC bits with 2 PRBs" -- taking registration to 0. TS 38.213 9.2.5.2
// requires (O_ACK + O_SR + O_CSI) + O_CRC to fit
// M_RB * N_sc,ctrl * N_symb * Qm * r, and at 2 PRBs that is
// 2*8*1*2*0.15 = 4.8 against the 6 bits the UE logged
// ("configure pucch, O_ACK 1, O_SR 1, O_CSI 4"). Three PRBs give 7.2.
//
// The width is no longer written anywhere -- RRCSetupConfigFrom derives
// it from the payload through pucchFormat2MinPRBs, so this oracle pins a
// computed value rather than a chosen one.
// Regenerated 2026-08-26 again, for maxMIMO-Layers. One byte, index
// 120: 2 -> 1.
//
// The value was the literal 2 in the builder while the scheduler ran at
// dl_max_layers = 1, so the RRCSetup invited the UE to expect a second
// layer this cell would never transmit. TS 38.331 maxMIMO-Layers
// "Indicates the maximum number of MIMO layers to be used for PDSCH in
// all BWPs of this serving cell" -- which is the scheduler's own number,
// not a separate one. Both now come from scheduler.dl_max_layers, so a
// 2x2 deployment raises them together from the configuration file.
//
// Regenerated 2026-08-26, and this time the CONFIGURATION changed rather
// than the builder. Until now the pinned bytes described whatever this
// package happened to default to; they now describe the cell the vendor
// reference gNB configuration describes, which is the cell we intend to
// run. The reference is a 2x2 deployment, so dl_max_layers is 2 and the
// CSI-RS has two ports; two ports put it on the TS 38.211
// Table 7.4.1.5.3-1 row the frequencyDomainAllocation CHOICE calls
// "other", at density one with fd-CDM2. The RLC-AM profile is
// ms40/p32/t32/ms40/ms35,
// PHR is sf100/sf20/dB3, the CSI-RS covers 64 RBs and the common search
// space gets n6 candidates at aggregation level 4.
//
// The message grew by one byte and differs from byte 4 onward, so there
// is no useful "one byte moved" note this time. What is worth recording
// is what did NOT get written down: nrofPRBs. Two CSI-RS ports add the
// Rank Indicator, taking O_CSI from 4 to 5 and the payload to 7 bits.
// The 2026-08-28 AWS rig proved that zeroDot80's derived one-PRB resource
// trips the integrated OAI nr_decode_pucch2 PRB-symbol precondition.
// The explicit profile now selects TS 38.213 Table 9.2.5.2-1 zeroDot15;
// three PRBs carry 7.2 bits and are derived by pucchFormat2MinPRBs.
// Regenerated 2026-09-18: PUSCH-Config now carries uci-OnPUSCH
// (betaOffsets semiStatic with all seven indexes, scaling f1), the
// configuration the UE applies when its HARQ-ACK or CSI report rides a
// PUSCH (TS 38.213 9.2.5 / 9.3) and the indexes the scheduler's PUSCH
// PDUs carry in their puschUci part. Five bytes longer, different from
// byte 4 onward (the octet-string length of the masterCellGroup).
// The values are the ones TS 38.331 has the UE apply when an index is
// absent (ACK "value 11", CSI "value 13"), so a UE reading the
// message applies the same offsets as one never told them.
var refRRCSetup = []byte{
	0x28, 0x40, 0x04, 0x04, 0xc2, 0xe0, 0x05, 0x80, 0x08, 0x71, 0xd7, 0xe4,
	0x0e, 0x83, 0x0f, 0x80, 0x03, 0xe0, 0x10, 0x13, 0x41, 0xe6, 0x90, 0x00,
	0x20, 0x92, 0x4c, 0x0c, 0xa8, 0x00, 0x0f, 0xff, 0xf8, 0x00, 0x00, 0x00,
	0x08, 0x77, 0x10, 0x02, 0x00, 0x00, 0x30, 0x08, 0x37, 0x14, 0x42, 0x00,
	0x00, 0x80, 0x16, 0x40, 0x00, 0x04, 0x82, 0x98, 0x48, 0xd5, 0x49, 0x35,
	0x00, 0x00, 0x40, 0x08, 0x08, 0x00, 0x10, 0x01, 0xa0, 0x20, 0x02, 0x26,
	0xc9, 0x23, 0x02, 0x87, 0x01, 0xd9, 0xe2, 0x6a, 0xf3, 0x40, 0x00, 0x00,
	0xa6, 0x84, 0x00, 0x80, 0x00, 0x9a, 0x03, 0x48, 0x30, 0x0b, 0x07, 0x06,
	0x08, 0x70, 0x00, 0xc7, 0xfe, 0xb5, 0xad, 0xad, 0x6b, 0x79, 0x40, 0xe0,
	0x80, 0x01, 0x0a, 0xf7, 0xa0, 0x08, 0x08, 0x08, 0x00, 0x00, 0x32, 0x00,
	0x0a, 0x00, 0x03, 0x2a, 0x0a, 0x00, 0xc4, 0x54, 0x05, 0x00, 0x06, 0x00,
	0x30, 0x4c, 0x28, 0x00, 0x50, 0x84, 0x00, 0x71, 0x40, 0x00, 0x00, 0x00,
	0x00, 0x28, 0x80, 0x01, 0x00, 0x10, 0x28, 0xa0, 0xc9, 0x80, 0x11, 0x83,
	0x00,
}

func TestBuildRRCSetupReproducesReference(t *testing.T) {
	raw, err := BuildRRCSetup(oracleRRCSetupConfig(t))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !bytes.Equal(raw, refRRCSetup) {
		n := len(raw)
		if len(refRRCSetup) < n {
			n = len(refRRCSetup)
		}
		diff := -1
		for i := 0; i < n; i++ {
			if raw[i] != refRRCSetup[i] {
				diff = i
				break
			}
		}
		t.Fatalf("not byte-exact (len %d vs %d, first diff at byte %d)\n got: %x\nwant: %x",
			len(raw), len(refRRCSetup), diff, raw, refRRCSetup)
	}
}

// The block above must be COMPLETE. A hole would not be caught by the
// byte comparison -- RRCSetupConfigFrom refuses rather than substituting,
// so the test would fail with a build error and the reader would go
// looking for a codec bug.
func TestOracleConfigurationIsComplete(t *testing.T) {
	if miss := parseRRCDedicated(t, oracleRRCDedicatedYAML).Missing(); len(miss) > 0 {
		t.Errorf("the oracle's rrc_dedicated block leaves %d value(s) unset: %v",
			len(miss), miss)
	}
}

// The refusal is the whole mechanism: without it an absent value becomes
// a zero and the UE is told something nobody chose. A guard that cannot
// fail is decoration, so this removes one key and checks it is named.
func TestRRCSetupConfigFromRefusesAndNamesTheHole(t *testing.T) {
	c := parseRRCDedicated(t, oracleRRCDedicatedYAML)
	c.HARQACKBits = nil
	miss := c.Missing()
	if len(miss) != 1 || miss[0] != "harq_ack_bits" {
		t.Fatalf("Missing() = %v, want exactly [harq_ack_bits]", miss)
	}
	_, err := RRCSetupConfigFrom(c)
	if err == nil {
		t.Fatal("a missing value was accepted; the gNB would start and " +
			"signal a number nobody configured")
	}
	if !strings.Contains(err.Error(), "harq_ack_bits") {
		t.Errorf("the error does not name the key: %v", err)
	}
}

// The test-only generator and the separately stated byte oracle must
// describe the same reference cell. Production cannot call either one;
// it loads `rrc_dedicated:` through RRCSetupConfigFrom.
func TestReferenceDumpMatchesTheOracleConfiguration(t *testing.T) {
	dumped := parseRRCDedicated(t, dumpRRCDedicatedConfigYAML())
	if diff := configDiff(oracleRRCSetupConfigStruct(t), dumped); diff != "" {
		t.Errorf("the dumped rrc_dedicated block is not the oracle's: %s", diff)
	}
}

func oracleRRCSetupConfigStruct(t *testing.T) config.RRCDedicatedConfig {
	t.Helper()
	return parseRRCDedicated(t, oracleRRCDedicatedYAML)
}

// configDiff compares two blocks field by field through reflection, so a
// field added to the struct is compared without anyone remembering to
// add it here.
func configDiff(a, b config.RRCDedicatedConfig) string {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	tp := va.Type()
	var out []string
	for i := 0; i < tp.NumField(); i++ {
		fa, fb := va.Field(i), vb.Field(i)
		if fa.IsNil() != fb.IsNil() {
			out = append(out, fmt.Sprintf("%s: set=%v vs set=%v",
				tp.Field(i).Tag.Get("yaml"), !fa.IsNil(), !fb.IsNil()))
			continue
		}
		if fa.IsNil() {
			continue
		}
		if fa.Elem().Interface() != fb.Elem().Interface() {
			out = append(out, fmt.Sprintf("%s: %v vs %v",
				tp.Field(i).Tag.Get("yaml"), fa.Elem(), fb.Elem()))
		}
	}
	return strings.Join(out, "; ")
}
