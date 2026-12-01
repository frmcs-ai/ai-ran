/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_nfapi_ind.c - the GENERATED indication decoders against bytes
 * captured from a live OAI PNF.
 *
 * These frames are the ones that exposed two bugs in the hand-written
 * parser they replace, so they are the right vectors to pin: a CRC
 * field whose value 2 means "this code carries no CRC", not failure,
 * and a payload packed LSB-first.
 */
#include "nfapi/nfapi_ind.h"

#include <stdio.h>
#include <string.h>

static int fails;
#define CHECK(c) do { if (!(c)) { fprintf(stderr, "  FAIL: %s (%d)\n", #c, __LINE__); fails++; } } while (0)

/* Captured 2026-08-23, UCI.indication for slot 19 (the CSI report
 * occasion): pduBitmap 0x04 = CSI part 1 only, 4-bit wideband CQI. */
static void test_uci_f2_csi_capture(void)
{
    const uint8_t wire[] = {
        0x04,                    /* pduBitmap: CSI part 1            */
        0x00, 0x00, 0x00, 0x00,  /* handle                           */
        0x46, 0x01,              /* rnti 0x4601                      */
        0x00,                    /* pucch_format                     */
        0xff,                    /* ul_cqi: not measured             */
        0xff, 0xff,              /* timing_advance: not measured     */
        0x03, 0x8b,              /* rssi                             */
        0x02,                    /* csi part1 CRC = 2: no CRC in the
                                  * code used, i.e. DECODED. Only 1
                                  * means missed detection.          */
        0x00, 0x04,              /* bit length 4                     */
        0x0f,                    /* payload, LSB-first: CQI 15       */
    };
    struct nfapi_uci_pucch_2_3_4 p;
    int n = nfapi_uci_pucch_2_3_4_pdu_decode(wire, sizeof(wire), &p);
    CHECK(n == (int)sizeof(wire));
    CHECK(p.pdu_bitmap == 0x04);
    CHECK(p.rnti == 0x4601);
    CHECK(p.ul_cqi == 0xff);
    CHECK(p.rssi == 0x038b);
    CHECK(p.csi_part1_crc == 2);
    CHECK(p.csi_part1_bit_len == 4);
    /* LSB-first: the CQI is the LOW nibble. Reading the high nibble
     * gave 0 and made the cell look like it never reported. */
    CHECK((p.csi_part1_payload[0] & 0x0f) == 15);
    /* Absent parts must stay zero, not carry the previous PDU's. */
    CHECK(p.sr_bit_len == 0 && p.harq_bit_len == 0);
    printf("  uci f2/3/4: CSI capture decodes, CQI 15 from the low nibble: ok\n");
}

/* Captured the same run at an SR occasion: format 0/1, SR present. */
static void test_uci_f01_sr_capture(void)
{
    const uint8_t wire[] = {
        0x01,                    /* pduBitmap: SR                    */
        0x00, 0x00, 0x00, 0x00,  /* handle                           */
        0x46, 0x01,              /* rnti                             */
        0x00,                    /* pucch_format                     */
        0xac,                    /* ul_cqi 172 -> 22 dB              */
        0xff, 0xff,              /* timing_advance                   */
        0x03, 0x8b,              /* rssi                             */
        0x01, 0x00,              /* sr indication + confidence       */
    };
    struct nfapi_uci_pucch_0_1 p;
    int n = nfapi_uci_pucch_0_1_pdu_decode(wire, sizeof(wire), &p);
    CHECK(n == (int)sizeof(wire));
    CHECK(p.sr_indication == 1);
    CHECK(p.ul_cqi == 0xac);
    CHECK(p.num_harq == 0);      /* HARQ absent: bit 1 clear */
    printf("  uci f0/1: SR capture decodes, HARQ part absent: ok\n");
}

/* A truncated datagram must be refused, not half-decoded. The bytes
 * arrive from another implementation; length is never trustworthy. */
static void test_truncated_is_refused(void)
{
    const uint8_t wire[] = { 0x04, 0x00, 0x00, 0x00, 0x00, 0x46, 0x01 };
    struct nfapi_uci_pucch_2_3_4 p;
    CHECK(nfapi_uci_pucch_2_3_4_pdu_decode(wire, sizeof(wire), &p) < 0);
    printf("  truncated datagram refused rather than half-decoded: ok\n");
}

/* A UCI PUSCH PDU (SCF 3.4.9.1) in the OAI dialect of pack_nr_uci_pusch
 * (nr_fapi_p7.c, commit 2b69bde6): the 12-byte head without the PUCCH
 * format byte, then the HARQ and CSI part 1 parts as the format 2/3/4
 * PDU carries them. Derived from the packer, not captured: the OAI PHY
 * never sends one (it decodes UCI only from a PUCCH). */
static void test_uci_pusch_derived(void)
{
    const uint8_t wire[] = {
        0x06,                    /* pduBitmap: HARQ, CSI part 1      */
        0x00, 0x00, 0x00, 0x2a,  /* handle                           */
        0x46, 0x01,              /* rnti 0x4601                      */
        0x90,                    /* ul_cqi                           */
        0x00, 0x1f,              /* timing_advance 31                */
        0x03, 0x8b,              /* rssi                             */
        0x00,                    /* harq CRC passed                  */
        0x00, 0x04,              /* 4 HARQ-ACK bits                  */
        0x0b,                    /* payload                          */
        0x02,                    /* csi part1: no CRC in the code    */
        0x00, 0x05,              /* 5 bits                           */
        0x1e,                    /* payload                          */
    };
    struct nfapi_uci_pusch p;
    int n = nfapi_uci_pusch_pdu_decode(wire, sizeof(wire), &p);
    CHECK(n == (int)sizeof(wire));
    CHECK(p.pdu_bitmap == 0x06 && p.handle == 0x2a && p.rnti == 0x4601);
    CHECK(p.ul_cqi == 0x90 && p.timing_advance == 31 && p.rssi == 0x038b);
    CHECK(p.harq_crc == 0 && p.harq_bit_len == 4 && p.harq_payload[0] == 0x0b);
    CHECK(p.csi_part1_crc == 2 && p.csi_part1_bit_len == 5 && p.csi_part1_payload[0] == 0x1e);
    CHECK(p.csi_part2_bit_len == 0);
    /* Without the parts the PDU is its 12-byte head. */
    const uint8_t head[] = { 0x00, 0,0,0,0, 0x46,0x01, 0xff, 0xff,0xff, 0,0 };
    CHECK(nfapi_uci_pusch_pdu_decode(head, sizeof(head), &p) == 12 && p.harq_bit_len == 0);
    printf("  uci pusch: head, HARQ and CSI part 1 decode: ok\n");
}

int main(void)
{
    printf("test_nfapi_ind:\n");
    test_uci_f2_csi_capture();
    test_uci_f01_sr_capture();
    test_truncated_is_refused();
    test_uci_pusch_derived();
    if (fails) { printf("FAILED (%d)\n", fails); return 1; }
    printf("OK\n");
    return 0;
}
