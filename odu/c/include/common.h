/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * common.h — public rollup for /c/src/common/.
 *
 * Anything below the user-plane layers that doesn't belong to a
 * specific protocol: SPSC ring, UE context table, command/event
 * wire format, L2 cross-thread records.
 */
#ifndef GNB_COMMON_H
#define GNB_COMMON_H

#include "common/ring.h"
#include "common/ue_table.h"
#include "common/cmds.h"
#include "common/l2_msg.h"
#include "common/event_ring.h"
#include "common/mempool_cfg.h"

#endif /* GNB_COMMON_H */
