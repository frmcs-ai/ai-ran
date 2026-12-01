/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * teid_table.h — TEID lifecycle + (UE, DRB) ↔ TEID lookup.
 *
 * Two indexes:
 *   - by-local-TEID  — lookup when receiving G-PDUs from the peer
 *     (we choose this TEID at UE Context Setup).
 *   - by-(ue,drb)    — lookup when sending DL/UL data to find the
 *     remote TEID + peer address negotiated with the F1-U peer.
 *
 * Thread safety: writers (UE Context Setup / Release on the cp_ipc
 * thread) serialise via an internal mutex; readers (l2 worker /
 * gtp_socket recv loop) can lookup concurrently.
 */
#ifndef GNB_TEID_TABLE_H
#define GNB_TEID_TABLE_H

#include <netinet/in.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* Not policy: zero is the one value a TEID allocator may not hand out.
 * TS 29.281 5.1: "When setting up a GTP-U tunnel, the GTP-U entity
 * shall not assign the value 'all zeros' to its own TEID. However, for
 * backward compatibility, if a GTP-U entity receives (via respective
 * control plane message) a peer's TEID that is set to the value 'all
 * zeros', the GTP-U entity shall accept this value as valid and send
 * the subsequent G-PDU with the TEID field in the header set to the
 * value 'all zeros'." So teid_alloc_local skips it, and it doubles as
 * this module's "no tunnel" sentinel. */
#define TEID_INVALID   0u

struct teid_entry {
    uint32_t        local_teid;   /* TEID we receive on */
    uint32_t        remote_teid;  /* TEID we send to */
    struct sockaddr_in remote_addr; /* peer addr+port for sends */
    uint32_t        ue_id;
    uint8_t         drb_id;
    uint8_t         qfi;          /* default QFI to stamp on DL G-PDUs (0xFF=none) */
    uint8_t         in_use;
    uint8_t         _pad;
};

/* Initialise the table. Safe to call once per library lifetime. */
int teid_table_init(uint32_t entries, uint32_t allocation_attempts);
void teid_table_shutdown(void);

/* Allocate a fresh local TEID and bind it to (ue_id, drb_id). The
 * caller must subsequently populate remote_teid + remote_addr via
 * teid_table_set_remote when the peer answers. Returns the new
 * local_teid on success, TEID_INVALID on full / dup. */
uint32_t teid_alloc_local(uint32_t ue_id, uint8_t drb_id);

/* Bind the remote endpoint discovered from the F1-U setup response. */
int teid_table_set_remote(uint32_t local_teid, uint32_t remote_teid,
                          const struct sockaddr_in *remote_addr);

/* Set the default QFI to stamp on outbound DL G-PDUs for this tunnel. */
int teid_table_set_qfi(uint32_t local_teid, uint8_t qfi);

/* Look up by local TEID (RX path). Returns 0 on success, -ENOENT if
 * not bound. The returned entry is a snapshot — safe to read but the
 * underlying slot may be released after return. */
int teid_lookup_local(uint32_t local_teid, struct teid_entry *out);

/* Look up by (ue_id, drb_id) (TX path). */
int teid_lookup_by_ue_drb(uint32_t ue_id, uint8_t drb_id,
                          struct teid_entry *out);

/* Look up the DL radio DRB tunnel (drb_id != 0) for a UE by the QFI
 * carried in an incoming NG-U (N3) DL G-PDU. TS 37.324 §5.2.2. */
int teid_lookup_dl_by_ue_qfi(uint32_t ue_id, uint8_t qfi,
                             struct teid_entry *out);

/* Release the binding. The TEID becomes available for reuse. */
int teid_release(uint32_t local_teid);

/* Release every TEID belonging to a UE (called on UE Context Release). */
int teid_release_ue(uint32_t ue_id);

#ifdef __cplusplus
}
#endif

#endif /* GNB_TEID_TABLE_H */
