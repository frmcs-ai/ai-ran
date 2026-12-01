/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mempool_cfg.h - build-owned buffer layout. These are engineering
 * capacities, not protocol constants, and therefore have no source default.
 */
#ifndef GNB_MEMPOOL_CFG_H
#define GNB_MEMPOOL_CFG_H

#if !defined(GNB_MBUF_HEADROOM) || !defined(GNB_MBUF_DATAROOM) || \
    !defined(GNB_MBUF_CACHE_SIZE)
#error "O-DU mbuf headroom, dataroom and cache must be supplied by the build system"
#endif

#endif /* GNB_MEMPOOL_CFG_H */
