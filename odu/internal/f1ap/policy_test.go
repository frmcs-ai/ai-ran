// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

type policyTestLogger struct{}

func (policyTestLogger) Infof(string, ...any)      {}
func (policyTestLogger) Warnf(string, ...any)      {}
func (policyTestLogger) Errorf(string, ...any)     {}
func (policyTestLogger) Debugf(string, ...any)     {}
func (policyTestLogger) With(...any) logpkg.Logger { return logpkg.Discard() }

func validPolicyConfig() Config {
	measurementOffset := uint16(0)
	dscp := uint8(0)
	measurementCarrier := uint32(623333)
	measurementDuration := uint8(2)
	return Config{
		Enable:    true,
		CU:        []string{"127.0.0.1:38472"},
		GNBDUID:   1,
		GNBDUName: "test-du",
		SCTPPolicy: sctp.ClientRuntimePolicy{
			ServerRuntimePolicy: sctp.ServerRuntimePolicy{
				SCTPReceiveFragmentBytes: 65536,
				SCTPMaxMessageBytes:      4194304,
				SCTPReceiveQueueEntries:  256,
				SCTPSendQueueEntries:     256,
			},
			SCTPDialTimeout:              5 * time.Second,
			SCTPReconnectMin:             250 * time.Millisecond,
			SCTPReconnectMax:             30 * time.Second,
			SCTPReconnectJitterMinFactor: 0.5,
			SCTPReconnectFactor:          2,
			SCTPReconnectResetAfter:      60 * time.Second,
		},
		DSCP:                               &dscp,
		SCTPStreams:                        4,
		ProcTimeoutSecs:                    3,
		SetupMaxRetries:                    23,
		SetupBackoffSecs:                   7,
		RRCVersionEnhanced:                 []uint8{19, 3, 0},
		MeasurementTimingCarrierARFCN:      &measurementCarrier,
		MeasurementTimingOffset:            &measurementOffset,
		MeasurementTimingDurationSubframes: &measurementDuration,
		SetupBackoffMaxSecs:                13,
		SetupMissingTimeToWaitSecs:         11,
		FSMQueueEntries:                    17,
		UEFSMQueueEntries:                  19,
		UECtxSetupTimeoutSecs:              29,
		UECtxModTimeoutSecs:                37,
		UECtxReleaseTimeoutSecs:            41,
		GracefulStopWaitSecs:               43,
	}
}

func TestConfigValidateRejectsMissingF1Policy(t *testing.T) {
	tests := []struct {
		name        string
		want        string
		breakConfig func(*Config)
	}{
		{"enable", "disabled in config", func(c *Config) { c.Enable = false }},
		{"cu", "no CU SCTP endpoint", func(c *Config) { c.CU = nil }},
		{"cu-item", "cu[0]", func(c *Config) { c.CU = []string{" "} }},
		{"sctp-policy", "sctp_receive_fragment_bytes", func(c *Config) { c.SCTPPolicy.SCTPReceiveFragmentBytes = 0 }},
		{"streams-zero", "sctp_streams", func(c *Config) { c.SCTPStreams = 0 }},
		{"streams-one", "sctp_streams", func(c *Config) { c.SCTPStreams = 1 }},
		{"proc-timeout", "proc_timeout_secs", func(c *Config) { c.ProcTimeoutSecs = 0 }},
		{"retries", "setup_max_retries", func(c *Config) { c.SetupMaxRetries = 0 }},
		{"backoff", "setup_backoff_secs", func(c *Config) { c.SetupBackoffSecs = 0 }},
		{"rrc-version", "rrc_version_enhanced", func(c *Config) { c.RRCVersionEnhanced = nil }},
		{"measurement-carrier", "measurement_timing_carrier_arfcn", func(c *Config) { c.MeasurementTimingCarrierARFCN = nil }},
		{"measurement-offset", "measurement_timing_offset", func(c *Config) { c.MeasurementTimingOffset = nil }},
		{"measurement-duration", "measurement_timing_duration_subframes", func(c *Config) { c.MeasurementTimingDurationSubframes = nil }},
		{"backoff-max", "setup_backoff_max_secs", func(c *Config) { c.SetupBackoffMaxSecs = 0 }},
		{"missing-time-to-wait", "setup_missing_time_to_wait_secs", func(c *Config) { c.SetupMissingTimeToWaitSecs = 0 }},
		{"fsm-queue", "fsm_queue_entries", func(c *Config) { c.FSMQueueEntries = 0 }},
		{"ue-fsm-queue", "ue_fsm_queue_entries", func(c *Config) { c.UEFSMQueueEntries = 0 }},
		{"ue-setup-timeout", "ue_ctx_setup_timeout_secs", func(c *Config) { c.UECtxSetupTimeoutSecs = 0 }},
		{"ue-mod-timeout", "ue_ctx_mod_timeout_secs", func(c *Config) { c.UECtxModTimeoutSecs = 0 }},
		{"ue-release-timeout", "ue_ctx_release_timeout_secs", func(c *Config) { c.UECtxReleaseTimeoutSecs = 0 }},
		{"graceful-stop", "graceful_stop_wait_secs", func(c *Config) { c.GracefulStopWaitSecs = 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validPolicyConfig()
			tt.breakConfig(&cfg)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() error = %v, want %q", err, tt.want)
			}
			if _, err := New(cfg, policyTestLogger{}); err == nil {
				t.Fatal("New accepted invalid policy")
			}
		})
	}
}

func TestConfigValidateRejectsBackoffMaxBelowInitial(t *testing.T) {
	cfg := validPolicyConfig()
	cfg.SetupBackoffMaxSecs = cfg.SetupBackoffSecs - 1
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "must be at least setup_backoff_secs") {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestNewWiresF1PolicyWithoutClamping(t *testing.T) {
	cfg := validPolicyConfig()
	m, err := New(cfg, policyTestLogger{})
	if err != nil {
		t.Fatal(err)
	}

	if got, want := m.timers.ResponseTimeout, 3*time.Second; got != want {
		t.Errorf("ResponseTimeout = %v, want %v", got, want)
	}
	if got, want := m.timers.MaxRetries, 23; got != want {
		t.Errorf("MaxRetries = %d, want %d (must not clamp to legacy limit)", got, want)
	}
	if got, want := m.timers.BackoffInitial, 7*time.Second; got != want {
		t.Errorf("BackoffInitial = %v, want %v", got, want)
	}
	if got, want := m.timers.BackoffMax, 13*time.Second; got != want {
		t.Errorf("BackoffMax = %v, want %v", got, want)
	}
	if got, want := m.timers.MissingTimeToWait, 11*time.Second; got != want {
		t.Errorf("MissingTimeToWait = %v, want %v", got, want)
	}
	if got, want := m.ueFSMTimers.Setup, 29*time.Second; got != want {
		t.Errorf("UE setup guard = %v, want %v", got, want)
	}
	if got, want := m.ueFSMTimers.Mod, 37*time.Second; got != want {
		t.Errorf("UE modification guard = %v, want %v", got, want)
	}
	if got, want := m.ueFSMTimers.Rel, 41*time.Second; got != want {
		t.Errorf("UE release guard = %v, want %v", got, want)
	}
	if got, want := m.gracefulStopWait, 43*time.Second; got != want {
		t.Errorf("graceful stop wait = %v, want %v", got, want)
	}
	if got, want := machineQueueCapacity(m.fsm), cfg.FSMQueueEntries; got != want {
		t.Errorf("association FSM queue = %d, want %d", got, want)
	}

	ue := m.ueFSM(99)
	defer m.dropUeFSM(99)
	if got, want := machineQueueCapacity(ue), cfg.UEFSMQueueEntries; got != want {
		t.Errorf("UE FSM queue = %d, want %d", got, want)
	}
}

func TestConfiguredMissingTimeToWaitAndPeerMinimum(t *testing.T) {
	m := &Manager{
		timers: ProcTimerConfig{
			BackoffInitial:    2 * time.Second,
			BackoffMax:        30 * time.Second,
			MissingTimeToWait: 7 * time.Second,
		},
	}
	if got := m.BackoffForTimeToWait(); got != 7*time.Second {
		t.Fatalf("missing IE backoff = %v, want 7s", got)
	}
	if got := m.setupFailureWaitHint(); got != 7*time.Second {
		t.Fatalf("missing IE FSM floor = %v, want 7s", got)
	}

	m.lastSetupFailure = &SetupFailureInfo{TimeToWaitSec: 60}
	if got := m.BackoffForTimeToWait(); got != 60*time.Second {
		t.Fatalf("peer TimeToWait = %v, want 60s", got)
	}
	if got := retryDelay(m.timers, 1, m.setupFailureWaitHint()); got != 60*time.Second {
		t.Fatalf("retryDelay did not honor peer minimum: %v", got)
	}
}

func TestRetryDelayUsesConfiguredCap(t *testing.T) {
	cfg := ProcTimerConfig{
		BackoffInitial: 7 * time.Second,
		BackoffMax:     13 * time.Second,
	}
	if got := retryDelay(cfg, 1, 0); got != 7*time.Second {
		t.Fatalf("attempt 1 = %v, want 7s", got)
	}
	if got := retryDelay(cfg, 2, 0); got != 13*time.Second {
		t.Fatalf("attempt 2 = %v, want configured cap 13s", got)
	}
}

func machineQueueCapacity(m *fsm.Machine) int {
	return reflect.ValueOf(m).Elem().FieldByName("events").Cap()
}

func TestAssociationFSMHonorsConfiguredQueueCapacity(t *testing.T) {
	m := newFSM("queue-test", policyEffects{}, ProcTimerConfig{
		ResponseTimeout:   time.Second,
		MaxRetries:        1,
		BackoffInitial:    time.Second,
		BackoffMax:        time.Second,
		MissingTimeToWait: time.Second,
	}, 1)
	if err := m.TrySend(fsm.Event{Type: 99}); err != nil {
		t.Fatal(err)
	}
	if err := m.TrySend(fsm.Event{Type: 100}); !errors.Is(err, fsm.ErrQueueFull) {
		t.Fatalf("second TrySend error = %v, want ErrQueueFull", err)
	}
}

type policyEffects struct{}

func (policyEffects) sendF1SetupRequest() error           { return nil }
func (policyEffects) onConnected()                        {}
func (policyEffects) onDisconnected()                     {}
func (policyEffects) setupFailureWaitHint() time.Duration { return 0 }
func (policyEffects) onSetupExhausted(string)             {}

func TestConfigValidateGNBDUIDRangeFromLocalTS38473(t *testing.T) {
	cfg := validPolicyConfig()
	cfg.GNBDUID = maxGNBDUID
	if err := cfg.Validate(); err != nil {
		t.Fatalf("maximum gNB-DU ID rejected: %v", err)
	}
	cfg.GNBDUID++
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "0..2^36-1") {
		t.Fatalf("out-of-range gNB-DU ID error = %v", err)
	}
}
