// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

#include <stdint.h>

#include "common/gnb_log.h"
#include "log_callback.h"

/* Cgo generates this trampoline for the //export declaration in
 * loglevel.go. Keeping this wrapper in a C translation unit avoids putting a
 * function definition in a cgo preamble, which cgo copies twice. */
extern void goGNBLogSink(char *level, char *module, char *site, char *message,
                         uint64_t occurrence, uint16_t rnti, int has_rnti);

static void bridge_go_log_sink(const char *level, const char *module,
                               const char *site, const char *message,
                               uint64_t occurrence, uint16_t rnti,
                               int has_rnti)
{
    goGNBLogSink((char *)level, (char *)module, (char *)site, (char *)message,
                 occurrence, rnti, has_rnti);
}

void bridge_install_go_log_sink(void)
{
    gnb_log_set_sink(bridge_go_log_sink);
}
