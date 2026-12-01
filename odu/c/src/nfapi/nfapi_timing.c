/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_timing.c — P7 slot-timing model (SCF 222.10.x §3.4).
 */
#include "nfapi/nfapi_timing.h"
#include <errno.h>
#include <string.h>
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_NFAPI
#include "common/gnb_log.h"

int nfapi_timing_init(struct nfapi_timing *t,
                      const struct nfapi_timing_cfg *cfg,
                      uint64_t now_us)
{
    if (!t) return -EINVAL;
    memset(t, 0, sizeof(*t));
    if (!cfg || cfg->mu > 4u || cfg->ahead_max == 0u ||
        cfg->ul_k2_min > cfg->ahead_max)
        return -EINVAL;

    t->cfg = *cfg;
    t->slots_per_frame = 10u << cfg->mu;
    t->slot_us         = 1000u >> cfg->mu;
    t->period          = 1024u * t->slots_per_frame;
    t->epoch_us        = now_us;
    return 0;
}

uint64_t nfapi_timing_now_slot(const struct nfapi_timing *t,
                               uint64_t now_us)
{
    if (now_us <= t->epoch_us) return 0;
    return (now_us - t->epoch_us) / t->slot_us;
}

void nfapi_timing_sfn_slot(const struct nfapi_timing *t, uint64_t abs_slot,
                           uint16_t *sfn, uint16_t *slot)
{
    uint64_t in_period = abs_slot % t->period;
    if (sfn)  *sfn  = (uint16_t)(in_period / t->slots_per_frame);
    if (slot) *slot = (uint16_t)(in_period % t->slots_per_frame);
}

int32_t nfapi_timing_delta(const struct nfapi_timing *t, uint64_t now_slot,
                           uint16_t sfn, uint16_t slot)
{
    uint32_t target = (uint32_t)(sfn % 1024u) * t->slots_per_frame +
                      (uint32_t)(slot % t->slots_per_frame);
    uint32_t now_mod = (uint32_t)(now_slot % t->period);
    uint32_t fwd = (target + t->period - now_mod) % t->period;
    if (fwd > t->period / 2u) {
        return -(int32_t)(t->period - fwd);
    }
    return (int32_t)fwd;
}

enum nfapi_timing_verdict nfapi_timing_check_dl(const struct nfapi_timing *t,
                                                uint64_t now_slot,
                                                uint16_t sfn, uint16_t slot)
{
    int32_t d = nfapi_timing_delta(t, now_slot, sfn, slot);
    if (d < 0) return NFAPI_TIMING_LATE;
    if (d > (int32_t)t->cfg.ahead_max) return NFAPI_TIMING_EARLY;
    return NFAPI_TIMING_OK;
}

enum nfapi_timing_verdict nfapi_timing_check_ul(const struct nfapi_timing *t,
                                                uint64_t now_slot,
                                                uint16_t sfn, uint16_t slot)
{
    int32_t d = nfapi_timing_delta(t, now_slot, sfn, slot);
    if (d < 0) return NFAPI_TIMING_LATE;
    if (d > (int32_t)t->cfg.ahead_max) return NFAPI_TIMING_EARLY;
    if (d < (int32_t)t->cfg.ul_k2_min) return NFAPI_TIMING_K2_VIOL;
    return NFAPI_TIMING_OK;
}

uint64_t nfapi_timing_slot_start_us(const struct nfapi_timing *t,
                                    uint64_t abs_slot)
{
    return t->epoch_us + abs_slot * t->slot_us;
}
