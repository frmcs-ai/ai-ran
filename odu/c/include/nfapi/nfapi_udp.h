/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_udp.h — external nFAPI P7 transport over UDP (SCF 222.10 §4.2).
 *
 * When external mode is selected, the nFAPI I/O
 * thread forwards every tx_ring frame (DL_TTI / UL_TTI / TX_Data /
 * UL_DCI.req) to the peer over UDP, and a dedicated recv thread feeds
 * inbound indications (Slot / RACH / RX_Data / CRC.ind) straight onto
 * rx_ring. Frames on both rings are already fully-framed SCF 222.10
 * messages (8-byte common header), so this layer is pure transport —
 * no encode/decode, one datagram == one nFAPI frame.
 */
#ifndef ODU_NFAPI_UDP_H
#define ODU_NFAPI_UDP_H

#include <stdint.h>

struct gnb_up_state;

/* Open the external nFAPI UDP socket: bind on bind_addr:bind_port
 * (bind_addr NULL/"" = INADDR_ANY) and target peer_addr:peer_port.
 * Spawns a recv thread that enqueues each inbound datagram onto
 * s->rx_ring. On success sets s->nfapi_external so the I/O thread
 * bridges to UDP instead of the stub. Returns 0 or a negative errno. */
int  gnb_up_nfapi_udp_open(struct gnb_up_state *s,
                           const char *bind_addr, uint16_t bind_port,
                           const char *peer_addr, uint16_t peer_port);

/* Send one already-framed nFAPI frame to the peer. Called from the
 * nFAPI I/O thread's dispatch() when nfapi_external is set. */
int  gnb_up_nfapi_udp_send(struct gnb_up_state *s,
                           const void *frame, uint32_t len);

/* Clear nfapi_external, stop the recv thread, and close the socket. */
void gnb_up_nfapi_udp_close(struct gnb_up_state *s);

#endif /* ODU_NFAPI_UDP_H */
