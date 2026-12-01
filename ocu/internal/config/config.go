// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package config — typed O-CU configuration shared by ocu-cp and
// ocu-up. Sub-types group by interface; each component reads its
// slice at boot.
//
// Precedence (highest to lowest):
//
//  1. CLI flag overrides (Config.ApplyFlags).
//  2. Environment variables (OCU_* / GNB_*).
//  3. YAML file passed via --config / OCU_CONFIG.
//
// Required deployment policy has no built-in fallback: omitted values remain
// zero and ValidateCP or ValidateUP rejects them before startup.
package config

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
	"gopkg.in/yaml.v3"

	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	ocue2ap "github.com/mmt/mmt-studio-gnb/ocu/internal/e2ap"
	ocuf1ap "github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/ngap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

// Protocol-package configs are the source of truth — alias them so
// ocu-cp/ocu-up don't need to import both packages for the same shape.
type (
	NGAPConfig = ngap.Config
	XnAPConfig = xnap.Config
	E1APConfig = e1ap.Config
	F1APConfig = ocuf1ap.Config
	E2APConfig = ocue2ap.Config
)

// Config is the root shape. Sub-types are intentionally narrow — each
// fills in as its protocol package matures.
//
// The RAN configuration is the O1 datastore (o1scope.go): the identity
// fields tagged `yaml:"-"` are read from the TS 28.541 objects and the
// `o1section` fields from the vendor augmentation containers
// (ApplyO1Datastore). The startup document carries only what the process
// needs before its NETCONF server exists.
type Config struct {
	// GlobalGNBID is "<mccmnc>/<gnb-id>/<bit-length>", composed from the
	// GNBCUCPFunction (pLMNId, gNBId, gNBIdLength) or GNBCUUPFunction
	// (pLMNInfoList, gNBId, gNBIdLength) attributes.
	GlobalGNBID string `yaml:"-"`
	// Logging policy is entirely supplied by local configuration.
	LogLevel        string            `yaml:"log_level"`
	LogFormat       string            `yaml:"log_format"`
	LogModuleLevels map[string]string `yaml:"log_module_levels"`
	// LogFile is the explicitly configured rotating-log path.
	LogFile string `yaml:"log_file"`
	// Log rotation sizing is local deployment policy and has no implicit value.
	LogFileMaxBytes   int64 `yaml:"log_file_max_bytes"`
	LogFileMaxBackups int   `yaml:"log_file_max_backups"`
	// LogRingEntries is bounded local diagnostic history and must be chosen
	// explicitly by the deployment.
	LogRingEntries int                  `yaml:"log_ring_entries"`
	Diagnostics    runobs.CaptureConfig `yaml:"diagnostics"`

	NGAP NGAPConfig `yaml:"ngap"`
	XnAP XnAPConfig `yaml:"xnap"`
	F1AP F1APConfig `yaml:"f1ap"`
	E1AP E1APConfig `yaml:"e1ap"`
	E2AP E2APConfig `yaml:"e2ap"`
	GTPU GTPUConfig `yaml:"gtpu"`
	OAM  OAMConfig  `yaml:"oam"`
	// RRC keeps the local FSM queue capacity; the procedure guard timers
	// are RRCTimers.
	RRC     rrc.TimerConfig `yaml:"rrc"`
	Runtime RuntimeConfig   `yaml:"runtime"`

	// O1-managed sections (vendor-mmt-ocu-extension.yang).
	RRCTimers    RRCProcedureTimers    `yaml:"-" o1section:"rrc_timers"`
	Orchestrator OrchestratorConfig    `yaml:"-" o1section:"orchestrator"`
	NGSetup      NGSetupPolicy         `yaml:"-" o1section:"ng_setup"`
	Mobility     MobilityPolicyConfig  `yaml:"-" o1section:"mobility"`
	E1Setup      E1SetupPolicy         `yaml:"-" o1section:"e1_setup"`
	UserPlane    UserPlanePolicyConfig `yaml:"-" o1section:"user_plane"`
}

// RuntimeConfig contains process cadence that is deployment policy rather
// than a 3GPP wire value.
type RuntimeConfig struct {
	CUUPCmdRingSlots                  uint32 `yaml:"cu_up_cmd_ring_slots"`
	CUUPEventRingSlots                uint32 `yaml:"cu_up_event_ring_slots"`
	CUUPDLInRingSlots                 uint32 `yaml:"cu_up_dl_in_ring_slots"`
	CUUPULOutRingSlots                uint32 `yaml:"cu_up_ul_out_ring_slots"`
	CUUPF1URxRingSlots                uint32 `yaml:"cu_up_f1u_rx_ring_slots"`
	CUUPN3RxRingSlots                 uint32 `yaml:"cu_up_n3_rx_ring_slots"`
	CUUPRingSlotBytes                 uint32 `yaml:"cu_up_ring_slot_bytes"`
	CUUPMaxUserPlaneSDUBytes          uint32 `yaml:"cu_up_max_user_plane_sdu_bytes"`
	CUUPTEIDTableEntries              uint32 `yaml:"cu_up_teid_table_entries"`
	CUUPTEIDAllocationAttempts        uint32 `yaml:"cu_up_teid_allocation_attempts"`
	CUUPPDCPTXSlots                   uint32 `yaml:"cu_up_pdcp_tx_slots"`
	CUUPPDCPRXSlots                   uint32 `yaml:"cu_up_pdcp_rx_slots"`
	CUUPPDCPControlBitmapBytes        uint32 `yaml:"cu_up_pdcp_control_bitmap_bytes"`
	CUUPPDCPCodecScratchOverheadBytes uint32 `yaml:"cu_up_pdcp_codec_scratch_overhead_bytes"`
	CUUPL2DeliveryBatch               uint32 `yaml:"cu_up_l2_delivery_batch"`
	CUUPL2IdleNanoseconds             uint32 `yaml:"cu_up_l2_idle_nanoseconds"`
	CUUPGTPUDatagramBytes             uint32 `yaml:"cu_up_gtpu_datagram_bytes"`
	CUUPSDAPMaxDRBsPerSession         uint32 `yaml:"cu_up_sdap_max_drbs_per_session"`
	CUUPPDCPMaxEntitiesPerUE          uint32 `yaml:"cu_up_pdcp_max_entities_per_ue"`
	CUUPSDAPMaxSessionsPerUE          uint32 `yaml:"cu_up_sdap_max_sessions_per_ue"`
}

// Packed C command ABI overhead. These are structure sizes, not policy
// defaults; gnb_up_init validates the same relation at the ABI boundary.
const (
	cuUPRingLengthPrefixBytes  = uint32(4)
	cuUPDLSDUHeaderBytes       = uint32(12)
	cuUPLargestFixedCommandLen = uint32(72)
	// Checked-in TS 38.323 v19.1.0 clause 4.3.1:
	// "The maximum supported size of a PDCP SDU is 9000 bytes."
	cuUPPDCPMaxSupportedSDUBytes = uint32(9000)
)

// OrchestratorConfig is the O-CU-CP bearer, security and admission
// policy. TS 38.331 and TS 33.501 define the procedures and algorithms;
// they do not choose this deployment's preference ordering or admission
// budgets. Read once when the orchestrator starts.
type OrchestratorConfig struct {
	// UPIntegrityProtection is the user-plane integrity policy conveyed on E1 (TS 38.413 clause 9.3.1.27 Security Indication): required, preferred or not-needed.
	UPIntegrityProtection string `yaml:"up_integrity_protection" o1enum:"required,preferred,not-needed"`
	// UPConfidentialityProtection is the user-plane confidentiality policy conveyed on E1: required, preferred or not-needed.
	UPConfidentialityProtection string `yaml:"up_confidentiality_protection" o1enum:"required,preferred,not-needed"`
	// CipheringAlgorithmPriority orders the NR ciphering algorithms of TS 33.501 (nea0, nea2) by preference; the first one the UE supports is selected.
	CipheringAlgorithmPriority []string `yaml:"ciphering_algorithm_priority"`
	// IntegrityAlgorithmPriority orders the NR integrity algorithms of TS 33.501 (nia2) by preference.
	IntegrityAlgorithmPriority []string `yaml:"integrity_algorithm_priority"`
	// E1ActivityNotificationLevel is the Activity Notification Level IE of the E1 Bearer Context Setup (TS 37.483 clause 9.3.1.41): drb, pdu-session or ue.
	E1ActivityNotificationLevel string `yaml:"e1_activity_notification_level" o1enum:"drb,pdu-session,ue"`
	// PDCPSNSizeUL is the uplink PDCP sequence number length of every DRB (TS 38.331 PDCP-Config pdcp-SN-SizeUL): 12 or 18.
	PDCPSNSizeUL uint8 `yaml:"pdcp_sn_size_ul"`
	// PDCPSNSizeDL is the downlink PDCP sequence number length of every DRB (TS 38.331 PDCP-Config pdcp-SN-SizeDL): 12 or 18.
	PDCPSNSizeDL uint8 `yaml:"pdcp_sn_size_dl"`
	// PDCPDiscardTimerMS is the PDCP discardTimer of every DRB (TS 38.331 PDCP-Config) in milliseconds, non-zero.
	PDCPDiscardTimerMS uint32 `yaml:"pdcp_discard_timer_ms"`
	// PDCPTReorderingMS is the PDCP t-Reordering of every DRB (TS 38.331 PDCP-Config) in milliseconds.
	PDCPTReorderingMS uint32 `yaml:"pdcp_t_reordering_ms"`
	// RLCMode is the RLC entity mode of every DRB (TS 38.331 RLC-Config): am or um-bidirectional. A 5QI identifies standardized QoS characteristics; it does not select the mode.
	RLCMode string `yaml:"rlc_mode" o1enum:"am,um-bidirectional"`
	// PDCPDuplication arms PDCP duplication on every DRB (TS 38.331 PDCP-Config moreThanOneRLC); a 5QI does not authorize it.
	PDCPDuplication *bool `yaml:"pdcp_duplication"`
	// SDAPHeaderUL is sdap-HeaderUL of every DRB (TS 38.331 SDAP-Config): present or absent.
	SDAPHeaderUL string `yaml:"sdap_header_ul" o1enum:"present,absent"`
	// SDAPHeaderDL is sdap-HeaderDL of every DRB (TS 38.331 SDAP-Config): present or absent.
	SDAPHeaderDL string `yaml:"sdap_header_dl" o1enum:"present,absent"`
	// RejectUnknownSlices rejects a PDU session whose S-NSSAI has no entry in sliceBudgets (cause SliceNotConfigured) instead of admitting it without a budget.
	RejectUnknownSlices *bool `yaml:"reject_unknown_slices"`
	// SliceBudgets are the absolute admission budgets per S-NSSAI the O-CU-CP admits against; at least one. RRMPolicyRatio entries express percentage shares of a resource pool and cannot state these absolute ceilings.
	SliceBudgets []SliceBudgetConfig `yaml:"slice_budgets"`
}

// SliceBudgetConfig is one explicitly configured S-NSSAI admission budget.
// Every dimension has either a numeric ceiling (where zero means zero
// capacity) or an explicit entry in Unlimited; omission is rejected.
type SliceBudgetConfig struct {
	// SST is the Slice/Service Type of the S-NSSAI, non-zero.
	SST uint8 `yaml:"sst"`
	// SD is the Slice Differentiator as a number (000000..FFFFFE); absent for an SD-less slice (TS 23.003 clause 28.4.2).
	SD *uint32 `yaml:"sd" optional:"true"`
	// MaxUEs is the UE ceiling; absent when ues is listed in unlimited.
	MaxUEs *int32 `yaml:"max_ues" optional:"true"`
	// MaxBearers is the DRB ceiling; absent when bearers is listed in unlimited.
	MaxBearers *int32 `yaml:"max_bearers" optional:"true"`
	// MaxFlows is the QoS flow ceiling; absent when flows is listed in unlimited.
	MaxFlows *int32 `yaml:"max_flows" optional:"true"`
	// MaxPRBs is the PRB ceiling; absent when prbs is listed in unlimited.
	MaxPRBs *int32 `yaml:"max_prbs" optional:"true"`
	// MaxGBRDLKbps is the downlink GBR ceiling in kbit/s; absent when gbr_dl is listed in unlimited.
	MaxGBRDLKbps *int64 `yaml:"max_gbr_dl_kbps" optional:"true"`
	// MaxGBRULKbps is the uplink GBR ceiling in kbit/s; absent when gbr_ul is listed in unlimited.
	MaxGBRULKbps *int64 `yaml:"max_gbr_ul_kbps" optional:"true"`
	// Unlimited names dimensions that intentionally have no ceiling (ues, bearers, flows, prbs, gbr_dl, gbr_ul). Each dimension must appear here or have an explicit numeric max.
	Unlimited []string `yaml:"unlimited"`
}

// GTPUConfig — user-plane GTP-U bind for F1-U (toward DU) and N3
// (toward UPF). The user-plane I/O lives entirely in C; this struct
// just carries the bind parameters Go forwards into the C library.
type GTPUConfig struct {
	// F1UBindAddr is the local GTP-U bind for F1-U traffic to/from DU(s).
	// A non-empty endpoint must include an explicit port.
	F1UBindAddr string `yaml:"f1u_bind_addr"`
	F1UPeerPort uint16 `yaml:"f1u_peer_port"`
	// N3BindAddr is the local GTP-U bind for N3 traffic to/from the UPF.
	// A non-empty endpoint must include an explicit port.
	N3BindAddr string `yaml:"n3_bind_addr"`
	// N3PeerPort is the UDP destination port used with each UPF address
	// negotiated through NGAP/E1. It is transport policy only; the remote
	// address and TEID always come from signalling.
	N3PeerPort uint16 `yaml:"n3_peer_port"`
	// KeepaliveEnabled is pointer-backed so omission cannot silently mean
	// disabled. Poll cadence is local-only; EchoPeriodMS is the on-wire
	// per-path cadence. The checked-in TS 29.281 clause 7.2.1 requires at
	// least 60 seconds between Echo Requests on one path.
	KeepaliveEnabled      *bool  `yaml:"keepalive_enabled"`
	KeepalivePollMS       uint32 `yaml:"keepalive_poll_ms"`
	KeepaliveEchoPeriodMS uint32 `yaml:"keepalive_echo_period_ms"`
	// KeepaliveMissThreshold is local policy: TS 29.281 specifies Echo
	// handling but does not select when this deployment declares a path down.
	KeepaliveMissThreshold uint32 `yaml:"keepalive_miss_threshold"`
	KeepaliveMaxPeers      uint32 `yaml:"keepalive_max_peers"`
}

// OAMConfig — O1.
type OAMConfig struct {
	NodeName        string `yaml:"node_name"`
	VendorName      string `yaml:"vendor_name"`
	NETCONFEnable   bool   `yaml:"netconf_enable"`
	NETCONFBindAddr string `yaml:"netconf_bind"`
	// NETCONFStorePath persists the NETCONF running tier on every
	// Commit. Empty disables persistence.
	NETCONFStorePath                string        `yaml:"netconf_store_path"`
	NETCONFHostKeyPath              string        `yaml:"netconf_host_key_path"`
	NETCONFUsersFile                string        `yaml:"netconf_users_file"`
	NETCONFAcceptRetryDelay         time.Duration `yaml:"netconf_accept_retry_delay"`
	NETCONFNotificationQueueEntries int           `yaml:"netconf_notification_queue_entries"`
	// Registration is the O-RAN WG10 notifyO1Registration policy: once the
	// NETCONF listener is up the CU announces itself to the SMO's
	// notificationRecipientAddress (libs/o1registration).
	Registration o1registration.SenderConfig `yaml:"registration"`
	// VES is the outbound VES Event Listener client config. Forwards
	// FM alarms + periodic PM samples to the SMO collector. The explicit
	// enable field owns whether the client starts.
	VES VESConfig `yaml:"ves"`
	// RESTBindAddr — REST sibling to the NETCONF surface. GET /cm,
	// /counters, /healthz for HTTP-only consumers (vendor SDKs,
	// scripts). The explicit enable field owns the listener.
	RESTBindAddr          string        `yaml:"rest_bind"`
	RESTEnable            bool          `yaml:"rest_enable"`
	RESTReadHeaderTimeout time.Duration `yaml:"rest_read_header_timeout"`
	RESTReadTimeout       time.Duration `yaml:"rest_read_timeout"`
	RESTWriteTimeout      time.Duration `yaml:"rest_write_timeout"`
	RESTIdleTimeout       time.Duration `yaml:"rest_idle_timeout"`
	RESTShutdownTimeout   time.Duration `yaml:"rest_shutdown_timeout"`
	// DashBindAddr — vendor HTML dashboard (mirror of ODU's :5080
	// pattern). Pages: overview, counters, alarms. JSON APIs at
	// /api/healthz, /api/counters, /api/alarms.
	DashBindAddr          string               `yaml:"dash_bind"`
	DashEnable            bool                 `yaml:"dash_enable"`
	DashReadHeaderTimeout time.Duration        `yaml:"dash_read_header_timeout"`
	DashReadTimeout       time.Duration        `yaml:"dash_read_timeout"`
	DashWriteTimeout      time.Duration        `yaml:"dash_write_timeout"`
	DashIdleTimeout       time.Duration        `yaml:"dash_idle_timeout"`
	DashShutdownTimeout   time.Duration        `yaml:"dash_shutdown_timeout"`
	DashLogDefaultEntries int                  `yaml:"dash_log_default_entries"`
	DashLogMaxEntries     int                  `yaml:"dash_log_max_entries"`
	LocalConfig           configconsole.Policy `yaml:"local_config"`
	// PM — TS 28.532 measurement file writer. Enable explicitly to emit
	// gzip PM files per configured granularity period.
	PM PMFileConfig `yaml:"pm"`
}

// PMFileConfig mirrors oam.PMConfig at the config layer (importing oam
// would cycle). Mapped to oam.PMConfig in main.
type PMFileConfig struct {
	Enable         bool   `yaml:"enable"`
	OutputDir      string `yaml:"output_dir"`
	GranularitySec int    `yaml:"granularity_sec"`
}

// VESConfig mirrors oam.VESConfig at the config layer so the YAML
// shape stays close to the wire. Duplicated here because importing
// oam would create a cycle (oam imports netconf which imports this).
type VESConfig struct {
	Enable                    bool          `yaml:"enable"`
	URL                       string        `yaml:"url"`
	BearerToken               string        `yaml:"bearer_token"`
	HTTPTimeout               time.Duration `yaml:"http_timeout"`
	AlarmQueueEntries         int           `yaml:"alarm_queue_entries"`
	MeasurementEventType      string        `yaml:"measurement_event_type"`
	SliceMeasurementEventType string        `yaml:"slice_measurement_event_type"`
	// PublishPeriodSec is how often the publisher loop scrapes counters
	// and POSTs a PM sample; enabled VES requires a positive value.
	PublishPeriodSec int `yaml:"publish_period_sec"`
}

// Default returns a Config with safe zero values.
func Default() Config { return Config{} }

// ValidateCP rejects missing deployment policy before O-CU-CP startup.
func (cfg Config) ValidateCP() error {
	if err := cfg.validateCommon(); err != nil {
		return err
	}
	if err := cfg.RRC.Validate(); err != nil {
		return fmt.Errorf("config: rrc: %w", err)
	}
	for name, ms := range map[string]uint32{
		"t300_guard_ms": cfg.RRCTimers.T300GuardMs, "t301_guard_ms": cfg.RRCTimers.T301GuardMs,
		"t304_guard_ms": cfg.RRCTimers.T304GuardMs, "t319_guard_ms": cfg.RRCTimers.T319GuardMs,
	} {
		if ms == 0 {
			return fmt.Errorf("config: mmtRrcProcedureTimers.%s must be non-zero", name)
		}
	}
	if _, err := enumIndex(NGSetupPolicy{}, "PagingDRX", cfg.NGSetup.PagingDRX); err != nil {
		return fmt.Errorf("config: mmtNgSetupPolicy.paging_drx: %w", err)
	}
	if len(cfg.NGSetup.TAs) == 0 {
		return fmt.Errorf("config: mmtNgSetupPolicy.tas must carry at least one tracking area")
	}
	if cfg.Mobility.CHOCandidateTTLMs == 0 {
		return fmt.Errorf("config: mmtMobilityPolicy.cho_candidate_ttl_ms must be non-zero")
	}
	if _, err := enumIndex(MobilityPolicyConfig{}, "RANPagingCycle", cfg.Mobility.RANPagingCycle); err != nil {
		return fmt.Errorf("config: mmtMobilityPolicy.ran_paging_cycle: %w", err)
	}
	for name, validate := range map[string]func() error{
		"ngap": cfg.NGAP.Validate, "xnap": cfg.XnAP.Validate,
		"f1ap": cfg.F1AP.Validate, "e1ap": cfg.E1AP.Validate,
	} {
		if err := validate(); err != nil {
			return fmt.Errorf("config: %s: %w", name, err)
		}
	}
	if cfg.E2AP.Enable {
		if err := cfg.E2AP.Validate(); err != nil {
			return fmt.Errorf("config: e2ap: %w", err)
		}
	}
	for name, value := range map[string]string{
		"up_integrity_protection":       cfg.Orchestrator.UPIntegrityProtection,
		"up_confidentiality_protection": cfg.Orchestrator.UPConfidentialityProtection,
	} {
		switch value {
		case "required", "preferred", "not-needed":
		default:
			return fmt.Errorf("config: orchestrator.%s must be required, preferred, or not-needed", name)
		}
	}
	if err := validateAlgorithmPriority(
		cfg.Orchestrator.CipheringAlgorithmPriority,
		cfg.Orchestrator.IntegrityAlgorithmPriority,
	); err != nil {
		return fmt.Errorf("config: orchestrator: %w", err)
	}
	if cfg.Orchestrator.E1ActivityNotificationLevel != "drb" && cfg.Orchestrator.E1ActivityNotificationLevel != "pdu-session" && cfg.Orchestrator.E1ActivityNotificationLevel != "ue" {
		return fmt.Errorf("config: orchestrator.e1_activity_notification_level must be drb, pdu-session, or ue")
	}
	if cfg.Orchestrator.PDCPSNSizeUL != 12 && cfg.Orchestrator.PDCPSNSizeUL != 18 {
		return fmt.Errorf("config: orchestrator.pdcp_sn_size_ul must be 12 or 18")
	}
	if cfg.Orchestrator.PDCPSNSizeDL != 12 && cfg.Orchestrator.PDCPSNSizeDL != 18 {
		return fmt.Errorf("config: orchestrator.pdcp_sn_size_dl must be 12 or 18")
	}
	if cfg.Orchestrator.PDCPDiscardTimerMS == 0 {
		return fmt.Errorf("config: orchestrator.pdcp_discard_timer_ms is required")
	}
	if cfg.Orchestrator.RLCMode != "am" && cfg.Orchestrator.RLCMode != "um-bidirectional" {
		return fmt.Errorf("config: orchestrator.rlc_mode must be am or um-bidirectional")
	}
	if cfg.Orchestrator.PDCPDuplication == nil {
		return fmt.Errorf("config: orchestrator.pdcp_duplication is required")
	}
	for name, value := range map[string]string{"sdap_header_ul": cfg.Orchestrator.SDAPHeaderUL, "sdap_header_dl": cfg.Orchestrator.SDAPHeaderDL} {
		if value != "present" && value != "absent" {
			return fmt.Errorf("config: orchestrator.%s must be present or absent", name)
		}
	}
	if cfg.Orchestrator.RejectUnknownSlices == nil {
		return fmt.Errorf("config: orchestrator.reject_unknown_slices is required")
	}
	if len(cfg.Orchestrator.SliceBudgets) == 0 {
		return fmt.Errorf("config: orchestrator.slice_budgets must not be empty")
	}
	type sliceBudgetKey struct {
		sst       uint8
		sd        uint32
		sdPresent bool
	}
	seen := make(map[sliceBudgetKey]struct{}, len(cfg.Orchestrator.SliceBudgets))
	for i, b := range cfg.Orchestrator.SliceBudgets {
		if b.SST == 0 {
			return fmt.Errorf("config: orchestrator.slice_budgets[%d].sst must be non-zero", i)
		}
		if b.SD != nil && *b.SD >= 0xFFFFFF {
			return fmt.Errorf("config: orchestrator.slice_budgets[%d].sd must be 000000..FFFFFE; omit sd instead of using reserved FFFFFF per local TS 23.003 v19.7.0 clause 28.4.2", i)
		}
		unlimited := make(map[string]bool, len(b.Unlimited))
		for _, raw := range b.Unlimited {
			name := strings.ToLower(strings.TrimSpace(raw))
			switch name {
			case "ues", "bearers", "flows", "prbs", "gbr_dl", "gbr_ul":
			default:
				return fmt.Errorf("config: orchestrator.slice_budgets[%d].unlimited contains unknown dimension %q", i, raw)
			}
			if unlimited[name] {
				return fmt.Errorf("config: orchestrator.slice_budgets[%d].unlimited repeats %q", i, name)
			}
			unlimited[name] = true
		}
		limits := []struct {
			name string
			set  bool
			neg  bool
		}{
			{"ues", b.MaxUEs != nil, b.MaxUEs != nil && *b.MaxUEs < 0},
			{"bearers", b.MaxBearers != nil, b.MaxBearers != nil && *b.MaxBearers < 0},
			{"flows", b.MaxFlows != nil, b.MaxFlows != nil && *b.MaxFlows < 0},
			{"prbs", b.MaxPRBs != nil, b.MaxPRBs != nil && *b.MaxPRBs < 0},
			{"gbr_dl", b.MaxGBRDLKbps != nil, b.MaxGBRDLKbps != nil && *b.MaxGBRDLKbps < 0},
			{"gbr_ul", b.MaxGBRULKbps != nil, b.MaxGBRULKbps != nil && *b.MaxGBRULKbps < 0},
		}
		for _, limit := range limits {
			if limit.neg || limit.set == unlimited[limit.name] {
				return fmt.Errorf("config: orchestrator.slice_budgets[%d] dimension %s requires exactly one non-negative max value or an explicit unlimited entry", i, limit.name)
			}
		}
		var sd uint32
		if b.SD != nil {
			sd = *b.SD
		}
		if err := (slicepkg.Key{SST: b.SST, SD: sd, SDPresent: b.SD != nil}).Validate(); err != nil {
			return fmt.Errorf("config: orchestrator.slice_budgets[%d]: %w", i, err)
		}
		key := sliceBudgetKey{sst: b.SST, sd: sd, sdPresent: b.SD != nil}
		if _, ok := seen[key]; ok {
			return fmt.Errorf("config: duplicate slice budget sst=%d sd_present=%t sd=%06x", b.SST, b.SD != nil, sd)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// validateAlgorithmPriority checks both the local YAML shape and the
// algorithms implemented by this build without importing the orchestrator
// (and its platform-specific PDCP implementation). NEA1/NEA3 and NIA1/NIA3
// have wire identities but no data-path implementation here, so accepting
// them would allow an operator policy the CU cannot enforce.
func validateAlgorithmPriority(ciphering, integrity []string) error {
	if err := validateNames("ciphering", ciphering, map[string]bool{
		"nea0": true, "nea2": true,
	}); err != nil {
		return err
	}
	return validateNames("integrity", integrity, map[string]bool{
		"nia2": true,
	})
}

func validateNames(kind string, names []string, allowed map[string]bool) error {
	if len(names) == 0 {
		return fmt.Errorf("%s algorithm priority must not be empty", kind)
	}
	seen := make(map[string]bool, len(names))
	for _, raw := range names {
		name := strings.ToLower(strings.TrimSpace(raw))
		if !allowed[name] || seen[name] {
			return fmt.Errorf("unsupported or duplicate %s algorithm %q", kind, raw)
		}
		seen[name] = true
	}
	return nil
}

// ValidateUP rejects missing O-CU-UP process policy before startup.
func (cfg Config) ValidateUP() error {
	if err := cfg.validateCommon(); err != nil {
		return err
	}
	if cfg.UserPlane.MaxActiveUEs == 0 || cfg.UserPlane.CounterCheckIntervalS == 0 {
		return fmt.Errorf("config: mmtUserPlanePolicy.max_active_ues and counter_check_interval_s must be non-zero")
	}
	if _, err := enumIndex(E1SetupPolicy{}, "CNSupport", cfg.E1Setup.CNSupport); err != nil {
		return fmt.Errorf("config: mmtE1SetupPolicy.cn_support: %w", err)
	}
	for _, ring := range []struct {
		name  string
		slots uint32
	}{
		{"cu_up_cmd_ring_slots", cfg.Runtime.CUUPCmdRingSlots},
		{"cu_up_event_ring_slots", cfg.Runtime.CUUPEventRingSlots},
		{"cu_up_dl_in_ring_slots", cfg.Runtime.CUUPDLInRingSlots},
		{"cu_up_ul_out_ring_slots", cfg.Runtime.CUUPULOutRingSlots},
		{"cu_up_f1u_rx_ring_slots", cfg.Runtime.CUUPF1URxRingSlots},
		{"cu_up_n3_rx_ring_slots", cfg.Runtime.CUUPN3RxRingSlots},
	} {
		if !powerOfTwo32(ring.slots) {
			return fmt.Errorf("config: runtime.%s must be a non-zero power of two", ring.name)
		}
	}
	if cfg.Runtime.CUUPTEIDTableEntries == 0 {
		return fmt.Errorf("config: runtime.cu_up_teid_table_entries must be positive")
	}
	if cfg.Runtime.CUUPTEIDAllocationAttempts == 0 {
		return fmt.Errorf("config: runtime.cu_up_teid_allocation_attempts must be positive")
	}
	if cfg.Runtime.CUUPPDCPTXSlots == 0 {
		return fmt.Errorf("config: runtime.cu_up_pdcp_tx_slots must be positive")
	}
	if cfg.Runtime.CUUPPDCPRXSlots == 0 {
		return fmt.Errorf("config: runtime.cu_up_pdcp_rx_slots must be positive")
	}
	if cfg.Runtime.CUUPPDCPControlBitmapBytes == 0 ||
		cfg.Runtime.CUUPPDCPControlBitmapBytes > cfg.Runtime.CUUPMaxUserPlaneSDUBytes {
		return fmt.Errorf("config: runtime.cu_up_pdcp_control_bitmap_bytes must be positive and no larger than cu_up_max_user_plane_sdu_bytes")
	}
	if cfg.Runtime.CUUPPDCPCodecScratchOverheadBytes == 0 ||
		cfg.Runtime.CUUPPDCPCodecScratchOverheadBytes > ^uint32(0)-cfg.Runtime.CUUPMaxUserPlaneSDUBytes {
		return fmt.Errorf("config: runtime.cu_up_pdcp_codec_scratch_overhead_bytes must be positive and its sum with cu_up_max_user_plane_sdu_bytes must fit uint32")
	}
	if cfg.Runtime.CUUPL2DeliveryBatch == 0 || cfg.Runtime.CUUPL2DeliveryBatch > cfg.Runtime.CUUPPDCPRXSlots {
		return fmt.Errorf("config: runtime.cu_up_l2_delivery_batch must be positive and no greater than cu_up_pdcp_rx_slots")
	}
	if cfg.Runtime.CUUPL2IdleNanoseconds == 0 || cfg.Runtime.CUUPL2IdleNanoseconds >= 1_000_000_000 {
		return fmt.Errorf("config: runtime.cu_up_l2_idle_nanoseconds must be in 1..999999999")
	}
	if cfg.Runtime.CUUPGTPUDatagramBytes < cfg.Runtime.CUUPMaxUserPlaneSDUBytes {
		return fmt.Errorf("config: runtime.cu_up_gtpu_datagram_bytes must be at least runtime.cu_up_max_user_plane_sdu_bytes; configure additional headroom for the enabled GTP-U extension headers explicitly")
	}
	if cfg.Runtime.CUUPSDAPMaxDRBsPerSession == 0 || cfg.Runtime.CUUPSDAPMaxDRBsPerSession > 29 {
		return fmt.Errorf("config: runtime.cu_up_sdap_max_drbs_per_session must be in 1..29 (TS 38.331 maxDRB)")
	}
	if cfg.Runtime.CUUPPDCPMaxEntitiesPerUE == 0 {
		return fmt.Errorf("config: runtime.cu_up_pdcp_max_entities_per_ue must be greater than zero")
	}
	if cfg.Runtime.CUUPSDAPMaxSessionsPerUE == 0 {
		return fmt.Errorf("config: runtime.cu_up_sdap_max_sessions_per_ue must be greater than zero")
	}
	if cfg.Runtime.CUUPRingSlotBytes <
		cuUPRingLengthPrefixBytes+cuUPLargestFixedCommandLen {
		return fmt.Errorf("config: runtime.cu_up_ring_slot_bytes must hold the ring prefix and every fixed CU-UP command")
	}
	if cfg.Runtime.CUUPMaxUserPlaneSDUBytes == 0 ||
		cfg.Runtime.CUUPMaxUserPlaneSDUBytes > cuUPPDCPMaxSupportedSDUBytes {
		return fmt.Errorf("config: runtime.cu_up_max_user_plane_sdu_bytes must be in 1..9000 per TS 38.323 clause 4.3.1")
	}
	requiredEnvelope := uint64(cuUPRingLengthPrefixBytes) +
		uint64(cuUPDLSDUHeaderBytes) +
		uint64(cfg.Runtime.CUUPMaxUserPlaneSDUBytes)
	if requiredEnvelope > uint64(cfg.Runtime.CUUPRingSlotBytes) {
		return fmt.Errorf("config: runtime.cu_up_max_user_plane_sdu_bytes plus the CU-UP command header and ring prefix exceeds runtime.cu_up_ring_slot_bytes")
	}
	if err := cfg.E1AP.Validate(); err != nil {
		return fmt.Errorf("config: e1ap: %w", err)
	}
	if cfg.E2AP.Enable {
		if err := cfg.E2AP.Validate(); err != nil {
			return fmt.Errorf("config: e2ap: %w", err)
		}
	}
	for name, endpoint := range map[string]string{
		"gtpu.f1u_bind_addr": cfg.GTPU.F1UBindAddr,
		"gtpu.n3_bind_addr":  cfg.GTPU.N3BindAddr,
	} {
		if endpoint != "" {
			if err := validateHostPort(endpoint); err != nil {
				return fmt.Errorf("config: %s: %w", name, err)
			}
		}
	}
	if cfg.GTPU.N3PeerPort == 0 {
		return fmt.Errorf("config: gtpu.n3_peer_port is required")
	}
	if cfg.GTPU.F1UBindAddr != "" && cfg.GTPU.F1UPeerPort == 0 {
		return fmt.Errorf("config: gtpu.f1u_peer_port is required when F1-U is enabled")
	}
	if cfg.GTPU.KeepaliveEnabled == nil {
		return fmt.Errorf("config: gtpu.keepalive_enabled is required")
	}
	if *cfg.GTPU.KeepaliveEnabled {
		if cfg.GTPU.F1UBindAddr == "" && cfg.GTPU.N3BindAddr == "" {
			return fmt.Errorf("config: enabled GTP-U keepalive requires an F1-U or N3 socket")
		}
		if cfg.GTPU.KeepalivePollMS == 0 ||
			cfg.GTPU.KeepaliveEchoPeriodMS < 60_000 ||
			cfg.GTPU.KeepalivePollMS > cfg.GTPU.KeepaliveEchoPeriodMS ||
			cfg.GTPU.KeepaliveMissThreshold == 0 || cfg.GTPU.KeepaliveMaxPeers == 0 {
			return fmt.Errorf("config: enabled GTP-U keepalive requires positive poll, echo period >= 60000 ms, poll <= echo period, positive miss threshold, and positive peer capacity")
		}
	} else if cfg.GTPU.KeepalivePollMS != 0 ||
		cfg.GTPU.KeepaliveEchoPeriodMS != 0 ||
		cfg.GTPU.KeepaliveMissThreshold != 0 || cfg.GTPU.KeepaliveMaxPeers != 0 {
		return fmt.Errorf("config: disabled GTP-U keepalive requires poll, echo period, miss threshold, and peer capacity all zero")
	}
	return nil
}

func powerOfTwo32(v uint32) bool {
	return v != 0 && v&(v-1) == 0
}

func validateHostPort(endpoint string) error {
	host, portText, err := net.SplitHostPort(endpoint)
	if err != nil || strings.TrimSpace(host) == "" {
		return fmt.Errorf("explicit IPv4 host:port is required")
	}
	if ip := net.ParseIP(host); ip == nil || ip.To4() == nil {
		return fmt.Errorf("explicit IPv4 host:port is required")
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return fmt.Errorf("port must be in 1..65535")
	}
	return nil
}

func (cfg Config) validateCommon() error {
	if err := cfg.OAM.Registration.Validate(); err != nil {
		return fmt.Errorf("oam.registration: %w", err)
	}
	if cfg.OAM.Registration.Enable && (!cfg.OAM.NETCONFEnable || !cfg.OAM.DashEnable) {
		return fmt.Errorf("oam.registration.enable requires netconf_enable and dash_enable: they are the O1 endpoint and vendor surfaces it announces")
	}
	if err := validateGlobalGNBID(cfg.GlobalGNBID); err != nil {
		return fmt.Errorf("config: global gNB identity from the O1 datastore: %w", err)
	}
	if !cfg.OAM.NETCONFEnable || strings.TrimSpace(cfg.OAM.NETCONFStorePath) == "" {
		return fmt.Errorf("config: oam.netconf_enable and oam.netconf_store_path are required: the RAN configuration is the O1 datastore")
	}
	switch strings.ToUpper(strings.TrimSpace(cfg.LogLevel)) {
	case "DEBUG", "INFO", "WARN", "WARNING", "ERROR", "OFF":
	default:
		return fmt.Errorf("config: log_level must be DEBUG, INFO, WARN, WARNING, ERROR, or OFF")
	}
	switch strings.ToLower(strings.TrimSpace(cfg.LogFormat)) {
	case "text", "json":
	default:
		return fmt.Errorf("config: log_format must be text or json")
	}
	for module, level := range cfg.LogModuleLevels {
		if strings.TrimSpace(module) == "" {
			return fmt.Errorf("config: log_module_levels contains an empty module name")
		}
		switch strings.ToUpper(strings.TrimSpace(level)) {
		case "DEBUG", "INFO", "WARN", "WARNING", "ERROR", "OFF":
		default:
			return fmt.Errorf("config: log_module_levels.%s has invalid level %q", module, level)
		}
	}
	if err := cfg.Diagnostics.Validate(); err != nil {
		return fmt.Errorf("config: diagnostics: %w", err)
	}
	if strings.TrimSpace(cfg.LogFile) == "" {
		return fmt.Errorf("config: log_file is required")
	}
	if cfg.LogRingEntries <= 0 {
		return fmt.Errorf("config: log_ring_entries must be positive")
	}
	if cfg.LogFileMaxBytes <= 0 {
		return fmt.Errorf("config: log_file_max_bytes must be positive")
	}
	if cfg.LogFileMaxBackups == 0 || cfg.LogFileMaxBackups < -1 {
		return fmt.Errorf("config: log_file_max_backups must be positive or -1")
	}
	if strings.TrimSpace(cfg.OAM.NodeName) == "" || strings.TrimSpace(cfg.OAM.VendorName) == "" {
		return fmt.Errorf("config: oam.node_name and oam.vendor_name are required")
	}
	if cfg.OAM.NETCONFNotificationQueueEntries <= 0 {
		return fmt.Errorf("config: oam.netconf_notification_queue_entries must be explicitly configured and positive")
	}
	if cfg.OAM.NETCONFEnable {
		if strings.TrimSpace(cfg.OAM.NETCONFBindAddr) == "" ||
			strings.TrimSpace(cfg.OAM.NETCONFHostKeyPath) == "" ||
			strings.TrimSpace(cfg.OAM.NETCONFUsersFile) == "" {
			return fmt.Errorf("config: enabled NETCONF requires bind, host-key, and users files")
		}
		if cfg.OAM.NETCONFAcceptRetryDelay <= 0 {
			return fmt.Errorf("config: enabled NETCONF requires positive accept retry policy")
		}
	}
	if cfg.OAM.RESTEnable &&
		(strings.TrimSpace(cfg.OAM.RESTBindAddr) == "" ||
			cfg.OAM.RESTReadHeaderTimeout <= 0 || cfg.OAM.RESTReadTimeout <= 0 ||
			cfg.OAM.RESTWriteTimeout <= 0 || cfg.OAM.RESTIdleTimeout <= 0 ||
			cfg.OAM.RESTShutdownTimeout <= 0) {
		return fmt.Errorf("config: enabled REST requires bind and positive HTTP/shutdown timeouts")
	}
	if cfg.OAM.DashEnable &&
		(strings.TrimSpace(cfg.OAM.DashBindAddr) == "" ||
			cfg.OAM.DashReadHeaderTimeout <= 0 || cfg.OAM.DashReadTimeout <= 0 ||
			cfg.OAM.DashWriteTimeout <= 0 || cfg.OAM.DashIdleTimeout <= 0 ||
			cfg.OAM.DashShutdownTimeout <= 0 || cfg.OAM.DashLogDefaultEntries <= 0 ||
			cfg.OAM.DashLogMaxEntries < cfg.OAM.DashLogDefaultEntries) {
		return fmt.Errorf("config: enabled dashboard requires bind, timeouts, and valid log limits")
	}
	if cfg.OAM.LocalConfig.Enabled {
		if !cfg.OAM.DashEnable {
			return fmt.Errorf("config: oam.local_config requires the dashboard")
		}
		if err := cfg.OAM.LocalConfig.Validate(); err != nil {
			return fmt.Errorf("config: oam.local_config: %w", err)
		}
	}
	if cfg.OAM.PM.Enable &&
		(strings.TrimSpace(cfg.OAM.PM.OutputDir) == "" || cfg.OAM.PM.GranularitySec <= 0) {
		return fmt.Errorf("config: enabled PM requires output_dir and positive granularity_sec")
	}
	if cfg.OAM.VES.Enable &&
		(strings.TrimSpace(cfg.OAM.VES.URL) == "" || cfg.OAM.VES.HTTPTimeout <= 0 ||
			cfg.OAM.VES.PublishPeriodSec <= 0 || cfg.OAM.VES.AlarmQueueEntries <= 0 ||
			strings.TrimSpace(cfg.OAM.VES.MeasurementEventType) == "" ||
			strings.TrimSpace(cfg.OAM.VES.SliceMeasurementEventType) == "") {
		return fmt.Errorf("config: enabled VES requires endpoint, timing, queue, and event types")
	}
	return nil
}

// validateGlobalGNBID mirrors the slash-separated input grammar consumed by
// the checked-in NGAP implementation; every identity component, including
// bit length, must be supplied rather than synthesized.
func validateGlobalGNBID(value string) error {
	parts := strings.Split(strings.TrimSpace(value), "/")
	if len(parts) != 3 {
		return fmt.Errorf("expected <mccmnc>/<gnb-id>/<bit-length>")
	}
	if len(parts[0]) != 5 && len(parts[0]) != 6 {
		return fmt.Errorf("PLMN must contain 5 or 6 decimal digits")
	}
	for _, r := range parts[0] {
		if r < '0' || r > '9' {
			return fmt.Errorf("PLMN must contain 5 or 6 decimal digits")
		}
	}
	if parts[1] == "" {
		return fmt.Errorf("gNB ID is required")
	}
	gnbID, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil {
		return fmt.Errorf("invalid gNB ID %q", parts[1])
	}
	bits, err := strconv.ParseUint(parts[2], 10, 8)
	if err != nil || bits < 22 || bits > 32 {
		return fmt.Errorf("gNB ID bit length must be in 22..32")
	}
	if gnbID >= uint64(1)<<bits {
		return fmt.Errorf("gNB ID %d does not fit in %d bits", gnbID, bits)
	}
	return nil
}

// LoadFile reads `path` as YAML into a Config.
func LoadFile(path string) (Config, error) {
	if strings.TrimSpace(path) == "" {
		return Config{}, fmt.Errorf("config: path is required")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	return Decode(b)
}

// Decode strictly decodes one complete O-CU startup document. The local
// maintenance console invokes the same decoder and role validator on commit.
func Decode(b []byte) (Config, error) {
	cfg := Default()
	decoder := yaml.NewDecoder(bytes.NewReader(b))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return cfg, fmt.Errorf("config: multiple YAML documents are not allowed")
		}
		return cfg, fmt.Errorf("config: trailing data: %w", err)
	}
	return cfg, nil
}

// ApplyEnv layers env overrides on top of cfg.
func (cfg *Config) ApplyEnv() {
	if v := os.Getenv("OCU_NETCONF_BIND"); v != "" {
		cfg.OAM.NETCONFBindAddr = v
	}
	if v := os.Getenv("OCU_NETCONF_STORE_PATH"); v != "" {
		cfg.OAM.NETCONFStorePath = v
	}
	if v := os.Getenv("OCU_F1AP_BIND"); v != "" {
		cfg.F1AP.BindAddr = v
	}
	if v := os.Getenv("OCU_F1U_BIND"); v != "" {
		cfg.GTPU.F1UBindAddr = v
	}
	if v := os.Getenv("OCU_N3_BIND"); v != "" {
		cfg.GTPU.N3BindAddr = v
	}
}

// ApplyFlags binds CLI flags. Returns a post-parse fn (no-op for now;
// kept for parity with odu's config).
func (cfg *Config) ApplyFlags(fs *flag.FlagSet) func() {
	fs.StringVar(&cfg.OAM.NETCONFBindAddr, "netconf-listen",
		cfg.OAM.NETCONFBindAddr, "NETCONF/SSH bind addr")
	fs.StringVar(&cfg.F1AP.BindAddr, "f1ap-bind", cfg.F1AP.BindAddr,
		"F1AP SCTP bind address (ip:port)")
	fs.StringVar(&cfg.GTPU.F1UBindAddr, "f1u-bind", cfg.GTPU.F1UBindAddr,
		"F1-U GTP-U bind address (ip:port)")
	fs.StringVar(&cfg.GTPU.N3BindAddr, "n3-bind", cfg.GTPU.N3BindAddr,
		"N3 GTP-U bind address (ip:port)")
	return func() {}
}

// String renders a one-line summary for boot logs.
func (cfg Config) String() string {
	parts := []string{"gnb-id=" + cfg.GlobalGNBID}
	if cfg.NGAP.Enable {
		parts = append(parts, "ngap="+strings.Join(cfg.NGAP.AMFs, ","))
	}
	if cfg.F1AP.Enable {
		parts = append(parts, "f1ap=listen:"+cfg.F1AP.BindAddr)
	}
	if cfg.E2AP.Enable {
		parts = append(parts, "e2ap="+strings.Join(cfg.E2AP.RIC, ","))
	}
	return strings.Join(parts, " ")
}
