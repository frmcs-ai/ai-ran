/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_sched.h — MCS/TBS helper + multi-UE PF scheduler state.
 *
 * mac_tbs_compute delegates to mac_tbs_std_mcs1, so the TBS is the
 * whole TS 38.214 §5.1.3.2 procedure against Table 5.1.3.2-1, not an
 * approximation of it. Step 1 of that clause: "The UE shall first
 * determine the number of REs (NRE) within the slot. - A UE first
 * determines the number of REs allocated for PDSCH within a PRB
 * (N'RE)". (Table 5.1.3.2-2 is NOT a TBS table — it is
 * "Scaling factor of Ninfo for P-RNTI, RA-RNTI and MSGB-RNTI", the
 * step-2 modification described in mac_tbs.h; naming it here as part of
 * the lookup was wrong.)
 *
 * Still limited to MCS table 1: 256QAM / MCS-table selection arrives
 * with PHY integration.
 */
#ifndef GNB_MAC_SCHED_H
#define GNB_MAC_SCHED_H

#include <stdint.h>

/* TS 38.214 MCS and CQI tables (mac_mcs_tables.c, generated): table 0 is
 * MCS Table 5.1.3.1-1 / CQI Table 5.2.2.1-2 (up to 64QAM), table 1 MCS
 * Table 5.1.3.1-2 / CQI Table 5.2.2.1-3 (up to 256QAM); MCS tables 2 and 3
 * are Table 6.1.4.1-1 (PUSCH with transform precoding) with q = 2 and q =
 * 1 (tp-pi2BPSK). The rate is kept x 2048: Table 5.1.3.1-2 carries 682.5
 * and 916.5 (x 1024). */
#define MAC_MCS_TABLES 4u
#define MAC_CQI_TABLES 2u
#define MAC_MCS_TABLE_TP     2u   /* Table 6.1.4.1-1, q = 2 */
#define MAC_MCS_TABLE_TP_PI2 3u   /* Table 6.1.4.1-1, q = 1 */
struct mac_mcs_entry {
    uint8_t  qm;         /* modulation order (2,4,6,8)                  */
    uint16_t rate_x2048; /* target code rate x 2048; 0 reserved / CQI 0 */
};
extern const struct mac_mcs_entry mac_mcs_tables[MAC_MCS_TABLES][32];
extern const struct mac_mcs_entry mac_cqi_tables[MAC_CQI_TABLES][16];

const struct mac_mcs_entry *mac_mcs_entry_tab(uint8_t table, uint8_t mcs);
const struct mac_mcs_entry *mac_mcs_entry_mcs1(uint8_t mcs);
/* The last MCS of the table with a target code rate (28 in table 0, 27 in
 * table 1): the rows after it are reserved for retransmissions. */
uint8_t mac_mcs_data_max(uint8_t table);
/* The highest MCS of `mcs_table` whose Qm x R does not exceed the one MCS
 * `mcs` of `from_table` carries: the same spectral efficiency or below. */
uint8_t mac_mcs_translate(uint8_t from_table, uint8_t to_table, uint8_t mcs);

/* Compute TBS (bytes) from MCS + N_PRB + N_REs_per_PRB. Uses the R15
 * NR TBS determination procedure from TS 38.214 §5.1.3.2 with the
 * Qm+R table above. Caller provides `n_prb` (PRBs allocated) and
 * `n_re_per_prb` (typically 156). Step 1 of that clause: "The UE shall
 * first determine the number of REs (NRE) within the slot. - A UE first
 * determines the number of REs allocated for PDSCH within a PRB
 * (N'RE)". */
uint32_t mac_tbs_compute(uint8_t mcs, uint32_t n_prb, uint32_t n_re_per_prb,
                         uint8_t nof_layers);

/* Highest MCS whose spectral efficiency does not exceed the one the
 * reported CQI claims.
 *
 * No clause maps a CQI to an MCS -- that join is the gNB's. What the
 * specification fixes is the two ends of it. TS 38.214 5.2.2.1: "The
 * CQI indices and their interpretations are given in Table 5.2.2.1-2 or
 * Table 5.2.2.1-4 for reporting CQI based on QPSK, 16QAM and 64QAM."
 * Table 5.2.2.1-2 gives each CQI a modulation and a code rate, and
 * Table 5.1.3.1-1 gives each MCS the same pair, so both sides carry a
 * Qm x R and the comparison is exact integer arithmetic.
 *
 * The derivation over those two tables lives in mac_sched.c and yields
 *   CQI 0..15 -> MCS 0,0,0,2,4,6,8,11,13,15,18,20,22,24,26,28
 * (CQI 0 is "out of range" and CQI 1 asks for less than MCS 0 carries;
 * both floor at 0). This comment used to name a hand-written table
 * {0,0,2,4,7,10,13,15,17,19,21,23,25,27,28,28} as "a practical
 * mapping" -- it sat two to three steps above the efficiency match at
 * almost every index, which is a downlink transmitted above the channel
 * the UE reported. Writing the answer here at all is what let it drift;
 * the numbers above are a reader's aid, and mac_sched.c is the source.
 *
 * mac_mcs_cqi_offset_set applies a deliberate offset on top for a
 * deployment that wants to run hot or cold. */
uint8_t mac_mcs_from_cqi(uint8_t cqi);
/* The same over any pair: CQI index `cqi` read in CQI table `cqi_table`,
 * the MCS in MCS table `mcs_table` (the offset applied, capped at the
 * table's last data MCS). mac_mcs_from_cqi is (0, 0). */
uint8_t mac_mcs_from_cqi_tab(uint8_t mcs_table, uint8_t cqi_table, uint8_t cqi);

/* Link-adaptation aggressiveness, in MCS steps above the efficiency the
 * CQI reports. CONFIGURATION, not specification: TS 38.214 5.2.2.1 says
 * "The CQI indices and their interpretations are given in Table
 * 5.2.2.1-2 or Table 5.2.2.1-4 for reporting CQI based on QPSK, 16QAM
 * and 64QAM" -- what the index MEANS, and nothing about which MCS a gNB
 * should pick from it.
 * Defaults to 0, i.e. ask for exactly what the UE said it can decode. */
void   mac_mcs_cqi_offset_set(int8_t steps);
int8_t mac_mcs_cqi_offset(void);

/* Inverse sizing: the smallest PRB count whose TBS (per
 * mac_tbs_compute with the same REs/PRB and layer count) carries
 * `bytes` payload bytes. Returns 0 when the MCS is reserved (zero
 * code rate) or bytes is 0. */
uint32_t mac_prb_for_bytes(uint8_t mcs, uint32_t bytes,
                           uint32_t n_re_per_prb, uint8_t nof_layers);

#endif /* GNB_MAC_SCHED_H */
