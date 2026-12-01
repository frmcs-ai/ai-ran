/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_eal.h — DPDK EAL bring-up wrapper.
 *
 * gnb_up_init.c calls gnb_eal_init early, before any mempool or
 * ring is created. Only compiled-in work happens under
 * -DGNB_USE_DPDK; without the flag the functions are no-ops so the
 * boot path stays identical between builds.
 *
 * EAL arguments are derived from cp.Config (Bridge.HotCores, socket
 * memory size). The Go side serialises them into a small struct the
 * bridge hands to this layer.
 */
#ifndef GNB_COMMON_GNB_EAL_H
#define GNB_COMMON_GNB_EAL_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

struct gnb_eal_config {
    /* Lcores the EAL will treat as usable (comma-separated list,
     * e.g. "2,3,4,5"). `""` falls back to rte_eal_init defaults. */
    const char *lcores;

    /* Memory per NUMA node in MB (comma-separated), e.g. "1024,1024"
     * for a dual-socket host. `""` lets DPDK pick. */
    const char *socket_mem;

    /* Hugepage directory override ("" = /dev/hugepages default). */
    const char *huge_dir;

    /* File prefix so multiple gNB processes can share a host. */
    const char *file_prefix;
};

/* Initialise the DPDK runtime. Returns 0 on success or a negative
 * errno on failure. Without GNB_USE_DPDK this is a stub that
 * returns 0 so callers don't need the flag themselves. */
int gnb_eal_init(const struct gnb_eal_config *cfg);

/* Drain + shut down the EAL. Safe to call without a matching init. */
void gnb_eal_shutdown(void);

/* True when EAL is up. Lets L2 boot code branch between the DPDK
 * path and the explicitly selected heap backend without leaking #ifdefs
 * everywhere. The runtime configuration is checked against the build. */
int gnb_eal_is_running(void);

#ifdef __cplusplus
}
#endif

#endif /* GNB_COMMON_GNB_EAL_H */
