/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_ue_sched.h - per-UE scheduling state for the gNB MAC scheduler.
 *
 * This is the state the scheduler OWNS per connected UE (TS 38.321
 * section 5.3 / 5.4 HARQ entities, section 5.4.4 / 5.4.5 buffer status,
 * link-adaptation inputs from TS 38.214 §5.2, the "UE procedure for
 * reporting channel state information (CSI)"). Every per-slot
 * decision reads and updates this and nothing else; the slot loop never
 * touches HARQ / NDI / RV directly - it asks the scheduler.
 *
 * Design rules:
 *  - One gNB-side DL HARQ pool and one UL HARQ pool per UE, 16 processes
 *    each (section 5.3.2.2 / 5.4.2.2). A process is chosen by the
 *    scheduler, not by a global counter.
 *  - NDI is a per-process bit that TOGGLES on each new transmission and
 *    stays for retransmissions (section 5.3.2.2). RV follows the standard
 *    sequence 0,2,3,1 across (re)transmissions of one TB (TS 38.214
 *    section 5.1.2.1 / 6.1.2.1 rv_id).
 *  - UL granting is demand-driven: SR / BSR (section 5.4.4 / 5.4.5)
 *    populate the UE's UL demand; the scheduler grants against it.
 *
 * Threading: all calls are on the L2 worker thread. No locks.
 */
#ifndef GNB_UE_SCHED_H
#define GNB_UE_SCHED_H

#include <stdint.h>
#include <stddef.h>

#include "common/gnb_capacity.h"
/* The live radio configuration: the CSI report cadence the UE was told
 * to use is read from it rather than restated here. */
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_subband.h"

/* Retained as the scheduler-facing spelling of the one capacity;
 * it is NOT a second constant. */
#define GNB_SCHED_MAX_UES     GNB_MAX_UES

/* HARQ processes per direction, per UE. The active count is derived from
 * capability. TS 38.214 5.1: "For downlink, a maximum of 16 HARQ
 * processes per cell are supported by the UE, or subject to UE
 * capability, a maximum of" more; 6.1 says the same for the uplink,
 * "For uplink, 16 HARQ processes per cell are supported by the UE, or
 * subject to UE capability, a maximum of 32 HARQ" processes. 16 is
 * therefore what a UE supports without having claimed anything, which is
 * the only number the scheduler may assume before capabilities arrive.
 *
 * GNB_HARQ_DEPTH is an image storage ceiling, not the active count. */

/* POLICY, and a buffer bound rather than an on-air value: how much of a
 * transport block a DL process keeps so it can rebuild an identical MAC
 * PDU on retransmission. Nothing on the air depends on it -- an SDU too
 * large is truncated at the store, not mis-signalled. UL processes hold
 * allocation parameters only and never use it. */

/* Logical channel groups. SPEC-FIXED by the width of the BSR field.
 * TS 38.321 6.1.3.1: "LCG ID: The Logical Channel Group ID field
 * identifies the group of logical channel(s) whose buffer status is
 * being reported. The length of the field is 3 bits for the case of
 * Short BSR and Short Truncated BSR formats", and 5.4.5 branches on
 * whether "the maximum LCG ID among the configured LCGs is 7 or lower".
 * Three bits is 0..7, so eight groups, and this is not configurable. */
#define GNB_MAX_LCG           8u

/* Indices an array addressed BY LCID needs.
 *
 * SPEC-FIXED. TS 38.321 Table 6.2.1-1, "Values of LCID for DL-SCH",
 * gives codepoint 0 as "CCCH" and codepoints "1-32" as the "Identity of
 * the logical channel of DCCH, DTCH and multicast MTCH". An array
 * indexed by LCID therefore needs 33 entries, 0 through 32 -- not 32,
 * which is what qos_ctx.lch[] used to be sized at while
 * qos_lch_config() rejected lcid >= 32. Logical channel 32 is a legal
 * identity the table names, and it could not be configured at all: it
 * got no priority, no token bucket and no place in the LCP order, and
 * fell through to the unconfigured path in every round.
 *
 * gnb_qos.c and gnb_qos.h now bound every LCID loop and test with this
 * one define instead of writing 32 by hand, which is how the array size
 * and the range check came to disagree in the first place. */

/* Retransmission count is local deployment policy. The RV sequence below
 * is protocol-defined; the number of times the deployment cycles it is
 * not compiled into DU-C. */

/* RV for the n-th (re)transmission: TS 38.214 Table 5.1.2.1-2,
 * "Applied redundancy version when pdsch-AggregationFactor,
 * pdsch-AggregationFactor-r19 or repetitionNumber is present", and its
 * PUSCH twin Table 6.1.2.1-2. */
uint8_t gnb_rv_seq(uint8_t nth);

enum gnb_harq_dir { GNB_DL = 0, GNB_UL = 1 };

enum gnb_harq_state {
    GNB_HARQ_IDLE = 0,     /* free                                   */
    GNB_HARQ_TX,           /* TB sent, awaiting feedback             */
    GNB_HARQ_NACKED,       /* feedback negative: retransmit pending  */
};

/* One HARQ process (gNB-side view). */
struct gnb_harq_proc {
    enum gnb_harq_state state;
    uint8_t  ndi;              /* current NDI value on the air          */
    uint8_t  retx;             /* number of (re)transmissions so far    */
    uint8_t  rv;               /* RV used for the last transmission     */
    uint8_t  mcs;
    uint16_t rb_start, rb_size;
    uint32_t rbg_bitmap;       /* resource allocation type 0: the groups (bit k = RBG k) */
    uint8_t  ra_type0;         /* the allocation is of type 0 (rbg_bitmap), else type 1 */
    uint8_t  lcid;             /* logical channel the TB carries (DL)   */
    uint8_t  mcs_table;        /* the MCS table of mcs (and mcs2)       */
    uint32_t tb_len;
    uint16_t tx_sfn;           /* when the last (re)tx was sent         */
    uint8_t  tx_slot;
    uint8_t  fb_valid;         /* DL: feedback expected at fb_sfn.fb_slot*/
    uint16_t fb_sfn;
    uint8_t  fb_slot;
    uint8_t  fmt11;            /* DL: scheduled by DCI 1_1 (rb_start in
                                * BWP PRBs) rather than 1_0 (CORESET#0 PRBs):
                                * a retransmission repeats the format   */
    uint8_t  layers;           /* DL: layers of the transmission (1..)  */
    uint8_t  special_row;      /* DL: sized on the special slot's PDSCH row:
                                * the symbols count in N_RE (TS 38.214
                                * 5.1.3.2), so a retransmission needs a
                                * slot with the same row              */
    uint8_t  fb_dai;           /* DL: this PDSCH's position in the UE's
                                * HARQ-ACK codebook for that slot, the
                                * counter DAI the DCI carried (TS 38.213
                                * 9.1.3, TS 38.212 7.3.1.2.1), 0-based  */
    uint8_t  fb_bit_off;       /* DL: this PDSCH's first bit in that codebook,
                                * fixed when the PDSCH is scheduled: the
                                * bits of a report arrive one by one, and
                                * a process an earlier bit resolved must
                                * not shift the ones after it           */
    uint8_t  fb_k1;            /* DL: the slot timing value K1 of the PDSCH
                                * (its HARQ-ACK slot less its slot): its
                                * occasion in a Type-1 codebook
                                * (TS 38.213 9.1.2.1)                   */
    uint8_t  fb_disabled;      /* DL: no HARQ-ACK for this block (downlinkHARQ-
                                * FeedbackDisabled): no PUCCH, no bits, taken
                                * as delivered at its HARQ-ACK slot         */
    uint8_t  fb_bits;          /* DL: HARQ-ACK bits this PDSCH takes in
                                * that codebook: one per configured
                                * codeword (TS 38.213 9.1.3.1)          */
    /* DL: a second transport block in the same process -- TS 38.214
     * 5.1.3.2, "transport block 1 and 2 are mapped to codeword 0 and 1
     * respectively" -- stored behind the first in tb[], with its own
     * MCS, NDI, RV, retransmission count and layer count, and its own
     * HARQ-ACK bit (TS 38.213 9.1.3.1). */
    uint8_t  n_tb;             /* transport blocks in the process, 1..2 */
    uint8_t  mcs2, ndi2, rv2, retx2, layers2, tb2_ever;
    uint32_t tb2_len;          /* block 2 is tb[tb_len .. tb_len+tb2_len) */
    uint8_t  tb_sent[2];       /* went out in the last (re)transmission   */
    uint8_t  tb_pending[2];    /* its HARQ-ACK is still outstanding       */
    uint8_t  tb_nack[2];       /* negatively acknowledged: retx due       */
    /* DL: the block went out at the link-adaptation MCS -- not lowered to
     * spend spare PRBs on margin, not capped for signalling -- so its first
     * transmission's HARQ-ACK is evidence for the outer loop; an ACK of a
     * block sent below that MCS says nothing about it. */
    uint8_t  la[2];
    /* A transmission the slot could not carry after the process took it
     * (gnb_harq_dl_hold): it goes out later as the FIRST transmission,
     * RV 0 and no retransmission counted. */
    uint8_t  unsent;
    /* NDI and count before the last new transmission, for a grant that
     * produced no DCI (gnb_sched_ul_cancel): an NDI toggled twice between
     * two DCIs reads as a retransmission at the UE (TS 38.321 5.4.2.1). */
    uint8_t  undo_ndi, undo_retx;
    /* The block's bytes: a downlink process holds one of the cell's HARQ
     * store (struct gnb_harq_store) from the time it is picked until it
     * resolves idle - an uplink process never holds bytes (the UE keeps
     * them). NULL while it holds none. */
    uint8_t  *tb;
    uint32_t tb_block;         /* its index in the store + 1, 0 none */
    uint8_t  busy;             /* out of IDLE: counts the UE as active    */
};

/* The cell's downlink HARQ blocks, shared by the processes of every UE: a
 * process takes one when it is picked for a new transmission and gives it
 * back when it resolves idle, so the store holds the blocks in flight, not
 * one per process of every connected UE. Its memory is zero-filled on first
 * use (calloc), so what is resident is what has been used. */
struct gnb_harq_store {
    uint8_t  *mem;             /* blocks x GNB_HARQ_TB_CAPACITY_BYTES        */
    uint32_t *free_idx;        /* the free blocks, a stack                   */
    uint32_t  n_free, blocks;
    uint32_t  in_use_max;      /* the most blocks held at once               */
    uint32_t  exhausted;       /* new transmissions refused: no free block   */
    /* Simultaneous users: the UEs holding a HARQ process (either way). */
    uint32_t  active, max_active, active_max_seen;
    uint32_t  waits;           /* new transmissions of an idle UE deferred: every active place held */
};
/* The store for max_active UEs of `processes` downlink processes each. */
int  gnb_harq_store_init(struct gnb_harq_store *h, uint32_t max_active, uint32_t processes);
void gnb_harq_store_fini(struct gnb_harq_store *h);

/* UL demand derived from SR and BSR. TS 38.321 5.4.4: "The Scheduling
 * Request (SR) is used for requesting UL-SCH resources for new
 * transmission." 5.4.5: "The Buffer Status reporting (BSR) procedure is
 * used to provide the serving gNB with information about UL data volume
 * in the MAC entity." The SR says there is data; only the BSR says how
 * much, so the two are tracked separately. */
struct gnb_ul_demand {
    uint32_t lcg_bytes[GNB_MAX_LCG];   /* last reported buffer per LCG   */
    uint32_t pending_bytes;            /* sum of LCGs                    */
    uint32_t granted_unfulfilled;      /* bytes granted, no PUSCH yet    */
    uint8_t  sr_pending;               /* SR received, not yet served    */
    uint16_t sr_sfn; uint8_t sr_slot;  /* when the SR arrived            */
};

/* Link adaptation inputs: CSI, PHR, TA. TS 38.214 5.2.2.1 -- 5.2.2 is
 * a container heading -- "The CQI indices and their interpretations are
 * given in Table 5.2.2.1-2 or Table 5.2.2.1-4 for reporting CQI based
 * on QPSK, 16QAM and 64QAM." */
/* The outer loops' offset unit: Q4 x 100, so that the steps of a target
 * BLER in whole per cent are whole numbers (gnb_ue_sched.c olla_update). */
#define GNB_OLLA_PER_MCS 1600

/* No Power Headroom Report received: above the 6-bit PH field's range
 * (TS 38.321 6.1.3.8: "The length of the field is 6 bits."). */
#define GNB_PH_LEVEL_NONE 0xFFu

struct gnb_link_state {
    uint8_t  cqi;              /* 0..15, 0 = unknown                    */
    uint8_t  cqi2;             /* wideband CQI for the second TB, reported
                                * when RI > 4 (TS 38.214 5.2.2.1; TS 38.212
                                * Table 6.3.1.1.2-3); 0 = none          */
    uint8_t  ri;               /* rank 1..4                             */
    /* The sub-band CQI of the last report that carried one (TS 38.214
     * 5.2.1.4: one CQI per sub-band of the reporting band), as CQI
     * indices; sb_n 0 means the UE reports wideband CQI only. */
    uint8_t  sb_cqi[GNB_MAX_SUBBANDS];
    uint8_t  sb_n;
    uint8_t  pmi;
    uint8_t  ph_level;         /* PH field of the last Single Entry PHR
                                * (TS 38.321 Table 6.1.3.8-1, 0..63);
                                * GNB_PH_LEVEL_NONE = none received    */
    uint16_t ta;               /* timing advance command (0..3846)      */
    int32_t  ol_offset;        /* downlink outer-loop MCS offset, in
                                * 1/GNB_OLLA_PER_MCS of an MCS index;
                                * tracks the target BLER               */
    int32_t  ul_ol_offset;     /* the uplink outer loop's, same unit    */
    uint32_t dl_acks, dl_nacks;
    uint32_t ul_ok, ul_crc_fail;
    int16_t  ul_snr_q8;                /* measured UL SINR (Q8 dB), FAPI ul_cqi */
    uint8_t  pusch_snr_fresh;          /* a PUSCH SINR arrived since the last
                                        * PUSCH power command               */
    uint64_t pusch_tpc_abs;            /* slot of the last PUSCH power command
                                        * other than 0 dB; 0 = none         */
    uint64_t cqi_report_slot;          /* absolute slot of the last CSI
                                        * report the UE actually sent;
                                        * 0 = none yet                   */
    uint8_t  ul_snr_valid;
    uint32_t ta_cmd_frame;             /* abs frame of the last TA Command CE */
    int16_t  pucch_snr_q8;             /* the PUCCH SINR the PHY measured (Q8 dB) */
    uint8_t  pucch_snr_valid;          /* measured since the last power command */
    uint64_t pucch_tpc_abs;            /* slot of the last non-zero PUCCH command */
    /* The MCS table (mac_sched.h: 0 Table 5.1.3.1-1, 1 Table 5.1.3.1-2) of
     * the UE's next new transmission each way, as its DCI format makes it
     * (TS 38.214 5.1.3.1 / 6.1.4.1): the caller sets it before scheduling. */
    uint8_t  dl_mcs_table, ul_mcs_table;
};

/* One connected UE. */
struct gnb_ue_ctx {
    struct gnb_harq_store *store;   /* the cell's downlink HARQ blocks (gnb_sched_ue_add) */
    uint16_t n_busy;                 /* its processes out of IDLE, both ways */
    /* Uplink HARQ processes a configured grant owns (TS 38.321 5.8.2: its
     * occasions carry the process its equation gives). A dynamic grant must
     * not take one of them: the two transmissions would share a process,
     * and each would overwrite the other's block. */
    uint32_t ul_harq_reserved;
    /* The downlink processes a semi-persistent assignment owns
     * (TS 38.321 5.8.1), likewise kept from the dynamic scheduler. */
    uint32_t dl_harq_reserved;
    uint8_t  used;
    uint16_t rnti;             /* C-RNTI                                 */
    uint8_t  min_k1;           /* this UE's PDSCH processing time in
                                * slots. TS 38.214 5.3 requires the
                                * HARQ-ACK PUCCH to start "no earlier
                                * than at symbol L1, where L1 is defined
                                * as the next uplink symbol with its CP
                                * starting after" T_proc,1. A CAPABILITY,
                                * so it lives on the UE: seeded from the
                                * cell default and overwritten when the
                                * UE's capabilities are received. Asking
                                * a UE for HARQ-ACK sooner than this is
                                * fatal to it.                           */
    uint32_t ue_id;            /* internal (F1 DU UE id)                 */
    struct gnb_harq_proc  dl[GNB_HARQ_DEPTH];
    struct gnb_harq_proc  ul[GNB_HARQ_DEPTH];
    /* Processes the next grant may name, per direction: 16 for a DCI
     * format 0_0 / 1_0 (a 4-bit field, TS 38.212 7.3.1.1.1 / 7.3.1.2.1),
     * 0 for every configured process. Set by the plan before it picks. */
    uint8_t  harq_pid_limit[2];
    struct gnb_ul_demand  ul_demand;
    struct gnb_link_state link;
    /* Round-robin/PF bookkeeping. */
    uint8_t  dl_slot_special;  /* the slot being scheduled uses the special row */
    uint32_t dl_bytes_served, ul_bytes_granted;
    uint32_t ul_bytes_served;  /* uplink bytes granted this slot (the
                                * PF average; the cell tick clears it) */
    uint32_t ul_grant_count;           /* UL grants issued to this UE   */
    uint16_t last_dl_sfn; uint8_t last_dl_slot;
    uint16_t last_ul_grant_sfn; uint8_t last_ul_grant_slot;
    /* Last frame this UE was given a polling grant (see the poll in
     * l2_worker's UL grant path) — rate-limits the poll so it cannot
     * become the every-frame probe it replaces. */
    uint32_t last_poll_frame;
};

/* The scheduler's per-cell UE store. */
struct gnb_sched {
    struct gnb_ue_ctx ue[GNB_SCHED_MAX_UES];
    /* The cell's downlink HARQ blocks: owned by the plan, set after every
     * gnb_sched_reset (which clears this structure). */
    struct gnb_harq_store *store;
    /* The context of each C-RNTI: its index + 1, 0 for none - every
     * per-slot path finds a UE by C-RNTI, and a scan of the table made the
     * slot's work grow with the square of the UEs connected. */
    uint16_t idx_by_rnti[1u << 16];
    /* The contexts in use, one bit per index: the per-slot passes visit
     * the UEs connected (gnb_sched_ue_next), not every context the build
     * holds - a scan of the table cost each slot the build's ceiling. */
    uint64_t used_bits[(GNB_SCHED_MAX_UES + 63u) / 64u];
    uint32_t ue_gen;             /* moves when a context is added or removed */
    /* Set by gnb_sched_reset() when it ran with no policy pushed (or no
     * radio configuration), which leaves every field below at zero.
     * gnb_sched_dl/gnb_sched_ul then REFUSE, loudly, instead of
     * scheduling on numbers nobody chose -- a cell that will not serve
     * and says why is findable; one serving at max_ues_per_slot=0 and
     * dl_max_layers=0 looks like a radio problem. */
    uint8_t  unconfigured;
    /* --- scheduling POLICY, all of it configuration rather than
     * constants in the code: an operator retunes these per deployment,
     * and a value compiled in cannot be retuned at all. NONE of it has
     * a built-in value: it arrives through gnb_sched_policy_set() or
     * the cell does not serve. --- */
    uint8_t  srb_max_mcs;          /* signalling MCS ceiling. MCS 0..9 of
                                    * TS 38.214 Table 5.1.3.1-1 are QPSK;
                                    * capping there trades efficiency for
                                    * the robustness RRC and NAS need --
                                    * a DRB retransmission costs one TB,
                                    * an SRB one costs an RLC-AM round
                                    * trip mid-attach.                   */
    uint8_t  poll_frames;          /* frames a connected UE may go
                                    * without a grant opportunity before
                                    * it is polled                        */
    /* --- PHY capability: what the physical layer can carry in one
     * TTI. These bound the scheduler; they are not preferences. --- */
    uint8_t  max_ues_per_slot_dl;
    uint8_t  max_pucchs_per_slot;  /* UEs the PHY can multiplex in one
                                    * downlink slot                      */
    uint8_t  max_ues_per_slot_ul;  /* and in one uplink slot             */
    uint8_t  dl_max_layers;        /* spatial layers the array supports
                                    * downlink (bounded by tx antennas
                                    * and by the UE's own capability)    */
    uint8_t  ul_max_layers;        /* and uplink (rx antennas)           */
    uint8_t  min_k1;               /* UE PDSCH processing time in slots.
                                    * TS 38.214 5.3: only if the PUCCH
                                    * starts after T_proc,1 "after the
                                    * end of the last symbol of the
                                    * PDSCH carrying the TB being
                                    * acknowledged, then the UE shall
                                    * provide a valid HARQ-ACK message".
                                    * The gNB may not
                                    * request HARQ-ACK sooner. Properly a
                                    * UE CAPABILITY -- it belongs in the
                                    * per-UE context once capabilities
                                    * are exchanged; until then the
                                    * cell-wide floor is the safe value. */
    uint16_t ul_min_grant_bytes;   /* SR-only grant size (a BSR fits)    */
    uint16_t ul_first_grant_bytes; /* floor for a NEW grant, in BYTES:
                                    * an RRCSetupComplete or a NAS
                                    * message must fit UNSEGMENTED, or
                                    * its delivery depends on two clean
                                    * grant cycles in a row. Expressed
                                    * as bytes and turned into PRBs
                                    * through the TBS procedure, so it
                                    * tracks the MCS instead of being a
                                    * fixed PRB count.                  */
};

/* ---- lifecycle ---------------------------------------------------- */
/* The scheduling policy an operator retunes, separated from the
 * per-UE state so it can be installed once and survive a reset.
 *
 * Every field here is OwnerLocal in config/ownership.go terms: the
 * 3GPP NRM models a cell's identity, frequencies, bandwidths and SSB,
 * and models NOTHING about how a gNB chooses between UEs. So these are
 * deployment configuration, never SMO parameters -- but configuration
 * all the same, which is what they were not while they lived as
 * literals inside gnb_sched_reset().
 *
 * There is NO built-in default to fall back to. A zero field is not
 * "keep what was there", it is a field the deployment did not set, and
 * gnb_sched_policy_set() rejects the whole push when it sees one --
 * except peer_min_k1_slots, where zero genuinely means "the peer
 * imposes nothing beyond the derived floor". A partially applied policy
 * is the failure this replaced: it looks configured. */
/* The indexes a Msg3 MCS can take: the RAR UL grant's MCS field (TS 38.213
 * Table 8.2-1) and "the first sixteen indexes of the applicable MCS index
 * table for PUSCH" the UE reads it from (TS 38.213 8.2). */
#define GNB_MSG3_MCS_INDEXES 16u

enum gnb_sched_policy_kind {
    GNB_SCHED_POLICY_QOS = 1,
    GNB_SCHED_POLICY_PF  = 2,
    GNB_SCHED_POLICY_RR  = 3,
};

struct gnb_sched_policy {
    uint8_t  srb_max_mcs;
    /* Bootstrap downlink MCS used only until a UE-reported CQI arrives.
     * This is deployment policy: TS 38.214 Table 5.2.2.1-2 defines the
     * meaning of a reported CQI, but does not assign this initial MCS. */
    uint8_t  dl_initial_mcs;                  /* table-1 index 0..28 */
    /* Connected-grant bootstrap MCS. Zero is a valid table index, so
     * Go must prove key presence before crossing this flat ABI. */
    uint8_t  ul_initial_mcs;                  /* table-1 index 0..28 */
    uint8_t  poll_frames;
    uint8_t  max_ues_per_slot_dl;
    uint8_t  max_ues_per_slot_ul;
    uint8_t  dl_max_layers;
    uint8_t  ul_max_layers;
    /* Which ranking orders the UEs with demand in a slot
     * (gnb_cell_order_dl / gnb_cell_order_ul): GNB_SCHED_POLICY_QOS -
     * proportional fairness weighted by the 5QI priority, the delay budget
     * and the GBR deficit; GNB_SCHED_POLICY_PF - proportional fairness
     * alone; GNB_SCHED_POLICY_RR - round robin, the UE served longest ago
     * first. A retransmission and a pending Scheduling Request lead under
     * every policy. Local policy: the specifications leave the order to
     * the gNB. */
    uint8_t  sched_policy;
    /* PUCCH receptions one uplink slot carries - the PHY's capability, as
     * max_ues_per_slot_ul bounds its PUSCHs. */
    uint8_t  max_pucchs_per_slot;
    /* The UEs with a transmission in flight at once - simultaneous users,
     * apart from the UEs connected (cell.max_ues) and the UEs one TTI
     * schedules (max_ues_per_slot_dl / _ul). A UE holding no HARQ process
     * is admitted to one while fewer than this many UEs hold one; the cell's
     * downlink HARQ store holds this many UEs' processes. */
    uint16_t max_active_ues;
    /* The PEER's HARQ-ACK turnaround requirement, in slots, where it
     * is longer than TS 38.214 Table 5.3-1 requires. Deliberately not
     * called min_k1: that name belongs to the derived floor, and one
     * name for two values with different owners is how a clause ends
     * up looking negotiable. Zero means the peer imposes nothing. */
    uint8_t  peer_min_k1_slots;
    /* Residual DL block error the outer loop aims to run at, in per
     * cent. Read directly by gnb_harq_dl_ack's step sizing -- there is
     * no per-cell copy of it, because the copy that used to exist in
     * struct gnb_sched was never read while the loop carried its own
     * literal. */
    uint8_t  target_bler_pct;
    uint16_t ul_min_grant_bytes;
    uint16_t ul_first_grant_bytes;
    uint16_t msg3_rb_start;
    uint16_t msg3_rb_size;
    /* The Msg3 MCS travels in the RAR UL grant: below GNB_MSG3_MCS_INDEXES. */
    uint8_t  msg3_mcs;
    /* Local deployment policy. The top bit of the internal HARQ counter
     * records first use, leaving 1..127 as the representable retry bound. */
    uint8_t  harq_max_retx;                 /* 1..127 */
    uint8_t  msg3_max_retx;                 /* 1..127 */
    /* Protocol encoding widths: the RAR TPC command occupies three bits
     * and the DCI 0_0 PUSCH TPC command occupies two bits. Zero is a valid
     * encoded command; the Go boundary must therefore prove key presence. */
    uint8_t  msg3_rar_tpc;                  /* 0..7 */
    uint8_t  msg3_retx_tpc;                 /* 0..3 */
    /* Local implementation bounds. These values tune scheduler behavior
     * and PHY-report matching; no checked-in on-air specification assigns
     * a deployment value. */
    uint8_t  olla_step_down_q4;              /* 1..64: the outer loops'
                                              * step span in Q4 MCS; a
                                              * failure lowers the offset
                                              * by span x (100 - t) / 100,
                                              * a success raises it by
                                              * span x t / 100 */
    uint8_t  harq_feedback_slot_tolerance;   /* 0..8 */
    uint16_t msg3_abandon_margin_ms;         /* local policy: 1..60000 */
    uint16_t ue_idle_reap_frames;            /* local policy: 1..65535 */

    /* Receiver-to-link-adaptation curves. TS 38.214 defines what an MCS
     * or CQI index means, but does not assign an SINR threshold to it.
     * These values are therefore local deployment policy. The C boundary
     * enforces only bounded arithmetic; the selected curve comes from
     * configuration. Signed floors and zero-valid values require
     * key-presence proof at the Go/YAML boundary. */
    /* The uplink rank read off the SRS channel matrix: an eigenmode of
     * H^H H weaker than the strongest by more than this many dB does not
     * carry a layer (TS 38.214 6.1.1.1 leaves the rank to the gNB). */
    uint8_t  srs_rank_threshold_db;          /* local policy: 0..60 */
    int8_t   snr_cqi_floor_db;               /* local policy: -64..63 */
    uint8_t  snr_cqi_slope_num;              /* local policy: 1..64 */
    uint8_t  snr_cqi_slope_den;              /* local policy: 1..64 */

    /* UL adaptation policy. MCS bounds remain the protocol table bounds;
     * the backoff, evidence window, promotion point and error thresholds
     * are local choices and have no claimed 3GPP deployment value. */
    uint8_t  ul_snr_mcs_backoff;             /* local policy: 0..28 */
    uint8_t  ul_crc_promote_min_ok;           /* local policy: 1..255 */
    uint8_t  ul_crc_promote_max_fail_pct;     /* local policy: 1..99 */
    uint8_t  ul_crc_promote_mcs;              /* protocol index: 0..28 */
    /* The PUSCH closed loop (TS 38.213 7.1.1): the PUSCH SINR the loop
     * steers each UE to, the fewest slots between two power commands (so
     * each command is measured before the next; 0 slots: no loop, every
     * DCI format 0_0 / 0_1 commands 0 dB), and the PH level (TS 38.321
     * Table 6.1.3.8-1, 0..63) at or below which the UE's last Power
     * Headroom Report withholds a raise. Local policy. */
    int8_t   pusch_target_snr_db;
    uint16_t pusch_tpc_interval_slots;
    uint8_t  pusch_tpc_min_ph_level;
    /* How long a CSI report steers the downlink: once the UE's last
     * report is older than this many slots its CQI is dropped and the
     * bootstrap MCS applies, as before its first report. 0 slots: the
     * last report holds. Local policy. */
    uint16_t cqi_max_age_slots;

    /* Local queue/cell proportional-fair policy. Q10/Q8 are arithmetic
     * representations; the values themselves are deployment choices. */
    /* The proportional-fair average's step per slot, Q16 (66: about one
     * part in a thousand, a window of about a thousand slots), applied
     * lazily - (1 - alpha)^slots when a UE's average is next read or
     * served, so idle UEs cost the pass nothing. */
    uint16_t cell_pf_ewma_alpha_q16;          /* local policy: 1..65535 */
    /* The exponent of the achievable rate in the metric r^beta / average,
     * Q8: 256 is beta = 1, the proportional-fair metric itself; below it
     * the cell is fairer, above it more opportunistic. */
    uint16_t cell_pf_beta_q8;                 /* local policy: 1..65535 */
    uint8_t  cell_pf_rate_probe_prb_divisor;  /* local policy: 1..255 */
    /* The UEs the pass ranks for one slot: the best so many of each RRM
     * slice by the metric, from which the slot's PDSCHs / PUSCHs
     * (max_ues_per_slot_dl / _ul) and MU-MIMO group members are taken -
     * the rest of the UEs with data are not visited by the slot's pass. */
    uint8_t  sched_candidates_per_slot;        /* local policy: >= max_ues_per_slot_dl, _ul */
    /* The largest normalised correlation |h_a^H h_b| / (|h_a| |h_b|) of two
     * UEs' sounded channels (SRS Channel I/Q Matrix) that lets them share
     * resource blocks in one slot, Q8 (256: any). */
    uint16_t mu_chan_corr_max_q8;              /* local policy: 1..256 */

    /* Local QoS shaping of the PF metric. TS 38.321/23.501 provide the
     * priority, PDB and GFBR inputs, but do not prescribe this scheduler's
     * weighting curve. */
    uint8_t  qos_priority_weight_step;         /* local policy: 1..64 */
    uint8_t  qos_pdb_urgency_divisor;          /* local policy: 1..255 */
    uint8_t  qos_gbr_deficit_multiplier;       /* local policy: 1..64 */

    /* Local rate limit for Timing Advance Command MAC CEs. The CE layout
     * is protocol-defined; how often this implementation repeats one is
     * deployment policy. */
    uint16_t ta_command_min_interval_frames;   /* local policy: 1..65535 */
    /* How long before a UE's timeAlignmentTimer runs out the scheduler sends
     * a Timing Advance Command to restart it (TS 38.321 5.2), when nothing
     * else did: room for the block and its HARQ retransmissions. */
    uint16_t ta_keepalive_margin_frames;       /* local policy: 1..65535 */

    /* Local scheduler ranking policy. These are implementation choices,
     * not values assigned by an on-air specification. Bonuses are full
     * metric values rather than shift counts, so configuration describes
     * the actual ordering strength used at runtime. */
    uint16_t qos_urgency_base;             /* local policy: 1..65535 */
    uint64_t dl_retx_priority_bonus;       /* local policy: 1..2^56 */
    uint64_t ul_sr_priority_bonus;         /* local policy: 1..2^56 */
    uint64_t ul_retx_priority_bonus;       /* local policy: SR bonus+1..2^56 */
    /* The PUCCH closed loop (TS 38.213 7.2.1): the PUCCH SINR the loop
     * steers each UE to, and the fewest slots between two power commands
     * (so each command is measured before the next). 0 slots: no loop,
     * every DCI format 1_0 / 1_1 commands 0 dB. Local policy. */
    int8_t   pucch_target_snr_db;
    uint16_t pucch_tpc_interval_slots;
};

/* Install the policy. Call before the cell starts serving; a later call
 * takes effect at the next gnb_sched_reset().
 *
 * All or nothing: every field the deployment must choose has to be
 * present, and a push missing one installs NOTHING and logs each
 * missing field. Passing NULL returns the policy to the unconfigured
 * state -- it does not restore defaults, because there are none. */
int gnb_sched_policy_set(const struct gnb_sched_policy *in);
/* The same checks, installing nothing: 1 when `in` would be accepted. */
int gnb_sched_policy_check(const struct gnb_sched_policy *in);
/* The scheduler's thread takes the latest accepted policy for the slot it
 * plans; a push lands whole, from the next pin. Returns the install
 * number now in force (0 = none). */
uint32_t gnb_sched_policy_pin(void);
/* Copy the per-cell values the core keeps from the policy in force
 * (limits per slot, layers, grant floors, the k1 floor). */
struct gnb_sched;
void gnb_sched_policy_refresh(struct gnb_sched *s);
/* What the scheduler is using for the slot being planned (any thread). */
void gnb_sched_policy_get(struct gnb_sched_policy *out);
/* The latest accepted policy: in force from the next slot (any thread). */
void gnb_sched_policy_latest(struct gnb_sched_policy *out);
/* Has a policy been pushed and accepted? False means every field reads
 * zero because nothing chose one. */
int gnb_sched_policy_ready(void);

void gnb_sched_reset(struct gnb_sched *s);

/* Register / look up / release a connected UE. */
struct gnb_ue_ctx *gnb_sched_ue_add(struct gnb_sched *s, uint16_t rnti, uint32_t ue_id);
struct gnb_ue_ctx *gnb_sched_ue_by_rnti(struct gnb_sched *s, uint16_t rnti);

/* The first context index in use at or after i, GNB_SCHED_MAX_UES when
 * none. A loop `for (i = gnb_sched_ue_next(s, 0); i < GNB_SCHED_MAX_UES;
 * i = gnb_sched_ue_next(s, i + 1))` visits the contexts in use in index
 * order, and sees a context added or removed ahead of it as a scan of
 * every index checking `used` does. */
static inline unsigned gnb_sched_ue_next(const struct gnb_sched *s, unsigned i)
{
    const unsigned words = (GNB_SCHED_MAX_UES + 63u) / 64u;
    for (unsigned w = i / 64u; w < words; w++) {
        uint64_t b = s->used_bits[w];
        if (w == i / 64u) b &= ~0ull << (i % 64u);
        if (b) {
            const unsigned k = w * 64u + (unsigned)__builtin_ctzll(b);
            return k < GNB_SCHED_MAX_UES ? k : GNB_SCHED_MAX_UES;
        }
    }
    return GNB_SCHED_MAX_UES;
}
void gnb_sched_ue_del(struct gnb_sched *s, uint16_t rnti);

/* Reap UEs with NO successful activity (UL CRC pass or DL ACK) for
 * idle_frames frames: abandoned RA-loop identities otherwise pile up,
 * soak grants/arms and exhaust the UE table. keep_rnti (the newest
 * connected UE) is exempt — it may legitimately be quiet pre-Msg5. */
/* UEs turned away because the table was full, and how many of the
 * GNB_SCHED_MAX_UES slots are in use right now. A full table is
 * otherwise silent -- gnb_sched_ue_add just returns NULL. */
uint64_t gnb_sched_ue_full_rejects(void);
unsigned gnb_sched_ue_used(const struct gnb_sched *s);

/* ---- HARQ entity (TS 38.321 5.3.2.1 DL, 5.4.2.1 UL) --------------
 * "The MAC entity includes a HARQ entity for each Serving Cell, which
 * maintains a number of parallel HARQ processes. Each HARQ process is
 * associated with a HARQ process identifier." */

/* Choose a HARQ process for a NEW transmission in direction d: prefer an
 * IDLE process; returns its pid (0..15) or -1 if all busy. Does NOT
 * mutate state - call gnb_harq_new_tx after building the TB. */
int gnb_harq_pick_new(struct gnb_ue_ctx *u, enum gnb_harq_dir d);

/* Commit a new transmission on pid: toggle NDI, rv=0, retx=0, store the
 * TB (DL) / allocation (UL), state=TX. Returns the NDI to signal. */
uint8_t gnb_harq_new_tx(struct gnb_ue_ctx *u, enum gnb_harq_dir d, uint8_t pid,
                        uint8_t mcs, uint16_t rb_start, uint16_t rb_size,
                        uint8_t lcid, const uint8_t *tb, uint32_t tb_len,
                        uint16_t sfn, uint8_t slot);
/* Add transport block 2 to the DL process gnb_harq_new_tx just opened:
 * codeword 1 of a five-to-eight-layer PDSCH (TS 38.211 Table 7.3.1.3-1),
 * layers1/layers2 the blocks' layer counts. Returns the NDI to signal
 * for block 2, or -1 when the block does not fit beside block 1. */
int gnb_harq_new_tx2(struct gnb_ue_ctx *u, uint8_t pid, uint8_t mcs2, uint8_t layers1,
                     uint8_t layers2, const uint8_t *tb2, uint32_t tb2_len);

/* Find a process needing retransmission (state NACKED, retx <
 * maxHARQ-Tx). Returns pid or -1. */
int gnb_harq_pick_retx(struct gnb_ue_ctx *u, enum gnb_harq_dir d);

/* Commit a retransmission on pid: advance RV (0,2,3,1), retx++, keep NDI,
 * state=TX. Returns the RV to signal, or -1 if the retx limit is hit
 * (the process is freed - upper layers handle the loss). */
int gnb_harq_retx(struct gnb_ue_ctx *u, enum gnb_harq_dir d, uint8_t pid,
                  uint16_t sfn, uint8_t slot);

/* DL feedback from UCI HARQ-ACK: every block of the process at once
 * (an ACK of one block, or the NACK a missing report stands for). */
void gnb_harq_dl_ack(struct gnb_ue_ctx *u, uint8_t pid);
void gnb_harq_dl_nack(struct gnb_ue_ctx *u, uint8_t pid);
/* The slot could not carry a transmission the engine had committed.
 * Not a verdict of the link: no ACK/NACK count, no outer-loop step.
 *  - hold: a new transmission stays in its process and goes out at the
 *    next opportunity as the first transmission (RV 0);
 *  - retx_cancel: a retransmission is owed again, its RV and count as
 *    before the attempt (TS 38.214 Table 5.1.2.1-2 orders the RVs of
 *    transmissions that happened);
 *  - ul_cancel: an uplink grant that produced no DCI leaves the process,
 *    its NDI and the UE's demand as they were. */
struct gnb_dl_alloc; struct gnb_ul_alloc; struct gnb_sched;
void gnb_harq_dl_hold(struct gnb_ue_ctx *u, uint8_t pid);
void gnb_harq_dl_retx_cancel(struct gnb_ue_ctx *u, const struct gnb_dl_alloc *da);
void gnb_sched_ul_cancel(struct gnb_sched *s, uint16_t rnti, const struct gnb_ul_alloc *ua);
/* A first transmission's grant re-sized after the pick (the PRBs the
 * slot spends on it, a transform-precoded PUSCH's 2^a2 3^a3 5^a5 PRBs):
 * the process and the UE's granted-but-unreceived bytes take the block
 * the DCI grants, so the PUSCH's reception settles exactly what was
 * counted (gnb_ul_on_pusch_rx) and a smaller block leaves no phantom
 * grant holding the UE's demand down. */
void gnb_sched_ul_resize(struct gnb_sched *s, uint16_t rnti, struct gnb_ul_alloc *ua, uint32_t tb_bytes);
/* One block's HARQ-ACK (TS 38.213 9.1.3.1: a bit per transport block).
 * The process resolves once no block is pending: idle when every block
 * was acknowledged, NACKED otherwise. */
void gnb_harq_dl_tb_ack(struct gnb_ue_ctx *u, uint8_t pid, uint8_t tb, int ack);
/* Blocks of the process whose HARQ-ACK is still outstanding. */
unsigned gnb_harq_dl_pending(const struct gnb_ue_ctx *u, uint8_t pid);

/* UL feedback from CRC.indication (pass frees the process; fail marks it
 * for adaptive retransmission). */
void gnb_harq_ul_crc(struct gnb_ue_ctx *u, uint8_t pid, int crc_ok);

/* Record when HARQ-ACK for a DL process is expected (PDSCH slot + k1),
 * and resolve a received HARQ-ACK at (sfn,slot) back to that process.
 * Returns the pid or -1. TS 38.213 9.2.3 is written "for the purpose of
 * determining a PUCCH resource for a PUCCH transmission in a slot using
 * a PUCCH resource indicator field in a DCI format that schedules a
 * PDSCH reception, and for the purpose of determining the slot for the
 * PUCCH transmission" -- so the UE reports HARQ-ACK for the PDSCH in
 * slot n at n + k1, and the gNB has to be listening there. */
void gnb_harq_dl_expect_fb(struct gnb_ue_ctx *u, uint8_t pid, uint16_t fb_sfn, uint8_t fb_slot,
                           uint8_t dai, uint8_t bits);
/* The process and block a HARQ-ACK information bit belongs to: bit k of
 * the codebook reported at (sfn, slot), the PDSCHs in DAI order each
 * taking their fb_bits (TS 38.213 9.1.3.1). Returns the pid, or -1. */
/* The block carries no HARQ-ACK (downlinkHARQ-FeedbackDisabled): it keeps
 * its HARQ-ACK slot for timing but takes no bit of the codebook. */
void gnb_harq_dl_fb_disable(struct gnb_ue_ctx *u, uint8_t pid);
int  gnb_harq_dl_pid_for_fb_bit(const struct gnb_ue_ctx *u, uint16_t sfn, uint8_t slot,
                                unsigned bit, uint8_t *tb_out);
/* How many PDSCHs of this UE already acknowledge in (sfn, slot): the
 * counter DAI the next PDSCH acknowledging there gets. */
unsigned gnb_harq_dl_fb_count(const struct gnb_ue_ctx *u, uint16_t sfn, uint8_t slot);
/* How many HARQ-ACK bits those PDSCHs take: the codebook size that
 * slot's PUCCH must carry. */
unsigned gnb_harq_dl_fb_bits(const struct gnb_ue_ctx *u, uint16_t sfn, uint8_t slot);

/* ---- UL demand (TS 38.321 5.4.4 SR / 5.4.5 BSR) ------------------
 * "The Scheduling Request (SR) is used for requesting UL-SCH resources
 * for new transmission"; the BSR "is used to provide the serving gNB
 * with information about UL data volume in the MAC entity". */
void gnb_ul_on_sr(struct gnb_ue_ctx *u, uint16_t sfn, uint8_t slot);
void gnb_ul_on_bsr(struct gnb_ue_ctx *u, uint8_t lcg, uint32_t bytes);
/* A PUSCH of `bytes` was received: the grant it answered is settled. */
void gnb_ul_on_pusch_rx(struct gnb_ue_ctx *u, uint32_t bytes);
/* A decoded MAC PDU carried `bytes` of MAC SDUs; the LCGs in
 * `bsr_lcg_mask` were reported by a BSR in the same PDU, which already
 * leaves those bytes out (TS 38.321 6.1.3.1), so only the others are
 * reduced. */
void gnb_ul_on_pdu_sdus(struct gnb_ue_ctx *u, uint32_t bytes, uint8_t bsr_lcg_mask);
/* How many UL bytes the scheduler should grant this UE now (0 = none). */
uint32_t gnb_ul_grant_bytes(const struct gnb_sched *s, const struct gnb_ue_ctx *u);

/* ---- link adaptation (TS 38.214 5.2.2.1, CQI) --------------------
 * "The CQI indices and their interpretations are given in Table
 * 5.2.2.1-2 or Table 5.2.2.1-4 for reporting CQI based on QPSK, 16QAM
 * and 64QAM." */
/* Wideband CQI the UE REPORTED (CSI part 1). Authoritative: TS 38.214
 * 5.2 is the "UE procedure for reporting channel state information
 * (CSI)" -- the measurement is the UE's, so a value it reported outranks
 * anything the gNB infers, and holds until it goes stale. */
void gnb_link_on_cqi_report(struct gnb_ue_ctx *u, uint8_t cqi, uint64_t abs_slot);

/* Highest LCID that is a signalling radio bearer (CCCH is 0, SRB1/2/3
 * are 1..3). TS 38.321 6.2.1: "The Logical Channel ID field identifies
 * the logical channel instance of the corresponding MAC SDU or the type
 * of the corresponding MAC CE or padding as described in Tables 6.2.1-1
 * and 6.2.1-1c for the DL-SCH". Structural, not policy. */
#define GNB_LCID_SRB_MAX  3u

/* Record this UE's PDSCH processing time, in slots -- the T_proc,1 of
 * TS 38.214 5.3, before which "the UE shall provide a valid HARQ-ACK
 * message" cannot be required of it -- as
 * reported in its UE capabilities. Values below the cell floor are
 * rejected: a UE cannot claim to be faster than the scheduler's
 * configured minimum without the scheduler being reconfigured too. */
void gnb_ue_set_pdsch_processing_slots(struct gnb_ue_ctx *u, uint8_t slots);

/* Spatial layers a transmission may actually use.
 *
 * The configured maximum is one bound -- the antenna array and the UE's
 * capability. The DCI format is the other, and it is usually the
 * binding one: formats 0_0 and 1_0 carry no antenna-port field
 * -- TS 38.212 7.3.1.1.1: "DCI format 0_0 is used for the scheduling of
 * PUSCH in one cell", 7.3.1.2.1: "DCI format 1_0 is used for the
 * scheduling of PDSCH in one DL cell", and neither field list includes
 * antenna ports -- so anything scheduled with them is
 * single-layer however capable the radio is. Sizing a transport block
 * for more layers than the DCI can announce makes the gNB and the UE
 * compute DIFFERENT sizes from the same grant, which is unrecoverable:
 * the UE decodes rubbish and never says why. */
static inline uint8_t gnb_sched_layers(uint8_t max_layers, int single_layer_dci)
{
    /* Zero means configuration is absent. It must remain zero so the
     * caller refuses the grant; silently replacing it with one layer is
     * the hard-coded fallback this API is intended to prevent. */
    if (max_layers == 0u) return 0u;
    if (single_layer_dci) return 1u;      /* DCI 0_0 / 1_0 */
    return max_layers;
}

void gnb_link_on_cqi(struct gnb_ue_ctx *u, uint8_t cqi);
/* Measured UL SINR from PUSCH (FAPI ul_cqi in UCI/CRC.ind) or SRS: drives
 * the UL link-adaptation MCS directly instead of the CRC-only heuristic. */
void gnb_link_on_ul_snr(struct gnb_ue_ctx *u, int16_t snr_q8);
void gnb_link_on_ri(struct gnb_ue_ctx *u, uint8_t ri);
/* The wideband CQI reported for the second transport block (RI > 4). */
void gnb_link_on_cqi2(struct gnb_ue_ctx *u, uint8_t cqi2);
/* A sub-band CSI report (TS 38.214 5.2.1.4): the wideband CQI and one
 * two-bit differential per sub-band of the reporting band, which the
 * scheduler keeps as CQI indices (Table 5.2.2.1-1). `n` 0 clears them,
 * so a UE moved back to wideband reporting is placed as before. */
void gnb_link_on_subband_cqi(struct gnb_ue_ctx *u, uint8_t wideband_cqi,
                             const uint8_t *diffs, unsigned n, uint64_t abs_slot);
/* CQI (+ outer-loop offset) -> DL MCS index (table 1). */
uint8_t gnb_link_dl_mcs(const struct gnb_ue_ctx *u);
/* The MCS for codeword cw: codeword 1 follows the second block's CQI
 * when the UE reported one, the first block's otherwise. */
uint8_t gnb_link_dl_mcs_cw(const struct gnb_ue_ctx *u, uint8_t cw);

/* Trade spare PRBs for link margin.
 *
 * Link adaptation picks the HIGHEST MCS the reported CQI supports, which
 * is the right answer when the cell is full: it uses the fewest PRBs and
 * leaves the rest for other UEs. When the cell is NOT full those PRBs
 * are not wanted by anyone, and spending them costs nothing while
 * buying real margin -- a lower MCS is a lower code rate, so the same
 * bytes survive a worse channel and fewer transport blocks come back
 * NACKed. TS 38.214 constrains how a TBS follows from (MCS, PRBs); it
 * does not oblige the scheduler to minimise PRBs.
 *
 * Returns the LOWEST MCS in [0, mcs_max] whose TBS still carries
 * `bytes` within `free_prbs`, and writes the PRB count it needs.
 * Falls back to mcs_max when nothing fits, so a congested slot keeps
 * today's behaviour exactly. */
uint8_t gnb_link_spread_mcs(uint8_t table, uint8_t mcs_max, uint32_t bytes,
                            uint32_t free_prbs, uint32_t re_per_prb,
                            uint8_t layers, uint32_t *rb_out);
/* Closed-loop UL power control. TS 38.213 7.1.1 is the "UE behaviour"
 * clause: "If a UE transmits a PUSCH on active UL BWP ... using
 * parameter set configuration with index ... and PUSCH power control
 * adjustment state with index" -- the TPC command drives that
 * adjustment state. Pick the DCI 0_0/0_1
 * TPC command from recent CRC history. Field values map to accumulated
 * deltas {0:-1dB, 1:0dB, 2:+1dB, 3:+3dB}. CRC failures push power up;
 * a long clean run trims it back. */

/* UL MCS from SINR history (outer loop); conservative when unknown. */
uint8_t gnb_link_ul_mcs(const struct gnb_ue_ctx *u);

/* ---- per-slot decisions (the engine) ----------------------------- */

/* A scheduling decision the slot loop turns into oai_sched builder calls. */
struct gnb_dl_alloc {
    int      valid;
    uint16_t rnti;
    uint8_t  pid, ndi, rv, mcs, lcid, k1;
    uint8_t  mcs_table;         /* the MCS table of mcs / mcs2           */
    uint16_t rb_start, rb_size;
    uint32_t tb_len;
    const uint8_t *tb;          /* points into the HARQ process buffer   */
    int      is_retx;
    /* Two-codeword transmissions (TS 38.211 Table 7.3.1.3-1): n_tb is
     * the process's block count, send[q] whether block q goes out in
     * this DCI (a block acknowledged while the other was not stays home
     * and is signalled disabled, TS 38.214 5.1.3.2), layers/layers2 the
     * blocks' layer counts. */
    uint8_t  n_tb, send[2], layers, mcs2, ndi2, rv2, layers2;
    uint32_t tb2_len;
    const uint8_t *tb2;
    uint8_t  was_unsent;        /* a held first transmission, not a retx */
};
struct gnb_ul_alloc {
    int      valid;
    uint16_t rnti;
    uint8_t  pid, ndi, rv, mcs;
    uint8_t  mcs_table;         /* the MCS table of mcs                  */
    uint16_t rb_start, rb_size;
    uint32_t tb_bytes;
    int      is_retx;
    /* What the grant changed, for gnb_sched_ul_cancel. */
    uint8_t  sr_was_pending;
    uint16_t prev_grant_sfn; uint8_t prev_grant_slot;
};

/* What the plan asks a downlink transmission for: the UE, the block
 * (sdu NULL / sdu_len 0: a retransmission only; lcid <= 3 keeps the
 * signalling MCS cap), the slot and the HARQ-ACK index, the layers, and
 * the room. re_per_prb: N_RE per PRB of the PDSCH this allocation will be
 * sent as (the DM-RS pattern differs between DCI 1_0 and 1_1, TS 38.214
 * 5.1.6.2); 0 takes the common data row's. bwp_rb: the PRBs the slot has
 * free for it. spread: the block may spend them on margin (the lowest MCS
 * that fits them) -- only when no other UE waits for the slot; otherwise
 * it goes out at the link-adaptation MCS on the PRBs it needs. */
struct gnb_dl_ask {
    uint16_t rnti;
    uint8_t  lcid; const uint8_t *sdu; uint32_t sdu_len;
    uint16_t sfn; uint8_t slot, k1, layers;
    uint16_t bwp_rb; int spread; uint32_t re_per_prb;
};
/* Pick the DL transmission for the UE this slot from the pending block (or
 * a retransmission if one is due). Fills *out and returns 1 if there is
 * something to send, else 0. */
int gnb_sched_dl(struct gnb_sched *s, const struct gnb_dl_ask *a, struct gnb_dl_alloc *out);

/* Pick the UL grant for `rnti` this slot from its demand (or a
 * retransmission). Fills *out and returns 1 if a grant is due, else 0. */
int gnb_sched_ul(struct gnb_sched *s, uint16_t rnti,
                 uint16_t sfn, uint8_t slot, uint16_t bwp_rb,
                 struct gnb_ul_alloc *out);

#endif /* GNB_UE_SCHED_H */
