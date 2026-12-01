// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
//go:build gnb_dpdk

// When the C side was compiled with -DGNB_USE_DPDK the resulting
// libgnbup.a pulls in rte_mempool / rte_ring / rte_eal symbols. Go
// cgo must link against libdpdk or the final binary fails at link
// time with "undefined reference to rte_pktmbuf_pool_create" etc.
//
// Gate with the gnb_dpdk build tag. Packaging must set the tag from the
// same explicit memory_backend selection used to compile the C archive;
// package discovery never chooses or changes the backend.

package bridge

// #cgo pkg-config: libdpdk
import "C"
