/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * fapi_nvipc.c — see fapi_nvipc.h. Real nvIPC wiring under
 * GNB_WITH_NVIPC; a clean stub otherwise (the default O-DU build).
 */
#include "nfapi/fapi_nvipc.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_NFAPI
#include "common/gnb_log.h"

#include <errno.h>
#include <stdio.h>

#ifdef GNB_WITH_NVIPC
/* Real path — compiled only on a cuPHY host with the cuBB nvIPC lib.
 * UNVERIFIED here (no GPU/cuPHY in this environment); the buffer
 * contents it ships are the layout-verified fapi_aerial.h structs. */
#include <stdlib.h>
#include <string.h>
#include "nv_ipc.h"

struct fapi_nvipc {
    nv_ipc_t *ipc;
    int       cell_id;
};

int fapi_nvipc_available(void) { return 1; }

struct fapi_nvipc *fapi_nvipc_open(int cell_id)
{
    nv_ipc_config_t cfg;
    /* MODULE_SECONDARY = L2/MAC side of the nvIPC pair; SHM transport. */
    if (set_nv_ipc_default_config(&cfg, NV_IPC_MODULE_SECONDARY) != 0)
        return NULL;
    cfg.ipc_transport = NV_IPC_TRANSPORT_SHM;
    nv_ipc_t *ipc = create_nv_ipc_interface(&cfg);
    if (!ipc)
        return NULL;
    struct fapi_nvipc *n = calloc(1, sizeof(*n));
    if (!n) { ipc->ipc_destroy(ipc); return NULL; }
    n->ipc = ipc;
    n->cell_id = cell_id;
    return n;
}

int fapi_nvipc_send(struct fapi_nvipc *n, int msg_id,
                    const void *fapi_msg, uint32_t len,
                    const void *data, uint32_t data_len)
{
    if (!n || !fapi_msg) return -EINVAL;
    nv_ipc_msg_t msg = {0};
    msg.msg_id  = msg_id;
    msg.cell_id = n->cell_id;
    if (n->ipc->tx_allocate(n->ipc, &msg, 0) != 0)
        return -ENOMEM;
    msg.msg_len = (int32_t)len;
    memcpy(msg.msg_buf, fapi_msg, len);
    if (data && data_len && msg.data_buf) {
        msg.data_len = (int32_t)data_len;
        memcpy(msg.data_buf, data, data_len);
    }
    int rc = n->ipc->tx_send_msg(n->ipc, &msg);
    if (rc != 0) n->ipc->tx_release(n->ipc, &msg);
    return rc;
}

int fapi_nvipc_recv(struct fapi_nvipc *n, int *msg_id,
                    void *buf, uint32_t cap, uint32_t *out_len)
{
    if (!n) return -EINVAL;
    nv_ipc_msg_t msg = {0};
    if (n->ipc->rx_recv_msg(n->ipc, &msg) != 0)
        return 0;
    uint32_t l = (uint32_t)msg.msg_len;
    if (l > cap) l = cap;
    memcpy(buf, msg.msg_buf, l);
    if (msg_id)  *msg_id  = msg.msg_id;
    if (out_len) *out_len = l;
    n->ipc->rx_release(n->ipc, &msg);
    return 1;
}

void fapi_nvipc_tti_post(struct fapi_nvipc *n)
{
    if (n && n->ipc->tx_tti_sem_post) n->ipc->tx_tti_sem_post(n->ipc);
}

void fapi_nvipc_close(struct fapi_nvipc *n)
{
    if (!n) return;
    if (n->ipc) n->ipc->ipc_destroy(n->ipc);
    free(n);
}

#else  /* !GNB_WITH_NVIPC — default O-DU build */

int fapi_nvipc_available(void) { return 0; }

struct fapi_nvipc *fapi_nvipc_open(int cell_id)
{
    (void)cell_id;
    fprintf(stderr, "[fapi-nvipc] aerial nvIPC transport not built "
            "(define GNB_WITH_NVIPC and link the cuBB nvIPC library on a "
            "cuPHY host); staying idle.\n");
    return NULL;
}

int fapi_nvipc_send(struct fapi_nvipc *n, int msg_id, const void *fapi_msg,
                    uint32_t len, const void *data, uint32_t data_len)
{ (void)n;(void)msg_id;(void)fapi_msg;(void)len;(void)data;(void)data_len; return -ENOSYS; }

int fapi_nvipc_recv(struct fapi_nvipc *n, int *msg_id, void *buf,
                    uint32_t cap, uint32_t *out_len)
{ (void)n;(void)msg_id;(void)buf;(void)cap;(void)out_len; return -ENOSYS; }

void fapi_nvipc_tti_post(struct fapi_nvipc *n) { (void)n; }
void fapi_nvipc_close(struct fapi_nvipc *n)    { (void)n; }

#endif
