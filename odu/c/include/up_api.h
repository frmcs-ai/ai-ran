/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * up_api.h — public API of liboduup (the ODU C data path).
 *
 * This is the ONLY header cgo (in internal/bridge) is allowed to
 * #include. Everything the Go control plane needs to drive the C
 * data path lives here. Keep it narrow.
 *
 * Design rules:
 *   - All calls validate inputs then enqueue commands on the CP->UP
 *     ring. They do NOT mutate live L2 state.
 *   - All buffers passed from Go are copied by C if C retains them
 *     past the call return.
 *   - No Go pointers stored in any C struct — not even via cgo.Handle.
 *
 * Scope vs the gNB reference: the ODU does NOT terminate PDCP or
 * SDAP — those live in CU-UP. RRC also lives in CU-CP. The ODU sees
 * RLC and MAC only; DL SDUs delivered here are already PDCP-protected
 * payloads received over F1-U, and SRB-borne RRC messages are opaque
 * octet strings.
 */
#ifndef ODU_UP_API_H
#define ODU_UP_API_H

#include <stdint.h>
#include "sched/gnb_slice.h"
#include <stddef.h>
#include "gnb_si.h"
#include "plan/plan.h"

#ifdef __cplusplus
extern "C" {
#endif

/* Config struct. Layout is C-owned; fields added here are mirrored
 * in bridge.Config (internal/bridge/bridge.go). */
typedef struct gnb_up_config {
	uint32_t max_ues;          /* required configured admission capacity */
	uint32_t harq_processes;   /* derived from configured RRC enumeration */
	uint32_t ra_load_window_ms;/* local Backoff Indicator observation policy */
    uint32_t cmd_ring_slots;   /* CP->UP command ring depth (power of 2) */
    uint32_t event_ring_slots; /* UP->CP event ring depth (power of 2) */
    uint32_t nfapi_slot_ring_slots; /* PNF SLOT.ind ring depth (power of 2) */

    /* Explicit nFAPI P7 mode selection (SCF 222.10 §4.2). 0 selects
     * the typed internal PHY simulator. 1 bridges tx_ring/rx_ring to
     * an external PHY/PNF over UDP at
     * nfapi_peer_addr:nfapi_peer_port, binding locally on
     * nfapi_bind_port. Mirrored in bridge.Config. */
    uint8_t  nfapi_external;
    uint16_t nfapi_bind_port;
    uint16_t nfapi_peer_port;
    char     nfapi_bind_addr[46];
    char     nfapi_peer_addr[46];

    /* oai-pnf peer profile: re-frame P7 to OAI's 18-byte header on
     * the wire, absorb TIMING_INFO, and let the PNF's SLOT.indication
     * drive the L2 slot clock. 0 selects the ue-sim dialect. */
    uint8_t  nfapi_oai_profile;
    /* Peer/PHY P7 feature capabilities. These are negotiated or selected
     * by the deployment, not inferred from the profile name. Zero disables
     * emission and is the fail-closed value; the Go boundary proves each
     * key was present. */
    uint8_t  nfapi_phy_supports_srs;
    uint8_t  nfapi_phy_supports_csi_rs;
    uint8_t  nfapi_phy_supports_pucch;
    /* The PHY transmits the downlink PRS PDU (SCF 3.4.2.4a); off, a radio
     * profile with a PRS resource is refused. */
    uint8_t  nfapi_phy_supports_prs;
    /* The PHY decodes UCI multiplexed on a PUSCH (the puschUci part of
     * the PUSCH PDU, SCF 3.4.3.2, reported in a UCI.indication PUSCH
     * PDU, 3.4.9.1). Off: the scheduler never puts a UE's PUSCH and its
     * PUCCH in one slot. The OAI reference PHY has no such receiver. */
    uint8_t  nfapi_phy_supports_uci_on_pusch;
    /* The PHY receives transform-precoded (DFT-s-OFDM) PUSCHs (SCF PARAM
     * DFTS_OFDM_SUPPORT); off, a radio profile enabling transform
     * precoding is refused (plan_cfg.phy_dfts_ofdm). */
    uint8_t  nfapi_phy_supports_dfts_ofdm;
    /* The PUSCH PT-RS ports the PHY receives (SCF PARAM pusch-Max-PTRS-Ports,
     * 0..2); 0 refuses a radio profile with PTRS-UplinkConfig
     * (plan_cfg.phy_pusch_ptrs_ports). */
    uint8_t  nfapi_phy_pusch_max_ptrs_ports;

    /* Local diagnostic policy. Zero explicitly disables each log stream;
     * no C-side cadence is substituted. */
    uint16_t oai_stats_log_period_frames;    /* zero or 1..1024 frames */
    uint32_t emit_timing_log_every_errors;   /* zero or sample interval */

    /* Slot timing of the MAC/PHY boundary: on every SLOT.indication N the
     * MAC schedules slot N + nfapi_slot_advance, then N+1 + advance on the
     * next indication. One fixed number per deployment (internal simulator
     * vs rfsim vs fronthaul RU vs Aerial), bounded by the P5-negotiated
     * timing window; the typed internal PHY uses the same lead. */
    uint16_t nfapi_slot_advance;
    uint8_t  nfapi_timing_window;

    /* Internal/integrated-PHY runtime values. These are copied
     * from the resolved SMO/local configuration without C fallbacks. */
    uint16_t nfapi_phy_id;
    uint8_t  nfapi_internal_mu;
    uint16_t nfapi_internal_ul_k2_min;
    uint16_t nfapi_internal_pending_entries;

    /* Local deployment policy. None of these values is fixed by an
     * on-air protocol: they size queues or bound host-side polling,
     * catch-up and shutdown work. Zero means missing configuration and
     * is rejected by gnb_up_init(). */
    uint32_t f1u_rx_ring_slots;          /* power-of-two queue depth */
    uint16_t l2_max_catchup_slots;       /* internal-clock burst bound */
    uint32_t worker_idle_sleep_us;       /* empty-ring poll cadence */
    uint32_t shutdown_drain_timeout_ms;  /* total bounded drain time */
    uint32_t shutdown_drain_poll_us;     /* drain recheck cadence */
    uint32_t f1u_ddds_period_ms;         /* delivery-status cadence */
    uint32_t f1u_desired_buffer_bytes;   /* advertised healthy window */

    /* GTP-U path supervision is also local deployment policy. When
     * enabled, all three non-zero values are mandatory; disabled means
     * no keepalive thread and requires all three values to be zero. */
    uint8_t  gtp_keepalive_enabled;
    uint32_t gtp_keepalive_poll_ms;
    uint32_t gtp_keepalive_echo_period_ms;
    uint32_t gtp_keepalive_miss_threshold;
} gnb_up_config_t;

/* Lifecycle */
int  gnb_up_init(const gnb_up_config_t *cfg);
int  gnb_up_launch_workers(void);
/* OAI-profile operational evidence: accepted SLOT.indication count and
 * monotonic receive age in milliseconds (-1 means never observed). */
int  gnb_up_p7_liveness(uint64_t *count, int64_t *age_ms);
void gnb_up_shutdown(void);

/* Event-drain integration. Returns the eventfd the Go drain
 * goroutine should block on, or -1 if not yet initialised. */
int  gnb_up_event_fd(void);

/* Drain one event off the UP->CP ring into caller buffer.
 * Returns 0 on success and sets *out_len; -1 if ring is empty. */
int  gnb_up_event_drain(void *buf, uint32_t bufsz, uint32_t *out_len);

/* Round-trip smoke test: enqueue CMD_PING. The CP-IPC worker will
 * post an EV_PONG with the same nonce onto the event ring. */
int  gnb_up_ping(uint32_t nonce);

/* Inject one complete SCF P7 frame (testing aid). The frame uses the
 * typed eight-octet header and codecs declared by nfapi_p7.h. */
int  gnb_up_nfapi_tx(const void *frame, size_t frame_len);

/* Inject a DL SDU into the L2 pipeline (RLC -> MAC -> nFAPI). The
 * SDU is treated as already-PDCP-encrypted/integrity-protected payload
 * arriving from F1-U for the given DRB/LCID. */
int  gnb_up_dl_sdu(uint32_t ue_id, uint8_t drb_id, uint8_t lcid,
                   const void *sdu, size_t sdu_len);

/* Simulate PHY delivering a UL TB to L2 (the MAC PDU same layout the
 * DL path produces). ue_id + drb_id are attached so the bridge knows
 * which F1-U tunnel to forward the resulting SDU on. SDU surfaces as
 * an EV_UL_SDU event on the drain goroutine. */
int  gnb_up_inject_ul_tb(uint32_t ue_id, uint8_t drb_id,
                         const void *tb, size_t tb_len);

/* Synchronous SRB (DCCH) uplink RLC-AM reassembly — runs the per-
 * (UE,LCID) AM entity in the caller's thread (no cmd_ring/l2_worker
 * round-trip). Feeds one AMD PDU, returns the reassembled RRC container
 * (AMD header stripped) in sdu_out and, when the receiver owes one
 * (§5.3.4), the STATUS PDU in status_out for the DU to send DL. Either
 * length may come back 0. Returns 0 on success, <0 on error. */
int  gnb_up_srb_ul_reassemble(uint32_t ue_id, uint8_t lcid,
                              const void *pdu, size_t pdu_len,
                              void *sdu_out, size_t sdu_cap, uint32_t *sdu_len,
                              void *status_out, size_t status_cap,
                              uint32_t *status_len);

/* HARQ feedback. The L2 worker stashes every emitted TB in the HARQ
 * table. nack=0 frees the slot; nack=1 retransmits the stashed TB. */
int  gnb_up_harq_feedback(uint32_t ue_id, uint8_t harq_pid, int nack);

/* UCI CQI report, 0..15.
 * TS 38.214 5.2.2.1: "The CQI indices and their interpretations are
 * given in Table 5.2.2.1-2 or Table 5.2.2.1-4 for reporting CQI
 * based on QPSK, 16QAM and 64QAM".
 * Drives DL link
 * adaptation: the slot scheduler maps CQI → MCS → TBS for every
 * PRB allocation granted to this UE. */
int  gnb_up_cqi_report(uint32_t ue_id, uint8_t cqi);

/* UE context */
int  gnb_up_ue_context_setup  (uint32_t ue_id, const void *cfg, size_t cfg_len);
int  gnb_up_ue_context_modify (uint32_t ue_id, const void *delta, size_t delta_len);
int  gnb_up_ue_context_release(uint32_t ue_id);

/* DL SRB PDU — F1AP DL RRC MESSAGE TRANSFER.
 * TS 38.473 8.4.1: "The purpose of the Initial UL RRC Message
 * Transfer procedure is to transfer the initial RRC message to the
 * gNB-CU"; 8.4.2 carries the answer back down.
 * It lands
 * here. ODU treats the PDU as opaque; it's just an SRB octet string
 * to forward via MAC. */
int  gnb_up_dl_srb_pdu(uint32_t ue_id, uint8_t srb_id,
                       const void *pdu, size_t len);

/* Record a UE's Contention Resolution Identity (the 6-octet Msg3 CCCH
 * SDU) against its C-RNTI so the configured RRCSetup can be emitted by
 * the RA path when the CU transfer arrives. */
void gnb_up_set_contention_id(uint16_t c_rnti, const uint8_t id[6]);

/* oai-pnf connected-mode DL: stage a downlink SRB PDU (e.g. an RLC-AM
 * STATUS ACK) for the l2_worker slot loop to emit as PDCCH(C-RNTI)+PDSCH
 * toward the PNF/UE. Bypasses cmd_ring (starved in the oai-pnf profile). */
int  gnb_up_set_pending_dl_srb(uint16_t c_rnti, uint8_t lcid,
                               const void *data, size_t len);

/* Install the codec-generated MIB table: 64 BCCH-BCH-Message UPER
 * encodings (3 bytes each), one per systemFrameNumber value, produced by
 * the RRC codec (odu/internal/sib BuildMIBTable). The broadcaster
 * indexes it by the transmit frame's six SFN MSBs — the live SFN is in
 * the codec-generated bytes, with no bit-splicing on the emission path. */
int  gnb_up_mib_table(const void *tbl /* 64 * 3 bytes */);

/* Scheduler QoS: configure a logical channel (DRB/SRB) for the UE -
 * LCP priority, prioritised bit rate (kbps; 0xffffffff = infinite),
 * bucket size duration (ms), the 5QI it carries, its QFI and, for a
 * DRB, the S-NSSAI of its F1 DRB Information (sst 0 = none): the RRM
 * slice policy entry the UE's PRBs are counted against. */
int  gnb_up_lch_qos(uint32_t ue_id, uint16_t c_rnti,
                    uint8_t lcid, uint8_t lcg, uint8_t prio,
                    uint32_t pbr_kbps, uint16_t bsd_ms, uint8_t fiveqi, uint32_t qfi,
                    uint8_t sst, uint8_t sd_present, uint32_t sd);

/* The RRM slice policy of the cell: the NRCellDU's RRMPolicyRatio entries
 * with resourceType PRB / PRB_DL / PRB_UL (sched/gnb_slice.h), applied
 * by the scheduler from the next slot. 0 entries clears it. */
int  gnb_up_slice_policy_set(const struct gnb_slice_policy *list, unsigned n);

/* Scheduler feedback: a UL PUSCH was received for c_rnti (bytes of MAC
 * PDU, crc_ok from the PHY). Consumes the UE's UL demand and frees /
 * marks its UL HARQ process. */
void gnb_up_ul_rx_note(uint16_t c_rnti, uint32_t bytes, int crc_ok);

/* oai-pnf connected-mode DL RRC: PDCP-frame + RLC-AM-wrap a CU-originated
 * SRB RRC PDU and stage it for the l2_worker DL SRB emitter. */
int  gnb_up_dl_srb_rrc(uint32_t ue_id, uint16_t c_rnti, uint8_t srb_id,
                       const void *rrc, size_t rrc_len);

/* Cell config push (driven by F1 SETUP / gNB-DU CONFIGURATION UPDATE).
 * `cfg` must be a complete `struct gnb_cell_params` (gnb_cell.h) of size
 * cfg_len. It is validated before install; NULL and invalid cells are
 * rejected. The C data path reads the stored cell via gnb_up_cell(). */
int  gnb_up_cell_config(uint32_t cell_id, const void *cfg, size_t cfg_len);

/* Read-only pointer to the active cell params, or NULL if not yet
 * configured. Valid for the lifetime of the C runtime. */
struct gnb_cell_params;
const struct gnb_cell_params *gnb_up_cell(void);

/* F1 downlink delivery.
 * TS 38.304 7.1: "The UE monitors one paging occasion (PO) per DRX
 * cycle".
 * Paging queues a
 * PF/PO-scheduled PCCH record (ue_index = 10-bit paging index,
 * drx_rf = cycle in radio frames). SI broadcast stores/toggles an
 * Other-SI payload for periodic BCCH emission. Local TS 38.473
 * v19.3.0 clause 8.6.1 says this procedure commands the gNB-DU to
 * broadcast the requested Other SI.
 *
 * For SI types 2..32, schedule is required whenever a payload is
 * stored or broadcast is enabled. Its physical values must match the
 * schedule encoded in SIB1 and its slots_per_frame must equal the
 * active cell. A pure disable may pass NULL. Type 1 is the SIB1 payload
 * store: it must be disabled here and uses the separately configured
 * SSB/SIB1 cadence, so its schedule must be NULL. */
int  gnb_up_si_broadcast(uint8_t si_type, int enable,
                         const void *payload, size_t payload_len,
                         const struct gnb_si_schedule *schedule);

/* SIB1's paging plan (PCCH-Config, pagingSearchSpace) and other-SI search
 * space (searchSpaceOtherSystemInformation), as the scheduler reads them
 * (plan_cfg.paging / plan_cfg.other_si), for the scheduler the worker
 * starts next. NULL leaves one as it is. 0, or -EINVAL. */
int  gnb_up_plan_bcch(const struct plan_paging_cfg *paging,
                      const struct plan_other_si_cfg *other_si);

/* Page a UE (F1AP PAGING, TS 38.473 8.7): the UE Identity Index value
 * (TS 38.304 7.1 UE_ID), the UE's paging cycle in radio frames (0: none
 * given), the Paging Identity (id_type 0: 5G-S-TMSI, 6 octets; 1: full
 * I-RNTI, 5 octets; most significant first) and the access type. Queued
 * for the worker's plan (plan_paging_add). 0, -EINVAL, -ENOSPC. */
int  gnb_up_paging_add(uint16_t ue_identity_index, uint16_t drx_rf, uint8_t id_type,
                       const uint8_t *id, uint32_t id_len, uint8_t non3gpp);

/* The RRC encoder of a Paging message (a PCCH-Message whose
 * pagingRecordList holds n records), for the scheduler's RRC seam
 * (plan_rrc_api): records flat, 8 octets each - id_type, the 6 identity
 * octets, non3gpp. 0 and *len, or negative. Registered before the cell
 * starts; none registered, the cell pages nothing. */
typedef int (*gnb_up_paging_encoder_fn)(const uint8_t *flat, unsigned n,
                                        uint8_t *out, uint32_t cap, uint32_t *len);
void gnb_up_set_paging_encoder(gnb_up_paging_encoder_fn fn);

/* RLC entity lifecycle.
 * TS 38.322 5.1.1: "When upper layers request an RLC entity
 * establishment, the UE shall: - establish a RLC entity; - set the
 * state variables of the RLC entity to initial values".
 * Mode: 0=TM, 1=UM, 2=AM.
 * sn_size in bits (UM:6/12, AM:12/18). */
int  gnb_up_rlc_establish(uint32_t ue_id, uint8_t lcid, uint8_t mode,
                          uint8_t sn_size,
                          uint32_t t_reassembly_ms,
                          uint32_t t_poll_retransmit_ms,
                          uint32_t t_status_prohibit_ms,
                          uint32_t poll_pdu, uint32_t poll_byte,
                          uint32_t max_retx_threshold);
int  gnb_up_rlc_reestablish(uint32_t ue_id, uint8_t lcid);
int  gnb_up_rlc_release    (uint32_t ue_id, uint8_t lcid);

/* MAC entity lifecycle (§5.12 is the reset).
 * TS 38.321 5.11: "When a reconfiguration of the MAC entity is
 * requested by upper layers, the MAC entity shall: ... apply
 * immediately the configurations received from upper layers". */
int  gnb_up_mac_establish(uint32_t ue_id, uint16_t c_rnti);

/* Hand the CU's RRCSetup (F1AP DL RRC Message Transfer on SRB 0) down as
 * this UE's Msg4 payload: the l2 worker emits it with the UE's stored
 * Contention Resolution Identity.
 * TS 38.321 5.1.5: "start or restart the
 * ra-ContentionResolutionTimer in the first symbol after the end of
 * the Msg3 transmission".
 * oai-pnf profile. */
int  gnb_up_msg4_from_cu(uint16_t c_rnti, const void *rrc, size_t len);

/* Hand the CU's RRCSetup (F1AP DL RRC Message Transfer on SRB 0) down as
 * this UE's Msg4 payload: the l2 worker emits it with the UE's stored
 * Contention Resolution Identity.
 * TS 38.321 5.1.5: "start or restart the
 * ra-ContentionResolutionTimer in the first symbol after the end of
 * the Msg3 transmission".
 * oai-pnf profile. */
int  gnb_up_msg4_from_cu(uint16_t c_rnti, const void *rrc, size_t len);
int  gnb_up_mac_reset    (uint32_t ue_id);
int  gnb_up_mac_release  (uint32_t ue_id);

/* ───── GTP-U socket lifecycle + TEID management ─────────────────
 *
 * Bring up the F1-U socket toward the CU-UP. Address and non-zero port
 * are required deployment configuration; no wildcard-address or port
 * fallback is supplied here. */
int  gnb_up_f1u_open(const char *bind_addr, uint16_t bind_port);
void gnb_up_f1u_close(void);

/* Allocate a fresh local F1-U TEID for (ue, drb). */
uint32_t gnb_up_teid_alloc(uint32_t ue_id, uint8_t drb_id);

/* Bind the CU-UP-side TEID + addr discovered from F1AP UEContext
 * Setup. */
int  gnb_up_teid_bind_remote(uint32_t local_teid, uint32_t remote_teid,
                             const char *peer_addr, uint16_t peer_port);

/* Release one TEID binding. */
int  gnb_up_teid_release(uint32_t local_teid);
/* The F1-U tunnel of a UE's DRB (F1AP DRB to Be Released): 0, or the
 * lookup's error when the DRB has none. */
int  gnb_up_teid_release_ue_drb(uint32_t ue_id, uint8_t drb_id);

/* ---- RIC / E3 / dApp controls (plan.h, "RIC / E3 / dApp control") ---------------
 * Each runs on the scheduler's thread; the caller waits for its verdict.
 * -ENODEV before the scheduler runs. */
struct plan_ue_kpi;
/* A logical channel's LogicalChannelConfig priority, 1 (highest) .. 16, for
 * validity_ms (0: until changed); priority 0 gives the configured one back.
 * 0; -ENOENT no such UE or channel; -ERANGE. */
int  gnb_up_lch_priority_set(uint32_t ue_id, uint8_t lcid, uint8_t priority, uint32_t validity_ms);
/* A PRB ceiling for UE data per slot, both directions, for validity_ms (0:
 * until changed); 0 lifts it; a new one replaces the one in force. */
int  gnb_up_prb_ceiling_set(uint16_t max_prb, uint32_t validity_ms);
/* The scheduler's measurements of one UE. 0 or -ENOENT. */
int  gnb_up_ue_kpi(uint32_t ue_id, struct plan_ue_kpi *out);
/* The PRB ceiling in force now (0: none). Any thread. */
uint16_t gnb_up_prb_ceiling_now(void);

/* ───── Stats export (cgo-friendly) ─────────────────────────────── */

/* GTP socket counters: rx_packets, rx_bytes, rx_gpdu, rx_echo_req,
 * rx_echo_resp, rx_error_ind, rx_end_marker, rx_decode_err,
 * rx_unknown_teid, tx_packets, tx_bytes. which: 0=F1U. */
#define GNB_UP_GTP_STATS_FIELDS 11u
int  gnb_up_stats_gtp(int which, uint64_t out[GNB_UP_GTP_STATS_FIELDS]);

/* Consolidated data-path PM snapshot for the Go/PM bridge — every
 * C-owned counter the L2/GTP/nFAPI path maintains, in one cgo call.
 * The Go PM bridge maps these stable local field identifiers into its
 * checked-in PM registry; no locally absent external specification is
 * claimed here. Field order is stable; index with the enum below. */
enum gnb_up_dp_stat {
    /* F1-U GTP-U data path (N3-equivalent for the DU). */
    DP_GTP_RX_GPDU = 0,
    DP_GTP_RX_BYTES,
    DP_GTP_TX_PACKETS,
    DP_GTP_TX_BYTES,
    DP_GTP_DECODE_ERR,
    DP_GTP_UNKNOWN_TEID,
    DP_GTP_END_MARKER,
    /* nFAPI P7 timing/consistency (SCF 222 §3.4). */
    DP_NFAPI_TIMING_LATE,
    DP_NFAPI_TIMING_EARLY,
    DP_NFAPI_TIMING_K2,
    DP_NFAPI_BAD_NUE,
    DP_NFAPI_DROP_UNKNOWN,
    DP_NFAPI_EXTERNAL_TX_FAIL,
    /* MAC/RLC/sched robustness. */
    DP_SCHED_UES,            /* UEs the scheduler core holds          */
    DP_SCHED_UE_REJECTS,     /* admissions refused at configured maxUEs */
    DP_SCHED_DROPS,
    DP_RLC_ENT_REJECTS,
    /* F1 downlink delivery currently implemented on air (DL SRB / BCCH). */
    DP_DL_SRB_TX,
    DP_BCCH_TX,
    DP_SI_NO_PAYLOAD,
    /* Observable hot-path losses and timer-triggered BSR activity. */
    DP_TX_RING_DROPS,
    DP_ULOUT_RING_DROPS,
    DP_UL_RLC_PUSH_FAIL,
    DP_DDDS_SEND_FAIL,
    GNB_UP_DP_STATS_FIELDS, /* keep last — array size */
};
int  gnb_up_stats_dp(uint64_t out[GNB_UP_DP_STATS_FIELDS]);

#ifdef __cplusplus
}
#endif

/* Record a UE's PDSCH processing time in slots -- the T_proc,1 of
 * TS 38.214 5.3, before which the HARQ-ACK PUCCH may not start: it must
 * begin "no earlier than at symbol L1, where L1 is defined as the next
 * uplink symbol with its CP starting after" that time, and only then
 * "the UE shall provide a valid HARQ-ACK message".
 * As reported in its UE-NR-Capability. Called by the control plane when
 * capabilities arrive; until then every UE runs on the cell default,
 * which is the conservative value. */
void l2_oai_set_ue_pdsch_processing_slots(uint16_t c_rnti, uint8_t slots);

/* Configure the SRB1 LCP parameters the scheduler applies, from the
 * same values signalled to the UE in RRCSetup. See qos_srb_defaults. */
void l2_srb_lcp(uint8_t prio, uint32_t pbr_kbps, uint16_t bsd_ms);

/* Set the cell's configured UE capacity (cell.max_ues, or the SMO's
 * NRCellDU.maxUEs). Every per-UE table derives from it. Returns the
 * value in force, which is clamped to the build's ceiling. */
unsigned l2_set_max_ues(unsigned n);

/* Data-path log level, from the same log_level the Go side uses.
 * A bare level sets every module; "info,ra=debug" raises one layer.
 * Returns 0, or -1 if any term did not parse. */
int l2_set_log_spec(const char *spec);
int l2_set_log_format(const char *format);

/* The cell's configured SR offset in slots, and the periodicity it
 * belongs to. The RRCSetup builder signals exactly what the scheduler
 * arms: one value, two consumers. */
unsigned l2_sr_offset(void);
/* The SR occasion offset the scheduler gave the UE (its PUCCH resource), the configured one before. */
unsigned l2_sr_offset_for(uint16_t rnti);
unsigned l2_sr_period_slots(void);

/* The configured periodic CSI report offset, and its period. */
unsigned l2_csi_report_offset(void);
/* The per-UE values of the dedicated configuration, as the scheduler
 * derives them from the C-RNTI: the CSI report offset (slots) and the
 * PUCCH format-2 block (starting PRB, second-hop PRB). */
unsigned l2_csi_report_offset_for(uint16_t rnti);
unsigned l2_pucch_f2_prb_for(uint16_t rnti);
/* The format-0 cyclic shift the scheduler assigned the UE when it
 * admitted it; -1 when the C-RNTI holds none. */
int l2_pucch_f0_cs_for(uint16_t rnti);
/* The PRB of the UE's format-0 resource in the pool, -1 when it holds none. */
int l2_pucch_f0_prb_for(uint16_t rnti);
/* The time-domain orthogonal cover code of the UE's format-1 resource
 * (TS 38.211 6.3.2.4.1), -1 when the cell's resource set 0 is format 0 or
 * the UE holds none: the PUCCH-Resource the DU sends must carry it. */
int l2_pucch_f1_occ_for(uint16_t rnti);
unsigned l2_pucch_f2_second_hop_for(uint16_t rnti);

/* The MAC's current radio time (SFN/slot of the latest SLOT.indication the
 * L2 worker processed); -1 before the PNF clock runs. Used to stamp every
 * DU log record with MAC time. */
int gnb_up_live_sfn_slot(uint16_t *sfn, uint16_t *slot);

#endif /* ODU_UP_API_H */
