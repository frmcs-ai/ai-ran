/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * ring.c — lock-free SPSC byte-slot ring, plain C11.
 *
 * Used for CP<->UP control-plane plumbing (commands Go->C, events
 * C->Go). The data-plane path (milestone 4+) uses rte_ring over DPDK
 * mempools instead.
 */
#include "common/ring.h"

#include <errno.h>
#include <fcntl.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/eventfd.h>
#include <unistd.h>

struct gnb_ring {
    uint32_t size;
    uint32_t mask;
    uint32_t slot_bytes;
    _Atomic uint32_t head;
    _Atomic uint32_t tail;
    int      notify_fd;
    uint8_t *slots;
};

static int is_pow2(uint32_t x) { return x && !(x & (x - 1)); }

gnb_ring_t *gnb_ring_create(uint32_t n_slots, uint32_t slot_bytes,
                            int with_notify) {
    if (!is_pow2(n_slots) || slot_bytes <= sizeof(uint32_t) ||
        (size_t)n_slots > SIZE_MAX / (size_t)slot_bytes) return NULL;

    gnb_ring_t *r = calloc(1, sizeof(*r));
    if (!r) return NULL;
    r->size = n_slots;
    r->mask = n_slots - 1;
    r->slot_bytes = slot_bytes;
    atomic_store_explicit(&r->head, 0, memory_order_relaxed);
    atomic_store_explicit(&r->tail, 0, memory_order_relaxed);
    r->notify_fd = -1;
    r->slots = calloc((size_t)n_slots, (size_t)slot_bytes);
    if (!r->slots) { free(r); return NULL; }

    if (with_notify) {
        r->notify_fd = eventfd(0, EFD_NONBLOCK | EFD_CLOEXEC);
        if (r->notify_fd < 0) {
            free(r->slots); free(r); return NULL;
        }
    }
    return r;
}

void gnb_ring_destroy(gnb_ring_t *r) {
    if (!r) return;
    if (r->notify_fd >= 0) close(r->notify_fd);
    free(r->slots);
    free(r);
}

int gnb_ring_notify_fd(const gnb_ring_t *r) {
    return r ? r->notify_fd : -1;
}

uint32_t gnb_ring_record_capacity(const gnb_ring_t *r) {
    return r ? r->slot_bytes - (uint32_t)sizeof(uint32_t) : 0u;
}

int gnb_ring_enqueue(gnb_ring_t *r, const void *data, uint32_t len) {
    if (!r || (len != 0u && !data)) return -1;
    if (len > gnb_ring_record_capacity(r)) return -2;

    uint32_t head = atomic_load_explicit(&r->head, memory_order_relaxed);
    uint32_t tail = atomic_load_explicit(&r->tail, memory_order_acquire);
    if ((head - tail) >= r->size) return -1;

    uint8_t *slot = r->slots +
                    ((size_t)(head & r->mask) * (size_t)r->slot_bytes);
    memcpy(slot, &len, sizeof(uint32_t));
    if (len != 0u) memcpy(slot + sizeof(uint32_t), data, len);
    atomic_store_explicit(&r->head, head + 1, memory_order_release);

    if (r->notify_fd >= 0) {
        uint64_t one = 1;
        ssize_t w;
        do { w = write(r->notify_fd, &one, sizeof(one)); }
        while (w < 0 && errno == EINTR);
        /* If EAGAIN (counter near max), consumer will still see the
         * new record via index compare on its next drain pass. */
    }
    return 0;
}

int gnb_ring_dequeue(gnb_ring_t *r, void *buf, uint32_t bufsz, uint32_t *out_len) {
    if (!r || !buf || !out_len) return -1;

    uint32_t tail = atomic_load_explicit(&r->tail, memory_order_relaxed);
    uint32_t head = atomic_load_explicit(&r->head, memory_order_acquire);
    if (tail == head) return -1;

    uint8_t *slot = r->slots +
                    ((size_t)(tail & r->mask) * (size_t)r->slot_bytes);
    uint32_t len;
    memcpy(&len, slot, sizeof(uint32_t));
    if (len > gnb_ring_record_capacity(r) || len > bufsz) return -2;
    if (len != 0u) memcpy(buf, slot + sizeof(uint32_t), len);
    *out_len = len;
    atomic_store_explicit(&r->tail, tail + 1, memory_order_release);
    return 0;
}

int gnb_ring_has_data(const gnb_ring_t *r) {
    if (!r) return 0;
    uint32_t tail = atomic_load_explicit(&r->tail, memory_order_relaxed);
    uint32_t head = atomic_load_explicit(&r->head, memory_order_acquire);
    return tail != head;
}
