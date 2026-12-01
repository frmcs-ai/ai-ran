/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_si.h - public Other-SI scheduling ABI shared by the C control
 * boundary and MAC SI store.
 */
#ifndef GNB_SI_H
#define GNB_SI_H

#include <stdint.h>

/* Local TS 38.331 v19.3.0 clause 5.2.2.3.2 determines an SI-window start
 * from x = (p - 1) * w, slot a = x mod N, and the radio-frame residue
 * floor(x / N) modulo T. `window_position` is the normalized one-based
 * p: the entry number n for schedulingInfoList, or si-WindowPosition
 * for schedulingInfoList2. The physical values here must be the same
 * ones encoded in SIB1; they are not ASN.1 enumeration indexes.
 *
 * Clause 6.3.2 SI-SchedulingInfo defines T as rf8..rf512, w as
 * s5..s5120, and si-WindowPosition as 1..256. The same field
 * description requires the SI-window length not to exceed the SI
 * periodicity. `slots_per_frame` is the configured cell value N used
 * by the clause 5.2.2.3.2 formula. */
struct gnb_si_schedule {
    uint16_t periodicity_rf;
    uint16_t window_position;
    uint16_t window_length_slots;
    uint16_t slots_per_frame;
};

static inline int
gnb_si_schedule_is_valid(const struct gnb_si_schedule *s)
{
    uint32_t period_slots;
    uint32_t x;

    if (!s) return 0;
    switch (s->periodicity_rf) {
    case 8u:
    case 16u:
    case 32u:
    case 64u:
    case 128u:
    case 256u:
    case 512u:
        break;
    default:
        return 0;
    }
    if (s->window_position < 1u || s->window_position > 256u)
        return 0;
    switch (s->window_length_slots) {
    case 5u:
    case 10u:
    case 20u:
    case 40u:
    case 80u:
    case 160u:
    case 320u:
    case 640u:
    case 1280u:
    case 2560u:
    case 5120u:
        break;
    default:
        return 0;
    }
    /* Clause 6.3.2 restricts s2560 and s5120 to 480-kHz SCS. The
     * active C cell model below supports mu=0..3 only, so those two
     * schema values cannot describe an executable schedule here. */
    if (s->window_length_slots >= 2560u)
        return 0;

    /* These are the radio-frame slot counts supported by the active
     * C cell model. This is a capability check, not a protocol default. */
    switch (s->slots_per_frame) {
    case 10u:
    case 20u:
    case 40u:
    case 80u:
        break;
    default:
        return 0;
    }

    period_slots = (uint32_t)s->periodicity_rf * s->slots_per_frame;
    if ((uint32_t)s->window_length_slots > period_slots)
        return 0;
    x = ((uint32_t)s->window_position - 1u) * s->window_length_slots;
    /* No SFN modulo T can equal floor(x/N) once that value reaches T. */
    if (x / s->slots_per_frame >= s->periodicity_rf)
        return 0;
    return 1;
}

#endif /* GNB_SI_H */
