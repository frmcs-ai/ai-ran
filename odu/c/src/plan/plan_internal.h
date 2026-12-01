/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_internal.h - the plan's objects (docs/scheduler-greenfield.md §2).
 */
#ifndef GNB_PLAN_INTERNAL_H
#define GNB_PLAN_INTERNAL_H
#include "plan/plan.h"
#include "sched/gnb_prbgrid.h"
#include "sched/gnb_cell_sched.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_pucch.h"
#include "sched/gnb_harq_cb.h"
#include "sched/gnb_meas_gap.h"
#include "sched/gnb_srs_csi.h"
#include "sched/gnb_slotmap.h"
#include "nfapi/nfapi_msg_enc.h"
#include "nfapi/nfapi_p7.h"
#include "mac/mac_ra_backoff.h"
#include "mac/mac_prach_cfg.h"
#include "common/gnb_capacity.h"
#include "common/ring.h"
#include <pthread.h>
#include <stdatomic.h>

/* ---- capacities (memory bounds, not policy) ------------------------------ */
/* Slot objects: >= slot_advance + the longest booking reach (k1, k2 + delta,
 * slotOffset) + 2^mu K_offset,cell on a non-terrestrial cell; a deployment
 * with a larger offset builds a deeper ring (ODU_BUILD_PLAN_RING). */
#ifndef GNB_PLAN_RING
#define GNB_PLAN_RING 64u
#endif
#define PLAN_RING          GNB_PLAN_RING
/* The UE-ID index: twice the UEs, a power of two (open addressing). */
#define PLAN_ID_SLOTS      (2u << (32 - __builtin_clz(GNB_SCHED_MAX_UES)))
#define PLAN_ID_DEAD       0xffffu
#define PLAN_MAX_TB        8u      /* transport blocks one slot's TX_Data carries */
#define PLAN_ARENA_BYTES   (GNB_RING_SLOT_CAPACITY_BYTES - 96u) /* the TX_Data datagram */
#define PLAN_MAX_PUSCH     GNB_MAX_UES
#define PLAN_MAX_PUCCH     (2u * GNB_MAX_UES)
#define PLAN_MAX_SRS       GNB_MAX_UES
#define PLAN_MAX_RA        GNB_MAX_UES
/* One queued SDU: up to the RLC SDU the build's entities take (a PDCP
 * PDU; TS 38.323 4.2.2: "The maximum supported size of a PDCP SDU is
 * 9000 bytes."). It used to be 2048 bytes, and a longer SDU was refused. */
#define PLAN_SDU_BYTES     GNB_RLC_SDU_CAPACITY_BYTES
#define PLAN_SDU_Q         32u     /* queued SDUs per UE, all channels     */
/* The bytes a UE's queue holds, all SDUs together: what PLAN_SDU_Q SDUs
 * of 2048 bytes took when each had its own buffer. */
#define PLAN_SDU_POOL_BYTES (PLAN_SDU_Q * 2048u)
#if PLAN_SDU_POOL_BYTES < GNB_RLC_SDU_CAPACITY_BYTES
#error "a UE's downlink queue must hold one SDU of the RLC SDU capacity"
#endif
#define PLAN_MAX_CE        2u      /* pending DL MAC CEs per UE            */
#define PLAN_MAX_LC        GNB_MAX_LCH
#define PLAN_LCID_MSG4     0xfeu   /* HARQ bookkeeping: the process carries Msg4 */
#define PLAN_LCID_RAW      0xffu   /* HARQ bookkeeping: a raw DL-SCH MAC PDU     */

/* ---- per-slot object (§2.2) ----------------------------------------------- */
enum plan_pusch_kind { PLAN_PUSCH_GRANT = 0, PLAN_PUSCH_MSG3 = 1, PLAN_PUSCH_CG = 2 };
struct plan_pusch {
    uint16_t rnti;
    uint8_t  kind;               /* enum plan_pusch_kind */
    uint16_t rb_start, rb_size;
    uint32_t rbg_bitmap;         /* resource allocation type 0: the groups (bit k = RBG k) */
    uint8_t  ra_type0;
    uint8_t  pid, ndi, mcs, rv;
    uint8_t  mcs_table;          /* mac_sched.h: 0 Table 5.1.3.1-1, 1 Table 5.1.3.1-2, 2/3 Table 6.1.4.1-1 */
    uint8_t  tp;                 /* transform precoding (TS 38.214 6.1.3) */
    uint8_t  ptrs_ue;            /* a UE that holds its PUSCH-Config: PT-RS as configured */
    uint8_t  layers;             /* 1..4 (TS 38.211 6.3.1.3: one codeword) */
    uint16_t dmrs_ports;         /* the row's ports (Tables 7.3.1.1.2-8..-11) */
    uint32_t tb_bytes;
    /* UCI multiplexed on this PUSCH (TS 38.213 9.2.5 / 9.3): the HARQ-ACK
     * codebook bits the DCIs pointed at the slot and the periodic CSI
     * report due there; both zero when the PUSCH carries data only. */
    uint16_t uci_harq_bits, uci_csi1_bits;
    uint16_t uci_csi2_bits;     /* CSI part 2 (TS 38.212 6.3.1.1.2)      */
    /* The reception is in the UE's own uplink bandwidth part: a grant of
     * DCI format 0_1 or a configured grant, whose frequency assignment
     * counts from that part's first resource block (TS 38.331
     * BWP-Uplink). A Msg3 or a DCI 0_0 grant is in the initial part. */
    uint8_t  bwp_ded;
    uint8_t  bwp_idx;           /* which uplink part (TS 38.213 12)      */
    /* A configured-grant occasion whose UCI the UE multiplexes on it but
     * the PHY cannot decode there (no UCI-on-PUSCH receiver): no PUCCH is
     * armed for the UE either - it sends none (TS 38.213 9.2.5). */
    uint8_t  uci_unreceivable;
};
struct plan_pucch {
    struct pucch_grant g;        /* format, PRB(s), symbols, cyclic shift, bits */
    uint8_t harq;                /* carries HARQ-ACK (else SR-only occasion) */
};
struct plan_srs_rx {
    uint16_t rnti;
    struct srs_grant sg;
    uint8_t resource_type;       /* SCF: 0 aperiodic, 2 periodic */
};
struct plan_slot {
    uint64_t abs;
    uint16_t sfn, slot;
    uint8_t  valid, emitted, dir, ul_planned;
    uint8_t  special_pdsch;      /* a special slot whose downlink symbols hold the special row */
    struct gnb_prb_grid dl, ul;
    uint64_t cce[2];             /* CORESET#0, CORESET#1 CCEs taken */
    /* The UEs another UE's PUCCH in this slot can meet (plan_uci.c
     * per_first): an SR occasion or CSI report the configuration puts here,
     * or a semi-persistent assignment; as of pass p->per_gen and UE table
     * generation per_ue_gen. */
    uint64_t per_gen; uint32_t per_ue_gen; uint16_t n_per;
    uint16_t per[GNB_SCHED_MAX_UES];
    struct nfapi_msg_acc dl_tti; /* the slot's DL_TTI being built */
    struct nfapi_msg_acc ul_dci; /* UL_DCI.request (SCF profile only) */
    uint8_t  arena[PLAN_ARENA_BYTES];
    uint32_t arena_used;
    unsigned n_tb;
    uint32_t tb_off[PLAN_MAX_TB], tb_len[PLAN_MAX_TB];
    uint16_t tb_pdu_index[PLAN_MAX_TB]; /* the PDSCH PDU each block belongs to: two
                                         * codewords share one (SCF 222.10 3.4.6) */
    struct plan_pusch pusch[PLAN_MAX_PUSCH]; unsigned n_pusch;
    struct plan_pucch pucch[PLAN_MAX_PUCCH]; unsigned n_pucch;
    struct plan_srs_rx srs[PLAN_MAX_SRS];    unsigned n_srs;
    uint16_t data_prb[2];        /* PRBs UE PDSCHs [0] / PUSCHs [1] took here (the PRB ceiling) */
};
/* A mark to roll a failed producer back to. */
struct plan_mark {
    uint32_t len; uint8_t n_pdus, n_type0, n_type1, n_type2; uint8_t n_data;
    uint64_t cce0, cce1; unsigned n_tb; uint32_t arena_used;
    /* The UL_DCI message and the downlink map: a producer that fails
     * after it took PRBs gives them back with everything else. */
    uint32_t ul_dci_len; uint8_t ul_dci_n_pdus;
    struct gnb_prb_grid dl;
};

/* ---- the UE record (§2.3): the verified core structures plus the plan's ---- */
enum plan_ue_state { PLAN_UE_CONNECTED = 1, PLAN_UE_DEDICATED = 2 };
struct plan_sdu {
    uint8_t  used, lcid, drb_id;
    uint8_t  preformed;          /* an RLC PDU as given, not an SDU RLC forms from */
    uint32_t len, off;           /* off: bytes RLC already took (segmentation) */
    uint32_t seq;                /* arrival order: a channel's SDUs leave in it */
    uint32_t arr_ms;             /* arrival on the cell clock (gnb_cell now_ms): the
                                  * oldest queued one is the head-of-line packet */
    uint32_t at;                 /* its bytes: the UE's sdu_pool from here */
};
struct plan_lc {
    uint8_t  used, lcid, drb_id, is_srb;
    /* no entity pointer: the RLC entity is the binding's (plan_ops.rlc),
     * reached by ue_id and lcid only */
    uint8_t  status_pending;     /* an RLC STATUS PDU is due (TS 38.322 5.3.4) */
    uint8_t  sst, sd_present;    /* the DRB's S-NSSAI (F1AP DRB Information), sst 0 = none */
    uint32_t sd;
    uint64_t prio_until;         /* a controlled priority's end (absolute slot), 0 none */
};
struct plan_ce { uint8_t used; uint16_t lcid; uint8_t len; uint8_t body[8]; };
struct plan_uex {
    uint8_t  used;
    uint8_t  st;                 /* enum plan_ue_state */
    uint32_t ue_id; uint8_t ue_id_bound;
    uint8_t  crid[6], crid_valid;
    struct plan_lc lc[PLAN_MAX_LC];
    struct plan_sdu sdu[PLAN_SDU_Q]; unsigned sdu_head; /* any free entry; order is `seq` */
    unsigned sdu_n;              /* entries in use: the per-slot passes skip an empty queue */
    uint8_t  sdu_pool[PLAN_SDU_POOL_BYTES];   /* the queued SDUs' bytes, packed */
    uint32_t sdu_pool_tail;                   /* first byte no SDU was placed at */
    uint32_t sdu_seq;            /* the next SDU's arrival number */
    struct plan_ce ce[PLAN_MAX_CE];
    uint64_t last_rlc_tick_ms;
    uint64_t last_active_abs;
    /* N_TA in Tc (TS 38.213 4.2): from the RAR's T_A, moved by each
     * Timing Advance Command; the previous value too, since the UE takes a
     * command up at a slot of its own (4.2: n + k + 1) - a PUSCH is
     * timed for the larger of the two until the next command. */
    int64_t  n_ta_tc, n_ta_prev_tc;
    /* The UE's timeAlignmentTimer (TS 38.321 5.2) as the gNB can know it:
     * started from the slot of the RAR, restarted from the slot of each
     * block carrying a Timing Advance Command the UE acknowledged (it
     * restarts the timer when it receives the command). ta_ce_pids: the DL
     * HARQ processes whose block carries one, still unresolved. */
    uint64_t tat_start_abs;
    uint16_t ta_ce_lcid;
    uint32_t ta_ce_pids;
    /* The Differential Koffset MAC CE (TS 38.321 6.1.3.57): the eLCID it is
     * queued under, the processes whose block carries it, the value it
     * carries, and the value in force with the slot it applies from -
     * the first after the block's HARQ-ACK slot plus three subframes
     * (TS 38.213 4.2). koff_apply_abs 0: the cell's K_offset. */
    uint16_t koff_ce_lcid; uint32_t koff_ce_pids; uint8_t koff_pending, koff_diff; uint64_t koff_apply_abs;
    /* The UE's Timing Advance Report (TS 38.321 6.1.3.56): slots of 15 kHz, and when. */
    uint16_t ta_report_slots; uint8_t ta_reported; uint64_t ta_report_abs;
    struct gnb_meas_gap gap;     /* the UE's measurement gaps (plan_ue_meas_gap) */
    /* The uplink bandwidth part the UE is in and the one it has been told
     * to move to (TS 38.213 12): while they differ the next grant carries
     * the indicator, and the UE changes part in that grant's own slot. */
    uint8_t  ul_bwp_idx, ul_bwp_want;
    uint64_t ul_bwp_from_abs;    /* the slot the UE has the new part from */
    /* TDD-UL-DL-ConfigDedicated (plan_ue_tdd, TS 38.213 11.1): for each
     * slot of the pattern's period, whether the UE has a slot
     * configuration for it and the downlink first and uplink last symbols
     * it gives. */
    uint8_t  tdd_set[GNB_MAX_SLOTS_PER_FRAME];
    uint8_t  tdd_dl[GNB_MAX_SLOTS_PER_FRAME];
    uint8_t  tdd_ul[GNB_MAX_SLOTS_PER_FRAME];
    uint8_t  msg4_pending; uint8_t msg4_rrc[512]; uint16_t msg4_rrc_len; uint64_t msg4_abs; uint8_t msg4_k1;
    uint64_t msg4_fb_abs;        /* the Msg4 HARQ-ACK slot, kept until it passes; 0 none */
    /* Contention-free random access (plan_ue_cfra): the preamble this UE
     * answers on (PLAN_CFRA_NONE none), the SS/PBCH index and PRACH mask
     * index naming its occasion, and whether a PDCCH order is still due. */
    uint8_t  cfra_preamble, cfra_ssb, cfra_mask, cfra_order;
    /* The contention-free resource is a beam failure recovery's
     * (TS 38.321 5.17), and the recovery waits for a PDCCH addressed to
     * the UE's C-RNTI. */
    uint8_t  cfra_bfr;
    uint8_t  bfr_pending;
    /* The slot (absolute + 1; 0 none) of the UE's last PDSCH: with one
     * CORESET pool it expects no two of its PDSCHs overlapping in time
     * (TS 38.214 5.1), and with K0 = 0 two in one slot always do. */
    uint64_t pdsch_slot1;
    /* The configured uplink grant of TS 38.321 5.8.2 (plan_ue_cg), and the
     * slot the UE applies it from; period_slots 0: none. */
    struct plan_ue_cg cg;
    uint64_t cg_from_abs;
    /* Type 2 (TS 38.321 5.8.2): the CS-RNTI its activation and release
     * PDCCH carry, and which of the two is still to go out (0 none,
     * 1 activation, 2 release). */
    uint16_t cg_cs_rnti;
    uint8_t  cg_pending;
    /* Measurement resources an RRCReconfiguration gave the UE, waiting
     * for the slot it applies them in (plan_ue_res). */
    struct plan_ue_res res;
    uint64_t res_from_abs;
    uint8_t  res_pending;
    /* The semi-persistent downlink assignment of TS 38.321 5.8.1
     * (plan_ue_sps): the configuration, the CS-RNTI its activation and
     * release carry, which of the two is still to go out, and the slot the
     * UE has it from (period_slots 0: none). */
    struct plan_ue_sps sps;
    uint16_t sps_cs_rnti;
    uint8_t  sps_pending;
    uint64_t sps_from_abs;
    struct plan_ue_kpi kpi;      /* what the scheduler measured for the UE (plan_ue_kpi) */
};

/* ---- random access (§2.5) ------------------------------------------------- */
enum plan_ra_state {
    PLAN_RA_PREAMBLE = 1,        /* detected, RAR slot chosen              */
    PLAN_RA_RAR_SENT,            /* RAR built, Msg3 reception armed         */
    PLAN_RA_MSG3_RETX,           /* Msg3 CRC failed, retransmission due     */
    PLAN_RA_MSG3_OK,             /* Msg3 decoded, waiting for the CU's Msg4 */
    PLAN_RA_MSG4_SENT,           /* Msg4 built; the UE record carries on    */
};
struct plan_ra {
    uint8_t  used, st;
    uint8_t  cfra;               /* contention-free: the preamble is this UE's own */
    uint16_t tc_rnti, ra_rnti;
    uint8_t  preamble, symbol, fdm;
    uint16_t ta;
    uint64_t msg1_abs, rar_abs, msg3_abs;
    uint16_t m3_rb_start, m3_rb_size; uint8_t m3_mcs, m3_k2, m3_row, m3_retx;
    uint8_t  bi;
    uint64_t deadline_abs;       /* contention resolution (TS 38.321 5.1.5) */
    uint8_t  crid_valid;         /* its Msg3 carried the UE's identity (the UE record keeps it) */
};

/* ---- transport block assembly (plan_tb.c) --------------------------------------- */
/* The MAC SDUs and CEs one downlink transport block carries (TS 38.321 6.1.2). */
#define PLAN_TB_MAX_ELEMS 24u
struct plan_tb {
    struct plan *p;
    struct gnb_ue_ctx *u;
    struct plan_uex *x;
    uint64_t now_ms;
    uint8_t  served[PLAN_MAX_LC];     /* channels already multiplexed this TB */
    uint8_t  scratch[PLAN_ARENA_BYTES];
    uint32_t scratch_used;
    struct plan_mac_sdu el[PLAN_TB_MAX_ELEMS]; uint32_t n_el;
    uint32_t bytes;                   /* subheaders + payloads so far */
    uint32_t budget;
    /* consumption to apply once the TB is on the air */
    struct plan_tb_take { uint8_t sdu_idx; uint32_t consumed; int last; } take[PLAN_TB_MAX_ELEMS]; uint32_t n_take;
    uint8_t  ce_used[PLAN_MAX_CE];
    uint8_t  ta_ce;                   /* the block carries a Timing Advance Command */
    uint8_t  koff_ce;                 /* ... a Differential Koffset MAC CE */
    uint8_t  status_done[PLAN_MAX_LC];
    uint8_t  lc_bytes_lcid[PLAN_TB_MAX_ELEMS]; uint32_t lc_bytes[PLAN_TB_MAX_ELEMS]; uint32_t n_lc_bytes;
};
/* A block for this UE, begun empty at the plan's current time. */
void plan_tb_begin(struct plan_tb *w, struct plan *p, struct gnb_ue_ctx *u, struct plan_uex *x);
/* Builds the UE's transport block under `budget` bytes; returns its length. */
uint32_t plan_tb_assemble(struct plan_tb *w, uint32_t budget, uint8_t *tb, uint32_t cap);
/* Apply what the block took: SDUs consumed, CEs sent, status served, buckets debited. */
void plan_tb_commit(struct plan_tb *w, struct gnb_cell_ue *e);

/* ---- paging (plan_paging.c) -------------------------------------------------- */
#define PLAN_PAGING_POS      16u   /* paging occasions pending at once          */
#define PLAN_PAGING_RECS     PLAN_PAGING_MAX_RECORDS   /* maxNrofPageRec (TS 38.331 6.4) */
#define PLAN_PO_MO_MAX       (GNB_RADIO_MAX_SSB * 4u) /* S*X monitoring occasions */
#define PLAN_PAGING_PDU_BYTES 512u /* one Paging message (32 records under 256)  */
struct plan_page { uint16_t ue_id, drx_rf; struct plan_paging_record rec; };
struct plan_po {
    uint8_t  used, failed;
    uint8_t  short_msg;              /* the Short Message it carries, 0 none */
    uint8_t  n_mo;
    uint64_t mo[PLAN_PO_MO_MAX];     /* its PDCCH monitoring occasions, absolute slots */
    uint8_t  sent[PLAN_PO_MO_MAX];
    unsigned n;
    struct plan_page page[PLAN_PAGING_RECS];
    uint32_t pdu_len;                /* the message, formed at the first occasion */
    uint8_t  pdu[PLAN_PAGING_PDU_BYTES];
};

/* ---- the plan --------------------------------------------------------------- */
struct plan {
    struct plan_cfg cfg;
    struct gnb_ctx *ctx;         /* cfg.ctx, else the initialising thread's */
    struct plan_ops ops;
    /* clock */
    uint64_t live;               /* absolute live slot, monotonic          */
    uint64_t next_target;        /* the next slot the pass will run for    */
    uint16_t spf;                /* slots per frame of the numerology      */
    uint8_t  aligned;
    /* state */
    struct gnb_cell sched;       /* HARQ, demand, link, QoS, DRX, PUCCH pool */
    struct plan_uex uex[GNB_SCHED_MAX_UES];
    struct gnb_harq_store harq_store;   /* the cell's downlink HARQ blocks (plan_start .. plan_fini) */
    /* Moves at each pass and when UE resources apply: a slot's periodic
     * candidates (plan_slot.per) built before it are rebuilt. They are
     * used inside a pass only (in_pass): between passes the configuration
     * changes through the API. */
    uint64_t per_gen;
    uint8_t  in_pass;
    /* The UE of each bound ue_id: an open-addressed table of uex index + 1
     * (PLAN_ID_DEAD a removed entry), probed from the id's hash. */
    uint16_t id_index[PLAN_ID_SLOTS];
    struct plan_ra ra[PLAN_MAX_RA];
    struct plan_slot slots[PLAN_RING];
    struct mac_ra_load ra_load;
    struct plan_po po[PLAN_PAGING_POS];
    /* The Short Message being sent (plan_paging_short_message): its bits
     * and the paging frames whose occasions carry it, [from, end). */
    uint8_t  sm_bits;
    uint64_t sm_from_frame, sm_end_frame;
    /* The PRB ceiling for UE data (plan_prb_ceiling_set): 0 none; its end. */
    uint16_t prb_ceiling;
    uint64_t prb_ceiling_until;
    /* How far behind the live slot the PHY's uplink indications (CRC,
     * UCI) arrive, as observed: the largest live - indicated slot so
     * far. The missing-acknowledgement judgement waits at least this
     * long past the feedback slot (measured on the OAI PNF: 6-7 slots). */
    uint8_t  ind_lag_max;
    /* The RRM slice policy of the slot being planned, per direction: the
     * PRB counts per entry and the entries with demand (plan_dl_service
     * / plan_ul_service fill them before serving UEs). */
    struct gnb_slice_prb slice_dl[GNB_SLICE_MAX], slice_ul[GNB_SLICE_MAX];
    struct gnb_prb_slice_view slice_view_dl, slice_view_ul;
    struct plan_stats st;
    /* The thread every `struct plan *` call belongs on (plan.h); calls
     * from others are refused and counted here. */
    pthread_t owner;
    _Atomic uint64_t foreign;
    /* What other threads read: copied under snap_mu, which the owner only
     * tries at the end of a slot (a reader copying keeps the previous
     * slot's for one more: the plan never waits) and readers take. */
    pthread_mutex_t snap_mu;
    struct plan_stats snap;
    uint64_t snap_live;
    unsigned snap_ues;
    uint16_t snap_prb_ceiling;
    uint32_t policy_gen;         /* the policy install the core's copies follow */
    uint8_t  running;            /* initialised and not finished */
};

/* Plans initialised and not finished (the cell and radio profile they run
 * on cannot be replaced). */
unsigned plan_running(void);
/* 1 when the caller is not the plan's thread: the call is refused and
 * counted (plan.h, Threading). */
int plan_foreign(const struct plan *p, const char *fn);
#define PLAN_OWNER(p, ret) do { if (plan_foreign((p), __func__)) return ret; } while (0)
#define PLAN_OWNER_VOID(p) do { if (plan_foreign((p), __func__)) return; } while (0)
/* The logical channel's cached RLC entity is no longer valid (replaced,
 * re-established, released); purge also drops what the plan queues for it. */
void plan_lc_forget(struct plan *p, uint32_t ue_id, uint8_t lcid, int purge);

/* The RRM slice entry of a UE (its DRBs' S-NSSAI against the policy in
 * force), GNB_SLICE_NONE without one. */
uint8_t plan_slice_of(const struct plan *p, const struct gnb_ue_ctx *u);

/* ---- shared helpers ----------------------------------------------------------- */
static inline uint16_t plan_sfn_of(const struct plan *p, uint64_t abs) { return (uint16_t)((abs / p->spf) % 1024u); }
/* The absolute slot of (sfn, slot) nearest the live slot (the SFN wraps
 * every 1024 frames, TS 38.211 4.3.1). */
static inline uint64_t plan_abs_of(const struct plan *p, uint16_t sfn, uint16_t slot)
{
    const int64_t fr = (int64_t)(p->live / p->spf);
    int64_t d = ((int64_t)sfn - fr % 1024) % 1024;
    if (d > 512) d -= 1024; else if (d < -512) d += 1024;
    return (uint64_t)(fr + d) * p->spf + slot;
}
static inline uint16_t plan_slot_of(const struct plan *p, uint64_t abs) { return (uint16_t)(abs % p->spf); }
static inline uint64_t plan_ms_to_slots(const struct plan *p, uint32_t ms) { return (uint64_t)ms << p->cfg.cell->scs_common; }
static inline uint64_t plan_abs_ms(const struct plan *p, uint64_t abs) { return abs >> p->cfg.cell->scs_common; }

/* Whether the slot carries the uplink. On paired spectrum it is true of
 * every slot ("frame structure type 2 is applicable to TDD", TS 38.211
 * 4.1); under TDD it is the pattern's, and a flexible (special) slot is
 * not - it carries a downlink part, a guard period and a short uplink
 * part, and a full-slot PUSCH fits in none of them. */
static inline int plan_slot_is_ul(const struct plan *p, const struct plan_slot *s)
{
    return gnb_slot_is_ul(p->cfg.cell, (uint16_t)s->slot);
}
/* Whether any uplink is received in the slot: an uplink slot, or a
 * flexible (special) slot, whose last symbols are uplink and carry the
 * PRACH occasions and short PUCCHs the plan books there. */
static inline int plan_slot_any_ul(const struct plan *p, const struct plan_slot *s)
{
    return plan_slot_is_ul(p, s) ||
           gnb_slot_direction(p->cfg.cell, (uint16_t)s->slot) == GNB_SLOT_FLEXIBLE;
}
/* The symbols of a slot as one UE has them: the cell's pattern, with the
 * flexible ones its TDD-UL-DL-ConfigDedicated takes (TS 38.213 11.1). A
 * UE without a slot configuration for the slot has the pattern's. */
static inline uint8_t plan_ue_dl_symbols(const struct plan *p, const struct plan_uex *x, uint16_t slot)
{
    const uint16_t per = p->cfg.cell->slots_per_period;
    if (x && per && x->tdd_set[slot % per]) return x->tdd_dl[slot % per];
    return gnb_slot_dl_symbols(p->cfg.cell, slot);
}
static inline uint8_t plan_ue_ul_symbols(const struct plan *p, const struct plan_uex *x, uint16_t slot)
{
    const uint16_t per = p->cfg.cell->slots_per_period;
    if (x && per && x->tdd_set[slot % per]) return x->tdd_ul[slot % per];
    return gnb_slot_ul_symbols(p->cfg.cell, slot);
}
/* N_TA of a RAR's timing advance command T_A (0..3846), in Tc.
 * SPEC[TS 38.213 4.2]: "by index values of" ... "= 0, 1, 2, ..., 3846, where an amount of the time alignment for the TAG with SCS of"
 * N_TA = T_A * 16 * 64 / 2^mu. */
static inline int64_t plan_n_ta_of_rar(const struct plan *p, uint16_t ta)
{
    return (int64_t)ta * 16 * 64 / (int64_t)(1u << p->cfg.cell->scs_common);
}
/* The bytes of a queued SDU. */
static inline uint8_t *plan_sdu_bytes(struct plan_uex *x, const struct plan_sdu *s) { return x->sdu_pool + s->at; }

/* The RLC and MAC bindings. */
#define PLAN_RLC(p) ((p)->ops.rlc)
#define PLAN_MAC(p) ((p)->ops.mac)

/* ---- plan_slot.c ---------------------------------------------------------------- */
struct plan_slot *plan_slot_get(struct plan *p, uint64_t abs);          /* create (planned) or find */
struct plan_slot *plan_slot_peek(struct plan *p, uint64_t abs);         /* find only */
void plan_slot_mark(const struct plan_slot *s, struct plan_mark *m);
void plan_slot_rollback(struct plan_slot *s, const struct plan_mark *m);
int  plan_slot_dci_common(struct plan *p, struct plan_slot *s);         /* a CORESET#0 CSS candidate, or -1 */
int  plan_slot_dci_uss(struct plan *p, struct plan_slot *s, uint16_t rnti, uint8_t *L_out);
void plan_slot_dci_release(struct plan_slot *s, unsigned coreset, int cce, uint8_t L);
int  plan_slot_tb_open(struct plan_slot *s, uint8_t **buf, uint32_t *cap); /* pdu_index or -1 */
void plan_slot_tb_commit(struct plan_slot *s, uint32_t len, uint16_t pdu_index);
uint32_t plan_slot_tb_room(const struct plan_slot *s);
void plan_slot_ul_plan(struct plan *p, struct plan_slot *s);            /* fixed UL occupants */
int  plan_slot_book_pusch(struct plan *p, struct plan_slot *s, const struct plan_pusch *b);
int  plan_slot_book_pucch(struct plan *p, struct plan_slot *s, const struct pucch_grant *g, int harq);
int  plan_slot_book_srs(struct plan *p, struct plan_slot *s, const struct plan_srs_rx *r);
uint16_t plan_slot_dl_sym(const struct plan *p, const struct plan_slot *s);   /* the slot's PDSCH row symbols */
int      plan_slot_carries_pdsch(const struct plan *p, uint16_t slot);         /* downlink, or special with a row */
int      plan_cell_carries_pdsch(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, uint16_t slot);
uint16_t plan_ul_data_sym(const struct plan *p);
void plan_slot_emit(struct plan *p, struct plan_slot *s);
void plan_slot_expire(struct plan *p);
/* The PRBs [*lo, *hi) of a transmission of the UE's slice narrowed to the
 * slice's RB segment in that direction (RRMPolicyRBAlloc), when it has one. */
void plan_slice_segment(const struct plan *p, uint8_t slice, int ul, uint16_t *lo, uint16_t *hi);
/* The slot's slice view in direction `ul` (0 DL, 1 UL): the policy's PRB
 * counts on a grid of n_prb and the entries with a UE among the `n` of
 * `order` (the UEs with demand now). */
void plan_slice_view_fill(struct plan *p, int ul, uint16_t n_prb, const uint16_t *order, unsigned n);

/* ---- plan_cfgcheck.c ------------------------------------------------------------ */
/* The findings of plan_config_check for these structures. */
unsigned plan_cfg_findings(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r,
                           const struct gnb_sched_policy *pol, uint8_t slot_advance);

/* ---- plan_ue.c ------------------------------------------------------------------ */
struct gnb_ue_ctx *plan_ue_by_rnti(struct plan *p, uint16_t rnti);
struct gnb_ue_ctx *plan_ue_by_id(struct plan *p, uint32_t ue_id);
/* Bind / drop uex index i's ue_id in the index. */
void plan_ue_id_bind(struct plan *p, unsigned i, uint32_t ue_id);
void plan_ue_id_drop(struct plan *p, unsigned i);
struct plan_uex   *plan_uex_of(struct plan *p, const struct gnb_ue_ctx *u);
struct gnb_cell_ue *plan_cue_of(struct plan *p, const struct gnb_ue_ctx *u);
struct gnb_ue_ctx *plan_ue_create(struct plan *p, uint16_t rnti);
void plan_ue_destroy(struct plan *p, struct gnb_ue_ctx *u);
int  plan_ue_has_dl(struct plan *p, struct gnb_ue_ctx *u);
uint32_t plan_ue_dl_pending(struct plan *p, struct gnb_ue_ctx *u, int *any_srb);
void plan_ue_rlc_tick(struct plan *p, struct gnb_ue_ctx *u, uint64_t now_ms);
void plan_ue_queue_ce(struct plan *p, struct gnb_ue_ctx *u, uint16_t lcid, const uint8_t *body, uint8_t len);
void plan_ue_expire(struct plan *p);
void plan_harq_expire(struct plan *p);   /* HARQ-ACK slots that passed without UCI */
/* plan_ue.c and plan_ue_events.c share these; nothing else calls them. */
void lc_init(struct plan_lc *lc, uint8_t lcid, int srb);
void ue_deliver(struct plan *p, struct plan_uex *x, struct plan_lc *lc, const struct plan_rlc_rx *rx);
void ue_ta_command(struct plan *p, struct gnb_ue_ctx *u, uint8_t ta_cmd);   /* a TA Command MAC CE, queued */
void dl_process_resolved(struct plan *p, struct gnb_ue_ctx *u, int pid, int ack);
void plan_note_indication(struct plan *p, uint16_t sfn, uint16_t slot); /* an uplink indication's slot */
/* The UE's entity mode on a channel (PLAN_RLC_NONE when the UE has no F1
 * identity yet or no entity). */
int plan_rlc_mode_of(const struct plan *p, const struct plan_uex *x, uint8_t lcid);
/* The queued SDUs (preformed or not) of one logical channel, in arrival
 * order: their indices in x->sdu. */
unsigned plan_lc_queue(const struct plan_uex *x, uint8_t lcid, int preformed, uint8_t *idx);
/* The PUCCH TPC field for the UE's next DCI format 1_0 / 1_1 (TS 38.213
 * 7.2.1), and its bookkeeping once that DCI went out; the same for the
 * PUSCH field of DCI format 0_0 / 0_1 (7.1.1). */
uint8_t plan_pucch_tpc(struct plan *p, const struct gnb_ue_ctx *u);
void plan_pucch_tpc_sent(struct plan *p, struct gnb_ue_ctx *u, uint8_t field);
uint8_t plan_pusch_tpc(struct plan *p, const struct gnb_ue_ctx *u);
void plan_pusch_tpc_sent(struct plan *p, struct gnb_ue_ctx *u, uint8_t field);

/* ---- plan_ra.c ------------------------------------------------------------------ */
void plan_ra_service(struct plan *p, struct plan_slot *s);              /* RARs and Msg4s due in s */
void plan_ra_msg3_retx(struct plan *p, struct plan_slot *s, uint8_t row, uint8_t k2, uint8_t pusch_slot);
void plan_ra_expire(struct plan *p);
struct plan_ra *plan_ra_by_tc(struct plan *p, uint16_t tc_rnti);
/* An attempt that ends: its temporary C-RNTI and, unless a UE record took
 * it over, the format-0 PUCCH shift reserved for it. */
void plan_ra_drop(struct plan *p, struct plan_ra *e);
/* The first downlink slot at or after `from` that can carry a Msg4, and
 * its DCI format 1_0 k1. */
uint64_t plan_msg4_slot(struct plan *p, uint64_t from, uint8_t *k1);
/* The beam failure recovery a PDCCH to the UE's C-RNTI completes
 * (TS 38.321 5.17). */
void plan_bfr_on_dci(struct plan *p, struct gnb_ue_ctx *u);
/* The first valid PRACH occasion (0-based) of PRACH slot `abs`, or -1
 * (TS 38.213 8.1). */
struct mac_prach_cfg;
int plan_prach_first_valid(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, uint16_t spf,
                           uint64_t abs, const struct mac_prach_cfg *pc);

/* ---- plan_bcast.c / plan_paging.c ----------------------------------------------- */
void plan_bcast_service(struct plan *p, struct plan_slot *s);
void plan_paging_service(struct plan *p, struct plan_slot *s);  /* Paging in its monitoring occasions */
void plan_paging_expire(struct plan *p, uint64_t abs);          /* occasions behind `abs` */
int  plan_paging_check(const struct plan *p);                   /* 0, or -1 (logged) */

/* ---- plan_ctrl.c ---------------------------------------------------------------- */
/* Controls whose validity ended; the channels holding data flagged for the
 * order (qos backlog). Before the downlink order of a slot. */
void plan_ctrl_slot(struct plan *p, uint64_t abs);
/* The PRBs the ceiling leaves UE data in slot s, direction 0 DL / 1 UL. */
uint16_t plan_ctrl_room(const struct plan *p, const struct plan_slot *s, int ul);
/* The PRBs a UE's block may take in [wlo, whi) of the slot's grid on the
 * symbols `sym`: what is free there, within what the RRM slice policy
 * leaves the slice (gnb_slice.h) and under the PRB ceiling for UE data
 * (plan_ctrl_room). The downlink and uplink passes size their blocks on it. */
uint16_t plan_room_in_window(struct plan *p, struct plan_slot *s, int ul, uint8_t slice,
                             uint16_t wlo, uint16_t whi, uint16_t sym);

/* A configured scheduling's activation or release PDCCH (TS 38.213 10.2):
 * the semi-persistent assignment's and the type-2 configured grant's share
 * one service - the slot, the UE's PDCCH monitoring, the common candidate
 * and the rollback are the same; what differs is in the ops. */
struct plan_cs_dci_ops {
    /* 0 nothing pending, 1 an activation, 2 a release */
    uint8_t (*pending)(const struct plan_uex *x);
    /* The DCI into the slot's DL_TTI at CCE `cce`: 0, or an error (rolled back). */
    int (*build)(struct plan *p, struct plan_slot *s, const struct plan_uex *x, uint8_t cce);
    /* The PDCCH went out: the UE's record follows it, the pending flag clears, the stat counts. */
    void (*sent)(struct plan *p, struct plan_slot *s, struct gnb_ue_ctx *u, struct plan_uex *x);
};
void plan_cs_dci_service(struct plan *p, struct plan_slot *s, const struct plan_cs_dci_ops *ops);

/* ---- plan_uci.c ----------------------------------------------------------------- */
/* HARQ-ACK bits one PDSCH of this UE takes in the codebook: one per
 * configured codeword once the UE holds its PDSCH-Config (TS 38.213
 * 9.1.3.1), one before (the Msg4 carries that configuration). */
uint8_t plan_uci_harq_bits(struct plan *p, struct gnb_ue_ctx *u);
int  plan_uci_pick_k1(struct plan *p, struct gnb_ue_ctx *u, uint64_t pdsch_abs, int dci11, int fb_disabled,
                      uint8_t *dai_out, uint8_t *k1_idx_out);
int  plan_uci_book_harq(struct plan *p, struct gnb_ue_ctx *u, uint64_t fb_abs, uint8_t codebook_bits);
/* A PDSCH's acknowledgement: HARQ process `pid` expects its HARQ-ACK in
 * slot `fb` at counter DAI `dai` with `fb_bits` bits, the block keeps its
 * K1 for a retransmission, and the slot's PUCCH is booked for the
 * codebook it now holds. 0, or -1 when no PUCCH resource takes it. */
int  plan_uci_book_dl_ack(struct plan *p, struct gnb_ue_ctx *u, uint8_t pid, uint64_t fb, uint8_t k1,
                          uint8_t dai, uint8_t fb_bits);
/* The UE reports the Type-1 HARQ-ACK codebook (TS 38.213 9.1.2): the
 * cell's pdsch-HARQ-ACK-Codebook is semiStatic and the UE holds its
 * PhysicalCellGroupConfig. */
int  plan_uci_type1(struct plan *p, struct gnb_ue_ctx *u);
/* The Type-1 codebook the UE builds for slot fb from the PDSCHs pointed
 * there: its bits, and whether it is the one-PDSCH fallback of 9.1.2 (a
 * DCI 1_0 with counter DAI 1 alone). apply: place each PDSCH's bits. */
unsigned plan_uci_type1_layout(struct plan *p, struct gnb_ue_ctx *u, uint64_t fb, int apply, int *fallback);
void plan_uci_service(struct plan *p, struct plan_slot *s, struct nfapi_msg_acc *ul, int *any);
unsigned plan_uci_periodic_count(struct plan *p, struct plan_slot *s, uint16_t except_rnti);
int plan_uci_pucch_room(struct plan *p, const struct gnb_ue_ctx *u, uint64_t fb);
void plan_uci_srs_request_undo(struct plan *p, struct gnb_ue_ctx *u);
int  plan_uci_srs_request(struct plan *p, struct gnb_ue_ctx *u, uint64_t dci_abs, uint64_t pusch_abs);
/* The UE sends its periodic CSI report in slot abs. */
int  plan_uci_csi_due(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs);
/* Another UE's format-2 PUCCH in slot fb on the block u's format-2 PUCCH
 * would take: a booked one, a periodic CSI report due there, or the
 * HARQ-ACK of a semi-persistent occasion (fs may be NULL: a slot not yet
 * opened has no bookings). */
int  plan_uci_f2_others(struct plan *p, const struct plan_slot *fs, struct gnb_ue_ctx *u, uint64_t fb);
/* u's HARQ-ACK of `bits` bits in slot fb would meet another UE's PUCCH: on
 * format 2 (f2) its block, on format 0 its cyclic shifts (TS 38.211
 * 6.3.2.3 / 6.3.2.5); fs's bookings when fs is given, the PUCCHs whose slots
 * are fixed (SR occasions, CSI reports, semi-persistent occasions) always. */
int  plan_uci_clash(struct plan *p, const struct plan_slot *fs, struct gnb_ue_ctx *u, uint64_t fb, int f2, unsigned bits);
/* u's configured grant has an occasion in slot abs (TS 38.321 5.8.2). */
int  plan_cg_occasion_at(struct plan *p, const struct gnb_ue_ctx *u, uint64_t abs);
/* The dedicated measurement resources whose slot this is (plan_ue_res). */
void plan_res_apply(struct plan *p, uint64_t abs);

/* ---- plan_drx.c: the dedicated UE's DRX (sched/gnb_drx.h, TS 38.321 5.7) --------- */
void plan_drx_configure(struct plan *p, struct gnb_ue_ctx *u);             /* DRX-Config applied   */
int  plan_drx_may_schedule(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs); /* monitors the PDCCH */
void plan_active_cap_apply(struct plan *p);   /* policy max_active_ues onto the HARQ store (plan_run.c) */
void plan_drx_on_dci(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs, int new_tx);
void plan_drx_feedback(struct plan *p, struct gnb_ue_ctx *u, uint64_t fb);  /* HARQ feedback placed */
void plan_drx_dl_nack(struct plan *p, struct gnb_ue_ctx *u, int pid);
void plan_drx_ul(struct plan *p, struct gnb_ue_ctx *u, int pid, uint64_t pusch_abs);
int  plan_drx_csi_reported(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs);
/* Symbols [first, end) of slot abs overlap one of the UE's measurement gaps. */
int  plan_gap(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs, unsigned first, unsigned end);

/* ---- plan_dl.c ------------------------------------------------------------------ */
/* The slot's downlink pass. `ded_pass`: the pass of a flexible slot that
 * serves only the UEs whose TDD-UL-DL-ConfigDedicated makes it wholly
 * downlink, with the cell's downlink row bound (TS 38.213 11.1); 0 the
 * ordinary pass, which serves every other UE. */
void plan_dl_service(struct plan *p, struct plan_slot *s, int ded_pass);
/* A downlink transmission another UE's shares its resource blocks with
 * (TS 38.214 5.1): the rectangle it holds and the DM-RS ports it uses,
 * so the partner takes a free port of the same CDM groups. */
struct plan_mu {
    uint16_t rb_start, rb_size;
    uint32_t rbg_bitmap;         /* resource allocation type 0: the groups shared */
    uint8_t  ra_type0;
    uint16_t used_ports;
    uint8_t  cdm_groups_no_data;
};

/* ---- plan_sps.c: semi-persistent downlink scheduling (TS 38.321 5.8.1) ------------ */
/* The activation and release PDCCHs of the UEs' assignments. */
void plan_sps_dci_service(struct plan *p, struct plan_slot *s);
const struct plan_ue_sps *plan_sps_due(const struct plan *p, const struct plan_uex *x, uint64_t abs);
/* The HARQ process of an occasion. */
uint8_t plan_sps_pid(const struct plan *p, const struct plan_ue_sps *sps, uint64_t abs);
/* The occasion of this slot, and a block the UE owes on a reserved process
 * retransmitted behind a CS-RNTI assignment: each 1 when it went out. */
int plan_sps_serve_ue(struct plan *p, struct plan_slot *s, struct gnb_ue_ctx *u, const struct plan_ue_sps *sps);
/* The bytes an occasion of the assignment carries (its TBS less what the
 * occasion's assembly keeps back). */
uint32_t plan_sps_capacity(struct plan *p, const struct plan_ue_sps *sps);
/* Other UEs' semi-persistent occasions in slot abs - SPS assignments
 * (ul = 0, pending ones too) or configured grants (ul = 1) - and whether
 * one meets resource blocks rb_start..+rb_size there (*overlap). */
unsigned plan_semipersistent_at(struct plan *p, const struct gnb_ue_ctx *u, uint64_t abs, int ul,
                                uint16_t rb_start, uint16_t rb_size, int *overlap);
/* The UE's next occasion carries everything it has queued in time: the
 * dynamic scheduler leaves the data to it (plan_dl.c). */
int plan_sps_holds(struct plan *p, struct gnb_ue_ctx *u, struct plan_uex *x, uint64_t abs);
int plan_sps_retx_ue(struct plan *p, struct plan_slot *s, struct gnb_ue_ctx *u, struct plan_uex *x);

/* ---- plan_cg.c: configured uplink grants (TS 38.321 5.8.2) -------------------------- */
void plan_cg_service(struct plan *p, struct plan_slot *s);
/* The activation and release PDCCHs of a type-2 grant (TS 38.213 10.2). */
void plan_cg_dci_service(struct plan *p, struct plan_slot *s);

/* ---- plan_ul.c ------------------------------------------------------------------ */
void plan_ul_service(struct plan *p, struct plan_slot *s);
void plan_ul_rx_service(struct plan *p, struct plan_slot *s);          /* the slot's UL_TTI */
/* A DCI in absolute slot dci_abs whose PDCCH ends with symbol
 * pdcch_last_sym, scheduling a PUSCH K2 slots later, leaves the UE its
 * PUSCH preparation time (TS 38.214 6.4) at timing advance n_ta_tc. */
int plan_pusch_prep_ok(const struct plan *p, int64_t n_ta_tc, uint64_t dci_abs, uint8_t pdcch_last_sym, unsigned k2);
/* A slot carrying the SS/PBCH block and SIB1 (plan_bcast.c): SIB1 holds CORESET#0's blocks there. */
int plan_bcast_is_broadcast_slot(const struct plan *p, uint64_t abs);

/* ---- non-terrestrial offsets (TS 38.213 4.2) -----------------------------------
 * K_offset,cell and k_mac are given in slots of 15 kHz (SIB19); in this
 * cell's slots that is 2^mu per unit. plan_koffset_ue_slots is the K_offset
 * a UE applies to a slot it is scheduled at from a DCI in slot dci_abs: the
 * cell's less the Differential Koffset MAC CE it holds by then, and the
 * cell's for a TC-RNTI grant (plan_ue.c). */
static inline uint32_t plan_koffset_cell_slots(const struct plan *p)
{
    return (uint32_t)p->cfg.cell->ntn_koffset_cell << p->cfg.cell->scs_common;
}
static inline uint32_t plan_kmac_slots(const struct plan *p)
{
    return (uint32_t)p->cfg.cell->ntn_kmac << p->cfg.cell->scs_common;
}
uint32_t plan_koffset_ue_slots(struct plan *p, const struct gnb_ue_ctx *u, uint64_t dci_abs);

/* ---- plan_tdd.c: the shape of the TDD slots (TS 38.213 11.1) ------------------------ */
/* The most downlink symbols any UE has in the slot (the pattern's, or a
 * slot configuration's), which is how much of a flexible slot the plan
 * leaves free for a PDSCH. */
uint8_t plan_tdd_dl_symbols_max(const struct plan *p, uint16_t slot);
/* Whether any UE's slot configuration makes the slot wholly downlink or
 * wholly uplink while the pattern leaves it flexible. */
int plan_tdd_any_dl(const struct plan *p, uint16_t slot);
/* Whether the configured PUSCH fits the uplink symbols the UE has. */
int plan_tdd_pusch_fits(const struct plan *p, const struct plan_uex *x, uint16_t slot);
/* The slot format indication due in this slot (TS 38.213 11.1.1). */
void plan_sfi_service(struct plan *p, struct plan_slot *s);

#endif /* GNB_PLAN_INTERNAL_H */
