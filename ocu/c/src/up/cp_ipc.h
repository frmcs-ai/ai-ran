/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * cp_ipc.h — CU-UP CP-IPC worker thread.
 *
 * Drains the CP->UP command ring, dispatches PDCP/SDAP/UE lifecycle
 * commands to the in-process entity tables, and forwards DL SDUs to
 * the L2 worker via dl_in_ring.
 */
#ifndef OCU_CP_IPC_H
#define OCU_CP_IPC_H

#include "up_state.h"

void *cp_ipc_loop(void *arg);

#endif /* OCU_CP_IPC_H */
