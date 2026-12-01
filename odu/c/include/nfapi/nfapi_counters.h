/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_counters.h — public observability counters for the nFAPI
 * I/O thread (see c/src/nfapi/nfapi_io.c). Split out of the internal
 * nfapi_io.h so cgo can import it without pulling in up_state.h.
 */
#ifndef GNB_NFAPI_COUNTERS_H
#define GNB_NFAPI_COUNTERS_H

#include <stdint.h>

uint64_t nfapi_io_drops_bad_header(void);
uint64_t nfapi_io_drops_unknown_id(void);
uint64_t nfapi_io_drops_length_mismatch(void);
void     nfapi_io_count_bad_header(void);

/* SCF 222 §3.4 timing-window enforcement (nfapi_timing.h). */
uint64_t nfapi_io_timing_late(void);
uint64_t nfapi_io_timing_early(void);
uint64_t nfapi_io_timing_k2_viol(void);
uint64_t nfapi_io_bad_n_ue(void);

void     nfapi_io_reset_counters(void);

#endif /* GNB_NFAPI_COUNTERS_H */
