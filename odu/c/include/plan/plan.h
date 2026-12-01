/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan.h - the O-DU scheduler core: one object per cell that turns the
 * validated configuration and the run-time events of the air interface
 * into the per-slot requests the PHY executes.
 *
 * Design: docs/scheduler-greenfield.md. The plan owns the slot map
 * (PRB x symbol per direction, a CCE map per CORESET), one record per
 * UE, the random-access attempts, and a ring of per-slot objects that
 * every producer appends to; the pass for a target slot runs the
 * producers in a fixed order and emits the slot once. Every position,
 * size and timing comes from a configuration value or a measurement
 * through the clause of TS 38.211 / 38.212 / 38.213 / 38.214 / 38.321
 * / 38.331 that defines it; nothing here is a constant.
 *
 * Threading: a plan belongs to one thread, the one that initialised it
 * (plan_bind_thread hands it to another). Every function taking a
 * `struct plan *` must be called on that thread; a call from any other
 * thread is refused (it changes nothing, returns -EPERM or an empty
 * value) and counted in foreign_thread_calls.
 *
 * Errors: every function returning int returns 0 or a negative errno
 * value, except the configuration verdicts PLAN_CFG_*, which lie below
 * -4095 (Linux's MAX_ERRNO) so that no errno is mistaken for one. The
 * event entry points return -ENOENT for an RNTI or UE the plan does not
 * hold (counted in unknown_rnti), -EINVAL for a malformed argument and
 * -EPERM on a thread that does not own the plan. The readbacks marked
 * "any thread" (plan_stats, plan_live)
 * answer other threads from a snapshot the plan publishes at the end of
 * every slot (under a lock the plan only tries: a slot that ends while a
 * reader copies keeps the previous snapshot one slot longer). The plan
 * never waits for another thread.
 */
#ifndef GNB_PLAN_H
#define GNB_PLAN_H
#include <stdint.h>
#include <stddef.h>
#include "gnb_cell.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_slice.h"
#include "sched/gnb_subband.h"

struct plan;

/* SRB1..SRB3 are carried on LCID 1..3 (TS 38.321 Table 6.2.1-1). */
#define PLAN_LCID_SRB_MAX 3u

/* ---- configuration --------------------------------------------------- */
struct gnb_ctx;
struct plan_cfg {
    /* The cell's configuration context (sched/gnb_ctx.h): its cell store,
     * radio profile, policy, slice table, SI store, MIB table. NULL: the
     * context the thread calling plan_init works on (the process default
     * unless it bound another). Every call into the plan binds its thread
     * to it, so two plans in one process each read their own cell. */
    struct gnb_ctx *ctx;
    const struct gnb_cell_params *cell;   /* validated (gnb_cell_params_validate_and_derive);
                                           * NULL: the one plan_configure installed        */
    const struct gnb_radio_cfg   *radio;  /* validated (gnb_radio_cfg.c), the active profile;
                                           * NULL: the one plan_configure installed        */
    uint16_t slot_advance;     /* the MAC's constant lead over the PHY's live slot */
    uint8_t  phy_srs;          /* the PHY receives SRS PDUs                         */
    uint8_t  phy_csi_rs;       /* the PHY transmits CSI-RS PDUs                     */
    uint8_t  phy_prs;          /* the PHY transmits PRS PDUs (SCF 3.4.2.4a); without
                                * it plan_init refuses a radio profile with a PRS
                                * resource (-EOPNOTSUPP)                           */
    uint8_t  phy_mu_mimo;      /* the PHY receives two PDSCH PDUs on the same
                                * resource blocks with different DM-RS ports      */
    uint8_t  phy_pucch;        /* the PHY receives PUCCH PDUs                       */
    uint8_t  phy_uci_on_pusch; /* the PHY decodes UCI multiplexed on a PUSCH (the
                                * puschUci part, SCF 3.4.3.2): a UE's HARQ-ACK and
                                * CSI ride its PUSCH of the slot (TS 38.213 9.2.5);
                                * off, the plan keeps the two out of one slot     */
    uint8_t  phy_dfts_ofdm;    /* the PHY receives transform-precoded (DFT-s-OFDM)
                                * PUSCHs (SCF PARAM DFTS_OFDM_SUPPORT); without
                                * it plan_init refuses a radio profile that
                                * enables transform precoding (-EOPNOTSUPP)     */
    uint8_t  phy_pusch_ptrs_ports; /* the PUSCH PT-RS ports the PHY receives (SCF PARAM
                                * pusch-Max-PTRS-Ports, 0..2); 0 refuses a radio
                                * profile with PTRS-UplinkConfig (-EOPNOTSUPP)    */
    uint8_t  ul_dci_in_dl_tti; /* UL DCIs ride the slot's DL_TTI (OAI PNF) rather
                                * than a UL_DCI.request of their own (SCF)         */
    /* Paging (TS 38.304 7.1): the cell's PCCH-Config and paging search
     * space as SIB1 broadcasts them. Unset (default_cycle_rf 0), the plan
     * pages no one and plan_paging_add refuses. */
    struct plan_paging_cfg {
        uint16_t default_cycle_rf;   /* defaultPagingCycle: 32, 64, 128 or 256 radio frames */
        uint8_t  n_divisor;          /* nAndPagingFrameOffset arm: T div N, 1 (oneT), 2, 4, 8, 16 */
        uint8_t  pf_offset;          /* PF_offset: the INTEGER of the arm, below n_divisor */
        uint8_t  ns;                 /* paging occasions per paging frame: 1, 2 or 4 */
        uint8_t  n_first_mo;         /* firstPDCCH-MonitoringOccasionOfPO: 0 absent, else ns values */
        uint16_t first_mo[4];        /* ... the first PDCCH monitoring occasion of each PO */
        uint8_t  mo_per_ssb;         /* X: nrofPDCCH-MonitoringOccasionPerSSB-InPO, 1 when absent */
        uint8_t  search_space_id;    /* pagingSearchSpace: 0 = the Type0-PDCCH occasions (SIB1's) */
        uint16_t ss_period_slots;    /* its monitoringSlotPeriodicityAndOffset (search space != 0), */
        uint16_t ss_offset_slots;    /* one monitoring symbol per slot on CORESET#0 at the common
                                      * search spaces' symbol (radio common_pdcch_start_symbol) */
        /* The BCCH modification period m, in radio frames: modificationPeriodCoeff
         * (n2, n4, n8, n16) x defaultPagingCycle (TS 38.331 BCCH-Config). 0: not
         * broadcast, and no Short Message can be sent. */
        uint16_t mod_period_rf;
    } paging;
    /* Other SI (TS 38.331 5.2.2.3.2): SIB1's searchSpaceOtherSystemInformation.
     * Its PDCCH monitoring occasions in an SI-window, numbered from one
     * (those not overlapping uplink symbols), the [x*N+K]th for the Kth
     * transmitted SS/PBCH block: each SI message goes out once per block
     * in each window. Unset (set 0), once per window in its first
     * downlink slot. */
    struct plan_other_si_cfg {
        uint8_t  set;
        uint8_t  search_space_id;    /* 0 = the Type0-PDCCH occasions (SIB1's) */
        uint16_t ss_period_slots;    /* its monitoringSlotPeriodicityAndOffset (search space != 0), */
        uint16_t ss_offset_slots;    /* one monitoring symbol per slot on CORESET#0, as paging's    */
    } other_si;
};

/* ---- outputs ----------------------------------------------------------- */
/* ---- the RLC entities: outside the scheduler, behind plan_rlc_api ----------
 * The scheduler forms and receives RLC PDUs only through these calls,
 * keyed by the UE's F1 identity and the LCID; it never holds an entity
 * nor reads an RLC header. The O-DU binds them to odu/c/src/rlc
 * (up/plan_rlc_bind.c); the scheduler tester implements them itself. All
 * are called on the plan's thread. */
enum plan_rlc_mode { PLAN_RLC_NONE = -1, PLAN_RLC_TM = 0, PLAN_RLC_UM = 1, PLAN_RLC_AM = 2 };
#define PLAN_RLC_RX_SDUS 4u
/* What one received PDU (or a timer) gave: SDUs for the upper layer
 * (valid until the next call), and the entity's signals. */
struct plan_rlc_rx {
    uint32_t n_sdu;
    const uint8_t *sdu[PLAN_RLC_RX_SDUS];
    uint32_t sdu_len[PLAN_RLC_RX_SDUS];
    uint8_t  status_due;   /* the receiving side owes a STATUS report (TS 38.322 5.3.4) */
    uint8_t  was_status;   /* the PDU was the peer's STATUS report, for the transmitting side */
    uint8_t  max_retx;     /* SDUs that reached maxRetxThreshold with it (TS 38.322 5.3.2),
                            * each reported to the upper layer (plan_ops.rlc_failure) */
};
struct plan_rlc_api {
    void *user;
    /* Lifecycle, forwarded from plan_rlc_*: cfg is the RLC-BearerConfig as
     * the binding understands it; NULL = the SRB's specified default (TS
     * 38.331 9.2.1). An existing entity is replaced. 0 or -errno. */
    int (*establish)(void *user, uint32_t ue_id, uint8_t lcid, const void *cfg, uint32_t cfg_len);
    int (*reestablish)(void *user, uint32_t ue_id, uint8_t lcid);
    int (*release)(void *user, uint32_t ue_id, uint8_t lcid);
    /* enum plan_rlc_mode of the entity, PLAN_RLC_NONE when there is none. */
    int (*mode)(void *user, uint32_t ue_id, uint8_t lcid);
    /* Bytes the entity itself holds for transmission (retransmissions);
     * 0 when there is no entity. */
    uint32_t (*tx_volume)(void *user, uint32_t ue_id, uint8_t lcid);
    /* The STATUS PDU the receiving side owes, within room bytes: 0 and
     * *len > 0 when one was formed. */
    int (*status_pdu)(void *user, uint32_t ue_id, uint8_t lcid, uint64_t now_ms, uint32_t room,
                      uint8_t *out, uint32_t *len);
    /* One PDU within room bytes: from the SDU at offset sdu_off, or a
     * retransmission when sdu is NULL. *consumed SDU bytes taken, *last
     * when the SDU's last byte went. 0 and *len > 0 when one was formed. */
    int (*form_pdu)(void *user, uint32_t ue_id, uint8_t lcid, uint64_t now_ms,
                    const uint8_t *sdu, uint32_t sdu_len, uint32_t sdu_off, uint32_t room,
                    uint8_t *out, uint32_t cap, uint32_t *len, uint32_t *consumed, int *last);
    /* A received PDU of the logical channel. 0 or -errno (no entity, refused). */
    int (*rx_pdu)(void *user, uint32_t ue_id, uint8_t lcid, uint64_t now_ms,
                  const uint8_t *pdu, uint32_t len, struct plan_rlc_rx *out);
    /* The entity's timers at now_ms. 0 or -errno (-ENOENT: no entity). */
    int (*tick)(void *user, uint32_t ue_id, uint8_t lcid, uint64_t now_ms, struct plan_rlc_rx *out);
};

/* ---- the MAC PDUs and the RNTI pool: outside the scheduler, behind plan_mac_api ----
 * The scheduler decides what goes into a transport block and to whom; the
 * bytes of a MAC PDU (subheaders, CEs, RAR, Msg4, padding; TS 38.321 6)
 * and the RNTI pool are the MAC's. The O-DU binds them to odu/c/src/mac
 * (up/plan_mac_bind.c); the scheduler tester implements them itself. */
struct plan_mac_sdu { uint16_t lcid; uint32_t len; const uint8_t *data; };  /* a MAC SDU or CE; an eLCID CE as 64 + codepoint */
#define PLAN_MAC_UL_SDUS 8u
#define PLAN_MAC_LCGS    8u
/* What one uplink MAC PDU carried. */
struct plan_mac_ul {
    uint32_t n_sdu;
    struct plan_mac_sdu sdu[PLAN_MAC_UL_SDUS];     /* the MAC SDUs, in order (payloads point into the PDU) */
    uint8_t  bsr_lcg_mask;                         /* LCGs a Buffer Status Report named (6.1.3.1)      */
    uint32_t bsr_bytes[PLAN_MAC_LCGS];             /* ... and the bytes its level stands for           */
    uint8_t  has_c_rnti; uint16_t c_rnti;          /* C-RNTI MAC CE (6.1.3.2)                           */
    uint8_t  has_phr; uint8_t ph, pcmax;           /* Single Entry PHR MAC CE (6.1.3.8): field values  */
    uint8_t  has_ta_report; uint16_t ta_report;    /* Timing Advance Report MAC CE (6.1.3.56): slots of 15 kHz */
    /* A BSR was carried (bsr_lcg_mask may still be 0: a Short BSR of an
     * empty group); a Short or Long Truncated BSR (TS 38.321 6.1.3.1) names
     * only some of the groups with data, so the others are not emptied. */
    uint8_t  has_bsr, bsr_truncated;
};
/* The Msg3 grant a RAR carries (TS 38.213 8.2, Table 8.2-1). */
struct plan_rar_grant { uint8_t freq_hop; uint16_t riv; uint8_t time_res, mcs, tpc, csi_req; };
/* One MAC RAR (TS 38.321 6.2.3). */
struct plan_rar_entry { uint8_t rapid; uint16_t timing_adv; struct plan_rar_grant grant; uint16_t tc_rnti; };
struct plan_mac_api {
    void *user;
    /* The subheader of a downlink subPDU of len bytes. */
    int (*subheader_len)(void *user, uint16_t lcid, uint32_t len);
    /* The subPDUs in order into out (no padding): 0 and *len. */
    int (*dl_pdu)(void *user, const struct plan_mac_sdu *el, uint32_t n, uint8_t *out, uint32_t cap, uint32_t *len);
    /* Padding from used to tb_len (TS 38.321 6.1.2). */
    int (*dl_pad)(void *user, uint8_t *pdu, uint32_t used, uint32_t tb_len);
    /* An uplink MAC PDU taken apart: its SDUs and the CEs the scheduler reads. */
    int (*ul_pdu)(void *user, const uint8_t *tb, uint32_t len, struct plan_mac_ul *out);
    /* The Timing Advance Command MAC CE (6.1.3.4): its LCID and body. */
    int (*ta_command)(void *user, uint8_t tag_id, uint8_t ta, uint8_t *lcid, uint8_t *body, uint32_t cap, uint32_t *len);
    /* The Differential Koffset MAC CE (6.1.3.57): its eLCID index (64 + codepoint) and body. */
    int (*koffset_ce)(void *user, uint8_t differential, uint16_t *lcid, uint8_t *body, uint32_t cap, uint32_t *len);
    /* A RAR MAC PDU answering n preambles: its size, and the PDU padded to tb_len (length or -errno). */
    uint32_t (*rar_pdu_len)(void *user, unsigned n);
    int (*rar_pdu)(void *user, uint8_t bi, const struct plan_rar_entry *e, unsigned n, uint32_t tb_len,
                   uint8_t *out, uint32_t cap);
    /* Msg4: the UE Contention Resolution Identity CE, the RRC container on CCCH, padding to tb_len. */
    int (*msg4_pdu)(void *user, const uint8_t crid[6], const uint8_t *rrc, uint32_t rrc_len, uint32_t tb_len,
                    uint8_t *out, uint32_t cap, uint32_t *len);
    /* The RNTI pool (TS 38.321 7.1): a temporary C-RNTI, 0 when none is free; its release. */
    uint16_t (*rnti_alloc)(void *user);
    void (*rnti_release)(void *user, uint16_t rnti);
};

/* ---- the RRC: outside the scheduler, behind plan_rrc_api --------------------
 * The one RRC message the scheduler assembles is Paging (TS 38.331 6.2.2):
 * one per paging occasion, carrying the records of every UE paged in it. The
 * scheduler groups the records; the RRC encodes the PCCH-Message. The O-DU
 * binds it once the control plane registers its Paging encoder (paging is
 * refused until then); the scheduler tester implements it. Called on the plan's thread. */
#define PLAN_PAGING_ID_BYTES 6u     /* ng-5G-S-TMSI, 48 bits; fullI-RNTI is 40 */
#define PLAN_PAGING_MAX_RECORDS 32u /* maxNrofPageRec (TS 38.331 6.4): records of one Paging */
enum plan_paging_id_type { PLAN_PAGING_5G_S_TMSI = 0, PLAN_PAGING_FULL_I_RNTI = 1 };
struct plan_paging_record {
    uint8_t  id_type;                       /* enum plan_paging_id_type */
    uint8_t  id[PLAN_PAGING_ID_BYTES];      /* the identity, most significant octet first */
    uint8_t  access_non3gpp;                /* accessType non3GPP present */
};
struct plan_rrc_api {
    void *user;
    /* A PCCH-Message with one Paging whose pagingRecordList holds these n
     * records (1..32): 0 and *len, or negative. */
    int (*paging_pdu)(void *user, const struct plan_paging_record *rec, unsigned n,
                      uint8_t *out, uint32_t cap, uint32_t *len);
};

struct plan_ops {
    void *user;
    /* The RLC entities and the MAC (required), the RRC (optional: without
     * it, no paging). */
    const struct plan_rlc_api *rlc;
    const struct plan_mac_api *mac;
    const struct plan_rrc_api *rrc;
    /* One P7 message body for the transport: DL_TTI / UL_TTI / UL_DCI /
     * TX_Data (SFN and slot are inside the body). */
    void (*emit)(void *user, uint16_t msg_id, const uint8_t *body, uint32_t len);
    /* An uplink RLC SDU reassembled for a UE's logical channel. */
    void (*deliver_ul_sdu)(void *user, uint32_t ue_id, uint8_t drb_id, uint8_t lcid,
                           const uint8_t *sdu, uint32_t len);
    /* An RLC SDU of an AM entity reached maxRetxThreshold (TS 38.322
     * 5.3.2), seen on the STATUS PDU whose NACK took its retransmission
     * count there: one call per SDU (the seam reports how many,
     * plan_rlc_rx.max_retx). */
    void (*rlc_failure)(void *user, uint32_t ue_id, uint8_t lcid);
    /* A UE's uplink grant was issued (the CP's grant observer). */
    void (*ul_grant)(void *user, uint32_t ue_id, uint32_t bytes, uint8_t mcs, uint8_t n_prb);
    /* The scheduler released, on its own, a UE the CU knows (its F1 UE ID
     * is bound): the gNB-DU's reason to request the release of the UE
     * context (TS 38.473 8.3.2). cause: enum plan_ue_lost_cause. The UE's
     * scheduling state and RLC entities are gone when this is called. */
    void (*ue_lost)(void *user, uint32_t ue_id, uint16_t rnti, uint8_t cause);
};

/* Why the scheduler released a UE (plan_ops.ue_lost). */
enum plan_ue_lost_cause {
    /* Nothing was received from the UE for the policy's
     * ue_idle_reap_frames: no PUSCH decoded, no UCI, no SR. */
    PLAN_UE_LOST_INACTIVE = 1,
    /* The UE's timeAlignmentTimer ran out (TS 38.321 5.2: it may then
     * transmit nothing on the uplink but a preamble), and the scheduler has
     * no PDCCH order to bring it back. */
    PLAN_UE_LOST_TIME_ALIGNMENT = 2,
};

/* ---- lifecycle ----------------------------------------------------------- */
/* Bytes a caller must provide for one plan (allocated by the caller so
 * the plan itself allocates nothing). */
size_t plan_size(void);
/* Initialise a plan in `mem` (plan_size() bytes). Returns 0, -errno, or
 * PLAN_CFG_BAD_TIMING when the radio profile's timing does not fit the
 * cell's slot map (plan_config_check: every finding is logged),
 * PLAN_CFG_BAD_PAGING when cfg->paging is set and does not fit the cell. */
int plan_init(struct plan *p, const struct plan_cfg *cfg, const struct plan_ops *ops);
/* Make the calling thread the plan's owner (the one thread every
 * `struct plan *` function is called on). Returns 0. */
int plan_bind_thread(struct plan *p);
/* The plan stops: the cell and radio profile it ran on may be replaced
 * again (plan_configure). The memory is the caller's to free. */
void plan_fini(struct plan *p);

/* ---- the clock ------------------------------------------------------------- */
/* The PHY's slot indication: the live slot. Runs the pass for every
 * target slot up to live + slot_advance, emits their requests, expires
 * what lies behind the live slot. */
void plan_on_slot(struct plan *p, uint16_t sfn, uint16_t slot);
/* The live slot (any thread): as an absolute index and as SFN / slot, each
 * pointer optional. 0, or -ENODATA before the first slot indication. */
int plan_live(const struct plan *p, uint64_t *abs, uint16_t *sfn, uint16_t *slot);

/* ---- random access ----------------------------------------------------------- */
/* RACH.indication: one detected preamble. 0: an attempt is in flight (a
 * RAR follows); -ETIME no RAR slot within ra-ResponseWindow reaches Msg3,
 * -ENOSPC no room (Msg3 PRBs, attempts, identities, PUCCH), -ERANGE a
 * Msg3 the RAR grant cannot name, -EINVAL a configuration fault. */
int plan_on_rach(struct plan *p, uint8_t preamble, uint16_t timing_adv,
                  uint16_t sfn, uint16_t slot, uint8_t symbol, uint8_t fdm);
/* Msg3 decoded: the UE Contention Resolution Identity (the 48-bit CCCH
 * SDU, TS 38.321 6.1.3.3) of the UE holding this temporary C-RNTI.
 * -ENOENT no attempt holds it, -ENOSPC no UE context left. */
int plan_on_msg3(struct plan *p, uint16_t tc_rnti, const uint8_t crid[6]);
/* The RRC container the DU's F1AP handler received for this temporary
 * C-RNTI (F1AP DL RRC MESSAGE TRANSFER, the RRCSetup): opaque bytes here,
 * Msg4 is built around them. */
int plan_on_msg4_rrc(struct plan *p, uint16_t c_rnti, const uint8_t *rrc, uint32_t len);

/* ---- paging -------------------------------------------------------------------- */
/* Page a UE (F1AP PAGING, TS 38.473 8.7): ue_id is the UE Identity Index
 * value (5G-S-TMSI mod 1024, TS 38.304 7.1); drx_rf the UE's own paging
 * cycle in radio frames (F1AP Paging DRX), 0 when none. The record goes
 * out in the UE's next paging occasion the plan has not planned yet,
 * grouped with every other record of that occasion; a full occasion (32
 * records) or one the slot could not carry passes it to the next cycle.
 * 0 queued; -ENOTSUP no paging configured or no RRC bound; -EINVAL;
 * -ENOSPC no room for another occasion. */
int plan_paging_add(struct plan *p, uint16_t ue_id, uint16_t drx_rf, const struct plan_paging_record *rec);
/* A Short Message (TS 38.331 6.5, Table 6.5-1, bit 1 the most significant:
 * systemInfoModification, etwsAndCmasIndication, stopPagingMonitoring, ...)
 * in DCI format 1_0 with the P-RNTI in every paging occasion of the cell,
 * from the first paging frame not yet planned up to the modification period
 * boundary (SFN mod m = 0) returned in *end_abs (an absolute slot): the
 * boundary at which the caller changes the system information (TS 38.331
 * 5.2.2.2.2). Every UE monitors a paging occasion once per DRX cycle (TS
 * 38.304 7.1), so when less than one defaultPagingCycle of the current
 * period is left the indication runs through the next period too. A
 * paging occasion with records carries both (Short Messages Indicator 11),
 * one without only the Short Message (10, TS 38.212 Table 7.3.1.2.1-1). A
 * second call while one is running adds its bits and keeps the later end.
 * 0; -ENOTSUP no paging or no modification period configured; -EINVAL no
 * bit set; -EAGAIN the plan has no slot clock yet. */
int plan_paging_short_message(struct plan *p, uint8_t bits, uint64_t *end_abs);

/* ---- RIC / E3 / dApp control ------------------------------------------------------ */
/* A logical channel's scheduling priority for validity_ms (0: until changed),
 * in place of the configured one: a value of LogicalChannelConfig priority,
 * 1 (highest) .. 16 (TS 38.331); 0 gives the configured priority back. It
 * weighs the UE in the downlink order while the channel holds data, and
 * orders the channel inside the UE's transport block. An E2SM-RC QoS hint or
 * an E3 priority control reaches the scheduler here, mapped onto that range
 * by the caller. 0; -ENOENT no such UE or channel; -ERANGE a priority
 * above 16 or an LCID outside the logical channels. */
int plan_lch_priority_set(struct plan *p, uint32_t ue_id, uint8_t lcid, uint8_t priority, uint32_t validity_ms);
/* A contention-free random access for a connected UE (TS 38.321 5.1.1:
 * "the Random Access Preamble ... is explicitly signalled by the network"):
 * the UE answers on `preamble` of the occasion `ssb_index` / `prach_mask`
 * name, and its random access completes on the Random Access Response,
 * without Msg3 or contention resolution. `order` also sends the UE a PDCCH
 * order telling it to start (TS 38.212 7.3.1.2.1); a UE told by RRC
 * instead (handover, beam failure recovery) is configured with order 0.
 * `preamble` 0xff releases the assignment.
 *   0; -ENOENT no such UE; -EINVAL a preamble, index or mask outside its
 * field; -EBUSY another UE holds the preamble. */
int plan_ue_cfra(struct plan *p, uint32_t ue_id, uint8_t preamble, uint8_t ssb_index, uint8_t prach_mask, int order);

/* A Differential Koffset for the UE (TS 38.213 4.2, TS 38.321 6.1.3.57):
 * the MAC CE goes out in the UE's next block, and from the first slot after
 * that block's HARQ-ACK slot plus three subframes the UE's K_offset is the
 * cell's less `differential` (6 bits, at most the cell's value). -EOPNOTSUPP:
 * the MAC seam builds no such CE. */
int plan_ue_koffset(struct plan *p, uint32_t ue_id, uint8_t differential);
/* The Timing Advance the UE last reported (TS 38.321 6.1.3.56), in slots
 * of 15 kHz: -ENOENT no such UE, -ENODATA no report yet. */
int plan_ue_ta_report(struct plan *p, uint16_t rnti);
#define PLAN_CFRA_NONE 0xffu      /* no preamble assigned (plan_ue_cfra's release value) */

/* The contention-free resource of a beam failure recovery
 * (BeamFailureRecoveryConfig, TS 38.321 5.17): the same assignment, on
 * the candidate beam `ssb_index`, which the UE sends when its serving
 * beam fails - no PDCCH order, since the UE starts it. When that
 * preamble arrives the scheduler takes the candidate as the UE's beam
 * and owes it a PDCCH addressed to its C-RNTI, which is what completes
 * the recovery:
 *   "the UE considers the Beam Failure Recovery procedure successfully
 *    completed" on that PDCCH.
 * `preamble` 0xff releases the resource. Same returns as plan_ue_cfra. */
int plan_ue_bfr(struct plan *p, uint32_t ue_id, uint8_t preamble, uint8_t ssb_index, uint8_t prach_mask);

/* A configured uplink grant of type 1 (TS 38.321 5.8.2: "an uplink grant is
 * provided by RRC, and stored as configured uplink grant"): the scheduler
 * arms the reception of every occasion - no DCI goes out for it - on these
 * resource blocks and MCS, with the HARQ process the clause's equation
 * gives. The UE applies it from slot from_abs (the RRCReconfiguration that
 * carries it); a configuration with period_slots 0 releases it.
 *   0; -ENOENT no such UE; -EINVAL an offset outside the period, resource
 * blocks outside the carrier, no HARQ process or one past the UE's, or an
 * MCS outside the table. A retransmission of a configured grant is
 * scheduled by a DCI with CS-RNTI, which this scheduler does not send. */
struct plan_ue_cg {
    uint16_t period_slots;       /* periodicity, in slots                     */
    uint16_t offset_slots;       /* timeDomainOffset                          */
    uint16_t rb_start, rb_size;
    uint8_t  mcs;
    uint8_t  n_harq;             /* nrofHARQ-Processes                        */
    uint8_t  harq_offset;        /* harq-ProcID-Offset2                       */
};
int plan_ue_cg(struct plan *p, uint32_t ue_id, const struct plan_ue_cg *cg, uint64_t from_abs);

/* A configured uplink grant of type 2 (TS 38.321 5.8.2: "an uplink grant is
 * provided by PDCCH, and stored or cleared as configured uplink grant based
 * on L1 signalling indicating configured uplink grant activation or
 * deactivation"). The grant's period, offset and resources are RRC's, as
 * for type 1; `activate` sends the UE the activation PDCCH on its CS-RNTI
 * (TS 38.213 10.2) and arms the occasions from the one after it, and 0
 * sends the release and stops them.
 *   0; -ENOENT no such UE; -EINVAL a CS-RNTI of 0 or the UE's own C-RNTI,
 * or a grant plan_ue_cg would refuse. */
int plan_ue_cg2(struct plan *p, uint32_t ue_id, uint16_t cs_rnti, const struct plan_ue_cg *cg, int activate);

/* A semi-persistent downlink assignment (TS 38.321 5.8.1): the scheduler
 * sends the UE the activation PDCCH on its CS-RNTI (TS 38.213 10.2, a DCI
 * format 1_0 carrying the assignment) and then transmits in every occasion
 * of the configured periodicity with no PDCCH of its own, on the HARQ
 * process
 *   floor(CURRENT_slot x 10 / (numberOfSlotsPerFrame x periodicity))
 *     modulo nrofHARQ-Processes.
 * `activate` 0 sends the release PDCCH and stops them. The HARQ-ACK goes on
 * the PUCCH resource and K1 the activation named, as a dynamic assignment's
 * does. A block the UE did not decode goes out again on the same resource
 * with the next redundancy version, scheduled by a downlink assignment on
 * the CS-RNTI whose new data indicator is 1 (TS 38.321 5.3.1).
 *   0; -ENOENT no such UE; -EINVAL a CS-RNTI of 0 or the UE's C-RNTI, an
 * offset outside the period, resource blocks outside CORESET#0's window, an
 * MCS outside the table, no HARQ process, or a K1 index the configuration
 * does not have. */
struct plan_ue_sps {
    uint16_t period_slots;       /* SPS-Config periodicity, in slots */
    uint16_t offset_slots;
    uint16_t rb_start, rb_size;  /* in CORESET#0's window, as DCI 1_0 names it */
    uint8_t  mcs;
    uint8_t  n_harq;             /* nrofHARQ-Processes                        */
    uint8_t  k1_index;           /* the PDSCH-to-HARQ_feedback timing indicator */
};
int plan_ue_sps(struct plan *p, uint32_t ue_id, uint16_t cs_rnti, const struct plan_ue_sps *sps, int activate);

/* A connected UE's own measurement resources changed (an
 * RRCReconfiguration carrying CSI-MeasConfig / SRS-Config, TS 38.331
 * 5.3.5): the scheduler arms the new ones from `from_abs` - the slot the
 * UE applies them in - and leaves every reception it armed before that
 * slot as it is, so nothing already on the air changes shape.
 *   A period of 0 keeps what the UE has, so one call can move the report
 * cadence alone.
 *   `srs_period_slots` gives the UE a periodic SRS resource (SRS-Config
 * resourceType periodic, TS 38.211 6.4.1.4.4) in place of the aperiodic
 * one of the radio profile, on the profile's ports, comb and bandwidth;
 * its occasions are armed like any other, and 0 leaves the aperiodic
 * resource the DCI triggers.
 *   0; -ENOENT no such UE; -EINVAL an offset outside its period, a CSI
 * report or SRS occasion that does not fall in an uplink slot, a CSI-RS
 * occasion that does not fall in a downlink slot, or an SRS resource the
 * symbols of the slot cannot carry. */
struct plan_ue_res {
    uint16_t csi_report_period_slots, csi_report_offset_slots;  /* CSI-ReportPeriodicityAndOffset */
    uint16_t csi_rs_period_slots, csi_rs_offset_slots;          /* the NZP-CSI-RS resource        */
    uint16_t srs_period_slots, srs_offset_slots;                /* SRS-PeriodicityAndOffset       */
};
int plan_ue_res(struct plan *p, uint32_t ue_id, const struct plan_ue_res *res, uint64_t from_abs);

/* Move a UE to another uplink bandwidth part (TS 38.213 12): `index` 0
 * is the configured part, 1 the second one. The switch travels in the
 * bandwidth part indicator of the UE's next uplink grant, and takes
 * effect in the slot that grant's own assignment points at - so the
 * grant is placed far enough ahead for the UE to change part:
 *   SPEC[TS 38.213 12]: "If a UE detects a DCI format with a BWP indicator field that indicates an active DL BWP change for a cell, the UE is"
 * the UE receives or transmits nothing in between. Until that grant goes
 * out the UE keeps the part it has.
 *   0; -ENOENT no such UE; -EINVAL an index the cell has no part for, or
 * a cell whose profile carries no bandwidth part indicator. */
int plan_ue_ul_bwp(struct plan *p, uint32_t ue_id, uint8_t index);
/* The uplink bandwidth part the UE holds now, and (from_abs) the slot it
 * has held it from; -ENOENT when the plan holds no such UE. */
int plan_ue_ul_bwp_now(struct plan *p, uint16_t c_rnti, uint64_t *from_abs);

/* TDD-UL-DL-ConfigDedicated (TS 38.213 11.1): slot configurations that
 * give this UE the flexible symbols of the cell's pattern.
 *   SPEC[TS 38.213 11.1]: "If the UE is additionally provided tdd-UL-DL-ConfigurationDedicated, the parameter tdd-UL-DL-"
 * Each entry names a slot of the pattern's period (slotIndex) and its
 * symbols: `dl_symbols` downlink FIRST symbols, `ul_symbols` uplink LAST
 * symbols, the rest flexible (allDownlink is 14 and 0, allUplink 0 and
 * 14). The configuration may only take symbols the common pattern leaves
 * flexible, so an entry with fewer downlink or uplink symbols than the
 * pattern's own is refused.
 *   A slot the entry makes wholly downlink or wholly uplink is that
 * direction for this UE alone: the plan serves it a PDSCH or a PUSCH
 * there while the cell's other UEs keep the pattern's. `n` 0 clears the
 * UE's configuration.
 *   0; -ENOENT no such UE; -EINVAL a slot index outside the period, more
 * than 14 symbols, an entry that takes a symbol the pattern already
 * assigned, a repeated slot index, more entries than the period holds, or
 * a cell on paired spectrum (the pattern, and so the override, is TDD). */
struct plan_tdd_slot {
    uint16_t slot_index;
    uint8_t  dl_symbols, ul_symbols;
};
int plan_ue_tdd(struct plan *p, uint32_t ue_id, const struct plan_tdd_slot *slots, uint8_t n);

/* A UE's FR1 measurement gaps (MeasGapConfig gapFR1, which the DU chooses
 * and gives the CU in the DU to CU RRC Information): GapConfig's gapOffset
 * and the ENUMERATED positions of mgl, mgrp and mgta, applied by the UE from
 * slot from_abs (the RRCReconfiguration that carries them). enable 0
 * releases them. During a gap nothing goes to or is expected from the UE:
 * no DCI, PDSCH, PUSCH, HARQ-ACK, CSI report or SRS (TS 38.321 5.14). 0;
 * -ENOENT no such UE; -EINVAL a value GapConfig does not have. */
int plan_ue_meas_gap(struct plan *p, uint32_t ue_id, int enable, uint8_t gap_offset, uint8_t mgl, uint8_t mgrp,
                     uint8_t mgta, uint64_t from_abs);
/* A PRB ceiling for UE data: at most max_prb PRBs of UE PDSCHs in a
 * downlink slot and of UE PUSCHs in an uplink slot, from the first slot not
 * yet planned, for validity_ms (0: until changed); max_prb 0 lifts it. A new
 * ceiling replaces the one in force (a lease, not a stack). The common
 * channels (SS/PBCH, SI, RAR, Msg4, paging) do not count. 0 or -EINVAL. */
int plan_prb_ceiling_set(struct plan *p, uint16_t max_prb, uint32_t validity_ms);
/* What the scheduler measured for one UE since its record was created. The
 * PDSCHs and PUSCHs are the UE's data ones (not Msg4, not Msg3); bytes are
 * the transport-block sizes of new transmissions, PRBs and counts include
 * retransmissions. */
struct plan_ue_kpi {
    uint16_t c_rnti;
    uint64_t dl_tbs, dl_retx, dl_bytes, dl_prbs;
    uint64_t ul_tbs, ul_retx, ul_bytes, ul_prbs;
    uint64_t harq_ack, harq_nack;      /* downlink HARQ-ACK outcomes received */
    uint8_t  cqi, ri;                  /* the last CSI report (0: none)       */
    uint8_t  dl_mcs, ul_mcs;           /* the last new transmission's          */
    int32_t  ol_offset_q4;             /* the outer loop's MCS offset, Q4      */
    uint32_t dl_queued_bytes;          /* downlink data the plan holds now     */
    /* The MCS link adaptation holds now - the downlink's from the CQI, the
     * uplink's from the PUSCH SNR, each with its outer loop - in the table
     * of the UE's next transmission: what a block is sized at before a
     * lightly loaded slot lends it spare PRBs as margin (dl_mcs / ul_mcs
     * then show the lower MCS that went out). */
    uint8_t  dl_link_mcs, ul_link_mcs;
    /* The uplink bytes the UE's buffer status reports stand for now (TS
     * 38.321 6.1.3.1, per logical channel group, summed): what the uplink
     * grants are sized to. */
    uint32_t ul_demand_bytes;
};
/* 0, or -ENOENT. On the plan's thread. */
int plan_ue_kpi(struct plan *p, uint32_t ue_id, struct plan_ue_kpi *out);

/* ---- UE lifecycle (F1) ---------------------------------------------------------- */
/* F1 UE context: the DU UE id bound to the C-RNTI (MAC establishment), and
 * the UE's PDSCH processing capability in slots (TS 38.214 5.3; 0 unknown or
 * unchanged). Again for a known C-RNTI it updates; ue_id
 * PLAN_UE_ID_UNCHANGED keeps the F1 id bound (a capability that arrives by
 * C-RNTI alone) and does not create a UE. 0, -ENOENT, -ENOSPC. */
#define PLAN_UE_ID_UNCHANGED 0xffffffffu
int plan_on_ue_establish(struct plan *p, uint32_t ue_id, uint16_t c_rnti, uint8_t pdsch_proc_slots);
/* A logical channel of the UE with its QoS (TS 38.321 5.4.3.1 priorities;
 * the RLC entity is found in the entity table by ue_id/lcid) and, for a
 * DRB, the S-NSSAI of its DRB Information (F1AP): the RRM slice policy
 * entry it belongs to, if one is installed (plan_slice_policy_set). sst 0
 * = no S-NSSAI (an SRB). */
/* The QoS of the flow a DRB carries, as F1AP gives it (TS 38.473 9.3.1.45
 * QoS Flow Level QoS Parameters): the 5QI; for a non-standardised or not
 * pre-configured 5QI, the Dynamic 5QI Descriptor's Packet Delay Budget
 * (9.3.1.47, 9.3.1.51: units of 0.5 ms, 0..1023); for a GBR flow, the
 * Guaranteed Flow Bit Rate Downlink of its GBR QoS Flow Information
 * (9.3.1.46, 9.3.1.22: bit/s). */
struct plan_qos {
    uint8_t  fiveqi;
    uint32_t qfi;
    uint8_t  dynamic;          /* a Dynamic 5QI Descriptor was given      */
    uint16_t pdb_half_ms;      /* ... its Packet Delay Budget             */
    uint8_t  gbr;              /* GBR QoS Flow Information was given      */
    uint64_t gfbr_dl_bps;      /* ... its Guaranteed Flow Bit Rate DL     */
};
/* qos NULL: no QoS flow (an SRB). -EINVAL for a PDB above 1023. */
int plan_on_lch(struct plan *p, uint32_t ue_id, uint16_t c_rnti, uint8_t lcid, uint8_t lcg,
                uint8_t priority, uint32_t pbr_kbps, uint16_t bsd_ms, const struct plan_qos *qos,
                uint8_t sst, uint8_t sd_present, uint32_t sd);
/* A logical channel removed from the UE (F1AP DRB to Be Released, TS
 * 38.473 8.3.4): its queued SDUs are discarded, its priority leaves the
 * UE's scheduling, and the UE's slice follows its remaining DRBs. The
 * RLC entity is released separately (plan_rlc). */
int plan_on_lch_release(struct plan *p, uint32_t ue_id, uint8_t lcid);
/* Release the UE (F1 UE Context Release): its record, its RLC entities. */
int plan_on_ue_release(struct plan *p, uint32_t ue_id);

/* ---- downlink data ------------------------------------------------------------------ */
/* An SDU for a logical channel: an RRC PDU for an SRB, a PDCP PDU for a
 * DRB. Queued; RLC forms PDUs from it when the UE is scheduled. */
int plan_on_dl_sdu(struct plan *p, uint32_t ue_id, uint8_t drb_id, uint8_t lcid,
                   const uint8_t *sdu, uint32_t len);
/* An RLC PDU already formed for an SRB (an RLC AM STATUS PDU the DU's RLC
 * reassembly path built): multiplexed as it is under `lcid`. */
int plan_on_dl_rlc_pdu(struct plan *p, uint16_t c_rnti, uint8_t lcid,
                       const uint8_t *pdu, uint32_t len);
/* The DRB's downlink bytes the plan holds for this UE (flow control). */
uint32_t plan_dl_queued_bytes(const struct plan *p, uint32_t ue_id, uint8_t lcid);

/* ---- uplink receptions ----------------------------------------------------------------
 * One call per indication, carrying what the PHY reported for one UE (flags
 * say which parts are there). The UE is its RNTI, or with rnti 0 its F1 id. */

/* What the PHY reports of one PUSCH (CRC.indication: the HARQ result, the
 * timing advance and SINR it measured; the bytes of a decoded block). */
enum plan_pusch_part {
    PLAN_PUSCH_CRC = 1u << 0,   /* harq_id, crc_ok (TS 38.321 5.4.2)                       */
    PLAN_PUSCH_TA  = 1u << 1,   /* ta: 0..63, 31 = no change; a Timing Advance Command MAC
                                 * CE follows (TS 38.321 6.1.3.4)                           */
    PLAN_PUSCH_SNR = 1u << 2,   /* snr_q8: UL SINR, Q8 dB                                  */
    PLAN_PUSCH_RX  = 1u << 3,   /* rx_bytes of a decoded block: the uplink demand served
                                 * by that much (TS 38.321 5.4.5)                           */
};
struct plan_pusch_ind {
    uint16_t rnti; uint32_t ue_id;
    uint16_t sfn, slot;           /* the PUSCH's slot */
    uint8_t  parts;               /* enum plan_pusch_part */
    uint8_t  harq_id, crc_ok, ta;
    int16_t  snr_q8;
    uint32_t rx_bytes;
};
int plan_on_pusch(struct plan *p, const struct plan_pusch_ind *ind);
/* RX_Data.indication: the MAC PDU of a decoded PUSCH. */
int plan_on_ul_tb(struct plan *p, uint32_t ue_id, uint8_t drb_id,
                   const uint8_t *tb, uint32_t len);

/* What the PHY reports of one UE's UCI (UCI.indication: HARQ-ACK bits of
 * the codebook the UE sent in (sfn, slot), SR, CSI, the PUCCH SINR), or a
 * PHY's HARQ result per process. */
enum plan_uci_part {
    PLAN_UCI_HARQ     = 1u << 0,  /* ack[0..n_harq) = codebook bits harq_first.. (TS 38.213 9.1.3) */
    PLAN_UCI_HARQ_PID = 1u << 1,  /* harq_pid, pid_ack: a PHY that reports per process          */
    PLAN_UCI_SR       = 1u << 2,  /* a positive SR in (sfn, slot) (TS 38.213 9.2.4)               */
    PLAN_UCI_CQI      = 1u << 3,  /* cqi of transport block cqi_tb (1 with RI > 4, TS 38.214 5.2.2.1) */
    PLAN_UCI_RI       = 1u << 4,  /* ri                                                         */
    PLAN_UCI_SNR      = 1u << 5,  /* snr_q8: the PUCCH SINR, the PUCCH power loop's input
                                   * (TS 38.213 7.2.1)                                          */
    PLAN_UCI_CQI_SB   = 1u << 6,  /* sb_diff[0..n_sb): the two-bit sub-band differential CQI of
                                   * each sub-band of the reporting band, beside the wideband
                                   * cqi of the same report (TS 38.214 5.2.1.4, 5.2.2.1)        */
};
#define PLAN_UCI_HARQ_BITS 16u
struct plan_uci {
    uint16_t rnti; uint32_t ue_id;
    uint16_t sfn, slot;           /* the UCI's slot */
    uint8_t  parts;               /* enum plan_uci_part */
    uint8_t  harq_first, n_harq;
    uint8_t  ack[PLAN_UCI_HARQ_BITS];
    uint8_t  harq_pid, pid_ack;
    uint8_t  cqi, cqi_tb, ri;
    int16_t  snr_q8;
    uint8_t  n_sb;
    uint8_t  sb_diff[GNB_MAX_SUBBANDS];
};
int plan_on_uci(struct plan *p, const struct plan_uci *uci);
/* SRS.indication: the TPMI and, when the PHY measured one, the rank (0 = not
 * measured: the grant stays at one layer). The channel matrix is reduced to
 * these off the scheduler's thread (sched/gnb_srs_csi.h gnb_srs_parse_iq_report). */
int plan_on_srs_report(struct plan *p, uint16_t rnti, uint8_t tpmi, uint8_t rank);
/* An L1-RSRP report per SS/PBCH beam (TS 38.213 6: the UE reports the
 * beams it measures; the scheduler keeps the strongest per UE and pairs
 * UEs on different beams). rsrp_dbm holds `n` values, one per SS/PBCH
 * index. 0, or -ENOENT for an unknown C-RNTI. */
int plan_on_beam_report(struct plan *p, uint16_t rnti, const int16_t *rsrp_dbm, uint8_t n);

/* ---- observation ----------------------------------------------------------------------------- */
/* The counters, in one list: the struct's members and their names
 * (plan_stat_name) both come from it, so the two cannot disagree.
 * The last two are not counters but values of the moment. */
#define PLAN_STATS_FIELDS(X) \
    X(slots_run) X(emits) X(reemits)                                                                      \
    X(ra_preambles) X(rar_sent) X(rar_window_missed) X(msg3_ok) X(msg3_fail) X(msg4_sent) X(ra_abandoned) \
    /* PDCCH orders sent, and contention-free accesses the RAR completed                                  \
     * (TS 38.212 7.3.1.2.1, TS 38.321 5.1.4). */                                                         \
    X(pdcch_orders) X(cfra_done)                                                                          \
    /* Simultaneous users (policy max_active_ues): the UEs holding a HARQ                                 \
     * process now and at most, new transmissions of idle UEs deferred                                    \
     * because every place was held, the downlink HARQ blocks held at most,                               \
     * and new transmissions refused for want of a block. */                                              \
    X(active_ues) X(active_ues_max) X(active_waits) X(harq_blocks_max) X(harq_store_full)                 \
    /* The plan's work per slot, on this host's monotonic clock: the passes, their                        \
     * total and the longest (ns) - against the slot's duration in real time. */                          \
    X(passes) X(pass_ns_total) X(pass_ns_max)                                                             \
    /* Resources of the CSI-RS for tracking put on the air (TS 38.214 5.1.6.1.1). */                      \
    X(trs_resources)                                                                                      \
    /* Downlink PRS resources put on the air (TS 38.211 7.4.1.7.4). */                                    \
    X(prs_resources)                                                                                      \
    /* Occasions of a configured uplink grant armed (TS 38.321 5.8.2). */                                 \
    X(cg_occasions)                                                                                       \
    /* Activation and release PDCCHs of a type-2 grant (TS 38.213 10.2). */                               \
    X(cg_dcis)                                                                                            \
    /* Semi-persistent downlink assignments transmitted, and their                                        \
     * activation and release PDCCHs (TS 38.321 5.8.1, TS 38.213 10.2). */                                \
    X(sps_pdschs) X(sps_dcis)                                                                             \
    /* Retransmissions of a semi-persistent block, each scheduled by a                                    \
     * downlink assignment on the CS-RNTI (TS 38.321 5.3.1). */                                           \
    X(sps_retxs)                                                                                          \
    /* Dedicated measurement resources applied while a UE is connected                                    \
     * (plan_ue_res). */                                                                                  \
    X(ue_reconfigs)                                                                                       \
    /* L1-RSRP reports folded into the UEs' beam state, and downlink                                      \
     * transmissions that shared their resource blocks with another UE's                                  \
     * (TS 38.214 5.1: different DM-RS ports of the same CDM groups). */                                  \
    X(beam_reports) X(mu_pairs)                                                                           \
    /* Beam failure recoveries: preambles of a recovery resource received,                                \
     * and recoveries completed by a PDCCH to the UE's C-RNTI                                             \
     * (TS 38.321 5.17). */                                                                               \
    X(bfr_preambles) X(bfr_done)                                                                          \
    /* Uplink bandwidth part switches: grants carrying the bandwidth part                                 \
     * indicator of a new part (TS 38.213 12). */                                                         \
    X(ul_bwp_switches)                                                                                    \
    /* Downlink blocks placed on the sub-bands their UE reported best                                     \
     * (TS 38.214 5.2.1.4), rather than on the first free run. */                                         \
    X(dl_subband_placed)                                                                                  \
    /* Slot format indications sent (TS 38.213 11.1.1, DCI format 2_0). */                                \
    X(sfi_dcis)                                                                                           \
    /* Transmissions placed on symbols a UE's TDD-UL-DL-ConfigDedicated                                   \
     * took from the pattern's flexible ones (TS 38.213 11.1). */                                         \
    X(tdd_ded_pdschs) X(tdd_ded_puschs)                                                                   \
    X(dl_tbs) X(dl_bytes) X(dl_retx) X(ul_grants) X(ul_retx) X(ul_polls) X(bcch_tbs) X(harq_dtx)          \
    X(harq_ack) X(harq_nack) X(crc_ok) X(crc_fail) X(sr) X(cqi) X(srs_reports)                            \
    X(crc_missing)            /* PUSCHs whose CRC indication never came: taken as not received */         \
    X(pucch_armed) X(pucch_capped) X(srs_armed) X(prach_armed) X(uci_on_pusch)                                            \
    X(dl_slice_refusals) X(ul_slice_refusals)   /* allocations the RRM slice policy refused */            \
    X(dl_prb_collisions) X(ul_prb_collisions) X(no_candidate) X(tb_overflow)                              \
    X(dl_sdu_dropped) X(ul_rlc_push_fail)                                                                 \
    X(foreign_thread_calls)   /* calls refused: not on the plan's thread */                               \
    X(unknown_rnti)           /* events refused: an RNTI / UE the plan does not hold */                   \
    X(ul_rlc_status)          /* RLC STATUS PDUs handed to an AM transmitter */                           \
    X(rlc_max_retx)           /* RLC SDUs that reached maxRetxThreshold */                                \
    X(ue_lost)                /* UEs the scheduler released on its own */                                 \
    X(paging_tbs)             /* Paging messages transmitted (one per monitoring occasion) */             \
    X(paging_records)         /* records carried, once per paging occasion */                             \
    X(paging_deferred)        /* records moved to the UE's next paging occasion */                        \
    X(paging_short_messages)  /* P-RNTI DCIs carrying a Short Message */                                  \
    X(dl_data_prbs) X(ul_data_prbs)  /* PRBs of UE PDSCHs / PUSCHs (data, retransmissions included) */    \
    X(ues)                    /* UEs the scheduler holds now (not a counter) */                           \
    X(prb_ceiling)            /* the UE-data PRB ceiling in force now, 0 none (not a counter) */          \

struct plan_stats {
#define PLAN_STATS_MEMBER(name) uint64_t name;
    PLAN_STATS_FIELDS(PLAN_STATS_MEMBER)
#undef PLAN_STATS_MEMBER
};
/* Any thread: the owner reads the live values, others the snapshot of
 * a recent slot (the last, unless a reader was copying it then). */
void plan_stats(const struct plan *p, struct plan_stats *out);
/* The name of member i of struct plan_stats, "" past the last: the
 * counters by name (their values are the structure's, in its order). */
const char *plan_stat_name(unsigned i);

/* ==========================================================================
 * The scheduler's interface to the modules around it
 * ==========================================================================
 *
 * The scheduler is a function of the O-DU and of nothing else: every
 * caller of this header is a module of the DU. What the CU decides reaches
 * it only through the DU modules that terminate F1 (an RRC container, a
 * bearer configuration, downlink PDUs), as values and opaque bytes.
 *
 * Everything another DU module needs of the scheduler is in this header,
 * by who calls it; nothing outside `plan` reaches into odu/c/src/sched or
 * odu/c/src/plan for it. The O-DU's own adapter (src/up/l2_worker.c,
 * cp_ipc.c, nfapi_udp.c) and the test ABI (odu/c/sut/plan_sut.c)
 * are written against the same functions, so what is tested is what runs.
 *
 *   the configuration source (O1 / the RRC projection)   plan_configure, plan_config_get, plan_mib_table,
 *                                                        plan_si_set, plan_slice_policy_*
 *   the DU's F1 termination:
 *     UE context handler (F1AP UE CONTEXT SETUP/RELEASE) plan_on_ue_*, plan_on_lch[_release], plan_rlc
 *     RRC message transfer (F1AP UL/DL RRC MESSAGE)      plan_on_msg3 / plan_on_msg4_rrc, plan_on_dl_sdu (SRBs)
 *     F1-U (NR-U) downlink                               plan_on_dl_sdu (DRBs); uplink SDUs leave by plan_ops
 *   the DU's CellGroupConfig builder (TS 38.473 9.3.1.26:
 *     the DU-to-CU RRC container is built in the DU)     plan_ue_dedicated_for, plan_ue_meas_gap
 *   L1 behind nFAPI P7 (indications in, requests out)    plan_on_slot, plan_on_rach, plan_on_pusch, plan_on_ul_tb,
 *                                                        plan_on_uci, plan_on_srs_report; plan_ops.emit
 *   paging (F1AP PAGING)                                 plan_paging_add
 *   the RIC, E3, the dApps                               plan_lch_priority_set, plan_prb_ceiling_set, plan_ue_kpi
 *   operations (counters, the air frame)                 plan_stats, plan_stat_name, plan_slot_info
 *
 * One cell per process: the cell parameters, the radio profile and the
 * scheduling policy are installed once for the process (plan_configure);
 * a `struct plan` is the scheduler of that cell.
 */
struct gnb_sched_policy;
struct gnb_si_schedule;

/* ---- configuration ------------------------------------------------------- */
enum plan_cfg_result {
    PLAN_CFG_OK = 0,
    PLAN_CFG_BAD_CELL = -4097,   /* gnb_cell_params_validate_and_derive refused */
    PLAN_CFG_BAD_RADIO = -4098,  /* gnb_radio_cfg validation refused              */
    PLAN_CFG_BAD_POLICY = -4099, /* gnb_sched_policy validation refused           */
    PLAN_CFG_BAD_SLICES = -4100, /* the RRM slice policy refused (gnb_slice.h)    */
    PLAN_CFG_BUSY = -4101,       /* the cell or radio profile of a running plan   */
    PLAN_CFG_BAD_TIMING = -4102, /* plan_init: the timing does not fit the pattern (plan_config_check) */
    PLAN_CFG_BAD_PAGING = -4103,   /* plan_init: the paging configuration leaves a paging occasion the
                                  * cell cannot serve (plan_paging.c, every reason logged) */
};
/* Validate everything given, then install it (NULL: leave as installed).
 * The structures are copied. Nothing is installed unless all of it is
 * valid: a refusal leaves every value in force and says which structure
 * failed; the reason is in the log. The cell and the radio profile cannot
 * change while a plan runs (PLAN_CFG_BUSY). A policy may change at any
 * time from any thread: it takes effect whole from the next slot the
 * plan starts, the values the plan copied from it included. */
int plan_configure(const struct gnb_cell_params *cell, const struct gnb_radio_cfg *radio,
                   const struct gnb_sched_policy *policy);
/* What is installed (any thread), copied into each non-NULL argument: the
 * latest accepted, in force from the next slot. 0, or -ENODATA when one
 * asked for is not installed. */
int plan_config_get(struct gnb_cell_params *cell, struct gnb_radio_cfg *radio, struct gnb_sched_policy *policy);
/* The RRM slice policy: the NRCellDU's RRMPolicyRatio entries with
 * resourceType PRB / PRB_DL / PRB_UL, one per S-NSSAI (sched/gnb_slice.h).
 * Takes effect from the next slot planned; 0 entries clears it. Returns
 * PLAN_CFG_OK or PLAN_CFG_BAD_SLICES. */
int      plan_slice_policy_set(const struct gnb_slice_policy *list, unsigned n);
unsigned plan_slice_policy_get(struct gnb_slice_policy *out, unsigned cap);
/* The MIB payloads per SFN (64 x 3 octets) the SS/PBCH block carries. */
int plan_mib_table(const uint8_t *tbl);
/* System information as the RRC store holds it (si_type 1 = SIB1; TS
 * 38.473 SItype 2..32 with its SIB1 schedule), in that order: the schedule
 * (NULL: unchanged), the payload (NULL: unchanged), broadcast on / off
 * (-1: unchanged). 0, or the first refusal. */
int plan_si_set(uint8_t si_type, const uint8_t *payload, uint32_t len,
                const struct gnb_si_schedule *schedule, int enable);
/* The logical channel prioritisation parameters of the SRBs (TS 38.331
 * 9.2.1: priority, prioritisedBitRate in kB/s with 0xffffffff infinity,
 * bucketSizeDuration in ms). */
void plan_srb_lcp(uint8_t priority, uint32_t pbr_kbps, uint16_t bsd_ms);
/* What the scheduler keeps per process outside a `struct plan` - the RNTI
 * allocator, the SI store, the RLC entity table - back to empty: between
 * two cells or two test scenarios in one process. */
int plan_process_reset(void);

/* ---- bearers: the RLC entity of a logical channel (TS 38.322 5.1) ----------
 * The plan's RLC entities. Establishing an LCID that already has one
 * replaces it; re-establishment and release discard what the plan still
 * queues for that channel ("discard all RLC SDUs, RLC SDU segments, and
 * RLC PDUs, if any", TS 38.322 5.1.2 / 5.1.3). On the plan's thread. */
enum plan_rlc_op {
    PLAN_RLC_ESTABLISH = 1,     /* cfg / cfg_len the binding's; NULL: the default SRB1 (TS 38.331 9.2.1) */
    PLAN_RLC_REESTABLISH = 2,   /* TS 38.322 5.1.2 */
    PLAN_RLC_RELEASE = 3,       /* TS 38.322 5.1.3 */
};
int plan_rlc(struct plan *p, uint32_t ue_id, uint8_t lcid, enum plan_rlc_op op, const void *cfg, uint32_t cfg_len);

/* ---- a UE's share of the dedicated configuration ---------------------------
 * What the scheduler fixes per UE and the CellGroupConfig the DU builds for
 * that UE (TS 38.473 9.3.1.26, DU to CU RRC Information) must carry:
 * pure functions of the C-RNTI and the installed configuration, so the
 * RRC message and the receptions the scheduler arms agree by construction. */
struct plan_ue_dedicated {
    uint16_t sr_period_slots, sr_offset_slots;   /* SchedulingRequestResourceConfig periodicityAndOffset */
    /* PUCCH format 0 initialCyclicShift (TS 38.211 6.3.2.3): the one the
     * scheduler assigned when it admitted the UE; sr_pucch_assigned 0 =
     * the C-RNTI holds none (not admitted, or released). */
    uint8_t  sr_pucch_cyclic_shift;
    uint8_t  sr_pucch_assigned;
    /* PUCCH format 1 (TS 38.211 6.3.2.4.1): the resource's format, its
     * symbols, and the time-domain orthogonal cover code the scheduler
     * gave this UE beside the cyclic shift - the PUCCH-Resource the UE
     * is sent must carry the same pair. */
    uint8_t  sr_pucch_format;
    uint8_t  sr_pucch_num_symbols;
    uint8_t  sr_pucch_time_domain_occ;
    uint16_t csi_report_period_slots, csi_report_offset_slots;   /* CSI-ReportPeriodicityAndOffset */
    uint16_t pucch_f2_prb, pucch_f2_second_hop_prb;             /* the UE's format-2 block */
    /* The PRB of the UE's format-0 / format-1 resource (the pool's block it
     * was given beside its cyclic shift; meaningful with sr_pucch_assigned). */
    uint16_t sr_pucch_prb;
};
int plan_ue_dedicated_for(uint16_t c_rnti, struct plan_ue_dedicated *out);
/* The sub-band CQI indices the UE's last report left (TS 38.214 5.2.1.4):
 * how many it holds, with the first `max` of them written to `out`.
 * -ENOENT when the plan holds no such UE. On the plan's thread. */
int plan_ue_subband_cqi(struct plan *p, uint16_t c_rnti, uint8_t *out, unsigned max);

/* ---- configuration consistency ----------------------------------------------
 * The radio profile's timing against the cell's TDD slot map, as a whole:
 * each value can be valid on its own and the set still describe a cell
 * that admits no UE or never schedules one direction. Checks the
 * configuration in force for a plan running slot_advance slots ahead;
 * returns 0 or the findings (bits below), each also logged with the field
 * and the clause. plan_init refuses to run on any. Any thread. */
enum plan_cfg_finding {
    PLAN_CFG_F_INCOMPLETE       = 1u << 0,   /* cell, radio profile or policy missing          */
    PLAN_CFG_F_DIRECTIONS       = 1u << 1,   /* no downlink or no uplink slot                  */
    PLAN_CFG_F_MSG4_ACK_SLOT    = 1u << 4,   /* Msg4 + K1 not uplink (TS 38.213 9.2.3)          */
    PLAN_CFG_F_MSG3_REACH       = 1u << 5,   /* no row's K2 + delta from the RAR slot to uplink */
    PLAN_CFG_F_UL_GRANT_REACH   = 1u << 6,   /* no downlink slot's K2 reaches uplink            */
    PLAN_CFG_F_HARQ_ACK_REACH   = 1u << 7,   /* no PDSCH slot's k1 reaches uplink               */
    PLAN_CFG_F_SR_SLOT          = 1u << 8,   /* an SR occasion off the uplink slots             */
    PLAN_CFG_F_CSI_REPORT_SLOT  = 1u << 9,   /* no uplink CSI report offset                    */
    PLAN_CFG_F_CSI_RS_SLOT      = 1u << 10,  /* a CSI-RS occasion off the downlink symbols       */
    PLAN_CFG_F_PRACH_OCCASION   = 1u << 11,  /* no PRACH occasion in an uplink slot (38.213 8.1) */
    PLAN_CFG_F_RAR_WINDOW       = 1u << 12,  /* no RAR within ra-ResponseWindow (38.321 5.1.4)   */
    PLAN_CFG_F_PUCCH_OVERLAP    = 1u << 13,  /* the common PUCCH set overlaps a dedicated one    */
    PLAN_CFG_F_MSG3_FDRA        = 1u << 14,  /* the first Msg3 has no RAR frequency field (8.3)   */
    PLAN_CFG_F_PDCCH_LIMIT      = 1u << 15,  /* a slot's search spaces exceed Tables 10.1-2/10.1-3 */
    PLAN_CFG_F_TA_KEEPALIVE     = 1u << 16,  /* the keep-alive margin is not inside the TAT (38.321 5.2) */
    PLAN_CFG_F_TYPE1_ROWS       = 1u << 17,  /* the PDSCH rows give UEs different Type-1 codebooks (38.213 9.1.2.1) */
    PLAN_CFG_F_TYPE1_SIZE       = 1u << 18,  /* a Type-1 codebook exceeds the format-2 PUCCH (38.213 9.1.2.1) */
    PLAN_CFG_F_GRID             = 1u << 19,  /* a radio resource lies outside the slot, CORESET#0 or carrier */
    PLAN_CFG_F_SFI              = 1u << 20,  /* the slot format indication does not fit the pattern (38.213 11.1.1) */
    PLAN_CFG_F_SUBBAND          = 1u << 21,  /* the sub-band size is not one Table 5.2.1.4-2 gives this BWP (38.214 5.2.1.4) */
    PLAN_CFG_F_NTN_HORIZON      = 1u << 22,  /* 2^mu K_offset carries the bookings past the plan's slot ring (38.213 4.2) */
    PLAN_CFG_F_HARQ_BITS        = 1u << 23,  /* more HARQ processes than the DCI's process number field names (38.212 7.3.1.2.2) */
    PLAN_CFG_F_SLOT_PDUS        = 1u << 24,  /* a per-slot UE cap above the PDSCHs / PUSCHs one slot's messages carry */
    PLAN_CFG_F_TB_STORE         = 1u << 25,  /* the cell's largest transport block (TBS_LBRM) exceeds the build's HARQ store or slot arena */
    PLAN_CFG_F_DCI_SIZE         = 1u << 26,  /* the DCI 1_1 / 0_1 fields of the profile do not fit its payload size (38.212 7.3.1) */
};
/* Findings that do not stop the plan: the configuration runs, below what
 * it asks for, and the start warns (plan-config-advisory). A build whose
 * HARQ store is short of the cell's largest block shrinks those blocks:
 * the peak is the build's. */
#define PLAN_CFG_ADVISORY (PLAN_CFG_F_TB_STORE)
unsigned plan_config_check(uint8_t slot_advance);

/* The HARQ-ACK timing set (dl-DataToUL-ACK) the cell's pattern needs: for
 * each PDSCH-carrying slot the smallest k1, at or above the policy's UE
 * processing floor, that lands in an uplink slot (TS 38.213 9.2.3), in
 * ascending order. For the RRC layer that builds PUCCH-Config (TS 38.331
 * allows 1..8 values of 0..15). Returns the count, -E2BIG when the pattern
 * needs more than cap or than 8, -ENODATA without a cell. Any thread. */
int plan_harq_ack_timing_set(uint8_t *k1_out, unsigned cap);

/* ---- the air frame ------------------------------------------------------------ */
struct plan_slot_info {
    uint8_t direction;        /* enum gnb_slot_dir                                  */
    uint8_t dl_symbols;       /* leading downlink symbols (TS 38.213 11.1)          */
    uint8_t ul_symbols;       /* trailing uplink symbols (TS 38.213 11.1)           */
    uint8_t carries_pdsch;    /* a downlink slot, or a special slot with a PDSCH row */
    uint8_t carries_pusch;    /* an uplink slot; on paired spectrum every slot is one */
    uint8_t slot_format;      /* its row of TS 38.213 Table 11.1.1-1, 255 when the table
                               * has none (the cell can then announce no format)        */
    uint8_t prach_occasion;   /* a PRACH slot of the configured index with a valid
                               * occasion (TS 38.213 8.1), which the plan arms     */
};
int plan_slot_info(uint16_t sfn, uint16_t slot, struct plan_slot_info *out);
/* HARQ processes per UE and direction (nrofHARQ-ProcessesForPDSCH of the
 * PDSCH-ServingCellConfig the DU signals; TS 38.214 5.1). */
unsigned plan_harq_processes(void);
/* The cell's capacity: UEs it admits and HARQ processes per UE, each at
 * most the build's bound (GNB_MAX_UES, GNB_HARQ_DEPTH). Before a plan
 * starts. 0, or -EINVAL when either is 0 or above the bound. */
int plan_capacity_set(unsigned max_ues, unsigned harq_processes);

#endif /* GNB_PLAN_H */
