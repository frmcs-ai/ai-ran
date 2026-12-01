/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_plan_datapath.c - the O-DU user plane end to end through its
 * public API on the internal PHY: the CP bridge's commands reach the
 * scheduler core in order, a downlink SDU becomes a DL_TTI + TX_Data
 * pair the internal PHY turns into an RX_Data.indication, and the same
 * block injected as an uplink TB reassembles to the SDU.
 */
#include "up_api.h"
#include "../cell_fixture.h"
#include "events.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_qos.h"
#include "nfapi/nfapi_p7.h"
#include "common/gnb_log.h"
#include "oai_sched.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static int fails;
#define CHECK(c) do { if (!(c)) { fprintf(stderr, "  FAIL: %s (%d)\n", #c, __LINE__); fails++; } } while (0)

static void policy(void)
{
    qos_srb_defaults(1u, 0xffffffffu, 1000u);
    struct gnb_sched_policy pol = {
        .srb_max_mcs = 9u, .poll_frames = 4u, .max_ues_per_slot_dl = 4u, .max_ues_per_slot_ul = 4u, .max_active_ues = GNB_MAX_UES,
        .dl_max_layers = 1u, .ul_max_layers = 1u, .peer_min_k1_slots = 3u, .target_bler_pct = 10u,
        .ul_min_grant_bytes = 8u, .ul_first_grant_bytes = 100u, .msg3_rb_start = 0u, .msg3_rb_size = 8u,
        .msg3_mcs = 1u, .harq_max_retx = 3u, .msg3_max_retx = 3u, .msg3_rar_tpc = 3u, .msg3_retx_tpc = 1u,
        .olla_step_down_q4 = 8u, .harq_feedback_slot_tolerance = 1u, .msg3_abandon_margin_ms = 32u,
        .ue_idle_reap_frames = 800u, .srs_rank_threshold_db = 10u,
        .snr_cqi_floor_db = -6, .snr_cqi_slope_num = 10u, .snr_cqi_slope_den = 19u, .ul_snr_mcs_backoff = 2u,
        .ul_crc_promote_min_ok = 9u, .ul_crc_promote_max_fail_pct = 10u, .ul_crc_promote_mcs = 4u,
        
        .cell_pf_ewma_alpha_q16 = 66u, .cell_pf_beta_q8 = 256u, .cell_pf_rate_probe_prb_divisor = 4u,
        .sched_candidates_per_slot = 16u, .mu_chan_corr_max_q8 = 179u,
        .qos_priority_weight_step = 1u, .qos_pdb_urgency_divisor = 4u, .qos_gbr_deficit_multiplier = 2u,
        .ta_command_min_interval_frames = 20u, .ta_keepalive_margin_frames = 10u, .ul_initial_mcs = 0u,
        .qos_urgency_base = 16u, .dl_retx_priority_bonus = 1ull << 40, .ul_sr_priority_bonus = 1ull << 40,
        .ul_retx_priority_bonus = 1ull << 48,
        .sched_policy = GNB_SCHED_POLICY_QOS, .max_pucchs_per_slot = 128u,   /* the plan's PUCCH table at 64 UEs */
    };
    gnb_sched_policy_set(&pol);
}

static uint64_t now_ms(void)
{
    struct timespec ts; clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000u + (uint64_t)ts.tv_nsec / 1000000u;
}

int main(void)
{
    printf("test_plan_datapath:\n");
    gnb_log_set_format("text");
    gnb_log_configure("warn,sched=info,mac=info");
    struct gnb_cell_params cell;
    gnb_up_config_t up = test_loopback_up_config();
    CHECK(gnb_up_init(&up) == 0);
    CHECK(test_reference_cell(&cell) == 0);
    CHECK(gnb_up_cell_config(cell.phys_cell_id, &cell, sizeof(cell)) == 0);
    policy();
    struct gnb_radio_cfg radio = test_reference_radio_config();
    gnb_radio_cfg_set(&radio);
    CHECK(gnb_radio_cfg_ready());
    CHECK(gnb_up_launch_workers() == 0);

    const uint32_t ue = 61u; const uint16_t rnti = 61u; const uint8_t drb = 1u, lcid = 4u;
    CHECK(gnb_up_ue_context_setup(ue, NULL, 0u) == 0);
    CHECK(gnb_up_mac_establish(ue, rnti) == 0);
    CHECK(gnb_up_rlc_establish(ue, lcid, 1u, 12u, 35u, 0u, 0u, 0u, 0u, 0u) == 0);
    CHECK(gnb_up_lch_qos(ue, rnti, lcid, 3u, 8u, 64u, 100u, 9u, 0u, 0u, 0u, 0u) == 0);
    const uint8_t sdu[] = "uplink round-trip payload - DL/UL inverse check";
    CHECK(gnb_up_dl_sdu(ue, drb, lcid, sdu, sizeof(sdu)) == 0);

    /* The SDU rides one transport block, or several when the slot it
     * meets has little room (a segment per block, TS 38.322 5.2.2.1): every
     * block the PHY side receives goes back up until the SDU is whole. */
    unsigned n_tb = 0; int got_ul = 0;
    struct ev_ul_sdu_hdr ul; static uint8_t ul_sdu[GNB_RING_SLOT_CAPACITY_BYTES];
    static uint8_t buf[GNB_RING_SLOT_CAPACITY_BYTES];
    const uint64_t t_end = now_ms() + 8000u;
    while (!got_ul && now_ms() < t_end) {
        uint32_t len = 0;
        if (gnb_up_event_drain(buf, sizeof(buf), &len) != 0) { struct timespec ts = { 0, 500000L }; nanosleep(&ts, NULL); continue; }
        if (len < 4u) continue;
        uint32_t ev; memcpy(&ev, buf, 4u);
        if (ev == EV_NFAPI_RX) {
            const struct ev_nfapi_rx_hdr *h = (const struct ev_nfapi_rx_hdr *)buf;
            if (len < sizeof(*h) + h->body_len || h->body_len < NFAPI_HDR_LEN) continue;
            const uint8_t *frame = buf + sizeof(*h);
            struct nfapi_hdr nh;
            if (nfapi_hdr_decode(frame, h->body_len, &nh) != 0 || nh.msg_id != NFAPI_MSG_RX_DATA_IND) continue;
            struct nfapi_rx_data_ind ind;
            if (nfapi_rx_data_ind_decode(frame + NFAPI_HDR_LEN, h->body_len - NFAPI_HDR_LEN, &ind) != 0 || ind.n_pdus < 1u) continue;
            n_tb++;
            CHECK(gnb_up_inject_ul_tb(ue, drb, ind.pdus[0].data, ind.pdus[0].pdu_length) == 0);
        } else if (ev == EV_UL_SDU) {
            if (len < sizeof(ul)) continue;
            memcpy(&ul, buf, sizeof(ul));
            if (len < sizeof(ul) + ul.sdu_len) continue;
            memcpy(ul_sdu, buf + sizeof(ul), ul.sdu_len);
            got_ul = 1;
        }
    }
    fprintf(stderr, "  transport blocks carried the SDU: %u\n", n_tb);
    CHECK(n_tb >= 1u);
    CHECK(got_ul);
    if (got_ul) {
        CHECK(ul.ue_id == ue && ul.drb_id == drb && ul.lcid == lcid);
        CHECK(ul.sdu_len == sizeof(sdu));
        CHECK(memcmp(ul_sdu, sdu, sizeof(sdu)) == 0);
    }
    uint64_t dp[GNB_UP_DP_STATS_FIELDS];
    CHECK(gnb_up_stats_dp(dp) == 0);
    fprintf(stderr, "  sched_drops=%llu dl_tbs=%llu tx_ring_drops=%llu\n",
            (unsigned long long)dp[DP_SCHED_DROPS], (unsigned long long)dp[DP_DL_SRB_TX], (unsigned long long)dp[DP_TX_RING_DROPS]);
    gnb_up_shutdown();
    if (fails) { printf("FAILED (%d)\n", fails); return 1; }
    printf("OK\n");
    return 0;
}
