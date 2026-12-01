/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
#ifndef PLAN_BIND_H
#define PLAN_BIND_H
/* The O-DU's modules behind the scheduler's seams (plan.h): what
 * l2_worker.c hands plan_init. The scheduler tester supplies its own. */
#include "plan/plan.h"
const struct plan_rlc_api *plan_rlc_bind(void);   /* odu/c/src/rlc (plan_rlc_bind.c) */
const struct plan_mac_api *plan_mac_bind(void);   /* odu/c/src/mac (plan_mac_bind.c) */
#endif
