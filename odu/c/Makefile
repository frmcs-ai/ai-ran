# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Per-layer static archive layout for the ODU data path. Each layer
# builds into its own lib<layer>.a under c/build/; liboduup.a is the
# union archive cgo links against.
#
# Layer ownership:
#   common — c/src/common/    ring, ue_table, buffers, mempool
#   rlc    — c/src/rlc/       TS 38.322 (R19)
#   mac    — c/src/mac/       TS 38.321 (R19)
#   gtp    — c/src/gtp/       TS 29.281 (F1-U GTP-U)
#   sched  — c/src/sched/     MAC scheduler (PF w/ CQI bias)
#   nfapi  — c/src/nfapi/     SCF 222.10 + 225.2.0 P5/P7 hot loop
#   up     — c/src/up/        orchestrator (init, cp_ipc, l2_worker)
#
# Note: PDCP/SDAP/RRC are not in the ODU — they live in the CU.
#
# Public rollup header per layer is c/include/<layer>.h.

ROOT    := $(abspath $(dir $(firstword $(MAKEFILE_LIST)))/..)
C_ROOT  := $(ROOT)/c
BUILD   := $(C_ROOT)/build

CC      ?= gcc
AR      ?= ar

INCS := -I$(C_ROOT)/include \
        -I$(C_ROOT)/src/up \
        -I$(C_ROOT)/src/nfapi

CFLAGS  := -std=c11 -Wall -Wextra -Wpedantic -Werror -O2 -fPIC -pthread \
           -MMD -MP $(INCS)

# The scheduler under the address and undefined-behaviour sanitizers:
# `make sut-lib SUT_SANITIZE=1` builds every object into build-asan and the
# test ABI as build-asan/libplan_sut.so (the tester loads it with libasan
# preloaded). A use after free or an out-of-bounds access fails the case.
ifeq ($(SUT_SANITIZE),1)
BUILD   := $(C_ROOT)/build-asan
CFLAGS  += -fsanitize=address,undefined -fno-omit-frame-pointer -fno-sanitize-recover=undefined
endif
# `make sut-lib SUT_BUILD=build-capacity ODU_BUILD_MAX_UES=512 ...`: the test
# ABI of another build profile (more UEs) in a directory of its own, so the
# reference build stays as it is; the tester loads it through SCHED_SUT_LIB.
ifneq ($(SUT_BUILD),)
BUILD   := $(C_ROOT)/$(SUT_BUILD)
endif
# `make sut-lib SUT_SANITIZE=thread`: the same under ThreadSanitizer, into
# build-tsan (the tester preloads libtsan): a data race between the thread
# that owns the plan and one pushing configuration fails the case.
ifeq ($(SUT_SANITIZE),thread)
BUILD   := $(C_ROOT)/build-tsan
CFLAGS  += -fsanitize=thread -fno-omit-frame-pointer
endif

# ───── DPDK toggle ─────────────────────────────────────────────────
#
# ODU_USE_DPDK=1 selects DPDK and fails if libdpdk is unavailable.
# ODU_USE_DPDK=0 selects the heap backend. The build never infers or changes
# backend based on host package discovery.
ODU_USE_DPDK ?=

ifeq ($(filter $(ODU_USE_DPDK),0 1),)
  $(error ODU_USE_DPDK must be explicitly set to 0 (heap) or 1 (DPDK))
endif

# Static-table engineering capacities are build inputs. Runtime cell.max_ues
# is validated against ODU_BUILD_MAX_UES and is never silently clamped.
ODU_BUILD_MAX_UES ?=
ODU_BUILD_RA_CHURN ?=
ODU_BUILD_HARQ_DEPTH ?=
ODU_BUILD_RLC_INFLIGHT_PER_DRB ?=
ODU_BUILD_PDCP_REORDER_PER_DRB ?=
ODU_BUILD_SCHED_RING_DEPTH ?=
ODU_BUILD_NFAPI_RING_DEPTH ?=
ODU_BUILD_MEMPOOL_MARGIN_PCT ?=
ODU_BUILD_MBUF_HEADROOM ?=
ODU_BUILD_MBUF_DATAROOM ?=
ODU_BUILD_MBUF_CACHE_SIZE ?=
ODU_BUILD_UE_CFG_BYTES ?=
ODU_BUILD_RING_SLOT_BYTES ?=
ODU_BUILD_RLC_UM_SLOTS ?=
ODU_BUILD_RLC_AM_RX_SLOTS ?=
ODU_BUILD_RLC_AM_TX_SLOTS ?=
ODU_BUILD_SCHED_PDU_BYTES ?=
ODU_BUILD_EVENT_RRC_PDU_BYTES ?=
ODU_BUILD_HARQ_TB_BYTES ?=
ODU_BUILD_RLC_SDU_BYTES ?=
ODU_BUILD_GTP_PACKET_BYTES ?=
ODU_BUILD_GTP_KEEPALIVE_PEERS ?=
ODU_BUILD_TEID_ENTRIES ?=
ODU_BUILD_NFAPI_PDUS ?=
ODU_BUILD_NFAPI_BODY_BYTES ?=
ODU_BUILD_NFAPI_RACH_PREAMBLES ?=
ODU_BUILD_MAC_SI_PAYLOAD_BYTES ?=
ODU_BUILD_PRB_GRID_SLICES ?=
# The plan's slot ring (slot objects): slot_advance + the longest booking
# reach, plus 2^mu K_offset,cell on a non-terrestrial cell. Optional.
ODU_BUILD_PLAN_RING ?= 64
ifeq ($(shell echo '$(ODU_BUILD_MAX_UES)' | grep -Eq '^[1-9][0-9]*$$' && echo ok),)
  $(error ODU_BUILD_MAX_UES must be an explicit positive integer)
endif
ifeq ($(shell echo '$(ODU_BUILD_RA_CHURN)' | grep -Eq '^[1-9][0-9]*$$' && echo ok),)
  $(error ODU_BUILD_RA_CHURN must be an explicit positive integer)
endif
ODU_REQUIRED_CAPACITIES := ODU_BUILD_HARQ_DEPTH ODU_BUILD_RLC_INFLIGHT_PER_DRB \
  ODU_BUILD_PDCP_REORDER_PER_DRB ODU_BUILD_SCHED_RING_DEPTH ODU_BUILD_NFAPI_RING_DEPTH \
  ODU_BUILD_MBUF_HEADROOM ODU_BUILD_MBUF_DATAROOM \
  ODU_BUILD_MBUF_CACHE_SIZE
ODU_REQUIRED_CAPACITIES += ODU_BUILD_UE_CFG_BYTES ODU_BUILD_RING_SLOT_BYTES \
  ODU_BUILD_RLC_UM_SLOTS ODU_BUILD_RLC_AM_RX_SLOTS ODU_BUILD_RLC_AM_TX_SLOTS \
  ODU_BUILD_SCHED_PDU_BYTES ODU_BUILD_EVENT_RRC_PDU_BYTES ODU_BUILD_HARQ_TB_BYTES \
  ODU_BUILD_RLC_SDU_BYTES ODU_BUILD_GTP_PACKET_BYTES ODU_BUILD_GTP_KEEPALIVE_PEERS \
  ODU_BUILD_TEID_ENTRIES ODU_BUILD_NFAPI_PDUS ODU_BUILD_NFAPI_BODY_BYTES \
  ODU_BUILD_NFAPI_RACH_PREAMBLES ODU_BUILD_MAC_SI_PAYLOAD_BYTES ODU_BUILD_PRB_GRID_SLICES
$(foreach v,$(ODU_REQUIRED_CAPACITIES),$(if $(shell echo '$($(v))' | grep -Eq '^[1-9][0-9]*$$' && echo ok),,$(error $(v) must be an explicit positive integer)))
ifeq ($(shell echo '$(ODU_BUILD_MEMPOOL_MARGIN_PCT)' | grep -Eq '^[0-9]+$$' && echo ok),)
  $(error ODU_BUILD_MEMPOOL_MARGIN_PCT must be an explicit non-negative integer)
endif
CFLAGS += -DGNB_MAX_UES=$(ODU_BUILD_MAX_UES)u -DGNB_RA_CHURN=$(ODU_BUILD_RA_CHURN)u \
  -DGNB_HARQ_DEPTH=$(ODU_BUILD_HARQ_DEPTH)u \
  -DGNB_RLC_INFLIGHT_PER_DRB=$(ODU_BUILD_RLC_INFLIGHT_PER_DRB)u \
  -DGNB_PDCP_REORDER_PER_DRB=$(ODU_BUILD_PDCP_REORDER_PER_DRB)u \
  -DGNB_SCHED_RING_DEPTH=$(ODU_BUILD_SCHED_RING_DEPTH)u \
  -DGNB_NFAPI_RING_DEPTH=$(ODU_BUILD_NFAPI_RING_DEPTH)u \
  -DGNB_MEMPOOL_MARGIN_PCT=$(ODU_BUILD_MEMPOOL_MARGIN_PCT)u \
  -DGNB_MBUF_HEADROOM=$(ODU_BUILD_MBUF_HEADROOM)u \
  -DGNB_MBUF_DATAROOM=$(ODU_BUILD_MBUF_DATAROOM)u \
  -DGNB_MBUF_CACHE_SIZE=$(ODU_BUILD_MBUF_CACHE_SIZE)u
CFLAGS += -DGNB_UE_CFG_CAPACITY_BYTES=$(ODU_BUILD_UE_CFG_BYTES)u \
  -DGNB_RING_SLOT_CAPACITY_BYTES=$(ODU_BUILD_RING_SLOT_BYTES)u \
  -DGNB_RLC_UM_SLOT_CAPACITY=$(ODU_BUILD_RLC_UM_SLOTS)u \
  -DGNB_RLC_AM_RX_SLOT_CAPACITY=$(ODU_BUILD_RLC_AM_RX_SLOTS)u \
  -DGNB_RLC_AM_TX_SLOT_CAPACITY=$(ODU_BUILD_RLC_AM_TX_SLOTS)u \
  -DGNB_SCHED_PDU_CAPACITY_BYTES=$(ODU_BUILD_SCHED_PDU_BYTES)u \
  -DGNB_EVENT_RRC_PDU_CAPACITY_BYTES=$(ODU_BUILD_EVENT_RRC_PDU_BYTES)u \
  -DGNB_HARQ_TB_CAPACITY_BYTES=$(ODU_BUILD_HARQ_TB_BYTES)u \
  -DGNB_RLC_SDU_CAPACITY_BYTES=$(ODU_BUILD_RLC_SDU_BYTES)u \
  -DGNB_GTP_PACKET_CAPACITY_BYTES=$(ODU_BUILD_GTP_PACKET_BYTES)u \
  -DGNB_GTP_KEEPALIVE_PEER_CAPACITY=$(ODU_BUILD_GTP_KEEPALIVE_PEERS)u \
  -DGNB_TEID_TABLE_CAPACITY=$(ODU_BUILD_TEID_ENTRIES)u \
  -DGNB_NFAPI_PDU_CAPACITY=$(ODU_BUILD_NFAPI_PDUS)u \
  -DGNB_NFAPI_BODY_CAPACITY_BYTES=$(ODU_BUILD_NFAPI_BODY_BYTES)u \
  -DGNB_NFAPI_RACH_PREAMBLE_CAPACITY=$(ODU_BUILD_NFAPI_RACH_PREAMBLES)u \
  -DGNB_MAC_SI_PAYLOAD_CAPACITY_BYTES=$(ODU_BUILD_MAC_SI_PAYLOAD_BYTES)u \
  -DGNB_PRB_GRID_SLICE_CAPACITY=$(ODU_BUILD_PRB_GRID_SLICES)u \
  -DGNB_PLAN_RING=$(ODU_BUILD_PLAN_RING)u

# Vendored DPDK from the sibling HA core. Override DPDK_PKGCONFIG to point
# at a different libdpdk.pc location (e.g. a system/apt DPDK).
CORE_DPDK      ?= $(abspath $(ROOT)/../third_party/dpdk-25.11/build)
DPDK_PKGCONFIG ?= $(CORE_DPDK)/meson-uninstalled:$(CORE_DPDK)/meson-private
# Prepend to PKG_CONFIG_PATH inline for the shell calls below (a plain
# `export` does not reliably reach $(shell) during parse) and export it so
# recipe-stage pkg-config calls resolve too.
PKGCFG := PKG_CONFIG_PATH="$(DPDK_PKGCONFIG):$$PKG_CONFIG_PATH"
export PKG_CONFIG_PATH := $(DPDK_PKGCONFIG):$(PKG_CONFIG_PATH)

DPDK_CFLAGS := $(shell $(PKGCFG) pkg-config --cflags libdpdk 2>/dev/null)
DPDK_LIBS   := $(shell $(PKGCFG) pkg-config --libs   libdpdk 2>/dev/null)

ifeq ($(ODU_USE_DPDK),1)
  ifeq ($(strip $(DPDK_CFLAGS)),)
    $(error ODU_USE_DPDK=1 but libdpdk not discoverable via pkg-config \
      (built the core DPDK? see mmt-studio-5g6g-private/core/run.sh ensure_install_dpdk))
  endif
  # DPDK headers need GNU extensions: -std=gnu11 (overrides the base
  # -std=c11, which sets __STRICT_ANSI__ and hides cpu_set_t etc. even
  # under _GNU_SOURCE) + _GNU_SOURCE (ssize_t/strnlen), and they use GNU
  # constructs that ISO -Wpedantic rejects.
  CFLAGS += -std=gnu11 -DGNB_USE_DPDK -D_GNU_SOURCE -Wno-pedantic $(DPDK_CFLAGS)
endif

# Force a clean rebuild when the DPDK mode flips. make doesn't track CFLAGS
# changes, so stale DPDK .o (with rte_* refs) would mislink into a heap
# build — and vice versa. Stamp the effective mode and wipe build/ on change.
DPDK_SIG      := $(if $(findstring GNB_USE_DPDK,$(CFLAGS)),dpdk,heap)
DPDK_SIG_FILE := $(BUILD)/.dpdk-sig
$(shell [ "$$(cat $(DPDK_SIG_FILE) 2>/dev/null)" = "$(DPDK_SIG)" ] || rm -rf $(BUILD))
$(shell mkdir -p $(BUILD) && printf '%s' "$(DPDK_SIG)" > $(DPDK_SIG_FILE))

# ───── Per-layer source lists ──────────────────────────────────────

SRCS_COMMON := $(wildcard $(C_ROOT)/src/common/*.c)
SRCS_RLC    := $(wildcard $(C_ROOT)/src/rlc/*.c)
SRCS_MAC    := $(wildcard $(C_ROOT)/src/mac/*.c)
SRCS_GTP    := $(wildcard $(C_ROOT)/src/gtp/*.c)
SRCS_SCHED  := $(wildcard $(C_ROOT)/src/sched/*.c)
SRCS_NFAPI  := $(wildcard $(C_ROOT)/src/nfapi/*.c)
SRCS_UP     := $(wildcard $(C_ROOT)/src/up/*.c)
SRCS_PLAN   := $(wildcard $(C_ROOT)/src/plan/*.c)

ALL_SRCS := $(SRCS_COMMON) $(SRCS_RLC) $(SRCS_MAC) $(SRCS_GTP) \
            $(SRCS_SCHED) $(SRCS_NFAPI) $(SRCS_UP) $(SRCS_PLAN)

obj-of   = $(patsubst $(C_ROOT)/%.c,$(BUILD)/%.o,$(1))

OBJS_COMMON := $(call obj-of,$(SRCS_COMMON))
OBJS_RLC    := $(call obj-of,$(SRCS_RLC))
OBJS_MAC    := $(call obj-of,$(SRCS_MAC))
OBJS_GTP    := $(call obj-of,$(SRCS_GTP))
OBJS_SCHED  := $(call obj-of,$(SRCS_SCHED))
OBJS_NFAPI  := $(call obj-of,$(SRCS_NFAPI))
OBJS_UP     := $(call obj-of,$(SRCS_UP))
OBJS_PLAN   := $(call obj-of,$(SRCS_PLAN))
ALL_OBJS    := $(OBJS_COMMON) $(OBJS_RLC) $(OBJS_MAC) $(OBJS_GTP) \
               $(OBJS_SCHED) $(OBJS_NFAPI) $(OBJS_UP) $(OBJS_PLAN)

LIB_COMMON := $(BUILD)/libcommon.a
LIB_RLC    := $(BUILD)/librlc.a
LIB_MAC    := $(BUILD)/libmac.a
LIB_GTP    := $(BUILD)/libgtp.a
LIB_SCHED  := $(BUILD)/libsched.a
LIB_NFAPI  := $(BUILD)/libnfapi.a
LIB_UP     := $(BUILD)/libup.a
LIB_PLAN   := $(BUILD)/libplan.a
ALL_LIBS   := $(LIB_COMMON) $(LIB_RLC) $(LIB_MAC) $(LIB_GTP) \
              $(LIB_SCHED) $(LIB_NFAPI) $(LIB_UP) $(LIB_PLAN)

LIB_UNION := $(BUILD)/liboduup.a

.PHONY: all clean layers
all: $(LIB_UNION)
layers: $(ALL_LIBS)

$(LIB_COMMON): $(OBJS_COMMON)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_RLC): $(OBJS_RLC)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_MAC): $(OBJS_MAC)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_GTP): $(OBJS_GTP)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_SCHED): $(OBJS_SCHED)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_NFAPI): $(OBJS_NFAPI)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_UP): $(OBJS_UP)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

$(LIB_PLAN): $(OBJS_PLAN)
	@mkdir -p $(dir $@)
	$(AR) rcs $@ $^

# The union archive is BUILT FROM the objects, so it must DEPEND on the
# objects: depending only on the layer libs let a stale/partial union
# survive rebuilds (mtime skew between the two chains), producing
# undefined-reference link failures against symbols whose .o existed.
$(LIB_UNION): $(ALL_LIBS) $(ALL_OBJS)
	@mkdir -p $(dir $@)
	rm -f $@
	$(AR) rcs $@ $(ALL_OBJS)

# The compiler flags of the build directory, rewritten only when they change:
# every object depends on it, so a capacity input (ODU_BUILD_*, a -D) that
# changes rebuilds them all. Without it an object compiled with the old
# GNB_HARQ_TB_CAPACITY_BYTES links beside one compiled with the new, and the
# two disagree on the layout of the structures they share.
FLAGS_STAMP := $(BUILD)/.cflags
$(FLAGS_STAMP): FORCE
	@mkdir -p $(BUILD)
	@echo '$(CFLAGS)' | cmp -s - $@ || echo '$(CFLAGS)' > $@
.PHONY: FORCE
FORCE:

$(BUILD)/%.o: $(C_ROOT)/%.c $(FLAGS_STAMP)
	@mkdir -p $(dir $@)
	$(CC) $(CFLAGS) -c $< -o $@

-include $(ALL_OBJS:.o=.d)

# ───── C unit tests ────────────────────────────────────────────────
#
# Byte-vector test binaries under c/test/<layer>/. Each links the
# union archive; `make test-c` builds and runs them all.

TEST_SRCS := $(wildcard $(C_ROOT)/test/*/*.c)
TEST_BINS := $(patsubst $(C_ROOT)/test/%.c,$(BUILD)/test/%,$(TEST_SRCS))

$(BUILD)/test/%: $(C_ROOT)/test/%.c $(LIB_UNION)
	@mkdir -p $(dir $@)
	$(CC) $(CFLAGS) $< $(LIB_UNION) -o $@ $(DPDK_LIBS) -lpthread -lm

# ───── The scheduler's test ABI ───────────────────────────────────
#
# odu/c/sut/plan_sut.c is a flat C ABI around the `plan` library: a tester
# in any language plays the configuration source, L1, the UE's MAC and the
# CU around the scheduler through it. It is built here so that it sees
# exactly the capacities and flags the library was built with; the testers
# are their own components (components/mmt-studio-sched-tester) and bind to
# the library and the generated header, never to the scheduler's sources.
SUT_DIR := $(C_ROOT)/sut
SUT_LIB := $(BUILD)/libplan_sut.so
SUT_HDR := $(BUILD)/sut/plan_sut.h

$(BUILD)/sut/sut_fields.gen.h: $(SUT_DIR)/gen_fields.py $(C_ROOT)/include/gnb_cell.h         $(C_ROOT)/include/sched/gnb_radio_cfg.h $(C_ROOT)/include/sched/gnb_ue_sched.h
	@mkdir -p $(dir $@)
	python3 $< $(C_ROOT) $@

$(SUT_HDR): $(SUT_DIR)/gen_abi.py $(SUT_DIR)/plan_sut.c
	@mkdir -p $(dir $@)
	python3 $< $(SUT_DIR)/plan_sut.c $@

# What the test library may contain: the scheduler (src/plan, src/sched),
# the common utilities, the P7 message encoding it emits through
# (up/oai_sched*.c and the nfapi encoders) and the cell validation. Nothing
# else of the O-DU: the RLC entities and the MAC reach the scheduler
# through its seams (plan.h plan_rlc_api, plan_mac_api) and the tester
# supplies them.
# The archive gives the linker only these objects and --no-undefined
# turns any other dependency into a link error.
# From mac/, only the specification tables the scheduler computes with
# (TS 38.214 TBS, TS 38.211 Table 6.3.3.2-3, TS 38.213 Table 13-x): no MAC
# entity function; the MAC reaches the scheduler through plan_mac_api.
SUT_SCOPE_OBJS := $(OBJS_PLAN) $(OBJS_SCHED) $(OBJS_COMMON) $(OBJS_NFAPI)                   $(BUILD)/src/mac/mac_tbs.o $(BUILD)/src/mac/mac_mcs_tables.o $(BUILD)/src/mac/mac_prach_table.o $(BUILD)/src/mac/mac_coreset0_table.o                   $(call obj-of,$(wildcard $(C_ROOT)/src/up/oai_sched*.c)) $(BUILD)/src/up/gnb_cell.o
SUT_SCOPE := $(BUILD)/libsut_scope.a

$(SUT_SCOPE): $(SUT_SCOPE_OBJS)
	@mkdir -p $(dir $@)
	rm -f $@ && $(AR) rcs $@ $^

$(SUT_LIB): $(SUT_DIR)/plan_sut.c $(FLAGS_STAMP) $(BUILD)/sut/sut_fields.gen.h $(SUT_HDR) $(SUT_SCOPE) $(C_ROOT)/test/cell_fixture.h
	$(CC) $(CFLAGS) -fvisibility=hidden -shared -I$(BUILD)/sut -I$(C_ROOT)/test $< $(SUT_SCOPE) -o $@ -Wl,--no-undefined -lpthread -lm

.PHONY: sut-lib
sut-lib: $(SUT_LIB) $(SUT_HDR)

# ───── Benchmarks ─────────────────────────────────────────────────
#
# c/bench/<name>.c: measurements, not tests (`make bench` builds them; they
# run with their own arguments). bench_connected times the plan's pass per
# slot with N connected UEs on the C RLC and MAC bindings.

BENCH_SRCS := $(wildcard $(C_ROOT)/bench/*.c)
BENCH_BINS := $(patsubst $(C_ROOT)/bench/%.c,$(BUILD)/bench/%,$(BENCH_SRCS))

$(BUILD)/bench/%: $(C_ROOT)/bench/%.c $(LIB_UNION) $(C_ROOT)/test/cell_fixture.h
	@mkdir -p $(dir $@)
	$(CC) $(CFLAGS) -I$(C_ROOT)/test $< $(LIB_UNION) -o $@ $(DPDK_LIBS) -lpthread -lm

.PHONY: bench
bench: $(BENCH_BINS)

.PHONY: test-c
test-c: $(TEST_BINS)
	@set -e; for t in $(TEST_BINS); do echo "── $$(basename $$t)"; $$t; done

clean:
	rm -rf $(BUILD)
