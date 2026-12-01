# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Per-layer static archive layout for the CU-UP data path. Each layer
# builds into its own lib<layer>.a under c/build/; libocuup.a is the
# union archive cgo links against.
#
# Layer ownership:
#   common — c/src/common/    typed record rings and UE table
#   pdcp   — c/src/pdcp/      TS 38.323 (R19)
#   sdap   — c/src/sdap/      TS 37.324 (R19)
#   gtp    — c/src/gtp/       TS 29.281 (F1-U/NG-U/Xn-U) + sockets +
#                               TEID table + NR-U + PDU-Session container
#   up     — c/src/up/        lifecycle, CP-IPC worker, L2 worker
#
# Public rollup header per layer is c/include/<layer>.h.

ROOT    := $(abspath $(dir $(firstword $(MAKEFILE_LIST)))/..)
C_ROOT  := $(ROOT)/c
BUILD   := $(C_ROOT)/build

CC      ?= gcc
AR      ?= ar

INCS := -I$(C_ROOT)/include \
        -I$(C_ROOT)/src/up

CFLAGS  := -std=c11 -Wall -Wextra -Wpedantic -Werror -O2 -fPIC -pthread \
           -MMD -MP $(INCS)

# ───── Per-layer source lists ──────────────────────────────────────

SRCS_COMMON := $(wildcard $(C_ROOT)/src/common/*.c)
SRCS_PDCP   := $(wildcard $(C_ROOT)/src/pdcp/*.c)
SRCS_SDAP   := $(wildcard $(C_ROOT)/src/sdap/*.c)
SRCS_GTP    := $(wildcard $(C_ROOT)/src/gtp/*.c)
SRCS_UP     := $(wildcard $(C_ROOT)/src/up/*.c)

ALL_SRCS := $(SRCS_COMMON) $(SRCS_PDCP) $(SRCS_SDAP) $(SRCS_GTP) $(SRCS_UP)

obj-of   = $(patsubst $(C_ROOT)/%.c,$(BUILD)/%.o,$(1))

OBJS_COMMON := $(call obj-of,$(SRCS_COMMON))
OBJS_PDCP   := $(call obj-of,$(SRCS_PDCP))
OBJS_SDAP   := $(call obj-of,$(SRCS_SDAP))
OBJS_GTP    := $(call obj-of,$(SRCS_GTP))
OBJS_UP     := $(call obj-of,$(SRCS_UP))
ALL_OBJS    := $(OBJS_COMMON) $(OBJS_PDCP) $(OBJS_SDAP) $(OBJS_GTP) $(OBJS_UP)

LIB_COMMON := $(BUILD)/libcommon.a
LIB_PDCP   := $(BUILD)/libpdcp.a
LIB_SDAP   := $(BUILD)/libsdap.a
LIB_GTP    := $(BUILD)/libgtp.a
LIB_UP     := $(BUILD)/libup.a
ALL_LIBS   := $(LIB_COMMON) $(LIB_PDCP) $(LIB_SDAP) $(LIB_GTP) $(LIB_UP)

LIB_UNION := $(BUILD)/libocuup.a

.PHONY: all clean layers
all: $(LIB_UNION)
layers: $(ALL_LIBS)

$(LIB_COMMON): $(OBJS_COMMON)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_PDCP): $(OBJS_PDCP)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_SDAP): $(OBJS_SDAP)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_GTP): $(OBJS_GTP)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_UP): $(OBJS_UP)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

# Union archive depends on the objects it is built from (see odu/c
# Makefile: layer-lib-only deps let a stale union survive rebuilds).
$(LIB_UNION): $(ALL_LIBS) $(ALL_OBJS)
	@mkdir -p $(dir $@)
	rm -f $@
	$(AR) rcs $@ $(ALL_OBJS)

$(BUILD)/%.o: $(C_ROOT)/%.c
	@mkdir -p $(dir $@)
	$(CC) $(CFLAGS) -c $< -o $@

-include $(ALL_OBJS:.o=.d)

# ───── Byte-vector / end-to-end tests under c/test/<layer>/ ─────────
# Each links the union archive; `make test-c` builds and runs them all.
# -lcrypto for the PDCP NEA/NIA path; -lpthread for the ring/worker.

TEST_SRCS := $(wildcard $(C_ROOT)/test/*/*.c)
TEST_BINS := $(patsubst $(C_ROOT)/test/%.c,$(BUILD)/test/%,$(TEST_SRCS))

$(BUILD)/test/%: $(C_ROOT)/test/%.c $(LIB_UNION)
	@mkdir -p $(dir $@)
	$(CC) $(CFLAGS) -I$(C_ROOT)/src/up $< $(LIB_UNION) -o $@ -lpthread -lcrypto -lz

.PHONY: test-c
test-c: $(TEST_BINS)
	@set -e; for t in $(TEST_BINS); do echo "── $$(basename $$t)"; $$t; done

clean:
	rm -rf $(BUILD)
