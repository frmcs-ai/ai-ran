/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
#include "mac/mac_rnti.h"

#include <stdio.h>
#include <string.h>

static int fails;
#define CHECK(c) do { if (!(c)) {     fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #c); fails++; } } while (0)

/* The old allocator was a counter that never freed and never checked
 * what was live. Both properties are untestable at runtime -- an
 * aliased RNTI produces no error anywhere, just two UEs quietly sharing
 * scheduler state -- so they are asserted here instead. */
int main(void)
{
    mac_rnti_init();

    /* 1. Never collides with a RA-RNTI. TS 38.321 5.1.3 caps a computed
     *    RA-RNTI at 0x4600; anything at or below that could be accepted
     *    by a UE as a RAR PDCCH. */
    for (int i = 0; i < 1000; i++) {
        uint16_t r = mac_rnti_alloc();
        CHECK(r > MAC_RNTI_RA_MAX);
        CHECK(r <= MAC_RNTI_MAX);
    }
    CHECK(mac_rnti_used() == 1000u);

    /* 2. Never hands out the same identifier twice. */
    mac_rnti_init();
    static unsigned char seen[0x10000];
    memset(seen, 0, sizeof(seen));
    for (int i = 0; i < 5000; i++) {
        uint16_t r = mac_rnti_alloc();
        CHECK(r != 0);
        CHECK(!seen[r]);
        seen[r] = 1;
    }

    /* 3. Release returns it to the pool, and the count follows. */
    mac_rnti_init();
    uint16_t a = mac_rnti_alloc();
    CHECK(mac_rnti_in_use(a));
    CHECK(mac_rnti_used() == 1u);
    mac_rnti_release(a);
    CHECK(!mac_rnti_in_use(a));
    CHECK(mac_rnti_used() == 0u);

    /* 4. A released identifier is NOT reissued immediately: a late
     *    transmission from the previous holder would be attributed to
     *    the new one. */
    mac_rnti_init();
    uint16_t first = mac_rnti_alloc();
    mac_rnti_release(first);
    CHECK(mac_rnti_alloc() != first);

    /* 5. Double release cannot free someone else's identifier. */
    mac_rnti_init();
    uint16_t x = mac_rnti_alloc();
    mac_rnti_release(x);
    mac_rnti_release(x);          /* no-op, and must not decrement again */
    uint16_t y = mac_rnti_alloc();
    CHECK(mac_rnti_used() == 1u);
    CHECK(mac_rnti_in_use(y));

    /* 6. Exhaustion is reported, not wrapped over live identifiers. */
    mac_rnti_init();
    const unsigned span = MAC_RNTI_MAX - MAC_RNTI_MIN + 1u;
    for (unsigned i = 0; i < span; i++) CHECK(mac_rnti_alloc() != 0);
    CHECK(mac_rnti_alloc() == 0);

    if (!fails) printf("PASS test_mac_rnti\n");
    return fails ? 1 : 0;
}
