/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_pucch.h - PUCCH resource allocation (TS 38.213 §9.2 and its
 * sub-clauses, cited individually at the code that relies on each;
 * TS 38.211 §6.3.2.1: "The physical uplink control channel supports
 * multiple formats as shown in Table 6.3.2.1-1"). The scheduler must reserve and place PUCCH
 * resources to receive UCI: HARQ-ACK for each PDSCH (K1 slots later),
 * periodic Scheduling Requests, and periodic CSI reports.
 *
 * Two regimes, exactly as the UE applies them:
 *  - COMMON (TS 38.213 §9.2.1): "If a UE does not have dedicated PUCCH
 *    resource configuration, provided by PUCCH-ResourceSet in
 *    PUCCH-Config, a PUCCH resource set is provided by
 *    pucch-ResourceCommon through an index to a row of Table 9.2.1-1".
 *    That is the HARQ-ACK of Msg4 itself, where the resource is
 *    derived from pucch-ResourceCommon (one ROW of Table 9.2.1-1, chosen
 *    by SIB1) and r_PUCCH = floor(2*n_CCE/N_CCE) + 2*PRI, which selects
 *    the PRB / cyclic shift / hop within that row.
 *  - DEDICATED (section 9.2.3): once RRCSetup's pucch-Config applies,
 *    HARQ-ACK <= 2 bits uses resource set 0; SR uses its configured
 *    resource at the sr periodicity/offset. This cell's RRCSetup builder
 *    (odu/internal/sib/rrcsetup.go) puts ONE format-0 resource in set 0
 *    and uses the same resource for SR; the pool mirrors it.
 */
#ifndef GNB_PUCCH_H
#define GNB_PUCCH_H

#include "sched/gnb_radio_cfg.h"
#include "common/gnb_capacity.h"
/* For MAC_SC_PER_PRB: the cyclic-shift count is derived from the
 * resource block, not written as a literal. Header-only, no cycle --
 * mac_tbs.h includes nothing but stdint.h. */
#include "mac/mac_tbs.h"
/* TS 38.211 Table 6.3.2.4.1-1, generated: the orthogonal sequences of a
 * PUCCH format 1 by its length. */
#include "sched/gnb_pucch_f1_occ.gen.h"
/* TS 38.211 Table 6.4.1.3.3.2-1, generated: the DM-RS symbols of a PUCCH
 * format 3 or 4. */
#include "sched/gnb_pucch_f3_dmrs.gen.h"

#include <stdint.h>

enum pucch_format { PUCCH_F0 = 0, PUCCH_F1, PUCCH_F2, PUCCH_F3, PUCCH_F4 };

struct pucch_res {
    uint8_t  used;
    uint16_t rnti;            /* the (temporary) C-RNTI holding it        */
    uint8_t  format;
    uint16_t prb;             /* PRB index within the BWP                 */
    uint8_t  start_sym, n_sym;
    uint8_t  init_cs;         /* initial cyclic shift (F0/F1)             */
    uint8_t  occ;             /* time-domain OCC index (F1)               */
    uint8_t  freq_hop;        /* intra-slot frequency hopping             */
    uint16_t second_hop_prb;  /* PRB of the second hop                    */
    uint16_t sr_offset;       /* the UE's SR occasion within the SR period */
};

/* One PUCCH transmission the scheduler placed for a future slot. */
struct pucch_grant {
    int      valid;
    uint16_t rnti;
    uint8_t  format;
    uint16_t prb;
    uint8_t  freq_hop;
    uint16_t second_hop_prb;
    uint8_t  init_cs;
    uint8_t  occ;             /* time-domain OCC index (F1)               */
    uint8_t  start_sym, n_sym;
    uint16_t sfn; uint8_t slot;
    uint8_t  n_harq_bits;     /* HARQ-ACK payload size                    */
    uint8_t  sr;              /* carries an SR opportunity                */
    uint8_t  csi;             /* carries a CSI report                     */
    uint16_t n_prb;           /* nrofPRBs of a format-2 resource; 0 = one */
    /* The resource is the common set of SIB1 (TS 38.213 Table 9.2.1-1),
     * which lives in the initial uplink bandwidth part; a dedicated
     * resource is in the UE's own part (TS 38.331 BWP-UplinkDedicated). */
    uint8_t  common;
};

/* Size of the PUCCH resource pool: the common resources at the low
 * indices, plus one dedicated resource for every UE the cell will
 * admit. DERIVED from GNB_MAX_UES rather than written as a literal --
 * it was 64 against a GNB_MAX_UES of 64 with one common entry, so
 * dedicated allocation ran 1..63 and the 64th admitted UE could never
 * be given a scheduling-request resource. */
/* Resources reserved at the low indices for the COMMON set -- the one
 * TS 38.213 9.2.1 provides when "a UE does not have dedicated PUCCH
 * resource configuration, provided by PUCCH-ResourceSet in
 * PUCCH-Config", i.e. the HARQ-ACK of Msg4. */
#define PUCCH_COMMON_RES 1u
#define PUCCH_MAX_RES    (GNB_MAX_UES + PUCCH_COMMON_RES)

/* The UE's dedicated SR / HARQ-ACK and CSI resources are READ from the
 * active radio configuration, not defined here.
 *
 * They used to be constants mirroring odu/internal/sib/rrcsetup.go by
 * hand. Two copies of the same value is the shape of a silent bug: the
 * scheduler arms a reception on one PRB while the RRCSetup tells the UE
 * to transmit on another, and it presents as a UE that never reports --
 * which is exactly how the CQI and HARQ-ACK failures in this stack
 * appeared. The RRC layer owns them and pushes them down
 * (gnb_radio_cfg_set); everything here consumes that one copy. */
#define PUCCH_DED_PRB        (gnb_radio_cfg_active()->pucch_ded_prb)
/* The format of the dedicated resource of set 0 and its symbols. */
#define PUCCH_DED_FORMAT     (gnb_radio_cfg_active()->pucch_ded_format)
/* The PRBs of the dedicated format-0 pool (gnb_radio_cfg.pucch_ded_nrof_prb). */
#define PUCCH_DED_NPRB       (gnb_radio_cfg_active()->pucch_ded_nrof_prb ? gnb_radio_cfg_active()->pucch_ded_nrof_prb : 1u)
#define PUCCH_DED_NSYM       (gnb_radio_cfg_active()->pucch_ded_num_symbols)
/* The orthogonal sequences a format-1 resource of `n_symbols` symbols
 * carries without intra-slot frequency hopping (TS 38.211 Table
 * 6.3.2.4.1-1, generated); 0 when the length is not the table's. */
unsigned gnb_pucch_f1_occ_count(uint8_t n_symbols);
/* The symbols of a format-3 (or format-4) PUCCH of `n_symbols` that carry
 * UCI: its length less the DM-RS symbols of TS 38.211 Table 6.4.1.3.3.2-1
 * (generated); 0 when the length is not the table's. */
unsigned gnb_pucch_f3_uci_symbols(uint8_t n_symbols, int add_dmrs, int hopping);
/* Whether `n` is 2^a2 3^a3 5^a5, the resource-block counts a DFT-s-OFDM
 * PUCCH may use (TS 38.213 9.2.5.2 for format 3). */
int gnb_pucch_prbs_dft_ok(uint16_t n);
/* The time-domain OCC index the cell gave this C-RNTI's format-1
 * resource, or -1: the RRCReconfiguration must carry the same one. */
int gnb_pucch_f1_occ_of(uint16_t rnti);
int gnb_pucch_f1_cs_of(uint16_t rnti);
/* Cyclic shifts available on the dedicated format-0 resource. The UE's
 * SR/HARQ-ACK resource is distinguished from other UEs' by its cyclic
 * shift, and BOTH sides must agree on which one this UE was given: the
 * scheduler assigns it when it admits the UE (gnb_pucch_alloc_sr) and
 * the RRC builder reads it back through plan_ue_dedicated_for. It used
 * to be the C-RNTI modulo 12, which gave two UEs whose C-RNTIs differ by
 * a multiple of 12 the same shift. */
/* Cyclic shifts available to a PUCCH format 0/1 resource: one per
 * subcarrier of the resource block the base sequence spans. DERIVED
 * from MAC_SC_PER_PRB rather than written as 12, so the two cannot
 * drift apart -- TS 38.211 4.4.4.1: "A resource block is defined as
 * N^RB_sc = 12 consecutive subcarriers in the frequency domain." */
#define PUCCH_SR_CS_COUNT    MAC_SC_PER_PRB
/* The CSI report pairs the cell can give: format-2 blocks (pucch_csi_resources)
 * times the report slots of the CSI period. */
#define GNB_CSI_MAX_BLOCKS   16u
#define GNB_CSI_MAX_SLOTS    320u
/* The most format-0 PRBs a pool can need: one shift per admitted UE. */
#define PUCCH_F0_MAX_PRB     ((GNB_MAX_UES + PUCCH_SR_CS_COUNT - 1) / PUCCH_SR_CS_COUNT)
/* The longest orthogonal cover code of TS 38.211 Table 6.3.2.4.1-1
 * (the fourteen-symbol row), which bounds the pairs a format-1
 * resource block holds. */
#define PUCCH_F1_MAX_OCC     GNB_PUCCH_F1_MAX_OCC
#define PUCCH_DED_SYM        (gnb_radio_cfg_active()->pucch_ded_sym)
/* PUCCH resource 2 in the UE's pucch-Config: format 2, CSI reports. */
#define PUCCH_CSI_PRB        (gnb_radio_cfg_active()->pucch_csi_prb)
#define PUCCH_CSI_NROF_PRB   (gnb_radio_cfg_active()->pucch_csi_nrof_prb)
/* The format-2 block of a UE: a pure function of the C-RNTI, like its
 * format-0 cyclic shift, so the PUCCH-Config the UE applies and the
 * reception the scheduler arms agree by construction. The second-hop
 * PRB moves with the block. */
uint16_t gnb_pucch_f2_prb_for_rnti(uint16_t rnti);
/* The UE's periodic CSI report: a format-2 block and a report slot of the
 * period, which no other admitted UE holds together (TS 38.211 6.3.2.5:
 * format 2 separates no UEs). Given at admission - the pair the C-RNTI
 * names when it is free, else the first free one - and released with the
 * UE. 0, or -1 when every pair is held. */
int  gnb_csi_alloc(uint16_t rnti);
void gnb_csi_free(uint16_t rnti);
/* The pair the UE holds: block index and report-slot index; -1 for none. */
int  gnb_csi_pair_of(uint16_t rnti, unsigned *block, unsigned *slot_idx);
uint16_t gnb_pucch_f2_second_hop_for_rnti(uint16_t rnti);
/* TS 38.213 9.2.4: "A UE can be provided by
 * SchedulingRequestResourceConfig a set of configurations for SR in a
 * PUCCH transmission using either PUCCH format 0 or PUCCH format 1", and
 * the same clause places the occasion: "If [the periodicity] is one
 * slot, the UE expects that [the offset] = 0 and every slot is a SR
 * transmission occasion in a PUCCH", with the periodicity/offset
 * congruence below for longer periodicities (transcribed; the clause
 * states it with subscripts):
 *
 *   (n_f * N_slot^frame,mu + n_s,f - SR_OFFSET) mod SR_PERIODICITY == 0
 *
 * CAVEAT on that transcription: the sentence carrying it is the one
 * paragraph of 9.2.4 that neither pdftotext rendering of the PDF
 * recovers -- three text runs are interleaved glyph by glyph in both
 * -layout and -table output -- so it is reproduced from the surrounding
 * structure and NOT quoted. The two sentences quoted above are clean in
 * both renderings.
 *
 * The offset is DEDICATED configuration (TS 38.331
 * SchedulingRequestResourceConfig), so each UE gets its own and their
 * receptions spread across slots instead of stacking in one. The period
 * itself is the exact RRC value in gnb_radio_cfg.sr_period_slots; C has
 * no separate deployment value. */
/* TS 38.213 9.2.3: "For DCI format 1_0, the PDSCH-to-HARQ_feedback
 * timing indicator field values map to {1, 2, 3, 4, 5, 6, 7, 8} for SCS
 * configuration of PUCCH transmission" mu <= 3, "to {7, 8, 12, 16, 20,
 * 24, 28, 32} for" mu = 5 "and to {13, 16, 24, 32, 40, 48, 56, 64} for"
 * mu = 6. This cell is mu = 1, so the set is {1,...,8} and k1 = 1 + idx.
 * A cell on FR2-2 numerology would need the other two rows, here and in
 * gnb_slot_pick_k1's search bound. (The UE's dl-DataToUL-ACK list
 * applies to unicast DCI formats other than 1_0.) */
#define PUCCH_DCI10_K1_BASE  1u

struct gnb_pucch_pool {
    struct pucch_res res[PUCCH_MAX_RES];
    uint16_t bwp_rb;          /* N_BWP of the initial UL BWP              */
    uint16_t hopping_id;      /* pucch-ConfigCommon.hoppingId (or PCI)    */
    uint8_t  common_idx;      /* pucch-ResourceCommon (row of 9.2.1-1)    */
    uint8_t  n_common;        /* first dedicated pool index               */
};

/* Seed the pool: common_idx is SIB1's pucch-ResourceCommon (0..15). */
void gnb_pucch_init(struct gnb_pucch_pool *p, uint16_t bwp_rb,
                    uint16_t hopping_id, uint8_t common_idx);

/* COMMON HARQ-ACK resource (TS 38.213 9.2.1). The clause's condition
 * for using it: "If a UE does not have dedicated PUCCH resource
 * configuration, provided by PUCCH-ResourceSet in PUCCH-Config, a PUCCH
 * resource set is provided by pucch-ResourceCommon through an index to
 * a row of Table 9.2.1-1 for transmission of HARQ-ACK information on
 * PUCCH in an initial UL BWP".
 *
 * For a PDSCH scheduled by a
 * PDCCH whose first CCE is n_cce of n_cce_total, with PUCCH resource
 * indicator pri, at the PDSCH slot + k1. Used for Msg4's HARQ-ACK. */
int gnb_pucch_harq(struct gnb_pucch_pool *p, uint16_t rnti,
                   uint8_t n_cce, uint8_t n_cce_total, uint8_t pri,
                   uint8_t n_harq_bits, uint16_t pdsch_sfn, uint8_t pdsch_slot,
                   uint8_t k1, struct pucch_grant *g);

/* DEDICATED HARQ-ACK resource (TS 38.213 9.2.3, resource set 0).
 *
 * TS 38.213 9.2.3 scopes itself: "In this clause, for the purpose of
 * determining a PUCCH resource for a PUCCH transmission in a slot using
 * a PUCCH resource indicator field in a DCI format that schedules a
 * PDSCH reception, and for the purpose of determining the slot for the
 * PUCCH transmission - a UE is assumed to generate HARQ-ACK information
 * regardless of whether or not the PDSCH reception" occurred.
 *
 * The
 * UE's configured format-0 resource res_idx (from gnb_pucch_alloc_sr —
 * set 0 and SR share it in this cell's config). */
int gnb_pucch_harq_uci(struct gnb_pucch_pool *p, uint16_t rnti,
                       int res_idx, uint8_t n_harq_bits, int force_f2,
                       uint16_t sfn, uint8_t slot, struct pucch_grant *g);
int gnb_pucch_harq_dedicated(struct gnb_pucch_pool *p, uint16_t rnti,
                             int res_idx, uint8_t n_harq_bits,
                             uint16_t sfn, uint8_t slot, struct pucch_grant *g);

/* The most UCI bits a PUCCH format-2 resource of n_prb PRBs and n_sym
 * symbols carries at maxCodeRate index rate_idx: the largest O_UCI with
 * O_UCI + O_CRC <= N_PRB (N_sc^RB - 4) N_symb Q_m r (TS 38.213 9.2.5.2,
 * Q_m = 2 for format 2, r from Table 9.2.5.2-1; O_CRC per TS 38.212
 * 6.3.1.2: none up to 11 bits, 6 for 12..19, 11 from 20). 0 when the
 * arguments name no resource. */
uint16_t gnb_pucch_f2_max_uci_bits(uint16_t n_prb, uint8_t n_sym, uint8_t rate_idx);
/* The same for the resource of PUCCH resource set 1 as the radio profile
 * configures it (TS 38.213 9.2.5.2): format 2 as above; format 3 on all
 * N_sc^RB subcarriers of its PRBs over the symbols left after its DM-RS
 * (gnb_pucch_f3_uci_symbols), Q_m 1 under pi/2-BPSK; format 4 the same
 * on one PRB divided by its OCC length. 0 when the profile names no
 * resource. */
uint16_t gnb_pucch_set1_max_uci_bits(const struct gnb_radio_cfg *r);

/* The cyclic shifts, as a mask of bit (m0 + m_CS) mod PUCCH_SR_CS_COUNT,
 * a UE with initial shift m0 may send on its format-0 resource in a slot
 * where it carries n_harq_bits HARQ-ACK bits (0..2) and may have a
 * positive SR (sr): every m_CS of TS 38.213 Tables 9.2.3-3 / 9.2.3-4
 * (no or negative SR) and, with sr, Tables 9.2.5-1 / 9.2.5-2 or, without
 * HARQ-ACK, the m_CS of a positive SR alone (9.2.4). Two UEs on one PRB
 * and symbol are apart only when their masks do not meet. */
uint16_t gnb_pucch_f0_shifts(uint8_t m0, uint8_t n_harq_bits, int sr);

/* Reserve the UE's dedicated format-0 resource: the PRB and symbol of
 * the radio profile and a cyclic shift no other admitted UE holds, the
 * shifts whose HARQ-ACK-with-SR masks (harq_bits_per_pdsch bits) do not
 * meet first. The random access reserves it for the temporary C-RNTI
 * when it accepts the preamble, so the RRC builder finds it when Msg3
 * arrives; the UE record then takes the same one (a C-RNTI that holds a
 * resource gets it back). Returns a resource index, or -1 when every
 * shift is held. */
int gnb_pucch_alloc_sr(struct gnb_pucch_pool *p, uint16_t rnti, uint8_t harq_bits_per_pdsch);
/* Release whatever dedicated resource the C-RNTI holds. */
void gnb_pucch_free_rnti(struct gnb_pucch_pool *p, uint16_t rnti);

/* The cyclic shift the UE with this C-RNTI holds, or -1. Any thread:
 * the RRC builder reads it for the UE's PUCCH-Config. */
int gnb_pucch_f0_cs_of(uint16_t rnti);
/* The PRB of the UE's format-0 resource (of the pool from PUCCH_DED_PRB), -1 for none. */
int gnb_pucch_f0_prb_of(uint16_t rnti);

/* Place the SR PUCCH for its occasion. */
int gnb_pucch_sr(struct gnb_pucch_pool *p, uint16_t rnti, int res_idx,
                 uint16_t sfn, uint8_t slot, struct pucch_grant *g);

/* Is absolute slot index t an SR occasion (sr periodicity/offset)? */
/* This UE's SR offset within the period: the (rnti mod N)th
 * uplink-capable slot, so two UEs collide only once the cell has more
 * UEs than it has usable offsets. Derived from the C-RNTI because both
 * the scheduler arming the reception and the builder signalling it in
 * RRCSetup already hold it -- there is nothing to keep in step. */
/* Offsets within `period` whose slot the TDD pattern makes
 * uplink-capable, in order. An offset on a downlink slot is an occasion
 * the UE could never transmit in. Shared by every periodic uplink
 * occasion so there is one rule, not one per channel. */

uint16_t gnb_pucch_sr_offset(void);
/* The SR occasion offset of the UE holding dedicated resource res_idx
 * (gnb_pucch_alloc_sr gave it one), the configured one for none. */
uint16_t gnb_pucch_sr_offset_res(const struct gnb_pucch_pool *p, int res_idx);
/* Whether slot t is an SR occasion of any UE holding a dedicated resource. */
int gnb_pucch_sr_slot_any(const struct gnb_pucch_pool *p, uint64_t t);
/* The SR occasion offset the UE with this C-RNTI was given, -1 for none. Any thread. */
int gnb_pucch_sr_offset_of(uint16_t rnti);

static inline int gnb_pucch_is_sr_occasion_ue(uint64_t t, uint16_t off) {
    const uint16_t period = gnb_radio_cfg_active()->sr_period_slots;
    return period != 0u && (t % period) == off;
}

/* Lower-edge PRB block of the common PUCCH resource set (Table 9.2.1-1
 * row pucch-ResourceCommon); the upper-edge block is its mirror. */
void gnb_pucch_common_prb_span(const struct gnb_pucch_pool *p, uint16_t *lo, uint16_t *n);
/* The same block and its symbols from the configuration alone:
 * pucch-ResourceCommon (row of Table 9.2.1-1) and the uplink BWP size. */
void gnb_pucch_common_span(uint8_t common_idx, uint16_t bwp_rb, uint16_t *lo, uint16_t *n,
                           uint8_t *first_sym, uint8_t *n_sym);
/* The symbols of the common resource (TS 38.213 Table 9.2.1-1: first
 * symbol and number of symbols of the pucch-ResourceCommon row). */
void gnb_pucch_common_sym_span(const struct gnb_pucch_pool *p, uint8_t *first, uint8_t *n);

/* Free a UE's dedicated resources on release. */
void gnb_pucch_free_ue(struct gnb_pucch_pool *p, int res_idx);

#endif /* GNB_PUCCH_H */
