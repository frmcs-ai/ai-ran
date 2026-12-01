/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_ctx.h - the configuration a cell's scheduler reads (its cell
 * parameters, radio profile, policy, slice table, SI store, MIB table,
 * CQI offset, PUCCH resources in use, SRB1 LCP), one set per cell.
 *
 * Each module keeps its state private and fetches it from the context the
 * calling thread is bound to (gnb_ctx_current): a thread that binds no
 * context works on the process's default one, which is what a one-cell
 * O-DU does. A plan binds its context (plan_cfg.ctx) on every call into it,
 * so two plans in one process - on one thread or on two - each read their
 * own cell. Configuration pushed from another thread goes to the context
 * that thread binds first (gnb_ctx_bind).
 */
#ifndef GNB_CTX_H
#define GNB_CTX_H

#include <stddef.h>

struct gnb_ctx;

enum gnb_ctx_mod {
    GNB_CTX_CELL, GNB_CTX_RADIO, GNB_CTX_POLICY, GNB_CTX_SLICE, GNB_CTX_SI,
    GNB_CTX_MIB, GNB_CTX_MAC, GNB_CTX_PUCCH, GNB_CTX_RUN, GNB_CTX_QOS,
    GNB_CTX_MODS
};

/* A new, empty context (every module unconfigured); NULL out of memory. */
struct gnb_ctx *gnb_ctx_new(void);
/* Frees a context no thread is bound to and no plan uses. */
void gnb_ctx_free(struct gnb_ctx *c);
/* The context the calling thread works on: its bound one, else the default. */
struct gnb_ctx *gnb_ctx_current(void);
/* Binds the calling thread to c (NULL: the default); returns the previous binding. */
struct gnb_ctx *gnb_ctx_bind(struct gnb_ctx *c);
/* A module's state in the current context, created zeroed and passed to
 * init on first use. NULL out of memory. */
void *gnb_ctx_state(enum gnb_ctx_mod m, size_t size, void (*init)(void *));

#endif /* GNB_CTX_H */
