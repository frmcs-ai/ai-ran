/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * cmds.h — CP->UP command wire format (C-internal).
 *
 * Not exposed to Go. Go calls typed gnb_up_* entry points in up_api.h;
 * those entry points build the command struct and enqueue on the
 * CP->UP ring for the CP-IPC worker to consume.
 *
 * Wire format: first 4 bytes are uint32_t cmd_type, remainder is the
 * type-specific payload. All structs __attribute__((packed)) so the
 * ring slot layout is portable.
 */
#ifndef GNB_CMDS_H
#define GNB_CMDS_H

#include <stdint.h>
#include "gnb_si.h"

enum gnb_cmd_type {
    CMD_PING                = 1,  /* round-trip smoke test */
    CMD_UE_CONTEXT_SETUP    = 2,
    CMD_UE_CONTEXT_MODIFY   = 3,
    CMD_UE_CONTEXT_RELEASE  = 4,
    CMD_DL_RRC_MESSAGE      = 5,
    CMD_SECURITY_KEY_UPDATE = 6,
    CMD_CELL_CONFIG         = 7,
    CMD_NFAPI_TX            = 8,  /* complete SCF P7 frame */
    CMD_DL_SDU              = 9,  /* milestone 4: DL pipeline entry */
    CMD_INJECT_UL_TB        = 10, /* milestone 7: simulated UL TB */
    CMD_HARQ_ACK            = 11, /* milestone 9: per-PID ACK from simulated UE */
    CMD_HARQ_NACK           = 12, /* milestone 9: per-PID NACK → retx */
    CMD_CQI_REPORT          = 13, /* UCI CQI report → link adaptation */
    /* RRC-driven RLC entity lifecycle.
     * TS 38.322 5.1.1: "When upper layers request an RLC entity
     * establishment, the UE shall: - establish a RLC entity; - set the
     * state variables of the RLC entity to initial values". */
    CMD_RLC_ESTABLISH       = 20,
    CMD_RLC_REESTABLISH     = 21,
    CMD_RLC_RELEASE         = 22,
    /* RRC-driven MAC entity lifecycle (§5.12 is the reset).
     * TS 38.321 5.11: "When a reconfiguration of the MAC entity is
     * requested by upper layers, the MAC entity shall: ... apply
     * immediately the configurations received from upper layers". */
    CMD_MAC_ESTABLISH       = 50,
    CMD_MAC_RESET           = 51,
    CMD_MAC_RELEASE         = 52,
    CMD_LCH_QOS_CONFIG      = 53,
    /* F1 downlink delivery. CMD_DL_RRC_MESSAGE (=5) carries
     * the DL RRC container toward the UE's SRB --
     * TS 38.473 8.4.2: "The purpose of the DL RRC Message Transfer
     * procedure is to transfer an RRC message";
     * CMD_SI_BROADCAST carries §8.6.1 SI Delivery. Paging is not
     * represented here: a four-byte index/DRX tuple is not an RRC
     * Paging message and must never be emitted as PCCH. */
    CMD_SI_BROADCAST        = 61,
    CMD_SHUTDOWN            = 255,
};

/* RLC establish/reconfigure. cfg carries mode + SN size + timers +
 * RRC parameters. For re-establish / release only the (ue_id, lcid)
 * selector is consulted. */
struct cmd_rlc_lifecycle {
    uint32_t cmd_type; /* = CMD_RLC_ESTABLISH / REESTABLISH / RELEASE */
    uint32_t ue_id;
    uint8_t  lcid;
    uint8_t  mode;      /* 0=TM, 1=UM, 2=AM */
    uint8_t  sn_size;   /* UM: 6/12   AM: 12/18 */
    uint8_t  reserved;
    uint32_t t_reassembly_ms;
    uint32_t t_poll_retransmit_ms;
    uint32_t t_status_prohibit_ms;
    uint32_t poll_pdu;
    uint32_t poll_byte;
    uint32_t max_retx_threshold;
} __attribute__((packed));

/* MAC entity establish/reset/release (§5.12 resets).
 * TS 38.321 5.11: "When a reconfiguration of the MAC entity is
 * requested by upper layers, the MAC entity shall: ... apply
 * immediately the configurations received from upper layers". */
struct cmd_mac_lifecycle {
    uint32_t cmd_type;    /* CMD_MAC_ESTABLISH / RESET / RELEASE */
    uint32_t ue_id;
    uint16_t c_rnti;
    uint16_t reserved;
} __attribute__((packed));

struct cmd_ping {
    uint32_t cmd_type; /* = CMD_PING */
    uint32_t nonce;
} __attribute__((packed));

struct cmd_shutdown {
    uint32_t cmd_type; /* = CMD_SHUTDOWN */
} __attribute__((packed));

/* UE context setup. cfg bytes follow the header inline.
 * Total record length = sizeof(cmd_ue_setup_hdr) + cfg_len. */
struct cmd_ue_setup_hdr {
    uint32_t cmd_type; /* = CMD_UE_CONTEXT_SETUP */
    uint32_t ue_id;
    uint32_t cfg_len;
} __attribute__((packed));

struct cmd_ue_release {
    uint32_t cmd_type; /* = CMD_UE_CONTEXT_RELEASE */
    uint32_t ue_id;
} __attribute__((packed));

/* Typed nFAPI TX injection. body is a complete SCF P7 frame using the
 * eight-octet header in nfapi_p7.h. This surface exists for codec and
 * transport tests; production slot producers use the same encoders. */
struct cmd_nfapi_tx_hdr {
    uint32_t cmd_type; /* = CMD_NFAPI_TX */
    uint32_t body_len;
} __attribute__((packed));

/* LogicalChannelConfig applied after MAC establishment on the same ordered
 * CP->UP ring. TS 38.321 5.4.3.1 consumes priority, PBR and BSD during LCP;
 * the selected values are deployment input, never C defaults. */
struct cmd_lch_qos_config {
    uint32_t cmd_type;    /* CMD_LCH_QOS_CONFIG */
    uint32_t ue_id;
    uint16_t c_rnti;
    uint8_t  lcid;
    uint8_t  lcg;
    uint8_t  priority;
    uint8_t  fiveqi;
    uint16_t bsd_ms;
    uint32_t pbr_kbps;
    uint32_t qfi;
    uint8_t  sst;         /* the DRB's S-NSSAI (F1 DRB Information); 0 = none */
    uint8_t  sd_present;
    uint32_t sd;          /* 24 bits */
} __attribute__((packed));

/* DL SDU into the milestone-4 L2 pipeline.
 * The SDU bytes follow the header inline.
 * lcid doubles as the DRB identifier for milestone 4 (1:1 mapping). */
struct cmd_dl_sdu_hdr {
    uint32_t cmd_type; /* = CMD_DL_SDU */
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  lcid;
    uint16_t sdu_len;
} __attribute__((packed));

/* DL RRC container toward a UE SRB.
 * TS 38.473 8.4.2: "The purpose of the DL RRC Message Transfer
 * procedure is to transfer an RRC message".
 * Then RLC per the
 * TS 38.321 Table 6.2.1-1 SRB→LCID identity mapping). PDU bytes
 * follow the header inline. */
struct cmd_dl_rrc_hdr {
    uint32_t cmd_type; /* = CMD_DL_RRC_MESSAGE */
    uint32_t ue_id;
    uint8_t  srb_id;   /* 0..3 → LCID 0..3 */
    uint8_t  reserved;
    uint16_t pdu_len;
} __attribute__((packed));

/* SI payload store + broadcast toggle. Local TS 38.473 v19.3.0 §8.6.1
 * requires requested Other SI broadcast; local TS 38.331 v19.3.0
 * §5.2.2.3.2 derives the window from the schedule carried here.
 * Payload bytes follow inline; payload_len==0 keeps any stored payload
 * and just flips `enable`. */
struct cmd_si_broadcast_hdr {
    uint32_t cmd_type; /* = CMD_SI_BROADCAST */
    struct gnb_si_schedule schedule;
    uint16_t payload_len;
    uint8_t  si_type;  /* 1..32 */
    uint8_t  enable;
    uint8_t  schedule_present;
    uint8_t  reserved;
} __attribute__((packed));

/* Simulated UL TB injection (milestone 7). TB bytes follow inline.
 * ue_id + drb_id identify the PDCP entity to attribute the SDU to —
 * a real gNB derives these from the C-RNTI used for the PHY resource. */
struct cmd_inject_ul_tb_hdr {
    uint32_t cmd_type; /* = CMD_INJECT_UL_TB */
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  reserved;
    uint16_t tb_len;
} __attribute__((packed));

/* HARQ feedback (milestone 9). harq_pid is 0..7. */
struct cmd_harq_feedback {
    uint32_t cmd_type; /* = CMD_HARQ_ACK or CMD_HARQ_NACK */
    uint32_t ue_id;
    uint8_t  harq_pid;
    uint8_t  reserved[3];
} __attribute__((packed));

/* UCI CQI report.
 * TS 38.214 5.2.2.1: "The CQI indices and their interpretations are
 * given in Table 5.2.2.1-2 or Table 5.2.2.1-4 for reporting CQI
 * based on QPSK, 16QAM and 64QAM".
 * Feeds the DL scheduler's
 * link-adaptation input: CQI → MCS via mac_mcs_from_cqi. */
struct cmd_cqi_report {
    uint32_t cmd_type; /* = CMD_CQI_REPORT */
    uint32_t ue_id;
    uint8_t  cqi;      /* 0..15 (TS 38.214 Table 5.2.2.1-2) */
    uint8_t  reserved[3];
} __attribute__((packed));

#endif /* GNB_CMDS_H */
