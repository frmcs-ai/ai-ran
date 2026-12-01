# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Top-level Makefile for mmt-studio-gnb. Targets:
#
#   Build:
#     c-lib              build odu/c/build/liboduup.a (plain gcc, no DPDK by default).
#     ocu-c-lib          build ocu/c/build/libocuup.a (PDCP/SDAP/GTP for CU-UP).
#     odu                cgo-link liboduup.a into ./bin/odu.
#     ocu / ocu-cp / ocu-up
#                        ocu-up cgo-links libocuup.a; ocu-cp is pure Go.
#     test-go / test     go test across the workspace.
#     clean              nuke build artifacts.
#
#   Codecs (ASN.1):
#     asn1go             build the asn1go binary.
#     extract-f1ap       extract F1AP .asn from TS 38.473 PDF (TS lives in
#                        gnb-c's specs/3gpp/; override with F1AP_PDF=<path>).
#     extract-e2ap       extract E2AP .asn from specs/oran/ (drop the
#                        O-RAN WG3 E2AP PDF there or set E2AP_PDF=<path>).
#     extract-e2sm-{kpm,rc,ni,ccc}
#                        extract the corresponding E2 Service Model .asn.
#     extract-asn1       run all extractors (skips any whose PDF is missing).
#     gen-f1ap / gen-e2ap / gen-e2sm-{kpm,rc,ni,ccc}
#                        regen codecs/gen/<proto>/ from codecs/api/asn1/<proto>/.
#     gen-codecs         run all generators that have schemas present.
#     clean-codecs       wipe generated codecs/gen/<proto>/ outputs.
#
# The ODU memory backend is selected explicitly with ODU_USE_DPDK=0 or 1.

C_BUILD     := $(CURDIR)/c/build
ASN1GO      := $(CURDIR)/codecs/tools/asn1go/asn1go
ASN1_SCRIPTS := $(CURDIR)/codecs/tools/asn1go/scripts
CCC_SCRIPTS := $(CURDIR)/codecs/tools/cccgen/scripts
CCC_OAPI_CFG := $(CURDIR)/codecs/tools/cccgen/oapi-codegen.yaml
CCC_OPENAPI := $(CURDIR)/codecs/api/openapi/e2sm-ccc/E2SM-CCC.openapi.json
YANG_SCRIPTS := $(CURDIR)/codecs/tools/yanggen/scripts
API_YANG    := $(CURDIR)/codecs/api/yang
API_ASN1     := $(CURDIR)/codecs/api/asn1
GEN          := $(CURDIR)/codecs/gen
MODBASE      := github.com/mmt/mmt-studio-gnb/codecs/gen

# ── DPDK (L2 data path) ────────────────────────────────────────────
# ODU_USE_DPDK=1 selects DPDK and ODU_USE_DPDK=0 selects the heap backend.
# No backend is inferred from host packages. Both the C archive and cgo link
# honor the same explicit build input.
ODU_USE_DPDK   ?=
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
ODU_CAPACITY_ARGS := ODU_BUILD_MAX_UES=$(ODU_BUILD_MAX_UES) ODU_BUILD_RA_CHURN=$(ODU_BUILD_RA_CHURN) \
 ODU_BUILD_HARQ_DEPTH=$(ODU_BUILD_HARQ_DEPTH) ODU_BUILD_RLC_INFLIGHT_PER_DRB=$(ODU_BUILD_RLC_INFLIGHT_PER_DRB) \
 ODU_BUILD_PDCP_REORDER_PER_DRB=$(ODU_BUILD_PDCP_REORDER_PER_DRB) ODU_BUILD_SCHED_RING_DEPTH=$(ODU_BUILD_SCHED_RING_DEPTH) \
 ODU_BUILD_NFAPI_RING_DEPTH=$(ODU_BUILD_NFAPI_RING_DEPTH) ODU_BUILD_MEMPOOL_MARGIN_PCT=$(ODU_BUILD_MEMPOOL_MARGIN_PCT) \
 ODU_BUILD_MBUF_HEADROOM=$(ODU_BUILD_MBUF_HEADROOM) ODU_BUILD_MBUF_DATAROOM=$(ODU_BUILD_MBUF_DATAROOM) \
 ODU_BUILD_MBUF_CACHE_SIZE=$(ODU_BUILD_MBUF_CACHE_SIZE)
ODU_CAPACITY_ARGS += ODU_BUILD_UE_CFG_BYTES=$(ODU_BUILD_UE_CFG_BYTES) ODU_BUILD_RING_SLOT_BYTES=$(ODU_BUILD_RING_SLOT_BYTES) \
 ODU_BUILD_RLC_UM_SLOTS=$(ODU_BUILD_RLC_UM_SLOTS) ODU_BUILD_RLC_AM_RX_SLOTS=$(ODU_BUILD_RLC_AM_RX_SLOTS) \
 ODU_BUILD_RLC_AM_TX_SLOTS=$(ODU_BUILD_RLC_AM_TX_SLOTS) ODU_BUILD_SCHED_PDU_BYTES=$(ODU_BUILD_SCHED_PDU_BYTES) \
 ODU_BUILD_EVENT_RRC_PDU_BYTES=$(ODU_BUILD_EVENT_RRC_PDU_BYTES) ODU_BUILD_HARQ_TB_BYTES=$(ODU_BUILD_HARQ_TB_BYTES) \
 ODU_BUILD_RLC_SDU_BYTES=$(ODU_BUILD_RLC_SDU_BYTES) ODU_BUILD_GTP_PACKET_BYTES=$(ODU_BUILD_GTP_PACKET_BYTES) \
 ODU_BUILD_GTP_KEEPALIVE_PEERS=$(ODU_BUILD_GTP_KEEPALIVE_PEERS) ODU_BUILD_TEID_ENTRIES=$(ODU_BUILD_TEID_ENTRIES) \
 ODU_BUILD_NFAPI_PDUS=$(ODU_BUILD_NFAPI_PDUS) ODU_BUILD_NFAPI_BODY_BYTES=$(ODU_BUILD_NFAPI_BODY_BYTES) \
 ODU_BUILD_NFAPI_RACH_PREAMBLES=$(ODU_BUILD_NFAPI_RACH_PREAMBLES) \
 ODU_BUILD_MAC_SI_PAYLOAD_BYTES=$(ODU_BUILD_MAC_SI_PAYLOAD_BYTES) ODU_BUILD_PRB_GRID_SLICES=$(ODU_BUILD_PRB_GRID_SLICES)
# The same capacities as C preprocessor defines for the cgo packages that
# include the O-DU headers (odu/internal/bridge includes
# common/gnb_mempool_sizing.h, which #errors unless every engineering
# capacity is supplied by the build system). `go build` does not read the
# odu/c Makefile, so the defines have to reach it through CGO_CFLAGS.
ODU_CAPACITY_CFLAGS := -DGNB_MAX_UES=$(ODU_BUILD_MAX_UES)u -DGNB_RA_CHURN=$(ODU_BUILD_RA_CHURN)u \
 -DGNB_HARQ_DEPTH=$(ODU_BUILD_HARQ_DEPTH)u -DGNB_RLC_INFLIGHT_PER_DRB=$(ODU_BUILD_RLC_INFLIGHT_PER_DRB)u \
 -DGNB_PDCP_REORDER_PER_DRB=$(ODU_BUILD_PDCP_REORDER_PER_DRB)u -DGNB_SCHED_RING_DEPTH=$(ODU_BUILD_SCHED_RING_DEPTH)u \
 -DGNB_NFAPI_RING_DEPTH=$(ODU_BUILD_NFAPI_RING_DEPTH)u -DGNB_MEMPOOL_MARGIN_PCT=$(ODU_BUILD_MEMPOOL_MARGIN_PCT)u \
 -DGNB_MBUF_HEADROOM=$(ODU_BUILD_MBUF_HEADROOM)u -DGNB_MBUF_DATAROOM=$(ODU_BUILD_MBUF_DATAROOM)u \
 -DGNB_MBUF_CACHE_SIZE=$(ODU_BUILD_MBUF_CACHE_SIZE)u \
 -DGNB_UE_CFG_CAPACITY_BYTES=$(ODU_BUILD_UE_CFG_BYTES)u -DGNB_RING_SLOT_CAPACITY_BYTES=$(ODU_BUILD_RING_SLOT_BYTES)u \
 -DGNB_RLC_UM_SLOT_CAPACITY=$(ODU_BUILD_RLC_UM_SLOTS)u -DGNB_RLC_AM_RX_SLOT_CAPACITY=$(ODU_BUILD_RLC_AM_RX_SLOTS)u \
 -DGNB_RLC_AM_TX_SLOT_CAPACITY=$(ODU_BUILD_RLC_AM_TX_SLOTS)u -DGNB_SCHED_PDU_CAPACITY_BYTES=$(ODU_BUILD_SCHED_PDU_BYTES)u \
 -DGNB_EVENT_RRC_PDU_CAPACITY_BYTES=$(ODU_BUILD_EVENT_RRC_PDU_BYTES)u -DGNB_HARQ_TB_CAPACITY_BYTES=$(ODU_BUILD_HARQ_TB_BYTES)u \
 -DGNB_RLC_SDU_CAPACITY_BYTES=$(ODU_BUILD_RLC_SDU_BYTES)u -DGNB_GTP_PACKET_CAPACITY_BYTES=$(ODU_BUILD_GTP_PACKET_BYTES)u \
 -DGNB_GTP_KEEPALIVE_PEER_CAPACITY=$(ODU_BUILD_GTP_KEEPALIVE_PEERS)u -DGNB_TEID_TABLE_CAPACITY=$(ODU_BUILD_TEID_ENTRIES)u \
 -DGNB_NFAPI_PDU_CAPACITY=$(ODU_BUILD_NFAPI_PDUS)u -DGNB_NFAPI_BODY_CAPACITY_BYTES=$(ODU_BUILD_NFAPI_BODY_BYTES)u \
 -DGNB_NFAPI_RACH_PREAMBLE_CAPACITY=$(ODU_BUILD_NFAPI_RACH_PREAMBLES)u \
 -DGNB_MAC_SI_PAYLOAD_CAPACITY_BYTES=$(ODU_BUILD_MAC_SI_PAYLOAD_BYTES)u -DGNB_PRB_GRID_SLICE_CAPACITY=$(ODU_BUILD_PRB_GRID_SLICES)u
CORE_DPDK      ?= $(abspath $(CURDIR)/third_party/dpdk-25.11/build)
DPDK_PKGCONFIG ?= $(CORE_DPDK)/meson-uninstalled:$(CORE_DPDK)/meson-private
DPDK_LDLIBS    := $(shell PKG_CONFIG_PATH="$(DPDK_PKGCONFIG):$$PKG_CONFIG_PATH" pkg-config --libs libdpdk 2>/dev/null)

# ── cgo static-archive staleness guard ─────────────────────────────
# go build hashes Go sources and the cgo env, but NOT the contents of
# the static archives cgo links (liboduup.a / libocuup.a): a rebuilt
# archive with unchanged Go sources is a silent cache hit and the
# binary keeps the stale archive. Feed a hash of the archive into
# CGO_LDFLAGS as a no-op linker defsym — the env var is part of go's
# cache key, so a changed archive forces a relink while an unchanged
# one still cache-hits. Recipes expand at rule-execution time (after
# the c-lib prerequisite rebuilt the archive), so the hash is current.
ODUUP_STAMP = -Wl,--defsym=__mmt_oduup_$(shell sha256sum $(CURDIR)/odu/c/build/liboduup.a 2>/dev/null | cut -c1-16)=0
OCUUP_STAMP = -Wl,--defsym=__mmt_ocuup_$(shell sha256sum $(CURDIR)/ocu/c/build/libocuup.a 2>/dev/null | cut -c1-16)=0

PYTHON ?= python3
# oapi-codegen v2 — falls back to ~/go/bin if not on PATH.
OAPI_CODEGEN ?= $(shell command -v oapi-codegen 2>/dev/null || echo $$HOME/go/bin/oapi-codegen)
# ygot generator (YANG -> Go) — falls back to ~/go/bin if not on PATH.
YGOT_GEN ?= $(shell command -v generator 2>/dev/null || echo $$HOME/go/bin/generator)
# Colon-separated ygot search path: every codecs/api/yang/* subdir at
# the time of make invocation. Add new bundle dirs and they'll auto-
# join the search path on the next run.
YANG_PATH = $(shell find $(API_YANG) -mindepth 1 -maxdepth 1 -type d \
            -printf '%p:' 2>/dev/null | sed 's/:$$//')

.PHONY: c-lib ocu-c-lib odu ocu ocu-cp ocu-up ric smo test test-go test-c clean gen-odu-vendor-yang odu-startup-audit gen-ocu-vendor-yang ocu-startup-audit \
        asn1go cleanup-asn1 convert-docx \
        extract-f1ap extract-e2ap extract-e2sm-common \
        extract-e2sm-kpm extract-e2sm-rc extract-e2sm-ni extract-e2sm-ccc extract-e2sm-llc \
        extract-asn1 extract-o1 gen-o1 gen-o1-namespaces \
        gen-f1ap gen-e2ap gen-e2sm-common gen-rrc \
        gen-e2sm-kpm gen-e2sm-rc gen-e2sm-ni gen-e2sm-ccc gen-e2sm-llc \
        gen-codecs clean-codecs gen-nfapi check-nfapi check-logging check-specs \n        docs-msc plantuml-jar

c-lib:
	$(MAKE) -C $(CURDIR)/odu/c ODU_USE_DPDK=$(ODU_USE_DPDK) \
	  $(ODU_CAPACITY_ARGS)

odu: c-lib
ifeq ($(ODU_USE_DPDK),0)
	CGO_CFLAGS="$(ODU_CAPACITY_CFLAGS)" CGO_LDFLAGS="$(ODUUP_STAMP)" go build -o bin/odu ./odu/cmd/odu
else
	CGO_CFLAGS="$(ODU_CAPACITY_CFLAGS)" \
	CGO_LDFLAGS="$(DPDK_LDLIBS) -Wl,-rpath,$(CORE_DPDK)/lib $(ODUUP_STAMP)" \
	  go build -o bin/odu ./odu/cmd/odu
endif

# O-CU binaries — both cgo-link libocuup.a (PDCP/SDAP/GTP processing),
# so both need the archive built first and the staleness stamp.
ocu-c-lib:
	$(MAKE) -C $(CURDIR)/ocu/c

ocu-cp: ocu-c-lib
	CGO_LDFLAGS="$(OCUUP_STAMP)" go build -o bin/ocu-cp ./ocu/cmd/ocu-cp

ocu-up: ocu-c-lib
	CGO_LDFLAGS="$(OCUUP_STAMP)" go build -o bin/ocu-up ./ocu/cmd/ocu-up

ocu: ocu-cp ocu-up

# Near-RT RIC binary.
ric:
	go build -o bin/ric ./ric/cmd/ric

# SMO binary. Pure Go; hosts Non-RT RIC, O1/O2/A1 clients, R1 server.
smo:
	go build -o bin/smo ./smo/cmd/smo

# Build/delivery tools only. Never call this target on a runtime NF host.
# Architecture is an explicit build input; NF/cgo and OAI builds remain separate.
.PHONY: installation-tools
installation-tools:
	@test "$(INSTALL_GOARCH)" = amd64 -o "$(INSTALL_GOARCH)" = arm64 || { echo 'set INSTALL_GOARCH=amd64 or arm64' >&2; exit 1; }
	@mkdir -p bin/installation/linux-$(INSTALL_GOARCH)
	@set -eu; for tool in gnb-host-installer gnb-host-lock o2-deployment-manager nf-deployment-packager gnb-release-coordinator gnb-release-packager gnb-capture-worker; do \
	  CGO_ENABLED=0 GOOS=linux GOARCH=$(INSTALL_GOARCH) go build -trimpath -buildvcs=true \
	    -o bin/installation/linux-$(INSTALL_GOARCH)/$$tool ./smo/cmd/$$tool; \
	done
	@cd bin/installation/linux-$(INSTALL_GOARCH) && sha256sum gnb-* > SHA256SUMS

test-go: c-lib ocu-c-lib
	CGO_CFLAGS="$(ODU_CAPACITY_CFLAGS)" CGO_LDFLAGS="$(ODUUP_STAMP) $(OCUUP_STAMP)" go test ./...

# C byte-vector / end-to-end tests: odu/c/test/ (MAC/RLC/sched/GTP) and
# ocu/c/test/ (GTP/SDAP/PDCP + CU-UP data-path).
test-c: c-lib
	$(MAKE) -C $(CURDIR)/odu/c test-c
	$(MAKE) -C $(CURDIR)/ocu/c test-c

test: test-go test-c

clean:
	$(MAKE) -C $(CURDIR)/odu/c clean
	$(MAKE) -C $(CURDIR)/ocu/c clean
	rm -rf bin

# ───── documentation MSCs (PlantUML) ──────────────────────────────
# docs/msc/*.puml are the only source of the sequence charts embedded in the
# docs; docs/images/<name>.png is rendered from them with a pinned PlantUML
# release (Java only — sequence diagrams need no Graphviz).
PLANTUML_VERSION := 1.2026.8
PLANTUML_SHA256  := 5e1ecfa8ecd32c90b03bbf3b1eb6f020943f98ab0fcf4032be31a0002ee2c462
PLANTUML_URL     := https://github.com/plantuml/plantuml/releases/download/v$(PLANTUML_VERSION)/plantuml-$(PLANTUML_VERSION).jar
PLANTUML_JAR     ?= $(HOME)/.cache/plantuml/plantuml-$(PLANTUML_VERSION).jar
MSC_SOURCES      := $(wildcard docs/msc/*.puml)

plantuml-jar:
	@if [ ! -s "$(PLANTUML_JAR)" ]; then 	  mkdir -p "$(dir $(PLANTUML_JAR))" && 	  curl -fsSL -o "$(PLANTUML_JAR).tmp" "$(PLANTUML_URL)" && 	  echo "$(PLANTUML_SHA256)  $(PLANTUML_JAR).tmp" | sha256sum -c - && 	  mv "$(PLANTUML_JAR).tmp" "$(PLANTUML_JAR)"; 	fi
	@echo "$(PLANTUML_SHA256)  $(PLANTUML_JAR)" | sha256sum -c -

docs-msc: plantuml-jar
	java -Djava.awt.headless=true -DPLANTUML_LIMIT_SIZE=8192 -jar "$(PLANTUML_JAR)" 	  -tpng -o ../images -charset UTF-8 -nometadata $(MSC_SOURCES)

# ───── codec toolchain ────────────────────────────────────────────

$(ASN1GO):
	cd codecs/tools/asn1go && go build -o asn1go ./cmd/asn1go

asn1go: $(ASN1GO)

# ───── ASN.1 extraction from spec PDFs ────────────────────────────
#
# Each extractor walks ASN1START / ASN1STOP blocks out of the PDF and
# writes one .asn per module. Re-run after a spec bump. Idempotent.

extract-f1ap:
	$(PYTHON) $(ASN1_SCRIPTS)/extract_f1ap_asn1.py

extract-e2ap:
	$(PYTHON) $(ASN1_SCRIPTS)/extract_e2ap_asn1.py

extract-e2sm-kpm:
	$(PYTHON) $(ASN1_SCRIPTS)/extract_e2sm_asn1.py --sm kpm

extract-e2sm-rc:
	$(PYTHON) $(ASN1_SCRIPTS)/extract_e2sm_asn1.py --sm rc

extract-e2sm-ni:
	$(PYTHON) $(ASN1_SCRIPTS)/extract_e2sm_asn1.py --sm ni

extract-e2sm-ccc:
	$(PYTHON) $(CCC_SCRIPTS)/extract_e2sm_ccc_openapi.py

extract-e2sm-llc:
	$(PYTHON) $(ASN1_SCRIPTS)/extract_e2sm_asn1.py --sm llc

extract-e2sm-common:
	$(PYTHON) $(ASN1_SCRIPTS)/extract_e2sm_common_asn1.py

# Convert any *.docx O-RAN specs to *.pdf via headless LibreOffice.
# Idempotent; skip when a fresher .pdf already exists.
convert-docx:
	$(ASN1_SCRIPTS)/convert_docx.sh

# Run every extractor; convert .docx first; failures (missing PDFs)
# are tolerated so a partial drop still extracts what's available.
extract-asn1: convert-docx
	-$(MAKE) extract-f1ap
	-$(MAKE) extract-e2ap
	-$(MAKE) extract-e2sm-common
	-$(MAKE) extract-e2sm-kpm
	-$(MAKE) extract-e2sm-rc
	-$(MAKE) extract-e2sm-ni
	-$(MAKE) extract-e2sm-ccc
	-$(MAKE) extract-e2sm-llc

# Cleanup PDF-extraction line-wrap artifacts (run on demand; the
# extractors invoke this same logic during extract too).
cleanup-asn1:
	$(PYTHON) $(ASN1_SCRIPTS)/cleanup_asn1.py $(API_ASN1)/*/*.asn

# ───── code generation (asn1go) ───────────────────────────────────
#
# Each gen-<proto> target wipes its codecs/gen/<proto>/ output dir
# and regenerates from codecs/api/asn1/<proto>/*.asn. Output is part
# of the main Go module (github.com/mmt/mmt-studio-gnb).

define GEN_RULE
gen-$(1): $(ASN1GO)
	@if ls $(API_ASN1)/$(1)/*.asn >/dev/null 2>&1; then \
	  echo "==> gen $(1)"; \
	  rm -f $(GEN)/$(1)/*.go; \
	  mkdir -p $(GEN)/$(1); \
	  $(ASN1GO) -o $(GEN)/$(1) -p $(2) $(API_ASN1)/$(1)/*.asn $(3); \
	else \
	  echo "==> skip $(1) (no schemas in $(API_ASN1)/$(1)/)"; \
	fi
endef

# arg1: dir name under api/asn1 and gen/; arg2: Go package name;
# arg3: extra .asn schemas to include in the same invocation (for
# cross-module imports). asn1go resolves cross-module references only
# within a single invocation, and emits all input modules into one Go
# package — so e2sm-common types end up duplicated in each consumer's
# package. Acceptable for now; the alternative is per-module Go
# imports in asn1go.
$(eval $(call GEN_RULE,f1ap,f1ap,))
$(eval $(call GEN_RULE,e2ap,e2ap,))
$(eval $(call GEN_RULE,ngap,ngap,))
$(eval $(call GEN_RULE,xnap,xnap,))
$(eval $(call GEN_RULE,e1ap,e1ap,))
$(eval $(call GEN_RULE,e2sm-common,e2sm_common,))
$(eval $(call GEN_RULE,e2sm-kpm,e2sm_kpm,$(API_ASN1)/e2sm-common/*.asn))
$(eval $(call GEN_RULE,e2sm-rc,e2sm_rc,$(API_ASN1)/e2sm-common/*.asn))
$(eval $(call GEN_RULE,e2sm-ni,e2sm_ni,))
$(eval $(call GEN_RULE,e2sm-llc,e2sm_llc,$(API_ASN1)/e2sm-common/*.asn))
$(eval $(call GEN_RULE,e3ap,e3ap,))
$(eval $(call GEN_RULE,e3sm-frmcs,e3sm_frmcs,))
$(eval $(call GEN_RULE,e3sm-aerial,e3sm_aerial,))

# RRC (TS 38.331) — needs UPER, not APER.
gen-rrc: $(ASN1GO)
	@if ls $(API_ASN1)/rrc/*.asn >/dev/null 2>&1; then \
	  echo "==> gen rrc (uper)"; \
	  rm -f $(GEN)/rrc/*.go; \
	  mkdir -p $(GEN)/rrc; \
	  $(ASN1GO) --encoding uper -o $(GEN)/rrc -p rrc $(API_ASN1)/rrc/*.asn; \
	else \
	  echo "==> skip rrc (no schemas in $(API_ASN1)/rrc/)"; \
	fi

# e2sm-ccc uses OpenAPI 3.0.1 (JSON-encoded payload), not ASN.1.
# Drive oapi-codegen against the extracted spec instead of asn1go.
gen-e2sm-ccc:
	@if [ -f $(CCC_OPENAPI) ]; then \
	  echo "==> gen e2sm-ccc (openapi)"; \
	  mkdir -p $(GEN)/e2sm-ccc; \
	  rm -f $(GEN)/e2sm-ccc/*.go; \
	  $(OAPI_CODEGEN) -config $(CCC_OAPI_CFG) $(CCC_OPENAPI); \
	else \
	  echo "==> skip e2sm-ccc (no schema at $(CCC_OPENAPI))"; \
	fi

# ───── O1 (YANG → Go via ygot) ────────────────────────────────────
#
# Inputs land under codecs/api/yang/<bundle>/. Two extractors feed
# this tree:
#   extract_yang_from_zip.sh   — flattens WG10 ZIP attachments.
#   extract_yang_from_pdf.py   — pulls <CODE BEGINS>/<CODE ENDS>
#                                blocks out of WG10 R005 PDFs.
#
# Generated code lives under codecs/gen/o1/, one .gen.go per bundle.
# See codecs/api/yang/NOTES.md for the dependency map and what's
# still missing (iana-hardware, _3gpp-common-yang-types, plus the
# WG4 device model set).

extract-o1:
	$(YANG_SCRIPTS)/extract_yang_from_zip.sh
	$(PYTHON) $(YANG_SCRIPTS)/extract_yang_from_pdf.py
	$(YANG_SCRIPTS)/apply_spec_fixes.sh

# Fetch the 3GPP 5G_APIs YAMLs the O1 OpenAPI bundles transitively
# reference. Output (codecs/api/openapi/3gpp/) is gitignored — re-run
# on a clean checkout. Override the branch with `REL=REL-20 make
# fetch-3gpp-apis`, defaults to REL-19.
fetch-3gpp-apis:
	$(YANG_SCRIPTS)/fetch_3gpp_apis.sh

# Fetch the YANG dependency closure (IETF base types, IANA hardware,
# 3GPP SA5 MnS modules) needed to compile the WG10 O1 NRM bundle.
# Output (codecs/api/yang/{ietf,iana,3gpp}/) is gitignored. Override
# 3GPP branch with `REL_3GPP=Rel-20 make fetch-yang-deps`, defaults
# to Rel-19.
fetch-yang-deps:
	$(YANG_SCRIPTS)/fetch_yang_deps.sh

# Per-bundle gen targets. Each one tries to compile its bundle
# against the union YANG_PATH; missing imports surface as a clear
# error rather than a silent half-build. Failures don't abort the
# parent target — the bundle stays unbuilt and the next run picks
# up automatically when deps arrive.
define YANG_GEN_RULE
gen-o1-$(1):
	@if ls $(API_YANG)/$(1)/*.yang >/dev/null 2>&1; then \
	  echo "==> gen o1/$(1)"; \
	  mkdir -p $(GEN)/o1/$(1); \
	  rm -f $(GEN)/o1/$(1)/*.go; \
	  $(YGOT_GEN) -path=$(YANG_PATH) \
	      -output_file=$(GEN)/o1/$(1)/o1_$(2).gen.go \
	      -package_name=o1_$(2) \
	      -generate_fakeroot -fakeroot_name=Device \
	      $(API_YANG)/$(1)/*.yang $(3) \
	    || echo "    [warn] gen-o1-$(1) failed — see codecs/api/yang/NOTES.md"; \
	else \
	  echo "==> skip o1/$(1) (no YANG in $(API_YANG)/$(1)/)"; \
	fi
endef

# arg1: bundle dir name; arg2: Go-package-safe suffix; arg3: extra
# YANG module paths to compile alongside the bundle (used for 3GPP
# augment modules that extend GNBDUFunction / NRCellDU but live in
# the shared codecs/api/yang/3gpp/ tree).
$(eval $(call YANG_GEN_RULE,o1-common,common,))
# Modules compiled into the O1 tree alongside the o1-data-models bundle:
# 3GPP augments that extend GNBDUFunction / NRCellDU but live in the
# shared codecs/api/yang/3gpp/ tree, and the MMT vendor augmentations.
O1_NRM_EXTRA_YANG := $(API_YANG)/3gpp/_3gpp-nr-nrm-bwp.yang $(API_YANG)/3gpp/_3gpp-nr-nrm-nrsectorcarrier.yang  $(API_YANG)/3gpp/_3gpp-nr-nrm-nrfrequency.yang $(API_YANG)/3gpp/_3gpp-nr-nrm-nrnetwork.yang  $(API_YANG)/3gpp/_3gpp-nr-nrm-nrcellrelation.yang  $(API_YANG)/vendor/vendor-mmt-odu-extension.yang $(API_YANG)/vendor/vendor-mmt-ocu-extension.yang
$(eval $(call YANG_GEN_RULE,o1-data-models,nrm,$(O1_NRM_EXTRA_YANG)))
$(eval $(call YANG_GEN_RULE,teiv-dm,teiv_dm,))

# O1 OpenAPI notification surface (REST/JSON, distinct from the YANG /
# NETCONF surface). The WG10 O1-Interface YAMLs $ref into a deep tree
# of 3GPP TSxxxxx YAMLs (vendored at codecs/api/openapi/3gpp/), so we
# first bundle each entry-point with prance (inlines every $ref into a
# self-contained file) before feeding oapi-codegen.
O1_OAPI_DIR := $(CURDIR)/codecs/api/openapi/o1-interface
O1_BUNDLE_DIR := $(CURDIR)/codecs/api/openapi/o1-interface/.bundled
BUNDLE_OAPI := $(YANG_SCRIPTS)/bundle_openapi.py
# O1_Notifications.yaml is the single entry point — it $refs into
# O1_RegistrationNotification.yaml itself, so bundling Notifications
# transitively pulls in Registration too. One bundle, one gen file.
gen-o1-openapi:
	@if [ -f $(O1_OAPI_DIR)/O1_Notifications.yaml ]; then \
	  echo "==> gen o1/openapi"; \
	  mkdir -p $(GEN)/o1/openapi $(O1_BUNDLE_DIR); \
	  rm -f $(GEN)/o1/openapi/*.go $(O1_BUNDLE_DIR)/*.yaml; \
	  bundled="$(O1_BUNDLE_DIR)/o1_notifications.yaml"; \
	  $(PYTHON) $(BUNDLE_OAPI) "$(O1_OAPI_DIR)/O1_Notifications.yaml" -o "$$bundled" \
	    && $(OAPI_CODEGEN) -package o1_openapi -generate types,skip-prune \
	         -o "$(GEN)/o1/openapi/o1_notifications.gen.go" "$$bundled" \
	    || echo "    [warn] o1 openapi gen failed"; \
	else \
	  echo "==> skip o1/openapi (no O1_Notifications.yaml in $(O1_OAPI_DIR)/)"; \
	fi

# Module <-> XML namespace tables of the modules compiled into the O1
# tree (the o1-data-models bundle, its extras and their imports), from
# the modules' own namespace statements (RFC 7950 clause 7.1.3). They
# are the only bridge between NETCONF XML namespaces and RFC 7951 names.
gen-o1-namespaces:
	@echo "==> gen o1/namespaces"
	@mkdir -p $(GEN)/o1/namespaces
	go run ./codecs/tools/yangns -path=$(YANG_PATH) -package o1ns 	    -output $(GEN)/o1/namespaces/o1_namespaces.gen.go 	    $(API_YANG)/o1-data-models/*.yang $(O1_NRM_EXTRA_YANG)

# The O-DU vendor augmentation module is derived from the O-DU
# configuration scope table (odu/internal/config/o1scope.go) and the
# section structs through internal/o1schema; the ygot bindings and
# namespace table follow from it.
gen-odu-vendor-yang:
	@echo "==> gen vendor-mmt-odu-extension.yang"
	go run ./odu/cmd/odu-o1-schema yang -config-src odu/internal/config \
	    -o $(API_YANG)/vendor/vendor-mmt-odu-extension.yang

# The O-DU startup audit table (docs/odu-startup-audit.md): every leaf of
# the pre-split startup document and where it is managed now.
odu-startup-audit:
	@echo "==> docs/odu-startup-audit.md"
	go run ./odu/cmd/odu-o1-schema audit -startup docs/odu-startup-pre-o1.yaml \
	    -o docs/odu-startup-audit.md

# The O-CU vendor augmentation module (both roles) is derived the same way
# from ocu/internal/config/o1scope.go.
gen-ocu-vendor-yang:
	@echo "==> gen vendor-mmt-ocu-extension.yang"
	go run ./ocu/cmd/ocu-o1-schema yang -config-src ocu/internal/config \
	    -o $(API_YANG)/vendor/vendor-mmt-ocu-extension.yang

# The O-CU startup audit tables: every leaf of the pre-split O-CU-CP and
# O-CU-UP startup documents and where it is managed now.
ocu-startup-audit:
	@echo "==> docs/ocu-cp-startup-audit.md docs/ocu-up-startup-audit.md"
	go run ./ocu/cmd/ocu-o1-schema audit -startup docs/ocu-cp-startup-pre-o1.yaml \
	    -o docs/ocu-cp-startup-audit.md
	go run ./ocu/cmd/ocu-o1-schema audit -startup docs/ocu-up-startup-pre-o1.yaml \
	    -o docs/ocu-up-startup-audit.md

gen-o1: gen-odu-vendor-yang gen-ocu-vendor-yang gen-o1-o1-common gen-o1-o1-data-models gen-o1-teiv-dm gen-o1-openapi gen-o1-namespaces

# ---- O2 (O-Cloud) codecs --------------------------------------------
# O2ims: O-RAN.WG6.TS.O2IMS-INTERFACE-R005-v12.00 has no published
# OpenAPI; the two YAMLs are authored from its clause 3 tables and are
# self-contained. O2dms: the ETSI NFV profile
# (O-RAN.WG6.TS.O2DMS-INTERFACE-ETSI-NFV-PROFILE-R005-v10.00) profiles
# ETSI GS NFV-SOL 003 vnflcm v2, whose OpenAPI sources are vendored
# under specs/etsi/openapi/ and bundled by codecs/tools/o2gen.
O2_OAPI_DIR   := $(CURDIR)/codecs/api/openapi/o2
O2_BUNDLE_DIR := $(O2_OAPI_DIR)/.bundled
SOL003_SRC    := $(CURDIR)/specs/etsi/openapi/SOL002-SOL003/src
BUNDLE_SOL003 := $(CURDIR)/codecs/tools/o2gen/bundle_sol003.py
gen-o2-ims:
	@echo "==> gen o2/ims"; \
	mkdir -p $(GEN)/o2/ims/inventory $(GEN)/o2/ims/monitoring; \
	rm -f $(GEN)/o2/ims/inventory/*.go $(GEN)/o2/ims/monitoring/*.go; \
	$(OAPI_CODEGEN) -package o2ims_inventory -generate types,skip-prune \
	  -o $(GEN)/o2/ims/inventory/inventory.gen.go $(O2_OAPI_DIR)/O2ims_InfrastructureInventory.yaml && \
	$(OAPI_CODEGEN) -package o2ims_monitoring -generate types,skip-prune \
	  -o $(GEN)/o2/ims/monitoring/monitoring.gen.go $(O2_OAPI_DIR)/O2ims_InfrastructureMonitoring.yaml
gen-o2-dms:
	@echo "==> gen o2/dms"; \
	mkdir -p $(GEN)/o2/dms/notification $(O2_BUNDLE_DIR); \
	rm -f $(GEN)/o2/dms/*.go $(GEN)/o2/dms/notification/*.go; \
	$(PYTHON) $(BUNDLE_SOL003) $(SOL003_SRC) \
	  SOL003/VNFLifecycleManagement/VNFLifecycleManagement.yaml \
	  -o $(O2_BUNDLE_DIR)/sol003_vnflcm.yaml && \
	$(OAPI_CODEGEN) -package o2dms_vnflcm -generate types,skip-prune \
	  -o $(GEN)/o2/dms/vnflcm.gen.go $(O2_BUNDLE_DIR)/sol003_vnflcm.yaml && \
	$(PYTHON) $(BUNDLE_SOL003) $(SOL003_SRC) \
	  SOL003/VNFLifecycleManagementNotification/VNFLifecycleManagementNotification.yaml \
	  -o $(O2_BUNDLE_DIR)/sol003_vnflcm_notification.yaml && \
	$(OAPI_CODEGEN) -package o2dms_vnflcm_notification -generate types,skip-prune \
	  -o $(GEN)/o2/dms/notification/notification.gen.go $(O2_BUNDLE_DIR)/sol003_vnflcm_notification.yaml
gen-o2: gen-o2-ims gen-o2-dms

# ───── A1 (O-RAN WG2) ─────────────────────────────────────────────
# The normative A1 OpenAPI documents are the YAML text of Annex A of
# O-RAN.WG2.TS.A1AP (no separate machine-readable publication) and the
# policy / EI type JSON schemas are the text of O-RAN.WG2.TS.A1TD; both
# are extracted from the PDFs under specs/oran/wg2 with every deviation
# reported. The ML model management document (A1AP A.4) is extracted
# for the record but is not a valid OpenAPI document as published, so no
# code is generated from it (codecs/api/openapi/a1/NOTES.md).
A1_SPEC_DIR := $(CURDIR)/specs/oran/wg2
A1_OAPI_DIR := $(CURDIR)/codecs/api/openapi/a1
A1_BUNDLE_DIR := $(A1_OAPI_DIR)/.bundled
A1_TOOLS := $(CURDIR)/codecs/tools/a1gen
extract-a1:
	$(PYTHON) $(A1_TOOLS)/extract_openapi_from_pdf.py $(A1_SPEC_DIR)/O-RAN.WG2.TS.A1AP-R005-v06.00.pdf -o $(A1_OAPI_DIR)
	$(PYTHON) $(A1_TOOLS)/extract_jsonschema_from_pdf.py $(A1_SPEC_DIR)/O-RAN.WG2.TS.A1TD-R005-v12.00.pdf -o $(CURDIR)/codecs/api/jsonschema/a1td
gen-a1:
	@echo "==> gen a1"; 	mkdir -p $(GEN)/a1/policy $(GEN)/a1/ei $(A1_BUNDLE_DIR); 	rm -f $(GEN)/a1/policy/*.go $(GEN)/a1/ei/*.go; 	$(PYTHON) $(A1_TOOLS)/prepare_for_codegen.py $(A1_OAPI_DIR)/A1-P.yaml -o $(A1_BUNDLE_DIR)/A1-P.yaml && 	$(OAPI_CODEGEN) -package a1policy -generate types,client,std-http,skip-prune 	  -o $(GEN)/a1/policy/policy.gen.go $(A1_BUNDLE_DIR)/A1-P.yaml && 	$(PYTHON) $(A1_TOOLS)/prepare_for_codegen.py $(A1_OAPI_DIR)/A1-EI.yaml -o $(A1_BUNDLE_DIR)/A1-EI.yaml && 	$(OAPI_CODEGEN) -package a1ei -generate types,client,std-http,skip-prune 	  -o $(GEN)/a1/ei/ei.gen.go $(A1_BUNDLE_DIR)/A1-EI.yaml

# ---- nFAPI / FAPI codecs -------------------------------------------
#
# RRC and the E2/F1 codecs are generated from published ASN.1. FAPI has
# no such source -- SCF 222.10 ships as prose and tables -- so our
# declarative definitions in codecs/tools/nfapigen/definitions/ play
# that role, and schema/fds.schema.json is what makes them checkable.
#
#   gen-nfapi     regenerate every nFAPI/FAPI codec from its definition
#   check-nfapi   fail if a definition is malformed, a field name is
#                 spelled two ways across files, or a generated file
#                 differs from what its definition produces
#
# check-nfapi is the guard for the standing rule that codecs are
# generated, never hand-written: it catches an edit to a generated file
# that would otherwise survive indefinitely.
# check-logging is a RATCHET, not a target to hit. The budget is the
# count as it stands; any change that adds a give-up path without
# saying why fails the build, and lowering the number is how the
# backlog gets paid down. It exists because a 32-UE run once had 25
# UEs fail with no warning of any kind, and finding out why took
# several full runs of adding one counter at a time.
# Every 3GPP citation in the MAC, scheduler and user-plane sources must
# resolve to a real clause heading in the specification text we hold.
# It is not a formatting check: it caught that TS 38.211 was absent from
# the verifier's own list, so all 35 physical-layer citations in that
# code had never been checked against anything while the tool reported
# success.
#
# Needs the PDFs fetched and extracted first:  make specs spectxt
.PHONY: check-specs
check-specs:
	python3 tools/spec-fetch/verify-citations.py $(SPECTXT)

SPECTXT ?= /tmp/spectxt

# Fetch the corpus named by tools/spec-fetch/pdf-manifest.txt.
.PHONY: specs
specs:
	bash tools/spec-fetch/fetch-pdfs.sh

# Extract BOTH renderings of every held PDF.
#
# A PDF has no single text rendering, and the two modes fail in
# opposite directions: -layout reads prose correctly but drifts the
# value column of a table against its name column (TS 38.321 Table
# 7.2-1 backoff, TS 38.331 9.2.1 SRB defaults, TS 38.213 Table 13-1
# CORESET#0), while -table reads those tables correctly and reflows
# some prose. Producing only one is how a value ends up
# "reconstructed" in a comment instead of quoted, and how
# gen-coreset0-table.py ends up refusing a table it could parse.
#
# quote-audit.py and verify-citations.py read every extraction they
# find for a specification and accept a match against any of them.
.PHONY: spectxt
spectxt:
	@mkdir -p $(SPECTXT)
	@for f in specs/3gpp/*/*.pdf; do \
	    b=$$(basename "$${f%.pdf}"); \
	    pdftotext -layout "$$f" "$(SPECTXT)/$$b.txt"; \
	    pdftotext -table  "$$f" "$(SPECTXT)/$$b.table.txt"; \
	done
	@echo "extracted $$(ls $(SPECTXT)/*.txt | wc -l) renderings"

# check-specs proves a cited clause EXISTS. That is weaker than it looks:
# a resolving number says someone typed a valid clause, not that the code
# below does what the clause requires -- and it leaves the next reader to
# fetch a 2000-page document to find out. check-quotes requires the
# comment to carry the sentence it relies on, so the claim can be checked
# where the code is. The budget is zero: every citation carries its
# clause today, and a new one that does not is a build failure.
QUOTE_UNQUOTED_BUDGET := 0

.PHONY: check-quotes
check-quotes:
	python3 tools/spec-fetch/quote-audit.py $(SPECTXT) \
	        --max-unquoted=$(QUOTE_UNQUOTED_BUDGET)

# check-quotes asks whether a CITATION carries its clause. This asks the
# other direction, which is where the silent faults live: does a
# constant that fixes on-air behaviour cite anything at all? A hardcoded
# 16, 63 or 0x3F is either a value the specification fixes -- in which
# case it must say so -- or a local choice, in which case it must say
# THAT. The two are indistinguishable to a reader when neither is
# written down, which is how a specification value gets retuned by
# someone who thought it was a knob.
#
# It found 47 of 83 saying nothing, including TS 38.321 Table 6.2.1-1's
# LCID codepoints and Table 6.1.3.1-1's buffer-size levels. The budget
# is zero.
SPEC_UNCOVERED_BUDGET := 0

.PHONY: check-coverage
check-coverage:
	python3 tools/spec-fetch/spec-coverage.py --max-uncovered=$(SPEC_UNCOVERED_BUDGET)

LOG_SILENT_BUDGET := 289

.PHONY: check-logging
check-logging:
	python3 tools/log-audit.py --max-silent $(LOG_SILENT_BUDGET)

NFAPIGEN := codecs/tools/nfapigen

gen-nfapi:
	cd $(NFAPIGEN) && ./regen.sh

check-nfapi:
	cd $(NFAPIGEN) && python3 tools/fds-lint.py && ./regen.sh --check

gen-codecs: gen-f1ap gen-e2ap gen-e2sm-common \
            gen-e2sm-kpm gen-e2sm-rc gen-e2sm-ni gen-e2sm-ccc gen-e2sm-llc \
            gen-e3ap gen-e3sm-frmcs gen-e3sm-aerial \
            gen-o1 gen-o2 gen-a1 gen-nfapi

clean-codecs:
	for d in f1ap e2ap e2sm-common e2sm-kpm e2sm-rc e2sm-ni e2sm-ccc e2sm-llc e3ap e3sm-frmcs e3sm-aerial; do \
	  rm -f $(GEN)/$$d/*.go; \
	done
	rm -rf $(GEN)/o1
