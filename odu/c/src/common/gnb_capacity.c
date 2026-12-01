/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
#include "common/gnb_capacity.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"

/* Read on the L2 worker and the CP-IPC thread, written once from the
 * configuration path at startup. A plain unsigned is sufficient: the
 * value is word-sized and a reader that races the single write sees
 * either the old or the new capacity, both of which are valid. */
static unsigned g_max_ues;
static unsigned g_harq_processes;

unsigned gnb_capacity_max_ues(void) { return g_max_ues; }

unsigned gnb_capacity_set_max_ues(unsigned n)
{
    if (n == 0u || n > GNB_MAX_UES) return 0u;
    if (g_max_ues != 0u && g_max_ues != n) return 0u;
    g_max_ues = n;
    return g_max_ues;
}

unsigned gnb_capacity_harq_processes(void) { return g_harq_processes; }

void gnb_capacity_harq_processes_unset(void) { g_harq_processes = 0u; }

void gnb_capacity_max_ues_unset(void) { g_max_ues = 0u; }

unsigned gnb_capacity_set_harq_processes(unsigned n)
{
    if (n == 0u || n > GNB_HARQ_DEPTH) return 0u;
    if (g_harq_processes != 0u && g_harq_processes != n) return 0u;
    g_harq_processes = n;
    return g_harq_processes;
}
