/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_sched_internal.h - what the per-UE scheduler's source files share
 * with one another and with nothing else: gnb_ue_sched.c (the UE table,
 * UL demand, the per-slot engine), gnb_harq.c (the HARQ store and
 * processes), gnb_link.c (link adaptation) and gnb_policy.c (the
 * scheduling policy). The public interface is sched/gnb_ue_sched.h.
 */
#ifndef GNB_SCHED_INTERNAL_H
#define GNB_SCHED_INTERNAL_H

#include "sched/gnb_ue_sched.h"

#include <pthread.h>
#include <stdatomic.h>

/* The policy store. Three buffers: the one in force for the slot being
 * planned (pinned), the latest accepted (active), and one to write the
 * next push into -- a push never writes a buffer anyone may be reading,
 * and the scheduler sees a push whole, from the next slot it pins. */
/* This module's state, one per cell (sched/gnb_ctx.h). */
struct policy_state {
    struct gnb_sched_policy pol[3];
    uint32_t gen_of[3];            /* the install each buffer holds */
    _Atomic int active;            /* latest accepted, -1 = none */
    _Atomic int pinned;            /* in force for the slot being planned */
    uint32_t gen;                  /* installs so far (under mu) */
    pthread_mutex_t mu;
    uint64_t ue_full_rejects;
};

/* gnb_policy.c */
struct policy_state *PS(void);
const struct gnb_sched_policy *policy(void);
uint8_t sched_min_k1_floor(void);

/* gnb_harq.c */
void proc_idle(struct gnb_ue_ctx *u, struct gnb_harq_proc *p);

/* gnb_link.c */
void olla_update(int32_t *off, int success, int base, int have_base);
int ul_snr_mcs(const struct gnb_ue_ctx *u);
uint8_t cqi_table(void);

#endif /* GNB_SCHED_INTERNAL_H */
