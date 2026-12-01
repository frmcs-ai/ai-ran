/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * l2_worker.h — L2 DL pipeline worker.
 *
 * Owns the DL path from l2_in_ring through PDCP -> RLC UM -> MAC, and
 * writes typed DL_TTI.req and TX_Data.req frames onto tx_ring. Runs the
 * scheduler vtable: drains
 * l2_in_ring into sched->enqueue, then services sched->pop one SDU
 * per iteration.
 *
 * CPU placement and the heap/DPDK memory backend are explicit runtime
 * deployment policy.
 */
#ifndef GNB_L2_WORKER_H
#define GNB_L2_WORKER_H

#include "up_state.h"

void *l2_worker_loop(void *arg);

/* PHY feedback from the nFAPI RX thread into the scheduler (applied on
 * the l2_worker thread). kind: 0=DL HARQ-ACK (val ack), 1=UL CRC (val ok,
 * harq_id), 2=SR, 3=CQI (val). */
/* F1-U DL Data Delivery Status feed.
 *
 * TS 38.425 §5.5.2.2: the DL DATA DELIVERY STATUS frame "is
 * defined to transfer feedback to allow the receiving node (i.e. the
 * node that hosts the PDCP entity) to control the downlink user data
 * flow via the sending node".
 *
 * The bearer
 * layer reports NR PDCP SN ranges the DU's RLC AM abandoned (max retx)
 * and marks the final frame on bearer release; both surface in the next
 * DDDS sent to the CU-UP. */
void l2_f1u_report_lost(uint32_t local_teid, uint32_t start_sn, uint32_t end_sn);
void l2_f1u_mark_final(uint32_t local_teid);

void l2_fb_push(uint8_t kind, uint16_t rnti, uint16_t sfn, uint8_t slot,
                uint8_t harq_id, uint8_t val);

/* Zero the per-UE HARQ PID round-robin counters. Called from
 * gnb_up_init so Init/Shutdown cycles (especially in tests) start
 * from PID 0 on the first TX to a given UE ID. */
void l2_worker_reset(void);

/* Configure the PNF-clocked MAC's slot timing: on SLOT.indication N the
 * MAC schedules slot N + `advance` (nFAPI transport + baseband L1 + RU/RF
 * pipeline delay), one fixed number. Returns -EINVAL when the advance is
 * zero or not inside the PNF's negotiated timing window. */
int l2_set_slot_timing(uint16_t advance, uint8_t timing_window);
/* The MAC's current radio time: SFN/slot of the latest SLOT.indication the
 * L2 worker processed. Returns -1 before the PNF clock runs (no cell or no
 * slot timing installed). Read from any thread (a log stamp). */
int l2_worker_live_sfn_slot(uint16_t *sfn, uint16_t *slot);

/* Install explicit P7 feature capabilities before workers launch. A zero
 * capability suppresses that PDU family; no profile-name default exists. */
void l2_oai_set_phy_caps(int srs, int csi_rs, int pucch, int uci_on_pusch, int dfts_ofdm, int pusch_ptrs_ports, int prs);



/* DL SDUs dropped on scheduler-queue overflow (single-writer: the
 * L2 worker thread; reads from other threads are approximate). */
uint64_t l2_worker_sched_drops(void);

/* F1 downlink delivery counters. */
uint64_t l2_worker_dl_srb_tx(void);
uint64_t l2_worker_bcch_tx(void);

/* Hot-path loss and timer-triggered BSR counters. */
uint64_t l2_worker_tx_ring_drops(void);
uint64_t l2_worker_ulout_ring_drops(void);
uint64_t l2_worker_ul_rlc_push_fail(void);
uint64_t l2_worker_ues(void);
uint64_t l2_worker_ddds_send_fail(void);

/* The SRB uplink RLC reassembly (up_api.h gnb_up_srb_ul_reassemble) run
 * on the L2 worker: the caller's thread waits until the worker has run
 * l2_srb_ul_reassemble_now (up_init.c). */
int l2_srb_ul_on_worker(uint32_t ue_id, uint8_t lcid, const void *pdu, size_t pdu_len,
                        void *sdu_out, size_t sdu_cap, uint32_t *sdu_len,
                        void *status_out, size_t status_cap, uint32_t *status_len);
/* *max_retx: the SDUs of the SRB's transmitting side that reached
 * maxRetxThreshold with a STATUS PDU from the UE (TS 38.322 5.3.2); the
 * worker reports each as the plan reports a DRB's. */
int l2_srb_ul_reassemble_now(uint32_t ue_id, uint8_t lcid, const void *pdu, size_t pdu_len,
                             void *sdu_out, size_t sdu_cap, uint32_t *sdu_len,
                             void *status_out, size_t status_cap, uint32_t *status_len,
                             unsigned *max_retx);

#endif /* GNB_L2_WORKER_H */
