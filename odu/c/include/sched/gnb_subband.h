/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_subband.h - sub-band CSI (TS 38.214 5.2.1.4, 5.2.2.1) and the
 * frequency-selective placement it allows.
 *
 * "For CSI reporting, a UE can be configured via higher layer signaling
 * with one out of two possible subband sizes, where a subband is defined
 * as N PRB contiguous PRBs and depends on the total number of PRBs in the
 * bandwidth part according to Table 5.2.1.4-2." The sub-bands sit on the
 * common resource block grid: the first holds N_SB - (N_start mod N_SB)
 * PRBs and the last (N_start + N_size) mod N_SB when that is not 0 (TS
 * 38.214 5.2.1.4), so sub-band k is the part's share of grid group
 * floor(N_start / N_SB) + k.
 *
 * "When subband CQI reporting is configured, one CQI for each codeword is
 * reported for each subband in the CSI reporting band" - carried as a
 * two-bit differential per sub-band, whose offset from the wideband CQI
 * index is Table 5.2.2.1-1 (generated beside the sizes).
 */
#ifndef GNB_SUBBAND_H
#define GNB_SUBBAND_H
#include <stdint.h>

#include "sched/gnb_prbgrid.h"
/* TS 38.214 Tables 5.2.1.4-2 and 5.2.2.1-1, generated. */
#include "sched/gnb_subband.gen.h"

/* The most sub-bands a bandwidth part can hold: the widest grid divided
 * by the smallest sub-band size the table configures. */
#define GNB_MAX_SUBBANDS ((GNB_PRB_GRID_MAX_PRB + GNB_SUBBAND_MIN - 1u) / GNB_SUBBAND_MIN)

/* Whether `size` is one of the two sub-band sizes Table 5.2.1.4-2 gives a
 * bandwidth part of `bwp_prbs` PRBs. A bandwidth part outside the table
 * (below its first row) has none, so no sub-band size is configurable. */
int gnb_subband_size_ok(uint16_t bwp_prbs, uint16_t size);

/* The sub-bands a bandwidth part of `bwp_prbs` PRBs from common resource
 * block `bwp_start` divides into, 0 when `size` is 0 (the report is
 * wideband) or the division is not configurable. */
unsigned gnb_subband_count(uint16_t bwp_start, uint16_t bwp_prbs, uint16_t size);

/* The CQI index of one sub-band: the wideband index moved by the offset
 * its two-bit differential carries (Table 5.2.2.1-1), held inside the
 * range of the CQI tables (0 .. 15, four bits). */
uint8_t gnb_subband_cqi(uint8_t wideband_cqi, uint8_t diff);

/* Narrow [*lo, *hi) to the sub-bands this UE reported best that still
 * have a free PRB on `mask`: the longest run of sub-bands holding the
 * highest CQI still on offer, the first such run among equals. Both the
 * size of the block and where it goes then follow the UE's own report
 * (TS 38.214 5.2.1.4). The window is left alone when the UE reported no
 * sub-band CQI (`n_sb` 0) or nothing is free. `bwp_start` is the
 * common resource block the reported bandwidth part starts at; the grid
 * and the window are in common resource blocks. */
void gnb_subband_window(const struct gnb_prb_grid *g, uint16_t mask,
                        const uint8_t *sb_cqi, unsigned n_sb, uint16_t size, uint16_t bwp_start,
                        uint16_t *lo, uint16_t *hi);

#endif /* GNB_SUBBAND_H */
