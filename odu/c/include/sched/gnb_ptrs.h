/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_ptrs.h - phase-tracking reference signals on a UE's PDSCH (TS 38.214
 * 5.1.6.3) and PUSCH without transform precoding (6.2.3.1): whether the
 * PT-RS is present, its time density L_PT-RS (Tables 5.1.6.3-1 / 6.2.3.1-1,
 * by the scheduled MCS) and frequency density K_PT-RS (Tables 5.1.6.3-2 /
 * 6.2.3.1-2, by the scheduled resource blocks), from the phaseTrackingRS of
 * DMRS-DownlinkConfig / DMRS-UplinkConfig the radio profile holds
 * (gnb_radio_cfg ptrs_dl_* / ptrs_ul_*). The uplink subcarrier offset
 * k_ref^RE is TS 38.211 Table 6.4.1.2.2.1-1 (generated).
 */
#ifndef GNB_PTRS_H
#define GNB_PTRS_H

#include <stdint.h>

struct gnb_radio_cfg;

struct gnb_ptrs {
    uint8_t present;
    uint8_t l;                  /* L_PT-RS: 1, 2 or 4 symbols */
    uint8_t k;                  /* K_PT-RS: 2 or 4 resource blocks */
};

/* A C-RNTI PDSCH of a UE configured with PTRS-DownlinkConfig: the MCS of
 * the codeword the PT-RS port goes with, its table (mac_sched.h 0 / 1),
 * the scheduled resource blocks and the allocation's symbols. */
struct gnb_ptrs gnb_ptrs_dl(const struct gnb_radio_cfg *r, uint8_t mcs, uint8_t table, uint16_t n_rb, uint8_t n_sym);
/* A C-RNTI PUSCH without transform precoding of a UE configured with
 * PTRS-UplinkConfig transformPrecoderDisabled. */
struct gnb_ptrs gnb_ptrs_ul(const struct gnb_radio_cfg *r, uint8_t mcs, uint8_t table, uint16_t n_rb, uint8_t n_sym);

/* The PT-RS of a transform-precoded PUSCH (TS 38.214 6.2.3.2): the
 * groups and the samples per group of the band the scheduled bandwidth
 * falls in, from the configured sampleDensity thresholds and the
 * generated Table 6.2.3.2-1. `present` is 0 when the bandwidth is below
 * the first threshold (and that threshold is above one), which is a
 * PUSCH with no PT-RS. */
struct gnb_ptrs_tp { uint8_t present, groups, samples; };
struct gnb_ptrs_tp gnb_ptrs_ul_tp(const struct gnb_radio_cfg *r, uint16_t n_rb);
/* SCF 222.10 encodings: ptrs-TimeDensity 0: 1, 1: 2, 2: 4; ptrs-FreqDensity
 * 0: 2, 1: 4. */
uint8_t gnb_ptrs_time_code(uint8_t l);
uint8_t gnb_ptrs_freq_code(uint8_t k);
/* k_ref^RE of the uplink PT-RS for DM-RS port p~ (0..), configuration type
 * (1 / 2) and resourceElementOffset (0 offset00 .. 3 offset11); -1 where
 * the table has no such port. */
int gnb_ptrs_kref_ul(uint8_t dmrs_type, uint8_t port, uint8_t re_offset);
/* The time-density thresholds' upper end ptrs-MCS4 ("assumed 29 when MCS
 * Table 5.1.3.1-1 ... 28 when MCS Table 5.1.3.1-2 is used"). */
uint8_t gnb_ptrs_mcs4(uint8_t table);

#endif
