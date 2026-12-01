/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_harq_entity.c — HARQ processes, TS 38.321 §5.3.2.1 downlink and
 * §5.4.2.1 uplink.
 *
 * §5.3.2.1: "The MAC entity includes a HARQ entity for each Serving
 * Cell, which maintains a number of parallel HARQ processes. Each HARQ
 * process is associated with a HARQ process identifier. The HARQ entity
 * directs HARQ information and associated TBs received on the DL-SCH to
 * the corresponding HARQ processes."
 *
 * One entity per direction, with the process count from configuration
 * rather than fixed here.
 */
#include "mac/mac_harq_entity.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"

#include <errno.h>
#include <string.h>

void mac_harq_entity_init(struct mac_harq_entity *e) {
    if (e) memset(e, 0, sizeof(*e));
}

static struct mac_harq_process *proc_of(struct mac_harq_entity *e,
                                        enum mac_harq_dir d, uint8_t pid)
{
    if (!e || pid >= gnb_capacity_harq_processes()) return NULL;
    return (d == MAC_HARQ_DL) ? &e->dl[pid] : &e->ul[pid];
}
static const struct mac_harq_process *
cproc_of(const struct mac_harq_entity *e, enum mac_harq_dir d, uint8_t pid)
{
    if (!e || pid >= gnb_capacity_harq_processes()) return NULL;
    return (d == MAC_HARQ_DL) ? &e->dl[pid] : &e->ul[pid];
}

int mac_harq_new_tx_check(struct mac_harq_entity *e, enum mac_harq_dir d,
                          uint8_t pid, uint8_t rcvd_ndi)
{
    struct mac_harq_process *p = proc_of(e, d, pid);
    if (!p) return -EINVAL;
    /* §5.3.2.2 / §5.4.2.2: "new transmission" if the process was not
     * active OR the NDI has toggled relative to the last-seen value. */
    if (!p->used) return 1;
    return (p->ndi != rcvd_ndi) ? 1 : 0;
}

int mac_harq_tb_store(struct mac_harq_entity *e, enum mac_harq_dir d,
                      uint8_t pid, uint8_t ndi,
                      const uint8_t *tb, uint32_t tb_len)
{
    struct mac_harq_process *p = proc_of(e, d, pid);
    if (!p || !tb) return -EINVAL;
    if (tb_len > GNB_HARQ_TB_CAPACITY_BYTES) return -E2BIG;
    /* New-TX detected by NDI toggle OR fresh slot: reset IRV to 0. */
    int new_tx = (!p->used) || (p->ndi != ndi);
    if (new_tx) {
        p->current_irv = 0;
        p->ndi         = ndi;
    }
    p->used   = 1;
    p->tb_len = tb_len;
    if (tb_len) memcpy(p->tb, tb, tb_len);
    return 0;
}

int mac_harq_tb_fetch(const struct mac_harq_entity *e, enum mac_harq_dir d,
                      uint8_t pid, uint8_t *tb_out, uint32_t cap,
                      uint32_t *tb_len_out)
{
    const struct mac_harq_process *p = cproc_of(e, d, pid);
    if (!p || !tb_out || !tb_len_out) return -EINVAL;
    if (!p->used) return -ENOENT;
    if (p->tb_len > cap) return -ENOSPC;
    memcpy(tb_out, p->tb, p->tb_len);
    *tb_len_out = p->tb_len;
    return 0;
}

int mac_harq_dl_ack(struct mac_harq_entity *e, uint8_t pid) {
    struct mac_harq_process *p = proc_of(e, MAC_HARQ_DL, pid);
    if (!p) return -EINVAL;
    memset(p, 0, sizeof(*p));
    return 0;
}

int mac_harq_dl_nack(struct mac_harq_entity *e, uint8_t pid) {
    struct mac_harq_process *p = proc_of(e, MAC_HARQ_DL, pid);
    if (!p) return -EINVAL;
    if (!p->used) return -ENOENT;
    p->current_irv = (uint8_t)((p->current_irv + 1u) & 0x3u);
    return 0;
}

int mac_harq_process_active(const struct mac_harq_entity *e,
                             enum mac_harq_dir d, uint8_t pid)
{
    const struct mac_harq_process *p = cproc_of(e, d, pid);
    return (p && p->used) ? 1 : 0;
}

uint8_t mac_harq_current_irv(const struct mac_harq_entity *e,
                             enum mac_harq_dir d, uint8_t pid)
{
    const struct mac_harq_process *p = cproc_of(e, d, pid);
    return p ? p->current_irv : 0;
}
