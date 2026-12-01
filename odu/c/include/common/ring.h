/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * ring.h — lock-free SPSC byte-slot ring.
 *
 * Milestone-1 impl: plain C11 (atomics, no DPDK). Slot size is fixed
 * at the mandatory image-build ring-slot capacity; each enqueue writes a
 * length-prefixed record.
 * Capacity is power-of-2 so the index mask is cheap.
 *
 * A ring may optionally carry an eventfd: every enqueue writes 1 to
 * the fd so the consumer (blocked in epoll_wait) wakes up. CP->UP has
 * no eventfd — the C worker polls. UP->CP has one — the Go drain
 * goroutine blocks on it.
 *
 * Future: an alternate rte_ring-backed impl can live behind
 * WITH_DPDK; the API here stays stable.
 */
#ifndef GNB_RING_H
#define GNB_RING_H

#include <stdint.h>
#include "common/gnb_capacity.h"

typedef struct gnb_ring gnb_ring_t;

/* Create a ring with n_slots (must be power of 2) and optionally an
 * eventfd for notify. Returns NULL on failure. */
gnb_ring_t *gnb_ring_create(uint32_t n_slots, int with_notify);
void        gnb_ring_destroy(gnb_ring_t *r);

/* Event fd for consumer epoll, or -1 if the ring has no notify. */
int gnb_ring_notify_fd(const gnb_ring_t *r);

/* Enqueue a length-prefixed payload. Returns 0 on success, -1 if the
 * ring is full, -2 if the payload is larger than the slot. */
int gnb_ring_enqueue(gnb_ring_t *r, const void *data, uint32_t len);

/* Dequeue next record into buf. Returns 0 on success and sets
 * *out_len. Returns -1 if empty, -2 if record is larger than bufsz. */
int gnb_ring_dequeue(gnb_ring_t *r, void *buf, uint32_t bufsz, uint32_t *out_len);

/* Non-blocking peek. Returns 1 if there is a record to dequeue. */
int gnb_ring_has_data(const gnb_ring_t *r);

#endif /* GNB_RING_H */
