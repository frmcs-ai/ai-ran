/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * l2_msg.h — on-the-wire format for records crossing the CP-IPC <-> L2
 * worker boundary (l2_in_ring).
 *
 * The CP-IPC worker unwraps Go-originated CMD_DL_SDU commands and
 * re-publishes their payload on l2_in_ring using this stripped-down
 * header. Keeps the wire format layering clean: the L2 worker does
 * not know about Go or cmd_type codes.
 */
#ifndef GNB_L2_MSG_H
#define GNB_L2_MSG_H

#include <stdint.h>

/* Every record the CP bridge hands the L2 worker rides ONE ring, in the
 * order the bridge processed the commands, so a UE's establishment is
 * seen before its first SDU. The record starts with its type. */
enum l2_in_rec_type {
    L2_IN_REC_DL_SDU = 1,   /* struct l2_dl_req_hdr + SDU bytes   */
    L2_IN_REC_UL_TB  = 2,   /* struct l2_ul_req_hdr + TB bytes    */
    L2_IN_REC_CTRL   = 3,   /* struct l2_harq_fb_hdr              */
    L2_IN_REC_RLC    = 4,   /* struct l2_rlc_rec: an RLC entity's lifecycle,
                             * applied by the scheduler on its own thread   */
};
enum l2_rlc_op { L2_RLC_ESTABLISH = 0, L2_RLC_REESTABLISH = 1, L2_RLC_RELEASE = 2, L2_RLC_SRB1 = 3 };
struct l2_in_rec_hdr {
    uint32_t rec_type;      /* enum l2_in_rec_type */
} __attribute__((packed));

struct l2_dl_req_hdr {
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  lcid;
    uint16_t pdu_len;
    /* PDU bytes follow inline. */
} __attribute__((packed));

/* UCI feedback routed from CP-IPC into the L2 worker — the worker
 * owns the HARQ soft-buffer, scheduler state and the tx_ring, so all
 * ack/nack/CQI/scheduler-QoS processing happens on that thread. */
struct l2_harq_fb_hdr {
    uint32_t ue_id;
    uint8_t  harq_pid; /* unused for op=2..4 */
    uint8_t  op;       /* 0=ACK, 1=NACK, 2=CQI, 3=release, 4=LCH QoS,
                        * 5=MAC establish (ue_id bound to c_rnti) */
    uint8_t  cqi;      /* op=2 only: 0..15 */
    uint8_t  reserved;
    uint16_t c_rnti;   /* op=4 */
    uint8_t  lcid;     /* op=4 */
    uint8_t  lcg;      /* op=4 */
    uint8_t  priority; /* op=4 */
    uint8_t  fiveqi;   /* op=4 */
    uint16_t bsd_ms;   /* op=4 */
    uint32_t pbr_kbps; /* op=4 */
    uint32_t qfi;      /* op=4 */
    uint8_t  sst;      /* op=4: the DRB's S-NSSAI (0 = none) */
    uint8_t  sd_present;
    uint32_t sd;
} __attribute__((packed));

/* An RLC entity's lifecycle for the scheduler (plan_rlc_*). The entity
 * configuration follows the header for L2_RLC_ESTABLISH. */
struct l2_rlc_rec {
    uint32_t ue_id;
    uint8_t  lcid;
    uint8_t  op;       /* enum l2_rlc_op */
    uint16_t cfg_len;  /* sizeof(struct rlc_entity_config) or 0 */
} __attribute__((packed));

/* UL TB handed to the L2 worker (from cp_ipc via ul_ring). TB bytes
 * follow inline. */
struct l2_ul_req_hdr {
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  reserved;
    uint16_t tb_len;
} __attribute__((packed));

/* l2_out_ring records lead with a discriminator word so the worker
 * can publish more than one record kind toward cp_ipc. */
enum l2_out_rec_type {
    L2_OUT_REC_UL_SDU   = 1, /* struct l2_ul_sdu_hdr  + SDU bytes  */
    L2_OUT_REC_UL_GRANT = 2, /* struct l2_ul_grant_hdr             */
    L2_OUT_REC_RLC_FAILURE = 3, /* struct l2_rlc_failure_hdr       */
    L2_OUT_REC_UE_LOST     = 4, /* struct l2_ue_lost_hdr           */
};

/* Result of UL decode, sent from l2_worker back to cp_ipc via
 * l2_out_ring. cp_ipc repackages this into an EV_UL_SDU event on the
 * Go event ring. SDU bytes follow inline. */
struct l2_ul_sdu_hdr {
    uint32_t rec_type; /* = L2_OUT_REC_UL_SDU */
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  lcid;
    uint16_t sn;
    uint16_t sdu_len;
} __attribute__((packed));

/* UL grant allocated by the slot scheduler from a UE's reported
 * buffer status (BSR → grant sizing via CQI → MCS → TBS). cp_ipc
 * repackages this into an EV_UL_GRANT event; the (simulated or
 * bridged) UE responds by injecting UL TBs up to grant_bytes. */
struct l2_ul_grant_hdr {
    uint32_t rec_type; /* = L2_OUT_REC_UL_GRANT */
    uint32_t ue_id;
    uint32_t grant_bytes; /* TBS of the allocation                */
    uint8_t  mcs;         /* TS 38.214 Table 5.1.3.1-1 index      */
    uint8_t  n_prb;       /* PRBs allocated this slot             */
    uint16_t reserved;
} __attribute__((packed));

/* An AM RLC SDU of the UE's logical channel reached maxRetxThreshold
 * (plan_ops.rlc_failure, TS 38.322 5.3.2). cp_ipc repackages it into an
 * EV_RLC_FAILURE event. */
struct l2_rlc_failure_hdr {
    uint32_t rec_type; /* = L2_OUT_REC_RLC_FAILURE */
    uint32_t ue_id;
    uint8_t  lcid;
    uint8_t  reserved[3];
} __attribute__((packed));

/* The scheduler released a UE the CU knows on its own
 * (plan_ops.ue_lost, enum plan_ue_lost_cause). cp_ipc repackages it into
 * an EV_UE_INACTIVITY event. */
struct l2_ue_lost_hdr {
    uint32_t rec_type; /* = L2_OUT_REC_UE_LOST */
    uint32_t ue_id;
    uint16_t rnti;
    uint8_t  cause;
    uint8_t  reserved;
} __attribute__((packed));

#endif /* GNB_L2_MSG_H */
