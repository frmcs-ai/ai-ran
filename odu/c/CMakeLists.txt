# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Top-level CMake for liboduup — the C data-path library linked into
# the Go binary via cgo. Builds a static archive at build/liboduup.a.
#
# Layers: common, rlc, mac, gtp (F1-U), sched, nfapi, up.
# PDCP/SDAP/RRC are NOT in the ODU — they live in the CU.

cmake_minimum_required(VERSION 3.22)
project(oduup C)

set(CMAKE_C_STANDARD 11)
set(CMAKE_C_STANDARD_REQUIRED ON)
add_compile_options(-Wall -Wextra -Wpedantic -Werror)

set(ODU_USE_DPDK "" CACHE STRING "Required: 0=explicit heap backend, 1=DPDK")
if (NOT ODU_USE_DPDK MATCHES "^[01]$")
    message(FATAL_ERROR "ODU_USE_DPDK must be explicitly set to 0 (heap) or 1 (DPDK)")
endif()
set(ODU_BUILD_MAX_UES "" CACHE STRING "Required static UE table capacity")
set(ODU_BUILD_RA_CHURN "" CACHE STRING "Required RA-attempt slots per configured UE")
set(ODU_BUILD_HARQ_DEPTH "" CACHE STRING "Required HARQ storage processes per UE/direction")
set(ODU_BUILD_RLC_INFLIGHT_PER_DRB "" CACHE STRING "Required RLC buffers per DRB")
set(ODU_BUILD_PDCP_REORDER_PER_DRB "" CACHE STRING "Required PDCP buffers per DRB")
set(ODU_BUILD_SCHED_RING_DEPTH "" CACHE STRING "Required scheduler ring depth")
set(ODU_BUILD_NFAPI_RING_DEPTH "" CACHE STRING "Required nFAPI ring depth")
set(ODU_BUILD_MEMPOOL_MARGIN_PCT "" CACHE STRING "Required mempool engineering margin percent")
set(ODU_BUILD_MBUF_HEADROOM "" CACHE STRING "Required mbuf headroom bytes")
set(ODU_BUILD_MBUF_DATAROOM "" CACHE STRING "Required mbuf dataroom bytes")
set(ODU_BUILD_MBUF_CACHE_SIZE "" CACHE STRING "Required DPDK mbuf cache entries")
set(ODU_BUILD_UE_CFG_BYTES "" CACHE STRING "Required per-UE config blob bytes")
set(ODU_BUILD_RING_SLOT_BYTES "" CACHE STRING "Required internal ring record bytes")
set(ODU_BUILD_RLC_UM_SLOTS "" CACHE STRING "Required UM reassembly slots")
set(ODU_BUILD_RLC_AM_RX_SLOTS "" CACHE STRING "Required AM receive slots")
set(ODU_BUILD_RLC_AM_TX_SLOTS "" CACHE STRING "Required AM transmit slots")
set(ODU_BUILD_SCHED_PDU_BYTES "" CACHE STRING "Required scheduler PDU bytes")
set(ODU_BUILD_EVENT_RRC_PDU_BYTES "" CACHE STRING "Required event RRC PDU bytes")
set(ODU_BUILD_HARQ_TB_BYTES "" CACHE STRING "Required HARQ TB bytes")
set(ODU_BUILD_RLC_SDU_BYTES "" CACHE STRING "Required RLC SDU bytes")
set(ODU_BUILD_GTP_PACKET_BYTES "" CACHE STRING "Required GTP packet bytes")
set(ODU_BUILD_GTP_KEEPALIVE_PEERS "" CACHE STRING "Required GTP keepalive peers")
set(ODU_BUILD_TEID_ENTRIES "" CACHE STRING "Required TEID table entries")
set(ODU_BUILD_NFAPI_PDUS "" CACHE STRING "Required nFAPI PDU entries")
set(ODU_BUILD_NFAPI_BODY_BYTES "" CACHE STRING "Required nFAPI body bytes")
set(ODU_BUILD_NFAPI_RACH_PREAMBLES "" CACHE STRING "Required nFAPI RACH preambles")
set(ODU_BUILD_MAC_SI_PAYLOAD_BYTES "" CACHE STRING "Required MAC SI payload bytes")
set(ODU_BUILD_PRB_GRID_SLICES "" CACHE STRING "Required scheduler slice counters")
foreach(capacity ODU_BUILD_MAX_UES ODU_BUILD_RA_CHURN ODU_BUILD_HARQ_DEPTH
        ODU_BUILD_RLC_INFLIGHT_PER_DRB ODU_BUILD_PDCP_REORDER_PER_DRB
        ODU_BUILD_SCHED_RING_DEPTH ODU_BUILD_NFAPI_RING_DEPTH
        ODU_BUILD_MBUF_HEADROOM
        ODU_BUILD_MBUF_DATAROOM ODU_BUILD_MBUF_CACHE_SIZE)
    if (NOT ${capacity} MATCHES "^[1-9][0-9]*$")
        message(FATAL_ERROR "${capacity} must be an explicit positive integer")
    endif()
endforeach()
foreach(capacity ODU_BUILD_UE_CFG_BYTES ODU_BUILD_RING_SLOT_BYTES
        ODU_BUILD_RLC_UM_SLOTS ODU_BUILD_RLC_AM_RX_SLOTS ODU_BUILD_RLC_AM_TX_SLOTS
        ODU_BUILD_SCHED_PDU_BYTES ODU_BUILD_EVENT_RRC_PDU_BYTES ODU_BUILD_HARQ_TB_BYTES
        ODU_BUILD_RLC_SDU_BYTES ODU_BUILD_GTP_PACKET_BYTES ODU_BUILD_GTP_KEEPALIVE_PEERS
        ODU_BUILD_TEID_ENTRIES ODU_BUILD_NFAPI_PDUS ODU_BUILD_NFAPI_BODY_BYTES
        ODU_BUILD_NFAPI_RACH_PREAMBLES ODU_BUILD_MAC_SI_PAYLOAD_BYTES
        ODU_BUILD_PRB_GRID_SLICES)
    if (NOT ${capacity} MATCHES "^[1-9][0-9]*$")
        message(FATAL_ERROR "${capacity} must be an explicit positive integer")
    endif()
endforeach()
if (NOT ODU_BUILD_MEMPOOL_MARGIN_PCT MATCHES "^[0-9]+$")
    message(FATAL_ERROR "ODU_BUILD_MEMPOOL_MARGIN_PCT must be an explicit non-negative integer")
endif()

include_directories(
    ${CMAKE_SOURCE_DIR}/include
    ${CMAKE_SOURCE_DIR}/src
)

if (ODU_USE_DPDK STREQUAL "1")
    find_package(PkgConfig REQUIRED)
    pkg_check_modules(DPDK REQUIRED libdpdk)
    include_directories(${DPDK_INCLUDE_DIRS})
endif()

file(GLOB_RECURSE ODU_UP_SOURCES
    src/up/*.c
    src/gtp/*.c
    src/rlc/*.c
    src/mac/*.c
    src/sched/*.c
    src/nfapi/*.c
    src/common/*.c
)

add_library(oduup STATIC ${ODU_UP_SOURCES})
target_compile_definitions(oduup PUBLIC
    GNB_MAX_UES=${ODU_BUILD_MAX_UES}u
    GNB_RA_CHURN=${ODU_BUILD_RA_CHURN}u
    GNB_HARQ_DEPTH=${ODU_BUILD_HARQ_DEPTH}u
    GNB_RLC_INFLIGHT_PER_DRB=${ODU_BUILD_RLC_INFLIGHT_PER_DRB}u
    GNB_PDCP_REORDER_PER_DRB=${ODU_BUILD_PDCP_REORDER_PER_DRB}u
    GNB_SCHED_RING_DEPTH=${ODU_BUILD_SCHED_RING_DEPTH}u
    GNB_NFAPI_RING_DEPTH=${ODU_BUILD_NFAPI_RING_DEPTH}u
    GNB_MEMPOOL_MARGIN_PCT=${ODU_BUILD_MEMPOOL_MARGIN_PCT}u
    GNB_MBUF_HEADROOM=${ODU_BUILD_MBUF_HEADROOM}u
    GNB_MBUF_DATAROOM=${ODU_BUILD_MBUF_DATAROOM}u
    GNB_MBUF_CACHE_SIZE=${ODU_BUILD_MBUF_CACHE_SIZE}u
    GNB_UE_CFG_CAPACITY_BYTES=${ODU_BUILD_UE_CFG_BYTES}u
    GNB_RING_SLOT_CAPACITY_BYTES=${ODU_BUILD_RING_SLOT_BYTES}u
    GNB_RLC_UM_SLOT_CAPACITY=${ODU_BUILD_RLC_UM_SLOTS}u
    GNB_RLC_AM_RX_SLOT_CAPACITY=${ODU_BUILD_RLC_AM_RX_SLOTS}u
    GNB_RLC_AM_TX_SLOT_CAPACITY=${ODU_BUILD_RLC_AM_TX_SLOTS}u
    GNB_SCHED_PDU_CAPACITY_BYTES=${ODU_BUILD_SCHED_PDU_BYTES}u
    GNB_EVENT_RRC_PDU_CAPACITY_BYTES=${ODU_BUILD_EVENT_RRC_PDU_BYTES}u
    GNB_HARQ_TB_CAPACITY_BYTES=${ODU_BUILD_HARQ_TB_BYTES}u
    GNB_RLC_SDU_CAPACITY_BYTES=${ODU_BUILD_RLC_SDU_BYTES}u
    GNB_GTP_PACKET_CAPACITY_BYTES=${ODU_BUILD_GTP_PACKET_BYTES}u
    GNB_GTP_KEEPALIVE_PEER_CAPACITY=${ODU_BUILD_GTP_KEEPALIVE_PEERS}u
    GNB_TEID_TABLE_CAPACITY=${ODU_BUILD_TEID_ENTRIES}u
    GNB_NFAPI_PDU_CAPACITY=${ODU_BUILD_NFAPI_PDUS}u
    GNB_NFAPI_BODY_CAPACITY_BYTES=${ODU_BUILD_NFAPI_BODY_BYTES}u
    GNB_NFAPI_RACH_PREAMBLE_CAPACITY=${ODU_BUILD_NFAPI_RACH_PREAMBLES}u
    GNB_MAC_SI_PAYLOAD_CAPACITY_BYTES=${ODU_BUILD_MAC_SI_PAYLOAD_BYTES}u
    GNB_PRB_GRID_SLICE_CAPACITY=${ODU_BUILD_PRB_GRID_SLICES}u)

if (ODU_USE_DPDK STREQUAL "1")
    target_link_libraries(oduup PUBLIC ${DPDK_LIBRARIES})
    target_compile_options(oduup PUBLIC ${DPDK_CFLAGS_OTHER})
    target_compile_definitions(oduup PUBLIC ODU_USE_DPDK=1)
endif()

enable_testing()
add_subdirectory(test)
