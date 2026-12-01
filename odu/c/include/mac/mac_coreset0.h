/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_coreset0.h - CORESET#0 geometry, TS 38.213 clause 13: "If during cell search a UE determines from MIB that a CORESET
 * for Type0-PDCCH CSS set is present, as described in clause 4.1, the
 * UE determines a number of consecutive resource blocks and a number of
 * consecutive symbols for the CORESET of the Type0-PDCCH CSS set from
 * controlResourceSetZero in pdcch-ConfigSIB1".
 *
 * controlResourceSetZero is four bits in the MIB, and it decides where
 * every UE in the cell looks for SIB1, Msg2 and Msg4. The gNB had those
 * numbers written into it as constants (48 RBs, 1 symbol, start 27)
 * while the MIB independently carried an index. They agreed for index
 * 12 and for nothing else: index 13 is the same 48 RBs over TWO
 * symbols, and a cell set that way would have had every UE monitoring a
 * CORESET the gNB never transmitted, with nothing to report it.
 *
 * The symbol count also decides how many CCEs exist, and so how many
 * RA-RNTIs one slot can answer. TS 38.211 7.3.2.2: "A control-channel element consists of 6
 * resource-element groups (REGs) where a resource-element group equals
 * one resource block during one OFDM symbol".
 */
#ifndef GNB_MAC_CORESET0_H
#define GNB_MAC_CORESET0_H

struct mac_coreset0 {
    unsigned char mux_pattern;   /* SS/PBCH block and CORESET pattern 1..3 */
    unsigned char n_rb;          /* N_RB^CORESET                           */
    unsigned char n_symb;        /* N_symb^CORESET, 1..3                   */
    unsigned char offset_rb;     /* offset from the SS/PBCH block, in RBs  */
};

/* NULL for an unsupported {SSB, PDCCH} SCS pair or an out-of-range
 * index: the caller must refuse rather than fall back.
 * Clause 13 begins, "If during cell search a UE determines from MIB"
 * that a Type0-PDCCH CORESET is present.
 *
 * The SCS pair is not the whole discriminator: TS 38.213 clause 13 has
 * several tables per pair, separated by the band's minimum channel
 * bandwidth and by shared-spectrum operation. `tables_40mhz` (the cell's
 * coreset0_tables_40mhz, from the band) picks Tables 13-5 / 13-6 ("for
 * frequency bands with minimum channel bandwidth 40MHz or for the
 * frequency bands defined by note 17") over 13-1..13-4 ("minimum channel
 * bandwidth 5 MHz or 10 MHz"). Table 13-0 (3 MHz channels) and the
 * shared-spectrum 13-1A / 13-4A are not generated; the O-DU refuses a
 * band that needs them (internal/cell/tables.go) rather than answering
 * from a wrong table. */
const struct mac_coreset0 *mac_coreset0_lookup(unsigned index,
                                               unsigned ssb_scs_khz,
                                               unsigned pdcch_scs_khz,
                                               unsigned tables_40mhz,
                                               unsigned fr2);

/* CCEs in a CORESET. TS 38.211 7.3.2.2: "A control-channel element consists of 6
 * resource-element groups (REGs) where a resource-element group equals
 * one resource block during one OFDM symbol", and they "are numbered in increasing order in
 * a time-first manner, starting with 0 for the first OFDM symbol and
 * the lowest-numbered resource block in the control resource set." */
static inline unsigned mac_coreset0_cces(const struct mac_coreset0 *c)
{
    return c ? ((unsigned)c->n_rb * (unsigned)c->n_symb) / 6u : 0u;
}

#endif /* GNB_MAC_CORESET0_H */
