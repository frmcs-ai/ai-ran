# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Per-layer unit tests for the ODU data path. Each layer drops byte-
# vector fixtures and a test_<layer>.c under c/test/<layer>/.
# `ctest` runs them all; the Makefile mirror is `make test-c`.

file(GLOB_RECURSE ODU_TEST_SOURCES ${CMAKE_CURRENT_SOURCE_DIR}/*/*.c)

foreach(test_src ${ODU_TEST_SOURCES})
    get_filename_component(test_name ${test_src} NAME_WE)
    add_executable(${test_name} ${test_src})
    target_link_libraries(${test_name} PRIVATE oduup pthread)
    add_test(NAME ${test_name} COMMAND ${test_name})
endforeach()
