/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * cp_ipc.h — CP-IPC worker thread: drains the CP->UP command ring,
 * dispatches commands to handlers, posts events back on the UP->CP
 * ring.
 *
 * For milestone 1, handles CMD_PING only; more command types wire
 * in as other subsystems come online.
 */
#ifndef GNB_CP_IPC_H
#define GNB_CP_IPC_H

#include "up_state.h"

/* Entry point for the worker pthread. Arg is a struct gnb_up_state *. */
void *cp_ipc_loop(void *arg);

#endif /* GNB_CP_IPC_H */
