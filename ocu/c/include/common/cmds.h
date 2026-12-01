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
#include "sdap.h"

enum gnb_cmd_type {
    CMD_PING                = 1,  /* round-trip smoke test */
    CMD_UE_CONTEXT_SETUP    = 2,
    CMD_UE_CONTEXT_MODIFY   = 3,
    CMD_UE_CONTEXT_RELEASE  = 4,
    CMD_DL_RRC_MESSAGE      = 5,
    CMD_SECURITY_KEY_UPDATE = 6,
    CMD_CELL_CONFIG         = 7,
    CMD_NFAPI_LOOPBACK_TX   = 8,  /* milestone 3: loopback request */
    CMD_DL_SDU              = 9,  /* milestone 4: DL pipeline entry */
    CMD_INJECT_UL_TB        = 10, /* milestone 7: simulated UL TB */
    CMD_HARQ_ACK            = 11, /* milestone 9: per-PID ACK from simulated UE */
    CMD_HARQ_NACK           = 12, /* milestone 9: per-PID NACK → retx */
    /* RRC-driven RLC entity lifecycle (TS 38.322 §5.1).
     *
     * TS 38.322 5.1.1: "When upper layers request an RLC entity
     * establishment, the UE shall: - establish a RLC entity; - set
     * the state variables of the RLC entity to initial values".
     */
    CMD_RLC_ESTABLISH       = 20,
    CMD_RLC_REESTABLISH     = 21,
    CMD_RLC_RELEASE         = 22,
    /* RRC-driven PDCP entity lifecycle (TS 38.323 §5.1).
     *
     * TS 38.323 5.1.1: "When upper layers request a PDCP entity
     * establishment for a radio bearer for Uu or PC5 interface"
     * the entity starts with its state variables at initial values.
     */
    CMD_PDCP_ESTABLISH      = 30,
    CMD_PDCP_REESTABLISH    = 31,
    CMD_PDCP_SUSPEND        = 32,
    CMD_PDCP_RELEASE        = 33,
    /* RRC-driven SDAP entity lifecycle (TS 37.324 §5.1).
     *
     * TS 37.324 5.1.1: "When RRC (TS 38.331 [3]) requests an SDAP
     * entity establishment, the UE shall: - establish an SDAP
     * entity; - follow the procedures in clause 5.2.1 and 5.2.2."
     */
    CMD_SDAP_ESTABLISH      = 40,
    CMD_SDAP_RELEASE        = 41,
    CMD_SDAP_MAP_QFI        = 42, /* §5.3.1 configure UL QoS-flow→DRB */
    CMD_SDAP_UNMAP_QFI      = 43,
    /* RRC-driven MAC entity lifecycle (TS 38.321 §5.11 / §5.12).
     *
     * TS 38.321 5.11: "When a reconfiguration of the MAC entity is
     * requested by upper layers, the MAC entity shall: ... apply
     * immediately the configurations received from upper layers".
     */
    CMD_MAC_ESTABLISH       = 50,
    CMD_MAC_RESET           = 51,
    CMD_MAC_RELEASE         = 52,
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

/* PDCP entity lifecycle (TS 38.323 §5.1).
 *
 * TS 38.323 5.1.1: "When upper layers request a PDCP entity
 * establishment for a radio bearer for Uu or PC5 interface"
 * the entity starts with its state variables at initial values.
 */
struct cmd_pdcp_lifecycle {
    uint32_t cmd_type;    /* CMD_PDCP_ESTABLISH/REESTABLISH/SUSPEND/RELEASE */
    uint32_t ue_id;
    uint8_t  rb_id;
    uint8_t  rb_type;     /* 0=SRB, 1=DRB, 2=MRB, 3=SL_SRB, 4=SL_DRB */
    uint8_t  rlc_mode;    /* 0=TM, 1=UM, 2=AM */
    uint8_t  sn_size;     /* 12 or 18 */
    uint8_t  cipher_alg;  /* 0=NEA0, 2=NEA2 */
    uint8_t  integ_alg;   /* 0=NIA0, 2=NIA2 */
    uint8_t  bearer;      /* §5.8 BEARER id */
    uint8_t  direction_ul;
    uint8_t  cipher_key[16];
    uint8_t  integ_key[16];
    uint32_t discard_timer_ms;
    uint32_t t_reordering_ms;
} __attribute__((packed));

/* SDAP entity establish/release (TS 37.324 §5.1).
 *
 * TS 37.324 5.1.1: "When RRC (TS 38.331 [3]) requests an SDAP
 * entity establishment, the UE shall: - establish an SDAP
 * entity; - follow the procedures in clause 5.2.1 and 5.2.2."
 */
struct cmd_sdap_lifecycle {
    uint32_t cmd_type;     /* CMD_SDAP_ESTABLISH / RELEASE */
    uint32_t ue_id;
    uint32_t pdu_session_id;
    uint8_t  n_drbs;
    uint8_t  sidelink;
    uint8_t  sidelink_groupcast;
    uint8_t  reserved;
    /* Runtime-bounded DRB config entries. Each entry is 4 bytes: drb_id,
     * dl_sdap_hdr, ul_sdap_hdr, default_drb. */
    uint8_t  drbs[SDAP_MAX_DRBS_PER_SESSION * 4];
} __attribute__((packed));

/* SDAP QoS flow → DRB mapping rule (TS 37.324 §5.3.1).
 *
 * TS 37.324 5.3.1: "When RRC (TS 38.331 [3]) configures an UL
 * QoS flow to DRB mapping rule for a QoS flow, the SDAP
 * entity shall" apply it.
 */
struct cmd_sdap_map_qfi {
    uint32_t cmd_type;     /* CMD_SDAP_MAP_QFI / UNMAP_QFI */
    uint32_t ue_id;
    uint32_t pdu_session_id;
    uint8_t  qfi;
    uint8_t  drb_id;       /* ignored for unmap */
    uint8_t  reserved[2];
} __attribute__((packed));

/* MAC entity establish/reset/release (TS 38.321 §5.11/§5.12).
 *
 * TS 38.321 5.11: "When a reconfiguration of the MAC entity is
 * requested by upper layers, the MAC entity shall: ... apply
 * immediately the configurations received from upper layers".
 */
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

/* nFAPI loopback TX. The body is a complete nfapi_p7_hdr + payload
 * (see nfapi_msg.h). Total record length = sizeof(cmd_nfapi_tx_hdr) +
 * body_len. */
struct cmd_nfapi_tx_hdr {
    uint32_t cmd_type; /* = CMD_NFAPI_LOOPBACK_TX */
    uint32_t body_len;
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

/* DL RRC PDU. CU-UP forwards the SRB octet stream over F1-C. */
struct cmd_dl_rrc_hdr {
    uint32_t cmd_type; /* = CMD_DL_RRC_MESSAGE */
    uint32_t ue_id;
    uint8_t  srb_id;
    uint8_t  reserved[3];
    uint32_t pdu_len;
} __attribute__((packed));

/* Security key update — 4 × 16 byte keys: KRRCenc, KRRCint, KUPenc, KUPint. */
struct cmd_security_key {
    uint32_t cmd_type; /* = CMD_SECURITY_KEY_UPDATE */
    uint32_t ue_id;
    uint8_t  keys[4][16];
} __attribute__((packed));

/* Cell config push. cfg bytes follow inline. */
struct cmd_cell_config_hdr {
    uint32_t cmd_type; /* = CMD_CELL_CONFIG */
    uint32_t cell_id;
    uint32_t cfg_len;
} __attribute__((packed));

#endif /* GNB_CMDS_H */
