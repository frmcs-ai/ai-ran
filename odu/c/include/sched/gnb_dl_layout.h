/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_dl_layout.h - the downlink spatial layout a transmission takes from
 * its layer count and the cell's DM-RS configuration: how many
 * codewords carry the layers (TS 38.211 Table 7.3.1.3-1), which
 * antenna-port row of DCI format 1_1 names the DM-RS ports (TS 38.212
 * Tables 7.3.1.2.2-1/2/3/4), and how many resource elements those DM-RS
 * take from a PRB (TS 38.211 7.4.1.1.2, feeding TS 38.214 5.1.3.2).
 *
 * Every value here is a row of one of those tables; nothing is chosen.
 * The rows this module offers are the ones that put the layers on DM-RS
 * ports 0 .. nu-1 with the CDM groups the transport block size is
 * computed with; a configuration the tables cannot serve is refused,
 * never approximated.
 */
#ifndef GNB_SCHED_GNB_DL_LAYOUT_H
#define GNB_SCHED_GNB_DL_LAYOUT_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* TS 38.211 7.3.1.3, Table 7.3.1.3-1: "Codeword-to-layer mapping for
 * spatial multiplexing" -- one codeword carries 1..4 layers; 5..8
 * layers are split over two codewords as 2+3, 3+3, 3+4 and 4+4. Two
 * codewords exist for a UE only when PDSCH-Config carries
 * maxNrofCodeWordsScheduledByDCI = n2 (TS 38.212 7.3.1.2.2: the second
 * block's fields are "only present if maxNrofCodeWordsScheduledByDCI
 * equals 2"). */
struct gnb_dl_layer_split {
    uint8_t n_cw;        /* 1 or 2 */
    uint8_t layers[2];   /* per codeword, [1] = 0 when n_cw == 1 */
};
/* layers 1..8; max_codewords 1 or 2 (the configured
 * maxNrofCodeWordsScheduledByDCI). Returns 0, or -EINVAL when the
 * table has no such row (more than four layers on one codeword). */
int gnb_dl_layer_split(uint8_t layers, uint8_t max_codewords,
                       struct gnb_dl_layer_split *out);

/* The layers of a new downlink transmission: the UE's last rank (one
 * without a report), capped by the configured maximum (maxMIMO-Layers,
 * TS 38.214 5.1.6.2), by the DM-RS ports the configuration has (TS 38.211
 * Table 7.4.1.1.2-5) and by four when one codeword is configured (TS
 * 38.211 Table 7.3.1.3-1). */
uint8_t gnb_dl_layers_new(uint8_t ri, uint8_t max_layers, uint8_t dmrs_type,
                          uint8_t dmrs_max_length, uint8_t max_codewords);

/* One row of the DCI 1_1 "Antenna port(s)" tables. */
struct gnb_dl_ap_row {
    uint8_t  value;               /* the field's codepoint               */
    uint16_t ports;               /* bit p set = DM-RS port 1000 + p     */
    uint8_t  cdm_groups_no_data;  /* "Number of DMRS CDM group(s) without data" */
    uint8_t  front_load_symbols;  /* 1 or 2 (TS 38.211 7.4.1.1.2 l' range) */
};

/* The row for n_cw codewords over `layers` layers under DM-RS
 * configuration type 1 or 2 (TS 38.331 DMRS-DownlinkConfig dmrs-Type,
 * absent = 1) and maxLength 1 or 2 (absent = 1):
 *   type 1, maxLength 1: Table 7.3.1.2.2-1 (4-bit field)
 *   type 1, maxLength 2: Table 7.3.1.2.2-2 (5-bit field)
 *   type 2, maxLength 1: Table 7.3.1.2.2-3 (5-bit field)
 *   type 2, maxLength 2: Table 7.3.1.2.2-4 (6-bit field)
 * One-codeword rows put ports 0..nu-1 in two CDM groups without data
 * on one front-loaded symbol; two-codeword rows are the table's own.
 * Returns 0, or -EINVAL when that table has no row for the request. */
int gnb_dl_antenna_ports(uint8_t dmrs_type, uint8_t max_length,
                         uint8_t n_cw, uint8_t layers, struct gnb_dl_ap_row *out);

/* A one-codeword row carrying `layers` layers with the DM-RS overhead
 * of another row -- the same CDM groups without data on the same
 * front-load length -- so that one block of a two-codeword transmission
 * can be retransmitted alone with the transport block size the UE
 * derived the first time (TS 38.214 5.1.3.2 counts N_DMRS^PRB from the
 * row the DCI names). Returns 0, or -ENOENT when the table has no such
 * row (the whole transmission is then repeated). */
int gnb_dl_antenna_ports_like(uint8_t dmrs_type, uint8_t max_length, uint8_t layers,
                              uint8_t cdm_groups_no_data, uint8_t front_load_symbols,
                              struct gnb_dl_ap_row *out);

/* A one-layer row of the same CDM groups without data whose DM-RS port
 * none of `used_ports` holds: what a second UE sharing the resource
 * blocks is given, so the two transmissions are told apart by their
 * DM-RS (TS 38.211 7.4.1.1.2). Only dmrs-Type 1 with maxLength 1, whose
 * Table 7.3.1.2.2-1 is generated beside this module; -ENOENT when the
 * table has no free port of those groups. */
/* The DM-RS ports a PDSCH can be told apart on: type 2 with a double
 * symbol has 1000..1011 (TS 38.211 Table 7.4.1.1.2-2). */
#define GNB_DL_DMRS_PORTS_MAX 12u
int gnb_dl_antenna_ports_free(uint8_t dmrs_type, uint8_t max_length, uint8_t cdm_groups_no_data,
                              uint16_t used_ports, struct gnb_dl_ap_row *out);

/* Width of the "Antenna port(s)" field for the configuration (TS 38.212
 * 7.3.1.2.2: "4, 5, 6, 7 or 8 bits as defined by Tables
 * 7.3.1.2.2-1/2/3/4..."). 0 for a configuration outside those tables. */
uint8_t gnb_dl_ap_field_bits(uint8_t dmrs_type, uint8_t max_length);

/* The most layers the DM-RS configuration has ports for: type 1 has
 * ports 1000..1003 on a single symbol and 1000..1007 on a double one,
 * type 2 has 1000..1005 and 1000..1011 (TS 38.211 Table 7.4.1.1.2-5). */
uint8_t gnb_dl_dmrs_max_layers(uint8_t dmrs_type, uint8_t max_length);

/* DM-RS resource elements per PRB on one DM-RS symbol for the CDM
 * groups without data: TS 38.211 7.4.1.1.2 maps a type-1 CDM group to
 * every other subcarrier (six per PRB) and a type-2 group to two pairs
 * of adjacent subcarriers (four per PRB). This is the N_DMRS^PRB term
 * of TS 38.214 5.1.3.2 per DM-RS symbol "including the overhead of the
 * DM-RS CDM groups without data". */
uint8_t gnb_dl_dmrs_re_per_symbol(uint8_t dmrs_type, uint8_t cdm_groups_no_data);

/* HARQ-ACK information bits one PDSCH contributes to the codebook:
 * TS 38.213 9.1.3.1 -- with two transport blocks configured and no
 * harq-ACK-SpatialBundlingPUCCH the UE reports "a first transport
 * block" bit then "a second transport block" bit, and 9.1.2.1 counts
 * the same per occasion ("using the maxNrofCodeWordsScheduledByDCI
 * provided in PDSCH-config"). With one transport block received under a
 * two-codeword configuration the UE still "generates a NACK for the
 * second transport block", so the count is the configuration's, not the
 * transmission's. */
static inline uint8_t gnb_dl_harq_bits_per_pdsch(uint8_t max_codewords)
{
    return max_codewords == 2u ? 2u : 1u;
}


/* ---- uplink: one codeword (TS 38.211 6.3.1.3), one to four layers ----- */

/* codebookSubset as TS 38.331 PUSCH-Config enumerates it. */
#define GNB_UL_CB_FULLY   0u   /* fullyAndPartialAndNonCoherent */
#define GNB_UL_CB_PARTIAL 1u   /* partialAndNonCoherent         */
#define GNB_UL_CB_NONCOH  2u   /* nonCoherent                   */

/* Width of the DCI 0_1 "Precoding information and number of layers"
 * field (TS 38.212 7.3.1.1.2, txConfig codebook, transform precoder
 * disabled, no ul-FullPowerTransmission): 0 bits for one SRS port;
 * Table 7.3.1.1.2-5 (2 ports, maxRank 1: 3 or 1 bits), -4 (2 ports,
 * maxRank 2: 4 or 2), -3 (4 ports, maxRank 1: 5, 4 or 2), -2 (4 ports,
 * maxRank 2-4: 6, 5 or 4). 0xff when no table covers the configuration
 * (partialAndNonCoherent has no two-port table). */
uint8_t gnb_ul_precoding_bits(uint8_t srs_ports, uint8_t max_rank, uint8_t subset);

/* The field's codepoint for `layers` layers with TPMI `tpmi` in that
 * table and subset (TS 38.211 Tables 6.3.1.5-1/-3/-4/-5/-6/-7 index the
 * matrices). Returns 0, or -EINVAL when the table has no such row. */
int gnb_ul_precoding_field(uint8_t srs_ports, uint8_t max_rank, uint8_t subset,
                           uint8_t layers, uint8_t tpmi, uint8_t *value);

/* The DCI 0_1 "Antenna ports" row for the rank (transform precoder
 * disabled): TS 38.212 Tables 7.3.1.1.2-8/9/10/11 (dmrs-Type 1,
 * maxLength 1, rank 1..4; 3-bit field). The rows with two CDM groups
 * without data on ports 0..rank-1, as the PUSCH shape is sized. Other
 * DM-RS configurations are refused (-EINVAL). */
int gnb_ul_antenna_ports(uint8_t dmrs_type, uint8_t max_length, uint8_t layers,
                         struct gnb_dl_ap_row *out);
/* The field's width: 3 bits (Tables -8..-11), 4 (type 1 len2, -12..-15),
 * 4 (type 2 len1, -16..-19), 5 (type 2 len2, -20..-23). */
uint8_t gnb_ul_ap_field_bits(uint8_t dmrs_type, uint8_t max_length);

/* TS 38.214 5.1.3.2: with two codewords configured "one of the two
 * transport blocks is disabled by DCI format 1_1 ... if I_MCS = 26 and
 * if rv_id = 1 for the corresponding transport block". */
#define GNB_DL_TB_DISABLED_MCS 26u
#define GNB_DL_TB_DISABLED_RV  1u

#ifdef __cplusplus
}
#endif

#endif /* GNB_SCHED_GNB_DL_LAYOUT_H */
