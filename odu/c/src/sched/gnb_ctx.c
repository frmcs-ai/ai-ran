/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_ctx.c - per-cell configuration contexts (gnb_ctx.h).
 */
#include "sched/gnb_ctx.h"

#include <pthread.h>
#include <stdatomic.h>
#include <stdlib.h>

struct gnb_ctx {
    _Atomic(void *) mod[GNB_CTX_MODS];
};

static struct gnb_ctx g_default;
static _Thread_local struct gnb_ctx *t_bound;
static pthread_mutex_t g_create_mu = PTHREAD_MUTEX_INITIALIZER;

struct gnb_ctx *gnb_ctx_new(void) { return calloc(1, sizeof(struct gnb_ctx)); }

void gnb_ctx_free(struct gnb_ctx *c)
{
    if (!c || c == &g_default) return;
    for (unsigned i = 0; i < GNB_CTX_MODS; i++) free(atomic_load(&c->mod[i]));
    free(c);
}

struct gnb_ctx *gnb_ctx_current(void) { return t_bound ? t_bound : &g_default; }

struct gnb_ctx *gnb_ctx_bind(struct gnb_ctx *c)
{
    struct gnb_ctx *prev = t_bound;
    t_bound = (c == &g_default) ? NULL : c;
    return prev;
}

void *gnb_ctx_state(enum gnb_ctx_mod m, size_t size, void (*init)(void *))
{
    struct gnb_ctx *c = gnb_ctx_current();
    void *s = atomic_load_explicit(&c->mod[m], memory_order_acquire);
    if (s) return s;
    pthread_mutex_lock(&g_create_mu);
    s = atomic_load_explicit(&c->mod[m], memory_order_relaxed);
    if (!s) {
        s = calloc(1, size);
        if (s && init) init(s);
        atomic_store_explicit(&c->mod[m], s, memory_order_release);
    }
    pthread_mutex_unlock(&g_create_mu);
    return s;
}
