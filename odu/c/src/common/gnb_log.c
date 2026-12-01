/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"

#include <stdarg.h>
#include <stdio.h>
#include <string.h>
#include <strings.h>

static _Atomic int gnb_log_json;
static gnb_log_sink_fn gnb_log_sink;

_Static_assert(GNB_MOD_COUNT == 8, "update the C logging module registry");
/* Closed until bridge.SetLogPolicy publishes the complete required
 * log_level/c_log_module_levels policy before any native worker starts.
 * Zero is initialization state, not an operational logging default. */
_Atomic uint64_t gnb_log_policy;

static uint64_t all_levels(int lvl)
{
    uint64_t policy = 0;
    for (unsigned i = 0; i < GNB_MOD_COUNT; ++i)
        policy |= (uint64_t)(lvl + 1) << (4u * i);
    return policy;
}

static const char *const MOD_NAME[GNB_MOD_COUNT] = {
    "common", "mac", "rlc", "sched", "up", "nfapi", "gtp", "ra",
};

const char *gnb_log_module_name(int mod)
{
    return (mod >= 0 && mod < GNB_MOD_COUNT) ? MOD_NAME[mod] : "?";
}

int gnb_log_module_from_name(const char *name)
{
    if (!name) return -1;
    for (int i = 0; i < GNB_MOD_COUNT; i++)
        if (!strcasecmp(name, MOD_NAME[i])) return i;
    return -1;
}

int gnb_log_level_from_name(const char *name)
{
    if (!name) return -2;
    if (!strcasecmp(name, "off")) return GNB_LVL_OFF;
    if (!strcasecmp(name, "error")) return GNB_LVL_ERROR;
    if (!strcasecmp(name, "warn") || !strcasecmp(name, "warning"))
        return GNB_LVL_WARN;
    if (!strcasecmp(name, "info")) return GNB_LVL_INFO;
    if (!strcasecmp(name, "debug")) return GNB_LVL_DEBUG;
    return -2;
}

void gnb_log_set_level(int lvl)
{
    if (lvl < GNB_LVL_OFF) lvl = GNB_LVL_OFF;
    if (lvl > GNB_LVL_DEBUG) lvl = GNB_LVL_DEBUG;
    atomic_store_explicit(&gnb_log_policy, all_levels(lvl), memory_order_relaxed);
}

int gnb_log_set_module_level(const char *mod, int lvl)
{
    const int m = gnb_log_module_from_name(mod);
    if (m < 0) return -1;
    if (lvl < GNB_LVL_OFF) lvl = GNB_LVL_OFF;
    if (lvl > GNB_LVL_DEBUG) lvl = GNB_LVL_DEBUG;
    uint64_t old = atomic_load_explicit(&gnb_log_policy, memory_order_relaxed);
    uint64_t next;
    do {
        next = (old & ~(UINT64_C(15) << (4u * (unsigned)m))) |
               ((uint64_t)(lvl + 1) << (4u * (unsigned)m));
    } while (!atomic_compare_exchange_weak_explicit(&gnb_log_policy, &old, next,
                                                    memory_order_relaxed, memory_order_relaxed));
    return 0;
}

/* "info,ra=debug,nfapi=warn". A bare level sets every module; a
 * module=level term overrides one. A term that does not parse is an
 * ERROR, not a shrug: an operator who misspells a module would
 * otherwise believe DEBUG is on for a layer that is still silent, and
 * conclude from an empty log that the layer is fine. */
int gnb_log_configure(const char *spec)
{
    if (!spec || !*spec) return -1;
    char buf[256];
    if (strlen(spec) >= sizeof(buf) || spec[0] == ',' ||
        spec[strlen(spec)-1] == ',' || strstr(spec, ",,")) return -1;
    memcpy(buf, spec, strlen(spec) + 1);
    uint64_t next = atomic_load_explicit(&gnb_log_policy, memory_order_relaxed);
    for (char *save = 0, *tok = strtok_r(buf, ",", &save); tok;
         tok = strtok_r(0, ",", &save)) {
        while (*tok == ' ') tok++;
        char *eq = strchr(tok, '=');
        if (!eq) {
            const int lvl = gnb_log_level_from_name(tok);
            if (lvl < GNB_LVL_OFF) return -1;
            next = all_levels(lvl);
            continue;
        }
        *eq = 0;
        const int lvl = gnb_log_level_from_name(eq + 1);
        if (lvl < GNB_LVL_OFF) return -1;
        const int mod = gnb_log_module_from_name(tok);
        if (mod < 0) return -1;
        next = (next & ~(UINT64_C(15) << (4u * (unsigned)mod))) |
               ((uint64_t)(lvl + 1) << (4u * (unsigned)mod));
    }
    atomic_store_explicit(&gnb_log_policy, next, memory_order_relaxed);
    return 0;
}

int gnb_log_set_format(const char *format)
{
    if (!format) return -1;
    if (!strcasecmp(format, "json")) {
        atomic_store_explicit(&gnb_log_json, 1, memory_order_relaxed);
        return 0;
    }
    if (!strcasecmp(format, "text")) {
        atomic_store_explicit(&gnb_log_json, 0, memory_order_relaxed);
        return 0;
    }
    return -1;
}

void gnb_log_set_sink(gnb_log_sink_fn sink)
{
    /* Configuration installs this once, before gnb_up_launch_workers(). */
    gnb_log_sink = sink;
}

static void forward_to_sink(const char *level, int mod, const char *site,
                            const char *message, uint64_t occurrence,
                            uint16_t rnti, int has_rnti)
{
    gnb_log_sink_fn sink = gnb_log_sink;
    if (sink)
        sink(level, gnb_log_module_name(mod), site, message, occurrence,
             rnti, has_rnti);
}

static void json_escape(char *dst, size_t cap, const char *src)
{
    size_t out = 0;
    if (cap == 0) return;
    for (size_t i = 0; src && src[i] && out + 1 < cap; i++) {
        const unsigned char c = (unsigned char)src[i];
        const char *esc = 0;
        if (c == '"') esc = "\\\"";
        else if (c == '\\') esc = "\\\\";
        else if (c == '\n') esc = "\\n";
        else if (c == '\r') esc = "\\r";
        else if (c == '\t') esc = "\\t";
        if (esc) {
            if (out + 2 >= cap) break;
            dst[out++] = esc[0];
            dst[out++] = esc[1];
        } else if (c >= 0x20) {
            dst[out++] = (char)c;
        }
    }
    dst[out] = 0;
}

int gnb_log_should(uint64_t n)
{
    if (n <= 5u) return 1;
    for (uint64_t p = 10u; p <= n; p *= 10u)
        if (p == n) return 1;
    return 0;
}

/* One fprintf per line, so a line from the L2 worker cannot interleave
 * with one from the CP-IPC thread mid-message. */
void gnb_log_emit(const char *level, int mod, const char *site,
                  uint64_t count, const char *fmt, ...)
{
    const int numeric_level = gnb_log_level_from_name(level);
    if (numeric_level < GNB_LVL_ERROR ||
        !gnb_log_enabled(mod, numeric_level)) return;
    char msg[512];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(msg, sizeof(msg), fmt, ap);
	va_end(ap);
	forward_to_sink(level, mod, site, msg, count, 0, 0);
	if (atomic_load_explicit(&gnb_log_json, memory_order_relaxed)) {
        char escaped[1024];
        json_escape(escaped, sizeof(escaped), msg);
        fprintf(stderr, "{\"level\":\"%s\",\"module\":\"%s\",\"service\":\"odu\","
                "\"site\":\"%s\",\"occurrence\":%llu,\"message\":\"%s\"}\n",
                level, gnb_log_module_name(mod), site,
                (unsigned long long)count, escaped);
    } else {
        fprintf(stderr, "level=%s module=%s msg=\"[%s] %s\" service=odu "
                "occurrence=%llu\n",
                level, gnb_log_module_name(mod), site, msg,
                (unsigned long long)count);
    }
}

void gnb_log_emit_ue(const char *level, int mod, const char *site,
                     uint64_t count, uint16_t rnti, const char *fmt, ...)
{
    const int numeric_level = gnb_log_level_from_name(level);
    if (numeric_level < GNB_LVL_ERROR ||
        !gnb_log_enabled(mod, numeric_level)) return;
    char msg[512];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(msg, sizeof(msg), fmt, ap);
    va_end(ap);
    forward_to_sink(level, mod, site, msg, count, rnti, 1);
    if (atomic_load_explicit(&gnb_log_json, memory_order_relaxed)) {
        char escaped[1024];
        json_escape(escaped, sizeof(escaped), msg);
        fprintf(stderr, "{\"level\":\"%s\",\"module\":\"%s\",\"service\":\"odu\","
                "\"site\":\"%s\",\"occurrence\":%llu,\"entity\":{\"rnti\":\"0x%04x\"},"
                "\"message\":\"%s\"}\n",
                level, gnb_log_module_name(mod), site,
                (unsigned long long)count, rnti, escaped);
    } else {
        fprintf(stderr, "level=%s module=%s msg=\"[%s] rnti=%#06x %s\" "
                "service=odu occurrence=%llu\n",
                level, gnb_log_module_name(mod), site, rnti, msg,
                (unsigned long long)count);
    }
}

void gnb_log_event(const char *level, int mod, const char *site,
                   const char *fmt, ...)
{
    const int numeric_level = gnb_log_level_from_name(level);
    if (numeric_level < GNB_LVL_ERROR ||
        !gnb_log_enabled(mod, numeric_level)) return;
    char msg[512];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(msg, sizeof(msg), fmt, ap);
	va_end(ap);
	forward_to_sink(level, mod, site, msg, 0, 0, 0);
	if (atomic_load_explicit(&gnb_log_json, memory_order_relaxed)) {
        char escaped[1024];
        json_escape(escaped, sizeof(escaped), msg);
        fprintf(stderr, "{\"level\":\"%s\",\"module\":\"%s\",\"service\":\"odu\","
                "\"site\":\"%s\",\"message\":\"%s\"}\n",
                level, gnb_log_module_name(mod), site, escaped);
    } else {
        fprintf(stderr, "level=%s module=%s msg=\"[%s] %s\" service=odu\n",
                level, gnb_log_module_name(mod), site, msg);
    }
}

void gnb_log_event_ue(const char *level, int mod, const char *site,
                      uint16_t rnti, const char *fmt, ...)
{
    const int numeric_level = gnb_log_level_from_name(level);
    if (numeric_level < GNB_LVL_ERROR ||
        !gnb_log_enabled(mod, numeric_level)) return;
    char msg[512];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(msg, sizeof(msg), fmt, ap);
	va_end(ap);
	forward_to_sink(level, mod, site, msg, 0, rnti, 1);
	if (atomic_load_explicit(&gnb_log_json, memory_order_relaxed)) {
        char escaped[1024];
        json_escape(escaped, sizeof(escaped), msg);
        fprintf(stderr, "{\"level\":\"%s\",\"module\":\"%s\",\"service\":\"odu\","
                "\"site\":\"%s\",\"entity\":{\"rnti\":\"0x%04x\"},"
                "\"message\":\"%s\"}\n",
                level, gnb_log_module_name(mod), site, rnti, escaped);
    } else {
        fprintf(stderr, "level=%s module=%s msg=\"[%s] rnti=%#06x %s\" "
                "service=odu\n",
                level, gnb_log_module_name(mod), site, rnti, msg);
    }
}
