/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * events.h — UP->CP event payloads carried across the event ring.
 *
 * Wire format: every event struct leads with `uint32_t ev_type` so the
 * Go drain goroutine can dispatch on a single leading word. Structs
 * are fixed-layout (packed), no pointers, no variable-length members
 * except at the tail.
 *
 * Rule: event structs must not contain Go pointers, must not embed
 * rte_mbuf pointers (mbufs are C-owned; refcount-free them before
 * posting the event), and must fit in the ring's per-slot budget.
 */
#ifndef GNB_UP_EVENTS_H
#define GNB_UP_EVENTS_H

#include <stdint.h>
#include "common/gnb_capacity.h"

#ifdef __cplusplus
extern "C" {
#endif

/* Event type codes. Mirrored on the Go side in the bridge dispatch
 * table. */
enum gnb_up_event_type {
    EV_PONG                        = 1, /* CMD_PING round-trip reply */
    EV_UE_CONTEXT_SETUP_COMPLETE   = 2, /* ack for CMD_UE_CONTEXT_SETUP */
    EV_UE_CONTEXT_RELEASE_COMPLETE = 3, /* ack for CMD_UE_CONTEXT_RELEASE */
    EV_NFAPI_RX                    = 4, /* nFAPI rx_ring delivered a P7 msg */
    EV_UL_SDU                      = 5, /* UL SDU recovered from injected TB */
    EV_UL_RRC                      = 6, /* UL RRC PDU on SRB */
    EV_RACH                        = 7, /* RACH preamble detected */
    EV_MEAS_REPORT                 = 8, /* UE measurement report */
    EV_RLC_FAILURE                 = 9, /* max retransmissions reached */
    EV_UE_INACTIVITY               = 10,/* inactivity timer expired */
    EV_UL_GRANT                    = 11,/* slot scheduler allocated a UL grant */
};

/* Max RRC PDU carried inline across the event ring. Larger PDUs will
 * fragment — but RRC Msg3/Msg5 fit well within this. */

struct ev_pong {
    uint32_t ev_type;  /* = EV_PONG */
    uint32_t nonce;
} __attribute__((packed));

/* UE context setup/release acks. rc==0 on success, -errno otherwise
 * (EEXIST if already active on setup, ENOENT if not active on release). */
struct ev_ue_ctx_ack {
    uint32_t ev_type;  /* = EV_UE_CONTEXT_SETUP_COMPLETE or *_RELEASE_COMPLETE */
    uint32_t ue_id;
    int32_t  rc;
} __attribute__((packed));

/* nFAPI RX: body is one complete SCF P7 frame using nfapi_p7.h's
 * eight-octet network-order header. */
struct ev_nfapi_rx_hdr {
    uint32_t ev_type;  /* = EV_NFAPI_RX */
    uint32_t body_len; /* complete P7 frame */
    /* body[body_len] follows */
} __attribute__((packed));

/* UL SDU recovered from a MAC TB. Inline SDU bytes follow the header. */
struct ev_ul_sdu_hdr {
    uint32_t ev_type;  /* = EV_UL_SDU */
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  lcid;
    uint16_t sn;       /* PDCP SN */
    uint16_t sdu_len;
    uint16_t reserved;
    /* sdu[sdu_len] follows */
} __attribute__((packed));

/* UL grant from the slot scheduler (BSR-driven). The UE model
 * responds by injecting UL TBs totalling at most grant_bytes. */
struct ev_ul_grant {
    uint32_t ev_type;  /* = EV_UL_GRANT */
    uint32_t ue_id;
    uint32_t grant_bytes;
    uint8_t  mcs;
    uint8_t  n_prb;
    uint16_t reserved;
} __attribute__((packed));

struct ev_ul_rrc {
    uint32_t ev_type;  /* = EV_UL_RRC */
    uint32_t ue_id;
    uint8_t  srb_id;
    uint16_t pdu_len;
    uint8_t  pdu[GNB_EVENT_RRC_PDU_CAPACITY_BYTES];
} __attribute__((packed));

struct ev_rach {
    uint32_t ev_type;  /* = EV_RACH */
    uint16_t cell_id;
    uint8_t  preamble_idx;
    uint16_t ra_rnti;
    uint32_t ta_n_ts;  /* timing advance in Ts units */
} __attribute__((packed));

struct ev_rlc_failure {
    uint32_t ev_type;  /* = EV_RLC_FAILURE */
    uint32_t ue_id;
    uint8_t  bearer_id;
    uint8_t  rlc_mode; /* TM/UM/AM */
} __attribute__((packed));

struct ev_ue_inactivity {
    uint32_t ev_type;  /* = EV_UE_INACTIVITY */
    uint32_t ue_id;
} __attribute__((packed));

#ifdef __cplusplus
}
#endif

#endif /* GNB_UP_EVENTS_H */
