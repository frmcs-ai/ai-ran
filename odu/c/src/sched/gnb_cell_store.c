/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
#include "sched/gnb_ctx.h"
#include "sched/gnb_cell_store.h"
#include <errno.h>

/* This module's state, one per cell (sched/gnb_ctx.h). */
struct cell_state {
    struct gnb_cell_params cell;
};
static void cell_state_init(void *p)
{
    struct cell_state *s = p;
    (void)s;
}
static struct cell_state *CS(void)
{
    return gnb_ctx_state(GNB_CTX_CELL, sizeof(struct cell_state), cell_state_init);
}

int gnb_cell_store_set(const struct gnb_cell_params *cell)
{
    if (!cell) return -EINVAL;
    struct gnb_cell_params c = *cell;
    c.valid = 0;
    if (gnb_cell_params_validate_and_derive(&c) != 0) return -EINVAL;   /* logs each refusal */
    CS()->cell = c;
    return 0;
}

const struct gnb_cell_params *gnb_cell_store_get(void)
{
    return CS()->cell.valid ? &CS()->cell : 0;
}
