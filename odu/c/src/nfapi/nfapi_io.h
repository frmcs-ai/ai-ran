/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_io.h — nFAPI I/O thread: the gNB's southbound boundary to
 * the DU/PHY.
 *
 * The thread has two explicit modes: external P7 transport to the
 * configured PNF, or an internal PHY simulator that consumes the same
 * typed DL_TTI/UL_TTI/TX_DATA/UL_DCI messages. There is no private
 * loopback message dialect.
 */
#ifndef GNB_NFAPI_IO_H
#define GNB_NFAPI_IO_H

#include "up_state.h"
#include "nfapi/nfapi_timing.h"

/* Configure the internal PHY simulator before its worker starts. Capacity
 * and timing come from SMO/local deployment configuration; no C defaults
 * are substituted. */
int nfapi_io_internal_configure(const struct nfapi_timing_cfg *timing,
                                uint16_t pending_entries);
void nfapi_io_internal_cleanup(void);
/* Latest absolute slot observed by the explicitly selected internal PHY.
 * Zero is returned when that clock is not active (integrated/external PHY). */
uint64_t nfapi_io_internal_live_slot(void);
uint64_t nfapi_io_external_tx_fail(void);

/* pthread entry point. Arg is a struct gnb_up_state *. */
void *nfapi_io_loop(void *arg);

#endif /* GNB_NFAPI_IO_H */
