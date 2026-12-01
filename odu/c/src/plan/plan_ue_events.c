/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_ue_events.c - the events that change the UE record (plan_ue.c,
 * docs/scheduler-greenfield.md §2.3): the uplink transport block and
 * what it carried, the indications of a PUSCH (CRC, SNR, TA, bytes)
 * and of a PUCCH (HARQ-ACK, SR, CSI, SNR), the beam and SRS reports,
 * and the power-control commands derived from the measurements.
 */
#include "plan_internal.h"
static uint16_t rnti_of_ue(const struct plan *p, uint32_t ue_id);
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include <string.h>
#include <errno.h>

/* ---- uplink reception ---------------------------------------------------------- */
void ue_deliver(struct plan *p, struct plan_uex *x, struct plan_lc *lc, const struct plan_rlc_rx *rx)
{
    for (uint32_t i = 0; i < rx->n_sdu && i < PLAN_RLC_RX_SDUS; i++)
        if (p->ops.deliver_ul_sdu)
            p->ops.deliver_ul_sdu(p->ops.user, x->ue_id, lc->drb_id, lc->lcid, rx->sdu[i], rx->sdu_len[i]);
}

int plan_on_ul_tb(struct plan *p, uint32_t ue_id, uint8_t drb_id, const uint8_t *tb, uint32_t len)
{
    PLAN_OWNER(p, -EPERM);
    if (!tb || len == 0u) return -EINVAL;
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) { p->st.unknown_rnti++; return -ENOENT; }
    struct plan_uex *x = plan_uex_of(p, u);
    x->last_active_abs = p->live;
    /* The MAC takes the PDU apart (plan_ops.mac); the scheduler acts on
     * what it carried. */
    static _Thread_local struct plan_mac_ul ul;
    memset(&ul, 0, sizeof(ul));
    if (PLAN_MAC(p)->ul_pdu(PLAN_MAC(p)->user, tb, len, &ul) != 0) return -EBADMSG;
    const uint64_t now_ms = plan_abs_ms(p, p->live);
    /* TS 38.321 6.1.3.1: a BSR per LCG is the UE's demand. The groups a
     * report does not name have no data: a Short BSR is sent when one group
     * has data, a Long BSR names every group with data (5.4.5); only a
     * Truncated BSR leaves groups with data unnamed (6.1.3.1), so those keep
     * what they last reported.
     * SPEC[TS 38.321 5.4.5]: "report Long BSR for all LCGs which have data available for transmission."
     * SPEC[TS 38.321 5.4.5]: "report Short BSR." */
    for (uint8_t g = 0; g < PLAN_MAC_LCGS; g++) {
        if (ul.bsr_lcg_mask & (1u << g)) gnb_ul_on_bsr(u, g, ul.bsr_bytes[g]);
        else if (ul.has_bsr && !ul.bsr_truncated) gnb_ul_on_bsr(u, g, 0u);
    }
    {
        uint32_t sdu_bytes = 0;
        for (uint32_t i = 0; i < ul.n_sdu && i < PLAN_MAC_UL_SDUS; i++) sdu_bytes += ul.sdu[i].len;
        gnb_ul_on_pdu_sdus(u, sdu_bytes, ul.bsr_lcg_mask);
    }
    /* TS 38.321 6.1.3.2: the C-RNTI MAC CE -- a connected UE's random
     * access resolves by its C-RNTI (5.1.5). */
    if (ul.has_c_rnti)
        for (unsigned k = 0; k < PLAN_MAX_RA; k++)
            if (p->ra[k].used && p->ra[k].tc_rnti == ul.c_rnti) p->ra[k].used = 0u;
    /* TS 38.321 6.1.3.8: the PH level; its dB are in TS 38.133, so the
     * scheduler compares levels (pusch_tpc_min_ph_level), not dB. */
    if (ul.has_phr) u->link.ph_level = ul.ph;
    /* TS 38.321 6.1.3.56: the UE's own estimate of its Timing Advance, in
     * slots of 15 kHz - the UE-gNB RTT with kmac (3.1). */
    if (ul.has_ta_report) {
        x->ta_report_slots = ul.ta_report; x->ta_reported = 1u; x->ta_report_abs = p->live;
        GNB_INFO_UE("ta-report", u->rnti, "Timing Advance %u slots of 15 kHz", (unsigned)ul.ta_report);
    }
    for (uint32_t i = 0; i < ul.n_sdu && i < PLAN_MAC_UL_SDUS; i++) {
        const uint8_t lcid = ul.sdu[i].lcid;
        if (lcid >= PLAN_MAX_LC) continue;
        struct plan_lc *lc = &x->lc[lcid];
        if (!lc->used) lc_init(lc, lcid, lcid <= GNB_LCID_SRB_MAX);
        if (drb_id && !lc->drb_id) lc->drb_id = drb_id;
        /* The MAC SDU is the logical channel's RLC PDU: the RLC entity takes
         * it (the binding tells data from the peer's STATUS report). The
         * scheduler acts on what it signals: SDUs for the upper layer, a
         * STATUS report owed (TS 38.322 5.3.4), and an SDU at
         * maxRetxThreshold (5.3.2: "indicate to upper layers that max
         * retransmission has been reached"), which is reported. */
        struct plan_rlc_rx rx;
        memset(&rx, 0, sizeof(rx));
        if (!x->ue_id_bound ||
            PLAN_RLC(p)->rx_pdu(PLAN_RLC(p)->user, x->ue_id, lcid, now_ms, ul.sdu[i].data, ul.sdu[i].len, &rx) != 0) {
            p->st.ul_rlc_push_fail++;
            continue;
        }
        if (rx.was_status) p->st.ul_rlc_status++;
        /* TS 38.322 5.3.2, for each SDU whose RETX_COUNT reached the
         * threshold: "indicate to upper layers that max retransmission
         * has been reached." */
        for (unsigned k = 0; k < rx.max_retx; k++) {
            p->st.rlc_max_retx++;
            GNB_WARN_UE("rlc-max-retx", u->rnti, "ue_id=%u LCID %u: maxRetxThreshold reached", x->ue_id, lcid);
            if (p->ops.rlc_failure) p->ops.rlc_failure(p->ops.user, x->ue_id, lcid);
        }
        if (rx.status_due) {
            lc->status_pending = 1u;
            GNB_DEBUG_UE("rlc-status-due", u->rnti, "ue_id=%u LCID %u: a STATUS report is due (poll or reassembly, TS 38.322 5.3.4)", x->ue_id, lcid);
        }
        ue_deliver(p, x, lc, &rx);
    }
    return 0;
}

/* The slot an uplink indication reports, against the live slot: the
 * PHY's reporting lag, remembered at its largest. */
void plan_note_indication(struct plan *p, uint16_t sfn, uint16_t slot)
{
    if (!p->aligned || sfn >= 1024u || slot >= p->spf) return;
    const uint64_t cyc = 1024ull * p->spf;
    uint64_t a = (p->live / cyc) * cyc + (uint64_t)sfn * p->spf + slot;
    if (a > p->live && a >= cyc) a -= cyc;
    if (a > p->live) return;
    const uint64_t lag = p->live - a;
    if (lag >= PLAN_RING / 2u) return;               /* not a lag: a stale or wrapped report */
    if (lag > p->ind_lag_max) p->ind_lag_max = (uint8_t)lag;
}

static void ev_crc(struct plan *p, uint16_t rnti, uint8_t harq_id, int crc_ok,
                   uint16_t sfn, uint16_t slot)
{
    PLAN_OWNER_VOID(p);
    plan_note_indication(p, sfn, slot);
    if (crc_ok) p->st.crc_ok++; else p->st.crc_fail++;
    struct plan_ra *ra = plan_ra_by_tc(p, rnti);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (ra && ra->st != PLAN_RA_MSG4_SENT && !u) {
        /* Msg3 (TS 38.321 5.1.4, 5.4.2.2): decoded, or retransmitted. */
        if (crc_ok) { p->st.msg3_ok++; return; }
        p->st.msg3_fail++;
        struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
        if (ra->m3_retx >= pol.msg3_max_retx) { plan_ra_drop(p, ra); p->st.ra_abandoned++; }
        else ra->st = PLAN_RA_MSG3_RETX;
        return;
    }
    if (!u) return;
    struct plan_uex *x = plan_uex_of(p, u);
    gnb_harq_ul_crc(u, harq_id, crc_ok);
    if (crc_ok) x->last_active_abs = p->live;
}

/* A Timing Advance Command MAC CE (TS 38.321 6.1.3.4) for the UE, queued. */
void ue_ta_command(struct plan *p, struct gnb_ue_ctx *u, uint8_t ta_cmd)
{
    uint8_t ce[8]; uint32_t ce_len = 0; uint8_t ce_lcid = 0;
    /* TAG 0: the UE has one serving cell, its SpCell, whose TAG is 0.
     * SPEC[TS 38.321 6.1.3.4]: "The TAG with the Identity 0 contains the SpCell." */
    if (PLAN_MAC(p)->ta_command(PLAN_MAC(p)->user, 0u, ta_cmd, &ce_lcid, ce, sizeof(ce), &ce_len) != 0) return;
    plan_ue_queue_ce(p, u, ce_lcid, ce, (uint8_t)ce_len);
    struct plan_uex *x = plan_uex_of(p, u);
    x->ta_ce_lcid = ce_lcid;
    /* N_TA_new = N_TA_old + (T_A - 31) * 16 * 64 / 2^mu (TS 38.213 4.2). */
    x->n_ta_prev_tc = x->n_ta_tc;
    x->n_ta_tc += ((int64_t)ta_cmd - 31) * 16 * 64 / (int64_t)(1u << p->cfg.cell->scs_common);
    const uint32_t fr = (uint32_t)(p->live / p->spf);
    u->link.ta_cmd_frame = fr ? fr : 1u;
    u->link.ta = ta_cmd;
}

static void ev_ta(struct plan *p, uint16_t rnti, uint8_t ta_cmd)
{
    PLAN_OWNER_VOID(p);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u || ta_cmd > 63u || ta_cmd == 31u) return;
    /* Timing Advance Command MAC CE (TS 38.321 6.1.3.4, 5.2): when the
     * PHY's measurement asks for an adjustment and the configured
     * interval since the last command has passed. */
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    const uint32_t fr = (uint32_t)(p->live / p->spf);
    if (fr - u->link.ta_cmd_frame < pol.ta_command_min_interval_frames) return;
    ue_ta_command(p, u, ta_cmd);
}

static void ev_ul_rx(struct plan *p, uint16_t rnti, uint32_t bytes)
{
    PLAN_OWNER_VOID(p);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u) return;
    gnb_ul_on_pusch_rx(u, bytes);
    plan_uex_of(p, u)->last_active_abs = p->live;
}

/* A DL process settled (every block's HARQ-ACK in, or the report
 * missing): contention resolution completes on the Msg4's
 * acknowledgement (TS 38.321 5.1.5; the UE monitors SearchSpace#5 from
 * its CellGroupConfig, TS 38.213 10.1). */
static void dl_process_settled(struct plan *p, struct gnb_ue_ctx *u, int pid, int all_acked, uint8_t lcid, int ack)
{
    struct plan_uex *x = plan_uex_of(p, u);
    const uint32_t bit = 1u << ((unsigned)pid % 32u);
    if (x->ta_ce_pids & bit) {
        const struct gnb_harq_proc *h = &u->dl[pid];
        /* The UE restarts its timeAlignmentTimer when it receives the
         * Timing Advance Command (TS 38.321 5.2): the slot of the block's
         * transmission it acknowledged. */
        if (all_acked && ack) x->tat_start_abs = plan_abs_of(p, h->tx_sfn, h->tx_slot);
        if (all_acked) x->ta_ce_pids &= ~bit;
    }
    if (x->koff_ce_pids & bit) {
        const struct gnb_harq_proc *h = &u->dl[pid];
        /* The UE applies the Differential Koffset MAC CE in the first slot
         * after the HARQ-ACK slot of the block carrying it plus three
         * subframes, 3 N_slot^subframe,mu slots (TS 38.213 4.2).
         * SPEC[TS 38.213 9]: "command in the first slot that is after slot" */
        if (all_acked && ack) {
            x->koff_diff = x->koff_pending;
            x->koff_apply_abs = plan_abs_of(p, h->fb_sfn, h->fb_slot) + 3u * (1u << p->cfg.cell->scs_common) + 1u;
            GNB_INFO_UE("koffset-applied", u->rnti, "Differential Koffset %u from slot %llu (K_offset %u - %u)",
                        x->koff_diff, (unsigned long long)x->koff_apply_abs, (unsigned)p->cfg.cell->ntn_koffset_cell, x->koff_diff);
        }
        if (all_acked) x->koff_ce_pids &= ~bit;
    }
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    /* No activity is noted here: a process settles on a missing report
     * too (DTX), and that says nothing about the UE. The HARQ-ACK that
     * was received noted it (ev_harq_ack). */
    if (all_acked && lcid == PLAN_LCID_MSG4 && x->st == PLAN_UE_CONNECTED && x->crid_valid) {
        x->st = PLAN_UE_DEDICATED;
        e->dedicated_ready = 1u;
        plan_drx_configure(p, u);
        for (unsigned k = 0; k < PLAN_MAX_RA; k++)
            if (p->ra[k].used && p->ra[k].tc_rnti == u->rnti) p->ra[k].used = 0u;
        GNB_INFO_UE("ue-dedicated-ready", u->rnti, "Msg4 acknowledged: DCI 0_1/1_1 in SearchSpace#5 from now");
    }
    (void)pid;
}

/* One block's HARQ-ACK bit (TS 38.213 9.1.3.1). */
static void dl_tb_resolved(struct plan *p, struct gnb_ue_ctx *u, int pid, uint8_t tb, int ack)
{
    struct gnb_harq_proc *h = &u->dl[pid];
    const uint8_t lcid = h->lcid;
    const uint8_t n_tb = h->n_tb ? h->n_tb : 1u;
    if (tb >= n_tb) return;      /* the NACK a UE reports for an absent second block */
    gnb_harq_dl_tb_ack(u, (uint8_t)pid, tb, ack);
    if (ack) p->st.harq_ack++; else p->st.harq_nack++;
    if (gnb_harq_dl_pending(u, (uint8_t)pid)) return;   /* the other block's bit is still to come */
    dl_process_settled(p, u, pid, h->state == GNB_HARQ_IDLE, lcid, ack);
}

/* The whole process at once: every block acknowledged, or every
 * outstanding block negatively acknowledged (a missing report). */
void dl_process_resolved(struct plan *p, struct gnb_ue_ctx *u, int pid, int ack)
{
    struct gnb_harq_proc *h = &u->dl[pid];
    const uint8_t lcid = h->lcid;
    const uint8_t n_tb = h->n_tb ? h->n_tb : 1u;
    if (ack) { gnb_harq_dl_ack(u, (uint8_t)pid); p->st.harq_ack += n_tb; }
    else     { gnb_harq_dl_nack(u, (uint8_t)pid); p->st.harq_nack += n_tb; }
    dl_process_settled(p, u, pid, h->state == GNB_HARQ_IDLE, lcid, ack);
}

/* The UE is the one the indication names: its RNTI, not an F1 identity it
 * may not be bound to yet. */
static void ev_harq_result(struct plan *p, struct gnb_ue_ctx *u, uint8_t pid, int ack)
{
    PLAN_OWNER_VOID(p);
    if (!u || pid >= gnb_capacity_harq_processes()) return;
    if (u->dl[pid].state != GNB_HARQ_TX) return;
    if (!ack) plan_drx_dl_nack(p, u, pid);
    dl_process_resolved(p, u, pid, ack);
}

static void ev_harq_ack(struct plan *p, uint16_t rnti, uint16_t sfn, uint16_t slot, uint8_t index, int ack)
{
    PLAN_OWNER_VOID(p);
    plan_note_indication(p, sfn, slot);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u) return;
    plan_uex_of(p, u)->last_active_abs = p->live;      /* the UE was heard: its report arrived */
    /* Bit `index` of the codebook: the PDSCHs reporting in this slot in
     * DAI order, each with a bit per configured codeword. */
    uint8_t tb = 0;
    const int pid = gnb_harq_dl_pid_for_fb_bit(u, sfn, (uint8_t)slot, index, &tb);
    if (pid < 0) return;
    if (!ack) GNB_DEBUG_UE("harq-nack", rnti, "slot %u.%u bit %u: process %d block %u (fb_k1 %u, bits %u from %u)",
                           sfn, slot, index, pid, tb, u->dl[pid].fb_k1, u->dl[pid].fb_bits, u->dl[pid].fb_bit_off);
    /* A NACK: the UE's block was not decoded, its drx-RetransmissionTimerDL
     * runs from the RTT timer's expiry (TS 38.321 5.7). */
    if (!ack) plan_drx_dl_nack(p, u, pid);
    dl_tb_resolved(p, u, pid, tb, ack);
}

static void ev_sr(struct plan *p, uint16_t rnti, uint16_t sfn, uint16_t slot)
{
    PLAN_OWNER_VOID(p);
    plan_note_indication(p, sfn, slot);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u) return;
    gnb_ul_on_sr(u, sfn, (uint8_t)slot);
    plan_uex_of(p, u)->last_active_abs = p->live;
    p->st.sr++;
}
static void ev_cqi(struct plan *p, uint16_t rnti, uint8_t cqi, uint8_t tb)
{
    PLAN_OWNER_VOID(p);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u) return;
    plan_uex_of(p, u)->last_active_abs = p->live;      /* a CSI report: the UE was heard */
    if (tb == 1u) { gnb_link_on_cqi2(u, cqi); return; }
    gnb_link_on_cqi_report(u, cqi, p->live);
    p->st.cqi++;
}
/* A report carrying one CQI per sub-band (TS 38.214 5.2.1.4): its
 * wideband CQI drives link adaptation as any report's does, and the
 * sub-band values are what the downlink pass places the block by. */
static void ev_cqi_sb(struct plan *p, uint16_t rnti, const struct plan_uci *uci)
{
    PLAN_OWNER_VOID(p);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u) return;
    const unsigned want = gnb_subband_count(gnb_cell_dl_bwp_start(p->cfg.cell), gnb_cell_dl_bwp_size(p->cfg.cell),
                                            p->cfg.radio->csi_subband_size);
    if (want == 0u || uci->n_sb != want) {
        GNB_DEBUG_UE("csi-subband-count", rnti, "%u sub-band values reported, the band holds %u",
                     (unsigned)uci->n_sb, want);
        return;
    }
    gnb_link_on_subband_cqi(u, uci->cqi, uci->sb_diff, uci->n_sb, p->live);
    p->st.cqi++;
}
static void ev_ri(struct plan *p, uint16_t rnti, uint8_t ri)
{
    PLAN_OWNER_VOID(p);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (u) gnb_link_on_ri(u, ri);
}
static void ev_ul_snr(struct plan *p, uint16_t rnti, int16_t snr_q8)
{
    PLAN_OWNER_VOID(p);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (u) gnb_link_on_ul_snr(u, snr_q8);
}
static void ev_pucch_snr(struct plan *p, uint16_t rnti, int16_t snr_q8)
{
    PLAN_OWNER_VOID(p);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u) return;
    u->link.pucch_snr_q8 = snr_q8;
    u->link.pucch_snr_valid = 1u;
}

/* The PUCCH TPC command for the UE's next DCI format 1_0 / 1_1, as the
 * Table 7.2.1-1 field value (accumulated: 0 -> -1 dB, 1 -> 0, 2 -> +1,
 * 3 -> +3). Without the loop configured, or without a measurement since
 * the last command, or within the interval after one: 0 dB.
 * SPEC[TS 38.213 7.2.1]: "is a TPC command value included in a DCI format" */
uint8_t plan_pucch_tpc(struct plan *p, const struct gnb_ue_ctx *u)
{
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    if (pol.pucch_tpc_interval_slots == 0u || !u->link.pucch_snr_valid) return 1u;
    if (u->link.pucch_tpc_abs && p->live < u->link.pucch_tpc_abs + pol.pucch_tpc_interval_slots) return 1u;
    const int32_t err_q8 = (int32_t)pol.pucch_target_snr_db * 256 - u->link.pucch_snr_q8;
    if (err_q8 >= 3 * 256) return 3u;           /* +3 dB */
    if (err_q8 >= 256) return 2u;               /* +1 dB */
    if (err_q8 <= -256) return 0u;              /* -1 dB */
    return 1u;
}

/* A DCI carrying `field` went out: a power change waits for its effect. */
void plan_pucch_tpc_sent(struct plan *p, struct gnb_ue_ctx *u, uint8_t field)
{
    if (field == 1u) return;
    u->link.pucch_tpc_abs = p->live ? p->live : 1u;
    u->link.pucch_snr_valid = 0u;
}

/* The PUSCH TPC command for the UE's next DCI format 0_0 / 0_1, as the
 * Table 7.1.1-1 field value (accumulated: 0 -> -1 dB, 1 -> 0, 2 -> +1,
 * 3 -> +3), from the PUSCH SINR the PHY measured against the target.
 * Without the loop configured, or without a measurement since the last
 * command, or within the interval after one: 0 dB. A raise is withheld
 * while the UE's last Power Headroom Report is at or below the policy's
 * level: at its maximum power the UE would not apply it.
 * SPEC[TS 38.213 7.1.1]: "is a TPC command value included in a DCI format that schedules the PUSCH transmission"
 * SPEC[TS 38.213 7.1.1]: "If the UE has reached maximum power for active UL BWP" */
uint8_t plan_pusch_tpc(struct plan *p, const struct gnb_ue_ctx *u)
{
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    if (pol.pusch_tpc_interval_slots == 0u || !u->link.pusch_snr_fresh) return 1u;
    if (u->link.pusch_tpc_abs && p->live < u->link.pusch_tpc_abs + pol.pusch_tpc_interval_slots) return 1u;
    const int32_t err_q8 = (int32_t)pol.pusch_target_snr_db * 256 - u->link.ul_snr_q8;
    const int no_headroom = u->link.ph_level != GNB_PH_LEVEL_NONE && u->link.ph_level <= pol.pusch_tpc_min_ph_level;
    if (err_q8 >= 256 && no_headroom) return 1u;
    if (err_q8 >= 3 * 256) return 3u;           /* +3 dB */
    if (err_q8 >= 256) return 2u;               /* +1 dB */
    if (err_q8 <= -256) return 0u;              /* -1 dB */
    return 1u;
}

void plan_pusch_tpc_sent(struct plan *p, struct gnb_ue_ctx *u, uint8_t field)
{
    if (field == 1u) return;
    u->link.pusch_tpc_abs = p->live ? p->live : 1u;
    u->link.pusch_snr_fresh = 0u;
}

int plan_on_beam_report(struct plan *p, uint16_t rnti, const int16_t *rsrp_dbm, uint8_t n)
{
    PLAN_OWNER(p, -EPERM);
    if (!rsrp_dbm || n == 0u) return -EINVAL;
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u) { p->st.unknown_rnti++; return -ENOENT; }
    gnb_cell_on_beam(&p->sched, rnti, rsrp_dbm, n);
    p->st.beam_reports++;
    return 0;
}

int plan_on_srs_report(struct plan *p, uint16_t rnti, uint8_t tpmi, uint8_t rank)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u) { p->st.unknown_rnti++; return -ENOENT; }
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    struct srs_meas m = e->srs;
    m.valid = 1u; m.tpmi = tpmi; m.abs_slot = p->live;
    m.rank = (rank >= 1u && rank <= 4u) ? rank : 1u;
    m.rank_measured = (uint8_t)((rank >= 1u && rank <= 4u) ? 1u : 0u);
    (void)gnb_srs_chan_take(rnti, &m);       /* the report's sounded channel, if one was published */
    gnb_cell_on_srs(&p->sched, rnti, &m);
    p->st.srs_reports++;
    return 0;
}

static uint16_t rnti_of_ue(const struct plan *p, uint32_t ue_id)
{
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u))
        if (p->sched.core.ue[i].used && p->uex[i].used && p->uex[i].ue_id_bound && p->uex[i].ue_id == ue_id)
            return p->sched.core.ue[i].rnti;
    return 0u;
}

/* ---- the indications, one call each ------------------------------------------------ */
static uint16_t ind_rnti(const struct plan *p, uint16_t rnti, uint32_t ue_id)
{
    return rnti ? rnti : rnti_of_ue(p, ue_id);
}

/* An RNTI the plan holds: a UE's, or the temporary C-RNTI of an attempt
 * in flight (Msg3's CRC, SNR and TA arrive before the UE record). */
static int rnti_held(struct plan *p, uint16_t rnti)
{
    return rnti && (plan_ue_by_rnti(p, rnti) || plan_ra_by_tc(p, rnti));
}

int plan_on_pusch(struct plan *p, const struct plan_pusch_ind *ind)
{
    PLAN_OWNER(p, -EPERM);
    if (!ind) return -EINVAL;
    const uint16_t rnti = ind_rnti(p, ind->rnti, ind->ue_id);
    if (!rnti_held(p, rnti)) { p->st.unknown_rnti++; return -ENOENT; }
    if (ind->parts & PLAN_PUSCH_CRC) ev_crc(p, rnti, ind->harq_id, ind->crc_ok, ind->sfn, ind->slot);
    if (ind->parts & PLAN_PUSCH_SNR) ev_ul_snr(p, rnti, ind->snr_q8);
    if (ind->parts & PLAN_PUSCH_TA)  ev_ta(p, rnti, ind->ta);
    if (ind->parts & PLAN_PUSCH_RX)  ev_ul_rx(p, rnti, ind->rx_bytes);
    return 0;
}

int plan_on_uci(struct plan *p, const struct plan_uci *uci)
{
    PLAN_OWNER(p, -EPERM);
    if (!uci) return -EINVAL;
    const uint16_t rnti = ind_rnti(p, uci->rnti, uci->ue_id);
    if (!rnti_held(p, rnti)) { p->st.unknown_rnti++; return -ENOENT; }
    if (uci->parts & PLAN_UCI_HARQ_PID) {
        ev_harq_result(p, plan_ue_by_rnti(p, rnti), uci->harq_pid, uci->pid_ack);
    }
    if (uci->parts & PLAN_UCI_HARQ)
        for (unsigned i = 0; i < uci->n_harq && i < PLAN_UCI_HARQ_BITS; i++)
            ev_harq_ack(p, rnti, uci->sfn, uci->slot, (uint8_t)(uci->harq_first + i), uci->ack[i]);
    if (uci->parts & PLAN_UCI_SR)  ev_sr(p, rnti, uci->sfn, uci->slot);
    if (uci->parts & PLAN_UCI_RI)  ev_ri(p, rnti, uci->ri);
    if (uci->parts & PLAN_UCI_CQI_SB) ev_cqi_sb(p, rnti, uci);
    else if (uci->parts & PLAN_UCI_CQI) ev_cqi(p, rnti, uci->cqi, uci->cqi_tb);
    if (uci->parts & PLAN_UCI_SNR) ev_pucch_snr(p, rnti, uci->snr_q8);
    return 0;
}
