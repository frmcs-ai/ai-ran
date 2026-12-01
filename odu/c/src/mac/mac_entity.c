/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_entity.c — TS 38.321 v19.2.0 per-UE MAC entity.
 */
#include "mac/mac_entity.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"
#include "mac/mac_codec.h"

#include <errno.h>
#include <string.h>

void mac_entity_init(struct mac_entity *e, uint32_t ue_id, uint16_t c_rnti) {
    if (!e) return;
    memset(e, 0, sizeof(*e));
    e->ue_id  = ue_id;
    e->c_rnti = c_rnti;
    mac_harq_entity_init(&e->harq);
    mac_lcp_init(&e->lcp);
    /* RA + DRX configured by subsequent calls. */
}

void mac_entity_reconfigure(struct mac_entity *e) {
    if (!e) return;
    /* §5.11 MAC reconfiguration, verbatim: "1> initialize the
     * corresponding HARQ entity upon addition of an SCell; 1> remove
     * the corresponding HARQ entity upon removal of an SCell; 1> apply
     * the new value for timers when the timer is (re)started; 1> apply
     * the new maximum parameter value when counters are initialized;
     * 1> apply immediately the configurations received from upper
     * layers for other parameters."
     *
     * Nothing in that list touches Bj -- §5.4.3.1.1 initialises it "when
     * the logical channel is established", not on reconfiguration. The
     * zeroing below is a LOCAL choice: this cell reconfigures a bearer
     * by re-supplying its PBR/BSD, and carrying a bucket sized by the
     * old PBR into the new one lets one grant drain tokens the new
     * configuration never granted. It is deliberately conservative, not
     * a clause. */
    for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
        if (e->lcp.lch[i].used) e->lcp.lch[i].bj = 0;
    }
}

void mac_entity_reset(struct mac_entity *e, uint64_t now_ms) {
    if (!e) return;
    /* §5.12 MAC Reset. The clause's own words for the steps this
     * entity holds state for: "1> initialize Bj for each logical
     * channel to zero"; "2> stop (if running) all timers, except MBS
     * broadcast DRX timers"; "1> set the NDIs for all uplink HARQ
     * processes to the value 0"; "1> stop, if any, ongoing Random
     * Access procedure"; "1> flush Msg3 buffer"; "1> cancel, if any,
     * triggered Scheduling Request procedure"; "1> cancel, if any,
     * triggered Buffer Status Reporting procedure"; "1> cancel, if
     * any, triggered Power Headroom Reporting procedure"; "1> flush the
     * soft buffers for all DL HARQ processes, except for the DL HARQ
     * process being used for MBS broadcast"; "1> release, if any,
     * Temporary C-RNTI".
     *
     * NOT done here and deliberately so: "release, if any, Temporary
     * C-RNTI" belongs to the RNTI allocator (mac_rnti.c), which is
     * shared across entities and is driven from the UE-release path;
     * releasing it from a reset would hand a live identifier back while
     * the RA that owns it is still in flight. Nothing in this entity
     * models MBS, sidelink, LBT or BFI, so those legs are absent
     * rather than skipped. */
    mac_harq_entity_init(&e->harq);
    for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
        if (e->lcp.lch[i].used) {
            e->lcp.lch[i].bj      = 0;
            e->lcp.lch[i].pending = 0;
        }
    }
    e->lcp.regular_bsr_pending  = 0;
    e->lcp.periodic_bsr_pending = 0;
    e->lcp.padding_bsr_pending  = 0;
    e->lcp.sr_pending           = 0;
    e->lcp.phr_pending          = 0;
    e->ra.state = MAC_RA_IDLE;
    (void)now_ms;
    e->reset_pending = 1;
}

int mac_entity_invalid_pdu(struct mac_entity *e) {
    (void)e;
    /* §5.13, verbatim: when the MAC entity receives a MAC PDU
     * "containing a Reserved LCID or eLCID value, or an LCID or eLCID
     * value the MAC Entity does not support, the MAC entity shall at
     * least: 1> discard the received subPDU and any remaining subPDUs
     * in the MAC PDU"; and for an LCID "which is not configured, or an
     * LCID or eLCID value associated with a suspended RB as specified
     * in TS 38.331 [5] ... 1> discard the received subPDU."
     *
     * The clause discards subPDUs, not "the received PDU" as an earlier
     * comment here quoted it. Which of the two applies is the caller's
     * to decide -- it knows whether the codepoint is Reserved or merely
     * unconfigured -- so all this helper owns is "drop it, say nothing
     * back". */
    return 0;
}

int mac_entity_build_ul_tb(struct mac_entity *e, uint32_t grant_bytes,
                           int include_bsr, int include_phr,
                           uint8_t ph, uint8_t p_cmax,
                           const uint8_t *ul_sdu_by_lcid[32],
                           uint32_t ul_sdu_len_by_lcid[32],
                           uint8_t *out_tb, uint32_t cap,
                           uint32_t *tb_len)
{
    if (!e || !out_tb || !tb_len || grant_bytes > cap) return -EINVAL;

    /* Both MAC CEs have their EXACT subPDU size settled before a single
     * SDU byte is allocated. The PHR is also encoded here, because its
     * content does not depend on the grant; the BSR's does, so only its
     * size is fixed here and the body is encoded after the allocation
     * (see the probe below).
     *
     * §5.4.3.1 puts both above user data in the priority order it fixes
     * for "Logical channels ... in accordance with the following order
     * (highest priority listed first)": "MAC CE for (Extended) BSR, with
     * exception of BSR included for padding" and then "MAC CE for
     * (Enhanced) Single Entry PHR ..." both precede "data from any
     * Logical Channel, except data from UL-CCCH". So a CE displaces SDU
     * bytes; it must never be the thing that fails to fit.
     *
     * The reservation used to be a flat 3 octets for the BSR. A Long BSR
     * is a 2-octet subheader plus a bitmap octet plus one octet per LCG
     * with data -- up to 11 -- so as soon as a UE had data in more than
     * one LCG the SDUs were allocated 8 bytes too much and mac_pdu_build
     * refused the whole transport block with -ENOSPC. */
    struct mac_tb_elem elems[16];
    uint32_t n_elems = 0;
    uint8_t  bsr_body[8]; uint32_t bsr_body_len = 0;
    uint8_t  bsr_lcid = MAC_LCID_UL_SHORT_BSR;
    uint8_t  phr_body[2]; uint32_t phr_body_len = 0;

    uint32_t bsr_sub = 0, phr_sub = 0;
    if (include_bsr) {
        /* Sized here, ENCODED further down. §6.1.3.1 is explicit about
         * which side of the allocation the reported value comes from:
         * "The Buffer Size field identifies the total amount of data
         * available according to the data volume calculation procedure
         * in TSs 38.322 [3] and 38.323 [4] across all logical channels
         * of a logical channel group after the MAC PDU has been built
         * (i.e. after the logical channel prioritization procedure,
         * which may result the value of the Buffer Size field to zero)."
         * So the CE must be built after mac_lcp_allocate -- but the room
         * for it has to be reserved before, or the allocation cannot
         * know what is left for SDUs.
         *
         * This probe closes that circle. Draining a logical channel can
         * only empty an LCG, never fill one, so the format chosen from
         * the pre-allocation state is never smaller than the one finally
         * emitted: Long (2-octet subheader + 1 + n_lcg) can collapse to
         * Short (1 + 1), never the reverse. The reservation is therefore
         * an upper bound, and any slack becomes padding, which §6.1.2
         * allows: "The size of padding can be zero." */
        uint8_t  probe[8];
        uint32_t probe_len = 0;
        uint8_t  probe_lcid = 0;
        int rc2 = mac_lcp_build_bsr(&e->lcp, /*truncated=*/0,
                                    probe, sizeof(probe),
                                    &probe_len, &probe_lcid);
        if (rc2 != 0) return rc2;
        int sh = mac_subheader_len(probe_lcid, probe_len);
        if (sh < 0) return sh;
        bsr_sub = (uint32_t)sh + probe_len;
    }
    if (include_phr) {
        int rc2 = mac_ce_single_phr_encode(ph, p_cmax, phr_body,
                                           sizeof(phr_body), &phr_body_len);
        if (rc2 != 0) return rc2;
        int sh = mac_subheader_len(MAC_LCID_UL_SINGLE_ENTRY_PHR,
                                   phr_body_len);
        if (sh < 0) return sh;
        phr_sub = (uint32_t)sh + phr_body_len;
    }
    /* If the grant cannot hold both, the BSR keeps its place: it is the
     * higher of the two in the §5.4.3.1 order quoted above. */
    if (bsr_sub + phr_sub > grant_bytes) {
        include_phr = 0;
        phr_sub     = 0;
    }
    if (bsr_sub > grant_bytes) return -ENOSPC;

    /* Every SDU subPDU costs its own §6.1.2 R/F/LCID/L subheader on top
     * of its payload, and mac_lcp_allocate is told a PAYLOAD budget. The
     * worst case is 3 octets each (F=1, a 16-bit L), and the allocator
     * can emit at most one entry per logical channel that has data --
     * bounded by the `alloc` array. Reserving that up front is what
     * keeps mac_pdu_build from running out of room AFTER the allocator
     * has already deducted the bytes from l->pending, which would lose
     * them with nothing reporting it. Over-reserving costs padding;
     * under-reserving costs the whole transport block. */
    struct mac_lcp_alloc alloc[8];
    const uint32_t n_alloc_cap = (uint32_t)(sizeof(alloc) / sizeof(alloc[0]));
    uint32_t n_candidates = 0;
    for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
        if (e->lcp.lch[i].used && e->lcp.lch[i].pending > 0) n_candidates++;
    }
    if (n_candidates > n_alloc_cap) n_candidates = n_alloc_cap;
    const uint32_t sdu_hdr_reserve = 3u * n_candidates;

    uint32_t ce_overhead = bsr_sub + phr_sub;
    uint32_t sdu_budget = grant_bytes - ce_overhead;
    sdu_budget = (sdu_budget > sdu_hdr_reserve) ?
                 (sdu_budget - sdu_hdr_reserve) : 0u;

    /* §5.4.3 LCP allocation for SDUs. */
    uint32_t n_alloc = 0;
    int rc = mac_lcp_allocate(&e->lcp, sdu_budget, alloc,
                              n_alloc_cap, &n_alloc);
    if (rc != 0) return rc;

    /* §6.1.2 fixes the order inside a UL MAC PDU: "MAC CEs are placed
     * together. DL MAC subPDU(s) with MAC CE(s) is placed before any
     * MAC subPDU with MAC SDU and MAC subPDU with padding as depicted
     * in Figure 6.1.2-4. UL MAC subPDU(s) with MAC CE(s) is placed
     * after all the MAC subPDU(s) with MAC SDU and before the MAC
     * subPDU with padding in the MAC PDU as depicted in Figure
     * 6.1.2-5."
     *
     * So on UL-SCH the SDUs come FIRST and the CEs after them -- the
     * opposite of DL. The PHR CE used to be emitted before the SDUs
     * here, which is the DL order; a UE reading Figure 6.1.2-5 sees a
     * MAC CE where it expects an SDU. */
    for (uint32_t i = 0; i < n_alloc; i++) {
        uint8_t lcid = alloc[i].lcid;
        const uint8_t *src = (lcid < 32) ? ul_sdu_by_lcid[lcid] : NULL;
        if (!src) continue;
        uint32_t total_len = ul_sdu_len_by_lcid[lcid];
        if (alloc[i].bytes > total_len) alloc[i].bytes = total_len;
        elems[n_elems].lcid    = lcid;
        elems[n_elems].sdu_len = alloc[i].bytes;
        elems[n_elems].sdu     = src;
        n_elems++;
    }
    /* UL MAC CEs, after every SDU subPDU per §6.1.2. */
    if (include_phr) {
        int rc2 = mac_ce_single_phr_encode(ph, p_cmax, phr_body,
                                           sizeof(phr_body), &phr_body_len);
        if (rc2 != 0) return rc2;
        elems[n_elems].lcid    = MAC_LCID_UL_SINGLE_ENTRY_PHR;
        elems[n_elems].sdu_len = phr_body_len;
        elems[n_elems].sdu     = phr_body;
        n_elems++;
    }
    if (include_bsr) {
        int rc2 = mac_lcp_build_bsr(&e->lcp, /*truncated=*/0,
                                    bsr_body, sizeof(bsr_body),
                                    &bsr_body_len, &bsr_lcid);
        if (rc2 != 0) return rc2;
        elems[n_elems].lcid    = bsr_lcid;
        elems[n_elems].sdu_len = bsr_body_len;
        elems[n_elems].sdu     = bsr_body;
        n_elems++;
    }

    int rc3 = mac_pdu_build(elems, n_elems, out_tb, grant_bytes, tb_len);
    if (rc3 == 0) {
        if (include_bsr) {
            mac_lcp_bsr_transmitted(&e->lcp, e->lcp.last_tick_ms);
        }
        if (include_phr) e->lcp.phr_pending = 0;
    }
    return rc3;
}
