/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * sdap_entity.c — TS 37.324 v19.0.0 §5 SDAP entity procedures.
 *
 * Implements:
 *   §5.1.1 establish                §5.1.2 release
 *   §5.2.1 UL TX                    §5.2.2 DL RX (incl. reflective)
 *   §5.2.3 SL TX                    §5.2.4 SL RX
 *   §5.3.1 QoS-flow→DRB config      §5.3.2 Reflective mapping
 *   §5.3.3 DRB release              §5.4   RQI handling → NAS
 *   §5.5.1 PC5 QoS-flow→SL-DRB cfg  §5.5.2 SL-DRB release
 */
#include "sdap.h"

#include <errno.h>
#include <stdlib.h>
#include <string.h>

static uint32_t g_sdap_max_drbs;

int sdap_set_max_drbs_per_session(uint32_t max_drbs) {
    if (max_drbs == 0u || max_drbs > SDAP_MAX_DRBS_PER_SESSION)
        return -EINVAL;
    g_sdap_max_drbs = max_drbs;
    return 0;
}

uint32_t sdap_max_drbs_per_session(void) { return g_sdap_max_drbs; }

/* The width of the QFI field is what fixes 64: it is the whole space,
 * not a local cap. TS 37.324 6.3.4: "Length: 6 bits" and "The QFI
 * field indicates the ID of the QoS flow (TS 23.501 [4]) to which the
 * SDAP PDU belongs." The same width appears on the GTP-U side --
 * TS 38.415 5.5.3.3: "When present this parameter indicates the QoS
 * Flow Identifier of the QoS flow to which the transferred packet
 * belongs", "Field length: 6 bits". */
#define SDAP_QFI_COUNT 64u  /* 6-bit QFI space */

struct sdap_mapping {
    uint8_t valid;
    uint8_t drb_id;
};

struct sdap_entity {
    struct sdap_config cfg;
    sdap_rqi_cb        rqi_cb;
    void              *rqi_user;

    /* §5.3 UL QoS-flow → DRB map, indexed by QFI. */
    struct sdap_mapping ul_map[SDAP_QFI_COUNT];
    /* §5.5 PC5 QoS-flow → SL-DRB map, indexed by PQFI. */
    struct sdap_mapping sl_map[SDAP_QFI_COUNT];
    /* §5.3.2 Reflective — UE-side; on gNB we track the DL-observed
     * mapping to decide whether our UL mapping needs updating. */
    struct sdap_mapping dl_reflective[SDAP_QFI_COUNT];
};

/* ─── helpers ─────────────────────────────────────────────────────── */

static const struct sdap_drb_cfg *drb_find(const struct sdap_entity *e,
                                           uint8_t drb_id)
{
    for (uint8_t i = 0; i < e->cfg.n_drbs; i++) {
        if (e->cfg.drbs[i].drb_id == drb_id) return &e->cfg.drbs[i];
    }
    return NULL;
}

static int default_drb(const struct sdap_entity *e) {
    for (uint8_t i = 0; i < e->cfg.n_drbs; i++) {
        if (e->cfg.drbs[i].default_drb) return (int)e->cfg.drbs[i].drb_id;
    }
    return -1;
}

/* Is the SDAP header present on this SL-DRB?
 *
 * A DRB on Uu has two independent header switches, because SDAP-Config
 * carries sdap-HeaderDL and sdap-HeaderUL separately. An SL-DRB has
 * ONE -- TS 38.331, sl-SDAP-Header: "Indicates whether or not a SDAP
 * header is present on this sidelink DRB." §5.2.3 and §5.2.4 both ask
 * the same question of it, so SL transmission and SL reception have to
 * answer alike; reading ul_sdap_header on the way out and
 * dl_sdap_header on the way in let one direction insert a header the
 * other did not expect. Either struct field set means present. */
static int sl_hdr_present(const struct sdap_drb_cfg *d) {
    return d && (d->ul_sdap_header || d->dl_sdap_header);
}

/* ─── §5.1 lifecycle ─────────────────────────────────────────────── */

struct sdap_entity *sdap_entity_establish(const struct sdap_config *cfg,
                                          sdap_rqi_cb cb, void *cb_user)
{
    if (!cfg) return NULL;
    if (g_sdap_max_drbs == 0u || cfg->n_drbs > g_sdap_max_drbs)
        return NULL;
    struct sdap_entity *e = (struct sdap_entity *)calloc(1, sizeof(*e));
    if (!e) return NULL;
    e->cfg = *cfg;
    e->rqi_cb   = cb;
    e->rqi_user = cb_user;
    return e;
}

void sdap_entity_release(struct sdap_entity *e) {
    if (!e) return;
    free(e);
}

/* ─── §5.3 UL QoS-flow → DRB mapping ─────────────────────────────── */

/* Core rule-update helper shared by §5.3.1 (RRC config) and §5.3.2
 * (reflective mapping). Emits the end-marker per spec and returns the
 * DRB it must be transmitted on via *endm_drb_out when any emission
 * occurred; otherwise *endm_out_len is set to 0. */
static int set_ul_mapping_core(struct sdap_entity *e,
                               uint8_t qfi, uint8_t drb_id,
                               uint8_t *endm_out, uint32_t endm_cap,
                               uint32_t *endm_out_len,
                               uint8_t *endm_drb_out)
{
    if (!e || qfi > SDAP_QFI_MAX || endm_out_len == NULL) return -EINVAL;
    if (!drb_find(e, drb_id)) return -ENOENT;
    *endm_out_len = 0;
    if (endm_drb_out) *endm_drb_out = 0;

    int prior_drb = -1;
    if (e->ul_map[qfi].valid) {
        if (e->ul_map[qfi].drb_id == drb_id) return 0; /* idempotent */
        prior_drb = (int)e->ul_map[qfi].drb_id;
    } else {
        prior_drb = default_drb(e);
    }

    if (prior_drb >= 0) {
        const struct sdap_drb_cfg *d = drb_find(e, (uint8_t)prior_drb);
        if (d && d->ul_sdap_header && endm_out && endm_cap >= 1) {
            int rc = sdap_endmarker_encode(qfi, endm_out, endm_cap,
                                           endm_out_len);
            if (rc != 0) return rc;
            if (endm_drb_out) *endm_drb_out = (uint8_t)prior_drb;
        }
    }

    e->ul_map[qfi].valid = 1;
    e->ul_map[qfi].drb_id = drb_id;
    return 0;
}

int sdap_set_ul_mapping(struct sdap_entity *e, uint8_t qfi, uint8_t drb_id,
                        uint8_t *endm_out, uint32_t endm_cap,
                        uint32_t *endm_out_len)
{
    return set_ul_mapping_core(e, qfi, drb_id,
                               endm_out, endm_cap, endm_out_len, NULL);
}

int sdap_release_ul_mapping(struct sdap_entity *e, uint8_t qfi) {
    if (!e || qfi > SDAP_QFI_MAX) return -EINVAL;
    e->ul_map[qfi].valid = 0;
    return 0;
}

int sdap_release_drb(struct sdap_entity *e, uint8_t drb_id) {
    if (!e) return -EINVAL;
    /* §5.3.3 / §5.5.2: remove all QoS flow → DRB mappings associated
     * with the released DRB across BOTH Uu and PC5 mapping tables
     * (the same DRB id space is shared in this implementation). */
    for (uint32_t q = 0; q < SDAP_QFI_COUNT; q++) {
        if (e->ul_map[q].valid && e->ul_map[q].drb_id == drb_id) {
            e->ul_map[q].valid = 0;
        }
        if (e->dl_reflective[q].valid && e->dl_reflective[q].drb_id == drb_id) {
            e->dl_reflective[q].valid = 0;
        }
        if (e->sl_map[q].valid && e->sl_map[q].drb_id == drb_id) {
            e->sl_map[q].valid = 0;
        }
    }
    /* Also remove the DRB from the entity's DRB list. */
    for (uint8_t i = 0; i < e->cfg.n_drbs; i++) {
        if (e->cfg.drbs[i].drb_id == drb_id) {
            if (i + 1u < e->cfg.n_drbs) {
                memmove(&e->cfg.drbs[i], &e->cfg.drbs[i+1],
                        (e->cfg.n_drbs - i - 1u) * sizeof(e->cfg.drbs[0]));
            }
            e->cfg.n_drbs--;
            break;
        }
    }
    return 0;
}

/* §5.5.1 PC5 QoS flow → SL-DRB mapping rule. Structurally mirrors
 * set_ul_mapping_core but against sl_map. The default SL-DRB is the
 * entity's default_drb entry. Emits an end-marker when the prior
 * SL-DRB is one "configured by RRC (TS 38.331 [3]) with the presence
 * of SL SDAP header" (§5.5.1), which is the single sl-SDAP-Header
 * flag — hence sl_hdr_present, not the UL half of it. */
int sdap_set_sl_mapping(struct sdap_entity *e, uint8_t pqfi, uint8_t sl_drb_id,
                        uint8_t *endm_out, uint32_t endm_cap,
                        uint32_t *endm_out_len, uint8_t *endm_drb_out)
{
    if (!e || pqfi > SDAP_QFI_MAX || endm_out_len == NULL) return -EINVAL;
    if (!e->cfg.sidelink) return -ENOTSUP;
    if (!drb_find(e, sl_drb_id)) return -ENOENT;
    *endm_out_len = 0;
    if (endm_drb_out) *endm_drb_out = 0;

    int prior_drb = -1;
    if (e->sl_map[pqfi].valid) {
        if (e->sl_map[pqfi].drb_id == sl_drb_id) return 0;
        prior_drb = (int)e->sl_map[pqfi].drb_id;
    } else {
        prior_drb = default_drb(e);
    }
    if (prior_drb >= 0) {
        const struct sdap_drb_cfg *d = drb_find(e, (uint8_t)prior_drb);
        if (sl_hdr_present(d) && endm_out && endm_cap >= 1) {
            int rc = sdap_endmarker_encode(pqfi, endm_out, endm_cap,
                                           endm_out_len);
            if (rc != 0) return rc;
            if (endm_drb_out) *endm_drb_out = (uint8_t)prior_drb;
        }
    }
    e->sl_map[pqfi].valid  = 1;
    e->sl_map[pqfi].drb_id = sl_drb_id;
    return 0;
}

int sdap_release_sl_mapping(struct sdap_entity *e, uint8_t pqfi) {
    if (!e || pqfi > SDAP_QFI_MAX) return -EINVAL;
    e->sl_map[pqfi].valid = 0;
    return 0;
}

int sdap_release_sl_drb(struct sdap_entity *e, uint8_t sl_drb_id) {
    if (!e) return -EINVAL;
    /* §5.5.2: remove all PC5 QoS flow → SL-DRB mappings that used it. */
    for (uint32_t q = 0; q < SDAP_QFI_COUNT; q++) {
        if (e->sl_map[q].valid && e->sl_map[q].drb_id == sl_drb_id) {
            e->sl_map[q].valid = 0;
        }
    }
    for (uint8_t i = 0; i < e->cfg.n_drbs; i++) {
        if (e->cfg.drbs[i].drb_id == sl_drb_id) {
            if (i + 1u < e->cfg.n_drbs) {
                memmove(&e->cfg.drbs[i], &e->cfg.drbs[i+1],
                        (e->cfg.n_drbs - i - 1u) * sizeof(e->cfg.drbs[0]));
            }
            e->cfg.n_drbs--;
            break;
        }
    }
    return 0;
}

int sdap_lookup_ul_mapping(const struct sdap_entity *e, uint8_t qfi,
                           uint8_t *drb_id_out)
{
    if (!e || qfi > SDAP_QFI_MAX || !drb_id_out) return -EINVAL;
    if (e->ul_map[qfi].valid) {
        *drb_id_out = e->ul_map[qfi].drb_id;
        return 0;
    }
    int def = default_drb(e);
    if (def < 0) return -ENOENT;
    *drb_id_out = (uint8_t)def;
    return 0;
}

int sdap_lookup_reflective(const struct sdap_entity *e, uint8_t qfi,
                           uint8_t *drb_id_out)
{
    if (!e || qfi > SDAP_QFI_MAX || !drb_id_out) return -EINVAL;
    if (!e->dl_reflective[qfi].valid) return -ENOENT;
    *drb_id_out = e->dl_reflective[qfi].drb_id;
    return 0;
}

int sdap_reflective_snapshot(const struct sdap_entity *e,
                             uint8_t *out_qfi, uint8_t *out_drb,
                             uint32_t cap, uint32_t *out_count)
{
    if (!e || !out_qfi || !out_drb || !out_count) return -EINVAL;
    uint32_t n = 0;
    for (uint8_t q = 0; q <= SDAP_QFI_MAX; q++) {
        if (!e->dl_reflective[q].valid) continue;
        if (n >= cap) break;
        out_qfi[n] = q;
        out_drb[n] = e->dl_reflective[q].drb_id;
        n++;
    }
    *out_count = n;
    return 0;
}

/* ─── §5.2.1 UL TX ───────────────────────────────────────────────── */

int sdap_tx_ul_sdu(struct sdap_entity *e, uint8_t qfi,
                   const uint8_t *sdu, uint32_t sdu_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len,
                   uint8_t *drb_id_out)
{
    if (!e || qfi > SDAP_QFI_MAX || !out || !out_len || !drb_id_out)
        return -EINVAL;

    /* §5.2.1: resolve DRB via stored mapping or default DRB. */
    uint8_t drb_id;
    int rc = sdap_lookup_ul_mapping(e, qfi, &drb_id);
    if (rc != 0) return rc;  /* NOTE 1: behavior undefined → refuse */
    const struct sdap_drb_cfg *d = drb_find(e, drb_id);
    if (!d) return -ENOENT;
    *drb_id_out = drb_id;

    /* §5.2.1: UL SDAP header per §6.2.2.3 when configured; else §6.2.2.1. */
    if (d->ul_sdap_header) {
        return sdap_ul_encode(qfi, sdu, sdu_len, out, cap, out_len);
    }
    return sdap_no_header_encode(sdu, sdu_len, out, cap, out_len);
}

/* ─── §5.2.2 DL RX ──────────────────────────────────────────────── */

int sdap_rx_dl_pdu(struct sdap_entity *e, uint8_t drb_id, int is_mrb,
                   const uint8_t *pdu, uint32_t len,
                   const uint8_t **sdu_out, uint32_t *sdu_len,
                   uint8_t *endm_out, uint32_t endm_cap,
                   uint32_t *endm_out_len, uint8_t *endm_drb_out)
{
    if (!e || !pdu || !sdu_out || !sdu_len) return -EINVAL;
    if (endm_out_len) *endm_out_len = 0;
    if (endm_drb_out) *endm_drb_out = 0;

    /* §5.2.2 first bullet: MRB uses §6.2.2.1 (no header). */
    if (is_mrb) {
        *sdu_out = pdu;
        *sdu_len = len;
        return 0;
    }

    const struct sdap_drb_cfg *d = drb_find(e, drb_id);
    if (!d) return -ENOENT;

    if (!d->dl_sdap_header) {
        /* §5.2.2 else-branch: no DL header → §6.2.2.1. */
        *sdu_out = pdu;
        *sdu_len = len;
        return 0;
    }

    /* §6.2.2.2 decode. */
    int rdi, rqi; uint8_t qfi;
    int rc = sdap_dl_decode(pdu, len, &rdi, &rqi, &qfi, sdu_out, sdu_len);
    if (rc != 0) return rc;

    /* §5.3.2 reflective mapping BEFORE §5.4 RQI handling (spec order).
     * When the DRB of this DL PDU differs from the currently-stored UL
     * rule, emit an end-marker on the previously-mapped DRB (if it has
     * UL SDAP header) and then update the UL rule. */
    if (rdi) {
        /* Always refresh the DL-observed reflective rule record. */
        e->dl_reflective[qfi].valid  = 1;
        e->dl_reflective[qfi].drb_id = drb_id;
        uint32_t tmp_len = 0;
        uint8_t  tmp_drb = 0;
        uint32_t cap  = endm_out ? endm_cap : 0u;
        uint8_t *slot = endm_out ? endm_out : NULL;
        (void)set_ul_mapping_core(e, qfi, drb_id,
                                  slot, cap, &tmp_len, &tmp_drb);
        if (endm_out_len)  *endm_out_len = tmp_len;
        if (endm_drb_out)  *endm_drb_out = tmp_drb;
    }

    /* §5.4 RQI handling. */
    if (rqi && e->rqi_cb) e->rqi_cb(e->rqi_user, qfi);
    return 0;
}

/* ─── §5.2.3 SL TX ─────────────────────────────────────────────── */

int sdap_tx_sl_sdu(struct sdap_entity *e, uint8_t pqfi,
                   uint8_t default_sl_drb_id,
                   const uint8_t *sdu, uint32_t sdu_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len,
                   uint8_t *sl_drb_id_out)
{
    if (!e || pqfi > SDAP_QFI_MAX || !out || !out_len) return -EINVAL;
    if (!e->cfg.sidelink) return -ENOTSUP;
    if (sl_drb_id_out) *sl_drb_id_out = 0;

    /* §6.2: groupcast/broadcast → only §6.2.2.1 (no header) is
     * supported. */
    if (e->cfg.sidelink_groupcast) {
        if (sl_drb_id_out) *sl_drb_id_out = default_sl_drb_id;
        return sdap_no_header_encode(sdu, sdu_len, out, cap, out_len);
    }

    /* §5.2.3 unicast: resolve SL-DRB via stored PC5 mapping rule
     * (§5.5). Only fall back to the caller-supplied default when no
     * rule is stored AND the caller passes a non-zero default. */
    uint8_t sl_drb;
    if (e->sl_map[pqfi].valid) {
        sl_drb = e->sl_map[pqfi].drb_id;
    } else if (default_sl_drb_id != 0 && drb_find(e, default_sl_drb_id)) {
        sl_drb = default_sl_drb_id;
    } else {
        return -ENOENT; /* no rule, no default — refuse. */
    }
    if (sl_drb_id_out) *sl_drb_id_out = sl_drb;

    const struct sdap_drb_cfg *d = drb_find(e, sl_drb);
    if (sl_hdr_present(d)) {
        return sdap_sl_encode(pqfi, sdu, sdu_len, out, cap, out_len);
    }
    return sdap_no_header_encode(sdu, sdu_len, out, cap, out_len);
}

/* ─── §5.2.4 SL RX ─────────────────────────────────────────────── */

int sdap_rx_sl_pdu(struct sdap_entity *e, uint8_t sl_drb_id,
                   const uint8_t *pdu, uint32_t len,
                   const uint8_t **sdu_out, uint32_t *sdu_len,
                   uint8_t *pqfi_out)
{
    if (!e || !pdu || !sdu_out || !sdu_len) return -EINVAL;
    if (!e->cfg.sidelink) return -ENOTSUP;
    if (pqfi_out) *pqfi_out = 0;

    if (e->cfg.sidelink_groupcast) {
        /* §6.2.2.1 — entire PDU is SDU; no PQFI in the wire. */
        *sdu_out = pdu; *sdu_len = len;
        return 0;
    }
    const struct sdap_drb_cfg *d = drb_find(e, sl_drb_id);
    if (sl_hdr_present(d)) {
        uint8_t pqfi;
        int rc = sdap_sl_decode_data(pdu, len, &pqfi, sdu_out, sdu_len);
        if (rc != 0) return rc;
        if (pqfi_out) *pqfi_out = pqfi;
        return 0;
    }
    *sdu_out = pdu; *sdu_len = len;
    return 0;
}
