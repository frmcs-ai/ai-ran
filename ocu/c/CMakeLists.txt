# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Top-level CMake for libocuup — the CU-UP C user-plane library
# linked into the ocu-up Go binary via cgo. Builds a static archive
# at build/libocuup.a.
#
# Layers: common, pdcp, sdap, gtp (F1-U/NG-U/Xn-U).
# MAC/RLC/sched/nFAPI/RRC are NOT in the CU — they live in the DU
# (odu/c) or in the CU-CP control plane (Go). The CU-UP doesn't ship
# a C-side orchestrator because process separation moves that role to
# the Go binary (ocu-up wires entities via cgo).

cmake_minimum_required(VERSION 3.22)
project(ocuup C)

set(CMAKE_C_STANDARD 11)
set(CMAKE_C_STANDARD_REQUIRED ON)
add_compile_options(-Wall -Wextra -Wpedantic -Werror)


include_directories(
    ${CMAKE_SOURCE_DIR}/include
    ${CMAKE_SOURCE_DIR}/src
)

file(GLOB_RECURSE OCU_UP_SOURCES
    src/pdcp/*.c
    src/sdap/*.c
    src/gtp/*.c
    src/common/*.c
)

add_library(ocuup STATIC ${OCU_UP_SOURCES})
