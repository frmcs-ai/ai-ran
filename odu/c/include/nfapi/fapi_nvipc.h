/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * fapi_nvipc.h — Aerial FAPI transport over NVIDIA nvIPC (shared
 * memory), the southbound seam to cuPHY (Path B).
 *
 * SCAFFOLD / UNVERIFIED: the real implementation is compiled only when
 * GNB_WITH_NVIPC is defined (linking the cuBB nvIPC library, on a host
 * that also runs cuPHY on a GPU). In the default O-DU build the stub
 * below is used: fapi_nvipc_open() returns NULL and fapi_nvipc_available()
 * returns 0. The scheduler-side message BUILDERS (fapi_aerial_tx.h) are
 * real and unit-tested; only the transport to a live cuPHY awaits GPU
 * hardware. This mirrors the oai-pnf UDP transport seam (nfapi_udp.c).
 */
#ifndef GNB_FAPI_NVIPC_H
#define GNB_FAPI_NVIPC_H

#include <stdint.h>

struct fapi_nvipc;

/* 1 if this build links nvIPC (GNB_WITH_NVIPC), else 0. */
int fapi_nvipc_available(void);

/* Open the nvIPC endpoint for a cell. Returns NULL if not built or on
 * error (the caller logs and falls back / stays idle). */
struct fapi_nvipc *fapi_nvipc_open(int cell_id);

/* Send one FAPI message: msg_id is the SCF message id (e.g. 0x80
 * DL_TTI.request); fapi_msg/len is the packed FAPI buffer built by
 * fapi_aerial_tx.*; data/data_len is the optional TB data part (may be
 * NULL/0). Returns 0 on success. */
int fapi_nvipc_send(struct fapi_nvipc *n, int msg_id,
                    const void *fapi_msg, uint32_t len,
                    const void *data, uint32_t data_len);

/* Receive one FAPI message (P7 indications). Non-blocking; returns 1 if
 * a message was copied, 0 if none, <0 on error. */
int fapi_nvipc_recv(struct fapi_nvipc *n, int *msg_id,
                    void *buf, uint32_t cap, uint32_t *out_len);

/* Post the per-TTI semaphore after a slot's messages are queued. */
void fapi_nvipc_tti_post(struct fapi_nvipc *n);

void fapi_nvipc_close(struct fapi_nvipc *n);

#endif /* GNB_FAPI_NVIPC_H */
