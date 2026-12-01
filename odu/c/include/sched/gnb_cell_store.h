/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
#ifndef GNB_CELL_STORE_H
#define GNB_CELL_STORE_H
/* The cell the scheduler runs on (SCF CONFIG.request-equivalent), beside
 * the radio profile and the policy stores: installed whole after
 * validation (gnb_cell_params_validate_and_derive), read by every
 * scheduling function. The O-DU's gnb_up_cell_config / gnb_up_cell
 * forward here. */
#include "gnb_cell.h"
int gnb_cell_store_set(const struct gnb_cell_params *cell);   /* 0 or -EINVAL (the store keeps its cell) */
const struct gnb_cell_params *gnb_cell_store_get(void);      /* NULL until one is installed */
#endif
