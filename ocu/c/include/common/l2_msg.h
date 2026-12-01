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

struct l2_dl_req_hdr {
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  lcid;
    uint16_t pdu_len;
    /* PDU bytes follow inline. */
} __attribute__((packed));

/* HARQ feedback routed from CP-IPC into the L2 worker — the worker
 * owns both the HARQ soft-buffer and the tx_ring, so all ack/nack
 * processing happens on that thread. */
struct l2_harq_fb_hdr {
    uint32_t ue_id;
    uint8_t  harq_pid;
    uint8_t  op;   /* 0=ACK, 1=NACK */
    uint16_t reserved;
} __attribute__((packed));

/* UL TB handed to the L2 worker (from cp_ipc via ul_ring). TB bytes
 * follow inline. */
struct l2_ul_req_hdr {
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  reserved;
    uint16_t tb_len;
} __attribute__((packed));

/* Result of UL decode, sent from l2_worker back to cp_ipc via
 * l2_out_ring. cp_ipc repackages this into an EV_UL_SDU event on the
 * Go event ring. SDU bytes follow inline. */
struct l2_ul_sdu_hdr {
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  lcid;
    uint16_t sn;
    uint16_t sdu_len;
} __attribute__((packed));

#endif /* GNB_L2_MSG_H */
