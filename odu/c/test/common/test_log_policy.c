#include "common/gnb_log.h"
#include <assert.h>
#include <pthread.h>
#include <string.h>

static void *read_policy(void *unused)
{
    (void)unused;
    for (int i = 0; i < 100000; ++i) {
        uint64_t p = atomic_load_explicit(&gnb_log_policy, memory_order_relaxed);
        assert(p == UINT64_C(0x33333333) || p == UINT64_C(0x44444444));
    }
    return 0;
}

int main(void)
{
    assert(gnb_log_configure("info,mac=debug,rlc=off") == 0);
    assert(gnb_log_enabled(GNB_MOD_MAC, GNB_LVL_DEBUG));
    assert(!gnb_log_enabled(GNB_MOD_RLC, GNB_LVL_ERROR));
    assert(!gnb_log_enabled(-1, GNB_LVL_INFO));
    uint64_t before = atomic_load(&gnb_log_policy);
    assert(gnb_log_configure("off,misspelled=debug") == -1);
    assert(atomic_load(&gnb_log_policy) == before);
    assert(gnb_log_configure("info,,mac=off") == -1);
    char oversized[512]; memset(oversized, 'a', sizeof(oversized)-1); oversized[511] = 0;
    assert(gnb_log_configure(oversized) == -1);
    assert(atomic_load(&gnb_log_policy) == before);
    assert(gnb_log_set_module_level("mac", GNB_LVL_ERROR) == 0);
    assert(!gnb_log_enabled(GNB_MOD_MAC, GNB_LVL_INFO));
    assert(!gnb_log_enabled(GNB_MOD_RLC, GNB_LVL_ERROR));
    assert(gnb_log_configure("info") == 0);
    pthread_t reader;
    assert(pthread_create(&reader, 0, read_policy, 0) == 0);
    for (int i = 0; i < 10000; ++i)
        assert(gnb_log_configure(i % 2 ? "info" : "debug") == 0);
    assert(pthread_join(reader, 0) == 0);
    return 0;
}
