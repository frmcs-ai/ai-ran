/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_eal.c — EAL bring-up shim.
 *
 * Under GNB_USE_DPDK this forwards to rte_eal_init; otherwise the
 * functions are no-ops that return success so the boot path stays
 * identical in both builds.
 */
#include "common/gnb_eal.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"

#include <stddef.h>
#include <stdio.h>
#include <string.h>

#ifdef GNB_USE_DPDK

#include <rte_eal.h>
#include <rte_errno.h>

static int eal_running;

int gnb_eal_init(const struct gnb_eal_config *cfg) {
    /* Build an argv for rte_eal_init. DPDK parses its own flags, so
     * we feed it "gnb" + optional --lcores / --socket-mem / etc.  */
    const char *argv[16];
    int argc = 0;
    argv[argc++] = "gnb";
    if (cfg && cfg->lcores && cfg->lcores[0]) {
        argv[argc++] = "--lcores";
        argv[argc++] = cfg->lcores;
    }
    if (cfg && cfg->socket_mem && cfg->socket_mem[0]) {
        argv[argc++] = "--socket-mem";
        argv[argc++] = cfg->socket_mem;
    }
    if (cfg && cfg->huge_dir && cfg->huge_dir[0]) {
        argv[argc++] = "--huge-dir";
        argv[argc++] = cfg->huge_dir;
    }
    if (cfg && cfg->file_prefix && cfg->file_prefix[0]) {
        argv[argc++] = "--file-prefix";
        argv[argc++] = cfg->file_prefix;
    }
    int rc = rte_eal_init(argc, (char **)argv);
    if (rc < 0) {
        return -rte_errno;
    }
    eal_running = 1;
    return 0;
}

void gnb_eal_shutdown(void) {
    if (eal_running) {
        rte_eal_cleanup();
        eal_running = 0;
    }
}

int gnb_eal_is_running(void) { return eal_running; }

#else /* !GNB_USE_DPDK */

int gnb_eal_init(const struct gnb_eal_config *cfg) { (void)cfg; return 0; }
void gnb_eal_shutdown(void) {}
int gnb_eal_is_running(void) { return 0; }

#endif /* GNB_USE_DPDK */
