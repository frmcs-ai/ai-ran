/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * oai_prach_tmpl.h — golden PRACH-occasion UL_TTI.request body for
 * the oai-pnf peer profile (milestone M5 stage 1). GENERATED from
 * the all-OAI registration capture (scratch mktmpl2.sh). Cadence in
 * the capture: slot 19, odd SFNs (5109/5109 occasions). Only the
 * SFN field (body[0..1], BE) varies across occasions.
 */
#ifndef GNB_OAI_PRACH_TMPL_H
#define GNB_OAI_PRACH_TMPL_H

#include <stdint.h>

static const uint8_t oai_tmpl_ultti_prach_body[] = {
    0x00, 0x01, 0x00, 0x13, 0x01, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 
    0x00, 0x17, 0x00, 0x00, 0x03, 0x05, 0x00, 0x00, 0x00, 0x22, 0x00, 
    0x00, 0x01, 0x00, 0x0c, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 
};

#endif /* GNB_OAI_PRACH_TMPL_H */
