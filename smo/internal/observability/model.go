// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package observability

import (
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

// LogEntry is the common log schema consumed by the gNB operations console.
type LogEntry struct {
	MessageContext *logpkg.MessageContext `json:"message_context,omitempty"`
	Sequence       uint64                 `json:"sequence"`
	At             time.Time              `json:"at"`
	Component      string                 `json:"component"`
	Role           string                 `json:"role"`
	Level          string                 `json:"level"`
	Layer          string                 `json:"layer"`
	Module         string                 `json:"module"`
	RunID          string                 `json:"run_id,omitempty"`
	GNBID          string                 `json:"gnb_id,omitempty"`
	CorrelationID  string                 `json:"correlation_id,omitempty"`
	Entity         *contract.Entity       `json:"entity,omitempty"`
	Association    *contract.Association  `json:"association,omitempty"`
	// SFN and Slot are the component's own radio time when it has one (the
	// DU's MAC clock at emission); CU records carry none.
	SFN     string `json:"sfn,omitempty"`
	Slot    string `json:"slot,omitempty"`
	Message string `json:"message"`
}

// KPI is one latest component measurement. Raw counter semantics stay owned
// by the producing component; the collector does not relabel them as 3GPP PM.
type KPI struct {
	Component string  `json:"component"`
	Role      string  `json:"role"`
	Name      string  `json:"name"`
	Value     float64 `json:"value"`
}

// Fault is a lossless operator projection of a component alarm/conflict.
type Fault struct {
	Component string    `json:"component"`
	Role      string    `json:"role"`
	ID        string    `json:"id"`
	Severity  string    `json:"severity"`
	Source    string    `json:"source"`
	Problem   string    `json:"problem"`
	At        time.Time `json:"at"`
}

// Snapshot is the last bounded poll result for one configured component.
// Collector.Snapshots exposes GNBIDs, Logs, KPIs and Faults as JSON arrays,
// never null. Empty signals do not imply health; consult Healthy and Status.
type Snapshot struct {
	Name                  string        `json:"name"`
	Role                  string        `json:"role"`
	Scope                 string        `json:"scope"`
	Source                string        `json:"source"`
	GNBIDs                []string      `json:"gnb_ids"`
	EffectiveConfigStatus string        `json:"effective_config_status"`
	EffectiveConfigDigest string        `json:"effective_config_digest,omitempty"`
	EffectiveConfigError  string        `json:"effective_config_error,omitempty"`
	Healthy               bool          `json:"healthy"`
	Status                string        `json:"status"`
	LastPollAt            time.Time     `json:"last_poll_at"`
	Latency               time.Duration `json:"latency"`
	LastError             string        `json:"last_error,omitempty"`
	Logs                  []LogEntry    `json:"logs"`
	KPIs                  []KPI         `json:"kpis"`
	Faults                []Fault       `json:"faults"`
}

// EffectiveSnapshot is the independently polled local configuration view for
// one component. It is separate from operational health and from O1 CM.
type EffectiveSnapshot struct {
	Name        string                    `json:"name"`
	Role        string                    `json:"role"`
	Scope       string                    `json:"scope"`
	GNBIDs      []string                  `json:"gnb_ids"`
	OperatorURL string                    `json:"operator_url,omitempty"`
	Status      string                    `json:"status"`
	LastPollAt  time.Time                 `json:"last_poll_at"`
	LastError   string                    `json:"last_error,omitempty"`
	Document    *effectiveconfig.Document `json:"document,omitempty"`
}

// LocalSource supplies the SMO's in-process telemetry without self-HTTP.
type LocalSource interface {
	Snapshot(target Target, logLimit int) Snapshot
}
