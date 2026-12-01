/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * event_ring.h — UP->CP event ring. Fixed-size slots carrying one
 * gnb_up_event_type payload each; producer is any C worker; consumer
 * is the single Go drain goroutine.
 *
 * eventfd is signalled on enqueue if the ring was empty.
 *
 * Status: placeholder.
 */
#ifndef GNB_EVENT_RING_H
#define GNB_EVENT_RING_H

#include <stdint.h>
#include "events.h"

int  gnb_event_ring_init(unsigned slot_count);
int  gnb_event_ring_fd(void);

int  gnb_event_post_ul_rrc      (uint32_t ue_id, uint8_t srb, const void *pdu, uint16_t len);
int  gnb_event_post_rach        (uint16_t cell, uint8_t preamble, uint16_t rnti, uint32_t ta);
int  gnb_event_post_rlc_failure (uint32_t ue_id, uint8_t bearer, uint8_t rlc_mode);
int  gnb_event_post_ue_inactive (uint32_t ue_id);

#endif /* GNB_EVENT_RING_H */
