/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_codec.h — TS 38.322 v19.2.0 §6.2 PDU codec (TMD, UMD, AMD,
 * STATUS). Spec PDF under /standards/rlc/.
 *
 * Every function here is pure byte-manipulation on caller buffers.
 * No entity state. No timers. The entity modules consume this codec.
 */
#ifndef GNB_RLC_CODEC_H
#define GNB_RLC_CODEC_H

#include <stdint.h>

/* §6.2.3.4 SI field — Table 6.2.3.4-1. */
enum rlc_si {
    RLC_SI_COMPLETE = 0, /* 00 — all bytes of an RLC SDU           */
    RLC_SI_FIRST    = 1, /* 01 — first segment of an RLC SDU       */
    RLC_SI_LAST     = 2, /* 10 — last segment of an RLC SDU        */
    RLC_SI_MIDDLE   = 3, /* 11 — neither first nor last            */
};

/* §6.2.3.3 SN field — length configured by RRC. */
enum rlc_um_sn_size { RLC_UM_SN6 = 6, RLC_UM_SN12 = 12 };
enum rlc_am_sn_size { RLC_AM_SN12 = 12, RLC_AM_SN18 = 18 };

/* ─── TMD PDU — §6.2.2.2 (no header). ──────────────────────────── */
int rlc_tmd_encode(const uint8_t *sdu, uint32_t len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len);
int rlc_tmd_decode(const uint8_t *pdu, uint32_t len,
                   const uint8_t **sdu_out, uint32_t *sdu_len);

/* ─── UMD PDU — §6.2.2.3 (five figures). ────────────────────────── */

/* Figure 6.2.2.3-1: SI=00, no SN (1-byte header). */
int rlc_umd_encode_complete(const uint8_t *sdu, uint32_t sdu_len,
                            uint8_t *out, uint32_t cap, uint32_t *out_len);

/* Figures 6.2.2.3-2 / -3: first segment (SI=01), no SO. */
int rlc_umd_encode_first(enum rlc_um_sn_size sn_size, uint32_t sn,
                         const uint8_t *data, uint32_t data_len,
                         uint8_t *out, uint32_t cap, uint32_t *out_len);

/* Figures 6.2.2.3-4 / -5: middle (SI=11) or last (SI=10) segment,
 * with SO field. Returns -EINVAL if si != LAST/MIDDLE. */
int rlc_umd_encode_with_so(enum rlc_um_sn_size sn_size, enum rlc_si si,
                           uint32_t sn, uint16_t so,
                           const uint8_t *data, uint32_t data_len,
                           uint8_t *out, uint32_t cap, uint32_t *out_len);

struct rlc_um_hdr {
    enum rlc_si si;
    int      has_sn;  /* SI != 00               */
    int      has_so;  /* SI == 10 or SI == 11   */
    uint32_t sn;
    uint16_t so;
    uint32_t hdr_len;
};

int rlc_umd_decode(enum rlc_um_sn_size sn_size,
                   const uint8_t *pdu, uint32_t len,
                   struct rlc_um_hdr *out_hdr,
                   const uint8_t **data_out, uint32_t *data_len);

/* ─── AMD PDU — §6.2.2.4 (four figures). ────────────────────────── */

struct rlc_am_hdr {
    int         dc;       /* §6.2.3.6 — must be 1 for Data PDU     */
    int         p;        /* §6.2.3.7 — polling bit                */
    enum rlc_si si;
    int         has_so;
    uint32_t    sn;
    uint16_t    so;
    uint32_t    hdr_len;
};

int rlc_amd_encode(enum rlc_am_sn_size sn_size,
                   const struct rlc_am_hdr *h,
                   const uint8_t *data, uint32_t data_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len);

int rlc_amd_decode(enum rlc_am_sn_size sn_size,
                   const uint8_t *pdu, uint32_t len,
                   struct rlc_am_hdr *h,
                   const uint8_t **data_out, uint32_t *data_len);

/* ─── STATUS PDU — §6.2.2.5 (two figures). ──────────────────────── */

struct rlc_nack {
    uint32_t nack_sn;
    int      has_so;     /* §6.2.3.13 E2                          */
    uint16_t so_start;   /* §6.2.3.14                             */
    uint16_t so_end;     /* §6.2.3.15 (0xFFFF = to end of SDU)    */
    int      has_range;  /* §6.2.3.16 E3                          */
    uint8_t  nack_range; /* §6.2.3.17 — 1..255 consecutive SDUs   */
};

/* Encoded size in bytes of one NACK entry, and of a whole STATUS PDU.
 * rlc_status_encode_full derives its own space requirement from these,
 * so the Figure 6.2.2.5-1 / -2 layout arithmetic exists in one place.
 * §5.3.4 has the receiving side fill a STATUS report "starting with
 * SN = RX_Next up to the point where the resulting STATUS PDU still
 * fits to the total size of RLC PDU(s) indicated by lower layer", which
 * needs the size before the encode. */
uint32_t rlc_status_nack_len(enum rlc_am_sn_size sn_size,
                             const struct rlc_nack *nack);
uint32_t rlc_status_encoded_len(enum rlc_am_sn_size sn_size,
                                const struct rlc_nack *nacks,
                                uint32_t n_nacks);

int rlc_status_encode_full(enum rlc_am_sn_size sn_size,
                           uint32_t ack_sn,
                           const struct rlc_nack *nacks, uint32_t n_nacks,
                           uint8_t *out, uint32_t cap, uint32_t *out_len);

int rlc_status_decode_full(enum rlc_am_sn_size sn_size,
                           const uint8_t *pdu, uint32_t len,
                           uint32_t *ack_sn_out,
                           struct rlc_nack *nacks, uint32_t cap,
                           uint32_t *n_nacks_out);

#endif /* GNB_RLC_CODEC_H */
