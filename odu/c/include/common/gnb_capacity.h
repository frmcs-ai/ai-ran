/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_capacity.h - the cell's UE capacity, in one place.
 *
 * Every per-UE table in the O-DU derives from this single build capacity.
 *
 * GNB_MAX_UES is the compile-time ARRAY BOUND. It is a ceiling, not a
 * policy: it sizes the static tables and costs memory whether or not
 * the UEs arrive (a scheduler UE context is ~66 KB and a MAC entity
 * ~260 KB, so this is not a number to set optimistically).
 *
 * gnb_capacity_max_ues() is the CONFIGURED capacity, which is what
 * admission actually enforces. It comes from required cell.max_ues and
 * is validated against the ceiling. The checked-in
 * _3gpp-nr-nrm-nrcelldu.yang has no maxUEs leaf, so this is local --
 * an operator asking for more UEs than the build was sized for gets a
 * startup rejection, not a silently substituted ceiling.
 */
#ifndef GNB_CAPACITY_H
#define GNB_CAPACITY_H

/* The one compile-time ceiling. Overridable at build time so a
 * deployment can trade memory for capacity without editing sources,
 * but there is still exactly one of it. */
#ifndef GNB_MAX_UES
#error "GNB_MAX_UES must be supplied by the O-DU build system"
#endif

/* Host-storage ceilings. None is an air-interface value. Every value is a
 * mandatory image-build input so changing deployment scale never requires a
 * source edit and an image cannot silently inherit an engineering profile. */
#ifndef GNB_UE_CFG_CAPACITY_BYTES
#error "GNB_UE_CFG_CAPACITY_BYTES must be supplied by the O-DU build system"
#endif
#ifndef GNB_RING_SLOT_CAPACITY_BYTES
#error "GNB_RING_SLOT_CAPACITY_BYTES must be supplied by the O-DU build system"
#endif
#ifndef GNB_RLC_UM_SLOT_CAPACITY
#error "GNB_RLC_UM_SLOT_CAPACITY must be supplied by the O-DU build system"
#endif
#ifndef GNB_RLC_AM_RX_SLOT_CAPACITY
#error "GNB_RLC_AM_RX_SLOT_CAPACITY must be supplied by the O-DU build system"
#endif
#ifndef GNB_RLC_AM_TX_SLOT_CAPACITY
#error "GNB_RLC_AM_TX_SLOT_CAPACITY must be supplied by the O-DU build system"
#endif
#ifndef GNB_SCHED_PDU_CAPACITY_BYTES
#error "GNB_SCHED_PDU_CAPACITY_BYTES must be supplied by the O-DU build system"
#endif
#ifndef GNB_EVENT_RRC_PDU_CAPACITY_BYTES
#error "GNB_EVENT_RRC_PDU_CAPACITY_BYTES must be supplied by the O-DU build system"
#endif
#ifndef GNB_HARQ_DEPTH
#error "GNB_HARQ_DEPTH must be supplied by the O-DU build system"
#endif
#ifndef GNB_HARQ_TB_CAPACITY_BYTES
#error "GNB_HARQ_TB_CAPACITY_BYTES must be supplied by the O-DU build system"
#endif
#ifndef GNB_RLC_SDU_CAPACITY_BYTES
#error "GNB_RLC_SDU_CAPACITY_BYTES must be supplied by the O-DU build system"
#endif
#ifndef GNB_GTP_PACKET_CAPACITY_BYTES
#error "GNB_GTP_PACKET_CAPACITY_BYTES must be supplied by the O-DU build system"
#endif
#ifndef GNB_GTP_KEEPALIVE_PEER_CAPACITY
#error "GNB_GTP_KEEPALIVE_PEER_CAPACITY must be supplied by the O-DU build system"
#endif
#ifndef GNB_TEID_TABLE_CAPACITY
#error "GNB_TEID_TABLE_CAPACITY must be supplied by the O-DU build system"
#endif
#ifndef GNB_NFAPI_PDU_CAPACITY
#error "GNB_NFAPI_PDU_CAPACITY must be supplied by the O-DU build system"
#endif
#ifndef GNB_NFAPI_BODY_CAPACITY_BYTES
#error "GNB_NFAPI_BODY_CAPACITY_BYTES must be supplied by the O-DU build system"
#endif
#ifndef GNB_NFAPI_RACH_PREAMBLE_CAPACITY
#error "GNB_NFAPI_RACH_PREAMBLE_CAPACITY must be supplied by the O-DU build system"
#endif
#ifndef GNB_MAC_SI_PAYLOAD_CAPACITY_BYTES
#error "GNB_MAC_SI_PAYLOAD_CAPACITY_BYTES must be supplied by the O-DU build system"
#endif
#ifndef GNB_PRB_GRID_SLICE_CAPACITY
#error "GNB_PRB_GRID_SLICE_CAPACITY must be supplied by the O-DU build system"
#endif

/* Cross-layer storage coherence. These reject an image that can create an
 * object in one DU layer which the next layer cannot carry. */
#if GNB_HARQ_TB_CAPACITY_BYTES < GNB_SCHED_PDU_CAPACITY_BYTES
#error "HARQ TB capacity must cover the scheduler PDU capacity"
#endif
#if GNB_RLC_SDU_CAPACITY_BYTES < GNB_SCHED_PDU_CAPACITY_BYTES
#error "RLC SDU capacity must cover the scheduler PDU capacity"
#endif
#if GNB_RING_SLOT_CAPACITY_BYTES < GNB_EVENT_RRC_PDU_CAPACITY_BYTES
#error "ring slot capacity must cover the RRC event capacity"
#endif
#if GNB_RING_SLOT_CAPACITY_BYTES < GNB_NFAPI_BODY_CAPACITY_BYTES + 8u
#error "ring slot capacity must cover an nFAPI header and configured body"
#endif
#if GNB_RING_SLOT_CAPACITY_BYTES < GNB_GTP_PACKET_CAPACITY_BYTES
#error "ring slot capacity must cover the configured GTP packet capacity"
#endif

/* LCID-indexed arrays need entries 0 through 32 inclusive. Local
 * TS 38.321 V19.3.0 Table 6.2.1-1 assigns codepoint 0 to CCCH and
 * codepoints 1..32 to logical-channel identities. This is a protocol
 * representation bound, not deployment capacity and not a tunable. */
#define GNB_MAX_LCH 33u

/* Tables keyed by RANDOM ACCESS ATTEMPT, not by UE. A UE that fails
 * contention resolution retries with a fresh TC-RNTI, so these see
 * several entries per UE; one 8-UE run walked through several hundred
 * TC-RNTIs. This is a different quantity from the UE count, which is
 * why it is a multiplier and not a second capacity. */
#ifndef GNB_RA_CHURN
#error "GNB_RA_CHURN must be supplied by the O-DU build system"
#endif
#define GNB_RA_TABLE_SLOTS (GNB_MAX_UES * GNB_RA_CHURN)

/* The configured capacity: what admission enforces. Zero means startup
 * configuration has not installed a value, so admission remains closed. */
unsigned gnb_capacity_max_ues(void);

/* Set from the required local configuration path cell.max_ues.
 * Values outside 1..GNB_MAX_UES are rejected; they are never clamped or
 * replaced by the build ceiling because that would hide bad config.
 * Returns the value actually in force (zero when rejected). */
unsigned gnb_capacity_set_max_ues(unsigned n);
/* Back to unconfigured, for a test harness that starts the scheduler again
 * with another value (the O-DU sets it once). */
void gnb_capacity_max_ues_unset(void);

/* Active HARQ-process count. The storage ceiling is GNB_HARQ_DEPTH; the
 * active value is derived from the configured RRC
 * nrofHARQ-ProcessesForPDSCH enumeration and installed before workers start. */
unsigned gnb_capacity_harq_processes(void);
unsigned gnb_capacity_set_harq_processes(unsigned n);
/* Forget the active count so the next set may differ: for a test harness
 * between scenarios, with no plan alive; the O-DU sets it once. */
void gnb_capacity_harq_processes_unset(void);

#endif /* GNB_CAPACITY_H */
