/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_log.h - logging for the C data path.
 *
 * The standard this has to meet is not "a problem did not happen". It
 * is "when a problem happens, the log says why". A 32-UE run in which
 * 25 UEs failed to attach once produced zero warnings, and even after
 * the attach ladder was instrumented the run could show 166 RARs
 * transmitted and 7 answered without saying what became of the other
 * 159. Counters tell you the shape of a failure; only a line at the
 * point of failure tells you its cause.
 *
 * Four things shape the interface.
 *
 * LEVELS. ERROR and WARN are for things that are wrong. INFO carries
 * the per-UE lifecycle -- the attach ladder, one line per step. DEBUG
 * carries the per-slot detail that explains a step that went wrong:
 * which slot, which PRBs, which deadline, what the alternative was.
 *
 * MODULES. Every line names the module it came from, so a log can be
 * filtered to one layer, and so DEBUG can be turned on for the RA path
 * without the PHY interface burying it. A file declares its module by
 * defining GNB_LOG_MOD before including this header.
 *
 * UE CONTEXT. Use the _UE forms for anything about a UE. They put the
 * RNTI first in one fixed spelling, so `grep rnti=0x4606` returns that
 * UE's whole story across every module and both halves of the process.
 *
 * RATE LIMITING. The plain macros are limited (first five, then powers
 * of ten, carrying the running count) because they sit on per-slot and
 * per-packet paths. The _UE forms are NOT: they are bounded by the UE
 * count, and limiting them would drop the sixth UE's attach while
 * keeping the first five -- exactly the evidence needed when a cell
 * stops at seven.
 */
#ifndef GNB_LOG_H
#define GNB_LOG_H

#include <stdatomic.h>
#include <stdint.h>

enum gnb_log_level {
    GNB_LVL_OFF   = -1,
    GNB_LVL_ERROR = 0,
    GNB_LVL_WARN  = 1,
    GNB_LVL_INFO  = 2,
    GNB_LVL_DEBUG = 3,
};

/* One per layer that can fail on its own. Keep in step with
 * gnb_log_module_name(). */
enum gnb_log_module {
    GNB_MOD_COMMON = 0,
    GNB_MOD_MAC,
    GNB_MOD_RLC,
    GNB_MOD_SCHED,
    GNB_MOD_UP,
    GNB_MOD_NFAPI,
    GNB_MOD_GTP,
    GNB_MOD_RA,        /* random access: its own, because it is the
                        * path most often under investigation */
    GNB_MOD_COUNT
};

/* A file names its module before including this header. Falling back to
 * COMMON is deliberate: an un-tagged line is still emitted, just less
 * filterable. */
#ifndef GNB_LOG_MOD
#define GNB_LOG_MOD GNB_MOD_COMMON
#endif

const char *gnb_log_module_name(int mod);
int         gnb_log_module_from_name(const char *name);  /* -1 unknown */

/* One immutable packed policy, four bits per module (level + 1). Publishing
 * a policy cannot expose a partially updated set of module thresholds. */
extern _Atomic uint64_t gnb_log_policy;

void gnb_log_set_level(int lvl);                     /* all modules */
int  gnb_log_set_module_level(const char *mod, int lvl);
int  gnb_log_level_from_name(const char *name);      /* -2 unknown */

/* Parse a spec like "info,ra=debug,nfapi=warn". Returns 0, or -1 on the
 * first term that does not parse -- a misspelt module must be refused,
 * not silently ignored, or an operator believes DEBUG is on when it is
 * not. */
int gnb_log_configure(const char *spec);
int gnb_log_set_format(const char *format);

static inline int gnb_log_enabled(int mod, int lvl)
{
    if (mod < 0 || mod >= GNB_MOD_COUNT || lvl < GNB_LVL_ERROR) return 0;
    uint64_t policy = atomic_load_explicit(&gnb_log_policy, memory_order_relaxed);
    return lvl + 1 <= (int)((policy >> (4u * (unsigned)mod)) & 15u);
}

int gnb_log_should(uint64_t count);

void gnb_log_emit(const char *level, int mod, const char *site,
                  uint64_t count, const char *fmt, ...)
    __attribute__((format(printf, 5, 6)));

void gnb_log_emit_ue(const char *level, int mod, const char *site,
                     uint64_t count, uint16_t rnti, const char *fmt, ...)
    __attribute__((format(printf, 6, 7)));

void gnb_log_event(const char *level, int mod, const char *site,
                   const char *fmt, ...)
    __attribute__((format(printf, 4, 5)));

void gnb_log_event_ue(const char *level, int mod, const char *site,
                      uint16_t rnti, const char *fmt, ...)
    __attribute__((format(printf, 5, 6)));

/* Optional in-process observer used by the cgo bridge. The C logger remains
 * authoritative for severity/module gating and retains its local stderr/file
 * stream; the observer receives the already-formatted, payload-safe message
 * so the same accepted record can enter the Go ring and SMO live view.
 * Install the sink before worker threads start and do not replace it while
 * they are running. No Go pointer is stored here: only the generated C
 * trampoline address is retained. */
typedef void (*gnb_log_sink_fn)(const char *level, const char *module,
                                const char *site, const char *message,
                                uint64_t occurrence, uint16_t rnti,
                                int has_rnti);
void gnb_log_set_sink(gnb_log_sink_fn sink);

/* Every record the module's configured level admits is emitted; the
 * occurrence counter is carried for correlation, never used to drop. The
 * configured level per module (c_log_module_levels) is the only filter. */
#define GNB_LOG_RATED(lvlname, lvlnum, site, ...)                         \
    do {                                                                  \
        if (!gnb_log_enabled(GNB_LOG_MOD, lvlnum)) break;                 \
        static _Atomic uint64_t gnb_log_n_;                               \
        uint64_t n_ = atomic_fetch_add_explicit(&gnb_log_n_, 1,           \
                                                memory_order_relaxed) + 1;\
        gnb_log_emit((lvlname), GNB_LOG_MOD, (site), n_, __VA_ARGS__);    \
    } while (0)

#define GNB_ERROR(site, ...) GNB_LOG_RATED("ERROR", GNB_LVL_ERROR, site, __VA_ARGS__)
#define GNB_WARN(site, ...)  GNB_LOG_RATED("WARN",  GNB_LVL_WARN,  site, __VA_ARGS__)
#define GNB_INFO(site, ...)  GNB_LOG_RATED("INFO",  GNB_LVL_INFO,  site, __VA_ARGS__)
#define GNB_DEBUG(site, ...) GNB_LOG_RATED("DEBUG", GNB_LVL_DEBUG, site, __VA_ARGS__)

/* UE form for per-slot/per-PDU paths: the same, with the RNTI carried. */
#define GNB_LOG_RATED_UE(lvlname, lvlnum, site, rnti, ...)                \
    do {                                                                  \
        if (!gnb_log_enabled(GNB_LOG_MOD, lvlnum)) break;                 \
        static _Atomic uint64_t gnb_log_n_;                               \
        uint64_t n_ = atomic_fetch_add_explicit(&gnb_log_n_, 1,           \
                                                memory_order_relaxed) + 1;\
        gnb_log_emit_ue((lvlname), GNB_LOG_MOD, (site), n_,              \
                        (uint16_t)(rnti), __VA_ARGS__);                    \
    } while (0)

#define GNB_DEBUG_RATED_UE(site, rnti, ...) \
    GNB_LOG_RATED_UE("DEBUG", GNB_LVL_DEBUG, site, rnti, __VA_ARGS__)

#define GNB_LOG_UE(lvlname, lvlnum, site, rnti, ...)                      \
    do {                                                                  \
        if (!gnb_log_enabled(GNB_LOG_MOD, lvlnum)) break;                 \
        gnb_log_event_ue((lvlname), GNB_LOG_MOD, (site),                  \
                         (uint16_t)(rnti), __VA_ARGS__);                  \
    } while (0)

#define GNB_ERROR_UE(site, rnti, ...) GNB_LOG_UE("ERROR", GNB_LVL_ERROR, site, rnti, __VA_ARGS__)
#define GNB_WARN_UE(site, rnti, ...)  GNB_LOG_UE("WARN",  GNB_LVL_WARN,  site, rnti, __VA_ARGS__)
#define GNB_INFO_UE(site, rnti, ...)  GNB_LOG_UE("INFO",  GNB_LVL_INFO,  site, rnti, __VA_ARGS__)
#define GNB_DEBUG_UE(site, rnti, ...) GNB_LOG_UE("DEBUG", GNB_LVL_DEBUG, site, rnti, __VA_ARGS__)

#endif /* GNB_LOG_H */
